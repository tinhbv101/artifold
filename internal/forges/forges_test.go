package forges

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"teampages/internal/ai"
	"teampages/internal/pages"
)

func TestParseLink(t *testing.T) {
	good := map[string]Link{
		"https://github.com/acme/app/pull/12":                   {URL: "https://github.com/acme/app/pull/12", Provider: GitHub, Host: "github.com", Repo: "acme/app", Number: 12},
		"https://GitHub.com/acme/app/pull/12/?x=1#y":            {URL: "https://github.com/acme/app/pull/12", Provider: GitHub, Host: "github.com", Repo: "acme/app", Number: 12},
		"https://gitlab.com/grp/sub/svc/-/merge_requests/3":     {URL: "https://gitlab.com/grp/sub/svc/-/merge_requests/3", Provider: GitLab, Host: "gitlab.com", Repo: "grp/sub/svc", Number: 3},
		"https://git.example.test:8443/a/b/-/merge_requests/7/": {URL: "https://git.example.test:8443/a/b/-/merge_requests/7", Provider: GitLab, Host: "git.example.test:8443", Repo: "a/b", Number: 7},
	}
	for in, want := range good {
		if got, ok := ParseLink(in); !ok || got != want {
			t.Errorf("ParseLink(%q) = %+v %v", in, got, ok)
		}
	}
	for _, in := range []string{"http://github.com/a/b/pull/1", "https://u:p@github.com/a/b/pull/1", "https://github.com/a/b/issues/1",
		"https://github.com/a/b/c/pull/1", "https://gitlab.com/a/-/merge_requests/x", "https://github.com/../b/pull/1", "javascript:alert(1)"} {
		if got, ok := ParseLink(in); ok {
			t.Errorf("ParseLink(%q) = %+v, want refusal", in, got)
		}
	}
}

func TestTokensAreSealedMaskedAndChecked(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	u := e.user(t, "dev@example.com")
	if err := e.svc.SetToken(ctx, u.ID, GitHub, "ghp_secretvalue1234", ""); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetToken(ctx, u.ID, GitLab, "glpat-abcdefgh9876", "http://git.example.test"); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("http base: %v", err)
	}
	if err := e.svc.SetToken(ctx, u.ID, GitLab, "bad token\n", ""); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("bad token: %v", err)
	}
	private := New(Deps{DB: e.svc.d.DB, Pages: e.ps, Sealer: e.svc.d.Sealer, Now: time.Now, Guard: ai.Guard{Resolve: func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("10.1.2.3")}, nil
	}}})
	if err := private.SetToken(ctx, u.ID, GitLab, "glpat-abcdefgh9876", "https://git.internal.test"); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("private base: %v", err)
	}
	if err := e.svc.SetToken(ctx, u.ID, GitLab, "glpat-abcdefgh9876", e.forge.srv.URL+"/gl/"); err != nil {
		t.Fatal(err)
	}
	list, err := e.svc.Tokens(ctx, u.ID)
	if err != nil || len(list) != 2 || list[0].Hint != "…1234" || list[1].BaseURL != e.forge.srv.URL+"/gl" {
		t.Fatalf("tokens = %+v %v", list, err)
	}
	rows, err := e.svc.d.DB.Query(`SELECT token FROM forge_tokens`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(raw, []byte("secretvalue")) || bytes.Contains(raw, []byte("glpat")) {
			t.Fatal("token stored in plain text")
		}
	}
	if err := e.svc.DeleteToken(ctx, u.ID, GitHub); err != nil {
		t.Fatal(err)
	}
	if list, _ := e.svc.Tokens(ctx, u.ID); len(list) != 1 {
		t.Fatalf("after delete: %+v", list)
	}
}

func TestRefreshFetchesWithTheViewersTokenOnly(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "dev@example.com")
	gl := "https://" + e.forge.host() + "/gl/grp/sub/svc/-/merge_requests/3"
	foreign := "https://evil.example.test/x/y/-/merge_requests/1"
	p := e.board(t, owner, "https://github.com/acme/app/pull/12", gl, foreign)
	if err := e.svc.SetToken(ctx, owner.ID, GitHub, "ghp_secretvalue1234", ""); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetToken(ctx, owner.ID, GitLab, "glpat-abcdefgh9876", e.forge.srv.URL+"/gl"); err != nil {
		t.Fatal(err)
	}
	got, err := e.svc.Refresh(ctx, owner.ID, p.ID, "card2")
	if err != nil {
		t.Fatal(err)
	}
	ghs, gls := got["https://github.com/acme/app/pull/12"], got[gl]
	if ghs.State != "merged" || ghs.CI != "success" || ghs.Approvals != 2 || ghs.Title != "Sửa đăng nhập" {
		t.Errorf("github status = %+v", ghs)
	}
	if gls.State != "open" || gls.CI != "failure" || gls.Approvals != 1 {
		t.Errorf("gitlab status = %+v", gls)
	}
	if _, ok := got[foreign]; ok {
		t.Errorf("foreign host got a status: %+v", got[foreign])
	}
	for _, h := range e.forge.got() {
		if h.method != "GET" {
			t.Errorf("non-GET request %+v", h)
		}
		if strings.HasPrefix(h.path, "/repos/") && h.auth != "Bearer ghp_secretvalue1234" {
			t.Errorf("github auth = %q", h.auth)
		}
		if strings.HasPrefix(h.path, "/gl/") && (h.gitlab != "glpat-abcdefgh9876" || h.auth != "") {
			t.Errorf("gitlab auth = %+v", h)
		}
	}
	n := len(e.forge.got())
	if _, err := e.svc.Refresh(ctx, owner.ID, p.ID, "card2"); err != nil || len(e.forge.got()) != n {
		t.Errorf("refresh within a minute fetched again: %d → %d", n, len(e.forge.got()))
	}
	viewer := e.user(t, "viewer@example.com")
	if err := e.ps.SetShare(ctx, owner, p.ID, viewer.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	if mine, err := e.svc.Statuses(ctx, owner.ID, p.ID); err != nil || mine["https://github.com/acme/app/pull/12"].State != "merged" {
		t.Fatalf("owner cached = %+v %v", mine, err)
	}
	cached, err := e.svc.Statuses(ctx, viewer.ID, p.ID)
	if err != nil || len(cached) != 0 {
		t.Fatalf("viewer without a token sees statuses fetched with the owner's token: %+v %v", cached, err)
	}
	if got, err := e.svc.Refresh(ctx, viewer.ID, p.ID, "card2"); err != nil || len(got) != 0 {
		t.Fatalf("viewer refresh without a token = %+v %v", got, err)
	}
	stranger := e.user(t, "stranger@example.com")
	if _, err := e.svc.Statuses(ctx, stranger.ID, p.ID); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("stranger reads statuses: %v", err)
	}
}

func TestPollUsesATokenOwnerWhoCanViewTheBoard(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@example.com")
	outsider := e.user(t, "outsider@example.com")
	p := e.board(t, owner, "https://github.com/acme/app/pull/12")
	if err := e.svc.SetToken(ctx, outsider.ID, GitHub, "ghp_outsider000000", ""); err != nil {
		t.Fatal(err)
	}
	e.svc.Poll(ctx, []string{p.ID})
	if len(e.forge.got()) != 0 {
		t.Fatal("polled with the token of someone who cannot view the board")
	}
	if err := e.svc.SetToken(ctx, owner.ID, GitHub, "ghp_owner11111111", ""); err != nil {
		t.Fatal(err)
	}
	e.svc.Poll(ctx, []string{p.ID})
	hits := e.forge.got()
	if len(hits) == 0 || hits[0].auth != "Bearer ghp_owner11111111" {
		t.Fatalf("hits = %+v", hits)
	}
	var fetched int64
	if err := e.svc.d.DB.QueryRow(`SELECT fetched_at FROM forge_status WHERE page_id = ?`, p.ID).Scan(&fetched); err != nil && !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	if fetched != e.now.Unix() {
		t.Errorf("fetched_at = %d", fetched)
	}
	if st, _ := e.svc.Statuses(ctx, owner.ID, p.ID); st["https://github.com/acme/app/pull/12"].State != "merged" {
		t.Errorf("owner statuses = %+v", st)
	}
	editor := e.user(t, "editor@example.com")
	if err := e.ps.SetShare(ctx, owner, p.ID, editor.Email, pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	if st, _ := e.svc.Statuses(ctx, editor.ID, p.ID); len(st) != 0 {
		t.Errorf("editor sees the owner's polled statuses: %+v", st)
	}
	if err := e.svc.SetToken(ctx, editor.ID, GitHub, "ghp_editor2222222", ""); err != nil {
		t.Fatal(err)
	}
	e.svc.Poll(ctx, []string{p.ID})
	if st, _ := e.svc.Statuses(ctx, editor.ID, p.ID); st["https://github.com/acme/app/pull/12"].State != "merged" {
		t.Errorf("editor's own poll = %+v", st)
	}
	var auths []string
	for _, h := range e.forge.got() {
		auths = append(auths, h.auth)
	}
	if !slices.Contains(auths, "Bearer ghp_editor2222222") {
		t.Errorf("poll never used the editor's token: %v", auths)
	}
}
