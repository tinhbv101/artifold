package mcpserver

import (
	"context"
	"strings"
	"testing"
)

func TestMCP_ListFindsFilesAndComments(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	u, key := e.user(t, "a@example.com")
	_, strange := e.user(t, "b@example.com")
	cs, bs := e.session(t, key), e.session(t, strange)
	var p PublishOut
	mustCall(t, cs, "publish", PublishIn{Title: "Trang", Files: site("x")}, &p)
	at, err := e.pages.AddAttachment(ctx, u, p.ID, "so.csv", strings.NewReader("a"))
	if err != nil {
		t.Fatal(err)
	}
	f, _, err := e.pages.NextFile(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.pages.StoreFileText(ctx, f, "ngựa zebra"); err != nil {
		t.Fatal(err)
	}
	var out ListOut
	mustCall(t, cs, "list", ListIn{Query: "zebra"}, &out)
	if len(out.Pages) != 0 || len(out.Matches) != 1 || out.Matches[0].Kind != "file" || out.Matches[0].AttachmentID != at.ID || out.Matches[0].File != "so.csv" ||
		out.Matches[0].Snippet != "ngựa zebra" || !strings.HasPrefix(out.Matches[0].URL, "http") {
		t.Errorf("list = %+v", out)
	}
	for _, in := range []ListIn{{}, {Query: "zebra", Trash: true}} {
		out = ListOut{}
		mustCall(t, cs, "list", in, &out)
		if out.Matches != nil {
			t.Errorf("%+v = %+v", in, out.Matches)
		}
	}
	out = ListOut{}
	mustCall(t, bs, "list", ListIn{Query: "zebra"}, &out)
	if out.Matches != nil {
		t.Errorf("a stranger gets %+v", out.Matches)
	}
}
