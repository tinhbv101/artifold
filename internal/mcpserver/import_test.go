package mcpserver

import (
	"encoding/base64"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"teampages/internal/importer"
	"teampages/internal/live"
	livedb "teampages/internal/live/db"
	"teampages/internal/live/doc"
	"teampages/internal/live/sheet"
)

func newImportEnv(t *testing.T) *env {
	t.Helper()
	e := newEnv(t)
	boards := live.NewServer(e.live, e.hub, liveAccess{e.pages, e.store}, []byte("test signing key"), []live.Kind{live.Board, sheet.Kind, doc.Kind, livedb.Kind}, time.Now)
	svc := importer.New(importer.Deps{Pages: e.pages, Live: boards, AppOrigin: appOrigin})
	srv := httptest.NewServer(New(e.keys, e.pages, e.data, boards, nil, e.notes, e.store, appOrigin, WithImporter(svc)))
	t.Cleanup(srv.Close)
	e.srv = srv
	return e
}

func TestImportTool(t *testing.T) {
	e := newImportEnv(t)
	_, key := e.user(t, "a@example.com")
	_, otherKey := e.user(t, "b@example.com")
	cs := e.session(t, key)
	var st importer.Status
	if msg := call(t, cs, "import", map[string]any{}, &st); !strings.Contains(msg, "chưa có lượt nhập") {
		t.Fatalf("status before any import: %q", msg)
	}
	data := base64.StdEncoding.EncodeToString([]byte("# Kế hoạch\n\n- việc một\n"))
	if msg := call(t, cs, "import", map[string]any{"filename": "kế hoạch.md", "data": data}, &st); msg != "" {
		t.Fatal(msg)
	}
	if st.State != importer.StateDone || len(st.Created) != 1 || st.Created[0].Kind != "doc" || !strings.HasPrefix(st.Created[0].URL, appOrigin+"/a/") {
		t.Fatalf("status %+v", st)
	}
	if msg := call(t, e.session(t, otherKey), "import", map[string]any{}, &st); !strings.Contains(msg, "chưa có lượt nhập") {
		t.Fatalf("other user sees the job: %q", msg)
	}
	csv := base64.StdEncoding.EncodeToString([]byte("Tên,Điểm\nAn,3\n"))
	if msg := call(t, cs, "import", map[string]any{"filename": "việc.csv", "data": csv, "as": "db"}, &st); msg != "" || len(st.Created) != 1 || st.Created[0].Kind != "db" {
		t.Fatalf("csv as db: %q %+v", msg, st)
	}
	if msg := call(t, cs, "import", map[string]any{"filename": "a.md", "data": "@@not base64"}, &st); !strings.Contains(msg, "base64") {
		t.Fatalf("bad base64: %q", msg)
	}
	big := strings.Repeat("A", maxImportBase64+8)
	if msg := call(t, cs, "import", map[string]any{"filename": "a.md", "data": big}, &st); !strings.Contains(msg, "20 MB") {
		t.Fatalf("too large: %q", msg)
	}
}
