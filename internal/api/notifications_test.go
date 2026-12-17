package api

import (
	"context"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"teampages/internal/db"
	"teampages/internal/notify"
)

type noteBody struct {
	ID        int64  `json:"id"`
	Kind      string `json:"kind"`
	PageID    string `json:"page_id"`
	PageTitle string `json:"page_title"`
	ActorName string `json:"actor_name"`
	Ref       string `json:"ref"`
	CreatedAt string `json:"created_at"`
	Read      bool   `json:"read"`
}

type notesBody struct {
	Items  []noteBody `json:"items"`
	Unread *int       `json:"unread"`
}

func (e *env) note(userID, actorID int64, kind, pageID, ref string) {
	e.t.Helper()
	if _, err := e.notes.Insert(context.Background(), []notify.Note{{UserID: userID, ActorID: actorID, Kind: kind, PageID: pageID, Ref: ref}}); err != nil {
		e.t.Fatal(err)
	}
}

func TestNotificationsAPI(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.signIn("alice@example.com"), e.signIn("bob@example.com")
	p := alice.createPage("Doc")
	decode[struct{}](t, alice.do(http.MethodPut, "/api/v1/pages/"+p.ID+"/shares", map[string]string{"email": "bob@example.com", "role": "viewer"}), http.StatusNoContent)
	e.note(bob.id, alice.id, "comment", p.ID, "c1")
	e.note(bob.id, alice.id, "mention", p.ID, "tc1")
	e.note(bob.id, alice.id, "share", p.ID, "")
	e.note(alice.id, bob.id, "comment", p.ID, "c2")

	list := func(q string) notesBody {
		t.Helper()
		return decode[notesBody](t, bob.do(http.MethodGet, "/api/v1/notifications"+q, nil), http.StatusOK)
	}
	got := list("")
	if len(got.Items) != 3 || got.Unread == nil || *got.Unread != 3 {
		t.Fatalf("list = %+v", got)
	}
	first := got.Items[0]
	if first.Kind != "share" || first.PageID != p.ID || first.PageTitle != "Doc" || first.ActorName != "Name alice@example.com" ||
		first.Ref != "" || first.Read || first.CreatedAt == "" || got.Items[1].Ref != "tc1" || got.Items[2].Ref != "c1" {
		t.Fatalf("items = %+v", got.Items)
	}

	page1 := list("?limit=2")
	if len(page1.Items) != 2 || page1.Items[1].ID != got.Items[1].ID {
		t.Fatalf("limit=2 = %+v", page1.Items)
	}
	page2 := list("?limit=2&before=" + strconv.FormatInt(page1.Items[1].ID, 10))
	if len(page2.Items) != 1 || page2.Items[0].ID != got.Items[2].ID || *page2.Unread != 3 {
		t.Fatalf("page 2 = %+v", page2)
	}
	for q, want := range map[string]int{"?limit=0": 1, "?limit=-5": 1, "?limit=1000": 3, "?limit=abc": 3} {
		if n := len(list(q).Items); n != want {
			t.Errorf("%s gives %d items, want %d", q, n, want)
		}
	}

	read := func(body string) int {
		t.Helper()
		w := bob.raw(http.MethodPost, "/api/v1/notifications/read", strings.NewReader(body), "application/json")
		r := decode[notesBody](t, w, http.StatusOK)
		if r.Unread == nil {
			t.Fatalf("read %s: no unread: %s", body, w.Body)
		}
		return *r.Unread
	}
	if n := read(`{"ids":[` + strconv.FormatInt(first.ID, 10) + `]}`); n != 2 {
		t.Fatalf("after reading one, unread = %d", n)
	}
	if items := list("").Items; !items[0].Read || items[1].Read {
		t.Fatalf("read flags = %+v", items)
	}
	for _, body := range []string{`{"ids":[]}`, `{}`, `{"ids":null}`, `{"all":false}`} {
		if n := read(body); n != 2 {
			t.Fatalf("%s marked something read: unread = %d", body, n)
		}
	}
	other := alice.createPage("Other")
	decode[struct{}](t, alice.do(http.MethodPut, "/api/v1/pages/"+other.ID+"/shares", map[string]string{"email": "bob@example.com", "role": "viewer"}), http.StatusNoContent)
	e.note(bob.id, alice.id, "comment", other.ID, "c3")
	if n := read(`{"page_id":"` + p.ID + `"}`); n != 1 {
		t.Fatalf("after reading page %s, unread = %d, want 1", p.ID, n)
	}
	if items := list("").Items; items[0].PageID != other.ID || items[0].Read {
		t.Fatalf("page_id read touched another page: %+v", items[0])
	}
	if n := read(`{"page_id":""}`); n != 1 {
		t.Fatalf("empty page_id marked something read: unread = %d", n)
	}
	if n := read(`{"all":true}`); n != 0 {
		t.Fatalf("after all, unread = %d", n)
	}
	decode[errBody](t, bob.raw(http.MethodPost, "/api/v1/notifications/read", strings.NewReader("nope"), "application/json"), http.StatusBadRequest)

	// Alice's own note is untouched by bob's "all".
	if a := decode[notesBody](t, alice.do(http.MethodGet, "/api/v1/notifications", nil), http.StatusOK); len(a.Items) != 1 || *a.Unread != 1 {
		t.Fatalf("alice = %+v", a)
	}

	me := alice.do(http.MethodGet, "/api/v1/me", nil)
	m := decode[struct {
		Email  string
		Unread *int
		Push   []string
	}](t, me, http.StatusOK)
	if m.Email != "alice@example.com" || m.Unread == nil || *m.Unread != 1 || !strings.Contains(me.Body.String(), `"push":[]`) {
		t.Fatalf("me = %s", me.Body)
	}
	pl := decode[struct {
		Pages  []pageBody
		Unread *int
	}](t, alice.do(http.MethodGet, "/api/v1/pages", nil), http.StatusOK)
	if len(pl.Pages) != 2 || pl.Unread == nil || *pl.Unread != 1 {
		t.Fatalf("pages list = %+v", pl)
	}
}

func TestListHidesPagesNoLongerViewable(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.signIn("alice@example.com"), e.signIn("bob@example.com")
	p, q := alice.createPage("Gone"), alice.createPage("Kept")
	for _, id := range []string{p.ID, q.ID} {
		decode[struct{}](t, alice.do(http.MethodPut, "/api/v1/pages/"+id+"/shares", map[string]string{"email": "bob@example.com", "role": "viewer"}), http.StatusNoContent)
	}
	e.note(bob.id, alice.id, "share", q.ID, "")
	e.note(bob.id, alice.id, "share", p.ID, "")
	if got := decode[notesBody](t, bob.do(http.MethodGet, "/api/v1/notifications", nil), http.StatusOK); len(got.Items) != 2 || *got.Unread != 2 {
		t.Fatalf("before = %+v", got)
	}
	decode[struct{}](t, alice.do(http.MethodDelete, "/api/v1/pages/"+p.ID+"/shares/"+url.PathEscape("bob@example.com"), nil), http.StatusNoContent)

	got := decode[notesBody](t, bob.do(http.MethodGet, "/api/v1/notifications", nil), http.StatusOK)
	if len(got.Items) != 1 || got.Items[0].PageID != q.ID || *got.Unread != 1 {
		t.Fatalf("after unshare = %+v", got)
	}
	// A limit of one still finds the viewable note behind the hidden one.
	if got := decode[notesBody](t, bob.do(http.MethodGet, "/api/v1/notifications?limit=1", nil), http.StatusOK); len(got.Items) != 1 || got.Items[0].PageID != q.ID {
		t.Fatalf("limit=1 = %+v", got)
	}
	if m := decode[struct{ Unread int }](t, bob.do(http.MethodGet, "/api/v1/me", nil), http.StatusOK); m.Unread != 1 {
		t.Fatalf("me unread = %d", m.Unread)
	}
}

func TestPeopleEndpoint(t *testing.T) {
	e := newEnv(t)
	an, an2, _, cy := e.signIn("an@example.com"), e.signIn("an@example.org"), e.signIn("bo@example.com"), e.signIn("cy@example.com")
	p := an.createPage("Doc")
	for _, email := range []string{"an@example.org", "bo@example.com"} {
		decode[struct{}](t, an.do(http.MethodPut, "/api/v1/pages/"+p.ID+"/shares", map[string]string{"email": email, "role": "viewer"}), http.StatusNoContent)
	}
	type person struct{ Name, Email, Token string }
	got := decode[struct{ People []person }](t, an2.do(http.MethodGet, "/api/v1/pages/"+p.ID+"/people", nil), http.StatusOK)
	tokens := map[string]string{}
	for _, x := range got.People {
		tokens[x.Email] = x.Token
	}
	want := map[string]string{"an@example.com": "@an@example.com", "an@example.org": "@an@example.org", "bo@example.com": "@bo"}
	if len(got.People) != 3 || got.People[0].Name != "Name an@example.com" {
		t.Fatalf("people = %+v", got.People)
	}
	for email, tok := range want {
		if tokens[email] != tok {
			t.Errorf("token of %s = %q, want %q", email, tokens[email], tok)
		}
	}
	decode[errBody](t, cy.do(http.MethodGet, "/api/v1/pages/"+p.ID+"/people", nil), http.StatusNotFound)
}

func TestUnreadFailureDoesNotFailCoreEndpoints(t *testing.T) {
	broken, err := db.Open(filepath.Join(t.TempDir(), "broken.db"))
	if err != nil {
		t.Fatal(err)
	}
	broken.Close()
	e := newEnvWith(t, &fakeCapture{}, func(d *Deps) { d.Notify = notify.NewStore(broken, time.Now) })
	alice := e.signIn("alice@example.com")
	for _, path := range []string{"/api/v1/me", "/api/v1/pages"} {
		got := decode[struct{ Unread *int }](t, alice.do(http.MethodGet, path, nil), http.StatusOK)
		if got.Unread == nil || *got.Unread != 0 {
			t.Errorf("%s unread = %v, want 0", path, got.Unread)
		}
	}
}
