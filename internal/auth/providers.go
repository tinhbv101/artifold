package auth

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"teampages/internal/config"
)

const (
	msAuthority      = "https://login.microsoftonline.com"
	msConsumerTenant = "9188040d-6c67-4c5b-b112-36a304b66dad"
	githubWeb        = "https://github.com"
	githubAPI        = "https://api.github.com"
	maxProviderBody  = 1 << 20
)

// Providers builds the sign-in providers configured besides Google: Microsoft, GitHub and a generic OIDC issuer.
func Providers(cfg config.Config, store *Store) []*Flow {
	var out []*Flow
	if cfg.MSClientID != "" {
		out = append(out, newMicrosoft(cfg, store, msAuthority))
	}
	if cfg.GitHubClientID != "" {
		out = append(out, newGitHub(cfg, store, githubWeb, githubAPI))
	}
	if cfg.OIDCClientID != "" {
		out = append(out, newOIDC(cfg, store))
	}
	return out
}

var tidRE = regexp.MustCompile(`^[A-Za-z0-9-]+$`)

func newFlow(cfg config.Config, store *Store, name, label string) *Flow {
	domains := map[string][]string{"microsoft": cfg.MSAllowedDomains, "github": cfg.GitHubAllowedDomains, "oidc": cfg.OIDCAllowedDomains}[name]
	return &Flow{Name: name, Label: label, store: store, sessionTTL: cfg.SessionTTL, cookie: oauthCookie + "_" + name, domains: domains}
}

func newOIDC(cfg config.Config, store *Store) *Flow {
	src := &oidcSource{issuer: cfg.OIDCIssuer, clientID: cfg.OIDCClientID, secret: cfg.OIDCClientSecret,
		redirectURL: cfg.AppOrigin + "/auth/oidc/callback", claims: verifiedEmailClaims}
	f := newFlow(cfg, store, "oidc", cfg.OIDCName)
	f.config, f.identify, f.nonce = src.config, src.identify, true
	f.mobileOpts = []oauth2.AuthCodeOption{oauth2.SetAuthURLParam("prompt", "login")}
	return f
}

func newMicrosoft(cfg config.Config, store *Store, authority string) *Flow {
	tenant := cfg.MSTenant
	multi := slices.Contains([]string{"common", "organizations", "consumers"}, tenant)
	src := &oidcSource{issuer: authority + "/" + tenant + "/v2.0", clientID: cfg.MSClientID, secret: cfg.MSClientSecret,
		redirectURL: cfg.AppOrigin + "/auth/microsoft/callback"}
	if multi {
		src.discoveredIssuer = authority + "/{tenantid}/v2.0"
	}
	src.claims = func(idt *oidc.IDToken) (Identity, error) {
		var c struct {
			Email string          `json:"email"`
			Name  string          `json:"name"`
			Tid   string          `json:"tid"`
			Edov  json.RawMessage `json:"xms_edov"`
		}
		if err := idt.Claims(&c); err != nil {
			return Identity{}, err
		}
		if multi && (!tidRE.MatchString(c.Tid) || idt.Issuer != authority+"/"+c.Tid+"/v2.0") {
			return Identity{}, fmt.Errorf("issuer %q does not match tenant %q", idt.Issuer, c.Tid)
		}
		return Identity{Email: c.Email, EmailVerified: truthy(c.Edov) || c.Tid == msConsumerTenant, Name: c.Name}, nil
	}
	f := newFlow(cfg, store, "microsoft", "Microsoft")
	f.config, f.identify, f.nonce = src.config, src.identify, true
	f.mobileOpts = []oauth2.AuthCodeOption{oauth2.SetAuthURLParam("prompt", "select_account")}
	return f
}

func truthy(raw json.RawMessage) bool {
	switch strings.ToLower(strings.Trim(string(raw), `"`)) {
	case "true", "1":
		return true
	}
	return false
}

func newGitHub(cfg config.Config, store *Store, web, api string) *Flow {
	oc := &oauth2.Config{ClientID: cfg.GitHubClientID, ClientSecret: cfg.GitHubClientSecret,
		Endpoint:    oauth2.Endpoint{AuthURL: web + "/login/oauth/authorize", TokenURL: web + "/login/oauth/access_token"},
		RedirectURL: cfg.AppOrigin + "/auth/github/callback", Scopes: []string{"read:user", "user:email"}}
	f := newFlow(cfg, store, "github", "GitHub")
	f.mobileOpts = []oauth2.AuthCodeOption{oauth2.SetAuthURLParam("prompt", "select_account")}
	f.config = func(context.Context) (*oauth2.Config, error) { return oc, nil }
	f.identify = func(ctx context.Context, oc *oauth2.Config, tok *oauth2.Token, _ string) (Identity, error) {
		client := oc.Client(ctx, tok)
		var emails []githubEmail
		if err := getJSON(ctx, client, api+"/user/emails", &emails); err != nil {
			return Identity{}, err
		}
		var user struct {
			Login     string `json:"login"`
			Name      string `json:"name"`
			AvatarURL string `json:"avatar_url"`
		}
		if err := getJSON(ctx, client, api+"/user", &user); err != nil {
			return Identity{}, err
		}
		id := Identity{Name: cmp.Or(user.Name, user.Login), Picture: user.AvatarURL}
		if i := slices.IndexFunc(emails, func(e githubEmail) bool { return e.Primary }); i >= 0 {
			id.Email, id.EmailVerified = emails[i].Email, emails[i].Verified
		}
		return id, nil
	}
	return f
}

type githubEmail struct {
	Email    string `json:"email"`
	Primary  bool   `json:"primary"`
	Verified bool   `json:"verified"`
}

func getJSON(ctx context.Context, client *http.Client, url string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxProviderBody)).Decode(v); err != nil {
		return errors.Join(fmt.Errorf("GET %s", url), err)
	}
	return nil
}
