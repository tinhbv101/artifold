package push

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeFCM serves the OAuth token endpoint and the send endpoint; reply decides each send's response.
type fakeFCM struct {
	mu     sync.Mutex
	t      *testing.T
	key    *rsa.PrivateKey
	srv    *httptest.Server
	tokens atomic.Int32
	reply  func(w http.ResponseWriter)
	// expiresIn is the token lifetime the fake reports; nil means 3600.
	expiresIn *int
	lastMsg   map[string]any
}

func newFakeFCM(t *testing.T) *fakeFCM {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeFCM{t: t, key: key}
	f.srv = httptest.NewTLSServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeFCM) serve(w http.ResponseWriter, r *http.Request) {
	t := f.t
	switch r.URL.Path {
	case "/token":
		if err := r.ParseForm(); err != nil || r.Form.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" {
			t.Errorf("token form = %v (%v)", r.Form, err)
		}
		parts := strings.Split(r.Form.Get("assertion"), ".")
		if len(parts) != 3 {
			t.Fatalf("assertion = %q", r.Form.Get("assertion"))
		}
		sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
		sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
		if err := rsa.VerifyPKCS1v15(&f.key.PublicKey, crypto.SHA256, sum[:], sig); err != nil {
			t.Errorf("RS256 signature: %v", err)
		}
		var hdr, claims map[string]any
		decodeSeg(t, parts[0], &hdr)
		decodeSeg(t, parts[1], &claims)
		if hdr["alg"] != "RS256" || hdr["typ"] != "JWT" {
			t.Errorf("jwt header = %v", hdr)
		}
		if claims["iss"] != "push@example.iam.gserviceaccount.com" || claims["aud"] != f.srv.URL+"/token" ||
			claims["scope"] != "https://www.googleapis.com/auth/firebase.messaging" ||
			claims["exp"].(float64)-claims["iat"].(float64) != 3600 {
			t.Errorf("jwt claims = %v", claims)
		}
		n := f.tokens.Add(1)
		w.Header().Set("Content-Type", "application/json")
		exp := 3600
		f.mu.Lock()
		if f.expiresIn != nil {
			exp = *f.expiresIn
		}
		f.mu.Unlock()
		fmt.Fprintf(w, `{"access_token":"at%c","expires_in":%d,"token_type":"Bearer"}`, '0'+n, exp)
	case "/v1/projects/proj-1/messages:send":
		if got, want := r.Header.Get("Authorization"), "Bearer at"+string(rune('0'+f.tokens.Load())); got != want {
			t.Errorf("Authorization = %q, want %q", got, want)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.lastMsg = body["message"].(map[string]any)
		if f.reply != nil {
			f.reply(w)
			return
		}
		io.WriteString(w, `{"name":"projects/proj-1/messages/1"}`)
	default:
		t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	}
}

func decodeSeg(t *testing.T, seg string, v any) {
	t.Helper()
	b, err := base64.RawURLEncoding.DecodeString(seg)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatal(err)
	}
}

func (f *fakeFCM) sender(t *testing.T, now func() time.Time) *FCM {
	der, err := x509.MarshalPKCS8PrivateKey(f.key)
	if err != nil {
		t.Fatal(err)
	}
	creds, _ := json.Marshal(map[string]string{
		"type": "service_account", "project_id": "proj-1", "client_email": "push@example.iam.gserviceaccount.com",
		"private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), "token_uri": f.srv.URL + "/token",
	})
	s, err := NewFCM(creds)
	if err != nil {
		t.Fatal(err)
	}
	s.base, s.client, s.now = f.srv.URL, f.srv.Client(), now
	return s
}

var testMsg = Message{Title: "Kế hoạch", Body: "Alice nhắc bạn", PageID: "pg1", Ref: "c7", Collapse: "pg1", Badge: 3}

func TestFCMSend(t *testing.T) {
	f := newFakeFCM(t)
	now := time.Unix(1_800_000_000, 0)
	s := f.sender(t, func() time.Time { return now })
	ctx := context.Background()
	dev := Device{ID: 1, Platform: "fcm", Token: "fcm-token-1"}
	if err := s.Send(ctx, dev, testMsg); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	m := f.lastMsg
	f.mu.Unlock()
	b, _ := json.Marshal(m)
	want := `{"android":{"notification":{"tag":"pg1"}},"data":{"page_id":"pg1","ref":"c7"},"notification":{"body":"Alice nhắc bạn","title":"Kế hoạch"},"token":"fcm-token-1"}`
	if string(b) != want {
		t.Errorf("message = %s\nwant      %s", b, want)
	}
	// Cached until 5 min before expiry.
	now = now.Add(54 * time.Minute)
	if err := s.Send(ctx, dev, testMsg); err != nil || f.tokens.Load() != 1 {
		t.Fatalf("second send: err %v, token fetches %d", err, f.tokens.Load())
	}
	now = now.Add(2 * time.Minute)
	if err := s.Send(ctx, dev, testMsg); err != nil || f.tokens.Load() != 2 {
		t.Fatalf("after expiry: err %v, token fetches %d", err, f.tokens.Load())
	}
}

func TestFCMErrors(t *testing.T) {
	f := newFakeFCM(t)
	s := f.sender(t, time.Now)
	for _, tc := range []struct {
		name                  string
		status                int
		body                  string
		invalid, temp, config bool
	}{
		{"unregistered", 404, `{"error":{"code":404,"status":"NOT_FOUND","details":[{"@type":"type.googleapis.com/google.firebase.fcm.v1.FcmError","errorCode":"UNREGISTERED"}]}}`, true, false, false},
		{"bad token", 400, `{"error":{"code":400,"status":"INVALID_ARGUMENT","message":"The registration token is not a valid FCM registration token","details":[{"@type":"type.googleapis.com/google.rpc.BadRequest","fieldViolations":[{"field":"message.token"}]}]}}`, true, false, false},
		{"bad payload", 400, `{"error":{"code":400,"status":"INVALID_ARGUMENT","message":"Invalid JSON payload","details":[{"@type":"type.googleapis.com/google.rpc.BadRequest","fieldViolations":[{"field":"message.data"}]}]}}`, false, false, false},
		{"bad token, FcmError after BadRequest", 400, `{"error":{"code":400,"status":"INVALID_ARGUMENT","details":[{"@type":"type.googleapis.com/google.rpc.BadRequest","fieldViolations":[{"field":"message.token"}]},{"@type":"type.googleapis.com/google.firebase.fcm.v1.FcmError","errorCode":"INVALID_ARGUMENT"}]}}`, true, false, false},
		{"bad token, FcmError before BadRequest", 400, `{"error":{"code":400,"status":"INVALID_ARGUMENT","details":[{"@type":"type.googleapis.com/google.firebase.fcm.v1.FcmError","errorCode":"INVALID_ARGUMENT"},{"@type":"type.googleapis.com/google.rpc.BadRequest","fieldViolations":[{"field":"message.token"}]}]}}`, true, false, false},
		{"unregistered then other detail", 404, `{"error":{"code":404,"status":"NOT_FOUND","details":[{"@type":"type.googleapis.com/google.firebase.fcm.v1.FcmError","errorCode":"UNREGISTERED"},{"@type":"type.googleapis.com/google.rpc.DebugInfo"}]}}`, true, false, false},
		{"sender id mismatch", 403, `{"error":{"code":403,"status":"PERMISSION_DENIED","details":[{"@type":"type.googleapis.com/google.firebase.fcm.v1.FcmError","errorCode":"SENDER_ID_MISMATCH"}]}}`, false, false, true},
		{"sender id mismatch with token violation", 403, `{"error":{"code":403,"status":"PERMISSION_DENIED","details":[{"@type":"type.googleapis.com/google.firebase.fcm.v1.FcmError","errorCode":"SENDER_ID_MISMATCH"},{"@type":"type.googleapis.com/google.rpc.BadRequest","fieldViolations":[{"field":"message.token"}]}]}}`, false, false, true},
		{"unavailable", 503, `{"error":{"code":503,"status":"UNAVAILABLE"}}`, false, true, false},
	} {
		f.mu.Lock()
		f.reply = func(w http.ResponseWriter) {
			w.WriteHeader(tc.status)
			io.WriteString(w, tc.body)
		}
		f.mu.Unlock()
		err := s.Send(context.Background(), Device{Platform: "fcm", Token: "secret-device-token"}, testMsg)
		if errors.Is(err, ErrInvalidToken) != tc.invalid || errors.Is(err, errTemporary) != tc.temp || errors.Is(err, errConfig) != tc.config {
			t.Errorf("%s: err = %v", tc.name, err)
		}
		if err != nil && strings.Contains(err.Error(), "secret-device-token") {
			t.Errorf("%s: error leaks the token: %v", tc.name, err)
		}
	}
}

func TestFCMTokenWithoutExpiryIsCachedBriefly(t *testing.T) {
	f := newFakeFCM(t)
	zero := 0
	f.expiresIn = &zero
	now := time.Unix(1_800_000_000, 0)
	s := f.sender(t, func() time.Time { return now })
	dev := Device{Platform: "fcm", Token: "t"}
	for _, step := range []struct {
		advance time.Duration
		fetches int32
	}{{0, 1}, {time.Minute, 1}, {5 * time.Minute, 2}} {
		now = now.Add(step.advance)
		if err := s.Send(context.Background(), dev, testMsg); err != nil {
			t.Fatal(err)
		}
		if got := f.tokens.Load(); got != step.fetches {
			t.Fatalf("after +%v: %d token fetches, want %d", step.advance, got, step.fetches)
		}
	}
}
