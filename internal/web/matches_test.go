package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"teampages/internal/pages"
)

func (e testEnv) readFiles(t *testing.T, text string) {
	t.Helper()
	f, ok, err := e.ps.NextFile(context.Background(), true)
	if err != nil || !ok {
		t.Fatalf("no file to read: %v", err)
	}
	if err := e.ps.StoreFileText(context.Background(), f, text); err != nil {
		t.Fatal(err)
	}
}

func TestListShowsFilesAndComments(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	owner, stranger := e.login(t, "owner@x.com"), e.login(t, "s@x.com")
	p := owner.create("Kế hoạch")
	owner.upload("/a/"+p.ID+"/attachments", `hop-dong<b>.pdf`, []byte("%PDF-1.4"), false)
	e.readFiles(t, "một\fđiều <script>alert(1)</script> zebra & hai")
	if _, err := e.ps.AddComment(ctx, owner.user, p.ID, `zebra <img src=x>`); err != nil {
		t.Fatal(err)
	}
	for _, hdr := range [][]string{nil, {"HX-Request", "true"}} {
		got := owner.get("/?tab=mine&q=zebra", hdr...).Body.String()
		for _, want := range []string{"Trong tệp và bình luận", `href="/a/` + p.ID + `/attachments/1?page=2"`, "hop-dong&lt;b&gt;.pdf", "trang 2",
			"&lt;script&gt;alert(1)&lt;/script&gt; <mark>zebra</mark> &amp; hai", `href="/a/` + p.ID + `#comments"`, "<mark>zebra</mark> &lt;img src=x&gt;"} {
			if !strings.Contains(got, want) {
				t.Errorf("%v: list lacks %q", hdr, want)
			}
		}
		if strings.Contains(got, "<script>alert") || strings.Contains(got, "<img src=x>") {
			t.Error("text of a file or comment reached the page unescaped")
		}
	}
	for path, hdr := range map[string][]string{"/?tab=mine": nil, "/?tab=trash&q=zebra": nil, "/?tab=mine&q=giraffe": nil} {
		if got := owner.get(path, hdr...).Body.String(); strings.Contains(got, "Trong tệp và bình luận") {
			t.Errorf("%s shows the section", path)
		}
	}
	if got := stranger.get("/?tab=all&q=zebra").Body.String(); strings.Contains(got, "<mark>") || strings.Contains(got, "Trong tệp") {
		t.Error("a stranger sees a match")
	}
}

func TestQuickOpenHasFilesAndCommentsApart(t *testing.T) {
	e := newTestEnv(t)
	owner, stranger := e.login(t, "owner@x.com"), e.login(t, "s@x.com")
	p := owner.create("Kế hoạch")
	owner.upload("/a/"+p.ID+"/attachments", "so-lieu.csv", []byte("a,b"), false)
	e.readFiles(t, "zebra,1")
	if _, err := e.ps.AddComment(context.Background(), owner.user, p.ID, "hỏi zebra"); err != nil {
		t.Fatal(err)
	}
	quick := func(c client) (out struct{ Pages, Matches []quickItem }) {
		t.Helper()
		if err := json.Unmarshal(c.get("/quick?q=zebra").Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	got := quick(owner)
	if len(got.Pages) != 0 || len(got.Matches) != 2 {
		t.Fatalf("quick = %+v", got)
	}
	titles := map[string]string{}
	for _, m := range got.Matches {
		titles[m.URL] = m.Title + " | " + m.Owner
	}
	if titles["/a/"+p.ID+"/attachments/1/download"] != "so-lieu.csv | Kế hoạch" || titles["/a/"+p.ID+"#comments"] != "hỏi zebra | Bình luận · Kế hoạch" {
		t.Errorf("matches = %v", titles)
	}
	if got := quick(stranger); len(got.Matches) != 0 {
		t.Errorf("a stranger's quick open = %+v", got)
	}
}

func TestViewerOpensAtTheMatch(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@x.com")
	p := owner.create("Page")
	owner.upload("/a/"+p.ID+"/attachments", "a.pdf", []byte("%PDF-1.4"), false)
	for query, want := range map[string]string{"?page=3": `/view#page=3"`, "?comment=12": `/view#comment=12"`, "": `/view"`, "?page=x%22": `/view"`, "?page=-1": `/view"`} {
		w := owner.get("/a/" + p.ID + "/attachments/1" + query)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: %d, lacks %s", query, w.Code, want)
		}
	}
}

func TestStatusPageCountsReadFiles(t *testing.T) {
	e := newTestEnv(t)
	admin, owner := e.login(t, "admin@example.com"), e.login(t, "owner@x.com")
	p := owner.create("Page")
	for i, name := range []string{"a.pdf", "b.pdf", "c.txt"} {
		owner.upload("/a/"+p.ID+"/attachments", name, []byte(map[bool]string{true: "%PDF-1.4", false: "chữ"}[i < 2]), false)
	}
	if err := e.ps.StoreFileText(context.Background(), func() pages.FileRead {
		f, _, err := e.ps.NextFile(context.Background(), false)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}(), "chữ"); err != nil {
		t.Fatal(err)
	}
	got := admin.get("/admin/status").Body.String()
	for _, want := range []string{"Tìm trong tệp đính kèm", fmt.Sprintf("%d PDF đang chờ", 2), "Đã đọc: 1", "Chrome"} {
		if !strings.Contains(got, want) {
			t.Errorf("status lacks %q", want)
		}
	}
}
