package sheet

import (
	"bytes"
	"encoding/json"
	"math/rand"
	"os"
	"slices"
	"strings"
	"testing"
)

// The browser port (sheet@1.js) must reproduce these keys byte for byte; sheet_test.mjs reads the same file.
const vectorsFile = "../../runtimes/testdata/fractional_vectors.json"

type keyVectors struct {
	Between []betweenVec `json:"between"`
	N       []nVec       `json:"n"`
	Rekey   [][]string   `json:"rekey"`
	Valid   []validVec   `json:"valid"`
}

type betweenVec struct {
	A   string `json:"a"`
	B   string `json:"b"`
	Out string `json:"out,omitempty"`
	Err bool   `json:"err,omitempty"`
}

type nVec struct {
	A   string   `json:"a"`
	B   string   `json:"b"`
	N   int      `json:"n"`
	Out []string `json:"out,omitempty"`
	Err bool     `json:"err,omitempty"`
}

type validVec struct {
	K  string `json:"k"`
	OK bool   `json:"ok"`
}

func buildVectors() keyVectors {
	var v keyVectors
	between := func(a, b string) {
		k, err := KeyBetween(a, b)
		v.Between = append(v.Between, betweenVec{a, b, k, err != nil})
	}
	// Random inserts at random spots, then at one spot in both directions, so keys grow long.
	r := rand.New(rand.NewSource(7))
	keys := []string{}
	for i := 0; i < 300; i++ {
		p := r.Intn(len(keys) + 1)
		if i >= 200 {
			p = min(len(keys), 3)
		}
		a, b := "", ""
		if p > 0 {
			a = keys[p-1]
		}
		if p < len(keys) {
			b = keys[p]
		}
		between(a, b)
		keys = slices.Insert(keys, p, v.Between[len(v.Between)-1].Out)
	}
	edge := []string{"a0", "a1", "az", "Zz", "b01", "Yzz", "zzzzzzzzzzzzzzzzzzzzzzzzzzz", "A00000000000000000000000001",
		"a0V", "a0z", "a0zzzz", "a1V", "A0000000000000000000000000z"}
	for _, a := range append([]string{""}, edge...) {
		for _, b := range append([]string{""}, edge...) {
			between(a, b)
		}
	}
	// Malformed keys and a >= b.
	for _, p := range [][2]string{{"a", ""}, {"a00", ""}, {"", "a10"}, {"!", ""}, {"a1", "a0"}, {"a1", "a1"}, {"a0 ", ""}} {
		between(p[0], p[1])
	}
	for _, p := range [][2]string{{"", ""}, {"a0", ""}, {"", "a0"}, {"a0", "a1"}, {"a0", "a0V"}, {"Zz", "a0"}, {"a1", "a0"}} {
		for _, n := range []int{0, 1, 2, 3, 5, 10, 33} {
			out, err := NKeysBetween(p[0], p[1], n)
			v.N = append(v.N, nVec{p[0], p[1], n, out, err != nil})
		}
	}
	for _, n := range []int{0, 1, 2, 7, 64, 300} {
		v.Rekey = append(v.Rekey, Rekey(n))
	}
	for _, k := range append(edge, "", "a", "a00", "a10", "A00000000000000000000000000", "A000000000000000000000000000",
		"b0", "b001", "0", "a0!", strings.Repeat("a0"+strings.Repeat("V", 1022), 1), "a0"+strings.Repeat("V", 1023)) {
		v.Valid = append(v.Valid, validVec{k, ValidKey(k)})
	}
	return v
}

// TestFractionalVectors pins the shared vectors; UPDATE_VECTORS=1 rewrites the file.
func TestFractionalVectors(t *testing.T) {
	b, err := json.Marshal(buildVectors())
	if err != nil {
		t.Fatal(err)
	}
	b = append(bytes.ReplaceAll(b, []byte(`},{`), []byte("},\n{")), '\n')
	if os.Getenv("UPDATE_VECTORS") == "1" {
		if err := os.WriteFile(vectorsFile, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	old, err := os.ReadFile(vectorsFile)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(old, b) {
		t.Fatalf("%s is stale or Go keys changed; rerun with UPDATE_VECTORS=1 and check sheet_test.mjs", vectorsFile)
	}
}
