package live

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"

	"teampages/internal/content"
	"teampages/internal/pages"
)

func targetBoard() Kind {
	k := Board
	k.Validate, k.Colls = nil, nil
	k.RefColls = []string{"el"}
	k.Targets = func(ops []Op) []string {
		var out []string
		for _, o := range ops {
			var d struct{ Target string }
			if json.Unmarshal(o.Data, &d) == nil && d.Target != "" {
				out = append(out, d.Target)
			}
		}
		return out
	}
	return k
}

func TestTargetsMustBeViewablePagesOfTheSameKind(t *testing.T) {
	e := newHTTPEnv(t)
	e.srv.Register(targetBoard())
	ctx := context.Background()
	mine, err := e.ps.Create(ctx, e.editor, "board", []pages.File{{Path: "index.html", Data: []byte(boardShell)}})
	must(t, err)
	hidden, err := e.ps.Create(ctx, e.owner, "board", []pages.File{{Path: "index.html", Data: []byte(boardShell)}})
	must(t, err)
	plain, err := e.ps.Create(ctx, e.editor, "Trang", []pages.File{{Path: "index.html", Data: []byte("x")}})
	must(t, err)
	editor := Author{ID: e.editor.ID, Name: "editor"}
	op := func(id, target string) []Op {
		b, _ := json.Marshal(map[string]string{"target": target})
		return []Op{{Op: "set", Coll: "el", ID: id, Data: b}}
	}
	if _, err := e.srv.write(ctx, e.page.ID, "board", editor, op("a", mine.ID)); err != nil {
		t.Fatalf("own target: %v", err)
	}
	var refused *RefusedError
	for name, target := range map[string]string{"hidden": hidden.ID, "plain": plain.ID, "missing": "00000000-0000-4000-8000-000000000000"} {
		if _, err := e.srv.write(ctx, e.page.ID, "board", editor, op("b", target)); !errors.As(err, &refused) {
			t.Errorf("%s target = %v, want refused", name, err)
		}
	}
	_, err = e.srv.Update(ctx, e.editor.ID, e.page.ID, "board", MaxOps, func(int64, []Record) ([]Op, error) { return op("c", hidden.ID), nil })
	if !errors.As(err, &refused) {
		t.Fatalf("api hidden target = %v, want refused", err)
	}
	if _, err := e.srv.EditAsSystem(ctx, e.page.ID, "board", MaxOps, func(int64, []Record) ([]Op, error) { return op("d", hidden.ID), nil }); err != nil {
		t.Fatalf("system edit: %v", err)
	}
}

func (e *httpEnv) getRefs(t *testing.T, tok, target string) (int, []byte) {
	t.Helper()
	res, err := http.Get(e.url + "/t/" + tok + "/_live/refs?page=" + target)
	must(t, err)
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	must(t, err)
	return res.StatusCode, b
}

func TestRefsServeOnlyAllowedCollectionsOfViewableTargets(t *testing.T) {
	e := newHTTPEnv(t)
	e.srv.Register(targetBoard())
	ctx := context.Background()
	target, err := e.ps.Create(ctx, e.owner, "Đích", []pages.File{{Path: "index.html", Data: []byte(boardShell)}})
	must(t, err)
	must(t, e.ps.SetShare(ctx, e.owner, target.ID, e.viewer.Email, pages.RoleView))
	owner := Author{ID: e.owner.ID, Name: "owner"}
	if _, err := e.srv.write(ctx, target.ID, "board", owner, []Op{
		{Op: "set", Coll: "el", ID: "r1", Data: json.RawMessage(`{"t":"một"}`)},
		{Op: "set", Coll: "secret", ID: "s1", Data: json.RawMessage(`{"t":"kín"}`)},
	}); err != nil {
		t.Fatal(err)
	}
	status, body := e.getRefs(t, e.memberTok(e.page.ID, e.viewer.ID), target.ID)
	var out struct {
		Title   string
		Records []struct{ Coll, ID string }
	}
	if status != 200 || json.Unmarshal(body, &out) != nil || out.Title != "Đích" || len(out.Records) != 1 || out.Records[0].ID != "r1" {
		t.Fatalf("viewer refs = %d %s", status, body)
	}
	if status, _ := e.getRefs(t, e.memberTok(e.page.ID, e.editor.ID), target.ID); status != http.StatusForbidden {
		t.Errorf("editor without access to the target = %d", status)
	}
	pub := content.Sign(e.key, content.Token{PageID: e.page.ID, Version: 1, Exp: e.clock.now().Add(time.Minute), Public: true, LinkGen: e.linkGen()})
	if status, _ := e.getRefs(t, pub, target.ID); status != http.StatusForbidden {
		t.Errorf("public refs = %d", status)
	}
	if status, _ := e.getRefs(t, e.memberTok(e.page.ID, e.viewer.ID), "nope"); status != http.StatusBadRequest {
		t.Errorf("bad id = %d", status)
	}
	stranger := e.user(t, "stranger@example.com")
	if status, _ := e.getRefs(t, e.memberTok(e.page.ID, stranger.ID), target.ID); status != http.StatusForbidden {
		t.Errorf("stranger = %d", status)
	}
	member, lt := e.memberTok(e.page.ID, e.viewer.ID), e.liveTok(e.page.ID, e.viewer.ID)
	e.clock.add(16 * time.Minute)
	if status, _ := e.getRefs(t, member, target.ID); status != http.StatusForbidden {
		t.Errorf("expired content token = %d", status)
	}
	if status, _ := e.getRefs(t, lt, target.ID); status != http.StatusOK {
		t.Errorf("live token after the content token expired = %d", status)
	}
	if status, _ := e.getRefs(t, e.liveTok(e.page.ID, stranger.ID), target.ID); status != http.StatusForbidden {
		t.Errorf("stranger live token = %d", status)
	}
}
