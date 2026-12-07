package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"teampages/internal/content"
	"teampages/internal/pages"
)

// tokenVersion returns the version a content URL's token grants.
func tokenVersion(t *testing.T, contentURL string) int {
	t.Helper()
	rest, ok := strings.CutPrefix(contentURL, testCfg.ContentOrigin+"/t/")
	if !ok {
		t.Fatalf("not a content URL: %q", contentURL)
	}
	seg, _, _ := strings.Cut(rest, "/")
	tok, err := content.Verify(testCfg.SigningKey, seg, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return tok.Version
}

func TestVersionHistory(t *testing.T) {
	e := newTestEnv(t)
	owner, viewer, stranger := e.login(t, "owner@x.com"), e.login(t, "viewer@x.com"), e.login(t, "s@x.com")
	p := owner.create("Page")
	ctx := context.Background()
	if err := e.ps.SetShare(ctx, owner.user, p.ID, viewer.user.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	if w := owner.postVersion(p.ID, 1); w.Code != http.StatusSeeOther {
		t.Fatalf("v2: %d", w.Code)
	}
	base := "/a/" + p.ID

	w := viewer.get(base+"/versions", "HX-Request", "true")
	body := w.Body.String()
	if w.Code != http.StatusOK || !strings.Contains(body, "v2") || !strings.Contains(body, base+"?v=1") {
		t.Fatalf("history: %d %s", w.Code, body)
	}
	if strings.Contains(body, "/restore") {
		t.Error("viewer sees a restore button")
	}
	if !strings.Contains(owner.get(base+"/versions").Body.String(), base+"/versions/1/restore") {
		t.Error("owner has no restore button for v1")
	}
	if w := stranger.get(base + "/versions"); w.Code != http.StatusNotFound {
		t.Errorf("stranger history = %d", w.Code)
	}

	// Preview signs the old version, and so does the refresh endpoint it uses.
	w = viewer.get(base + "?v=1")
	m := iframeSrc.FindStringSubmatch(w.Body.String())
	if w.Code != http.StatusOK || m == nil || tokenVersion(t, m[1]) != 1 {
		t.Fatalf("preview: %d %v", w.Code, m)
	}
	if !strings.Contains(w.Body.String(), `data-endpoint="`+base+`/frame-url?v=1"`) {
		t.Error("preview refresh endpoint lacks ?v=1")
	}
	var got struct{ URL string }
	w = viewer.get(base+"/frame-url?v=1", "X-Requested-With", "fetch")
	if err := json.NewDecoder(w.Body).Decode(&got); err != nil || tokenVersion(t, got.URL) != 1 {
		t.Fatalf("frame-url?v=1: %v %q", err, got.URL)
	}
	for _, bad := range []string{"?v=9", "?v=0", "?v=x"} {
		if w := viewer.get(base + bad); w.Code != http.StatusNotFound {
			t.Errorf("view %s = %d", bad, w.Code)
		}
		if w := viewer.get(base+"/frame-url"+bad, "X-Requested-With", "fetch"); w.Code != http.StatusNotFound {
			t.Errorf("frame-url %s = %d", bad, w.Code)
		}
	}

	if w := viewer.form(base+"/versions/1/restore", url.Values{}); w.Code != http.StatusForbidden {
		t.Errorf("viewer restore = %d", w.Code)
	}
	w = owner.form(base+"/versions/1/restore", url.Values{})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != base {
		t.Fatalf("restore: %d %s", w.Code, w.Body)
	}
	if cur, _ := e.ps.Get(ctx, owner.user, p.ID); cur.CurrentVersion != 3 {
		t.Errorf("current = %d, want 3", cur.CurrentVersion)
	}
	if w := owner.do(http.MethodPost, base+"/versions/1/restore", nil, "", false); w.Code != http.StatusForbidden {
		t.Errorf("restore without csrf = %d", w.Code)
	}
}

func TestTrashedViewHidesActions(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@x.com")
	p := owner.create("Page")
	owner.postVersion(p.ID, 1)
	owner.form("/a/"+p.ID+"/delete", url.Values{})
	base := "/a/" + p.ID
	for _, path := range []string{base, base + "?v=1", base + "/versions"} {
		body := owner.get(path).Body.String()
		// The trash banner's own /restore form stays; version restore and other writes must go.
		for _, hidden := range []string{"/versions/1/restore\"", "/pin\"", "/comments\"", "/versions\" enctype"} {
			if strings.Contains(body, base+hidden) {
				t.Errorf("%s shows %s on a trashed page", path, hidden)
			}
		}
	}
}
