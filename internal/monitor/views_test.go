package monitor

import "testing"

func TestViewDropsCounted(t *testing.T) {
	m := New(Options{Now: newClock().now})
	m.Record(KindViews, nil)
	m.Record(KindViews, ErrDropped)
	m.Record(KindViews, ErrDropped)
	c := m.Snapshot().Counters[KindViews]
	if c.OK != 1 || c.Failed != 2 || c.LastErr != ErrDropped.Error() {
		t.Fatalf("counter = %+v", c)
	}
}
