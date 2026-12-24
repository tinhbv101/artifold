package form

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"teampages/internal/live"
	"teampages/internal/live/sheet"
)

func obj(t *testing.T, s string) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("bad test json %s: %v", s, err)
	}
	return m
}

func TestValidate(t *testing.T) {
	long := strings.Repeat("a", MaxLabelRunes+1)
	cases := []struct {
		name, coll, id, data string
		ok                   bool
	}{
		{"settings", "settings", "form", `{"title":"Khảo sát","description":"Mô tả","confirm":"Cảm ơn","public":1,"closed":1}`, true},
		{"settings empty", "settings", "form", `{}`, true},
		{"settings other id", "settings", "x", `{}`, false},
		{"settings unknown", "settings", "form", `{"html":"<b>"}`, false},
		{"settings public 2", "settings", "form", `{"public":2}`, false},
		{"settings long title", "settings", "form", `{"title":"` + strings.Repeat("t", 201) + `"}`, false},
		{"text", "fields", "f1", `{"at":"a0","type":"text","label":"Họ tên","required":1,"help":"Ghi đầy đủ"}`, true},
		{"heading", "fields", "f1", `{"at":"a0","type":"heading","label":"Phần 1"}`, true},
		{"heading required", "fields", "f1", `{"at":"a0","type":"heading","label":"Phần 1","required":1}`, false},
		{"choice", "fields", "f1", `{"at":"a0","type":"choice","label":"Chọn","options":["A","B"]}`, true},
		{"multi", "fields", "f1", `{"at":"a0","type":"multi","label":"Chọn","options":["A"]}`, true},
		{"choice without options", "fields", "f1", `{"at":"a0","type":"choice","label":"Chọn"}`, false},
		{"choice dup options", "fields", "f1", `{"at":"a0","type":"choice","label":"Chọn","options":["A","A"]}`, false},
		{"choice empty option", "fields", "f1", `{"at":"a0","type":"choice","label":"Chọn","options":[" "]}`, false},
		{"options on text", "fields", "f1", `{"at":"a0","type":"text","label":"X","options":["A"]}`, false},
		{"rating", "fields", "f1", `{"at":"a0","type":"rating","label":"Điểm"}`, true},
		{"number", "fields", "f1", `{"at":"a0","type":"number","label":"Tuổi"}`, true},
		{"date", "fields", "f1", `{"at":"a0","type":"date","label":"Ngày"}`, true},
		{"longtext", "fields", "f1", `{"at":"a0","type":"longtext","label":"Ý kiến"}`, true},
		{"unknown type", "fields", "f1", `{"at":"a0","type":"video","label":"Tệp"}`, false},
		{"no label", "fields", "f1", `{"at":"a0","type":"text","label":" "}`, false},
		{"long label", "fields", "f1", `{"at":"a0","type":"text","label":"` + long + `"}`, false},
		{"bad at", "fields", "f1", `{"at":"a00","type":"text","label":"X"}`, false},
		{"null", "fields", "f1", `{"at":"a0","type":"text","label":null}`, false},
		{"unknown field", "fields", "f1", `{"at":"a0","type":"text","label":"X","x":1}`, false},
		{"sys", "sys", "form", `{"sheet":"0a1b2c3d-0000-4000-8000-00000000000a","count":3,"cols":{"#time":"c1","f1":"c3"}}`, true},
		{"sys bad sheet", "sys", "form", `{"sheet":"../x"}`, false},
		{"sys negative", "sys", "form", `{"count":-1}`, false},
		{"sys bad col", "sys", "form", `{"cols":{"f1":"a b"}}`, false},
		{"other coll", "blocks", "b1", `{}`, false},
	}
	for _, c := range cases {
		err := Validate(c.coll, c.id, obj(t, c.data))
		if (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want ok %v", c.name, err, c.ok)
		}
	}
	opts := make([]string, MaxOptions+1)
	for i := range opts {
		opts[i] = fmt.Sprint("o", i)
	}
	raw, _ := json.Marshal(map[string]any{"at": "a0", "type": "choice", "label": "X", "options": opts})
	if Validate("fields", "f1", obj(t, string(raw))) == nil {
		t.Error("too many options accepted")
	}
}

func TestStampKeepsSysServerOnly(t *testing.T) {
	member := live.Author{ID: 3, Name: "An"}
	merged := obj(t, `{"count":0}`)
	if _, err := Stamp(member, live.Op{Op: "set", Coll: "sys", ID: "form"}, nil, merged, time.Now()); err == nil {
		t.Error("member wrote sys")
	}
	if _, err := Stamp(live.Author{Name: "Khách", Guest: true}, live.Op{Op: "set", Coll: "sys", ID: "form"}, nil, merged, time.Now()); err == nil {
		t.Error("guest wrote sys")
	}
	if _, err := Stamp(live.Author{}, live.Op{Op: "set", Coll: "sys", ID: "form"}, nil, merged, time.Now()); err != nil {
		t.Errorf("system write refused: %v", err)
	}
	if _, err := Stamp(member, live.Op{Op: "patch", Coll: "fields", ID: "f1"}, nil, obj(t, `{"at":"a0"}`), time.Now()); err != nil {
		t.Errorf("member field write refused: %v", err)
	}
}

func TestCheckCapsFields(t *testing.T) {
	recs := make([]live.Record, MaxFields+1)
	for i := range recs {
		recs[i] = live.Record{Coll: "fields", ID: fmt.Sprint("f", i), Data: json.RawMessage(`{}`)}
	}
	read := func(n int) func(string) ([]live.Record, error) {
		return func(coll string) ([]live.Record, error) {
			if coll != "fields" {
				return nil, nil
			}
			return recs[:n], nil
		}
	}
	ops := []live.Op{{Op: "set", Coll: "fields", ID: "f0"}}
	if err := Check(read(MaxFields), ops); err != nil {
		t.Errorf("%d fields refused: %v", MaxFields, err)
	}
	if err := Check(read(MaxFields+1), ops); !errors.Is(err, live.ErrLimit) {
		t.Errorf("%d fields = %v, want ErrLimit", MaxFields+1, err)
	}
	if err := Check(read(MaxFields+1), []live.Op{{Op: "set", Coll: "settings", ID: "form"}}); err != nil {
		t.Errorf("settings-only batch checked fields: %v", err)
	}
}

func seeded(t *testing.T, seed string) *Form {
	t.Helper()
	ops, err := ParseSeed([]byte(seed))
	if err != nil {
		t.Fatal(err)
	}
	var recs []live.Record
	for i, o := range ops {
		var d map[string]json.RawMessage
		if err := json.Unmarshal(o.Data, &d); err != nil {
			t.Fatal(err)
		}
		if err := Validate(o.Coll, o.ID, d); err != nil {
			t.Fatalf("seed op %s/%s: %v", o.Coll, o.ID, err)
		}
		recs = append(recs, live.Record{Coll: o.Coll, ID: o.ID, Data: o.Data, Seq: int64(i + 1)})
	}
	return Load(recs)
}

const surveySeed = `{"title":"Khảo sát","description":"Vài câu hỏi","confirm":"Cảm ơn!","public":true,"fields":[
	{"type":"heading","label":"Về bạn"},
	{"type":"text","label":"Họ tên","required":true},
	{"type":"number","label":"Tuổi"},
	{"type":"date","label":"Ngày sinh"},
	{"type":"choice","label":"Phòng","options":["Kỹ thuật","Kinh doanh"],"required":true},
	{"type":"multi","label":"Sở thích","options":["Đọc","Chạy","Nấu ăn"]},
	{"type":"rating","label":"Hài lòng"},
	{"type":"longtext","label":"Góp ý","help":"Không bắt buộc"}]}`

func TestParseSeedAndLoad(t *testing.T) {
	f := seeded(t, surveySeed)
	if f.Settings.Title != "Khảo sát" || f.Settings.Confirm != "Cảm ơn!" || f.Settings.Public != 1 || f.Settings.Closed != 0 {
		t.Fatalf("settings = %+v", f.Settings)
	}
	var got []string
	for _, fl := range f.Fields {
		got = append(got, fl.Type+":"+fl.Label)
	}
	want := "heading:Về bạn text:Họ tên number:Tuổi date:Ngày sinh choice:Phòng multi:Sở thích rating:Hài lòng longtext:Góp ý"
	if strings.Join(got, " ") != want {
		t.Fatalf("fields = %v", got)
	}
	if f.Fields[1].Required != 1 || len(f.Fields[4].Options) != 2 || f.Fields[7].Help != "Không bắt buộc" {
		t.Errorf("field details lost: %+v", f.Fields)
	}
	if empty := seeded(t, ""); len(empty.Fields) != 0 {
		t.Errorf("empty seed has fields: %+v", empty.Fields)
	}
	if txt := Text(recordsOf(t, surveySeed)); !strings.Contains(txt, "Khảo sát") || !strings.Contains(txt, "Sở thích") || !strings.Contains(txt, "Kinh doanh") {
		t.Errorf("text = %q", txt)
	}
}

func recordsOf(t *testing.T, seed string) []live.Record {
	t.Helper()
	ops, err := ParseSeed([]byte(seed))
	if err != nil {
		t.Fatal(err)
	}
	recs := make([]live.Record, len(ops))
	for i, o := range ops {
		recs[i] = live.Record{Coll: o.Coll, ID: o.ID, Data: o.Data}
	}
	return recs
}

func answers(t *testing.T, s string) map[string]json.RawMessage {
	t.Helper()
	return obj(t, s)
}

func TestAnswers(t *testing.T) {
	f := seeded(t, surveySeed)
	id := func(label string) string {
		for _, fl := range f.Fields {
			if fl.Label == label {
				return fl.ID
			}
		}
		t.Fatalf("no field %s", label)
		return ""
	}
	name, age, born, team, likes, rate, note := id("Họ tên"), id("Tuổi"), id("Ngày sinh"), id("Phòng"), id("Sở thích"), id("Hài lòng"), id("Góp ý")
	good := fmt.Sprintf(`{%q:"=HYPERLINK(\"x\")",%q:31,%q:"2001-02-03",%q:"Kinh doanh",%q:["Chạy","Đọc"],%q:4,%q:"TRUE","zz-unknown":"x"}`,
		name, age, born, team, likes, rate, note)
	cells, err := Answers(f.Fields, answers(t, good))
	if err != nil {
		t.Fatalf("good answers refused: %v", err)
	}
	want := map[string]any{name: `'=HYPERLINK("x")`, age: 31.0, born: "'2001-02-03", team: "'Kinh doanh", likes: "'Đọc, Chạy", rate: 4.0, note: "'TRUE"}
	if fmt.Sprint(cells) != fmt.Sprint(want) {
		t.Fatalf("cells = %v\nwant %v", cells, want)
	}

	bad := []struct {
		name, body, field string
	}{
		{"missing required", fmt.Sprintf(`{%q:"Kinh doanh"}`, team), name},
		{"blank required", fmt.Sprintf(`{%q:"  ",%q:"Kinh doanh"}`, name, team), name},
		{"choice not offered", fmt.Sprintf(`{%q:"An",%q:"Marketing"}`, name, team), team},
		{"multi not offered", fmt.Sprintf(`{%q:"An",%q:"Kỹ thuật",%q:["Bơi"]}`, name, team, likes), likes},
		{"multi dup", fmt.Sprintf(`{%q:"An",%q:"Kỹ thuật",%q:["Đọc","Đọc"]}`, name, team, likes), likes},
		{"number as text", fmt.Sprintf(`{%q:"An",%q:"Kỹ thuật",%q:"31"}`, name, team, age), age},
		{"bad date", fmt.Sprintf(`{%q:"An",%q:"Kỹ thuật",%q:"2001-02-30"}`, name, team, born), born},
		{"rating 6", fmt.Sprintf(`{%q:"An",%q:"Kỹ thuật",%q:6}`, name, team, rate), rate},
		{"rating 2.5", fmt.Sprintf(`{%q:"An",%q:"Kỹ thuật",%q:2.5}`, name, team, rate), rate},
		{"text too long", fmt.Sprintf(`{%q:%q,%q:"Kỹ thuật"}`, name, strings.Repeat("x", MaxAnswerRunes+1), team), name},
		{"text as array", fmt.Sprintf(`{%q:["a"],%q:"Kỹ thuật"}`, name, team), name},
	}
	for _, c := range bad {
		_, err := Answers(f.Fields, answers(t, c.body))
		var ae *AnswerError
		if !errors.As(err, &ae) || ae.Fields[c.field] == "" {
			t.Errorf("%s: err = %v, want an error on %s", c.name, err, c.field)
		}
	}
	if _, err := Answers(f.Fields, answers(t, fmt.Sprintf(`{%q:"An",%q:"Kỹ thuật",%q:%q}`, name, team, note, strings.Repeat("x", MaxAnswerRunes)))); err != nil {
		t.Errorf("answer of exactly %d runes refused: %v", MaxAnswerRunes, err)
	}
	many := map[string]json.RawMessage{}
	for i := range MaxFields + 1 {
		many[fmt.Sprint("k", i)] = json.RawMessage(`"x"`)
	}
	if _, err := Answers(f.Fields, many); err == nil {
		t.Error("more answers than the field cap accepted")
	}
}

func TestAnswersTotalCap(t *testing.T) {
	var fields []Field
	body := map[string]json.RawMessage{}
	for i := range 10 {
		id := fmt.Sprint("f", i)
		fields = append(fields, Field{ID: id, Type: "longtext", Label: id})
		body[id], _ = json.Marshal(strings.Repeat("ữ", MaxAnswerRunes))
	}
	_, err := Answers(fields, body)
	var ae *AnswerError
	if !errors.As(err, &ae) || ae.Message == "" {
		t.Fatalf("10 × %d runes = %v, want a total-size error", MaxAnswerRunes, err)
	}
}

func apply(t *testing.T, recs []live.Record, ops []live.Op) []live.Record {
	t.Helper()
	byKey := map[string]int{}
	for i, r := range recs {
		byKey[r.Coll+"/"+r.ID] = i
	}
	for _, o := range ops {
		if o.Op != "set" {
			t.Fatalf("unexpected op %+v", o)
		}
		var d map[string]json.RawMessage
		if err := json.Unmarshal(o.Data, &d); err != nil {
			t.Fatal(err)
		}
		if err := sheet.Validate(o.Coll, o.ID, d); err != nil {
			t.Fatalf("invalid sheet op %s/%s: %v", o.Coll, o.ID, err)
		}
		rec := live.Record{Coll: o.Coll, ID: o.ID, Data: o.Data}
		if i, ok := byKey[rec.Coll+"/"+rec.ID]; ok {
			recs[i] = rec
		} else {
			byKey[rec.Coll+"/"+rec.ID] = len(recs)
			recs = append(recs, rec)
		}
	}
	return recs
}

func ids() func() string {
	n := 0
	return func() string { n++; return fmt.Sprint("x", n) }
}

func grid(t *testing.T, recs []live.Record) [][]string {
	t.Helper()
	g := sheet.Load(recs)
	res, err := sheet.Read(t.Context(), g, "", "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var out [][]string
	for _, c := range res.Cells {
		if c.Value == nil {
			continue
		}
		var r, col int
		var letters string
		fmt.Sscanf(strings.TrimLeft(c.A1, "ABCDEFGHIJKLMNOPQRSTUVWXYZ"), "%d", &r)
		letters = strings.TrimRight(c.A1, "0123456789")
		col = int(letters[0]-'A') + 1
		for len(out) < r {
			out = append(out, nil)
		}
		for len(out[r-1]) < col {
			out[r-1] = append(out[r-1], "")
		}
		out[r-1][col-1] = fmt.Sprint(c.Value)
	}
	return out
}

func TestAppendHeaderEvolution(t *testing.T) {
	var recs []live.Record
	gen := ids()
	heads := []Head{{TimeKey, "Thời gian"}, {WhoKey, "Người gửi"}, {"f1", "Họ tên"}, {"f2", "Tuổi"}}
	ops, lay, err := Append(recs, Layout{}, heads, nil, gen)
	if err != nil {
		t.Fatal(err)
	}
	recs = apply(t, recs, ops)
	if got := fmt.Sprint(grid(t, recs)); got != "[[Thời gian Người gửi Họ tên Tuổi]]" {
		t.Fatalf("header = %s", got)
	}
	if len(lay.Cols) != 4 || lay.Tab == "" || lay.Head == "" {
		t.Fatalf("layout = %+v", lay)
	}

	row := map[string]any{TimeKey: "'2026-12-19 10:00:00", WhoKey: "'An", "f1": "'=1+1", "f2": 31.0}
	ops, lay, err = Append(recs, lay, heads, row, gen)
	if err != nil {
		t.Fatal(err)
	}
	recs = apply(t, recs, ops)

	renamed := []Head{{TimeKey, "Thời gian"}, {WhoKey, "Người gửi"}, {"f3", "Email"}, {"f1", "Tên đầy đủ"}}
	ops, lay, err = Append(recs, lay, renamed, map[string]any{TimeKey: "'t2", WhoKey: "'Khách", "f1": "'Bình", "f3": "'b@example.test"}, gen)
	if err != nil {
		t.Fatal(err)
	}
	recs = apply(t, recs, ops)
	got := fmt.Sprint(grid(t, recs))
	want := "[[Thời gian Người gửi Tên đầy đủ Tuổi Email] [2026-12-19 10:00:00 An =1+1 31] [t2 Khách Bình  b@example.test]]"
	if got != want {
		t.Fatalf("sheet = %s\nwant    %s", got, want)
	}
	if again, _, err := Append(recs, lay, renamed, nil, gen); err != nil || len(again) != 0 {
		t.Errorf("unchanged header rewrote %d ops (%v)", len(again), err)
	}
}

func TestAppendSkipsRowsPeopleTypedAndFollowsMovedColumns(t *testing.T) {
	var recs []live.Record
	gen := ids()
	heads := []Head{{TimeKey, "Thời gian"}, {WhoKey, "Người gửi"}, {"f1", "Họ tên"}}
	ops, lay, err := Append(recs, Layout{}, heads, map[string]any{TimeKey: "'t1", WhoKey: "'An", "f1": "'A"}, gen)
	if err != nil {
		t.Fatal(err)
	}
	recs = apply(t, recs, ops)
	g := sheet.Load(recs)
	tab := g.Tabs()[0]
	more, err := sheet.Expand(g, []sheet.A1Op{{Tab: tab.Name, InsertCols: &sheet.Span{At: 1}}, {Tab: tab.Name, Set: "A5", Input: "ghi chú"}}, gen)
	if err != nil {
		t.Fatal(err)
	}
	recs = apply(t, recs, more)
	ops, _, err = Append(recs, lay, heads, map[string]any{TimeKey: "'t2", WhoKey: "'Bình", "f1": "'B"}, gen)
	if err != nil {
		t.Fatal(err)
	}
	recs = apply(t, recs, ops)
	got := fmt.Sprint(grid(t, recs))
	want := "[[ Thời gian Người gửi Họ tên] [ t1 An A] [] [] [ghi chú] [ t2 Bình B]]"
	if got != want {
		t.Fatalf("sheet = %s\nwant    %s", got, want)
	}
}

func appendOne(t *testing.T, recs []live.Record, lay Layout, heads []Head, row map[string]any, gen func() string) ([]live.Record, Layout) {
	t.Helper()
	ops, lay, err := Append(recs, lay, heads, row, gen)
	if err != nil {
		t.Fatal(err)
	}
	return apply(t, recs, ops), lay
}

func edit(t *testing.T, recs []live.Record, gen func() string, ops ...sheet.A1Op) []live.Record {
	t.Helper()
	more, err := sheet.Expand(sheet.Load(recs), ops, gen)
	if err != nil {
		t.Fatal(err)
	}
	return apply(t, recs, more)
}

func TestAppendNeverWritesIntoRowsPeopleMoved(t *testing.T) {
	heads := []Head{{TimeKey, "Thời gian"}, {WhoKey, "Người gửi"}, {"f1", "Họ tên"}}
	start := func() ([]live.Record, Layout, func() string) {
		gen := ids()
		recs, lay := appendOne(t, nil, Layout{}, heads, map[string]any{TimeKey: "'t1", WhoKey: "'An", "f1": "'A"}, gen)
		return recs, lay, gen
	}
	second := map[string]any{TimeKey: "'t2", WhoKey: "'Bình", "f1": "'B"}

	recs, lay, gen := start()
	recs = edit(t, recs, gen, sheet.A1Op{DeleteRows: &sheet.Span{At: 1}})
	recs, _ = appendOne(t, recs, lay, heads, second, gen)
	if got, want := fmt.Sprint(grid(t, recs)), "[[t1 An A] [Thời gian Người gửi Họ tên] [t2 Bình B]]"; got != want {
		t.Errorf("after deleting the header row: %s, want %s", got, want)
	}

	recs, lay, gen = start()
	recs = edit(t, recs, gen, sheet.A1Op{InsertRows: &sheet.Span{At: 1}}, sheet.A1Op{Set: "A1", Input: "Tiêu đề của tôi"})
	recs, _ = appendOne(t, recs, lay, append(heads, Head{"f2", "Mới"}), map[string]any{TimeKey: "'t2", WhoKey: "'Bình", "f1": "'B", "f2": "'C"}, gen)
	if got, want := fmt.Sprint(grid(t, recs)), "[[Tiêu đề của tôi] [Thời gian Người gửi Họ tên Mới] [t1 An A] [t2 Bình B C]]"; got != want {
		t.Errorf("after a row above the header: %s, want %s", got, want)
	}

	recs, lay, gen = start()
	recs = edit(t, recs, gen, sheet.A1Op{Set: "A1", Input: "Lúc gửi"})
	renamed := []Head{{TimeKey, "Thời gian"}, {WhoKey, "Người trả lời"}, {"f1", "Họ tên"}}
	recs, _ = appendOne(t, recs, lay, renamed, second, gen)
	if got, want := fmt.Sprint(grid(t, recs)), "[[Lúc gửi Người trả lời Họ tên] [t1 An A] [t2 Bình B]]"; got != want {
		t.Errorf("after editing a header cell: %s, want %s", got, want)
	}

	recs, lay, gen = start()
	recs = edit(t, recs, gen, sheet.A1Op{AddTab: "Ghi chú"}, sheet.A1Op{Tab: "Ghi chú", Set: "A1", Input: "giữ nguyên"})
	for i, r := range recs {
		if r.Coll == "meta" {
			var m map[string]any
			_ = json.Unmarshal(r.Data, &m)
			tabs := m["tabs"].([]any)
			m["tabs"] = []any{tabs[1], tabs[0]}
			recs[i].Data, _ = json.Marshal(m)
		}
	}
	recs, _ = appendOne(t, recs, lay, heads, second, gen)
	if got, want := fmt.Sprint(grid(t, recs)), "[[giữ nguyên]]"; got != want {
		t.Errorf("first tab after reordering: %s, want %s", got, want)
	}
	res, err := sheet.Read(t.Context(), sheet.Load(recs), "Trang tính 1", "A3:C3", time.Now())
	if err != nil || len(res.Cells) != 3 || res.Cells[1].Value != "Bình" {
		t.Errorf("response tab row 3 = %+v, %v", res.Cells, err)
	}
}

func TestAppendRefusesPastTheColumnCap(t *testing.T) {
	var heads []Head
	for i := range sheet.MaxCols + 1 {
		heads = append(heads, Head{fmt.Sprint("f", i), fmt.Sprint("Câu ", i)})
	}
	if _, _, err := Append(nil, Layout{}, heads, nil, ids()); !errors.Is(err, live.ErrLimit) {
		t.Fatalf("err = %v, want ErrLimit", err)
	}
}
