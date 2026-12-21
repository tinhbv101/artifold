// Package forges reads GitHub pull request and GitLab merge request status for task cards with each user's own
// token, and moves linked cards when a board's forge webhook reports a merge. It never writes to a forge.
package forges

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"teampages/internal/ai"
	"teampages/internal/live"
	"teampages/internal/pages"
	"teampages/internal/ratelimit"
)

const (
	GitHub = "github"
	GitLab = "gitlab"

	githubHost    = "github.com"
	githubAPI     = "https://api.github.com"
	gitlabDefault = "https://gitlab.com"
	fetchTimeout  = 10 * time.Second
	refreshAfter  = time.Minute
	// PollEvery is how often linked items of every board are fetched again.
	PollEvery = 10 * time.Minute
)

// Sealer encrypts tokens and hook secrets at rest, bound to their user.
type Sealer interface {
	Seal(user int64, plain []byte) ([]byte, error)
	Open(user int64, sealed []byte) ([]byte, error)
}

type Deps struct {
	DB       *sql.DB
	Pages    *pages.Service
	Live     *live.Server
	Snapshot func(ctx context.Context, pageID string) (int64, []live.Record, error)
	Sealer   Sealer
	// Guard checks self-hosted GitLab addresses and dials when Client is nil.
	Guard  ai.Guard
	Client *http.Client
	// GitHubAPI is the REST base; empty means api.github.com.
	GitHubAPI string
	AppOrigin string
	Now       func() time.Time
}

type Service struct {
	d     Deps
	perIP *ratelimit.Limiter
}

func New(d Deps) *Service {
	if d.Client == nil {
		d.Client = d.Guard.Client(fetchTimeout)
	}
	if d.GitHubAPI == "" {
		d.GitHubAPI = githubAPI
	}
	return &Service{d: d, perIP: ratelimit.New(hookIPPerMinute, time.Minute, d.Now)}
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", pages.ErrInvalid, fmt.Sprintf(format, args...))
}

// Link is a parsed pull or merge request address; URL is its normalized form.
type Link struct {
	URL, Provider, Host, Repo string
	Number                    int
}

var (
	segment  = `[A-Za-z0-9_][A-Za-z0-9_.-]*`
	githubRe = regexp.MustCompile(`^/(` + segment + `/` + segment + `)/pull/([0-9]{1,9})$`)
	gitlabRe = regexp.MustCompile(`^/((?:` + segment + `/)+` + segment + `)/-/merge_requests/([0-9]{1,9})$`)
)

// ParseLink accepts https://github.com/<owner>/<repo>/pull/<n> and https://<host>/<group…>/<project>/-/merge_requests/<n>.
func ParseLink(raw string) (Link, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.User != nil || u.Host == "" || u.Opaque != "" {
		return Link{}, false
	}
	host, path := strings.ToLower(u.Host), strings.TrimSuffix(u.Path, "/")
	l := Link{Host: host, Provider: GitLab}
	re := gitlabRe
	if host == githubHost {
		l.Provider, re = GitHub, githubRe
	}
	m := re.FindStringSubmatch(path)
	if m == nil || strings.Contains(m[1], "..") {
		return Link{}, false
	}
	l.Repo = m[1]
	l.Number, _ = strconv.Atoi(m[2])
	l.URL = "https://" + host + path
	return l, true
}
