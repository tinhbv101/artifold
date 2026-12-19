package export

import (
	"context"
	"strings"
	"testing"
	"time"

	"teampages/internal/thumbs"
)

func TestTaskBoardExports(t *testing.T) {
	if got := strings.Join(Formats("tasks"), ","); got != "pdf,png" {
		t.Fatalf("Formats(tasks) = %q", got)
	}
	for format, want := range map[string]thumbs.Shot{
		"pdf": {PDF: true, Timeout: 30 * time.Second, MaxBytes: 50 << 20},
		"png": {W: 1600, H: 1000, Scale: 2, Timeout: 30 * time.Second, MaxBytes: 40 << 20},
	} {
		f := newFixture(t, "tasks")
		if _, err := f.svc.Export(context.Background(), 1, "p1", format, ""); err != nil {
			t.Fatalf("%s: %v", format, err)
		}
		if c := f.cap.last(t); c.shot != want {
			t.Errorf("%s shot = %+v", format, c.shot)
		}
	}
}
