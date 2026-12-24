package tasks

import (
	"encoding/json"
	"strings"
	"testing"

	"teampages/internal/live"
)

func TestValidateEstimate(t *testing.T) {
	for raw, ok := range map[string]bool{
		"0.25": true, "1": true, "7.75": true, "1000": true,
		"0": false, "0.2": false, "0.3": false, "-1": false, "1000.25": false, `"8"`: false, "null": false, "[8]": false, "1e999": false,
	} {
		err := Validate("cards", "k1", obj(t, `{"column":"c1","at":"a0","title":"A","estimate":`+raw+`}`))
		if (err == nil) != ok {
			t.Errorf("estimate %s: err = %v, want ok %v", raw, err, ok)
		}
	}
}

func TestEstimateMovesToTheNextOccurrence(t *testing.T) {
	recs := []live.Record{
		rec("columns", "todo", `{"at":"a0","title":"Cần làm"}`),
		rec("columns", "done", `{"at":"a1","title":"Xong"}`),
		rec("cards", "k", `{"column":"done","at":"a0","title":"A","due":"2026-12-01","estimate":2.5,"recur":{"every":"weekly","interval":1}}`),
	}
	ops, err := RecurOps(recs, func() string { return "n1" }, "2026-12-01", func(int64) bool { return true })
	if err != nil || len(ops) != 2 {
		t.Fatalf("ops = %v %v", ops, err)
	}
	var next Card
	if err := json.Unmarshal(ops[0].Data, &next); err != nil || next.Estimate != 2.5 || next.Due != "2026-12-08" {
		t.Fatalf("next = %+v %v", next, err)
	}
}

func TestSeedKeepsTheEstimate(t *testing.T) {
	ops, err := ParseSeed([]byte(`{"columns":[{"title":"A"}],"cards":[{"column":0,"title":"X","estimate":1.5},{"column":0,"title":"Y"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := string(ops[1].Data); !strings.Contains(got, `"estimate":1.5`) {
		t.Errorf("first card = %s", got)
	}
	if got := string(ops[2].Data); strings.Contains(got, "estimate") {
		t.Errorf("second card = %s", got)
	}
}
