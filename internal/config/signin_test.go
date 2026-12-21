package config

import "testing"

func TestSignInProviders(t *testing.T) {
	c, err := Load(getenv(validEnv()))
	if err != nil || c.MSClientID != "" || c.GitHubClientID != "" || c.OIDCIssuer != "" {
		t.Fatalf("defaults: %+v %v", c, err)
	}
	env := validEnv()
	env["TP_MS_CLIENT_ID"], env["TP_MS_CLIENT_SECRET"] = "ms", "ms-secret"
	env["TP_GITHUB_CLIENT_ID"], env["TP_GITHUB_CLIENT_SECRET"] = "gh", "gh-secret"
	env["TP_OIDC_ISSUER"], env["TP_OIDC_CLIENT_ID"], env["TP_OIDC_CLIENT_SECRET"], env["TP_OIDC_NAME"] = "https://sso.example.test/realms/x", "o", "o-secret", "Keycloak"
	c, err = Load(getenv(env))
	if err != nil || c.MSTenant != "common" || c.GitHubClientSecret != "gh-secret" || c.OIDCName != "Keycloak" {
		t.Fatalf("configured: %+v %v", c, err)
	}
	for name, bad := range map[string]map[string]string{
		"ms id without secret":     {"TP_MS_CLIENT_ID": "x"},
		"github secret without id": {"TP_GITHUB_CLIENT_SECRET": "x"},
		"oidc without issuer":      {"TP_OIDC_CLIENT_ID": "x", "TP_OIDC_CLIENT_SECRET": "y"},
		"oidc http issuer":         {"TP_OIDC_ISSUER": "http://sso.example.test", "TP_OIDC_CLIENT_ID": "x", "TP_OIDC_CLIENT_SECRET": "y"},
		"bad tenant":               {"TP_MS_CLIENT_ID": "x", "TP_MS_CLIENT_SECRET": "y", "TP_MS_TENANT": "a/b"},
	} {
		env := validEnv()
		for k, v := range bad {
			env[k] = v
		}
		if _, err := Load(getenv(env)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestSignInAllowedDomains(t *testing.T) {
	env := validEnv()
	env["TP_OIDC_ALLOWED_DOMAINS"] = " Corp.Example.test, ,lab.example.test "
	env["TP_GOOGLE_ALLOWED_DOMAINS"] = "example.test"
	c, err := Load(getenv(env))
	if err != nil || len(c.OIDCAllowedDomains) != 2 || c.OIDCAllowedDomains[0] != "corp.example.test" ||
		len(c.GoogleAllowedDomains) != 1 || c.MSAllowedDomains != nil || c.GitHubAllowedDomains != nil {
		t.Fatalf("domains: %+v %+v %v", c.OIDCAllowedDomains, c.GoogleAllowedDomains, err)
	}
	env["TP_MS_ALLOWED_DOMAINS"] = "bad domain"
	if _, err := Load(getenv(env)); err == nil {
		t.Error("a malformed domain was accepted")
	}
}
