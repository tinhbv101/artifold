package push

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const fcmScope = "https://www.googleapis.com/auth/firebase.messaging"

// FCM sends through the Firebase Cloud Messaging HTTP v1 API with a service account.
type FCM struct {
	project, email, tokenURI string
	key                      *rsa.PrivateKey

	base   string
	client *http.Client
	now    func() time.Time

	mu      sync.Mutex
	access  string
	expires time.Time
}

// NewFCM reads a service-account JSON; errors never quote the file.
func NewFCM(credentials []byte) (*FCM, error) {
	var c struct {
		ProjectID   string `json:"project_id"`
		ClientEmail string `json:"client_email"`
		PrivateKey  string `json:"private_key"`
		TokenURI    string `json:"token_uri"`
	}
	if json.Unmarshal(credentials, &c) != nil {
		return nil, errors.New("fcm credentials: not a JSON object")
	}
	if c.ProjectID == "" || c.ClientEmail == "" || c.TokenURI == "" {
		return nil, errors.New("fcm credentials: project_id, client_email and token_uri are required")
	}
	k, err := parsePKCS8(c.PrivateKey)
	if err != nil {
		return nil, fmt.Errorf("fcm credentials: %w", err)
	}
	rk, ok := k.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("fcm credentials: private_key is not RSA")
	}
	return &FCM{project: c.ProjectID, email: c.ClientEmail, tokenURI: c.TokenURI, key: rk,
		base: "https://fcm.googleapis.com", client: &http.Client{}, now: time.Now}, nil
}

func parsePKCS8(s string) (any, error) {
	b, _ := pem.Decode([]byte(s))
	if b == nil {
		return nil, errors.New("private key is not PEM")
	}
	k, err := x509.ParsePKCS8PrivateKey(b.Bytes)
	if err != nil {
		return nil, errors.New("private key is not PKCS#8")
	}
	return k, nil
}

func (f *FCM) Send(ctx context.Context, d Device, m Message) error {
	tok, err := f.token(ctx)
	if err != nil {
		return err
	}
	type note struct {
		Title string `json:"title"`
		Body  string `json:"body"`
	}
	type tag struct {
		Tag string `json:"tag"`
	}
	data := map[string]string{"page_id": m.PageID, "ref": m.Ref}
	msg := map[string]any{
		"token":        d.Token,
		"notification": note{m.Title, m.Body},
		"data":         data,
		"android":      map[string]any{"notification": tag{m.Collapse}},
	}
	if m.Kind != "" {
		data["kind"] = m.Kind
	}
	if m.actionable() {
		delete(msg, "notification")
		msg["android"] = map[string]any{"priority": "HIGH"}
		data["title"], data["body"] = m.Title, m.Body
		if m.Round > 0 {
			data["round"] = strconv.Itoa(m.Round)
		}
		if m.Card != "" {
			data["card"] = m.Card
		}
	}
	body, err := json.Marshal(map[string]any{"message": msg})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.base+"/v1/projects/"+url.PathEscape(f.project)+"/messages:send", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	res, err := f.client.Do(req)
	if err != nil {
		return transportErr(err)
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusOK {
		return nil
	}
	if res.StatusCode == http.StatusUnauthorized {
		f.mu.Lock()
		f.access = ""
		f.mu.Unlock()
		return fmt.Errorf("%w: fcm 401", errTemporary)
	}
	var e struct {
		Error struct {
			Status  string
			Details []struct {
				ErrorCode       string
				FieldViolations []struct{ Field string }
			}
		}
	}
	_ = json.NewDecoder(res.Body).Decode(&e)
	code, invalid, config := e.Error.Status, false, false
	for _, dt := range e.Error.Details {
		switch dt.ErrorCode {
		case "":
		case "UNREGISTERED":
			code, invalid = dt.ErrorCode, true
		case "SENDER_ID_MISMATCH":
			code, config = dt.ErrorCode, true
		default:
			code = dt.ErrorCode
		}
		for _, v := range dt.FieldViolations {
			invalid = invalid || v.Field == "message.token"
		}
	}
	// A wrong Firebase project wins over a token complaint, so no device is pruned for it.
	if config {
		return fmt.Errorf("%w: fcm %d %s", errConfig, res.StatusCode, code)
	}
	if invalid {
		return fmt.Errorf("%w: fcm %d %s", ErrInvalidToken, res.StatusCode, code)
	}
	err = fmt.Errorf("fcm %d %s", res.StatusCode, code)
	if res.StatusCode >= 500 {
		err = fmt.Errorf("%w: %w", errTemporary, err)
	}
	return err
}

// token returns a cached OAuth access token, fetching a new one within 5 minutes of expiry.
func (f *FCM) token(ctx context.Context) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.now()
	if f.access != "" && now.Before(f.expires.Add(-5*time.Minute)) {
		return f.access, nil
	}
	claims := map[string]any{"iss": f.email, "scope": fcmScope, "aud": f.tokenURI, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix()}
	assertion, err := signJWT(map[string]string{"alg": "RS256", "typ": "JWT"}, claims, func(sum []byte) ([]byte, error) {
		return rsa.SignPKCS1v15(rand.Reader, f.key, crypto.SHA256, sum)
	})
	if err != nil {
		return "", err
	}
	form := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {assertion}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.tokenURI, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := f.client.Do(req)
	if err != nil {
		return "", transportErr(err)
	}
	defer res.Body.Close()
	var t struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
		Error       string `json:"error"`
	}
	_ = json.NewDecoder(res.Body).Decode(&t)
	if res.StatusCode != http.StatusOK || t.AccessToken == "" {
		err := fmt.Errorf("fcm oauth %d %s", res.StatusCode, t.Error)
		if res.StatusCode >= 500 {
			err = fmt.Errorf("%w: %w", errTemporary, err)
		}
		return "", err
	}
	lifetime := time.Duration(t.ExpiresIn) * time.Second
	if t.ExpiresIn <= 0 {
		lifetime = 10 * time.Minute // unknown lifetime: reuse for 5 min, given the 5 min refresh margin
	}
	f.access, f.expires = t.AccessToken, now.Add(lifetime)
	return f.access, nil
}

// signJWT encodes header and claims and signs their SHA-256 digest with sign.
func signJWT(header, claims any, sign func(sum []byte) ([]byte, error)) (string, error) {
	h, err := json.Marshal(header)
	if err != nil {
		return "", err
	}
	c, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	input := b64(h) + "." + b64(c)
	sum := sha256.Sum256([]byte(input))
	sig, err := sign(sum[:])
	if err != nil {
		return "", err
	}
	return input + "." + b64(sig), nil
}
