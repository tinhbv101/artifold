package push

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type apnsHit struct {
	host, path, auth, topic, pushType, collapse string
	body                                        string
}

type fakeAPNs struct {
	mu         sync.Mutex
	key        *ecdsa.PrivateKey
	prod, sbx  *httptest.Server
	hits       []apnsHit
	status     int
	reasonBody string
}

func newFakeAPNs(t *testing.T) *fakeAPNs {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeAPNs{key: key}
	start := func(name string) *httptest.Server {
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.ProtoMajor != 2 {
				t.Errorf("APNs needs HTTP/2, got %s", r.Proto)
			}
			b, _ := io.ReadAll(r.Body)
			f.mu.Lock()
			defer f.mu.Unlock()
			f.hits = append(f.hits, apnsHit{name, r.URL.EscapedPath(), r.Header.Get("Authorization"), r.Header.Get("apns-topic"),
				r.Header.Get("apns-push-type"), r.Header.Get("apns-collapse-id"), string(b)})
			if f.status != 0 {
				w.WriteHeader(f.status)
				io.WriteString(w, f.reasonBody)
			}
		}))
		srv.EnableHTTP2 = true
		srv.StartTLS()
		t.Cleanup(srv.Close)
		return srv
	}
	f.prod, f.sbx = start("prod"), start("sandbox")
	return f
}

func (f *fakeAPNs) snapshot() []apnsHit {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]apnsHit(nil), f.hits...)
}

func (f *fakeAPNs) sender(t *testing.T, now func() time.Time) *APNs {
	der, err := x509.MarshalPKCS8PrivateKey(f.key)
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewAPNs(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), "KEY123", "TEAM123", "com.example.app")
	if err != nil {
		t.Fatal(err)
	}
	s.hosts = map[string]string{"apns": f.prod.URL, "apns_sandbox": f.sbx.URL}
	s.client, s.now = f.prod.Client(), now
	return s
}

// verifyES256 checks a provider token signed with key and returns its claims.
func verifyES256(t *testing.T, key *ecdsa.PrivateKey, bearer string) (hdr, claims map[string]any) {
	t.Helper()
	parts := strings.Split(strings.TrimPrefix(bearer, "bearer "), ".")
	if len(parts) != 3 {
		t.Fatalf("authorization = %q", bearer)
	}
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	if len(sig) != 64 {
		t.Fatalf("ES256 signature must be raw r||s (64 bytes), got %d", len(sig))
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	r, s := new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])
	if !ecdsa.Verify(&key.PublicKey, sum[:], r, s) {
		t.Error("ES256 signature does not verify")
	}
	decodeSeg(t, parts[0], &hdr)
	decodeSeg(t, parts[1], &claims)
	return hdr, claims
}

func TestAPNsSend(t *testing.T) {
	f := newFakeAPNs(t)
	now := time.Unix(1_800_000_000, 0)
	s := f.sender(t, func() time.Time { return now })
	ctx := context.Background()
	if err := s.Send(ctx, Device{Platform: "apns", Token: "aabbcc"}, testMsg); err != nil {
		t.Fatal(err)
	}
	if err := s.Send(ctx, Device{Platform: "apns_sandbox", Token: "ddeeff"}, testMsg); err != nil {
		t.Fatal(err)
	}
	hits := f.snapshot()
	if len(hits) != 2 {
		t.Fatalf("hits = %+v", hits)
	}
	h := hits[0]
	if h.host != "prod" || h.path != "/3/device/aabbcc" || h.topic != "com.example.app" || h.pushType != "alert" || h.collapse != "pg1" {
		t.Errorf("prod hit = %+v", h)
	}
	if hits[1].host != "sandbox" || hits[1].path != "/3/device/ddeeff" {
		t.Errorf("sandbox hit = %+v", hits[1])
	}
	want := `{"aps":{"alert":{"body":"Alice nhắc bạn","title":"Kế hoạch"},"badge":3,"sound":"default"},"page_id":"pg1","ref":"c7"}`
	var body map[string]any
	if err := json.Unmarshal([]byte(h.body), &body); err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(body); string(b) != want {
		t.Errorf("body = %s\nwant   %s", b, want)
	}
	hdr, claims := verifyES256(t, f.key, h.auth)
	if hdr["alg"] != "ES256" || hdr["kid"] != "KEY123" || claims["iss"] != "TEAM123" || claims["iat"].(float64) != float64(now.Unix()) {
		t.Errorf("token header %v claims %v", hdr, claims)
	}
	// One provider token for 50 minutes, then a new one.
	if hits[1].auth != h.auth {
		t.Error("provider token not reused")
	}
	now = now.Add(51 * time.Minute)
	if err := s.Send(ctx, Device{Platform: "apns", Token: "aabbcc"}, testMsg); err != nil {
		t.Fatal(err)
	}
	if f.snapshot()[2].auth == h.auth {
		t.Error("provider token not refreshed after 50 minutes")
	}
}

func TestAPNsErrors(t *testing.T) {
	f := newFakeAPNs(t)
	s := f.sender(t, time.Now)
	for _, tc := range []struct {
		status                int
		body                  string
		invalid, temp, config bool
	}{
		{410, `{"reason":"Unregistered"}`, true, false, false},
		{400, `{"reason":"BadDeviceToken"}`, true, false, false},
		{400, `{"reason":"DeviceTokenNotForTopic"}`, false, false, true},
		{400, `{"reason":"BadCollapseId"}`, false, false, false},
		{503, `{"reason":"ServiceUnavailable"}`, false, true, false},
	} {
		f.mu.Lock()
		f.status, f.reasonBody = tc.status, tc.body
		f.mu.Unlock()
		err := s.Send(context.Background(), Device{Platform: "apns", Token: "secret-device-token"}, testMsg)
		if errors.Is(err, ErrInvalidToken) != tc.invalid || errors.Is(err, errTemporary) != tc.temp || errors.Is(err, errConfig) != tc.config {
			t.Errorf("%d %s: err = %v", tc.status, tc.body, err)
		}
		if err != nil && strings.Contains(err.Error(), "secret-device-token") {
			t.Errorf("error leaks the token: %v", err)
		}
	}
	// A transport error's URL holds the device token.
	f.prod.Close()
	err := s.Send(context.Background(), Device{Platform: "apns", Token: "secret-device-token"}, testMsg)
	if err == nil || strings.Contains(err.Error(), "secret-device-token") {
		t.Errorf("transport error = %v", err)
	}
}

func TestNewAPNsRejectsNonP256(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	if _, err := NewAPNs(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), "K", "T", "com.example.app"); err == nil {
		t.Error("P-384 key accepted")
	}
}
