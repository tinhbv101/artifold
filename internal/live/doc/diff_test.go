package doc

import (
	"encoding/json"
	"reflect"
	"testing"

	"teampages/internal/diff"
	"teampages/internal/live"
)

func blk(id, data string) live.Record {
	return live.Record{Coll: "blocks", ID: id, Data: json.RawMessage(data)}
}

func TestDiffBlocks(t *testing.T) {
	before := []live.Record{
		blk("h", `{"at":"a","type":"heading","level":1,"runs":[{"t":"Báo cáo"}]}`),
		blk("p1", `{"at":"b","type":"paragraph","runs":[{"t":"Tiếng Việt có dấu"}]}`),
		blk("gone", `{"at":"c","type":"bullet","runs":[{"t":"Mục cũ"}]}`),
		blk("mv", `{"at":"d","type":"paragraph","runs":[{"t":"Đoạn di chuyển"}]}`),
		blk("same", `{"at":"e","type":"paragraph","runs":[{"t":"Giữ nguyên"}]}`),
		blk("img", `{"at":"f","type":"image","src":"data:image/png;base64,AAAA","alt":"Ảnh"}`),
		{Coll: "comments", ID: "c1", Data: json.RawMessage(`{"block":"p1","text":"bí mật"}`)},
	}
	after := []live.Record{
		blk("mv", `{"at":"0","type":"paragraph","runs":[{"t":"Đoạn di chuyển"}]}`),
		blk("h", `{"at":"a","type":"heading","level":1,"runs":[{"t":"Báo cáo"}]}`),
		blk("p1", `{"at":"b","type":"paragraph","runs":[{"t":"Tiếng Việt không dấu"}]}`),
		blk("new", `{"at":"bb","type":"check","checked":1,"runs":[{"t":"Xong"}]}`),
		blk("same", `{"at":"e","type":"paragraph","runs":[{"t":"Giữ nguyên"}]}`),
		blk("img", `{"at":"f","type":"image","src":"data:image/png;base64,BBBB","alt":"Ảnh"}`),
	}
	got := Diff(before, after)
	want := []BlockChange{
		{ID: "mv", Status: "moved", Type: "paragraph", Text: "Đoạn di chuyển"},
		{ID: "p1", Status: "changed", Type: "paragraph", Spans: []diff.Span{{Op: "=", Text: "Tiếng Việt "}, {Op: "-", Text: "có"}, {Op: "+", Text: "không"}, {Op: "=", Text: " dấu"}}},
		{ID: "gone", Status: "removed", Type: "bullet", Text: "- Mục cũ"},
		{ID: "new", Status: "added", Type: "check", Text: "- [x] Xong"},
		{ID: "img", Status: "changed", Type: "image", Spans: []diff.Span{{Op: "=", Text: "![Ảnh](ảnh nhúng)"}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

func TestDiffBlocksMovedAndEdited(t *testing.T) {
	got := Diff(
		[]live.Record{blk("a", `{"at":"a","type":"paragraph","runs":[{"t":"một"}]}`), blk("b", `{"at":"b","type":"paragraph","runs":[{"t":"hai"}]}`)},
		[]live.Record{blk("b", `{"at":"0","type":"paragraph","runs":[{"t":"hai"}]}`), blk("a", `{"at":"a","type":"paragraph","runs":[{"t":"một nữa"}]}`)},
	)
	want := []BlockChange{{ID: "a", Status: "moved", Type: "paragraph", Spans: []diff.Span{{Op: "=", Text: "một"}, {Op: "+", Text: " nữa"}}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
}
