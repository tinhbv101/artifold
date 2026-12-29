package mcpserver

import (
	"encoding/base64"
	"slices"
	"strings"
	"testing"
)

func pathsOf(files []FileOut) string {
	var out []string
	for _, f := range files {
		out = append(out, f.Path)
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

func TestMCP_UpdateKeepsFilesByPath(t *testing.T) {
	e := newEnv(t)
	_, key := e.user(t, "a@example.com")
	cs := e.session(t, key)
	png := base64.StdEncoding.EncodeToString(pngBytes)
	var pub PublishOut
	mustCall(t, cs, "publish", PublishIn{Title: "T", Files: append(site("v1"), FileIn{Path: "img/logo.png", Content: png, Encoding: "base64"}, FileIn{Path: "old.txt", Content: "cũ"})}, &pub)

	for name, c := range map[string]struct {
		in   UpdateIn
		want string
	}{
		"unknown path":    {UpdateIn{Keep: []string{"img/none.png"}}, "img/none.png"},
		"sent and kept":   {UpdateIn{Keep: []string{"index.html"}}, "index.html"},
		"kept twice":      {UpdateIn{Keep: []string{"old.txt", "old.txt"}}, "old.txt"},
		"unknown version": {UpdateIn{BaseVersion: 9, Keep: []string{"old.txt"}}, "current version is 1"},
	} {
		c.in.ID, c.in.Files = pub.ID, site("v2")
		c.in.BaseVersion = max(c.in.BaseVersion, 1)
		if msg := call(t, cs, "update", c.in, nil); !strings.Contains(msg, c.want) {
			t.Errorf("%s: %q", name, msg)
		}
	}

	var upd UpdateOut
	mustCall(t, cs, "update", UpdateIn{ID: pub.ID, BaseVersion: 1, Files: site("v2"), Keep: []string{"img/logo.png"}}, &upd)
	if upd.Version != 2 || strings.Join(upd.Removed, " ") != "old.txt" {
		t.Fatalf("update = %+v", upd)
	}
	var rd ReadOut
	mustCall(t, cs, "read", ReadIn{ID: pub.ID}, &rd)
	if got := pathsOf(rd.Files); got != "img/logo.png index.html" {
		t.Errorf("files = %s", got)
	}
	for _, f := range rd.Files {
		if f.Path == "img/logo.png" && f.Size != len(pngBytes) {
			t.Errorf("logo = %+v", f)
		}
	}
	upd = UpdateOut{}
	mustCall(t, cs, "update", UpdateIn{ID: pub.ID, BaseVersion: 2, Files: site("v3"), Keep: []string{"img/logo.png"}}, &upd)
	if len(upd.Removed) != 0 {
		t.Errorf("nothing was dropped: %+v", upd)
	}
}

func TestMCP_ReadsOnlyTheFilesAskedFor(t *testing.T) {
	e := newEnv(t)
	_, key := e.user(t, "a@example.com")
	cs := e.session(t, key)
	var pub PublishOut
	mustCall(t, cs, "publish", PublishIn{Title: "T", Files: append(site("v1"), FileIn{Path: "a.css", Content: "a"}, FileIn{Path: "b.css", Content: "b"})}, &pub)
	var rd ReadOut
	mustCall(t, cs, "read", ReadIn{ID: pub.ID, Paths: []string{"b.css"}}, &rd)
	if len(rd.Files) != 1 || rd.Files[0].Path != "b.css" || rd.Files[0].Content != "b" || strings.Join(rd.Others, " ") != "a.css index.html" {
		t.Errorf("read = %+v", rd)
	}
	if msg := call(t, cs, "read", ReadIn{ID: pub.ID, Paths: []string{"b.css", "none.css"}}, nil); !strings.Contains(msg, "none.css") {
		t.Errorf("unknown path: %q", msg)
	}
}

func TestMCP_UpdateComparesFilesWithoutTheirSharedFolder(t *testing.T) {
	e := newEnv(t)
	_, key := e.user(t, "a@example.com")
	cs := e.session(t, key)
	dist := func(text string) []FileIn {
		return []FileIn{{Path: "dist/index.html", Content: text}, {Path: "dist/app.css", Content: "a"}, {Path: "dist/logo.txt", Content: "l"}}
	}
	var pub PublishOut
	mustCall(t, cs, "publish", PublishIn{Title: "T", Files: dist("1")}, &pub)
	files := func(want string) {
		t.Helper()
		var rd ReadOut
		mustCall(t, cs, "read", ReadIn{ID: pub.ID}, &rd)
		if got := pathsOf(rd.Files); got != want {
			t.Errorf("files = %s, want %s", got, want)
		}
	}
	var upd UpdateOut
	mustCall(t, cs, "update", UpdateIn{ID: pub.ID, BaseVersion: 1, Files: dist("2")}, &upd)
	if len(upd.Removed) != 0 {
		t.Errorf("removed = %v", upd.Removed)
	}
	upd = UpdateOut{}
	mustCall(t, cs, "update", UpdateIn{ID: pub.ID, BaseVersion: 2, Files: dist("3")[:1], Keep: []string{"logo.txt"}}, &upd)
	if strings.Join(upd.Removed, " ") != "app.css" {
		t.Errorf("removed = %v", upd.Removed)
	}
	files("index.html logo.txt")
	mustCall(t, cs, "update", UpdateIn{ID: pub.ID, BaseVersion: 3, Files: []FileIn{{Path: "css/a.css", Content: "a"}}, Keep: []string{"index.html"}}, &upd)
	files("css/a.css index.html")
}

func TestMCP_UpdateKeepsTheRootPageBesideAFolderWithItsOwn(t *testing.T) {
	e := newEnv(t)
	_, key := e.user(t, "a@example.com")
	cs := e.session(t, key)
	var pub PublishOut
	mustCall(t, cs, "publish", PublishIn{Title: "T", Files: []FileIn{{Path: "index.html", Content: "root"}, {Path: "docs/index.html", Content: "1"}, {Path: "docs/a.html", Content: "a"}}}, &pub)
	var upd UpdateOut
	mustCall(t, cs, "update", UpdateIn{ID: pub.ID, BaseVersion: 1, Files: []FileIn{{Path: "docs/index.html", Content: "2"}}, Keep: []string{"index.html", "docs/a.html"}}, &upd)
	var rd ReadOut
	mustCall(t, cs, "read", ReadIn{ID: pub.ID}, &rd)
	got := map[string]string{}
	for _, f := range rd.Files {
		got[f.Path] = f.Content
	}
	if len(upd.Removed) != 0 || len(got) != 3 || got["index.html"] != "root" || got["docs/index.html"] != "2" || got["docs/a.html"] != "a" {
		t.Errorf("removed %v, files %v", upd.Removed, got)
	}
}
