package db

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"teampages/internal/live"
)

func apply(t *testing.T, recs []live.Record, ops []live.Op) []live.Record {
	t.Helper()
	out := slices.Clone(recs)
	for _, o := range ops {
		i := slices.IndexFunc(out, func(r live.Record) bool { return r.Coll == o.Coll && r.ID == o.ID })
		if o.Op == "delete" {
			if i >= 0 {
				out = slices.Delete(out, i, i+1)
			}
			continue
		}
		if err := Validate(o.Coll, o.ID, obj(t, string(o.Data))); err != nil {
			t.Fatalf("%s/%s invalid: %v (%s)", o.Coll, o.ID, err, o.Data)
		}
		r := live.Record{Coll: o.Coll, ID: o.ID, Data: o.Data}
		if i >= 0 {
			out[i] = r
		} else {
			out = append(out, r)
		}
	}
	return out
}

func ider() func() string {
	n := 0
	return func() string { n++; return fmt.Sprint("i", n) }
}

func TestImportMatchesAndAddsProperties(t *testing.T) {
	seed, err := ParseSeed([]byte(`{"props":[{"name":"Cũ","type":"text"},{"name":"Điểm","type":"text"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	recs := apply(t, nil, seed)
	csv := "\xef\xbb\xbfTên,Điểm,Ngày,Xong,Trạng thái,Web,Ghi chú\n" +
		"An,12,2026-12-01,có,Mới,https://example.test/a,=cmd\n" +
		"Bình,3.5,2026-12-02,không,Mới,,\"có, dấu phẩy\"\n" +
		"Chi,,2026-12-03,,Xong,,\n" +
		"Dung,1,,x,Mới,,\n"
	build, err := Import([]byte(csv))
	if err != nil {
		t.Fatal(err)
	}
	ops, name, err := build(recs, ider())
	if err != nil || name != (live.Imported{Rows: 4}) {
		t.Fatalf("build = %+v %v", name, err)
	}
	d := Load(apply(t, recs, ops))
	var got []string
	for _, p := range d.Props() {
		got = append(got, p.Name+":"+p.Type)
	}
	if want := []string{"Cũ:text", "Điểm:text", "Ngày:date", "Xong:checkbox", "Trạng thái:select", "Web:url", "Ghi chú:text"}; !slices.Equal(got, want) {
		t.Fatalf("props = %v", got)
	}
	head, rows := d.Table(func(string) ([]live.Record, error) { return nil, errors.New("x") }, nil)
	if len(rows) != 4 || rows[0][0].Text != "An" || rows[0][2].Text != "12" || rows[0][4].Text != "Có" || rows[1][4].Text != "Không" ||
		rows[2][5].Text != "Xong" || rows[0][7].Text != "=cmd" || rows[3][4].Text != "Có" {
		t.Fatalf("table %v %+v", head, rows)
	}
	again, _, err := build(apply(t, recs, ops), ider())
	if err != nil {
		t.Fatal(err)
	}
	if n := len(Load(apply(t, apply(t, recs, ops), again)).Rows()); n != 8 {
		t.Fatalf("second import rows = %d", n)
	}
	for _, o := range again {
		if o.Op == "delete" {
			t.Fatalf("import into a db with rows deleted %s", o.ID)
		}
	}
}

func TestImportRefusesBadCSV(t *testing.T) {
	var refused *live.RefusedError
	for _, in := range []string{"", "\xff\xfe"} {
		if _, err := Import([]byte(in)); !errors.As(err, &refused) {
			t.Errorf("%q = %v, want refused", in, err)
		}
	}
}

func TestWriteCSVGuardsFormulas(t *testing.T) {
	n := -3.0
	var b bytes.Buffer
	if err := WriteCSV(&b, []string{"Tên", "Số"}, [][]Cell{{{Text: "=HYPERLINK(1)"}, {Text: "-3", Num: &n}}, {{Text: "@x"}, {Text: "+1"}}}); err != nil {
		t.Fatal(err)
	}
	if want := "Tên,Số\n'=HYPERLINK(1),-3\n'@x,'+1\n"; b.String() != want {
		t.Fatalf("csv = %q", b.String())
	}
}

func TestWriteXLSXKeepsNumbersAndText(t *testing.T) {
	d := Load(tasksDB())
	head, rows := d.Table(resolver(true), nil)
	var b bytes.Buffer
	if err := WriteXLSX(&b, "Việc: tuần", head, rows, time.Unix(1_800_000_000, 0)); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var all strings.Builder
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(rc)
		rc.Close()
		all.Write(data)
	}
	for _, want := range []string{"Tổng chi", "Đầu tiên", "<v>40</v>", "=SUM(A1)", "Việc  tuần"} {
		if !strings.Contains(all.String(), want) {
			t.Errorf("xlsx lacks %q", want)
		}
	}
	if strings.Contains(all.String(), "<f>SUM(A1)</f>") {
		t.Error("text became a formula")
	}
}

func TestCompactRemovesOrphansAndRekeys(t *testing.T) {
	long := "a0" + strings.Repeat("V", 250)
	recs := append(tasksDB(), rec("comments", "c1", `{"row":"gone","text":"x","by":"A","uid":1,"at":1}`),
		rec("rows", "r3", `{"at":"`+long+`","title":"Dài"}`))
	ops := compactOps(recs)
	var dels, keys []string
	for _, o := range ops {
		if o.Op == "delete" {
			dels = append(dels, o.Coll+"/"+o.ID)
		} else if _, ok := o.Fields["at"]; ok {
			keys = append(keys, o.ID)
		}
	}
	if !slices.Equal(dels, []string{"body/b9", "comments/c1"}) {
		t.Errorf("deleted %v", dels)
	}
	if len(keys) == 0 {
		t.Errorf("long keys not rekeyed")
	}
	var at map[string]json.RawMessage
	for _, o := range ops {
		if o.ID == "r3" {
			at = o.Fields
		}
	}
	if at == nil || len(at["at"]) > 20 {
		t.Errorf("r3 key = %s", at["at"])
	}
}

func TestSeedFromCSV(t *testing.T) {
	table, err := ParseCSV([]byte("\xef\xbb\xbfTên,Số,Số,Xong\nAn,1,x,có\nBình,2,y,không\n"))
	if err != nil {
		t.Fatal(err)
	}
	seed, _, err := SeedFromCSV(table)
	if err != nil {
		t.Fatal(err)
	}
	ops, err := ParseSeed(seed)
	if err != nil {
		t.Fatal(err)
	}
	d := Load(apply(t, nil, ops))
	head, rows := d.Table(func(string) ([]live.Record, error) { return nil, errors.New("x") }, nil)
	if !slices.Equal(head, []string{"Tên", "Số", "Số 2", "Xong"}) || len(rows) != 2 || rows[0][1].Num == nil || rows[0][3].Text != "Có" || rows[1][3].Text != "Không" || rows[1][2].Text != "y" {
		t.Fatalf("seeded %v %+v", head, rows)
	}
	if _, err := ParseCSV(nil); err == nil {
		t.Fatal("empty csv accepted")
	}
}
