package mcpserver

import (
	"strings"
	"testing"

	"teampages/internal/apikey"
)

func TestACopyNeedsAKeyThatWrites(t *testing.T) {
	e := newEnv(t)
	_, full := e.user(t, "a@example.com")
	var page PublishOut
	mustCall(t, e.session(t, full), "publish", PublishIn{Title: "x", Files: site("<p>x</p>")}, &page)
	read := e.session(t, e.scopedKey(t, "a@example.com", apikey.ScopeRead))
	if msg := call(t, read, "copy", CopyIn{ID: page.ID}, nil); !strings.Contains(msg, "read-only") {
		t.Errorf("a read-only key copies: %q", msg)
	}
}
