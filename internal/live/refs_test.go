package live

import (
	"encoding/json"
	"reflect"
	"testing"
)

const (
	pageA = "0a1b2c3d-0000-4000-8000-00000000000a"
	pageB = "0a1b2c3d-0000-4000-8000-00000000000b"
	pageC = "0a1b2c3d-0000-4000-8000-00000000000c"
	pageD = "0a1b2c3d-0000-4000-8000-00000000000d"
)

func TestRecordRefsBoard(t *testing.T) {
	recs := []Record{
		{Coll: "elements", ID: "e1", Data: json.RawMessage(`{"type":"text","x":0,"y":0,"text":"Kế hoạch","link":"https://app.example.test/a/` + pageA + `"}`)},
		{Coll: "elements", ID: "e2", Data: json.RawMessage(`{"type":"embed","x":0,"y":0,"w":400,"h":300,"page":"` + pageB + `"}`)},
		{Coll: "comments", ID: "c1", Data: json.RawMessage(`{"el":"e1","text":"xem /a/` + pageC + `"}`)},
		{Coll: "elements", ID: "gone", Deleted: true, Data: json.RawMessage(`{"link":"/a/` + pageD + `"}`)},
	}
	if got, want := RecordRefs(recs), []string{pageA, pageB, pageC}; !reflect.DeepEqual(got, want) {
		t.Fatalf("RecordRefs = %v, want %v", got, want)
	}
}

func TestRecordRefsDoc(t *testing.T) {
	recs := []Record{
		{Coll: "blocks", ID: "b1", Data: json.RawMessage(`{"at":"a0","type":"paragraph","runs":[{"t":"Xem "},{"t":"Trang A","a":"https://app.example.test/a/` + pageA + `"}]}`)},
		{Coll: "blocks", ID: "b2", Data: json.RawMessage(`{"at":"a1","type":"embed","page":"` + pageB + `","chart":"ch1"}`)},
	}
	if got, want := RecordRefs(recs), []string{pageA, pageB}; !reflect.DeepEqual(got, want) {
		t.Fatalf("RecordRefs = %v, want %v", got, want)
	}
}

func TestBoardValidatorEmbedAndLink(t *testing.T) {
	ok := []string{
		`{"type":"embed","x":0,"y":0,"w":400,"h":300,"page":"` + pageA + `"}`,
		`{"type":"text","x":0,"y":0,"text":"A","link":"https://app.example.test/a/` + pageA + `"}`,
		`{"type":"shape","x":0,"y":0,"link":"http://app.example.test/a/` + pageA + `"}`,
	}
	bad := []string{
		`{"type":"embed","x":0,"y":0,"w":400,"h":300}`,
		`{"type":"embed","x":0,"y":0,"w":400,"h":300,"page":"../x"}`,
		`{"type":"embed","x":0,"y":0,"w":10,"h":300,"page":"` + pageA + `"}`,
		`{"type":"embed","x":0,"y":0,"w":400,"h":99999,"page":"` + pageA + `"}`,
		`{"type":"embed","x":0,"y":0,"page":"` + pageA + `"}`,
		`{"type":"text","x":0,"y":0,"link":"javascript:alert(1)"}`,
		`{"type":"text","x":0,"y":0,"link":42}`,
	}
	for _, s := range ok {
		if err := BoardValidator("elements", "e1", fields(t, s)); err != nil {
			t.Errorf("%s: %v", s, err)
		}
	}
	for _, s := range bad {
		if err := BoardValidator("elements", "e1", fields(t, s)); err == nil {
			t.Errorf("%s: accepted", s)
		}
	}
}

func fields(t *testing.T, s string) map[string]json.RawMessage {
	t.Helper()
	var d map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &d); err != nil {
		t.Fatal(err)
	}
	return d
}
