package doc

import (
	"encoding/json"
	"testing"

	"teampages/internal/live"
)

const srcPage = "0a1b2c3d-0000-4000-8000-00000000000a"

func TestSharedBlockField(t *testing.T) {
	for _, c := range []struct {
		name, data string
		ok         bool
	}{
		{"a source block", `{"at":"a0","type":"embed","page":"` + srcPage + `","block":"b1:2"}`, true},
		{"a bad block id", `{"at":"a0","type":"embed","page":"` + srcPage + `","block":"a b"}`, false},
		{"a block and a chart", `{"at":"a0","type":"embed","page":"` + srcPage + `","block":"b1","chart":"c1"}`, false},
		{"a block without a page", `{"at":"a0","type":"embed","block":"b1"}`, false},
		{"a block on text", `{"at":"a0","type":"paragraph","block":"b1"}`, false},
	} {
		var d map[string]json.RawMessage
		if err := json.Unmarshal([]byte(c.data), &d); err != nil {
			t.Fatal(err)
		}
		if err := Validate("blocks", "x", d); (err == nil) != c.ok {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

func TestSharedBlockMarkdownLinksToTheSource(t *testing.T) {
	if got, want := ToMarkdown([]Block{{Type: "embed", Page: srcPage, Block: "b1"}}), "[Khối dùng chung](/a/"+srcPage+"#block=b1)\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestTypingNeverLoadsThePageToCheckSharedBlocks(t *testing.T) {
	read := func(string) ([]live.Record, error) {
		t.Error("the page was read")
		return nil, nil
	}
	ids, err := Binds(read, []live.Op{
		{Op: "patch", Coll: "blocks", ID: "b1", Fields: map[string]json.RawMessage{"runs": json.RawMessage(`[{"t":"x"}]`)}},
		{Op: "patch", Coll: "blocks", ID: "b2", Fields: map[string]json.RawMessage{"at": json.RawMessage(`"a3"`)}},
		{Op: "set", Coll: "blocks", ID: "b3", Data: json.RawMessage(`{"at":"a4","type":"paragraph"}`)},
		{Op: "delete", Coll: "blocks", ID: "b4"},
	})
	if err != nil || len(ids) != 0 {
		t.Fatalf("%v %v", ids, err)
	}
}

func TestDraftKeepsTheSharedBlock(t *testing.T) {
	rec := func(at string) live.Record {
		return live.Record{Coll: "blocks", ID: "x1", Data: json.RawMessage(`{"at":"` + at + `","type":"embed","page":"` + srcPage + `","block":"b1"}`)}
	}
	m, err := MergeDraft(nil, []live.Record{rec("a5")}, nil, nil)
	if err != nil || len(m.Ops) != 1 {
		t.Fatalf("%+v %v", m, err)
	}
	if b, _ := decodeBlock(m.Ops[0].Data); b.Block != "b1" {
		t.Fatalf("published %s", m.Ops[0].Data)
	}
}
