// Package notion talks to the Notion API on behalf of a user's integration token.
package notion

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	notionVersion = "2026-03-11"
	pageSize      = 100
	maxRetryWait  = 5 * time.Second
)

// maxBody caps a success body; a var so tests can lower it.
var maxBody int64 = 16 << 20

var ErrAmbiguous = errors.New("database has several data sources; give the data source id")

// APIError keeps only Notion's status and code; the message may echo request data.
type APIError struct {
	Status int
	Code   string
}

func (e *APIError) Error() string { return fmt.Sprintf("notion: %d %s", e.Status, e.Code) }

type Client struct {
	BaseURL string
	HTTP    *http.Client
}

func New() *Client { return &Client{BaseURL: "https://api.notion.com"} }

type Row struct {
	ID             string         `json:"id"`
	URL            string         `json:"url"`
	CreatedTime    string         `json:"created_time"`
	LastEditedTime string         `json:"last_edited_time"`
	Props          map[string]any `json:"props"`
}

func (c *Client) Me(ctx context.Context, token string) (string, error) {
	var me struct {
		Bot struct {
			WorkspaceName string `json:"workspace_name"`
		} `json:"bot"`
	}
	err := c.do(ctx, token, http.MethodGet, "/v1/users/me", nil, nil, &me)
	return me.Bot.WorkspaceName, err
}

// Resolve accepts a data source or database ref and returns the data source id and title.
func (c *Client) Resolve(ctx context.Context, token, ref string) (string, string, error) {
	id, err := ParseRef(ref)
	if err != nil {
		return "", "", err
	}
	var ds struct {
		ID    string `json:"id"`
		Title []any  `json:"title"`
	}
	err = c.do(ctx, token, http.MethodGet, "/v1/data_sources/"+id, nil, nil, &ds)
	if err == nil {
		return normalize(ds.ID), plainText(ds.Title), nil
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusNotFound {
		return "", "", err
	}
	var db struct {
		DataSources []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"data_sources"`
	}
	if dbErr := c.do(ctx, token, http.MethodGet, "/v1/databases/"+id, nil, nil, &db); dbErr != nil {
		return "", "", dbErr
	}
	switch len(db.DataSources) {
	case 0:
		return "", "", err
	case 1:
		return normalize(db.DataSources[0].ID), db.DataSources[0].Name, nil
	}
	return "", "", ErrAmbiguous
}

// Query fetches up to maxRows rows, following cursors; truncated reports rows left unfetched.
func (c *Client) Query(ctx context.Context, token, dsID string, props []string, maxRows int) ([]Row, bool, error) {
	if !bareID.MatchString(dsID) {
		return nil, false, errBadRef
	}
	if maxRows <= 0 {
		return nil, false, errors.New("notion: maxRows must be positive")
	}
	var q url.Values
	if len(props) > 0 {
		q = url.Values{"filter_properties": props}
	}
	rows := []Row{}
	size := min(pageSize, maxRows)
	body := map[string]any{"page_size": size}
	for {
		var res struct {
			Results    []queryPage `json:"results"`
			HasMore    bool        `json:"has_more"`
			NextCursor string      `json:"next_cursor"`
		}
		if err := c.do(ctx, token, http.MethodPost, "/v1/data_sources/"+normalize(dsID)+"/query", q, body, &res); err != nil {
			return nil, false, err
		}
		for _, p := range res.Results {
			if len(rows) == maxRows {
				return rows, true, nil
			}
			rows = append(rows, p.row())
		}
		// An empty page or a repeated cursor would loop forever; treat it as the end.
		if !res.HasMore || res.NextCursor == "" || len(res.Results) == 0 || res.NextCursor == body["start_cursor"] {
			return rows, false, nil
		}
		if len(rows) >= maxRows {
			return rows, true, nil
		}
		body = map[string]any{"page_size": size, "start_cursor": res.NextCursor}
	}
}

type queryPage struct {
	ID             string                    `json:"id"`
	URL            string                    `json:"url"`
	CreatedTime    string                    `json:"created_time"`
	LastEditedTime string                    `json:"last_edited_time"`
	Properties     map[string]map[string]any `json:"properties"`
}

func (p queryPage) row() Row {
	props := make(map[string]any, len(p.Properties))
	for name, v := range p.Properties {
		props[name] = Flatten(v)
	}
	return Row{ID: p.ID, URL: p.URL, CreatedTime: p.CreatedTime, LastEditedTime: p.LastEditedTime, Props: props}
}

// do sends one API call, retrying once on 429, and decodes a 2xx body into out.
func (c *Client) do(ctx context.Context, token, method, path string, q url.Values, body, out any) error {
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return err
		}
	}
	for attempt := 0; ; attempt++ {
		resp, err := c.send(ctx, token, method, path, q, payload)
		if err != nil {
			return err
		}
		if resp.StatusCode == http.StatusTooManyRequests && attempt == 0 {
			wait := retryAfter(resp.Header.Get("Retry-After"))
			resp.Body.Close()
			if err := sleep(ctx, wait); err != nil {
				return err
			}
			continue
		}
		defer resp.Body.Close()
		if resp.StatusCode/100 != 2 {
			var e struct {
				Code string `json:"code"`
			}
			json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&e)
			return &APIError{Status: resp.StatusCode, Code: e.Code}
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(out); err != nil {
			return fmt.Errorf("notion: decode response: %w", err)
		}
		return nil
	}
}

func (c *Client) send(ctx context.Context, token, method, path string, q url.Values, payload []byte) (*http.Response, error) {
	u := strings.TrimRight(c.BaseURL, "/") + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	var body io.Reader
	if payload != nil {
		body = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Notion-Version", notionVersion)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	return hc.Do(req)
}

func retryAfter(h string) time.Duration {
	n, err := strconv.Atoi(strings.TrimSpace(h))
	if err != nil || n < 0 {
		return 0
	}
	// Clamp seconds before converting so a huge value cannot overflow.
	return time.Duration(min(n, int(maxRetryWait/time.Second))) * time.Second
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
