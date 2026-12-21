package ai

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeProvider struct {
	mu    sync.Mutex
	keys  []string
	reqs  []Request
	reply string
	err   error
}

func (f *fakeProvider) Stream(_ context.Context, key string, req Request, emit func(string) error) error {
	f.mu.Lock()
	f.keys, f.reqs = append(f.keys, key), append(f.reqs, req)
	f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	for _, w := range strings.SplitAfter(f.reply, " ") {
		if err := emit(w); err != nil {
			return err
		}
	}
	return nil
}

func testService(t *testing.T, fp *fakeProvider) (*Service, *Store) {
	t.Helper()
	st, _ := testStore(t)
	text := func(_ context.Context, id string) (string, string, error) {
		if id != "p1" {
			return "", "", errors.New("unknown page")
		}
		return "Kế hoạch quý", "Mục tiêu: tăng doanh thu 10%.", nil
	}
	s := NewService(st, Guard{Resolve: resolverOf(map[string][]string{"llm.example.test": {"8.8.8.8"}, "inside.example.test": {"10.0.0.1"}})},
		text, func() time.Time { return time.Unix(1000, 0) })
	s.NewProvider = func(c Cred) (Provider, error) {
		if _, err := s.provider(c); err != nil {
			return nil, err
		}
		return fp, nil
	}
	return s, st
}

func run(s *Service, uid int64, t Task) (string, error) {
	var sb strings.Builder
	err := s.Run(context.Background(), uid, "p1", t, func(p string) error { sb.WriteString(p); return nil })
	return sb.String(), err
}

func TestRunUsesOnlyTheRequestersKey(t *testing.T) {
	fp := &fakeProvider{reply: "Tóm tắt ngắn."}
	s, st := testService(t, fp)
	ctx := context.Background()
	if err := st.Save(ctx, 1, "openai", "sk-user-one-1111", "gpt-x", ""); err != nil {
		t.Fatal(err)
	}
	if err := st.Save(ctx, 2, "anthropic", "sk-user-two-2222", "", ""); err != nil {
		t.Fatal(err)
	}
	got, err := run(s, 2, Task{Kind: "summary"})
	if err != nil || got != "Tóm tắt ngắn." {
		t.Fatalf("got %q, %v", got, err)
	}
	if len(fp.keys) != 1 || fp.keys[0] != "sk-user-two-2222" {
		t.Fatalf("keys used: %v", fp.keys)
	}
	r := fp.reqs[0]
	if r.Model != "claude-sonnet-5-5" || !strings.Contains(r.Messages[0].Text, "Mục tiêu: tăng doanh thu 10%.") || !strings.Contains(r.Messages[0].Text, "Kế hoạch quý") {
		t.Fatalf("request: %+v", r)
	}
}

func TestRunWithoutKeyNeverCallsProvider(t *testing.T) {
	fp := &fakeProvider{reply: "x"}
	s, _ := testService(t, fp)
	if _, err := run(s, 1, Task{Kind: "summary"}); !IsKind(err, KindNoKey) {
		t.Fatalf("err = %v", err)
	}
	if len(fp.keys) != 0 {
		t.Fatal("provider called without a key")
	}
}

func TestRunRateLimitPerUser(t *testing.T) {
	fp := &fakeProvider{reply: "x"}
	s, st := testService(t, fp)
	ctx := context.Background()
	for _, uid := range []int64{1, 2} {
		if err := st.Save(ctx, uid, "openai", "sk-some-key-0000", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	for i := range PerMinute {
		if _, err := run(s, 1, Task{Kind: "summary"}); err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
	}
	if _, err := run(s, 1, Task{Kind: "summary"}); !IsKind(err, KindRate) {
		t.Fatalf("over limit: %v", err)
	}
	if _, err := run(s, 2, Task{Kind: "summary"}); err != nil {
		t.Fatalf("another user is not limited: %v", err)
	}
}

func TestRunTasks(t *testing.T) {
	fp := &fakeProvider{reply: "ok"}
	s, st := testService(t, fp)
	if err := st.Save(context.Background(), 1, "gemini", "AIza-key-000000", "", ""); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		task Task
		want string
	}{
		{Task{Kind: "board", Input: "quy trình duyệt đơn"}, "Mermaid"},
		{Task{Kind: "continue", Input: "Đoạn đầu"}, "Viết tiếp"},
		{Task{Kind: "rewrite", Input: "Đoạn đầu"}, "Viết lại"},
		{Task{Kind: "shorten", Input: "Đoạn đầu"}, "Rút gọn"},
		{Task{Kind: "translate", Input: "Đoạn đầu", Lang: "English"}, "English"},
		{Task{Kind: "formula", Input: "tổng cột B"}, "công thức"},
		{Task{Kind: "cluster", Input: "1. Chậm\n2. Lỗi đăng nhập"}, `"groups"`},
		{Task{Kind: "ask", Input: "Mục tiêu là gì?"}, "Mục tiêu là gì?"},
	} {
		fp.reqs = nil
		if _, err := run(s, 1, tc.task); err != nil {
			t.Fatalf("%s: %v", tc.task.Kind, err)
		}
		r := fp.reqs[0]
		if !strings.Contains(r.System+r.Messages[0].Text, tc.want) {
			t.Errorf("%s: prompt lacks %q: %+v", tc.task.Kind, tc.want, r)
		}
	}
	for _, bad := range []Task{{Kind: "nope"}, {Kind: "board"}, {Kind: "rewrite", Input: strings.Repeat("a", MaxInput+1)}, {Kind: "translate", Input: "x", Lang: strings.Repeat("l", 50)}} {
		if _, err := run(s, 1, bad); !IsKind(err, KindInput) {
			t.Errorf("%+v: err = %v", bad.Kind, err)
		}
	}
}

func TestNeedsEdit(t *testing.T) {
	for k, want := range map[string]bool{"summary": false, "ask": false, "board": true, "continue": true, "rewrite": true, "shorten": true, "translate": true, "formula": true, "cluster": true} {
		if NeedsEdit(k) != want {
			t.Errorf("%s", k)
		}
	}
}

func TestProviderFor(t *testing.T) {
	s, _ := testService(t, &fakeProvider{})
	for prov, check := range map[string]func(Provider) bool{
		"anthropic":  func(p Provider) bool { a, ok := p.(Anthropic); return ok && a.BaseURL == "https://api.anthropic.com" },
		"openai":     func(p Provider) bool { o, ok := p.(OpenAI); return ok && o.BaseURL == "https://api.openai.com/v1" },
		"openrouter": func(p Provider) bool { o, ok := p.(OpenAI); return ok && o.BaseURL == "https://openrouter.ai/api/v1" },
		"gemini": func(p Provider) bool {
			g, ok := p.(Gemini)
			return ok && g.BaseURL == "https://generativelanguage.googleapis.com"
		},
		"custom": func(p Provider) bool {
			o, ok := p.(OpenAI)
			return ok && o.BaseURL == "https://llm.example.test/v1"
		},
	} {
		p, err := s.provider(Cred{Provider: prov, BaseURL: "https://llm.example.test/v1"})
		if err != nil || !check(p) {
			t.Errorf("%s: %T %+v %v", prov, p, p, err)
		}
	}
	if _, err := s.provider(Cred{Provider: "custom", BaseURL: "https://inside.example.test/v1"}); !IsKind(err, KindBlocked) {
		t.Fatalf("custom private base must be refused at call time: %v", err)
	}
	s.guard.AllowPrivate = true
	if _, err := s.provider(Cred{Provider: "custom", BaseURL: "https://inside.example.test/v1"}); err != nil {
		t.Fatalf("allowed: %v", err)
	}
}

func TestSaveChecksCustomURL(t *testing.T) {
	s, _ := testService(t, &fakeProvider{})
	ctx := context.Background()
	if err := s.SaveKey(ctx, 1, "custom", "sk-custom-000000", "llama", "https://inside.example.test/v1"); !IsKind(err, KindBlocked) {
		t.Fatalf("private: %v", err)
	}
	if err := s.SaveKey(ctx, 1, "custom", "sk-custom-000000", "llama", "http://llm.example.test/v1"); !IsKind(err, KindBlocked) {
		t.Fatalf("http: %v", err)
	}
	if err := s.SaveKey(ctx, 1, "custom", "sk-custom-000000", "", "https://llm.example.test/v1"); !IsKind(err, KindInput) {
		t.Fatalf("custom needs a model: %v", err)
	}
	if err := s.SaveKey(ctx, 1, "custom", "sk-custom-000000", "llama", "https://llm.example.test/v1"); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveKey(ctx, 1, "openai", "sk-openai-000000", "", "https://llm.example.test/v1"); err != nil {
		t.Fatal(err)
	}
	list, _ := s.Store.List(ctx, 1)
	if list[0].Provider != "openai" || list[0].BaseURL != "" {
		t.Fatalf("base URL is only kept for custom: %+v", list)
	}
}

func TestAskCapsReply(t *testing.T) {
	fp := &fakeProvider{reply: strings.Repeat("ừ ", 1500)}
	s, st := testService(t, fp)
	if err := st.Save(context.Background(), 1, "openai", "sk-some-key-0000", "", ""); err != nil {
		t.Fatal(err)
	}
	got, err := s.Ask(context.Background(), 1, "p1", "Tóm tắt?")
	if err != nil || len([]rune(got)) > 2000 || got == "" {
		t.Fatalf("len %d, %v", len([]rune(got)), err)
	}
}

type blockingProvider struct{ release chan struct{} }

func (b blockingProvider) Stream(ctx context.Context, _ string, _ Request, emit func(string) error) error {
	<-b.release
	return emit("x")
}

func TestRunCapsInFlightPerUserAndLimitsBeforeReadingThePage(t *testing.T) {
	s, st := testService(t, &fakeProvider{reply: "x"})
	ctx := context.Background()
	if err := st.Save(ctx, 1, "openai", "sk-user-key-00001", "", ""); err != nil {
		t.Fatal(err)
	}
	var reads atomic.Int64
	s.text = func(context.Context, string) (string, string, error) { reads.Add(1); return "t", "x", nil }
	release := make(chan struct{})
	s.NewProvider = func(Cred) (Provider, error) { return blockingProvider{release}, nil }
	errs := make(chan error, 2)
	for range 2 {
		go func() { errs <- s.Run(ctx, 1, "p1", Task{Kind: "summary"}, func(string) error { return nil }) }()
	}
	deadline := time.Now().Add(2 * time.Second)
	for s.running(1) < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if err := s.Run(ctx, 1, "p1", Task{Kind: "summary"}, func(string) error { return nil }); !IsKind(err, KindRate) {
		t.Fatalf("third call in flight: %v", err)
	}
	close(release)
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	before := reads.Load()
	for range 30 {
		_ = s.Run(ctx, 1, "p1", Task{Kind: "summary"}, func(string) error { return nil })
	}
	if n := reads.Load() - before; n > 20 {
		t.Fatalf("rate-limited calls still read the page: %d reads", n)
	}
}

type panicky struct{}

func (panicky) Stream(context.Context, string, Request, func(string) error) error { panic("boom") }

func TestAskOrMessageSurvivesAPanickingProvider(t *testing.T) {
	s, st := testService(t, &fakeProvider{})
	if err := st.Save(context.Background(), 1, "openai", "sk-user-key-00001", "", ""); err != nil {
		t.Fatal(err)
	}
	s.NewProvider = func(Cred) (Provider, error) { return panicky{}, nil }
	if got := s.AskOrMessage(context.Background(), 1, "p1", "vì sao?"); got != (&Error{Kind: KindUpstream}).Error() {
		t.Fatalf("got %q", got)
	}
}
