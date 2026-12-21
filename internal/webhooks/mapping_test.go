package webhooks

import (
	"strings"
	"testing"
)

func TestLookupPaths(t *testing.T) {
	p, err := decodePayload([]byte(`{"order":{"id":12345678901234567890,"items":[{"name":"Bút"},{"name":"Sổ"}],"paid":true,"note":null},"tags":["a","b"]}`))
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		path, want string
		ok         bool
	}{
		{"order.id", "12345678901234567890", true},
		{"$.order.items.1.name", "Sổ", true},
		{"order.paid", "true", true},
		{"order.note", "", false},
		{"order.missing", "", false},
		{"order.items.9.name", "", false},
		{"tags", `["a","b"]`, true},
		{"order.items.x", "", false},
	}
	for _, c := range cases {
		got, ok := lookupText(p, c.path)
		if got != c.want || ok != c.ok {
			t.Errorf("%s = %q %v, want %q %v", c.path, got, ok, c.want, c.ok)
		}
	}
}

func TestSheetCellsAreAlwaysText(t *testing.T) {
	p, _ := decodePayload([]byte(`{"a":"=1+1","b":"+SUM(A1:A9)","c":42,"d":"@cmd","e":"bình thường"}`))
	m := Mapping{Columns: []ColumnMap{{Col: "A", Path: "a"}, {Col: "B", Path: "b"}, {Col: "C", Path: "c"}, {Col: "D", Path: "d"}, {Col: "E", Path: "e"}, {Col: "F", Path: "none"}}}
	cells := sheetCells(m, p)
	want := map[string]string{"A": "'=1+1", "B": "'+SUM(A1:A9)", "C": "'42", "D": "'@cmd", "E": "'bình thường"}
	if len(cells) != len(want) {
		t.Fatalf("cells = %v", cells)
	}
	for k, v := range want {
		if cells[k] != v {
			t.Errorf("%s = %q, want %q", k, cells[k], v)
		}
	}
}

func TestValidateMapping(t *testing.T) {
	ok := []struct {
		target string
		m      Mapping
	}{
		{"sheet", Mapping{Columns: []ColumnMap{{Col: "a", Path: "x"}}}},
		{"tasks", Mapping{Title: "title", Due: "due"}},
	}
	for _, c := range ok {
		if _, err := validMapping(c.target, c.m); err != nil {
			t.Errorf("%s %+v: %v", c.target, c.m, err)
		}
	}
	bad := []struct {
		target string
		m      Mapping
	}{
		{"sheet", Mapping{}},
		{"sheet", Mapping{Columns: []ColumnMap{{Col: "A1", Path: "x"}}}},
		{"sheet", Mapping{Columns: []ColumnMap{{Col: "A", Path: ""}}}},
		{"sheet", Mapping{Columns: []ColumnMap{{Col: "A", Path: "x"}, {Col: "a", Path: "y"}}}},
		{"sheet", Mapping{Columns: []ColumnMap{{Col: "A", Path: strings.Repeat("x", 201)}}}},
		{"tasks", Mapping{}},
		{"tasks", Mapping{Title: "t", Columns: []ColumnMap{{Col: "A", Path: "x"}}}},
		{"doc", Mapping{Title: "t"}},
	}
	for _, c := range bad {
		if _, err := validMapping(c.target, c.m); err == nil {
			t.Errorf("%s %+v accepted", c.target, c.m)
		}
	}
	m, _ := validMapping("sheet", Mapping{Columns: []ColumnMap{{Col: " b ", Path: " $.x "}}})
	if m.Columns[0].Col != "B" || m.Columns[0].Path != "x" {
		t.Errorf("normalized = %+v", m)
	}
}

func TestDueDate(t *testing.T) {
	for in, want := range map[string]string{"2026-12-24": "2026-12-24", "2026-12-24T10:00:00+07:00": "2026-12-24", "24/12/2026": "", "2026-13-01": ""} {
		if got := dueDate(in); got != want {
			t.Errorf("dueDate(%q) = %q, want %q", in, got, want)
		}
	}
}
