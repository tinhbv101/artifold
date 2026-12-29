package db

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"teampages/internal/live"
)

func seeded(t *testing.T, csv string) ([]string, [][]Cell, []Prop) {
	t.Helper()
	table, err := ParseCSV([]byte(csv))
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
	return grid(t, apply(t, nil, ops))
}

func grid(t *testing.T, recs []live.Record) ([]string, [][]Cell, []Prop) {
	t.Helper()
	d := Load(recs)
	head, rows := d.Table(func(string) ([]live.Record, error) { return nil, errors.New("x") }, nil)
	return head, rows, d.Props()
}

func TestCSVColumnsAreTypedWithoutLosingValues(t *testing.T) {
	for _, c := range []struct {
		name, csv, typ, first string
		num                   float64
	}{
		{"phone", "Tên,X\nAn,0912345678\nBình,0987654321\n", "text", "0912345678", 0},
		{"long id", "Tên,X\nAn,1234567890123456789\n", "text", "1234567890123456789", 0},
		{"one leading zero", "Tên,X\nAn,007\nBình,12\n", "text", "007", 0},
		{"zero and decimals", "Tên,X\nAn,0.5\nBình,0\n", "number", "", 0.5},
		{"comma decimal", "Tên,X\nAn,\"1,5\"\n", "number", "", 1.5},
		{"dot decimal", "Tên,X\nAn,1.125\n", "number", "", 1.125},
		{"grouping shown by a comma", "Tên,X\nAn,1.500\nBình,\"2,5\"\n", "number", "", 1500},
		{"semicolon file", "Tên;X\nAn;1.500\n", "number", "", 1500},
		{"could be 1500 or 1.5", "Tên,X\nAn,\"1,500\"\n", "text", "1,500", 0},
		{"decimals in a semicolon file", "Tên;X\nAn;1.125\nBình;2.5\n", "number", "", 1.125},
		{"long decimals in a semicolon file", "Tên;X\nAn;10.762\nBình;106.6601\n", "number", "", 10.762},
		{"thousands in a comma file", "Tên,X\nAn,1.500\nBình,15.000\n", "number", "", 1500},
		{"three decimals in a comma file", "Tên,X\nAn,1.250\nBình,2.375\n", "text", "1.250", 0},
		{"three decimals beside a plain one", "Tên,X\nAn,1.250\nBình,2.375\nChi,0.5\n", "number", "", 1.25},
		{"a comma in the heading of a semicolon file", "Hàng;Giá (VND, nghìn)\nTáo;1,5\nCam;2,5\n", "number", "", 1.5},
		{"separator inside quotes", "\"Họ, tên\";X\nAn;5\n", "number", "", 5},
		{"a stray tab in the heading", "T,X\t\na,5\n", "number", "", 5},
		{"semicolons in a heading", "T,\"X (S; M; L)\"\na,5\n", "number", "", 5},
		{"bare semicolons in a heading", "T,X (S; M; L)\na,5\n", "number", "", 5},
		{"tabs", "Tên\tX\nAn\t12\n", "number", "", 12},
		{"date", "Tên,X\nAn,25/12/2026\nBình,2026-12-01\n", "date", "2026-12-25", 0},
	} {
		_, rows, props := seeded(t, c.csv)
		if len(props) != 1 || props[0].Type != c.typ {
			t.Errorf("%s: props = %+v, want %s", c.name, props, c.typ)
			continue
		}
		got := rows[0][1]
		if c.typ == "number" && (got.Num == nil || *got.Num != c.num) || c.typ != "number" && got.Text != c.first {
			t.Errorf("%s: first value = %+v", c.name, got)
		}
	}
}

func TestImportReadsWhatTheCellEditorTakesAndCountsTheRest(t *testing.T) {
	seed, err := ParseSeed([]byte(`{"props":[{"name":"Hạn","type":"date"},{"name":"Số","type":"number"},{"name":"Ai","type":"person"},{"name":"Xong","type":"checkbox"},{"name":"Chữ","type":"text"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	recs := apply(t, nil, seed)
	build, err := Import([]byte("Tên,Hạn,Số,Ai,Xong,Chữ\n'- viec,25/12/2026,\"1,5\",An,không,'+84912\nB,mai,inf,,có,'thường\n"))
	if err != nil {
		t.Fatal(err)
	}
	ops, done, err := build(recs, ider())
	if err != nil {
		t.Fatal(err)
	}
	_, rows, _ := grid(t, apply(t, recs, ops))
	if r := rows[0]; r[0].Text != "- viec" || r[1].Text != "2026-12-25" || r[2].Num == nil || *r[2].Num != 1.5 || r[5].Text != "+84912" {
		t.Errorf("first row = %+v", r)
	}
	if rows[1][5].Text != "'thường" {
		t.Errorf("an apostrophe of its own = %+v", rows[1][5])
	}
	if done != (live.Imported{Rows: 2, Unread: 3}) {
		t.Errorf("done = %+v, want 2 rows and the person, the date and the number unread", done)
	}
}

func TestValuesWithoutAColumnAndDatesThatCannotBeToldAreCounted(t *testing.T) {
	file := "T,Hạn,,Z\na,01/02/2026,mất,q,thừa\nb,12/25/2026,,q\n"
	table, err := ParseCSV([]byte(file))
	if err != nil {
		t.Fatal(err)
	}
	if _, left, err := SeedFromCSV(table); err != nil || left != (live.Imported{Unread: 2}) {
		t.Errorf("a new database left out %+v %v, want 2 unread", left, err)
	}
	seed, err := ParseSeed([]byte(`{"props":[{"name":"Hạn","type":"date"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	recs := apply(t, nil, seed)
	build, err := Import([]byte(file))
	if err != nil {
		t.Fatal(err)
	}
	if _, done, err := build(recs, ider()); err != nil || done.Unread != 4 {
		t.Errorf("done = %+v %v, want both dates and both values without a column unread", done, err)
	}
}

func TestASpreadsheetGetsTheValuesOfACSVUnchanged(t *testing.T) {
	table, err := ParseSheetCSV([]byte("Mã,Số,Tiền,Chữ,Lẻ\n0912345678,1.125,1.500,'=a,\"1,500\"\n1234567890123456789,2.5,200.000,=1+1,12%\n"))
	if err != nil {
		t.Fatal(err)
	}
	rows, long := table.SheetRows()
	if long != 0 {
		t.Errorf("%d cells cut", long)
	}
	got, want := fmt.Sprint(rows), "[[Mã Số Tiền Chữ Lẻ] ['0912345678 1.125 1500 '=a '1,500] ['1234567890123456789 2.5 200000 '=1+1 12%]]"
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestAnExportComesBackTheSame(t *testing.T) {
	csv := "Tên,Số\n'=a,1.125\n"
	_, rows, _ := seeded(t, csv)
	var b bytes.Buffer
	if err := WriteCSV(&b, []string{"Tên", "Số"}, rows); err != nil || b.String() != csv {
		t.Errorf("came back as %q %v", b.String(), err)
	}
}

func TestACutCSVSaysSo(t *testing.T) {
	var b strings.Builder
	b.WriteString("Tên" + strings.Repeat(",c", 120) + "\n")
	for i := range maxCSVRows {
		fmt.Fprintf(&b, "%d\n", i)
	}
	whole, err := ParseCSV([]byte(b.String()))
	if err != nil || whole.RowsCut || !whole.ColsCut {
		t.Fatalf("2000 rows = %+v %v", whole.RowsCut, err)
	}
	build, err := Import([]byte(b.String() + "một dòng nữa\n"))
	if err != nil {
		t.Fatal(err)
	}
	_, done, err := build(nil, ider())
	if err != nil || done != (live.Imported{Rows: maxCSVRows, MaxRows: maxCSVRows, MaxCols: MaxCSVCols}) {
		t.Errorf("done = %+v %v", done, err)
	}
}

func TestCSVSeparatorIsReadFromTheFirstLine(t *testing.T) {
	head, rows, _ := seeded(t, "\xef\xbb\xbfTên;Ghi chú\nAn;\"a;b, c\"\n")
	if !slices.Equal(head, []string{"Tên", "Ghi chú"}) || rows[0][1].Text != "a;b, c" {
		t.Errorf("read %v %+v", head, rows)
	}
}

func TestALongChoiceIsAddedOnceAndCounted(t *testing.T) {
	seed, err := ParseSeed([]byte(`{"props":[{"name":"Hạng","type":"select","options":["A"]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	recs, long := apply(t, nil, seed), strings.Repeat("ă", MaxNameRunes+5)
	build, err := Import([]byte("Tên,Hạng," + long + "\na," + long + ",1\nb," + long + ",2\n"))
	if err != nil {
		t.Fatal(err)
	}
	ops, done, err := build(recs, ider())
	if err != nil || done != (live.Imported{Rows: 2, Long: 3}) {
		t.Errorf("done = %+v %v, want the heading and both choices", done, err)
	}
	if _, _, props := grid(t, apply(t, recs, ops)); len(props[0].Options) != 2 {
		t.Errorf("options = %+v", props[0].Options)
	}
}

func TestTextCutForItsLengthIsCounted(t *testing.T) {
	file := "Tên,Chữ\n" + strings.Repeat("a", MaxTitleRunes+1) + "," + strings.Repeat("ă", MaxTextRunes+1) + "\nB," + strings.Repeat("ă", MaxTextRunes) + "\n"
	table, err := ParseCSV([]byte(file))
	if err != nil {
		t.Fatal(err)
	}
	if _, left, err := SeedFromCSV(table); err != nil || left != (live.Imported{Long: 2}) {
		t.Errorf("a new database = %+v %v", left, err)
	}
	build, err := Import([]byte(file))
	if err != nil {
		t.Fatal(err)
	}
	if _, done, err := build(nil, ider()); err != nil || done != (live.Imported{Rows: 2, Long: 2}) {
		t.Errorf("an existing one = %+v %v", done, err)
	}
	table.Rows[1][0] = strings.Repeat("a", 10_000)
	if _, long := table.SheetRows(); long != 1 {
		t.Errorf("a spreadsheet cut %d", long)
	}
}
