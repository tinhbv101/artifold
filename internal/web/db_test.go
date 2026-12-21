package web

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"teampages/internal/importer"
	"teampages/internal/live"
	livedb "teampages/internal/live/db"
	"teampages/internal/pages"
	"teampages/internal/templates"
)

func (c client) createDB(title string, seed string) pages.Page {
	c.t.Helper()
	p, err := c.ps.Create(context.Background(), c.user, title, templates.Shell(livedb.Kind.Name, title, []byte(seed)))
	if err != nil {
		c.t.Fatal(err)
	}
	return p
}

func TestDBExportCSVAndXLSX(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@example.com")
	viewer := e.login(t, "viewer@example.com")
	stranger := e.login(t, "stranger@example.com")
	projects := owner.createDB("Dự án", `{"props":[{"name":"Chi phí","type":"number"}],"rows":[{"title":"Web","values":{"Chi phí":10}},{"title":"App","values":{"Chi phí":5}}]}`)
	tasks := owner.createDB("Việc", `{"props":[{"name":"Ghi chú","type":"text"}],"rows":[{"title":"=Một","values":{"Ghi chú":"@x"}}]}`)
	ctx := context.Background()
	if err := e.ps.SetShare(ctx, owner.user, tasks.ID, "viewer@example.com", pages.RoleView); err != nil {
		t.Fatal(err)
	}
	_, err := e.live.Update(ctx, owner.user.ID, tasks.ID, livedb.Kind.Name, 10, func(int64, []live.Record) ([]live.Op, error) {
		return []live.Op{
			{Op: "set", Coll: "props", ID: "rel", Data: []byte(`{"at":"a8","name":"Dự án","type":"relation","target":"` + projects.ID + `"}`)},
			{Op: "set", Coll: "props", ID: "sum", Data: []byte(`{"at":"a9","name":"Tổng","type":"rollup","rollup":{"rel":"rel","prop":"p1","fn":"sum"}}`)},
			{Op: "patch", Coll: "rows", ID: "r1", Fields: map[string]json.RawMessage{"rel": json.RawMessage(`["r1","r2"]`)}},
		}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	w := owner.get("/a/" + tasks.ID + "/export.csv")
	if w.Code != http.StatusOK || !strings.Contains(w.Header().Get("Content-Type"), "text/csv") {
		t.Fatalf("owner csv: %d %s", w.Code, w.Header())
	}
	if want := "Tên,Ghi chú,Dự án,Tổng\n'=Một,'@x,\"Web, App\",15\n"; strings.TrimPrefix(w.Body.String(), "\ufeff") != want {
		t.Errorf("owner csv = %q", w.Body.String())
	}
	w = viewer.get("/a/" + tasks.ID + "/export.csv")
	if want := "'=Một,'@x,Không có quyền,Không có quyền"; w.Code != http.StatusOK || !strings.Contains(w.Body.String(), want) {
		t.Errorf("viewer csv = %d %q", w.Code, w.Body.String())
	}
	if w := viewer.get("/a/" + tasks.ID + "/export.xlsx"); w.Code != http.StatusOK || !strings.HasPrefix(w.Body.String(), "PK") {
		t.Errorf("viewer xlsx = %d", w.Code)
	}
	if w := stranger.get("/a/" + tasks.ID + "/export.csv"); w.Code != http.StatusNotFound {
		t.Errorf("stranger csv = %d", w.Code)
	}
	if w := owner.get("/a/" + owner.createBoard("Sơ đồ").ID + "/export.csv"); w.Code != http.StatusNotFound {
		t.Errorf("board csv = %d", w.Code)
	}
	body := viewer.get("/a/" + tasks.ID).Body.String()
	for _, want := range []string{`data-people="/a/` + tasks.ID + `/people"`, `/a/` + tasks.ID + `/export.csv`, `/a/` + tasks.ID + `/export.xlsx`} {
		if !strings.Contains(body, want) {
			t.Errorf("db view lacks %q", want)
		}
	}
}

func TestImportCSVAsDatabase(t *testing.T) {
	e, svc := newImportEnv(t, importer.DefaultLimits)
	c := e.login(t, "a@example.com")
	if !strings.Contains(c.get("/").Body.String(), `name="as" value="db"`) {
		t.Fatal("import dialog lacks the database option")
	}
	body, ctype := importBody(t, "Việc.csv", "Tên,Điểm\nAn,3\n")
	if w := c.do(http.MethodPost, "/import?as=db", body, ctype, true, "X-Requested-With", "fetch"); w.Code != http.StatusAccepted {
		t.Fatalf("start: %d %s", w.Code, w.Body.String())
	}
	st, err := svc.Wait(context.Background(), c.user.ID)
	if err != nil || len(st.Created) != 1 || st.Created[0].Kind != livedb.Kind.Name {
		t.Fatalf("status = %+v %v", st, err)
	}
	body, ctype = importBody(t, "ghi chú.md", "# x\n")
	if w := c.do(http.MethodPost, "/import?as=db", body, ctype, true, "X-Requested-With", "fetch"); w.Code == http.StatusAccepted {
		t.Fatal("markdown accepted as a database")
	}
}
