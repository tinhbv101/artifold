package live

import (
	"encoding/json"
	"testing"
	"time"
)

func TestGuestAuthorIsNotTheSystem(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	guest := Author{Name: "An", Guest: true}
	system := Author{}
	if guest.System() || !system.System() || (Author{ID: 5}).System() {
		t.Fatal("System() wrong")
	}
	old := map[string]json.RawMessage{"text": json.RawMessage(`"của khách khác"`), "uid": json.RawMessage(`0`), "by": json.RawMessage(`"Bình"`), "guest": json.RawMessage(`1`)}
	patch := map[string]json.RawMessage{"text": json.RawMessage(`"sửa"`), "uid": json.RawMessage(`0`), "by": json.RawMessage(`"Bình"`), "guest": json.RawMessage(`1`)}
	if _, err := StampComment(guest, old, patch, now); err == nil {
		t.Error("a guest edited an existing comment")
	}
	gone := map[string]json.RawMessage{"text": old["text"], "uid": old["uid"], "by": old["by"], "guest": old["guest"], "gone": json.RawMessage(`1`)}
	if _, err := StampComment(guest, old, gone, now); err == nil {
		t.Error("a guest hid an existing comment")
	}
	if _, err := StampComment(guest, old, nil, now); err == nil {
		t.Error("a guest hard-deleted a comment")
	}
	if _, err := StampComment(system, old, nil, now); err != nil {
		t.Errorf("system delete = %v", err)
	}
	out, err := StampComment(guest, nil, map[string]json.RawMessage{"text": json.RawMessage(`"chào"`)}, now)
	if err != nil || string(out["guest"]) != "1" || string(out["uid"]) != "0" || string(out["by"]) != `"An"` {
		t.Errorf("guest create = %s, %v", out, err)
	}
	if _, err := boardStamp(guest, Op{Op: "set", Coll: "votes", ID: "u0"}, nil, map[string]json.RawMessage{"round": json.RawMessage(`1`)}, now); err == nil {
		t.Error("a guest wrote a vote")
	}
}
