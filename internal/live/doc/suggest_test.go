package doc

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"teampages/internal/live"
)

var (
	sgNow    = time.Unix(1766000000, 0)
	viewerAn = live.Author{ID: 7, Name: "An", ViewOnly: true}
	viewerBi = live.Author{ID: 8, Name: "Bình", ViewOnly: true}
	editorCu = live.Author{ID: 3, Name: "Cúc"}
)

func patchOp(id string) live.Op { return live.Op{Op: "patch", Coll: "blocks", ID: id} }

func stampTest(t *testing.T, a live.Author, old, merged string) ([]map[string]any, error) {
	t.Helper()
	var o map[string]json.RawMessage
	if old != "" {
		o = obj(t, old)
	}
	out, err := Stamp(a, patchOp("b1"), o, obj(t, merged), sgNow)
	if err != nil {
		return nil, err
	}
	if err := Validate("blocks", "b1", out); err != nil {
		t.Fatalf("stamped block invalid: %v (%s)", err, out["runs"])
	}
	var runs []map[string]any
	_ = json.Unmarshal(out["runs"], &runs)
	return runs, nil
}

func TestValidateSuggestionRuns(t *testing.T) {
	cases := []struct {
		name, data string
		ok         bool
	}{
		{"insert", `{"at":"a0","type":"paragraph","runs":[{"t":"x","s":"s1","k":"+","u":7,"n":"An","w":5}]}`, true},
		{"delete", `{"at":"a0","type":"paragraph","runs":[{"t":"x","s":"s1","k":"-","u":7,"n":"An","w":5}]}`, true},
		{"bad kind", `{"at":"a0","type":"paragraph","runs":[{"t":"x","s":"s1","k":"*","u":7,"n":"An","w":5}]}`, false},
		{"kind without id", `{"at":"a0","type":"paragraph","runs":[{"t":"x","k":"+"}]}`, false},
		{"author without id", `{"at":"a0","type":"paragraph","runs":[{"t":"x","u":7}]}`, false},
		{"bad id", `{"at":"a0","type":"paragraph","runs":[{"t":"x","s":"a b","k":"+","u":7,"n":"An","w":5}]}`, false},
		{"negative uid", `{"at":"a0","type":"paragraph","runs":[{"t":"x","s":"s1","k":"+","u":-1,"n":"An","w":5}]}`, false},
		{"in table cell", `{"at":"a0","type":"table","rows":[[[{"t":"x","s":"s1","k":"+","u":7,"n":"An","w":5}]]]}`, false},
		{"toc", `{"at":"a0","type":"toc"}`, true},
		{"toc with runs", `{"at":"a0","type":"toc","runs":[{"t":"x"}]}`, false},
	}
	for _, c := range cases {
		if err := Validate("blocks", "b1", obj(t, c.data)); (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want ok %v", c.name, err, c.ok)
		}
	}
}

func TestStampSuggestionAuthorship(t *testing.T) {
	runs, err := stampTest(t, viewerAn, `{"at":"a0","type":"paragraph","runs":[{"t":"Xin chào"}]}`,
		`{"at":"a0","type":"paragraph","runs":[{"t":"Xin chào"},{"t":" bạn","s":"s1","k":"+","u":99,"n":"Giả","w":1}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if r := runs[1]; r["u"] != float64(7) || r["n"] != "An" || r["w"] != float64(sgNow.Unix()) {
		t.Fatalf("new suggestion not stamped with the writer: %v", r)
	}
	old := `{"at":"a0","type":"paragraph","runs":[{"t":"Xin chào"},{"t":" bạn","s":"s1","k":"+","u":7,"n":"An","w":5}]}`
	runs, err = stampTest(t, editorCu, old,
		`{"at":"a0","type":"paragraph","runs":[{"t":"Ồ "},{"t":"Xin chào"},{"t":" bạn","s":"s1","k":"+","u":3,"n":"Cúc","w":9}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if r := runs[2]; r["u"] != float64(7) || r["n"] != "An" || r["w"] != float64(5) {
		t.Errorf("existing suggestion lost its author: %v", r)
	}
}

func TestViewerMaySuggestOnly(t *testing.T) {
	base := `{"at":"a0","type":"paragraph","runs":[{"t":"Xin chào bạn"}]}`
	withAn := `{"at":"a0","type":"paragraph","runs":[{"t":"Xin "},{"t":"chào","s":"s1","k":"-","u":7,"n":"An","w":5},{"t":" bạn"},{"t":"!","s":"s2","k":"+","u":7,"n":"An","w":5}]}`
	withBi := `{"at":"a0","type":"paragraph","runs":[{"t":"Xin chào bạn"},{"t":"?","s":"s9","k":"+","u":8,"n":"Bình","w":5}]}`
	cases := []struct {
		name    string
		a       live.Author
		old, to string
		ok      bool
	}{
		{"insert", viewerAn, base, `{"at":"a0","type":"paragraph","runs":[{"t":"Xin chào"},{"t":" nhé","s":"n1","k":"+"},{"t":" bạn"}]}`, true},
		{"mark deletion", viewerAn, base, `{"at":"a0","type":"paragraph","runs":[{"t":"Xin "},{"t":"chào","s":"n1","k":"-"},{"t":" bạn"}]}`, true},
		{"withdraw own", viewerAn, withAn, base, true},
		{"extend own insertion", viewerAn, withAn, `{"at":"a0","type":"paragraph","runs":[{"t":"Xin "},{"t":"chào","s":"s1","k":"-","u":7,"n":"An","w":5},{"t":" bạn"},{"t":"!!","s":"s2","k":"+"}]}`, true},
		{"edit plain text", viewerAn, base, `{"at":"a0","type":"paragraph","runs":[{"t":"Xin chao bạn"}]}`, false},
		{"delete plain text", viewerAn, base, `{"at":"a0","type":"paragraph","runs":[{"t":"Xin bạn"}]}`, false},
		{"bold plain text", viewerAn, base, `{"at":"a0","type":"paragraph","runs":[{"t":"Xin chào bạn","b":1}]}`, false},
		{"withdraw another's", viewerAn, withBi, base, false},
		{"edit another's", viewerAn, withBi, `{"at":"a0","type":"paragraph","runs":[{"t":"Xin chào bạn"},{"t":"??","s":"s9","k":"+"}]}`, false},
		{"reuse another's id", viewerAn, withBi, `{"at":"a0","type":"paragraph","runs":[{"t":"Xin chào bạn"},{"t":"?","s":"s9","k":"+","u":8,"n":"Bình","w":5},{"t":"x","s":"s9","k":"+"}]}`, false},
		{"delete another's insertion", viewerAn, withBi, `{"at":"a0","type":"paragraph","runs":[{"t":"Xin chào bạn"},{"t":"?","s":"n2","k":"-"}]}`, false},
		{"retype", viewerAn, base, `{"at":"a0","type":"heading","level":1,"runs":[{"t":"Xin chào bạn"}]}`, false},
		{"move", viewerAn, base, `{"at":"a5","type":"paragraph","runs":[{"t":"Xin chào bạn"}]}`, false},
		{"editor edits freely", editorCu, base, `{"at":"a0","type":"paragraph","runs":[{"t":"Khác hẳn"}]}`, true},
		{"other viewer withdraws own", viewerBi, withBi, base, true},
	}
	for _, c := range cases {
		_, err := stampTest(t, c.a, c.old, c.to)
		if (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want ok %v", c.name, err, c.ok)
		}
	}
	blk := obj(t, base)
	if _, err := Stamp(viewerAn, live.Op{Op: "set", Coll: "blocks", ID: "n1"}, nil, blk, sgNow); err == nil {
		t.Error("viewer created a block")
	}
	if _, err := Stamp(viewerAn, live.Op{Op: "delete", Coll: "blocks", ID: "b1"}, blk, nil, sgNow); err == nil {
		t.Error("viewer deleted a block")
	}
}

func TestViewerMayComment(t *testing.T) {
	op := func(id string) live.Op { return live.Op{Op: "set", Coll: "comments", ID: id} }
	out, err := Stamp(viewerAn, op("c1"), nil, obj(t, `{"block":"b1","text":"Hi"}`), sgNow)
	if err != nil {
		t.Fatalf("viewer comment refused: %v", err)
	}
	if string(out["uid"]) != "7" || string(out["by"]) != `"An"` {
		t.Errorf("comment = %v", out)
	}
	mine := `{"block":"b1","text":"Hi","by":"An","uid":7,"at":1}`
	theirs := `{"block":"b1","text":"Hi","by":"Cúc","uid":3,"at":1}`
	cases := []struct {
		name    string
		old, to string
		ok      bool
	}{
		{"edit own", mine, `{"block":"b1","text":"Hello","by":"An","uid":7,"at":1}`, true},
		{"remove own", mine, `{"block":"b1","text":"Hi","by":"An","uid":7,"at":1,"gone":1}`, true},
		{"react to another's", theirs, `{"block":"b1","text":"Hi","by":"Cúc","uid":3,"at":1,"re":{"👍":[7]}}`, true},
		{"resolve another's", theirs, `{"block":"b1","text":"Hi","by":"Cúc","uid":3,"at":1,"resolved":1}`, false},
		{"edit another's", theirs, `{"block":"b1","text":"Xấu","by":"Cúc","uid":3,"at":1}`, false},
	}
	for _, c := range cases {
		_, err := Stamp(viewerAn, live.Op{Op: "patch", Coll: "comments", ID: "c1"}, obj(t, c.old), obj(t, c.to), sgNow)
		if (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want ok %v", c.name, err, c.ok)
		}
	}
	if _, err := Stamp(viewerAn, live.Op{Op: "delete", Coll: "comments", ID: "c1"}, obj(t, mine), nil, sgNow); err == nil {
		t.Error("viewer hard-deleted a comment")
	}
}

func sgBlocks() []Block {
	return []Block{
		{ID: "b1", Type: "paragraph", Runs: []Run{{T: "Xin "}, {T: "chào", S: "s1", K: "-", U: 7, N: "An", W: 5}, {T: " bạn"}, {T: " nhé", S: "s2", K: "+", U: 7, N: "An", W: 6}}},
		{ID: "b2", Type: "heading", Level: 1, Runs: []Run{{T: "Mục"}, {T: " lớn", S: "s3", K: "+", U: 8, N: "Bình", W: 7}}},
	}
}

func TestAcceptRejectSuggestions(t *testing.T) {
	b := sgBlocks()[0]
	if got := PlainText(Accept(b.Runs, "s1")); got != "Xin  bạn nhé" {
		t.Errorf("accept deletion = %q", got)
	}
	if got := PlainText(Accept(b.Runs, "s2")); got != "Xin chào bạn nhé" || len(Suggestions([]Block{{ID: "b1", Runs: Accept(b.Runs, "s2")}})) != 1 {
		t.Errorf("accept insertion = %q", got)
	}
	if got := PlainText(Reject(b.Runs, "s2")); got != "Xin chào bạn" {
		t.Errorf("reject insertion = %q", got)
	}
	if got := Reject(b.Runs, "s1"); PlainText(got) != "Xin chào bạn nhé" || got[0].S != "" || len(got) != 2 {
		t.Errorf("reject deletion = %+v", got)
	}
	if got := PlainText(Accept(b.Runs, "")); got != "Xin  bạn nhé" {
		t.Errorf("accept all = %q", got)
	}
	if got := PlainText(Reject(b.Runs, "")); got != "Xin chào bạn" {
		t.Errorf("reject all = %q", got)
	}
}

func TestSuggestionsListAndBaseText(t *testing.T) {
	bs := sgBlocks()
	list := Suggestions(bs)
	if len(list) != 3 || list[0].ID != "s1" || list[0].Kind != "delete" || list[0].Deleted != "chào" || list[0].By != "An" || list[2].Block != "b2" {
		t.Fatalf("suggestions = %+v", list)
	}
	md := ToMarkdown(bs)
	if md != "Xin chào bạn\n\n# Mục\n" {
		t.Errorf("markdown shows suggestions: %q", md)
	}
	recs := []live.Record{rec("blocks", "b1", `{"at":"a0","type":"paragraph","runs":[{"t":"Có"},{"t":" thêm","s":"s1","k":"+","u":7,"n":"An","w":5}]}`)}
	if got := Text(recs); got != "Có" {
		t.Errorf("text = %q", got)
	}
}

func TestTocMarkdown(t *testing.T) {
	bs := FromMarkdown("[TOC]\n\n# Một")
	if len(bs) != 2 || bs[0].Type != "toc" {
		t.Fatalf("blocks = %+v", bs)
	}
	if md := ToMarkdown(bs); !strings.HasPrefix(md, "[TOC]\n\n# Một") {
		t.Errorf("markdown = %q", md)
	}
}

func TestSuggestedBy(t *testing.T) {
	recs := []live.Record{
		rec("blocks", "b1", `{"at":"a0","type":"paragraph","runs":[{"t":"x","s":"s1","k":"+","u":7,"n":"An","w":5}]}`),
		rec("comments", "c1", `{"block":"b1","text":"Hi","by":"An","uid":8,"at":1}`),
	}
	if !SuggestedBy(recs, 7) || SuggestedBy(recs, 8) {
		t.Error("SuggestedBy")
	}
}

func TestCommentReactionsValidated(t *testing.T) {
	if err := Validate("comments", "c1", obj(t, `{"block":"b1","text":"Hi","by":"An","uid":3,"at":5,"re":{"👍":[3]}}`)); err != nil {
		t.Errorf("reactions refused: %v", err)
	}
	if err := Validate("comments", "c1", obj(t, `{"block":"b1","text":"Hi","by":"An","uid":3,"at":5,"re":{"💩":[3]}}`)); err == nil {
		t.Error("unknown emoji accepted")
	}
}

func TestPublicRecordShowsAcceptedTextOnly(t *testing.T) {
	raw := `{"type":"p","at":"a","runs":[{"t":"Xin "},{"t":"chào ","s":"s1","k":"+","u":7,"n":"An","w":1},{"t":"cũ","s":"s1","k":"-","u":7,"n":"An","w":1,"b":1},{"t":" bạn"}]}`
	in := live.Record{Coll: "blocks", ID: "b1", Seq: 4, Data: json.RawMessage(raw)}
	out := Kind.PublicRecord(in)
	if string(in.Data) != raw {
		t.Fatalf("input changed: %s", in.Data)
	}
	if out.Coll != "blocks" || out.ID != "b1" || out.Seq != 4 {
		t.Fatalf("record = %+v", out)
	}
	s := string(out.Data)
	for _, bad := range []string{"chào", "An", `"s"`, `"k"`, `"u"`, `"w"`} {
		if strings.Contains(s, bad) {
			t.Errorf("public block has %s: %s", bad, s)
		}
	}
	var b Block
	if err := json.Unmarshal(out.Data, &b); err != nil {
		t.Fatal(err)
	}
	if b.Type != "p" || b.At != "a" || PlainText(b.Runs) != "Xin cũ bạn" {
		t.Errorf("block = %+v", b)
	}
	plainRec := live.Record{Coll: "blocks", ID: "b2", Data: json.RawMessage(`{"type":"p","runs":[{"t":"x"}]}`)}
	if got := Kind.PublicRecord(plainRec); string(got.Data) != string(plainRec.Data) {
		t.Errorf("plain block changed: %s", got.Data)
	}
}
