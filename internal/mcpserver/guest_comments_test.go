package mcpserver

import (
	"context"
	"path"
	"strings"
	"testing"
)

func TestMCP_DeletesTheCommentThatWasMeant(t *testing.T) {
	e := newEnv(t)
	_, key := e.user(t, "a@example.com")
	cs := e.session(t, key)
	var pub PublishOut
	mustCall(t, cs, "publish", PublishIn{Title: "T", Files: site("x")}, &pub)
	on := true
	var link PublicLinkOut
	mustCall(t, cs, "public_link", PublicLinkIn{ID: pub.ID, Enabled: true, GuestComments: &on}, &link)
	guest, err := e.pages.AddGuestComment(context.Background(), path.Base(link.PublicURL), "Khách", "lời của khách")
	if err != nil {
		t.Fatal(err)
	}
	var own CommentOut
	mustCall(t, cs, "comment", CommentIn{ID: pub.ID, Body: "lời của tôi"}, &own)
	if own.ID != guest.ID || own.Guest {
		t.Fatalf("the two ids must be the same for this test: %d %+v", guest.ID, own)
	}
	left := func() string {
		var out CommentsOut
		mustCall(t, cs, "comments", IDIn{ID: pub.ID}, &out)
		var s []string
		for _, c := range out.Comments {
			mark := "m:"
			if c.Guest {
				mark = "g:"
			}
			s = append(s, mark+c.Body)
		}
		return strings.Join(s, " ")
	}
	if msg := call(t, cs, "delete_comment", DeleteCommentIn{ID: pub.ID, CommentID: own.ID}, nil); !strings.Contains(msg, "guest") || left() != "g:lời của khách m:lời của tôi" && left() != "m:lời của tôi g:lời của khách" {
		t.Fatalf("an unclear id = %q, left %s", msg, left())
	}
	mustCall(t, cs, "delete_comment", DeleteCommentIn{ID: pub.ID, CommentID: own.ID, Guest: &on}, nil)
	if got := left(); got != "m:lời của tôi" {
		t.Errorf("after the guest's: %s", got)
	}
	mustCall(t, cs, "delete_comment", DeleteCommentIn{ID: pub.ID, CommentID: own.ID}, nil)
	if got := left(); got != "" {
		t.Errorf("after both: %s", got)
	}
}
