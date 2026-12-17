package live

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBoardValidatorStyleFields(t *testing.T) {
	tests := []struct {
		data string
		ok   bool
	}{
		{`{"type":"shape","x":0,"y":0,"rotation":45.5,"opacity":0.5,"strokeWidth":4,"lineStyle":"dotted","bold":true}`, true},
		{`{"type":"shape","x":0,"y":0,"rotation":-720}`, true},
		{`{"type":"shape","x":0,"y":0,"rotation":"45"}`, false},
		{`{"type":"shape","x":0,"y":0,"opacity":0.1}`, true},
		{`{"type":"shape","x":0,"y":0,"opacity":1}`, true},
		{`{"type":"shape","x":0,"y":0,"opacity":0.05}`, true},
		{`{"type":"shape","x":0,"y":0,"opacity":1.5}`, true},
		{`{"type":"shape","x":0,"y":0,"strokeWidth":0.5}`, true},
		{`{"type":"shape","x":0,"y":0,"strokeWidth":32}`, true},
		{`{"type":"shape","x":0,"y":0,"strokeWidth":0}`, true},
		{`{"type":"shape","x":0,"y":0,"strokeWidth":33}`, true},
		{`{"type":"shape","x":0,"y":0,"lineStyle":"wavy"}`, true},
		{`{"type":"arrow","from":"a","to":"b","lineStyle":"dashed","headStart":"dot","headEnd":"arrow","opacity":0.4}`, true},
		{`{"type":"arrow","from":"a","to":"b","headEnd":"diamond"}`, true},
		{`{"type":"arrow","from":"a","to":"b","opacity":0}`, true},
		{`{"type":"line","x":0,"y":0,"points":[0,0,1,1],"headStart":"none","headEnd":"dot"}`, true},
		{`{"type":"line","x":0,"y":0,"points":[0,0,1,1],"headStart":3}`, false},
		{`{"type":"sticker","rotation":"x","someday":{"kept":true}}`, false},
		{`{"type":"sticker","someday":{"kept":true}}`, true},
		{`{"type":"shape","x":0,"y":0,"opacity":"0.5"}`, false},
		{`{"type":"shape","x":0,"y":0,"strokeWidth":1e9}`, false},
		{`{"type":"shape","x":0,"y":0,"rotation":1e9}`, false},
		{`{"type":"shape","x":0,"y":0,"lineStyle":"` + strings.Repeat("d", 17) + `"}`, false},
		{`{"type":"arrow","from":"a","to":"b","headEnd":["arrow"]}`, false},
	}
	for i, tc := range tests {
		var m map[string]json.RawMessage
		if err := json.Unmarshal([]byte(tc.data), &m); err != nil {
			t.Fatal(err)
		}
		if err := BoardValidator("elements", "e1", m); (err == nil) != tc.ok {
			t.Errorf("case %d %s: err = %v, want ok %v", i, tc.data, err, tc.ok)
		}
	}
}
