package live

import (
	"context"
	"testing"
)

func TestUpdateCarriesSourceToOnCommit(t *testing.T) {
	e := newHTTPEnv(t)
	var sources []string
	e.srv.OnCommit(func(_, _ string, a Author, _ Result) { sources = append(sources, a.Source) })
	write := func(ctx context.Context, id string) {
		t.Helper()
		_, err := e.srv.Update(ctx, e.owner.ID, e.page.ID, "board", 1, func(int64, []Record) ([]Op, error) {
			return []Op{set("elements", id, `{"type":"text","x":0,"y":0,"text":"hi"}`)}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	write(context.Background(), "e1")
	write(WithSource(context.Background(), SourceAutomation), "e2")
	if len(sources) != 2 || sources[0] != "" || sources[1] != SourceAutomation {
		t.Fatalf("sources = %q", sources)
	}
}
