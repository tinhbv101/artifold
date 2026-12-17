package mcpserver

import (
	"errors"
	"testing"

	"teampages/internal/pages"
)

func TestToolErrReportsInternalErrors(t *testing.T) {
	var got []string
	prev := OnInternalError
	OnInternalError = func(tool string) { got = append(got, tool) }
	t.Cleanup(func() { OnInternalError = prev })

	toolErr("publish", errors.New("open /var/lib/x: token abc"))
	toolErr("read", pages.ErrNotFound)
	toolErr("rename", pages.ErrInvalid)
	if len(got) != 1 || got[0] != "publish" {
		t.Fatalf("reported = %v", got)
	}
}
