package pages

import (
	"context"
	"slices"
	"testing"
)

func TestOnlyEditorsReadTheSeedOfALivePage(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	marker := testMarkers["board"]
	e.svc.SetSeeds(map[string]string{marker: "board.json"})
	owner, viewer, editor := e.user(t, "o@example.com"), e.user(t, "v@example.com"), e.user(t, "e@example.com")
	files := func(index string) []File {
		return []File{{Path: "index.html", Data: []byte(index)}, {Path: "board.json", Data: []byte("{}")}, {Path: "sub/board.json", Data: []byte("{}")}}
	}
	for _, c := range []struct {
		name, index string
		viewerGets  int
	}{{"live", `<script src="` + marker + `"></script>`, 2}, {"plain", "<p>hi</p>", 3}} {
		p, err := e.svc.Create(ctx, owner, c.name, files(c.index))
		if err != nil {
			t.Fatal(err)
		}
		for email, role := range map[string]Role{"v@example.com": RoleView, "e@example.com": RoleEdit} {
			if err := e.svc.SetShare(ctx, owner, p.ID, email, role); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := e.svc.NewVersion(ctx, owner, p.ID, 1, files("<p>plain now</p>"), nil); err != nil {
			t.Fatal(err)
		}
		got, err := e.svc.ReadFiles(ctx, viewer, p.ID, 1)
		if err != nil || len(got) != c.viewerGets || c.viewerGets == 2 && slices.ContainsFunc(got, func(f File) bool { return f.Path == "board.json" }) {
			t.Errorf("%s: a viewer gets %d files, %v", c.name, len(got), err)
		}
		if got, err := e.svc.ReadFiles(ctx, editor, p.ID, 1); err != nil || len(got) != 3 {
			t.Errorf("%s: an editor gets %d files, %v", c.name, len(got), err)
		}
	}
}
