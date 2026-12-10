package design

import (
	"os"
	"slices"
	"testing"

	"teampages/internal/live"
)

// The published sample must seed as written, not fall back to the blank default.
func TestSampleSeed(t *testing.T) {
	b, err := os.ReadFile("../../../docs/examples/runtime-design/design.json")
	if err != nil {
		t.Fatal(err)
	}
	ops, err := ParseSeed(b)
	if err != nil {
		t.Fatal(err)
	}
	recs := applyOps(t, ops)
	if err := Check(func(coll string) ([]live.Record, error) {
		var out []live.Record
		for _, r := range recs {
			if r.Coll == coll {
				out = append(out, r)
			}
		}
		return out, nil
	}, ops); err != nil {
		t.Fatalf("sample fails Check: %v", err)
	}
	d := Load(recs)
	var got []string
	for _, a := range d.Artboards() {
		got = append(got, a.Name+"/"+a.Kind)
	}
	want := []string{"Trang chủ/web", "Đăng ký/mobile", "Giới thiệu/slide", "Kế hoạch/slide"}
	if !slices.Equal(got, want) {
		t.Fatalf("artboards = %v, want %v", got, want)
	}
	if a, _ := d.ByID("a1"); !a.Start {
		t.Error("landing is not the start artboard")
	}
	if h, _ := d.HTML("a1"); len(Outline(h)) == 0 {
		t.Error("landing has no outline")
	}
}
