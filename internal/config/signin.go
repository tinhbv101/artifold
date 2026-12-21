package config

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

var tenantRE = regexp.MustCompile(`^[A-Za-z0-9.-]+$`)

func loadSignIn(getenv func(string) string, c *Config) error {
	c.MSClientID, c.MSClientSecret, c.MSTenant = getenv("TP_MS_CLIENT_ID"), getenv("TP_MS_CLIENT_SECRET"), getenv("TP_MS_TENANT")
	c.GitHubClientID, c.GitHubClientSecret = getenv("TP_GITHUB_CLIENT_ID"), getenv("TP_GITHUB_CLIENT_SECRET")
	c.OIDCIssuer, c.OIDCClientID, c.OIDCClientSecret, c.OIDCName =
		getenv("TP_OIDC_ISSUER"), getenv("TP_OIDC_CLIENT_ID"), getenv("TP_OIDC_CLIENT_SECRET"), getenv("TP_OIDC_NAME")
	for _, p := range []struct{ name, id, secret string }{
		{"TP_MS", c.MSClientID, c.MSClientSecret}, {"TP_GITHUB", c.GitHubClientID, c.GitHubClientSecret}, {"TP_OIDC", c.OIDCClientID, c.OIDCClientSecret},
	} {
		if (p.id == "") != (p.secret == "") {
			return fmt.Errorf("%s_CLIENT_ID and %s_CLIENT_SECRET must be set together", p.name, p.name)
		}
	}
	if c.MSTenant == "" {
		c.MSTenant = "common"
	}
	if !tenantRE.MatchString(c.MSTenant) {
		return fmt.Errorf("TP_MS_TENANT %q is not a tenant id or domain", c.MSTenant)
	}
	if (c.OIDCClientID == "") != (c.OIDCIssuer == "") {
		return fmt.Errorf("TP_OIDC_ISSUER and TP_OIDC_CLIENT_ID must be set together")
	}
	if c.OIDCIssuer != "" {
		if u, err := url.Parse(c.OIDCIssuer); err != nil || u.Scheme != "https" || u.Host == "" {
			return fmt.Errorf("TP_OIDC_ISSUER %q must be an https URL", c.OIDCIssuer)
		}
	}
	if c.OIDCName == "" {
		c.OIDCName = "SSO"
	}
	for _, d := range []struct {
		env string
		out *[]string
	}{{"TP_GOOGLE_ALLOWED_DOMAINS", &c.GoogleAllowedDomains}, {"TP_MS_ALLOWED_DOMAINS", &c.MSAllowedDomains},
		{"TP_GITHUB_ALLOWED_DOMAINS", &c.GitHubAllowedDomains}, {"TP_OIDC_ALLOWED_DOMAINS", &c.OIDCAllowedDomains}} {
		list, err := domainList(getenv(d.env))
		if err != nil {
			return fmt.Errorf("%s: %w", d.env, err)
		}
		*d.out = list
	}
	return nil
}

var domainRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)

func domainList(v string) ([]string, error) {
	var out []string
	for _, d := range strings.Split(v, ",") {
		d = strings.ToLower(strings.TrimSpace(d))
		if d == "" {
			continue
		}
		if !domainRE.MatchString(d) {
			return nil, fmt.Errorf("%q is not a domain", d)
		}
		out = append(out, d)
	}
	return out, nil
}
