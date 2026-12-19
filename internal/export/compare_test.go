package export

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"teampages/internal/pages"
	"teampages/internal/thumbs"
)

func signV(v int) string { return fmt.Sprintf("http://content.example.test/t/v%d/index.html", v) }

func TestCompareVersions(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, "")
	f.cap.out = encodePNG(t, rows(10, 6, 0))
	res, err := f.svc.CompareVersions(ctx, 1, "p1", 1, 3, signV)
	if err != nil {
		t.Fatal(err)
	}
	img := decodePNG(t, res.Data)
	if b := img.Bounds(); b.Dx() != 10+10+compareGap || b.Dy() != 6 || res.MIME != "image/png" {
		t.Fatalf("bounds %v mime %q", b, res.MIME)
	}
	want := thumbs.Shot{W: 1280, H: 800, Scale: 1, Timeout: 30 * time.Second, MaxBytes: 40 << 20}
	if len(f.cap.calls) != 2 || f.cap.calls[0].url != signV(1) || f.cap.calls[1].url != signV(3) || f.cap.calls[0].shot != want {
		t.Fatalf("calls %+v", f.cap.calls)
	}
}

func TestCompareVersionsRefuses(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		kind string
		a, b int
		want error
	}{
		{"doc", 1, 2, ErrUnsupported},
		{"", 0, 2, pages.ErrNotFound},
		{"", 1, 4, pages.ErrNotFound},
	} {
		f := newFixture(t, tc.kind)
		if _, err := f.svc.CompareVersions(ctx, 1, "p1", tc.a, tc.b, signV); !errors.Is(err, tc.want) {
			t.Errorf("%+v: %v", tc, err)
		}
		if f.cap.count() != 0 {
			t.Errorf("%+v: captured", tc)
		}
	}
	if _, err := New(nil, Deps{}).CompareVersions(ctx, 1, "p1", 1, 2, signV); !errors.Is(err, ErrOff) {
		t.Errorf("off: %v", err)
	}
}
