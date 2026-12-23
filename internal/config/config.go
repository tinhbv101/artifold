// Package config loads settings from TP_* environment variables.
package config

import (
	"encoding/hex"
	"fmt"
	"net/netip"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"teampages/internal/ratelimit"
)

type Config struct {
	AppOrigin, ContentOrigin, ListenAddr, DataDir, AdminEmail, GoogleClientID, GoogleClientSecret string
	SigningKey                                                                                    []byte
	MaxFileBytes, MaxVersionBytes                                                                 int64
	MaxVersionFiles                                                                               int
	ContentTokenTTL, SessionTTL, TrashRetention                                                   time.Duration
	// Chrome is the headless Chrome binary for thumbnails; empty disables them.
	Chrome string
	// ChromeTmp holds Chrome's throwaway profiles; a size-capped tmpfs keeps them off the data disk.
	ChromeTmp string
	// Push key file paths and APNs ids; a provider missing any of its values is off.
	FCMCredentials, APNSKey, APNSKeyID, APNSTeamID, APNSTopic string
	// AlertWebhook receives {"text": ...} alerts; empty turns alerts off. It holds a secret, so it is never logged.
	AlertWebhook   string
	BackupDir      string
	BackupS3       S3
	TrustedProxies []netip.Prefix
	// AIAllowPrivate (TP_AI_ALLOW_PRIVATE=1) lets custom AI endpoints resolve to private, loopback or link-local addresses.
	AIAllowPrivate bool
	// WebhooksAllowPrivate (TP_WEBHOOKS_ALLOW_PRIVATE=1) lets outgoing webhooks and self-hosted GitLab reach private
	// networks; loopback, link-local and metadata addresses stay blocked.
	WebhooksAllowPrivate bool
	// OfflineOff (TP_OFFLINE_OFF=1) makes browsers remove the service worker and every offline copy.
	OfflineOff bool
	// SiteHosts maps a lower-case custom host (TP_SITE_HOSTS) to the slug of the published site it serves at "/".
	SiteHosts map[string]string
	// DebugAddr (TP_DEBUG_ADDR) serves profiles and process counters without login, so only a loopback IP is accepted; empty turns it off.
	DebugAddr                                            string
	SMTP                                                 SMTP
	MSClientID, MSClientSecret, MSTenant                 string
	GitHubClientID, GitHubClientSecret                   string
	OIDCIssuer, OIDCClientID, OIDCClientSecret, OIDCName string
	// *AllowedDomains (TP_<PROVIDER>_ALLOWED_DOMAINS, comma-separated) limit a provider to emails in those domains;
	// nil allows any domain the whitelist or a guest invite admits.
	GoogleAllowedDomains, MSAllowedDomains, GitHubAllowedDomains, OIDCAllowedDomains []string
}

func Load(getenv func(string) string) (Config, error) {
	var c Config
	required := []struct {
		key string
		dst *string
	}{
		{"TP_APP_ORIGIN", &c.AppOrigin},
		{"TP_CONTENT_ORIGIN", &c.ContentOrigin},
		{"TP_DATA_DIR", &c.DataDir},
		{"TP_ADMIN_EMAIL", &c.AdminEmail},
		{"TP_GOOGLE_CLIENT_ID", &c.GoogleClientID},
		{"TP_GOOGLE_CLIENT_SECRET", &c.GoogleClientSecret},
	}
	for _, r := range required {
		if *r.dst = getenv(r.key); *r.dst == "" {
			return Config{}, fmt.Errorf("%s is required", r.key)
		}
	}
	for _, o := range []struct{ key, val string }{{"TP_APP_ORIGIN", c.AppOrigin}, {"TP_CONTENT_ORIGIN", c.ContentOrigin}} {
		if err := checkOrigin(o.val); err != nil {
			return Config{}, fmt.Errorf("%s: %w", o.key, err)
		}
	}
	if c.AppOrigin == c.ContentOrigin {
		return Config{}, fmt.Errorf("TP_CONTENT_ORIGIN must differ from TP_APP_ORIGIN")
	}

	key, err := hex.DecodeString(getenv("TP_SIGNING_KEY"))
	if err != nil || len(key) < 32 {
		return Config{}, fmt.Errorf("TP_SIGNING_KEY must be hex of at least 32 bytes")
	}
	c.SigningKey = key

	c.FCMCredentials, c.APNSKey = getenv("TP_FCM_CREDENTIALS"), getenv("TP_APNS_KEY")
	c.APNSKeyID, c.APNSTeamID, c.APNSTopic = getenv("TP_APNS_KEY_ID"), getenv("TP_APNS_TEAM_ID"), getenv("TP_APNS_TOPIC")
	if c.AlertWebhook = getenv("TP_ALERT_WEBHOOK"); c.AlertWebhook != "" && !webhookURL(c.AlertWebhook) {
		return Config{}, fmt.Errorf("TP_ALERT_WEBHOOK must be an https URL (http only for localhost)")
	}
	c.Chrome = getenv("TP_CHROME")
	if c.ChromeTmp = getenv("TP_CHROME_TMP"); c.ChromeTmp == "" {
		c.ChromeTmp = filepath.Join(c.DataDir, "tmp")
	}
	if c.ListenAddr = getenv("TP_LISTEN_ADDR"); c.ListenAddr == "" {
		c.ListenAddr = "127.0.0.1:18640"
	}
	fileMB, err := positiveInt(getenv, "TP_MAX_FILE_MB", 10)
	if err != nil {
		return Config{}, err
	}
	versionMB, err := positiveInt(getenv, "TP_MAX_VERSION_MB", 30)
	if err != nil {
		return Config{}, err
	}
	if c.MaxVersionFiles, err = positiveInt(getenv, "TP_MAX_VERSION_FILES", 200); err != nil {
		return Config{}, err
	}
	c.MaxFileBytes, c.MaxVersionBytes = int64(fileMB)<<20, int64(versionMB)<<20

	if c.ContentTokenTTL, err = positiveDuration(getenv, "TP_CONTENT_TOKEN_TTL", 15*time.Minute); err != nil {
		return Config{}, err
	}
	if c.SessionTTL, err = positiveDuration(getenv, "TP_SESSION_TTL", 720*time.Hour); err != nil {
		return Config{}, err
	}
	if c.TrashRetention, err = positiveDuration(getenv, "TP_TRASH_RETENTION", 720*time.Hour); err != nil {
		return Config{}, err
	}
	if c.BackupDir, c.BackupS3, err = loadBackup(getenv, c.DataDir); err != nil {
		return Config{}, err
	}
	c.TrustedProxies = ratelimit.DefaultTrustedProxies
	if v := getenv("TP_TRUSTED_PROXIES"); v != "" {
		if c.TrustedProxies, err = ratelimit.ParsePrefixes(v); err != nil {
			return Config{}, fmt.Errorf("TP_TRUSTED_PROXIES: %w", err)
		}
	}
	c.AIAllowPrivate = getenv("TP_AI_ALLOW_PRIVATE") == "1"
	c.WebhooksAllowPrivate = getenv("TP_WEBHOOKS_ALLOW_PRIVATE") == "1"
	c.OfflineOff = getenv("TP_OFFLINE_OFF") == "1"
	if c.SiteHosts, err = parseSiteHosts(getenv("TP_SITE_HOSTS"), c.AppOrigin, c.ContentOrigin); err != nil {
		return Config{}, err
	}
	if c.DebugAddr = getenv("TP_DEBUG_ADDR"); c.DebugAddr != "" {
		if a, err := netip.ParseAddrPort(c.DebugAddr); err != nil || !a.Addr().IsLoopback() {
			return Config{}, fmt.Errorf("TP_DEBUG_ADDR must be a loopback IP and port like 127.0.0.1:18641")
		}
	}
	if c.SMTP, err = loadSMTP(getenv); err != nil {
		return Config{}, err
	}
	if err := loadSignIn(getenv, &c); err != nil {
		return Config{}, err
	}
	return c, nil
}

// PushProviders lists the providers whose settings are all present.
func (c Config) PushProviders() []string {
	var p []string
	if c.FCMCredentials != "" {
		p = append(p, "fcm")
	}
	if c.APNSKey != "" && c.APNSKeyID != "" && c.APNSTeamID != "" && c.APNSTopic != "" {
		p = append(p, "apns")
	}
	return p
}

// checkOrigin requires a bare scheme://host[:port] because callers append paths and put it in CSP.
func checkOrigin(s string) error {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("%q is not a bare origin like https://host[:port]", s)
	}
	switch {
	case u.Scheme == "https":
		return nil
	// *.localhost is loopback too (RFC 6761), which lets dev run the content host on its own name.
	case u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || strings.HasSuffix(u.Hostname(), ".localhost")):
		return nil
	}
	return fmt.Errorf("%q must use https (http only for localhost)", s)
}

func webhookURL(s string) bool {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return false
	}
	h := u.Hostname()
	return u.Scheme == "https" || (u.Scheme == "http" && (h == "localhost" || h == "127.0.0.1" || h == "::1"))
}

func positiveInt(getenv func(string) string, key string, def int) (int, error) {
	s := getenv(key)
	if s == "" {
		return def, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("%s must be a positive integer", key)
	}
	return n, nil
}

func positiveDuration(getenv func(string) string, key string, def time.Duration) (time.Duration, error) {
	s := getenv(key)
	if s == "" {
		return def, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("%s must be a positive duration like 15m", key)
	}
	return d, nil
}
