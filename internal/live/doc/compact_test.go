package doc

import (
	"encoding/json"
	"testing"

	"teampages/internal/live"
	"teampages/internal/live/sheet"
)

func TestRekeyLongBlockKeys(t *testing.T) {
	a, _ := sheet.KeyBetween("", "")
	hi, _ := sheet.KeyBetween(a, "")
	long := hi
	for i := 0; i < 5000 && !sheet.NeedsRekey(long); i++ {
		next, err := sheet.KeyBetween(a, long)
		if err != nil {
			t.Fatal(err)
		}
		long = next
	}
	if !sheet.NeedsRekey(long) {
		t.Fatalf("test key %q is not long", long)
	}
	short, _ := sheet.KeyBetween(hi, "")
	recs := []live.Record{
		rec("blocks", "b1", `{"at":"`+a+`","type":"paragraph"}`),
		rec("blocks", "b2", `{"at":"`+long+`","type":"paragraph"}`),
		rec("blocks", "b3", `{"at":"`+short+`","type":"heading","level":1}`),
		rec("comments", "c1", `{"block":"b2","text":"x","by":"An","uid":1,"at":1}`),
	}
	ops := rekeyOps(recs)
	if len(ops) == 0 {
		t.Fatal("no rekey for a long key")
	}
	after := map[string]string{}
	for _, r := range recs {
		if r.Coll == "blocks" {
			var d struct{ At string }
			_ = json.Unmarshal(r.Data, &d)
			after[r.ID] = d.At
		}
	}
	for _, o := range ops {
		if o.Op != "patch" || o.Coll != "blocks" || len(o.Fields) != 1 {
			t.Fatalf("unexpected op %+v", o)
		}
		var k string
		_ = json.Unmarshal(o.Fields["at"], &k)
		if !sheet.ValidKey(k) || sheet.NeedsRekey(k) {
			t.Fatalf("bad new key %q", k)
		}
		after[o.ID] = k
	}
	if !(after["b1"] < after["b2"] && after["b2"] < after["b3"]) {
		t.Errorf("order changed: %v", after)
	}
	if ops := rekeyOps(recs[:1]); len(ops) != 0 {
		t.Errorf("short keys rekeyed: %+v", ops)
	}
}
