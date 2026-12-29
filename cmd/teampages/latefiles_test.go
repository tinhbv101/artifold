package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"teampages/internal/content"
	"teampages/internal/pages"
)

func TestAnOpenPageLoadsItsFilesOnlyWhileItsReaderMay(t *testing.T) {
	a, cfg := newTestApp(t)
	ctx := context.Background()
	owner, reader := signIn(t, a.handler, a.store, cfg.SigningKey, "owner@example.com"), signIn(t, a.handler, a.store, cfg.SigningKey, "reader@example.com")
	ou, err := a.store.SessionUser(ctx, owner.sess)
	if err != nil {
		t.Fatal(err)
	}
	ru, err := a.store.SessionUser(ctx, reader.sess)
	if err != nil {
		t.Fatal(err)
	}
	p, err := a.pages.Create(ctx, ou, "T", []pages.File{{Path: "index.html", Data: []byte("<p>x")}, {Path: "a.css", Data: []byte("p{}")}})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.pages.SetShare(ctx, ou, p.ID, ru.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	get := func(uid, session int64) int {
		tok := content.Sign(cfg.SigningKey, content.Token{PageID: p.ID, Version: 1, Exp: time.Now().Add(-time.Hour), UserID: uid, Session: session})
		r, w := httptest.NewRequest(http.MethodGet, cfg.ContentOrigin+"/t/"+tok+"/a.css", nil), httptest.NewRecorder()
		a.handler.ServeHTTP(w, r)
		return w.Code
	}
	if o, r := get(ou.ID, ou.Session), get(ru.ID, ru.Session); o != 200 || r != 200 {
		t.Fatalf("with access = %d %d", o, r)
	}
	if err := a.pages.RemoveShare(ctx, ou, p.ID, ru.Email); err != nil {
		t.Fatal(err)
	}
	if code := get(ru.ID, ru.Session); code != 403 {
		t.Errorf("after the share is gone = %d", code)
	}
	if err := a.store.DeleteSession(ctx, owner.sess); err != nil {
		t.Fatal(err)
	}
	if code := get(ou.ID, ou.Session); code != 403 {
		t.Errorf("after sign-out = %d", code)
	}
}
