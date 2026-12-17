package live

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBoardValidatorConnectorFields(t *testing.T) {
	pairs := func(n int) string { return "[" + strings.TrimSuffix(strings.Repeat("[1,2],", n), ",") + "]" }
	tests := []struct {
		data string
		ok   bool
	}{
		{`{"type":"arrow","from":"a","to":"b"}`, true},
		{`{"type":"arrow","from":"a","to":"b","route":"curved","msg":"return","labelAt":0.3,"fromAt":[1,0.25],"toAt":[0.5,0.5],"fromRow":2,"toRow":0,"headEnd":"crow-zero-many"}`, true},
		{`{"type":"arrow","from":"a","to":"b","points":` + pairs(50) + `}`, true},
		{`{"type":"arrow","from":"a","to":"b","points":[]}`, true},
		{`{"type":"arrow","from":"a","to":"b","points":` + pairs(51) + `}`, false},
		{`{"type":"arrow","from":"a","to":"b","points":[1,2]}`, false},
		{`{"type":"arrow","from":"a","to":"b","points":[[1,"2"]]}`, false},
		{`{"type":"arrow","from":"a","to":"b","points":[[1,2,3]]}`, false},
		{`{"type":"arrow","from":"a","to":"b","points":"x"}`, false},
		{`{"type":"arrow","from":"a","to":"b","fromAt":[1]}`, false},
		{`{"type":"arrow","from":"a","to":"b","toAt":[1,"0"]}`, false},
		{`{"type":"arrow","from":"a","to":"b","toAt":{"x":1}}`, false},
		{`{"type":"arrow","from":"a","to":"b","route":5}`, false},
		{`{"type":"arrow","from":"a","to":"b","msg":"` + strings.Repeat("m", 17) + `"}`, false},
		{`{"type":"arrow","from":"a","to":"b","labelAt":"0.5"}`, false},
		{`{"type":"arrow","from":"a","to":"b","fromRow":"1"}`, false},
		{`{"type":"arrow","from":"a","to":"b","toRow":1.5}`, false},
		{`{"type":"arrow","from":"a","to":"b","toRow":-1}`, false},
		{`{"type":"line","x":0,"y":0,"points":[0,0,1,1]}`, true},
		{`{"type":"arrow","from":"a","to":"b","fromSide":"top","toSide":"left"}`, true},
		{`{"type":"arrow","from":"a","to":"b","fromSide":"constructor"}`, false},
		{`{"type":"arrow","from":"a","to":"b","toSide":"toString"}`, false},
		{`{"type":"arrow","from":"a","to":"b","toSide":1}`, false},
		{`{"type":"arrow","from":"a","to":"b","points":[[1000000,-1000000]]}`, true},
		{`{"type":"arrow","from":"a","to":"b","points":[[1000001,0]]}`, false},
		{`{"type":"arrow","from":"a","to":"b","fromAt":[0,-2000000]}`, false},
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
