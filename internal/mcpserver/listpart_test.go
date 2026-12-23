package mcpserver

import (
	"context"
	"fmt"
	"slices"
	"testing"
)

func TestMCP_ListInParts(t *testing.T) {
	e := newEnv(t)
	u, key := e.user(t, "a@example.com")
	cs := e.session(t, key)
	var made []string
	for i := range 5 {
		var p PublishOut
		mustCall(t, cs, "publish", PublishIn{Title: fmt.Sprint("Trang ", i), Files: site("x")}, &p)
		made = append(made, p.ID)
	}
	if err := e.pages.Pin(context.Background(), u, made[2], true); err != nil {
		t.Fatal(err)
	}
	idsOf := func(l ListOut) (out []string) {
		for _, p := range l.Pages {
			out = append(out, p.ID)
		}
		return out
	}
	var whole ListOut
	mustCall(t, cs, "list", ListIn{}, &whole)
	if len(whole.Pages) != 5 || whole.NextCursor != "" {
		t.Fatalf("whole list = %+v", whole)
	}
	var got []string
	in := ListIn{Limit: 2}
	for {
		var part ListOut
		mustCall(t, cs, "list", in, &part)
		got = append(got, idsOf(part)...)
		if part.NextCursor == "" {
			break
		}
		in.Cursor = part.NextCursor
	}
	if !slices.Equal(got, idsOf(whole)) {
		t.Errorf("parts = %v, want %v", got, idsOf(whole))
	}
	if msg := call(t, cs, "list", ListIn{Limit: -1}, nil); msg == "" {
		t.Error("limit -1 is accepted")
	}
}
