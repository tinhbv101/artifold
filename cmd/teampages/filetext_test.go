package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"teampages/internal/archive"
	"teampages/internal/live"
	"teampages/internal/pages"
)

func TestFileTextAndFileCommentsStayOutOfEveryOtherSurface(t *testing.T) {
	a, cfg := newTestApp(t)
	ctx := context.Background()
	owner := mustUser(t, a, "owner@example.com")
	kinds := map[string][]pages.File{
		"plain": {{Path: "index.html", Data: []byte("<p>body</p>")}},
		"board": {{Path: "index.html", Data: []byte(`<script src="/_rt/whiteboard@1.js"></script>`)}},
	}
	for name, files := range kinds {
		p, err := a.pages.Create(ctx, owner, name, files)
		if err != nil {
			t.Fatal(err)
		}
		if name == "board" {
			if _, err := a.liveSrv.Write(ctx, owner.ID, p.ID, []live.Op{{Op: "set", Coll: "elements", ID: "e1", Data: json.RawMessage(`{"type":"text","x":0,"y":0,"text":"body"}`)}}); err != nil {
				t.Fatal(err)
			}
		}
		at, err := a.pages.AddAttachment(ctx, owner, p.ID, "a.pdf", strings.NewReader("%PDF-1.4"))
		if err != nil {
			t.Fatal(err)
		}
		f, ok, err := a.pages.NextFile(ctx, true)
		if err != nil || !ok || f.AttachmentID != at.ID {
			t.Fatalf("next file %+v %v %v", f, ok, err)
		}
		if err := a.pages.StoreFileText(ctx, f, "quokka"); err != nil {
			t.Fatal(err)
		}
		if _, err := a.pages.AddAttachmentComment(ctx, owner.ID, p.ID, at.ID, pages.AttachmentCommentIn{PageNo: 1, W: 0.1, H: 0.1, Body: "wombat"}); err != nil {
			t.Fatal(err)
		}
		leaks := func(where, text string) {
			t.Helper()
			for _, word := range []string{"quokka", "wombat"} {
				if strings.Contains(text, word) {
					t.Errorf("%s: %s has %q", name, where, word)
				}
			}
		}
		_, body, _, err := searchRender(a.pages, a.live, a.liveSrv.Kind)(ctx, p.ID)
		if err != nil || !strings.Contains(body, "body") {
			t.Fatalf("render = %q %v", body, err)
		}
		leaks("text for the page index, search by meaning and Ask", body)

		if p, err = a.pages.Get(ctx, owner, p.ID); err != nil {
			t.Fatal(err)
		}
		public, err := siteText(a.pages, a.live, a.liveSrv.Kind)(ctx, pages.SiteEntry{PageID: p.ID, Version: p.CurrentVersion, LiveKind: p.LiveKind})
		if err != nil {
			t.Fatal(err)
		}
		leaks("site search text", public)

		c := signIn(t, a.handler, a.store, cfg.SigningKey, owner.Email)
		token, err := a.pages.EnablePublicLink(ctx, owner, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodGet, "http://"+appHost+"/p/"+token, nil)
		w := httptest.NewRecorder()
		a.handler.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("public page = %d", w.Code)
		}
		leaks("public page", w.Body.String())
		leaks("page view", c.do(http.MethodGet, "/a/"+p.ID, nil, "").Body.String())

		ms, err := a.pages.Matches(ctx, owner, pages.ListFilter{Tab: pages.TabAll, Query: "quokka"}, 20)
		if err != nil || len(ms) == 0 {
			t.Errorf("%s: search finds %d files, %v", name, len(ms), err)
		}
	}
	for _, word := range []string{"quokka", "wombat"} {
		if hits, err := a.pages.SearchIndex().Search(ctx, word, 10); err != nil || len(hits) != 0 {
			t.Errorf("page index finds %q: %v %v", word, hits, err)
		}
	}
	var out bytes.Buffer
	if err := archive.NewExporter(nil, archive.PageSource(a.pages, a.liveSrv), archive.MaxExportBytes, time.Now).Write(ctx, &out, owner, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil || len(zr.File) < 4 {
		t.Fatalf("export has %d files, %v", len(zr.File), err)
	}
	for _, f := range zr.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte("quokka")) || bytes.Contains(data, []byte("wombat")) {
			t.Errorf("export file %s has text of a file or its comment", f.Name)
		}
	}
}

func TestUploadsAreReadInTheBackground(t *testing.T) {
	a, _ := newTestApp(t)
	ctx, stop := context.WithCancel(context.Background())
	wait := startSearch(ctx, a)
	defer func() { stop(); wait() }()
	owner := mustUser(t, a, "owner@example.com")
	p, err := a.pages.Create(ctx, owner, "Plain", []pages.File{{Path: "index.html", Data: []byte("x")}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.pages.AddAttachment(ctx, owner, p.ID, "a.txt", strings.NewReader("con quokka")); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		ms, err := a.pages.Matches(ctx, owner, pages.ListFilter{Tab: pages.TabAll, Query: "quokka"}, 20)
		if err != nil {
			t.Fatal(err)
		}
		if len(ms) == 1 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the upload was never read")
		}
	}
}
