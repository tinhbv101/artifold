package push

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"time"
)

// APNs sends through Apple's HTTP/2 provider API with a token-based (.p8) key.
type APNs struct {
	key                *ecdsa.PrivateKey
	keyID, team, topic string

	hosts  map[string]string // by device platform
	client *http.Client
	now    func() time.Time

	mu     sync.Mutex
	jwt    string
	issued time.Time
}

// NewAPNs parses a .p8 key; errors never quote the file.
func NewAPNs(p8 []byte, keyID, teamID, topic string) (*APNs, error) {
	k, err := parsePKCS8(string(p8))
	if err != nil {
		return nil, fmt.Errorf("apns key: %w", err)
	}
	ek, ok := k.(*ecdsa.PrivateKey)
	if !ok || ek.Curve != elliptic.P256() {
		return nil, errors.New("apns key: not a P-256 EC key")
	}
	return &APNs{key: ek, keyID: keyID, team: teamID, topic: topic,
		hosts:  map[string]string{"apns": "https://api.push.apple.com", "apns_sandbox": "https://api.sandbox.push.apple.com"},
		client: &http.Client{}, now: time.Now}, nil
}

func (a *APNs) Send(ctx context.Context, d Device, m Message) error {
	host, ok := a.hosts[d.Platform]
	if !ok {
		return fmt.Errorf("apns: unknown platform %q", d.Platform)
	}
	tok, err := a.token()
	if err != nil {
		return err
	}
	type alert struct {
		Title string `json:"title"`
		Body  string `json:"body"`
	}
	type aps struct {
		Alert    alert  `json:"alert"`
		Sound    string `json:"sound"`
		Badge    int    `json:"badge"`
		Category string `json:"category,omitempty"`
	}
	category := ""
	switch {
	case m.Round > 0:
		category = "REVIEW_REQUEST"
	case m.Card != "":
		category = "TASK"
	}
	body, err := json.Marshal(struct {
		APS    aps    `json:"aps"`
		PageID string `json:"page_id"`
		Ref    string `json:"ref"`
		Kind   string `json:"kind,omitempty"`
		Round  int    `json:"round,omitempty"`
		Card   string `json:"card,omitempty"`
	}{aps{alert{m.Title, m.Body}, "default", m.Badge, category}, m.PageID, m.Ref, m.Kind, m.Round, m.Card})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, host+"/3/device/"+url.PathEscape(d.Token), bytes.NewReader(body))
	if err != nil {
		return errors.New("apns: bad request")
	}
	req.Header.Set("Authorization", "bearer "+tok)
	req.Header.Set("apns-topic", a.topic)
	req.Header.Set("apns-push-type", "alert")
	req.Header.Set("apns-collapse-id", m.Collapse)
	res, err := a.client.Do(req)
	if err != nil {
		return transportErr(err)
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusOK {
		return nil
	}
	var e struct{ Reason string }
	_ = json.NewDecoder(res.Body).Decode(&e)
	err = fmt.Errorf("apns %d %s", res.StatusCode, e.Reason)
	switch {
	case res.StatusCode == http.StatusGone, res.StatusCode == http.StatusBadRequest && (e.Reason == "BadDeviceToken" || e.Reason == "Unregistered"):
		return fmt.Errorf("%w: %w", ErrInvalidToken, err)
	case e.Reason == "DeviceTokenNotForTopic":
		return fmt.Errorf("%w: %w", errConfig, err)
	case res.StatusCode == http.StatusForbidden && e.Reason == "ExpiredProviderToken":
		a.mu.Lock()
		a.jwt = ""
		a.mu.Unlock()
		return fmt.Errorf("%w: %w", errTemporary, err)
	case res.StatusCode >= 500:
		return fmt.Errorf("%w: %w", errTemporary, err)
	}
	return err
}

// token returns the provider token, re-signed every 50 minutes (Apple rejects ones older than an hour).
func (a *APNs) token() (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	if a.jwt != "" && now.Sub(a.issued) < 50*time.Minute {
		return a.jwt, nil
	}
	t, err := signJWT(map[string]string{"alg": "ES256", "kid": a.keyID}, map[string]any{"iss": a.team, "iat": now.Unix()},
		func(sum []byte) ([]byte, error) {
			r, s, err := ecdsa.Sign(rand.Reader, a.key, sum)
			if err != nil {
				return nil, err
			}
			// JWS wants fixed-size r||s, not ASN.1.
			sig := make([]byte, 64)
			r.FillBytes(sig[:32])
			s.FillBytes(sig[32:])
			return sig, nil
		})
	if err != nil {
		return "", err
	}
	a.jwt, a.issued = t, now
	return t, nil
}
