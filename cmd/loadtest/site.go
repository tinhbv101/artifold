package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"syscall"
	"time"
)

const (
	requestTimeout = 30 * time.Second
	sessionCookie  = "__Host-tp_session"
)

var errRemote = errors.New("the server is not on a loopback address; pass -allow-remote only for a copy you may overload")

type site struct {
	app    string
	client *http.Client
}

type statusError struct {
	code int
	body string
}

func (e *statusError) Error() string { return fmt.Sprintf("%d %s", e.code, e.body) }

func newSite(app string, allowRemote bool) *site {
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	if !allowRemote {
		dialer.Control = loopbackOnly
	}
	return &site{app: strings.TrimSuffix(app, "/"), client: &http.Client{
		Transport: &http.Transport{Proxy: nil, DialContext: dialer.DialContext, MaxIdleConns: 0, MaxIdleConnsPerHost: 1000, DisableCompression: true},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}}}
}

func loopbackOnly(_, address string, _ syscall.RawConn) error {
	a, err := netip.ParseAddrPort(address)
	if err != nil || !a.Addr().Unmap().IsLoopback() {
		return fmt.Errorf("%w (%s)", errRemote, address)
	}
	return nil
}

func (s *site) reachable(ctx context.Context) error {
	_, err := s.do(ctx, http.MethodGet, s.app+"/login", nil, nil)
	return err
}

func (s *site) do(ctx context.Context, method, url string, header map[string]string, body []byte) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	res, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, err
	}
	if res.StatusCode >= 300 {
		return nil, &statusError{res.StatusCode, string(b[:min(len(b), 300)])}
	}
	return b, nil
}

func (s *site) web(ctx context.Context, a account, path string, header map[string]string) ([]byte, error) {
	h := map[string]string{"Cookie": sessionCookie + "=" + a.Session, "Sec-Fetch-Site": "same-origin"}
	for k, v := range header {
		h[k] = v
	}
	return s.do(ctx, http.MethodGet, s.app+path, h, nil)
}

func (s *site) api(ctx context.Context, a account, method, path string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	return s.apiRaw(ctx, a, method, path, "application/json", body, out)
}

func (s *site) apiRaw(ctx context.Context, a account, method, path, contentType string, body []byte, out any) error {
	b, err := s.do(ctx, method, s.app+"/api/v1"+path, map[string]string{"Authorization": "Bearer " + a.Session, "Content-Type": contentType}, body)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	if out == nil || len(b) == 0 {
		return nil
	}
	return json.Unmarshal(b, out)
}

func (s *site) upload(ctx context.Context, a account, fields map[string]string, files map[string][]byte) (string, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			return "", err
		}
	}
	for name, data := range files {
		w, err := mw.CreateFormFile("files", name)
		if err != nil {
			return "", err
		}
		if _, err := w.Write(data); err != nil {
			return "", err
		}
	}
	if err := mw.Close(); err != nil {
		return "", err
	}
	var page struct{ ID string }
	err := s.apiRaw(ctx, a, http.MethodPost, "/pages", mw.FormDataContentType(), buf.Bytes(), &page)
	return page.ID, err
}
