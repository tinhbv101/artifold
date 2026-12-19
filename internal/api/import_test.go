package api

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"teampages/internal/importer"
)

func TestImportAPI(t *testing.T) {
	var svc *importer.Service
	e := newEnvWith(t, nil, func(d *Deps) {
		svc = importer.New(importer.Deps{Pages: d.Pages, Live: d.Live, AppOrigin: d.Cfg.AppOrigin})
		d.Import = svc
	})
	c, other := e.signIn("a@example.com"), e.signIn("b@example.com")
	if w := c.raw(http.MethodGet, "/api/v1/import", nil, ""); w.Code != http.StatusNotFound {
		t.Fatalf("no job yet: %d", w.Code)
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", "sơ đồ.drawio")
	fw.Write([]byte(`<mxGraphModel><root><mxCell id="0"/><mxCell id="1" parent="0"/><mxCell id="a" value="A" vertex="1" parent="1"><mxGeometry x="1" y="2" width="30" height="40" as="geometry"/></mxCell></root></mxGraphModel>`))
	mw.Close()
	w := c.raw(http.MethodPost, "/api/v1/import", &buf, mw.FormDataContentType())
	if w.Code != http.StatusAccepted {
		t.Fatalf("start: %d %s", w.Code, w.Body.String())
	}
	if _, err := svc.Wait(context.Background(), c.id); err != nil {
		t.Fatal(err)
	}
	w = c.raw(http.MethodGet, "/api/v1/import", nil, "")
	var st importer.Status
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil || st.State != importer.StateDone || len(st.Created) != 1 || st.Created[0].Kind != "board" {
		t.Fatalf("status %d %s", w.Code, w.Body.String())
	}
	if w := other.raw(http.MethodGet, "/api/v1/import", nil, ""); w.Code != http.StatusNotFound {
		t.Fatalf("other user sees the job: %d", w.Code)
	}
	if w := other.raw(http.MethodDelete, "/api/v1/import", nil, ""); w.Code != http.StatusNotFound {
		t.Fatalf("other user cancels: %d", w.Code)
	}
	if w := c.raw(http.MethodDelete, "/api/v1/import", nil, ""); w.Code != http.StatusOK {
		t.Fatalf("cancel: %d", w.Code)
	}
	if w := (client{e: e}).raw(http.MethodGet, "/api/v1/import", nil, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", w.Code)
	}
	w = c.raw(http.MethodPost, "/api/v1/import", strings.NewReader("x"), "text/plain")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("not multipart: %d", w.Code)
	}
}
