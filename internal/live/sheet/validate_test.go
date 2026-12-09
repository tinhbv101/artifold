package sheet

import (
	"encoding/json"
	"strings"
	"testing"
)

func obj(t *testing.T, s string) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("%s: %v", s, err)
	}
	return m
}

func TestValidateSheet(t *testing.T) {
	long := strings.Repeat("x", 10001)
	cases := []struct {
		coll, id, data string
		ok             bool
	}{
		{"meta", "sheet", `{"v":1,"title":"Chi phí","tabs":["t1","c:2"]}`, true},
		{"meta", "sheet", `{"v":1,"title":"x","tabs":[],"tz":"Asia/Ho_Chi_Minh"}`, true},
		{"meta", "board", `{"v":1,"title":"x","tabs":[]}`, false},
		{"meta", "sheet", `{"v":2,"title":"x","tabs":[]}`, false},
		{"meta", "sheet", `{"v":1,"title":"x","tabs":["bad id"]}`, false},
		{"meta", "sheet", `{"v":1,"title":"x","tabs":["t1","t1"]}`, false},
		{"meta", "sheet", `{"v":1,"title":3,"tabs":[]}`, false},

		{"tabs", "t1", `{"name":"Trang tính 1"}`, true},
		{"tabs", "t1", `{"name":"Chi phí","frozen":1}`, true},
		{"tabs", "t1", `{"name":"Chi phí","gone":1}`, true},
		{"tabs", "t1", `{"name":""}`, false},
		{"tabs", "t1", `{"name":"a/b"}`, false},
		{"tabs", "t1", `{"name":"it's"}`, false},
		{"tabs", "t1", `{"name":"` + strings.Repeat("é", 61) + `"}`, false},
		{"tabs", "t1", `{"name":"x","frozen":2}`, false},
		{"tabs", "t1", `{"frozen":1}`, false},

		{"cols", "c1", `{"tab":"t1","at":"a0"}`, true},
		{"cols", "c1", `{"tab":"t1","at":"a0","w":120}`, true},
		{"cols", "c1", `{"tab":"t1","at":"a0","gone":1}`, true},
		{"cols", "c1", `{"tab":"t1","at":"a00"}`, false},
		{"cols", "c1", `{"tab":"t1"}`, false},
		{"cols", "c1", `{"at":"a0"}`, false},
		{"cols", "c1", `{"tab":"t1","at":"a0","w":-1}`, false},
		{"cols", "tab", `{"tab":"t1","at":"a0"}`, false},
		{"cols", "at", `{"tab":"t1","at":"a0"}`, false},

		{"rows", "r1", `{"tab":"t1","at":"a0"}`, true},
		{"rows", "r1", `{"tab":"t1","at":"a0","h":30,"c1":{"in":12.5},"c:2":{"in":"chi phí","b":true}}`, true},
		{"rows", "r1", `{"tab":"t1","at":"a0","c1":{"in":"=SUM({r:a1b,c:x9}:{r:q7,c:x9})"}}`, true},
		{"rows", "r1", `{"tab":"t1","at":"a0","c1":{"in":"'=x"}}`, true},
		{"rows", "r1", `{"tab":"t1","at":"a0","c1":{"in":true,"fmt":{"k":"cur","d":0,"cur":"VND"},"color":"#112233","bg":"#ffffff","align":"center","i":false}}`, true},
		{"rows", "r1", `{"tab":"t1","at":"a0","c1":{"fmt":{"k":"pct"}}}`, true},
		{"rows", "r1", `{"tab":"t1","at":"a0","gone":1}`, true},
		{"rows", "r1", `{"tab":"t1","at":"a0","c1":{"in":"` + long + `"}}`, false},
		{"rows", "r1", `{"tab":"t1","at":"a0","c1":{"in":[1]}}`, false},
		{"rows", "r1", `{"tab":"t1","at":"a0","c1":12}`, false},
		{"rows", "r1", `{"tab":"t1","at":"a0","bad key":{"in":1}}`, false},
		{"rows", "r1", `{"tab":"t1","at":"a0","c1":{"in":1,"x":1}}`, false},
		{"rows", "r1", `{"tab":"t1","at":"a0","c1":{"in":1,"fmt":{"k":"money"}}}`, false},
		{"rows", "r1", `{"tab":"t1","at":"a0","c1":{"in":1,"fmt":{"k":"cur","cur":"JPY"}}}`, false},
		{"rows", "r1", `{"tab":"t1","at":"a0","c1":{"in":1,"fmt":{"k":"num","d":1.5}}}`, false},
		{"rows", "r1", `{"tab":"t1","at":"a0","c1":{"in":1,"color":"red;x"}}`, false},
		{"rows", "r1", `{"tab":"t1","at":"a0","c1":{"in":1,"align":"justify"}}`, false},
		{"rows", "r1", `{"tab":"t1","at":"a0","c1":{"in":1,"b":1}}`, false},
		{"rows", "r1", `{"tab":"t1","at":"a0","h":0}`, false},
		{"rows", "r1", `{"tab":"t1","at":"a0","gone":true}`, false},

		{"rows", "r1", `{"tab":"t1","at":"a0","c1":{"in":[1],"IN":1}}`, false},
		{"rows", "r1", `{"tab":"t1","at":"a0","c1":{"color":"red;x","Color":"#112233"}}`, false},
		{"rows", "r1", `{"tab":"t1","at":"a0","c1":{"fmt":{"k":"bad","K":"num"}}}`, false},
		{"rows", "r1", `{"tab":"t1","at":"a0","c1":{"fmt":{"k":"num","x":1}}}`, false},
		{"tabs", "t1", `{"name":"x","gone":"1"}`, false},
		{"cols", "c1", `{"tab":"t1","at":"a0","gone":"1"}`, false},

		{"meta", "sheet", `{"v":1,"title":null,"tabs":[]}`, false},
		{"tabs", "t1", `{"name":"x","note":null}`, false},
		{"cols", "c1", `{"tab":"t1","at":"a0","w":null}`, false},
		{"cols", "c1", `{"tab":"t1","at":"a0","w":0.5}`, false},
		{"rows", "r1", `{"tab":"t1","at":"a0","h":1}`, true},
		{"rows", "r1", `{"tab":"t1","at":"a0","c1":null}`, false},
		{"rows", "r1", `{"tab":"t1","at":"a0","c1":{"in":null}}`, false},
		{"rows", "r1", `{"tab":"t1","at":"a0","c1":{"in":1,"b":null}}`, false},
		{"rows", "r1", `{"tab":"t1","at":"a0","c1":{"in":1,"fmt":{"k":"num","d":null}}}`, false},

		{"elements", "e1", `{"type":"shape"}`, false},
	}
	for _, c := range cases {
		err := Validate(c.coll, c.id, obj(t, c.data))
		if (err == nil) != c.ok {
			t.Errorf("Validate(%s/%s, %s) = %v, want ok=%v", c.coll, c.id, c.data, err, c.ok)
		}
	}
}
