package live

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBoardValidatorRecordsAndLanes(t *testing.T) {
	rows := func(n int) string {
		return "[" + strings.TrimSuffix(strings.Repeat(`{"text":"r"},`, n), ",") + "]"
	}
	lanes := func(n int) string {
		return "[" + strings.TrimSuffix(strings.Repeat(`{"title":"l","size":100},`, n), ",") + "]"
	}
	long := strings.Repeat("é", 2001)
	tests := []struct {
		data string
		ok   bool
	}{
		{`{"type":"record","x":0,"y":0}`, true},
		{`{"type":"record","x":0,"y":0,"title":"User","stereotype":"«interface»","sections":[[{"text":"id","key":"pk"}],[]]}`, true},
		{`{"type":"record","y":0,"title":"User"}`, false},
		{`{"type":"record","x":0,"y":0,"title":5}`, false},
		{`{"type":"record","x":0,"y":0,"title":"` + long + `"}`, false},
		{`{"type":"record","x":0,"y":0,"sections":[{"text":"a"}]}`, false},
		{`{"type":"record","x":0,"y":0,"sections":"a"}`, false},
		{`{"type":"record","x":0,"y":0,"sections":[` + strings.TrimSuffix(strings.Repeat("[],", 20), ",") + `]}`, true},
		{`{"type":"record","x":0,"y":0,"sections":[` + strings.TrimSuffix(strings.Repeat("[],", 21), ",") + `]}`, false},
		{`{"type":"record","x":0,"y":0,"sections":[["a"]]}`, false},
		{`{"type":"record","x":0,"y":0,"sections":[[{"text":7}]]}`, false},
		{`{"type":"record","x":0,"y":0,"sections":[[{"text":"` + long + `"}]]}`, false},
		{`{"type":"record","x":0,"y":0,"sections":[[{"text":"a","key":"pkfk"},{"text":"b","key":"fk"}]]}`, true},
		{`{"type":"record","x":0,"y":0,"sections":[[{"text":"a","key":"uk"}]]}`, false},
		{`{"type":"record","x":0,"y":0,"sections":[` + rows(100) + `,` + rows(100) + `]}`, true},
		{`{"type":"record","x":0,"y":0,"sections":[` + rows(100) + `,` + rows(101) + `]}`, false},
		{`{"type":"lanes","x":0,"y":0,"w":600,"h":300,"title":"Pool","orientation":"vertical","lanes":[{"title":"A","size":100},{}]}`, true},
		{`{"type":"lanes","x":0,"title":"Pool"}`, false},
		{`{"type":"lanes","x":0,"y":0,"orientation":"diagonal"}`, false},
		{`{"type":"lanes","x":0,"y":0,"lanes":` + lanes(20) + `}`, true},
		{`{"type":"lanes","x":0,"y":0,"lanes":` + lanes(21) + `}`, false},
		{`{"type":"lanes","x":0,"y":0,"lanes":[{"title":1}]}`, false},
		{`{"type":"lanes","x":0,"y":0,"lanes":[{"size":"big"}]}`, false},
		{`{"type":"lanes","x":0,"y":0,"lanes":["A"]}`, false},
		{`{"type":"lanes","x":0,"y":0,"lanes":{}}`, false},
	}
	for i, tc := range tests {
		var m map[string]json.RawMessage
		must(t, json.Unmarshal([]byte(tc.data), &m))
		err := BoardValidator("elements", "e1", m)
		if (err == nil) != tc.ok {
			t.Errorf("%d %.90s: err = %v, want ok %v", i, tc.data, err, tc.ok)
		}
	}
}

func TestBoardTextRecordsAndLanes(t *testing.T) {
	recs := []Record{
		{Coll: "elements", ID: "r", Data: json.RawMessage(`{"type":"record","x":0,"y":0,"title":"User","sections":[[{"text":"id int","key":"pk"}],[{"text":"save()"}]]}`)},
		{Coll: "elements", ID: "p", Data: json.RawMessage(`{"type":"lanes","x":0,"y":0,"title":"Order flow","lanes":[{"title":"Customer"},{"title":"Warehouse"}]}`)},
		{Coll: "elements", ID: "s", Data: json.RawMessage(`{"type":"shape","x":0,"y":0,"title":"ignored"}`)},
	}
	want := "User id int save() Order flow Customer Warehouse"
	if got := BoardText(recs); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
