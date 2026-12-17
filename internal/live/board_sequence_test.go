package live

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBoardValidatorSequence(t *testing.T) {
	pairs := func(n int) string { return "[" + strings.TrimSuffix(strings.Repeat("[0,10],", n), ",") + "]" }
	nums := func(n int) string { return "[" + strings.TrimSuffix(strings.Repeat("5,", n), ",") + "]" }
	strs := func(n int) string { return "[" + strings.TrimSuffix(strings.Repeat(`"g",`, n), ",") + "]" }
	long := strings.Repeat("a", 2001)
	tests := []struct {
		data string
		ok   bool
	}{
		{`{"type":"lifeline","x":0,"y":0,"w":120,"h":300,"text":"A","kind":"actor","activations":[[10,60]]}`, true},
		{`{"type":"lifeline","x":0,"y":0}`, true},
		{`{"type":"lifeline","y":0}`, false},
		{`{"type":"lifeline","x":0,"y":0,"activations":` + pairs(50) + `}`, true},
		{`{"type":"lifeline","x":0,"y":0,"activations":` + pairs(51) + `}`, false},
		{`{"type":"lifeline","x":0,"y":0,"activations":[[1]]}`, false},
		{`{"type":"lifeline","x":0,"y":0,"activations":[[1,"a"]]}`, false},
		{`{"type":"lifeline","x":0,"y":0,"activations":[[null,1]]}`, false},
		{`{"type":"lifeline","x":0,"y":0,"activations":{"a":1}}`, false},
		{`{"type":"lifeline","x":0,"y":0,"text":"` + long + `"}`, false},
		{`{"type":"lifeline","x":0,"y":0,"text":5}`, false},
		{`{"type":"lifeline","x":0,"y":0,"kind":"` + long + `"}`, false},
		{`{"type":"frame","x":0,"y":0,"w":300,"h":200,"text":"alt","label":"[ok]","dividers":[100],"guards":["[else]"]}`, true},
		{`{"type":"frame","x":0}`, false},
		{`{"type":"frame","x":0,"y":0,"dividers":` + nums(50) + `,"guards":` + strs(50) + `}`, true},
		{`{"type":"frame","x":0,"y":0,"dividers":` + nums(51) + `}`, false},
		{`{"type":"frame","x":0,"y":0,"guards":` + strs(51) + `}`, false},
		{`{"type":"frame","x":0,"y":0,"dividers":["a"]}`, false},
		{`{"type":"frame","x":0,"y":0,"guards":[1]}`, false},
		{`{"type":"frame","x":0,"y":0,"guards":["` + long + `"]}`, false},
		{`{"type":"frame","x":0,"y":0,"label":"` + long + `"}`, false},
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

func TestBoardTextSequence(t *testing.T) {
	recs := []Record{
		{Coll: "elements", ID: "l", Data: json.RawMessage(`{"type":"lifeline","x":0,"y":0,"text":"Khách"}`)},
		{Coll: "elements", ID: "f", Data: json.RawMessage(`{"type":"frame","x":0,"y":0,"text":"alt","label":"[đủ tiền]","guards":["[thiếu]"]}`)},
	}
	want := "Khách alt [đủ tiền] [thiếu]"
	if got := BoardText(recs); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
