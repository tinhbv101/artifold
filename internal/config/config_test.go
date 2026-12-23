package config

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func validEnv() map[string]string {
	return map[string]string{
		"TP_APP_ORIGIN":           "https://app.example.test",
		"TP_CONTENT_ORIGIN":       "https://content.example.test",
		"TP_DATA_DIR":             "/var/lib/teampages",
		"TP_ADMIN_EMAIL":          "admin@example.test",
		"TP_GOOGLE_CLIENT_ID":     "client-id",
		"TP_GOOGLE_CLIENT_SECRET": "client-secret",
		"TP_SIGNING_KEY":          strings.Repeat("ab", 32),
	}
}

func getenv(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoad_Defaults(t *testing.T) {
	c, err := Load(getenv(validEnv()))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.MaxFileBytes != 10<<20 {
		t.Errorf("MaxFileBytes = %d", c.MaxFileBytes)
	}
	if c.MaxVersionBytes != 30<<20 {
		t.Errorf("MaxVersionBytes = %d", c.MaxVersionBytes)
	}
	if c.MaxVersionFiles != 200 {
		t.Errorf("MaxVersionFiles = %d", c.MaxVersionFiles)
	}
	if c.ContentTokenTTL != 15*time.Minute {
		t.Errorf("ContentTokenTTL = %v", c.ContentTokenTTL)
	}
	if c.SessionTTL != 720*time.Hour || c.TrashRetention != 720*time.Hour {
		t.Errorf("SessionTTL = %v, TrashRetention = %v", c.SessionTTL, c.TrashRetention)
	}
	if c.ListenAddr != "127.0.0.1:18640" {
		t.Errorf("ListenAddr = %q", c.ListenAddr)
	}
	if len(c.SigningKey) != 32 {
		t.Errorf("SigningKey len = %d", len(c.SigningKey))
	}
	if c.AppOrigin != "https://app.example.test" || c.DataDir != "/var/lib/teampages" {
		t.Errorf("AppOrigin = %q, DataDir = %q", c.AppOrigin, c.DataDir)
	}
}

func TestLoad_Overrides(t *testing.T) {
	env := validEnv()
	env["TP_LISTEN_ADDR"] = ":9000"
	env["TP_MAX_FILE_MB"] = "5"
	env["TP_MAX_VERSION_FILES"] = "50"
	env["TP_SESSION_TTL"] = "24h"
	c, err := Load(getenv(env))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.ListenAddr != ":9000" || c.MaxFileBytes != 5<<20 || c.MaxVersionFiles != 50 || c.SessionTTL != 24*time.Hour {
		t.Errorf("overrides not applied: %+v", c)
	}
}

func TestLoad_DevOrigins(t *testing.T) {
	env := validEnv()
	env["TP_APP_ORIGIN"] = "http://localhost:8080"
	for _, content := range []string{"http://127.0.0.1:9000", "http://content.localhost:8080"} {
		env["TP_CONTENT_ORIGIN"] = content
		if _, err := Load(getenv(env)); err != nil {
			t.Fatalf("Load with %s: %v", content, err)
		}
	}
}

func TestLoad_Errors(t *testing.T) {
	tests := []struct {
		name    string
		key     string
		value   string // empty means unset
		wantErr string
	}{
		{"missing app origin", "TP_APP_ORIGIN", "", "TP_APP_ORIGIN"},
		{"missing content origin", "TP_CONTENT_ORIGIN", "", "TP_CONTENT_ORIGIN"},
		{"missing data dir", "TP_DATA_DIR", "", "TP_DATA_DIR"},
		{"missing admin email", "TP_ADMIN_EMAIL", "", "TP_ADMIN_EMAIL"},
		{"missing client id", "TP_GOOGLE_CLIENT_ID", "", "TP_GOOGLE_CLIENT_ID"},
		{"missing client secret", "TP_GOOGLE_CLIENT_SECRET", "", "TP_GOOGLE_CLIENT_SECRET"},
		{"missing signing key", "TP_SIGNING_KEY", "", "TP_SIGNING_KEY"},
		{"short signing key", "TP_SIGNING_KEY", strings.Repeat("ab", 16), "TP_SIGNING_KEY"},
		{"non-hex signing key", "TP_SIGNING_KEY", strings.Repeat("zz", 32), "TP_SIGNING_KEY"},
		{"equal origins", "TP_CONTENT_ORIGIN", "https://app.example.test", "TP_CONTENT_ORIGIN"},
		{"http origin", "TP_APP_ORIGIN", "http://app.example.test", "TP_APP_ORIGIN"},
		{"localhost lookalike", "TP_APP_ORIGIN", "http://localhost.evil.test", "TP_APP_ORIGIN"},
		{"localhost suffix lookalike", "TP_APP_ORIGIN", "http://evillocalhost:8080", "TP_APP_ORIGIN"},
		{"origin with path", "TP_APP_ORIGIN", "https://app.example.test/", "TP_APP_ORIGIN"},
		{"origin without scheme", "TP_CONTENT_ORIGIN", "content.example.test", "TP_CONTENT_ORIGIN"},
		{"bad file mb", "TP_MAX_FILE_MB", "ten", "TP_MAX_FILE_MB"},
		{"zero version mb", "TP_MAX_VERSION_MB", "0", "TP_MAX_VERSION_MB"},
		{"negative files", "TP_MAX_VERSION_FILES", "-1", "TP_MAX_VERSION_FILES"},
		{"bad token ttl", "TP_CONTENT_TOKEN_TTL", "15", "TP_CONTENT_TOKEN_TTL"},
		{"zero trash retention", "TP_TRASH_RETENTION", "0s", "TP_TRASH_RETENTION"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := validEnv()
			if tt.value == "" {
				delete(env, tt.key)
			} else {
				env[tt.key] = tt.value
			}
			_, err := Load(getenv(env))
			if err == nil {
				t.Fatal("expected error")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error %q does not name %s", err, tt.wantErr)
			}
		})
	}
}

func TestLoad_Chrome(t *testing.T) {
	env := validEnv()
	c, err := Load(getenv(env))
	if err != nil || c.Chrome != "" {
		t.Fatalf("unset: Chrome = %q, err = %v", c.Chrome, err)
	}
	env["TP_CHROME"] = "/opt/chrome/chrome"
	if c, err = Load(getenv(env)); err != nil || c.Chrome != "/opt/chrome/chrome" {
		t.Fatalf("set: Chrome = %q, err = %v", c.Chrome, err)
	}
}

func TestLoad_ChromeTmp(t *testing.T) {
	env := validEnv()
	c, err := Load(getenv(env))
	if err != nil || c.ChromeTmp != "/var/lib/teampages/tmp" {
		t.Fatalf("unset: ChromeTmp = %q, err = %v", c.ChromeTmp, err)
	}
	env["TP_CHROME_TMP"] = "/var/lib/teampages-chrome/profiles"
	if c, err = Load(getenv(env)); err != nil || c.ChromeTmp != "/var/lib/teampages-chrome/profiles" {
		t.Fatalf("set: ChromeTmp = %q, err = %v", c.ChromeTmp, err)
	}
}

func TestLoad_PushProviders(t *testing.T) {
	push := map[string]string{
		"TP_FCM_CREDENTIALS": "/etc/teampages/push/fcm.json",
		"TP_APNS_KEY":        "/etc/teampages/push/apns.p8",
		"TP_APNS_KEY_ID":     "KEY123",
		"TP_APNS_TEAM_ID":    "TEAM123",
		"TP_APNS_TOPIC":      "com.example.app",
	}
	for _, tc := range []struct {
		drop string
		want string
	}{
		{"", "[fcm apns]"},
		{"TP_APNS_TOPIC", "[fcm]"},
		{"TP_APNS_KEY_ID", "[fcm]"},
		{"TP_FCM_CREDENTIALS", "[apns]"},
	} {
		env := validEnv()
		for k, v := range push {
			if k != tc.drop {
				env[k] = v
			}
		}
		c, err := Load(getenv(env))
		if err != nil {
			t.Fatal(err)
		}
		if got := fmt.Sprint(c.PushProviders()); got != tc.want {
			t.Errorf("without %s: PushProviders = %s, want %s", tc.drop, got, tc.want)
		}
	}
	c, _ := Load(getenv(validEnv()))
	if p := c.PushProviders(); len(p) != 0 {
		t.Errorf("no push env: PushProviders = %v", p)
	}
}

func TestLoad_AlertWebhook(t *testing.T) {
	env := validEnv()
	c, err := Load(getenv(env))
	if err != nil || c.AlertWebhook != "" {
		t.Fatalf("unset: %q, %v", c.AlertWebhook, err)
	}
	env["TP_ALERT_WEBHOOK"] = "https://hooks.example.test/services/x"
	if c, err = Load(getenv(env)); err != nil || c.AlertWebhook != env["TP_ALERT_WEBHOOK"] {
		t.Fatalf("set: %q, %v", c.AlertWebhook, err)
	}
	for _, bad := range []string{"hooks.example.test/x", "ftp://hooks.example.test/x", "http://hooks.example.test/x"} {
		env["TP_ALERT_WEBHOOK"] = bad
		if _, err := Load(getenv(env)); err == nil || !strings.Contains(err.Error(), "TP_ALERT_WEBHOOK") || strings.Contains(err.Error(), "hooks.example.test") {
			t.Errorf("%q: err = %v", bad, err)
		}
	}
	for _, local := range []string{"http://127.0.0.1:9000/relay", "http://[::1]:9000/relay", "http://localhost:9000/relay"} {
		env["TP_ALERT_WEBHOOK"] = local
		if _, err := Load(getenv(env)); err != nil {
			t.Fatalf("local relay %s: %v", local, err)
		}
	}
}

func TestDebugAddrIsLoopbackOnly(t *testing.T) {
	for addr, ok := range map[string]bool{"": true, "127.0.0.1:18641": true, "[::1]:18641": true,
		":18641": false, "0.0.0.0:18641": false, "192.0.2.1:18641": false, "localhost:18641": false, "127.0.0.1": false} {
		env := validEnv()
		env["TP_DEBUG_ADDR"] = addr
		if c, err := Load(getenv(env)); (err == nil) != ok || (ok && c.DebugAddr != addr) {
			t.Errorf("%q: DebugAddr = %q, err = %v", addr, c.DebugAddr, err)
		}
	}
}

func TestOfflineKillSwitch(t *testing.T) {
	for v, want := range map[string]bool{"": false, "1": true} {
		env := validEnv()
		env["TP_OFFLINE_OFF"] = v
		if c, err := Load(getenv(env)); err != nil || c.OfflineOff != want {
			t.Errorf("%q: off = %v, err = %v", v, c.OfflineOff, err)
		}
	}
}
