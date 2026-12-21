package notify

import (
	"reflect"
	"testing"

	"teampages/internal/auth"
)

func TestMentionsEdgeCases(t *testing.T) {
	viewers := []auth.User{
		{ID: 1, Email: "tinh@example.com"},
		{ID: 2, Email: "an@example.com"},
		{ID: 3, Email: "an@example.org"},
		{ID: 4, Email: "bo@example.com"},
	}
	got := Mentions("@tinh và @Bo, @an, @an@example.org, email a@tinh", viewers)
	if want := []int64{1, 4, 3}; !reflect.DeepEqual(got, want) {
		t.Errorf("Mentions = %v, want %v", got, want)
	}
	if got := Mentions("@nobody", viewers); len(got) != 0 {
		t.Errorf("Mentions(@nobody) = %v, want empty", got)
	}
	if got := Mentions("@tinh. @TINH again (@bo@example.com)", viewers); !reflect.DeepEqual(got, []int64{1, 4}) {
		t.Errorf("dedupe/trailing dot = %v", got)
	}
	for _, text := range []string{"@tinh,@bo", "(@tinh/@bo)", "@tinh;@bo"} {
		if got := Mentions(text, viewers); !reflect.DeepEqual(got, []int64{1, 4}) {
			t.Errorf("Mentions(%q) = %v, want [1 4]", text, got)
		}
	}
}

func TestMentionsOpaqueIDToken(t *testing.T) {
	viewers := []auth.User{{ID: 12, Email: "an@example.com"}, {ID: 7, Email: "~12@example.com"}}
	if got := Mentions("chào @~12, xem nhé", viewers); !reflect.DeepEqual(got, []int64{12}) {
		t.Errorf("Mentions(@~12) = %v, want [12]", got)
	}
	if got := Mentions("@~99", viewers); len(got) != 0 {
		t.Errorf("unknown id = %v", got)
	}
	if got := GuestToken(auth.User{ID: 12}); got != "@~12" {
		t.Errorf("GuestToken = %q", got)
	}
}
