package dashboard

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"teampages/internal/live"
	"teampages/internal/pages"
)

const srcID = "11111111-2222-3333-4444-555555555555"

func fields(t *testing.T, s string) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestValidateCards(t *testing.T) {
	ok := []string{
		`{"type":"text","x":0,"y":0,"w":12,"h":2,"body":[{"t":"Xin "},{"t":"chào","b":1},{"t":" link","a":"https://example.com"}]}`,
		`{"type":"kpi","x":0,"y":0,"w":3,"h":2,"title":"Doanh thu"}`,
		`{"type":"kpi","x":9,"y":4,"w":3,"h":2,"title":"Tổng","source":{"page":"` + srcID + `","kind":"sheet","range":"Thu chi!B2:B20","agg":"sum"}}`,
		`{"type":"kpi","x":0,"y":0,"w":3,"h":2,"source":{"page":"` + srcID + `","kind":"db","view":"v1","agg":"count"}}`,
		`{"type":"kpi","x":0,"y":0,"w":3,"h":2,"source":{"page":"` + srcID + `","kind":"db","agg":"avg","col":"p1"}}`,
		`{"type":"chart","x":0,"y":0,"w":6,"h":4,"source":{"page":"` + srcID + `","kind":"sheet","range":"A1:C9","chart":"line","series":["B","C"]}}`,
		`{"type":"chart","x":0,"y":0,"w":6,"h":4,"source":{"page":"` + srcID + `","kind":"db","chart":"pie","label":"title","series":["p2"]}}`,
		`{"type":"table","x":0,"y":0,"w":12,"h":6,"source":{"page":"` + srcID + `","kind":"sheet","range":"A1:D30"}}`,
		`{"type":"table","x":0,"y":0,"w":12,"h":6,"by":7,"source":{"page":"` + srcID + `","kind":"db","view":"v2"}}`,
	}
	for _, s := range ok {
		if err := Validate("cards", "c1", fields(t, s)); err != nil {
			t.Errorf("%s: %v", s, err)
		}
	}
	bad := map[string]string{
		"type":           `{"type":"map","x":0,"y":0,"w":3,"h":2}`,
		"key":            `{"type":"kpi","x":0,"y":0,"w":3,"h":2,"color":"red"}`,
		"x+w":            `{"type":"kpi","x":10,"y":0,"w":3,"h":2}`,
		"neg x":          `{"type":"kpi","x":-1,"y":0,"w":3,"h":2}`,
		"w zero":         `{"type":"kpi","x":0,"y":0,"w":0,"h":2}`,
		"h big":          `{"type":"kpi","x":0,"y":0,"w":3,"h":99}`,
		"y big":          `{"type":"kpi","x":0,"y":100000,"w":3,"h":2}`,
		"frac":           `{"type":"kpi","x":0.5,"y":0,"w":3,"h":2}`,
		"missing h":      `{"type":"kpi","x":0,"y":0,"w":3}`,
		"text source":    `{"type":"text","x":0,"y":0,"w":3,"h":2,"source":{"page":"` + srcID + `","kind":"sheet","range":"A1"}}`,
		"kpi body":       `{"type":"kpi","x":0,"y":0,"w":3,"h":2,"body":[{"t":"x"}]}`,
		"run key":        `{"type":"text","x":0,"y":0,"w":3,"h":2,"body":[{"t":"x","u":1}]}`,
		"run href":       `{"type":"text","x":0,"y":0,"w":3,"h":2,"body":[{"t":"x","a":"javascript:alert(1)"}]}`,
		"page":           `{"type":"kpi","x":0,"y":0,"w":3,"h":2,"source":{"page":"nope","kind":"sheet","range":"A1","agg":"sum"}}`,
		"kind":           `{"type":"kpi","x":0,"y":0,"w":3,"h":2,"source":{"page":"` + srcID + `","kind":"doc","agg":"sum"}}`,
		"range":          `{"type":"kpi","x":0,"y":0,"w":3,"h":2,"source":{"page":"` + srcID + `","kind":"sheet","range":"A1:","agg":"sum"}}`,
		"sheet no range": `{"type":"table","x":0,"y":0,"w":3,"h":2,"source":{"page":"` + srcID + `","kind":"sheet"}}`,
		"sheet view":     `{"type":"table","x":0,"y":0,"w":3,"h":2,"source":{"page":"` + srcID + `","kind":"sheet","range":"A1:B2","view":"v1"}}`,
		"db range":       `{"type":"table","x":0,"y":0,"w":3,"h":2,"source":{"page":"` + srcID + `","kind":"db","range":"A1:B2"}}`,
		"agg":            `{"type":"kpi","x":0,"y":0,"w":3,"h":2,"source":{"page":"` + srcID + `","kind":"db","agg":"median"}}`,
		"kpi no agg":     `{"type":"kpi","x":0,"y":0,"w":3,"h":2,"source":{"page":"` + srcID + `","kind":"db"}}`,
		"chart agg":      `{"type":"chart","x":0,"y":0,"w":3,"h":2,"source":{"page":"` + srcID + `","kind":"db","chart":"bar","agg":"sum"}}`,
		"chart type":     `{"type":"chart","x":0,"y":0,"w":3,"h":2,"source":{"page":"` + srcID + `","kind":"db","chart":"radar"}}`,
		"sheet col":      `{"type":"kpi","x":0,"y":0,"w":3,"h":2,"source":{"page":"` + srcID + `","kind":"sheet","range":"A1:B9","agg":"sum","col":"p1"}}`,
		"series many":    `{"type":"chart","x":0,"y":0,"w":3,"h":2,"source":{"page":"` + srcID + `","kind":"sheet","range":"A1:B9","chart":"bar","series":["A","B","C","D","E","F","G","H","I"]}}`,
		"source key":     `{"type":"table","x":0,"y":0,"w":3,"h":2,"source":{"page":"` + srcID + `","kind":"db","sql":"x"}}`,
		"title long":     `{"type":"kpi","x":0,"y":0,"w":3,"h":2,"title":"` + strings.Repeat("a", MaxTitleRunes+1) + `"}`,
		"null":           `{"type":"kpi","x":0,"y":0,"w":3,"h":2,"title":null}`,
	}
	for name, s := range bad {
		if err := Validate("cards", "c1", fields(t, s)); err == nil {
			t.Errorf("%s: accepted %s", name, s)
		}
	}
	if err := Validate("settings", "main", fields(t, `{"public":1}`)); err != nil {
		t.Errorf("settings: %v", err)
	}
	for _, s := range []string{`{"public":2}`, `{"other":1}`} {
		if Validate("settings", "main", fields(t, s)) == nil {
			t.Errorf("settings accepted %s", s)
		}
	}
	if Validate("settings", "x", fields(t, `{"public":1}`)) == nil || Validate("rows", "a", fields(t, `{}`)) == nil {
		t.Error("unknown record accepted")
	}
}

func TestStampKeepsSourceWriter(t *testing.T) {
	now := time.Unix(0, 0)
	ed := live.Author{ID: 5}
	created, err := Stamp(ed, live.Op{Op: "set", Coll: "cards", ID: "c1"}, nil, fields(t, `{"type":"kpi","by":1,"source":{"page":"`+srcID+`","kind":"db","agg":"count"}}`), now)
	if err != nil || string(created["by"]) != "5" {
		t.Fatalf("create by = %s, %v", created["by"], err)
	}
	moved, _ := Stamp(live.Author{ID: 9}, live.Op{Op: "patch", Coll: "cards", ID: "c1"}, created, fields(t, `{"type":"kpi","by":9,"x":3,"source":{"page":"`+srcID+`","kind":"db","agg":"count"}}`), now)
	if string(moved["by"]) != "5" {
		t.Fatalf("move changed by to %s", moved["by"])
	}
	rebound, _ := Stamp(live.Author{ID: 9}, live.Op{Op: "patch", Coll: "cards", ID: "c1"}, created, fields(t, `{"type":"kpi","by":5,"source":{"page":"`+srcID+`","kind":"db","agg":"sum","col":"p1"}}`), now)
	if string(rebound["by"]) != "9" {
		t.Fatalf("source change by = %s", rebound["by"])
	}
	noBinder := fields(t, `{"type":"kpi","source":{"page":"`+srcID+`","kind":"db","agg":"count"}}`)
	if kept, _ := Stamp(live.Author{ID: 9}, live.Op{Op: "patch", Coll: "cards", ID: "c1"}, noBinder, noBinder, now); kept["by"] != nil {
		t.Fatalf("a card without a binder gained one without a source change: %s", kept["by"])
	}
	unbound, _ := Stamp(live.Author{ID: 9}, live.Op{Op: "patch", Coll: "cards", ID: "c1"}, created, fields(t, `{"type":"kpi","by":5}`), now)
	if _, ok := unbound["by"]; ok {
		t.Fatalf("card without source keeps by %s", unbound["by"])
	}
	restored, _ := Stamp(live.Author{}, live.Op{Op: "set", Coll: "cards", ID: "c1"}, nil, fields(t, `{"type":"kpi","by":5,"source":{"page":"`+srcID+`","kind":"db","agg":"count"}}`), now)
	if string(restored["by"]) != "5" {
		t.Fatalf("system write by = %s", restored["by"])
	}
}

func TestOwnerOnlyPublicToggle(t *testing.T) {
	if OwnerOnly([]live.Op{{Op: "patch", Coll: "cards", ID: "c1"}}) != nil {
		t.Error("cards are for every editor")
	}
	if OwnerOnly([]live.Op{{Op: "set", Coll: "settings", ID: "main"}}) == nil {
		t.Error("settings are owner only")
	}
}

func TestPublicRecordDropsSource(t *testing.T) {
	r := live.Record{Coll: "cards", ID: "c1", Data: json.RawMessage(`{"type":"kpi","title":"T","by":3,"source":{"page":"` + srcID + `","kind":"db","agg":"count"}}`)}
	out := PublicRecord(r)
	if string(out.Data) != `{"source":{"agg":"count"},"title":"T","type":"kpi"}` {
		t.Fatalf("public = %s", out.Data)
	}
	if !strings.Contains(string(r.Data), srcID) {
		t.Fatal("PublicRecord changed its input")
	}
	chart := PublicRecord(live.Record{Coll: "cards", ID: "c2", Data: json.RawMessage(`{"type":"chart","source":{"page":"` + srcID + `","kind":"sheet","range":"A1:B4","chart":"pie","series":["B"]}}`)})
	if string(chart.Data) != `{"source":{"chart":"pie"},"type":"chart"}` {
		t.Fatalf("public chart = %s", chart.Data)
	}
	if out := PublicRecord(live.Record{Coll: "cards", ID: "c3", Data: json.RawMessage(`{"type":"table","source":{"page":"` + srcID + `","kind":"db"}}`)}); strings.Contains(string(out.Data), "source") {
		t.Fatalf("public table = %s", out.Data)
	}
}

func TestSeedAndText(t *testing.T) {
	ops, err := ParseSeed([]byte(`{"cards":[{"type":"text","x":0,"y":0,"w":12,"h":2,"title":"Giới thiệu","text":"Xin **chào**"},{"type":"kpi","x":0,"y":2,"w":3,"h":2,"title":"Doanh thu"}]}`))
	if err != nil || len(ops) != 2 {
		t.Fatalf("seed = %v, %v", ops, err)
	}
	var recs []live.Record
	for _, o := range ops {
		var m map[string]json.RawMessage
		if err := json.Unmarshal(o.Data, &m); err != nil {
			t.Fatal(err)
		}
		if err := Validate(o.Coll, o.ID, m); err != nil {
			t.Fatalf("seed op %s invalid: %v", o.Data, err)
		}
		recs = append(recs, live.Record{Coll: o.Coll, ID: o.ID, Data: o.Data})
	}
	d := Load(recs)
	if len(d.Cards) != 2 || d.Cards[0].Body[1].B != 1 {
		t.Fatalf("loaded = %+v", d.Cards)
	}
	if txt := Text(recs); !strings.Contains(txt, "Giới thiệu") || !strings.Contains(txt, "chào") || !strings.Contains(txt, "Doanh thu") {
		t.Fatalf("text = %q", txt)
	}
	if ops, err := ParseSeed(nil); err != nil || len(ops) != 0 {
		t.Fatalf("empty seed = %v, %v", ops, err)
	}
}

func TestMarkerDoesNotClashWithDashRuntime(t *testing.T) {
	markers := live.Markers([]live.Kind{Kind})
	plain := []pages.File{{Path: "index.html", Data: []byte(`<script src="_rt/dash@1.js"></script>`)}}
	shell := []pages.File{{Path: "index.html", Data: []byte(`<script src="_rt/dashboard@1.js"></script>`)}}
	if k := pages.LiveKind(plain, markers); k != "" {
		t.Errorf("dash@1 page is %q", k)
	}
	if k := pages.LiveKind(shell, markers); k != Kind.Name {
		t.Errorf("dashboard page is %q", k)
	}
	if !strings.Contains(Kind.Marker, "dashboard@1.js") || strings.Contains("_rt/dash@1.js", Kind.Marker) {
		t.Errorf("marker %q", Kind.Marker)
	}
}
