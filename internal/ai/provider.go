// Package ai calls LLM providers with each user's own key: Anthropic Messages, OpenAI-compatible Chat Completions and Gemini.
package ai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

type Message struct {
	Role string
	Text string
}

type Request struct {
	Model     string
	System    string
	Messages  []Message
	MaxTokens int
}

// Provider streams a completion, calling emit with each text piece; an emit error stops the stream and is returned.
type Provider interface {
	Stream(ctx context.Context, key string, req Request, emit func(string) error) error
}

const (
	anthropicVersion = "2026-10-21"
	maxSSELine       = 1 << 20
	maxErrBody       = 16 << 10
)

func post(ctx context.Context, c *http.Client, endpoint string, header http.Header, body any) (*http.Response, error) {
	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(b))
	if err != nil {
		return nil, &Error{Kind: KindUpstream}
	}
	req.Header = header
	req.Header.Set("Content-Type", "application/json")
	if req.Header.Get("Accept") == "" {
		req.Header.Set("Accept", "text/event-stream")
	}
	res, err := c.Do(req)
	if err != nil {
		return nil, mapTransport(ctx, err)
	}
	if res.StatusCode != http.StatusOK {
		defer res.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(res.Body, maxErrBody))
		return nil, statusError(res.StatusCode, b)
	}
	return res, nil
}

// readSSE calls fn for each event with its name and joined data lines; comment lines are skipped.
func readSSE(ctx context.Context, r io.Reader, fn func(event, data string) (bool, error)) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), maxSSELine)
	var event string
	var data []string
	flush := func() (bool, error) {
		if len(data) == 0 {
			event = ""
			return false, nil
		}
		stop, err := fn(event, strings.Join(data, "\n"))
		event, data = "", nil
		return stop, err
	}
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			if stop, err := flush(); stop || err != nil {
				return err
			}
		case strings.HasPrefix(line, ":"):
		case strings.HasPrefix(line, "event:"):
			event = strings.TrimSpace(line[len("event:"):])
		case strings.HasPrefix(line, "data:"):
			data = append(data, strings.TrimPrefix(line[len("data:"):], " "))
		}
	}
	if err := sc.Err(); err != nil {
		return mapTransport(ctx, err)
	}
	_, err := flush()
	return err
}

type Anthropic struct {
	BaseURL string
	Client  *http.Client
}

func (p Anthropic) Stream(ctx context.Context, key string, req Request, emit func(string) error) error {
	type msg struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	msgs := make([]msg, 0, len(req.Messages))
	for _, m := range req.Messages {
		msgs = append(msgs, msg{m.Role, m.Text})
	}
	body := map[string]any{"model": req.Model, "max_tokens": req.MaxTokens, "messages": msgs, "stream": true}
	if req.System != "" {
		body["system"] = req.System
	}
	h := http.Header{}
	h.Set("x-api-key", key)
	h.Set("anthropic-version", anthropicVersion)
	res, err := post(ctx, p.Client, strings.TrimRight(p.BaseURL, "/")+"/v1/messages", h, body)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	return readSSE(ctx, res.Body, func(_, data string) (bool, error) {
		var ev struct {
			Type  string `json:"type"`
			Delta struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"delta"`
			Error struct {
				Type string `json:"type"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(data), &ev) != nil {
			return false, nil
		}
		switch ev.Type {
		case "content_block_delta":
			if ev.Delta.Type == "text_delta" && ev.Delta.Text != "" {
				return false, emit(ev.Delta.Text)
			}
		case "error":
			return true, streamError(ev.Error.Type, 0)
		case "message_stop":
			return true, nil
		}
		return false, nil
	})
}

// OpenAI speaks Chat Completions; OpenRouter and custom OpenAI-compatible servers use it with their own BaseURL (ending in /v1).
type OpenAI struct {
	BaseURL string
	Client  *http.Client
	Header  http.Header
}

func (p OpenAI) Stream(ctx context.Context, key string, req Request, emit func(string) error) error {
	type msg struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	msgs := make([]msg, 0, len(req.Messages)+1)
	if req.System != "" {
		msgs = append(msgs, msg{"system", req.System})
	}
	for _, m := range req.Messages {
		msgs = append(msgs, msg{m.Role, m.Text})
	}
	h := p.Header.Clone()
	if h == nil {
		h = http.Header{}
	}
	h.Set("Authorization", "Bearer "+key)
	body := map[string]any{"model": req.Model, "messages": msgs, "stream": true, "max_completion_tokens": req.MaxTokens}
	res, err := post(ctx, p.Client, strings.TrimRight(p.BaseURL, "/")+"/chat/completions", h, body)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	return readSSE(ctx, res.Body, func(_, data string) (bool, error) {
		if data == "[DONE]" {
			return true, nil
		}
		var ev struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
			Error *struct {
				Type string          `json:"type"`
				Code json.RawMessage `json:"code"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(data), &ev) != nil {
			return false, nil
		}
		if ev.Error != nil {
			var code int
			var scode string
			if json.Unmarshal(ev.Error.Code, &code) != nil && json.Unmarshal(ev.Error.Code, &scode) == nil {
				ev.Error.Type = scode
			}
			return true, streamError(ev.Error.Type, code)
		}
		for _, c := range ev.Choices {
			if c.Delta.Content != "" {
				if err := emit(c.Delta.Content); err != nil {
					return true, err
				}
			}
		}
		return false, nil
	})
}

type Gemini struct {
	BaseURL string
	Client  *http.Client
}

var geminiModel = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)

func (p Gemini) Stream(ctx context.Context, key string, req Request, emit func(string) error) error {
	model := strings.TrimPrefix(req.Model, "models/")
	if !geminiModel.MatchString(model) {
		return &Error{Kind: KindModel}
	}
	type part struct {
		Text string `json:"text"`
	}
	type content struct {
		Role  string `json:"role,omitempty"`
		Parts []part `json:"parts"`
	}
	contents := make([]content, 0, len(req.Messages))
	for _, m := range req.Messages {
		role := "user"
		if m.Role == "assistant" {
			role = "model"
		}
		contents = append(contents, content{role, []part{{m.Text}}})
	}
	body := map[string]any{"contents": contents, "generationConfig": map[string]any{"maxOutputTokens": req.MaxTokens}}
	if req.System != "" {
		body["systemInstruction"] = content{Parts: []part{{req.System}}}
	}
	h := http.Header{}
	h.Set("x-goog-api-key", key)
	endpoint := strings.TrimRight(p.BaseURL, "/") + "/v1beta/models/" + url.PathEscape(model) + ":streamGenerateContent?alt=sse"
	res, err := post(ctx, p.Client, endpoint, h, body)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	return readSSE(ctx, res.Body, func(_, data string) (bool, error) {
		var ev struct {
			Candidates []struct {
				Content struct {
					Parts []part `json:"parts"`
				} `json:"content"`
			} `json:"candidates"`
			Error *struct {
				Code   int    `json:"code"`
				Status string `json:"status"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(data), &ev) != nil {
			return false, nil
		}
		if ev.Error != nil {
			return true, streamError(ev.Error.Status, ev.Error.Code)
		}
		for _, c := range ev.Candidates[:min(1, len(ev.Candidates))] {
			for _, pt := range c.Content.Parts {
				if pt.Text != "" {
					if err := emit(pt.Text); err != nil {
						return true, err
					}
				}
			}
		}
		return false, nil
	})
}
