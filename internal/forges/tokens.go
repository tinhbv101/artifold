package forges

import (
	"context"
	"regexp"
	"strings"
	"time"
)

var tokenRe = regexp.MustCompile(`^[A-Za-z0-9_.:-]{8,255}$`)

// Token is what a user sees of a stored token: never the token itself.
type Token struct {
	Provider  string    `json:"provider"`
	BaseURL   string    `json:"base_url"`
	Hint      string    `json:"hint"`
	UpdatedAt time.Time `json:"updated_at"`
}

// SetToken stores u's personal access token for provider, sealed; a GitLab base must be https and pass the SSRF guard.
func (s *Service) SetToken(ctx context.Context, uid int64, provider, token, base string) error {
	token = strings.TrimSpace(token)
	if !tokenRe.MatchString(token) {
		return invalid("khoá truy cập không hợp lệ")
	}
	switch provider {
	case GitHub:
		base = "https://" + githubHost
	case GitLab:
		base = strings.TrimRight(strings.TrimSpace(base), "/")
		if base == "" {
			base = gitlabDefault
		}
		if len(base) > 300 {
			return invalid("địa chỉ GitLab dài tối đa 300 ký tự")
		}
		if err := s.d.Guard.CheckURL(ctx, base); err != nil {
			return invalid("địa chỉ GitLab không được phép: %v", err)
		}
	default:
		return invalid("chỉ hỗ trợ github hoặc gitlab")
	}
	sealed, err := s.d.Sealer.Seal(uid, []byte(token))
	if err != nil {
		return err
	}
	_, err = s.d.DB.ExecContext(ctx, `INSERT INTO forge_tokens(user_id, provider, base_url, token, hint, updated_at) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(user_id, provider) DO UPDATE SET base_url = excluded.base_url, token = excluded.token, hint = excluded.hint, updated_at = excluded.updated_at`,
		uid, provider, base, sealed, "…"+token[len(token)-4:], s.d.Now().Unix())
	return err
}

func (s *Service) Tokens(ctx context.Context, uid int64) ([]Token, error) {
	rows, err := s.d.DB.QueryContext(ctx, `SELECT provider, base_url, hint, updated_at FROM forge_tokens WHERE user_id = ? ORDER BY provider`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Token{}
	for rows.Next() {
		var t Token
		var at int64
		if err := rows.Scan(&t.Provider, &t.BaseURL, &t.Hint, &at); err != nil {
			return nil, err
		}
		t.UpdatedAt = time.Unix(at, 0).UTC()
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Service) DeleteToken(ctx context.Context, uid int64, provider string) error {
	_, err := s.d.DB.ExecContext(ctx, `DELETE FROM forge_tokens WHERE user_id = ? AND provider = ?`, uid, provider)
	return err
}

type credential struct {
	base  string
	token string
}

// credential opens uid's token that may be sent to l's host: GitHub tokens only to github.com links, GitLab tokens only to
// links on the host of the user's GitLab base URL.
func (s *Service) credential(ctx context.Context, uid int64, l Link) (credential, bool, error) {
	var base string
	var sealed []byte
	err := s.d.DB.QueryRowContext(ctx, `SELECT base_url, token FROM forge_tokens WHERE user_id = ? AND provider = ?`, uid, l.Provider).Scan(&base, &sealed)
	if err != nil {
		return credential{}, false, ignoreNoRows(err)
	}
	if l.Provider == GitLab && !sameHost(base, l.Host) {
		return credential{}, false, nil
	}
	plain, err := s.d.Sealer.Open(uid, sealed)
	if err != nil {
		return credential{}, false, err
	}
	return credential{base: base, token: string(plain)}, true, nil
}
