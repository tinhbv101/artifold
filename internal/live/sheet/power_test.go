package sheet

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"teampages/internal/live"
)

func TestValidatePowerObjects(t *testing.T) {
	rng := `"{r:r1,c:c1}:{r:r9,c:c2}"`
	cases := []struct {
		coll, data string
		ok         bool
	}{
		{"names", `{"tab":"t1","range":` + rng + `,"name":"Doanh_thu"}`, true},
		{"names", `{"tab":"t1","range":"{r:r1,c:c1}","name":"Đơn_giá.2"}`, true},
		{"names", `{"tab":"t1","range":` + rng + `,"name":"Tổng","gone":1}`, true},
		{"names", `{"tab":"t1","range":` + rng + `,"name":"A1"}`, false},
		{"names", `{"tab":"t1","range":` + rng + `,"name":"true"}`, false},
		{"names", `{"tab":"t1","range":` + rng + `,"name":"2x"}`, false},
		{"names", `{"tab":"t1","range":` + rng + `,"name":"a b"}`, false},
		{"names", `{"tab":"t1","range":` + rng + `,"name":""}`, false},
		{"names", `{"tab":"t1","range":` + rng + `,"name":"` + strings.Repeat("x", 61) + `"}`, false},
		{"names", `{"tab":"t1","range":"{c:c1}:{c:c2}","name":"Cột"}`, false},

		{"protections", `{"tab":"t1","range":` + rng + `,"members":[2,3]}`, true},
		{"protections", `{"tab":"t1","range":` + rng + `,"members":[]}`, true},
		{"protections", `{"tab":"t1","range":` + rng + `,"members":[0]}`, false},
		{"protections", `{"tab":"t1","range":` + rng + `,"members":[1.5]}`, false},
		{"protections", `{"tab":"t1","range":` + rng + `,"members":["a"]}`, false},
		{"protections", `{"tab":"t1","range":` + rng + `}`, false},

		{"pivots", `{"tab":"t1","range":` + rng + `,"at":"{r:r1,c:c5}","rows":["c1"],"cols":[],"vals":[{"c":"c2","fn":"sum"}]}`, true},
		{"pivots", `{"tab":"t1","range":` + rng + `,"at":"{r:r1,c:c5}","rows":[],"cols":["c1"],"vals":[{"c":"c2","fn":"avg"},{"c":"c2","fn":"count"}],"title":"Theo khu"}`, true},
		{"pivots", `{"tab":"t1","range":` + rng + `,"at":"{r:r1,c:c5}","rows":["c1"],"cols":[],"vals":[]}`, false},
		{"pivots", `{"tab":"t1","range":` + rng + `,"at":"{r:r1,c:c5}","rows":["c1"],"cols":[],"vals":[{"c":"c2","fn":"median"}]}`, false},
		{"pivots", `{"tab":"t1","range":` + rng + `,"at":"{r:r1,c:c5}","rows":["c 1"],"cols":[],"vals":[{"c":"c2","fn":"sum"}]}`, false},
		{"pivots", `{"tab":"t1","range":` + rng + `,"at":` + rng + `,"rows":["c1"],"cols":[],"vals":[{"c":"c2","fn":"sum"}]}`, false},
		{"pivots", `{"tab":"t1","range":` + rng + `,"at":"{r:r1,c:c5}","rows":["c1","c1","c1","c1","c1"],"cols":[],"vals":[{"c":"c2","fn":"sum"}]}`, false},
		{"pivots", `{"tab":"t1","range":` + rng + `,"at":"{r:r1,c:c5}","rows":["c1"],"cols":[],"vals":[{"c":"c2","fn":"sum","x":1}]}`, false},
	}
	for _, c := range cases {
		err := Validate(c.coll, "o1", obj(t, c.data))
		if (err == nil) != c.ok {
			t.Errorf("Validate(%s, %s) = %v, want ok=%v", c.coll, c.data, err, c.ok)
		}
	}
}

func TestCheckNamesUnique(t *testing.T) {
	recs := []live.Record{
		{Coll: "names", ID: "n1", Data: json.RawMessage(`{"tab":"t1","range":"{r:r1,c:c1}","name":"Tổng"}`)},
		{Coll: "names", ID: "n2", Data: json.RawMessage(`{"tab":"t1","range":"{r:r1,c:c1}","name":"TỔNG"}`)},
		{Coll: "names", ID: "n3", Data: json.RawMessage(`{"tab":"t1","range":"{r:r1,c:c1}","name":"tổng","gone":1}`)},
	}
	read := func(coll string) ([]live.Record, error) {
		if coll == "names" {
			return recs, nil
		}
		return nil, nil
	}
	var refused *live.RefusedError
	err := Check(read, []live.Op{{Op: "set", Coll: "names", ID: "n2"}})
	if !errors.As(err, &refused) || len(refused.IDs) != 1 || refused.IDs[0] != "n2" {
		t.Fatalf("duplicate name: %v", err)
	}
	recs = recs[:1]
	if err := Check(read, []live.Op{{Op: "set", Coll: "names", ID: "n1"}}); err != nil {
		t.Fatal(err)
	}
}

func protectedFixture() []live.Record {
	rec := func(coll, id, data string) live.Record {
		return live.Record{Coll: coll, ID: id, Data: json.RawMessage(data)}
	}
	return []live.Record{
		rec("tabs", "t1", `{"name":"S"}`),
		rec("tabs", "t2", `{"name":"T"}`),
		rec("cols", "c1", `{"tab":"t1","at":"a0"}`), rec("cols", "c2", `{"tab":"t1","at":"a1"}`), rec("cols", "c3", `{"tab":"t1","at":"a2"}`),
		rec("rows", "r1", `{"tab":"t1","at":"a0","c1":{"in":1}}`), rec("rows", "r2", `{"tab":"t1","at":"a1","c1":{"in":2},"c3":{"in":"x"}}`),
		rec("rows", "r3", `{"tab":"t1","at":"a2"}`),
		rec("protections", "p1", `{"tab":"t1","range":"{r:r1,c:c1}:{r:r2,c:c2}","members":[7]}`),
		rec("protections", "p2", `{"tab":"t1","range":"{r:r3,c:c3}","members":[],"gone":1}`),
	}
}

func TestProtected(t *testing.T) {
	recs := protectedFixture()
	read := func(coll string) ([]live.Record, error) {
		var out []live.Record
		for _, r := range recs {
			if r.Coll == coll {
				out = append(out, r)
			}
		}
		return out, nil
	}
	patch := func(coll, id, fields string) live.Op {
		var f map[string]json.RawMessage
		_ = json.Unmarshal([]byte(fields), &f)
		return live.Op{Op: "patch", Coll: coll, ID: id, Fields: f}
	}
	set := func(coll, id, data string) live.Op {
		return live.Op{Op: "set", Coll: coll, ID: id, Data: json.RawMessage(data)}
	}
	cases := []struct {
		name    string
		uid     int64
		op      live.Op
		refused bool
	}{
		{"cell inside", 5, patch("rows", "r1", `{"c2":{"in":3}}`), true},
		{"clear inside", 5, patch("rows", "r2", `{"c1":null}`), true},
		{"member inside", 7, patch("rows", "r1", `{"c2":{"in":3}}`), false},
		{"cell outside", 5, patch("rows", "r2", `{"c3":{"in":"y"}}`), false},
		{"row height", 5, patch("rows", "r1", `{"h":40}`), false},
		{"set keeps protected cells", 5, set("rows", "r2", `{"tab":"t1","at":"a1","c1":{"in":2},"c3":{"in":"z"}}`), false},
		{"set changes protected cell", 5, set("rows", "r2", `{"tab":"t1","at":"a1","c1":{"in":9},"c3":{"in":"x"}}`), true},
		{"row deleted", 5, patch("rows", "r2", `{"gone":1}`), true},
		{"row moved", 5, patch("rows", "r1", `{"at":"a3"}`), true},
		{"row below", 5, patch("rows", "r3", `{"gone":1}`), false},
		{"column deleted", 5, patch("cols", "c2", `{"gone":1}`), true},
		{"column outside deleted", 5, patch("cols", "c3", `{"gone":1}`), false},
		{"tab deleted", 5, patch("tabs", "t1", `{"gone":1}`), true},
		{"other tab deleted", 5, patch("tabs", "t2", `{"gone":1}`), false},
		{"new row inside", 5, set("rows", "r9", `{"tab":"t1","at":"a05"}`), true},
		{"new row inside by a member", 7, set("rows", "r9", `{"tab":"t1","at":"a05"}`), false},
		{"new row below", 5, set("rows", "r9", `{"tab":"t1","at":"a3","c1":{"in":1}}`), false},
		{"new row above", 5, set("rows", "r9", `{"tab":"t1","at":"0"}`), false},
		{"new column inside", 5, set("cols", "c9", `{"tab":"t1","at":"a05"}`), true},
		{"new column after", 5, set("cols", "c9", `{"tab":"t1","at":"a15"}`), false},
		{"row moved inside", 5, patch("rows", "r3", `{"at":"a05"}`), true},
		{"new row on another tab", 5, set("rows", "r9", `{"tab":"t2","at":"a05"}`), false},
	}
	for _, c := range cases {
		err := Protected(c.uid, read, []live.Op{c.op})
		var refused *live.RefusedError
		if got := errors.As(err, &refused); got != c.refused || err != nil && !got {
			t.Errorf("%s: %v, want refused=%v", c.name, err, c.refused)
		}
	}
	if err := OwnerOnly([]live.Op{patch("protections", "p1", `{"gone":1}`)}); err == nil {
		t.Error("protections must be owner-only")
	}
	if err := OwnerOnly([]live.Op{patch("rows", "r1", `{"c1":{"in":1}}`)}); err != nil {
		t.Error(err)
	}
}

type pivotCase struct {
	Name  string                         `json:"name"`
	Grid  map[string][][]json.RawMessage `json:"grid"`
	Pivot struct {
		Tab   string      `json:"tab"`
		Range string      `json:"range"`
		Rows  []string    `json:"rows"`
		Cols  []string    `json:"cols"`
		Vals  [][2]string `json:"vals"`
	} `json:"pivot"`
	Want [][]map[string]json.RawMessage `json:"want"`
}

func TestSharedPivotCases(t *testing.T) {
	b, err := os.ReadFile("../../runtimes/testdata/sheet_cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Pivots []pivotCase `json:"pivots"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Pivots) < 4 {
		t.Fatalf("only %d pivot cases", len(f.Pivots))
	}
	for _, c := range f.Pivots {
		t.Run(c.Name, func(t *testing.T) {
			fx := newFixture(t, c.Grid, nil, nil)
			g := fx.grid()
			tab := fx.tab(c.Pivot.Tab).id
			col := func(letter string) string {
				n, _, _ := parseA1(letter + "1")
				if id, ok := g.ColID(tab, n); ok {
					return id
				}
				return "missing"
			}
			cols := func(ls []string) []string {
				out := []string{}
				for _, l := range ls {
					out = append(out, col(l))
				}
				return out
			}
			rng, err := ToIDForm(g, tab, "="+c.Pivot.Range)
			if err != nil {
				t.Fatal(err)
			}
			vals := []map[string]string{}
			for _, v := range c.Pivot.Vals {
				vals = append(vals, map[string]string{"c": col(v[0]), "fn": v[1]})
			}
			d := map[string]json.RawMessage{"tab": js(tab), "range": js(strings.TrimPrefix(rng, "=")), "rows": js(cols(c.Pivot.Rows)),
				"cols": js(cols(c.Pivot.Cols)), "vals": js(vals)}
			got := g.PivotTable(Eval(g, time.Now()), d)
			if c.Want == nil {
				if got != nil {
					t.Fatalf("got %v, want no table", got)
				}
				return
			}
			if len(got) != len(c.Want) {
				t.Fatalf("got %d rows %v, want %d", len(got), got, len(c.Want))
			}
			for i, row := range c.Want {
				if len(got[i]) != len(row) {
					t.Fatalf("row %d = %v, want %d cells", i, got[i], len(row))
				}
				for j, want := range row {
					if !sameValue(got[i][j], want) {
						t.Errorf("[%d][%d] = %+v, want %s", i, j, got[i][j], fmtWant(want))
					}
				}
			}
		})
	}
}
