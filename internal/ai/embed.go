package ai

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// EmbedBatch is how many texts one embedding request carries; Gemini documents no batch limit, so it stays small.
	EmbedBatch   = 64
	maxEmbedBody = 32 << 20
	maxDims      = 8192
	embedTimeout = 2 * time.Minute
)

// Embedder turns texts into vectors, in input order; dims 0 keeps the model's own size.
type Embedder interface {
	Embed(ctx context.Context, key, model string, dims int, texts []string) ([][]float32, error)
}

type embedDefault struct {
	model string
	dims  int
}

var embedDefaults = map[string]embedDefault{
	"openai":     {"text-embedding-3-small", 512},
	"openrouter": {"openai/text-embedding-3-small", 512},
	"gemini":     {"gemini-embedding-2", 768},
	"custom":     {},
}

// EmbedDefault gives a provider's default embedding model and size; ok is false when it has no embeddings API.
func EmbedDefault(provider string) (model string, dims int, ok bool) {
	d, ok := embedDefaults[provider]
	return d.model, d.dims, ok
}

func postJSON(ctx context.Context, c *http.Client, endpoint string, header http.Header, body, out any) error {
	header.Set("Accept", "application/json")
	res, err := post(ctx, c, endpoint, header, body)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, maxEmbedBody+1))
	if err != nil {
		return mapTransport(ctx, err)
	}
	if len(b) > maxEmbedBody || json.Unmarshal(b, out) != nil {
		return &Error{Kind: KindUpstream}
	}
	return nil
}

func checkVectors(vs [][]float32, n int) error {
	if len(vs) != n {
		return &Error{Kind: KindUpstream}
	}
	for _, v := range vs {
		if len(v) == 0 || len(v) > maxDims || len(v) != len(vs[0]) {
			return &Error{Kind: KindUpstream}
		}
		for _, x := range v {
			if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) {
				return &Error{Kind: KindUpstream}
			}
		}
	}
	return nil
}

// OpenAIEmbed calls POST {BaseURL}/embeddings, which OpenAI, OpenRouter and OpenAI-compatible servers share.
type OpenAIEmbed struct {
	BaseURL string
	Client  *http.Client
}

func (p OpenAIEmbed) Embed(ctx context.Context, key, model string, dims int, texts []string) ([][]float32, error) {
	body := map[string]any{"model": model, "input": texts, "encoding_format": "float"}
	if dims > 0 {
		body["dimensions"] = dims
	}
	h := http.Header{}
	h.Set("Authorization", "Bearer "+key)
	var out struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := postJSON(ctx, p.Client, strings.TrimRight(p.BaseURL, "/")+"/embeddings", h, body, &out); err != nil {
		return nil, err
	}
	vs := make([][]float32, len(texts))
	for _, d := range out.Data {
		if d.Index < 0 || d.Index >= len(vs) || vs[d.Index] != nil {
			return nil, &Error{Kind: KindUpstream}
		}
		vs[d.Index] = d.Embedding
	}
	if len(out.Data) != len(texts) {
		return nil, &Error{Kind: KindUpstream}
	}
	return vs, checkVectors(vs, len(texts))
}

// GeminiEmbed calls models/{model}:batchEmbedContents; no taskType, which gemini-embedding-2 refuses.
type GeminiEmbed struct {
	BaseURL string
	Client  *http.Client
}

func (p GeminiEmbed) Embed(ctx context.Context, key, model string, dims int, texts []string) ([][]float32, error) {
	model = strings.TrimPrefix(model, "models/")
	if !geminiModel.MatchString(model) {
		return nil, &Error{Kind: KindModel}
	}
	type part struct {
		Text string `json:"text"`
	}
	type content struct {
		Parts []part `json:"parts"`
	}
	type config struct {
		Dims int `json:"outputDimensionality"`
	}
	type request struct {
		Model   string  `json:"model"`
		Content content `json:"content"`
		Config  *config `json:"embedContentConfig,omitempty"`
	}
	reqs := make([]request, len(texts))
	for i, t := range texts {
		reqs[i] = request{Model: "models/" + model, Content: content{[]part{{t}}}}
		if dims > 0 {
			reqs[i].Config = &config{dims}
		}
	}
	h := http.Header{}
	h.Set("x-goog-api-key", key)
	var out struct {
		Embeddings []struct {
			Values []float32 `json:"values"`
		} `json:"embeddings"`
	}
	endpoint := strings.TrimRight(p.BaseURL, "/") + "/v1beta/models/" + url.PathEscape(model) + ":batchEmbedContents"
	if err := postJSON(ctx, p.Client, endpoint, h, map[string]any{"requests": reqs}, &out); err != nil {
		return nil, err
	}
	vs := make([][]float32, len(out.Embeddings))
	for i, e := range out.Embeddings {
		vs[i] = e.Values
	}
	return vs, checkVectors(vs, len(texts))
}

func (s *Service) embedder(c Cred) (Embedder, error) {
	switch c.Provider {
	case "gemini":
		return GeminiEmbed{BaseURL: defaultBase["gemini"], Client: s.client}, nil
	case "openai", "openrouter":
		return OpenAIEmbed{BaseURL: defaultBase[c.Provider], Client: s.client}, nil
	case "custom":
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := s.guard.CheckURL(ctx, c.BaseURL); err != nil {
			return nil, err
		}
		return OpenAIEmbed{BaseURL: c.BaseURL, Client: s.client}, nil
	}
	return nil, inputErr("Nhà cung cấp này không có API nhúng văn bản.")
}

// Embed embeds texts in batches with uid's own key for provider; it skips the per-minute limit, so callers admit user requests with Begin.
func (s *Service) Embed(ctx context.Context, uid int64, provider, model string, texts []string) ([][]float32, error) {
	def, ok := embedDefaults[provider]
	if !ok {
		return nil, inputErr("Nhà cung cấp này không có API nhúng văn bản.")
	}
	if model == "" {
		model = def.model
	}
	if model == "" || !validModel(model) {
		return nil, inputErr("Hãy nhập tên mô hình nhúng.")
	}
	dims := 0
	if model == def.model {
		dims = def.dims
	}
	c, err := s.Store.Credential(ctx, uid, provider)
	if err != nil {
		return nil, err
	}
	e, err := s.NewEmbedder(c)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, embedTimeout)
	defer cancel()
	out := make([][]float32, 0, len(texts))
	for i := 0; i < len(texts); i += EmbedBatch {
		vs, err := e.Embed(ctx, c.Key, model, dims, texts[i:min(i+EmbedBatch, len(texts))])
		if err != nil {
			return nil, err
		}
		if len(out) > 0 && len(vs[0]) != len(out[0]) {
			return nil, &Error{Kind: KindUpstream}
		}
		out = append(out, vs...)
	}
	return out, nil
}
