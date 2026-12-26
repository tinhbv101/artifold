package design

import (
	"context"
	"strings"
	"testing"
)

func TestRestoreDesignKeepsCommentsAndRetiresArtboards(t *testing.T) {
	ctx := context.Background()
	e := newDesignEnv(t)
	_, d, _ := e.load(t)
	first := d.Artboards()[0].ID
	if err := e.write(t, set("comments", "c1", `{"board":"`+first+`","x":0,"y":0,"text":"Trước"}`)); err != nil {
		t.Fatal(err)
	}
	if err := e.write(t,
		set("artboards", "b2", `{"name":"Hai","kind":"web","x":2000,"y":0,"w":10,"h":10}`),
		set("html", "b2", `{"html":"<p>2</p>"}`),
		patch("meta", "design", `{"order":["`+first+`","b2"]}`),
		set("comments", "c2", `{"board":"`+first+`","x":0,"y":0,"text":"Sau"}`),
	); err != nil {
		t.Fatal(err)
	}
	snaps, err := e.srv.History(ctx, e.owner.ID, e.page)
	if err != nil || len(snaps) != 1 {
		t.Fatalf("history = %+v, %v", snaps, err)
	}
	if _, err := e.srv.Restore(ctx, e.owner.ID, e.page, snaps[0].ID); err != nil {
		t.Fatalf("restore: %v", err)
	}
	_, d, rs := e.load(t)
	if got := d.Artboards(); len(got) != 1 || got[0].ID != first {
		t.Fatalf("artboards = %+v", got)
	}
	var b2, comments []string
	for _, r := range rs {
		switch {
		case r.Coll == "artboards" && r.ID == "b2":
			b2 = append(b2, string(r.Data))
		case r.Coll == "comments":
			comments = append(comments, r.ID)
		}
	}
	if len(b2) != 1 || !strings.Contains(b2[0], `"gone":1`) {
		t.Fatalf("b2 = %v, want marked gone", b2)
	}
	if len(comments) != 2 {
		t.Fatalf("comments = %v, want both kept", comments)
	}
}
