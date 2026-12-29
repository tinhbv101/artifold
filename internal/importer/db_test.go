package importer

import (
	"context"
	"errors"
	"strings"
	"testing"

	"teampages/internal/live"
	livedb "teampages/internal/live/db"
	"teampages/internal/live/sheet"
)

func TestCSVAsDatabase(t *testing.T) {
	e := newEnv(t, DefaultLimits)
	u := e.user(t, "a@example.com")
	if _, err := e.svc.StartAs(u, "notes.md", []byte("# x"), "db"); !errors.Is(err, ErrFormat) {
		t.Fatalf("markdown as db = %v, want ErrFormat", err)
	}
	if _, err := e.svc.StartAs(u, "x.csv", []byte("a,b\n"), "board"); !errors.Is(err, ErrFormat) {
		t.Fatalf("csv as board = %v, want ErrFormat", err)
	}
	if _, err := e.svc.StartAs(u, "Việc.csv", []byte("Tên,Điểm,Trạng thái\nAn,3,Mới\nBình,4,Mới\nChi,,Xong\nDũng,1,Mới\n"), "db"); err != nil {
		t.Fatal(err)
	}
	st, err := e.svc.Wait(context.Background(), u.ID)
	if err != nil || st.State != StateDone || len(st.Created) != 1 || st.Created[0].Kind != "db" || st.Created[0].Title != "Việc" {
		t.Fatalf("status = %+v %v", st, err)
	}
	v, err := e.live.View(context.Background(), u.ID, st.Created[0].ID, livedb.Kind.Name)
	if err != nil {
		t.Fatal(err)
	}
	d := livedb.Load(v.Records)
	head, rows := d.Table(func(string) ([]live.Record, error) { return nil, errors.New("x") }, nil)
	if len(head) != 3 || len(rows) != 4 || d.Props()[0].Type != "number" || d.Props()[1].Type != "select" || rows[2][2].Text != "Xong" || rows[0][1].Text != "3" {
		t.Fatalf("db = %v %+v %+v", head, d.Props(), rows)
	}
	if st := e.run(t, u, "Bảng.csv", []byte("a,b\n1,2\n")); st.Created[0].Kind != "sheet" {
		t.Fatalf("plain csv kind = %s", st.Created[0].Kind)
	}
}

func TestAFileCutOnImportIsListedAsSkipped(t *testing.T) {
	e := newEnv(t, DefaultLimits)
	u := e.user(t, "a@example.com")
	if _, err := e.svc.StartAs(u, "Dài.csv", []byte("Tên;Số\n"+strings.Repeat("An;1\n", 2001)), "db"); err != nil {
		t.Fatal(err)
	}
	st, err := e.svc.Wait(context.Background(), u.ID)
	if err != nil || len(st.Created) != 1 || len(st.Skipped) != 1 || st.Skipped[0].Reason != "chỉ nhập 2000 dòng đầu" {
		t.Fatalf("status = %+v %v", st, err)
	}
	st = e.run(t, u, "Bảng.csv", []byte("a;b\n1;2\n"))
	v, err := e.live.View(context.Background(), u.ID, st.Created[0].ID, "sheet")
	if err != nil {
		t.Fatal(err)
	}
	if got := sheet.Text(v.Records); !strings.Contains(got, "b") || strings.Contains(got, ";") {
		t.Errorf("a sheet from a semicolon file holds %q", got)
	}
}
