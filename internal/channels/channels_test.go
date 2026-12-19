package channels

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/db"
	"teampages/internal/notify"
	"teampages/internal/notion"
	"teampages/internal/pages"
)

const (
	slackURL = "https://hooks.slack.com/services/T000/B000/abcdefghijklmnopWXYZ"
	botToken = "123456789:AAbbCCddEEffGGhhIIjjKKllMMnnOOppQQrr"
)

type fixture struct {
	d                         *sql.DB
	ps                        *pages.Service
	svc                       *Service
	alice, bob                auth.User
	teamPage, private, shared pages.Page
	slack, tg                 *fakeHook
}

type hit struct {
	path string
	body map[string]any
}

type fakeHook struct {
	mu    sync.Mutex
	hits  []hit
	fails int
	srv   *httptest.Server
}

func newHook(t *testing.T) *fakeHook {
	h := &fakeHook{}
	h.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		h.mu.Lock()
		h.hits = append(h.hits, hit{r.URL.Path, m})
		fail := h.fails > 0
		if fail {
			h.fails--
		}
		h.mu.Unlock()
		if fail {
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	t.Cleanup(h.srv.Close)
	return h
}

func (h *fakeHook) got() []hit {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]hit(nil), h.hits...)
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	ctx := context.Background()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	store := auth.NewStore(d, "admin@example.com", time.Hour, time.Now)
	ps := pages.NewService(d, store, t.TempDir(), pages.Limits{MaxFileBytes: 1 << 20, MaxVersionBytes: 2 << 20, MaxFiles: 20}, nil, time.Now)
	user := func(email, name string) auth.User {
		if err := store.AddAllowed(ctx, email); err != nil {
			t.Fatal(err)
		}
		u, err := store.UpsertUser(ctx, email, name, "")
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	sealer, err := notion.NewSealer([]byte("test-signing-key-0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	f := fixture{d: d, ps: ps, alice: user("alice@example.com", "Alice"), bob: user("bob@example.com", "")}
	create := func(title string) pages.Page {
		p, err := ps.Create(ctx, f.alice, title, []pages.File{{Path: "index.html", Data: []byte("<p>x</p>")}})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	f.teamPage, f.private, f.shared = create("Kế hoạch <!channel>"), create("Riêng tư"), create("Chỉ chia sẻ")
	if err := ps.SetTeamAccess(ctx, f.alice, f.teamPage.ID, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	if err := ps.SetShare(ctx, f.alice, f.shared.ID, f.bob.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	f.svc = New(d, sealer, ps, store, "https://app.example.test", time.Now)
	f.slack, f.tg = newHook(t), newHook(t)
	f.svc.slackBase, f.svc.telegramBase, f.svc.retryDelay = f.slack.srv.URL, f.tg.srv.URL, 0
	return f
}

func (f fixture) addBoth(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	if err := f.svc.Add(ctx, Input{Kind: KindSlack, Name: "Nhóm", WebhookURL: slackURL}); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Add(ctx, Input{Kind: KindTelegram, Name: "Nhóm TG", BotToken: botToken, ChatID: "-100123456"}); err != nil {
		t.Fatal(err)
	}
}

func note(actor int64, kind, page, ref string, to int64) notify.Note {
	return notify.Note{ID: to, UserID: to, ActorID: actor, Kind: kind, PageID: page, Ref: ref}
}

func TestAddValidation(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	bad := []Input{
		{Kind: KindSlack, Name: "x", WebhookURL: "http://hooks.slack.com/services/T/B/c"},
		{Kind: KindSlack, Name: "x", WebhookURL: "https://hooks.slack.com.evil.test/services/T/B/c"},
		{Kind: KindSlack, Name: "x", WebhookURL: "https://user@hooks.slack.com/services/T/B/c"},
		{Kind: KindSlack, Name: "x", WebhookURL: "https://hooks.slack.com:8443/services/T/B/c"},
		{Kind: KindSlack, Name: "x", WebhookURL: "https://hooks.slack.com/other/T/B/c"},
		{Kind: KindSlack, Name: "x", WebhookURL: "https://hooks.slack.com/services/T/../../x"},
		{Kind: KindSlack, Name: "x", WebhookURL: "https://hooks.slack.com/services/T/B/c?x=1"},
		{Kind: KindSlack, Name: "", WebhookURL: slackURL},
		{Kind: KindTelegram, Name: "x", BotToken: "123:abc/../../x", ChatID: "1"},
		{Kind: KindTelegram, Name: "x", BotToken: "nope", ChatID: "1"},
		{Kind: KindTelegram, Name: "x", BotToken: botToken, ChatID: "1/2"},
		{Kind: KindTelegram, Name: "x", BotToken: botToken, ChatID: ""},
		{Kind: "email", Name: "x"},
	}
	for _, in := range bad {
		if err := f.svc.Add(ctx, in); !errors.Is(err, pages.ErrInvalid) {
			t.Errorf("Add(%+v) = %v, want ErrInvalid", in, err)
		}
	}
	good := []Input{
		{Kind: KindSlack, Name: "a", WebhookURL: slackURL},
		{Kind: KindTelegram, Name: "b", BotToken: botToken, ChatID: "-100123456"},
		{Kind: KindTelegram, Name: "c", BotToken: botToken, ChatID: "@team_channel"},
	}
	for _, in := range good {
		if err := f.svc.Add(ctx, in); err != nil {
			t.Errorf("Add(%+v) = %v", in, err)
		}
	}
}

func TestSecretMasked(t *testing.T) {
	f := newFixture(t)
	f.addBoth(t)
	list, err := f.svc.List(context.Background())
	if err != nil || len(list) != 2 {
		t.Fatalf("List = %v, %v", list, err)
	}
	for _, c := range list {
		if strings.Contains(c.Hint, "abcdefghijklmnop") || strings.Contains(c.Hint, "AAbbCC") || c.Hint == "" {
			t.Errorf("hint %q leaks or is empty", c.Hint)
		}
	}
	var raw []byte
	rows, err := f.d.Query(`SELECT secret FROM team_channels`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		if err := rows.Scan(&raw); err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(raw, []byte("hooks.slack.com")) || bytes.Contains(raw, []byte(botToken)) {
			t.Fatal("secret stored in plain text")
		}
	}
}

func TestFlushSendsTeamPagesOnly(t *testing.T) {
	f := newFixture(t)
	f.addBoth(t)
	a, b := f.alice.ID, f.bob.ID
	f.svc.Enqueue([]notify.Note{note(b, "comment", f.teamPage.ID, "c1", a), note(b, "mention", f.teamPage.ID, "c1", 99)})
	f.svc.Enqueue([]notify.Note{note(a, "mention", f.private.ID, "c2", b)})
	f.svc.Enqueue([]notify.Note{note(a, "share", f.shared.ID, "", b)})
	f.svc.flush(context.Background())

	sh := f.slack.got()
	if len(sh) != 1 || sh[0].path != "/services/T000/B000/abcdefghijklmnopWXYZ" {
		t.Fatalf("slack hits = %+v", sh)
	}
	text := sh[0].body["text"].(string)
	link := "https://app.example.test/a/" + f.teamPage.ID
	if strings.Count(text, "\n") != 0 || !strings.Contains(text, "bob@example.com") || !strings.Contains(text, "nhắc đến") ||
		!strings.Contains(text, "&lt;!channel&gt;") || !strings.Contains(text, link) {
		t.Errorf("slack text = %q", text)
	}
	if strings.Contains(text, "Riêng tư") || strings.Contains(text, "Chỉ chia sẻ") {
		t.Errorf("private page sent: %q", text)
	}
	tg := f.tg.got()
	if len(tg) != 1 || tg[0].path != "/bot"+botToken+"/sendMessage" || tg[0].body["chat_id"] != "-100123456" {
		t.Fatalf("telegram hits = %+v", tg)
	}
	if tt := tg[0].body["text"].(string); !strings.Contains(tt, "Kế hoạch <!channel>") || !strings.Contains(tt, link) {
		t.Errorf("telegram text = %q", tt)
	}
}

func TestFlushRechecksAccess(t *testing.T) {
	f := newFixture(t)
	f.addBoth(t)
	f.svc.Enqueue([]notify.Note{note(f.alice.ID, "comment", f.teamPage.ID, "c1", f.bob.ID)})
	if err := f.ps.SetTeamAccess(context.Background(), f.alice, f.teamPage.ID, pages.RoleNone); err != nil {
		t.Fatal(err)
	}
	f.svc.flush(context.Background())
	if n := len(f.slack.got()) + len(f.tg.got()); n != 0 {
		t.Fatalf("sent %d messages for a page made private", n)
	}
}

func TestFlushBatches(t *testing.T) {
	f := newFixture(t)
	f.addBoth(t)
	for i := range maxLines + 3 {
		f.svc.Enqueue([]notify.Note{note(f.alice.ID, "comment", f.teamPage.ID, "c"+string(rune('a'+i)), f.bob.ID)})
	}
	f.svc.flush(context.Background())
	f.svc.flush(context.Background())
	sh := f.slack.got()
	if len(sh) != 1 {
		t.Fatalf("slack hits = %d, want 1", len(sh))
	}
	text := sh[0].body["text"].(string)
	if got := strings.Count(text, "Alice"); got != maxLines {
		t.Errorf("lines = %d, want %d", got, maxLines)
	}
	if !strings.Contains(text, "3 hoạt động khác") {
		t.Errorf("missing overflow line: %q", text)
	}
}

func TestRetryOnceThenCount(t *testing.T) {
	f := newFixture(t)
	if err := f.svc.Add(context.Background(), Input{Kind: KindSlack, Name: "Nhóm", WebhookURL: slackURL}); err != nil {
		t.Fatal(err)
	}
	var results []error
	f.svc.OnResult(func(err error) { results = append(results, err) })
	var logs bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(prev) })

	f.slack.fails = 1
	f.svc.Enqueue([]notify.Note{note(f.alice.ID, "comment", f.teamPage.ID, "c1", f.bob.ID)})
	f.svc.flush(context.Background())
	if n := len(f.slack.got()); n != 2 || len(results) != 1 || results[0] != nil {
		t.Fatalf("after one failure: hits %d results %v", n, results)
	}

	f.slack.fails = 2
	f.svc.Enqueue([]notify.Note{note(f.alice.ID, "comment", f.teamPage.ID, "c2", f.bob.ID)})
	f.svc.flush(context.Background())
	if n := len(f.slack.got()); n != 4 || len(results) != 2 || results[1] == nil {
		t.Fatalf("after two failures: hits %d results %v", n, results)
	}
	if strings.Contains(logs.String(), "abcdefghijklmnop") || !strings.Contains(logs.String(), "Nhóm") {
		t.Errorf("log = %q", logs.String())
	}
}

func TestSendTestAndDelete(t *testing.T) {
	f := newFixture(t)
	f.addBoth(t)
	ctx := context.Background()
	list, _ := f.svc.List(ctx)
	for _, c := range list {
		if err := f.svc.Test(ctx, c.ID); err != nil {
			t.Fatalf("Test %s: %v", c.Kind, err)
		}
	}
	if len(f.slack.got()) != 1 || len(f.tg.got()) != 1 {
		t.Fatalf("test hits slack %d tg %d", len(f.slack.got()), len(f.tg.got()))
	}
	if err := f.svc.Test(ctx, 999); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("Test(999) = %v", err)
	}
	if err := f.svc.Delete(ctx, list[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Delete(ctx, list[0].ID); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("second Delete = %v", err)
	}
	if after, _ := f.svc.List(ctx); len(after) != 1 {
		t.Errorf("after delete = %d channels", len(after))
	}
}

func TestFlushPostsOneLinePerGroupShare(t *testing.T) {
	f := newFixture(t)
	f.addBoth(t)
	for _, to := range []int64{f.bob.ID, 41, 42} {
		f.svc.Enqueue([]notify.Note{note(f.alice.ID, "share", f.teamPage.ID, "", to)})
	}
	f.svc.flush(context.Background())
	sh := f.slack.got()
	if len(sh) != 1 {
		t.Fatalf("slack hits = %d", len(sh))
	}
	if n := strings.Count(sh[0].body["text"].(string), "chia sẻ trang"); n != 1 {
		t.Fatalf("one share to a group posted %d lines: %q", n, sh[0].body["text"])
	}
}
