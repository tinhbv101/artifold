package content

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestTheSeedOfALivePageIsNotServed(t *testing.T) {
	const marker, live = "_rt/doc@1.js", `<html><script src="_rt/doc@1.js"></script></html>`
	cases := []struct {
		name, index, path string
		want              int
	}{
		{"its own seed", live, "doc.json", 404},
		{"its own seed in capitals", live, "DOC.json", 404},
		{"its own seed, escaped", live, "doc%2Ejson", 404},
		{"another file", live, "photo.json", 200},
		{"the seed name in a folder", live, "sub/doc.json", 200},
		{"the seed of another kind left behind", live, "tasks.json", 404},
		{"a seed when the page cannot be read", "", "doc.json", 404},
		{"the same name on a plain page", "<h1>hi</h1>", "doc.json", 200},
		{"the page itself", live, "index.html", 200},
	}
	now := time.Unix(1_800_000_000, 0)
	for _, c := range cases {
		dir := t.TempDir()
		files := map[string]string{"index.html": c.index, "doc.json": "{}", "photo.json": "{}", "tasks.json": "{}", "sub/doc.json": "{}"}
		if c.index == "" {
			delete(files, "index.html")
		}
		for p, body := range files {
			full := filepath.Join(dir, filepath.FromSlash(p))
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		h := NewHandler([]byte("k"), func(_ string, _ int, p string) string { return filepath.Join(dir, filepath.FromSlash(p)) }, nil, nil, nil, nil,
			func() time.Time { return now }, WithSeeds(map[string]string{marker: "doc.json", "_rt/tasks@1.js": "tasks.json"}))
		for who, tok := range map[string]Token{"visitor": {Public: true}, "member": {UserID: 1}, "render": {Render: true, RenderFor: 1}} {
			tok.PageID, tok.Version, tok.Exp = testPageID, 1, now.Add(time.Minute)
			for _, method := range []string{"GET", "HEAD"} {
				w := httptest.NewRecorder()
				h.ServeHTTP(w, httptest.NewRequest(method, "/t/"+Sign([]byte("k"), tok)+"/"+c.path, nil))
				if w.Code != c.want {
					t.Errorf("%s, %s %s: %d, want %d", c.name, who, method, w.Code, c.want)
				}
			}
		}
	}
}
