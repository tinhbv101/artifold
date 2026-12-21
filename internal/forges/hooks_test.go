package forges

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"teampages/internal/pages"
)

func (e *env) deliver(tok string, body string, headers map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/hooks/forge/"+tok, strings.NewReader(body))
	r.SetPathValue("token", tok)
	r.RemoteAddr = "198.51.100.7:4000"
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	e.svc.ServeHook(w, r)
	return w
}

func ghSign(secret, body string) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(body))
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

const ghMerged = `{"action":"closed","pull_request":{"merged":true,"html_url":"https://github.com/acme/app/pull/12"}}`

func TestGitHubHookVerifiesSignatureAndMovesMergedCard(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@example.com")
	p := e.board(t, owner, "https://github.com/acme/app/pull/12")
	if _, _, _, err := e.svc.CreateHook(ctx, owner, p.ID, "Không có"); err == nil {
		t.Fatal("hook to a missing column")
	}
	hook, tok, secret, err := e.svc.CreateHook(ctx, owner, p.ID, "Xong")
	if err != nil || hook.ColumnTitle != "Xong" || !strings.HasPrefix(secret, "fhsec_") {
		t.Fatalf("CreateHook = %+v %q %v", hook, secret, err)
	}
	gh := func(body, sig, event string) int {
		return e.deliver(tok, body, map[string]string{"X-Hub-Signature-256": sig, "X-GitHub-Event": event}).Code
	}
	if c := gh(ghMerged, ghSign("wrong", ghMerged), "pull_request"); c != http.StatusUnauthorized {
		t.Fatalf("bad signature: %d", c)
	}
	if c := e.deliver(tok, ghMerged, map[string]string{"X-GitHub-Event": "pull_request"}).Code; c != http.StatusUnauthorized {
		t.Fatalf("unsigned: %d", c)
	}
	if c := gh(`{"zen":"x"}`, ghSign(secret, `{"zen":"x"}`), "ping"); c != http.StatusOK {
		t.Fatalf("ping: %d", c)
	}
	open := `{"action":"closed","pull_request":{"merged":false,"html_url":"https://github.com/acme/app/pull/12"}}`
	if c := gh(open, ghSign(secret, open), "pull_request"); c != http.StatusOK || len(e.cards(t, owner, p.ID, "col3")) != 0 {
		t.Fatalf("closed without merge moved the card: %d", c)
	}
	if c := gh(ghMerged, ghSign(secret, ghMerged), "pull_request"); c != http.StatusOK {
		t.Fatalf("merged: %d", c)
	}
	if done := e.cards(t, owner, p.ID, "col3"); len(done) != 1 || done[0].ID != "card2" {
		t.Fatalf("done column = %+v", done)
	}
	if st, _ := e.svc.Statuses(ctx, owner.ID, p.ID); st["https://github.com/acme/app/pull/12"].State != "merged" {
		t.Errorf("cache = %+v", st)
	}
	if c := e.deliver("0123", ghMerged, nil).Code; c != http.StatusNotFound {
		t.Errorf("unknown token: %d", c)
	}
}

func TestGitLabHookChecksTokenAndPausesOnLostAccess(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	author := e.user(t, "author@example.com")
	creator := e.user(t, "creator@example.com")
	mr := "https://gitlab.com/grp/sub/svc/-/merge_requests/3"
	p := e.board(t, author, mr)
	if err := e.ps.SetShare(ctx, author, p.ID, creator.Email, pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	hook, tok, secret, err := e.svc.CreateHook(ctx, creator, p.ID, "col1")
	if err != nil {
		t.Fatal(err)
	}
	merged := `{"object_kind":"merge_request","object_attributes":{"action":"merge","state":"merged","url":"` + mr + `"}}`
	gl := func(token string) int {
		return e.deliver(tok, merged, map[string]string{"X-Gitlab-Token": token, "X-Gitlab-Event": "Merge Request Hook"}).Code
	}
	if c := gl("nope"); c != http.StatusUnauthorized {
		t.Fatalf("wrong token: %d", c)
	}
	if err := e.ps.SetShare(ctx, author, p.ID, creator.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	if c := gl(secret); c != http.StatusForbidden {
		t.Fatalf("after losing edit: %d", c)
	}
	list, err := e.svc.Hooks(ctx, creator.ID)
	if err != nil || len(list) != 1 || list[0].ID != hook.ID || list[0].Paused == "" {
		t.Fatalf("hooks = %+v %v", list, err)
	}
	if err := e.ps.SetShare(ctx, author, p.ID, creator.Email, pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	if c := gl(secret); c != http.StatusForbidden {
		t.Fatalf("paused hook ran: %d", c)
	}
	if err := e.svc.ResumeHook(ctx, creator, hook.ID); err != nil {
		t.Fatal(err)
	}
	if c := gl(secret); c != http.StatusOK {
		t.Fatalf("after resume: %d", c)
	}
	if c := e.cards(t, author, p.ID, "col1"); len(c) != 2 {
		t.Fatalf("col1 = %+v", c)
	}
	if err := e.svc.DeleteHook(ctx, author.ID, hook.ID); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("another user deleted the hook: %v", err)
	}
}

func TestHookListHidesTheBoardAfterLostAccess(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	author := e.user(t, "author@example.com")
	creator := e.user(t, "creator@example.com")
	p := e.board(t, author, "https://github.com/acme/app/pull/1")
	if err := e.ps.SetShare(ctx, author, p.ID, creator.Email, pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := e.svc.CreateHook(ctx, creator, p.ID, "col1"); err != nil {
		t.Fatal(err)
	}
	if err := e.ps.RemoveShare(ctx, author, p.ID, creator.Email); err != nil {
		t.Fatal(err)
	}
	hooks, err := e.svc.Hooks(ctx, creator.ID)
	if err != nil || len(hooks) != 1 || hooks[0].PageTitle != NoAccessTitle || hooks[0].ColumnTitle != "" {
		t.Fatalf("hooks = %+v %v", hooks, err)
	}
}
