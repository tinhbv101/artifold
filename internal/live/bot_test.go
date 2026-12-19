package live

import (
	"context"
	"testing"
)

func TestEditAsBotStampsTheBotName(t *testing.T) {
	ctx := context.Background()
	e := newHTTPEnv(t)
	_, err := e.srv.EditAsBot(ctx, e.page.ID, Board.Name, "AI (Lan)", MaxOps, func(int64, []Record) ([]Op, error) {
		return []Op{set("comments", "c1", `{"x":1,"y":2,"text":"xin chào"}`)}, nil
	})
	must(t, err)
	c := boardRecord(t, e, "comments", "c1")
	if string(c["by"]) != `"AI (Lan)"` || string(c["uid"]) != "0" {
		t.Fatalf("comment = %v", c)
	}
}
