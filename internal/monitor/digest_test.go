package monitor

import (
	"errors"
	"testing"
)

func TestDigestCounterListedFromStart(t *testing.T) {
	m := New(Options{Now: newClock().now})
	if _, ok := m.Snapshot().Counters[KindDigest]; !ok {
		t.Fatal("digest counter missing before the first send")
	}
	m.Record(KindDigest, errors.New("relay down"))
	if c := m.Snapshot().Counters[KindDigest]; c.Failed != 1 || c.LastErr != "thất bại" {
		t.Fatalf("counter = %+v", c)
	}
}
