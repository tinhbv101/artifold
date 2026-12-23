package web

import (
	"testing"
	"time"

	"teampages/internal/pages"
)

func TestAgo(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		d    time.Duration
		want string
	}{
		{-5 * time.Second, "just now"}, // clock skew
		{30 * time.Second, "just now"},
		{59*time.Second + 999*time.Millisecond, "just now"},
		{time.Minute, "1m ago"},
		{22 * time.Minute, "22m ago"},
		{59 * time.Minute, "59m ago"},
		{time.Hour, "1h ago"},
		{23*time.Hour + 59*time.Minute, "23h ago"},
		{24 * time.Hour, "1d ago"},
		{6 * 24 * time.Hour, "6d ago"},
		{7 * 24 * time.Hour, "Nov 30"},
		{400 * 24 * time.Hour, "Nov 2, 2025"},
	}
	for _, tt := range tests {
		if got := ago("en", now, now.Add(-tt.d)); got != tt.want {
			t.Errorf("ago(-%v) = %q, want %q", tt.d, got, tt.want)
		}
	}
}

func TestAgoInVietnamese(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	for d, want := range map[time.Duration]string{0: "vừa xong", 5 * time.Minute: "5 phút trước", 3 * time.Hour: "3 giờ trước",
		48 * time.Hour: "2 ngày trước", 7 * 24 * time.Hour: "30/11", 400 * 24 * time.Hour: "02/11/2025"} {
		if got := ago("vi", now, now.Add(-d)); got != want {
			t.Errorf("ago(-%v) = %q, want %q", d, got, want)
		}
	}
}

func TestSize(t *testing.T) {
	for n, want := range map[int64]string{0: "0 B", 1023: "1023 B", 1536: "1.5 KB", 5 << 20: "5.0 MB", 19 << 30: "19.0 GB"} {
		if got := pages.HumanBytes(n); got != want {
			t.Errorf("HumanBytes(%d) = %q, want %q", n, got, want)
		}
	}
}
