package push

import (
	"testing"

	"teampages/internal/notify"
)

func TestTextOfAnAccessRequest(t *testing.T) {
	n := notify.Note{Kind: notify.KindAccessRequest, Ref: "x3"}
	for lang, want := range map[string]string{"vi": "An xin quyền xem trang của bạn", "en": "An asks to view your page"} {
		if title, got := Text(lang, n, "Kế hoạch", "An"); title != "Kế hoạch" || got != want {
			t.Errorf("%s = %q", lang, got)
		}
	}
}
