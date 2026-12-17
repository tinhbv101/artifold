package live

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"teampages/internal/pages"
)

type libList struct {
	Items []struct {
		ID        int64           `json:"id"`
		Name      string          `json:"name"`
		AuthorID  int64           `json:"author_id"`
		Author    string          `json:"author"`
		CanDelete bool            `json:"can_delete"`
		Elements  json.RawMessage `json:"elements"`
		Preview   json.RawMessage `json:"preview"`
	} `json:"items"`
}

func (e *httpEnv) libItem(t *testing.T, tok string, id int64) (int, []byte) {
	t.Helper()
	resp, err := http.Get(fmt.Sprintf("%s/t/%s/_live/library/item?id=%d", e.url, tok, id))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func (e *httpEnv) libGet(t *testing.T, tok string) (int, libList) {
	t.Helper()
	resp, err := http.Get(e.url + "/t/" + tok + "/_live/library")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	var l libList
	if resp.StatusCode == http.StatusOK {
		must(t, json.Unmarshal(b, &l))
	}
	return resp.StatusCode, l
}

const libShapes = `[{"id":"e1","data":{"type":"shape","kind":"flow.process","x":0,"y":0,"w":100,"h":60}},` +
	`{"id":"e2","data":{"type":"shape","x":200,"y":0,"w":100,"h":60}},` +
	`{"id":"e3","data":{"type":"arrow","from":"e1","to":"e2"}}]`

func libBody(name, elements string) string {
	return fmt.Sprintf(`{"name":%q,"elements":%s}`, name, elements)
}

func TestLibraryAddListDelete(t *testing.T) {
	e := newHTTPEnv(t)
	admin := e.user(t, "admin@example.com")
	viewerTok := e.liveTok(e.page.ID, e.viewer.ID)
	st, body := e.post(t, viewerTok, "library", libBody("Cặp hình", libShapes))
	if st != http.StatusOK {
		t.Fatalf("viewer add: %d %s", st, body)
	}
	var added struct{ ID int64 }
	must(t, json.Unmarshal([]byte(body), &added))

	st, l := e.libGet(t, e.liveTok(e.page.ID, e.editor.ID))
	if st != http.StatusOK || len(l.Items) != 1 {
		t.Fatalf("list: %d %+v", st, l)
	}
	it := l.Items[0]
	if it.ID != added.ID || it.Name != "Cặp hình" || it.AuthorID != e.viewer.ID || it.Author != "viewer" || it.CanDelete {
		t.Errorf("item %+v", it)
	}
	if it.Elements != nil {
		t.Errorf("list carries full elements: %s", it.Elements)
	}
	var prev []map[string]any
	must(t, json.Unmarshal(it.Preview, &prev))
	if len(prev) != 3 || prev[2]["id"] != "e3" {
		t.Errorf("preview %s", it.Preview)
	}
	st, raw := e.libItem(t, e.liveTok(e.page.ID, e.editor.ID), added.ID)
	var full struct {
		ID       int64            `json:"id"`
		Name     string           `json:"name"`
		Elements []map[string]any `json:"elements"`
	}
	must(t, json.Unmarshal(raw, &full))
	if st != http.StatusOK || full.ID != added.ID || full.Name != "Cặp hình" || len(full.Elements) != 3 || full.Elements[2]["id"] != "e3" {
		t.Errorf("item: %d %s", st, raw)
	}
	if st, _ := e.libItem(t, e.liveTok(e.page.ID, e.editor.ID), added.ID+99); st != http.StatusNotFound {
		t.Errorf("missing item: %d", st)
	}
	if st, _ := e.libItem(t, e.memberTok(e.page.ID, e.editor.ID), added.ID); st != http.StatusForbidden {
		t.Errorf("content token item: %d", st)
	}

	del := fmt.Sprintf(`{"id":%d}`, added.ID)
	if st, _ := e.post(t, e.liveTok(e.page.ID, e.editor.ID), "library/delete", del); st != http.StatusForbidden {
		t.Errorf("other member delete: %d", st)
	}
	if st, _ := e.post(t, viewerTok, "library/delete", del); st != http.StatusNoContent {
		t.Errorf("author delete: %d", st)
	}
	if st, _ := e.post(t, viewerTok, "library/delete", del); st != http.StatusNotFound {
		t.Errorf("second delete: %d", st)
	}

	must(t, e.ps.SetShare(context.Background(), e.owner, e.page.ID, admin.Email, pages.RoleView))
	_, body = e.post(t, viewerTok, "library", libBody("B", libShapes))
	must(t, json.Unmarshal([]byte(body), &added))
	adminTok := e.liveTok(e.page.ID, admin.ID)
	if _, l := e.libGet(t, adminTok); len(l.Items) != 1 || !l.Items[0].CanDelete {
		t.Errorf("admin list %+v", l)
	}
	if st, _ := e.post(t, adminTok, "library/delete", fmt.Sprintf(`{"id":%d}`, added.ID)); st != http.StatusNoContent {
		t.Errorf("admin delete: %d", st)
	}
}

func TestLibraryNeedsLiveTokenAndAccess(t *testing.T) {
	e := newHTTPEnv(t)
	for name, tok := range map[string]string{
		"content token": e.memberTok(e.page.ID, e.editor.ID),
		"garbage":       "nope",
	} {
		if st, _ := e.libGet(t, tok); st != http.StatusForbidden {
			t.Errorf("%s list: %d", name, st)
		}
		if st, _ := e.post(t, tok, "library", libBody("x", libShapes)); st != http.StatusForbidden {
			t.Errorf("%s add: %d", name, st)
		}
	}
	tok := e.liveTok(e.page.ID, e.editor.ID)
	must(t, e.users.RemoveAllowed(context.Background(), e.editor.Email))
	if st, _ := e.libGet(t, tok); st != http.StatusForbidden {
		t.Errorf("removed member list: %d", st)
	}
	if st, _ := e.post(t, tok, "library", libBody("x", libShapes)); st != http.StatusForbidden {
		t.Errorf("removed member add: %d", st)
	}
}

func TestLibraryValidation(t *testing.T) {
	e := newHTTPEnv(t)
	tok := e.liveTok(e.page.ID, e.editor.ID)
	big := `[{"id":"e1","data":{"type":"text","x":0,"y":0,"text":"` + strings.Repeat("a", 210<<10) + `"}}]`
	cases := map[string]struct {
		body string
		want int
	}{
		"no name":         {libBody(" ", libShapes), http.StatusBadRequest},
		"long name":       {libBody(strings.Repeat("a", 101), libShapes), http.StatusBadRequest},
		"no elements":     {libBody("x", `[]`), http.StatusBadRequest},
		"bad id":          {libBody("x", `[{"id":"a b","data":{"type":"text","x":0,"y":0}}]`), http.StatusBadRequest},
		"duplicate id":    {libBody("x", `[{"id":"a","data":{"type":"text","x":0,"y":0}},{"id":"a","data":{"type":"text","x":0,"y":0}}]`), http.StatusBadRequest},
		"board validator": {libBody("x", `[{"id":"a","data":{"type":"shape","x":"left","y":0}}]`), http.StatusBadRequest},
		"outside arrow":   {libBody("x", `[{"id":"a","data":{"type":"text","x":0,"y":0}},{"id":"b","data":{"type":"arrow","from":"a","to":"zz"}}]`), http.StatusBadRequest},
		"not an object":   {libBody("x", `[{"id":"a","data":5}]`), http.StatusBadRequest},
		"too big":         {libBody("x", big), http.StatusRequestEntityTooLarge},
		"broken json":     {`{"name":`, http.StatusBadRequest},
	}
	for name, c := range cases {
		e.clock.add(time.Second)
		if st, body := e.post(t, tok, "library", c.body); st != c.want {
			t.Errorf("%s: %d %s", name, st, body)
		}
	}
	if _, l := e.libGet(t, tok); len(l.Items) != 0 {
		t.Errorf("stored %d items", len(l.Items))
	}
}

func TestLibraryItemCap(t *testing.T) {
	e := newHTTPEnv(t)
	tok := e.liveTok(e.page.ID, e.editor.ID)
	ctx := context.Background()
	for i := range maxLibraryItems {
		if _, err := e.srv.store.db.ExecContext(ctx, `INSERT INTO team_library(name, author_id, elements, preview, created_at) VALUES (?, ?, ?, '[]', 0)`,
			fmt.Sprintf("i%d", i), e.owner.ID, libShapes); err != nil {
			t.Fatal(err)
		}
	}
	if st, body := e.post(t, tok, "library", libBody("x", libShapes)); st != http.StatusConflict {
		t.Errorf("over cap: %d %s", st, body)
	}
}

func TestLibraryRateLimited(t *testing.T) {
	e := newHTTPEnv(t)
	tok := e.liveTok(e.page.ID, e.editor.ID)
	last := 0
	for range libraryPerSecond + 1 {
		last, _ = e.post(t, tok, "library", libBody("x", libShapes))
	}
	if last != http.StatusTooManyRequests {
		t.Errorf("burst: %d", last)
	}
}

func (a testAccess) IsAdmin(ctx context.Context, id int64) (bool, error) {
	u, err := a.users.UserByID(ctx, id)
	return u.IsAdmin, err
}

func TestLibraryPreviewIsSmall(t *testing.T) {
	e := newHTTPEnv(t)
	tok := e.liveTok(e.page.ID, e.editor.ID)
	img := `{"id":"img","data":{"type":"image","x":0,"y":0,"w":50,"h":50,"src":"data:image/png;base64,` + strings.Repeat("A", 150<<10) + `"}}`
	parts := []string{img, `{"id":"r","data":{"type":"record","x":0,"y":0,"w":200,"title":"T","sections":[[{"text":"` + strings.Repeat("b", 2000) + `"}]]}}`,
		`{"id":"b","data":{"type":"arrow","from":"img","to":"r","toRow":0}}`, `{"id":"a","data":{"type":"arrow","from":"img","to":"s59"}}`}
	for i := range 60 {
		parts = append(parts, fmt.Sprintf(`{"id":"s%d","data":{"type":"shape","x":%d,"y":0,"w":10,"h":10,"text":"chữ","fill":"yellow"}}`, i, i*20))
	}
	if st, body := e.post(t, tok, "library", libBody("Lớn", "["+strings.Join(parts, ",")+"]")); st != http.StatusOK {
		t.Fatalf("add: %d %s", st, body)
	}
	_, l := e.libGet(t, tok)
	if len(l.Items) != 1 || len(l.Items[0].Preview) > 8<<10 {
		t.Fatalf("preview %d bytes", len(l.Items[0].Preview))
	}
	var prev []struct {
		ID   string         `json:"id"`
		Data map[string]any `json:"data"`
	}
	must(t, json.Unmarshal(l.Items[0].Preview, &prev))
	byID := map[string]map[string]any{}
	for _, p := range prev {
		byID[p.ID] = p.Data
	}
	for _, k := range []string{"src", "text", "sections", "title"} {
		for id, d := range byID {
			if _, ok := d[k]; ok {
				t.Errorf("%s keeps %s", id, k)
			}
		}
	}
	if byID["s0"]["fill"] != nil || byID["s0"]["type"] != "shape" || byID["s0"]["w"] != float64(10) {
		t.Errorf("shape preview %v", byID["s0"])
	}
	if _, ok := byID["a"]; ok {
		t.Errorf("arrow to a dropped element kept")
	}
	if b := byID["b"]; b == nil || b["from"] != "img" || b["to"] != "r" || b["toRow"] != float64(0) {
		t.Errorf("arrow preview %v", b)
	}
}

func TestLibraryReadsRateLimited(t *testing.T) {
	e := newHTTPEnv(t)
	tok := e.liveTok(e.page.ID, e.editor.ID)
	last := 0
	for range libraryReadsPerSecond + 1 {
		last, _ = e.libGet(t, tok)
	}
	if last != http.StatusTooManyRequests {
		t.Errorf("list burst: %d", last)
	}
	e.clock.add(time.Second)
	for range libraryReadsPerSecond {
		e.libItem(t, tok, 1)
	}
	if st, _ := e.libItem(t, tok, 1); st != http.StatusTooManyRequests {
		t.Errorf("item burst: %d", st)
	}
}

func TestLibraryPerUserCap(t *testing.T) {
	e := newHTTPEnv(t)
	ctx := context.Background()
	for i := range maxLibraryPerUser {
		if _, err := e.srv.LibraryAdd(ctx, e.editor.ID, fmt.Sprintf("i%d", i), json.RawMessage(libShapes)); err != nil {
			t.Fatal(err)
		}
	}
	if st, body := e.post(t, e.liveTok(e.page.ID, e.editor.ID), "library", libBody("x", libShapes)); st != http.StatusConflict || !strings.Contains(body, "50") {
		t.Errorf("over the per-user cap: %d %s", st, body)
	}
	if st, body := e.post(t, e.liveTok(e.page.ID, e.viewer.ID), "library", libBody("x", libShapes)); st != http.StatusOK {
		t.Errorf("another member: %d %s", st, body)
	}
}

func TestLibraryItemRefusesPost(t *testing.T) {
	e := newHTTPEnv(t)
	tok := e.liveTok(e.page.ID, e.editor.ID)
	if st, body := e.post(t, tok, "library/item?id=1", "{}"); st != http.StatusMethodNotAllowed {
		t.Errorf("POST library/item: %d %s", st, body)
	}
}

func TestLibraryPerUserCapUnderParallelAdds(t *testing.T) {
	e := newHTTPEnv(t)
	ctx := context.Background()
	for i := range maxLibraryPerUser - 5 {
		if _, err := e.srv.LibraryAdd(ctx, e.editor.ID, fmt.Sprintf("i%d", i), json.RawMessage(libShapes)); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Go(func() {
			_, err := e.srv.LibraryAdd(ctx, e.editor.ID, fmt.Sprintf("p%d", i), json.RawMessage(libShapes))
			if err != nil && !errors.Is(err, errLibraryUserFull) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	var n int
	must(t, e.srv.store.db.QueryRow(`SELECT count(*) FROM team_library WHERE author_id = ?`, e.editor.ID).Scan(&n))
	if n != maxLibraryPerUser {
		t.Errorf("member has %d items, cap %d", n, maxLibraryPerUser)
	}
}
