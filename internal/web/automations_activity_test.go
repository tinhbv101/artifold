package web

import (
	"testing"

	"teampages/internal/notify"
)

func TestAutomationActivityLink(t *testing.T) {
	cases := map[string]string{"pQuy tắc đã tạm dừng": "/automations", "aĐơn mới": "/a/p1"}
	for ref, want := range cases {
		n := notify.Item{Note: notify.Note{PageID: "p1", Kind: notify.KindAutomation, Ref: ref}}
		if got := activityHref(n); got != want {
			t.Errorf("%s href = %q, want %q", ref, got, want)
		}
	}
}
