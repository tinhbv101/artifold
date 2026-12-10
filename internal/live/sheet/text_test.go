package sheet

import (
	"testing"

	"teampages/internal/live"
)

func TestText(t *testing.T) {
	recs := []live.Record{
		rec("meta", "sheet", `{"v":1,"tabs":["t1","t2"]}`),
		rec("tabs", "t1", `{"name":"Chi phí"}`),
		rec("tabs", "t2", `{"name":"Cũ","gone":1}`),
		rec("cols", "a", `{"tab":"t1","at":"a0"}`),
		rec("cols", "b", `{"tab":"t1","at":"a1"}`),
		rec("rows", "r2", `{"tab":"t1","at":"a1","a":{"in":"Thuê nhà"},"b":{"in":1500.5}}`),
		rec("rows", "r1", `{"tab":"t1","at":"a0","a":{"in":"Khoản"},"b":{"in":"=SUM(B2:B9)"}}`),
		rec("rows", "rg", `{"tab":"t1","at":"a2","gone":1,"a":{"in":"gone row"}}`),
		rec("rows", "r9", `{"tab":"t2","at":"a0","a":{"in":"old tab"}}`),
	}
	want := "Chi phí Khoản =SUM(B2:B9) Thuê nhà 1500.5"
	if got := Text(recs); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if Kind.Text == nil {
		t.Error("Kind.Text is not set")
	}
}
