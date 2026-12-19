package ai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type captured struct {
	path, query string
	header      http.Header
	body        map[string]any
}

func fakeUpstream(t *testing.T, status int, ctype, reply string) (string, *captured) {
	t.Helper()
	c := &captured{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.path, c.query, c.header = r.URL.Path, r.URL.RawQuery, r.Header.Clone()
		b, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(b, &c.body); err != nil {
			t.Errorf("request body is not JSON: %v", err)
		}
		w.Header().Set("Content-Type", ctype)
		w.WriteHeader(status)
		io.WriteString(w, reply)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, c
}

func testClient() *http.Client { return Guard{AllowPrivate: true}.Client(5 * time.Second) }

var sampleReq = Request{Model: "m-1", System: "sys", Messages: []Message{{Role: "user", Text: "xin chào"}}, MaxTokens: 100}

func collect(t *testing.T, p Provider, key string) (string, error) {
	t.Helper()
	var sb strings.Builder
	err := p.Stream(context.Background(), key, sampleReq, func(s string) error { sb.WriteString(s); return nil })
	return sb.String(), err
}

func TestAnthropicRequestAndStream(t *testing.T) {
	sse := "event: message_start\ndata: {\"type\":\"message_start\"}\n\n" +
		"event: ping\ndata: {\"type\":\"ping\"}\n\n" +
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Xin \"}}\n\n" +
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"chào\"}}\n\n" +
		"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
	base, c := fakeUpstream(t, 200, "text/event-stream", sse)
	got, err := collect(t, Anthropic{BaseURL: base, Client: testClient()}, "sk-ant-secret")
	if err != nil || got != "Xin chào" {
		t.Fatalf("got %q, %v", got, err)
	}
	if c.path != "/v1/messages" || c.header.Get("x-api-key") != "sk-ant-secret" || c.header.Get("anthropic-version") != anthropicVersion {
		t.Fatalf("request: %s %v", c.path, c.header)
	}
	if c.header.Get("Authorization") != "" {
		t.Fatal("anthropic must not send Authorization")
	}
	msgs := c.body["messages"].([]any)
	if c.body["model"] != "m-1" || c.body["system"] != "sys" || c.body["stream"] != true || c.body["max_tokens"].(float64) != 100 ||
		msgs[0].(map[string]any)["role"] != "user" || msgs[0].(map[string]any)["content"] != "xin chào" {
		t.Fatalf("body: %v", c.body)
	}
}

func TestAnthropicStreamErrorEvent(t *testing.T) {
	sse := "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"Overloaded\"}}\n\n"
	base, _ := fakeUpstream(t, 200, "text/event-stream", sse)
	_, err := collect(t, Anthropic{BaseURL: base, Client: testClient()}, "k")
	if !IsKind(err, KindBusy) {
		t.Fatalf("err = %v", err)
	}
}

func TestOpenAIRequestAndStream(t *testing.T) {
	sse := ": OPENROUTER PROCESSING\n\n" +
		"data: {\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"\"}}]}\n\n" +
		"data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Một\"}}]}\n\n" +
		"data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\" hai\"}}]}\n\n" +
		"data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n" +
		"data: [DONE]\n\n"
	base, c := fakeUpstream(t, 200, "text/event-stream", sse)
	got, err := collect(t, OpenAI{BaseURL: base + "/v1", Client: testClient()}, "sk-secret")
	if err != nil || got != "Một hai" {
		t.Fatalf("got %q, %v", got, err)
	}
	if c.path != "/v1/chat/completions" || c.header.Get("Authorization") != "Bearer sk-secret" {
		t.Fatalf("request: %s %v", c.path, c.header)
	}
	msgs := c.body["messages"].([]any)
	if c.body["model"] != "m-1" || c.body["stream"] != true || c.body["max_completion_tokens"].(float64) != 100 || len(msgs) != 2 ||
		msgs[0].(map[string]any)["role"] != "system" || msgs[0].(map[string]any)["content"] != "sys" || msgs[1].(map[string]any)["role"] != "user" {
		t.Fatalf("body: %v", c.body)
	}
}

func TestOpenAIStreamErrorObject(t *testing.T) {
	base, _ := fakeUpstream(t, 200, "text/event-stream", "data: {\"error\":{\"code\":429,\"message\":\"rate\"}}\n\n")
	_, err := collect(t, OpenAI{BaseURL: base, Client: testClient()}, "k")
	if !IsKind(err, KindQuota) {
		t.Fatalf("err = %v", err)
	}
}

func TestGeminiRequestAndStream(t *testing.T) {
	sse := "data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"Ba \"}],\"role\":\"model\"},\"index\":0}]}\n\n" +
		"data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"bốn\"}],\"role\":\"model\"},\"finishReason\":\"STOP\",\"index\":0}],\"usageMetadata\":{}}\n\n"
	base, c := fakeUpstream(t, 200, "text/event-stream", sse)
	got, err := collect(t, Gemini{BaseURL: base, Client: testClient()}, "AIza-secret")
	if err != nil || got != "Ba bốn" {
		t.Fatalf("got %q, %v", got, err)
	}
	if c.path != "/v1beta/models/m-1:streamGenerateContent" || c.query != "alt=sse" || c.header.Get("x-goog-api-key") != "AIza-secret" {
		t.Fatalf("request: %s?%s %v", c.path, c.query, c.header)
	}
	if strings.Contains(c.query, "key=") {
		t.Fatal("gemini key must not be in the URL")
	}
	contents := c.body["contents"].([]any)
	sys := c.body["systemInstruction"].(map[string]any)["parts"].([]any)[0].(map[string]any)["text"]
	if sys != "sys" || contents[0].(map[string]any)["role"] != "user" ||
		contents[0].(map[string]any)["parts"].([]any)[0].(map[string]any)["text"] != "xin chào" ||
		c.body["generationConfig"].(map[string]any)["maxOutputTokens"].(float64) != 100 {
		t.Fatalf("body: %v", c.body)
	}
}

func TestGeminiRejectsOddModelName(t *testing.T) {
	err := Gemini{BaseURL: "https://example.test", Client: testClient()}.Stream(context.Background(), "k",
		Request{Model: "../x", Messages: sampleReq.Messages}, func(string) error { return nil })
	if !IsKind(err, KindModel) {
		t.Fatalf("err = %v", err)
	}
}

func TestStatusMapping(t *testing.T) {
	cases := []struct {
		status int
		body   string
		kind   Kind
	}{
		{401, `{"error":{"message":"invalid x-api-key sk-ant-secret"}}`, KindKey},
		{403, `{}`, KindKey},
		{400, `{"error":{"code":400,"status":"INVALID_ARGUMENT","details":[{"reason":"API_KEY_INVALID"}]}}`, KindKey},
		{400, `{"error":{"message":"bad"}}`, KindUpstream},
		{402, `{}`, KindQuota},
		{429, `{}`, KindQuota},
		{404, `{}`, KindModel},
		{529, `{}`, KindBusy},
		{503, `{}`, KindBusy},
		{500, `{}`, KindUpstream},
	}
	for _, tc := range cases {
		for name, p := range map[string]func(string) Provider{
			"anthropic": func(b string) Provider { return Anthropic{BaseURL: b, Client: testClient()} },
			"openai":    func(b string) Provider { return OpenAI{BaseURL: b, Client: testClient()} },
			"gemini":    func(b string) Provider { return Gemini{BaseURL: b, Client: testClient()} },
		} {
			base, _ := fakeUpstream(t, tc.status, "application/json", tc.body)
			_, err := collect(t, p(base), "sk-ant-secret")
			if !IsKind(err, tc.kind) {
				t.Errorf("%s %d: err = %v, want kind %v", name, tc.status, err, tc.kind)
			}
			if err != nil && strings.Contains(err.Error(), "secret") {
				t.Errorf("%s %d: error leaks upstream body: %v", name, tc.status, err)
			}
		}
	}
}

func TestTimeoutMapsToVietnamese(t *testing.T) {
	block := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-block }))
	defer srv.Close()
	defer close(block)
	p := OpenAI{BaseURL: srv.URL, Client: Guard{AllowPrivate: true}.Client(50 * time.Millisecond)}
	_, err := collect(t, p, "k")
	if !IsKind(err, KindTimeout) || err.Error() != "Nhà cung cấp AI không trả lời kịp, hãy thử lại." {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), srv.URL) {
		t.Fatal("error leaks URL")
	}
}

func TestEmitErrorStopsStream(t *testing.T) {
	base, _ := fakeUpstream(t, 200, "text/event-stream", "data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\ndata: {\"choices\":[{\"delta\":{\"content\":\"b\"}}]}\n\n")
	stop := errors.New("client gone")
	n := 0
	err := OpenAI{BaseURL: base, Client: testClient()}.Stream(context.Background(), "k", sampleReq, func(string) error { n++; return stop })
	if !errors.Is(err, stop) || n != 1 {
		t.Fatalf("err = %v, n = %d", err, n)
	}
}

func TestErrorMessagesAreVietnamese(t *testing.T) {
	for _, k := range []Kind{KindKey, KindQuota, KindModel, KindTimeout, KindBusy, KindUpstream, KindNoKey, KindRate, KindBlocked} {
		msg := (&Error{Kind: k}).Error()
		if msg == "" || strings.Contains(msg, "%") {
			t.Errorf("kind %v: %q", k, msg)
		}
	}
}
