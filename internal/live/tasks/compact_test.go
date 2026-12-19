package tasks

import (
	"encoding/json"
	"testing"

	"teampages/internal/live"
	"teampages/internal/live/sheet"
)

func longKey(t *testing.T) (string, string) {
	t.Helper()
	a, _ := sheet.KeyBetween("", "")
	long, _ := sheet.KeyBetween(a, "")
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
	return a, long
}

func TestRekeyKeepsOrderPerColumn(t *testing.T) {
	a, long := longKey(t)
	recs := []live.Record{
		rec("columns", "c1", `{"at":"`+a+`","title":"A"}`),
		rec("columns", "c2", `{"at":"`+long+`","title":"B"}`),
		rec("cards", "k1", `{"column":"c1","at":"`+a+`","title":"1"}`),
		rec("cards", "k2", `{"column":"c1","at":"`+long+`","title":"2"}`),
		rec("cards", "k3", `{"column":"c2","at":"`+a+`","title":"3"}`),
	}
	ops := rekeyOps(recs)
	if len(ops) == 0 {
		t.Fatal("no rekey for long keys")
	}
	got := applyPatches(recs, ops)
	b := Load(got)
	cols := b.Columns()
	if cols[0].ID != "c1" || cols[1].ID != "c2" || sheet.NeedsRekey(cols[1].At) {
		t.Errorf("columns = %+v", cols)
	}
	cards := b.Cards("c1")
	if cards[0].ID != "k1" || cards[1].ID != "k2" || sheet.NeedsRekey(cards[1].At) {
		t.Errorf("cards = %+v", cards)
	}
	if again := rekeyOps(got); len(again) != 0 {
		t.Errorf("second pass = %v", again)
	}
	for _, o := range ops {
		if o.Op != "patch" || len(o.Fields) != 1 || o.Fields["at"] == nil {
			t.Errorf("op %+v is not an at patch", o)
		}
	}
}

func applyPatches(recs []live.Record, ops []live.Op) []live.Record {
	out := make([]live.Record, len(recs))
	copy(out, recs)
	for _, o := range ops {
		for i, r := range out {
			if r.Coll == o.Coll && r.ID == o.ID {
				m := map[string]any{}
				_ = json.Unmarshal(r.Data, &m)
				var at string
				_ = json.Unmarshal(o.Fields["at"], &at)
				m["at"] = at
				out[i].Data, _ = json.Marshal(m)
			}
		}
	}
	return out
}
