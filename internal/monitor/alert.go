package monitor

import (
	"bytes"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"sync"
	"time"
)

const (
	alertEvery   = time.Hour
	alertTimeout = 10 * time.Second
)

// Alerter posts {"text": ...} to a webhook, at most once per kind per hour; a nil Alerter or empty URL sends nothing.
type Alerter struct {
	url, label string
	now        func() time.Time
	client     *http.Client

	mu   sync.Mutex
	sent map[string]time.Time
	wg   sync.WaitGroup
}

// NewAlerter prefixes every message with label so several servers can share one channel.
func NewAlerter(webhook, label string, now func() time.Time) *Alerter {
	return &Alerter{url: webhook, label: label, now: now, client: &http.Client{Timeout: alertTimeout}, sent: map[string]time.Time{}}
}

// Alert sends text in the background unless kind was sent within the last hour; it reports whether it sent.
func (a *Alerter) Alert(kind, text string) bool {
	if a == nil || a.url == "" {
		return false
	}
	a.mu.Lock()
	now := a.now()
	if last, ok := a.sent[kind]; ok && now.Sub(last) < alertEvery {
		a.mu.Unlock()
		return false
	}
	a.sent[kind] = now
	a.mu.Unlock()
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		if err := a.post("[" + a.label + "] " + text); err != nil {
			log.Printf("alert %s: %v", kind, err)
		}
	}()
	return true
}

// Wait blocks until every alert started so far has been sent or failed.
func (a *Alerter) Wait() {
	if a != nil {
		a.wg.Wait()
	}
}

func (a *Alerter) post(text string) error {
	body, err := json.Marshal(map[string]string{"text": text})
	if err != nil {
		return err
	}
	res, err := a.client.Post(a.url, "application/json", bytes.NewReader(body))
	if ue, ok := errors.AsType[*url.Error](err); ok {
		return ue.Err
	}
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		return errors.New("webhook answered " + res.Status)
	}
	return nil
}
