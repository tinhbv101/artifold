package ai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestOpenAIEmbedRequestAndOrder(t *testing.T) {
	base, c := fakeUpstream(t, 200, "application/json",
		`{"object":"list","data":[{"index":1,"embedding":[0,1]},{"index":0,"embedding":[1,0]}],"model":"m"}`)
	got, err := OpenAIEmbed{BaseURL: base + "/v1", Client: testClient()}.Embed(context.Background(), "sk-e", "text-embedding-3-small", 512, []string{"a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	if c.path != "/v1/embeddings" || c.header.Get("Authorization") != "Bearer sk-e" {
		t.Fatalf("path %q auth %q", c.path, c.header.Get("Authorization"))
	}
	if c.body["model"] != "text-embedding-3-small" || c.body["dimensions"] != float64(512) || c.body["encoding_format"] != "float" {
		t.Fatalf("body %v", c.body)
	}
	if in, _ := c.body["input"].([]any); len(in) != 2 || in[0] != "a" || in[1] != "b" {
		t.Fatalf("input %v", c.body["input"])
	}
	if len(got) != 2 || got[0][0] != 1 || got[1][1] != 1 {
		t.Fatalf("vectors not in input order: %v", got)
	}
}

func TestOpenAIEmbedOmitsZeroDims(t *testing.T) {
	base, c := fakeUpstream(t, 200, "application/json", `{"data":[{"index":0,"embedding":[1,0]}]}`)
	if _, err := (OpenAIEmbed{BaseURL: base, Client: testClient()}).Embed(context.Background(), "k", "m", 0, []string{"a"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.body["dimensions"]; ok {
		t.Fatalf("dimensions sent: %v", c.body)
	}
}

func TestGeminiEmbedRequest(t *testing.T) {
	base, c := fakeUpstream(t, 200, "application/json", `{"embeddings":[{"values":[1,0]},{"values":[0,1]}]}`)
	got, err := GeminiEmbed{BaseURL: base, Client: testClient()}.Embed(context.Background(), "g-key", "gemini-embedding-2", 768, []string{"x", "y"})
	if err != nil {
		t.Fatal(err)
	}
	if c.path != "/v1beta/models/gemini-embedding-2:batchEmbedContents" || c.header.Get("x-goog-api-key") != "g-key" {
		t.Fatalf("path %q key %q", c.path, c.header.Get("x-goog-api-key"))
	}
	reqs, _ := c.body["requests"].([]any)
	if len(reqs) != 2 {
		t.Fatalf("requests %v", c.body)
	}
	r0 := reqs[0].(map[string]any)
	parts := r0["content"].(map[string]any)["parts"].([]any)
	if r0["model"] != "models/gemini-embedding-2" || parts[0].(map[string]any)["text"] != "x" || r0["outputDimensionality"] != nil {
		t.Fatalf("request %v", r0)
	}
	if cfg, _ := r0["embedContentConfig"].(map[string]any); cfg["outputDimensionality"] != float64(768) || cfg["taskType"] != nil {
		t.Fatalf("request %v", r0)
	}
	if _, ok := r0["taskType"]; ok {
		t.Fatal("taskType must not be sent")
	}
	if len(got) != 2 || got[1][1] != 1 {
		t.Fatalf("got %v", got)
	}
}

func TestGeminiEmbedRejectsBadModel(t *testing.T) {
	_, err := GeminiEmbed{BaseURL: "http://x", Client: testClient()}.Embed(context.Background(), "k", "../x", 0, []string{"a"})
	if !IsKind(err, KindModel) {
		t.Fatalf("err %v", err)
	}
}

func TestEmbedRejectsMalformedResponses(t *testing.T) {
	cases := map[string]string{
		"count":   `{"data":[{"index":0,"embedding":[1,0]}]}`,
		"dims":    `{"data":[{"index":0,"embedding":[1,0]},{"index":1,"embedding":[1]}]}`,
		"empty":   `{"data":[{"index":0,"embedding":[]},{"index":1,"embedding":[]}]}`,
		"index":   `{"data":[{"index":0,"embedding":[1,0]},{"index":0,"embedding":[1,0]}]}`,
		"notjson": `nope`,
	}
	for name, reply := range cases {
		base, _ := fakeUpstream(t, 200, "application/json", reply)
		if _, err := (OpenAIEmbed{BaseURL: base, Client: testClient()}).Embed(context.Background(), "k", "m", 0, []string{"a", "b"}); !IsKind(err, KindUpstream) {
			t.Errorf("%s: err %v", name, err)
		}
	}
}

func TestEmbedMapsStatus(t *testing.T) {
	base, _ := fakeUpstream(t, 401, "application/json", `{"error":{"message":"bad key sk-secret"}}`)
	_, err := OpenAIEmbed{BaseURL: base, Client: testClient()}.Embed(context.Background(), "k", "m", 0, []string{"a"})
	if !IsKind(err, KindKey) || strings.Contains(err.Error(), "sk-secret") {
		t.Fatalf("err %v", err)
	}
}

type batchServer struct {
	mu    sync.Mutex
	sizes []int
}

func TestServiceEmbedBatchesAndUsesTheChosenKey(t *testing.T) {
	bs := &batchServer{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Input []string `json:"input"`
		}
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &body)
		bs.mu.Lock()
		bs.sizes = append(bs.sizes, len(body.Input))
		bs.mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer sk-openai-user-1" {
			w.WriteHeader(401)
			return
		}
		out := map[string]any{}
		var data []map[string]any
		for i := range body.Input {
			data = append(data, map[string]any{"index": i, "embedding": []float64{float64(i), 1}})
		}
		out["data"] = data
		json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(srv.Close)
	s, st := testService(t, &fakeProvider{})
	ctx := context.Background()
	st.Save(ctx, 1, "anthropic", "sk-ant-user-1111", "", "")
	st.Save(ctx, 1, "openai", "sk-openai-user-1", "", "")
	var seen []Cred
	s.NewEmbedder = func(c Cred) (Embedder, error) {
		seen = append(seen, c)
		return OpenAIEmbed{BaseURL: srv.URL, Client: testClient()}, nil
	}
	texts := make([]string, EmbedBatch+5)
	for i := range texts {
		texts[i] = "t"
	}
	got, err := s.Embed(ctx, 1, "openai", "", texts)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(texts) || got[EmbedBatch][0] != 0 {
		t.Fatalf("got %d vectors", len(got))
	}
	if len(bs.sizes) != 2 || bs.sizes[0] != EmbedBatch || bs.sizes[1] != 5 {
		t.Fatalf("batches %v", bs.sizes)
	}
	if len(seen) != 1 || seen[0].Provider != "openai" {
		t.Fatalf("creds %v", seen)
	}
}

func TestEmbedDefaults(t *testing.T) {
	if m, d, ok := EmbedDefault("openai"); !ok || m != "text-embedding-3-small" || d != 512 {
		t.Fatalf("openai %q %d %v", m, d, ok)
	}
	if _, _, ok := EmbedDefault("anthropic"); ok {
		t.Fatal("anthropic has no embeddings API")
	}
	if m, _, ok := EmbedDefault("custom"); !ok || m != "" {
		t.Fatalf("custom %q %v", m, ok)
	}
	s, st := testService(t, &fakeProvider{})
	ctx := context.Background()
	st.Save(ctx, 1, "anthropic", "sk-ant-user-1111", "", "")
	if _, err := s.Embed(ctx, 1, "anthropic", "", []string{"a"}); !IsKind(err, KindInput) {
		t.Fatalf("anthropic embed err %v", err)
	}
	if _, err := s.Embed(ctx, 1, "openai", "", []string{"a"}); !IsKind(err, KindNoKey) {
		t.Fatalf("missing key err %v", err)
	}
}
