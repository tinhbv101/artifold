package api

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"teampages/internal/live"
	"teampages/internal/pages"
)

func TestLiveHistoryRoutes(t *testing.T) {
	var srv *live.Server
	e := newEnvWith(t, &fakeCapture{}, func(d *Deps) { srv = d.Live })
	alice, bob, eve := e.signIn("alice@example.test"), e.signIn("bob@example.test"), e.signIn("eve@example.test")
	board := alice.createWith("Sơ đồ", `<script src="_rt/whiteboard@1.js"></script>`)
	ctx := context.Background()
	owner, err := e.store.UserByID(ctx, alice.id)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ps.SetShare(ctx, owner, board.ID, "bob@example.test", pages.RoleView); err != nil {
		t.Fatal(err)
	}
	el := func(id string) live.Op {
		return live.Op{Op: "set", Coll: "elements", ID: id, Data: []byte(`{"type":"text","x":0,"y":0,"text":"` + id + `"}`)}
	}
	if _, err := srv.Write(ctx, alice.id, board.ID, []live.Op{el("keep")}); err != nil {
		t.Fatal(err)
	}
	var many []live.Op
	for i := range live.BigBatch + 1 {
		many = append(many, el(fmt.Sprintf("n%d", i)))
	}
	if _, err := srv.Write(ctx, alice.id, board.ID, many); err != nil {
		t.Fatal(err)
	}

	base := "/api/v1/pages/" + board.ID + "/history"
	type listBody struct {
		Snapshots []live.Snapshot `json:"snapshots"`
	}
	got := decode[listBody](t, bob.do(http.MethodGet, base, nil), http.StatusOK)
	if len(got.Snapshots) != 1 || got.Snapshots[0].Reason != "batch" || got.Snapshots[0].Records != 1 {
		t.Fatalf("history = %+v", got)
	}
	decode[map[string]any](t, eve.do(http.MethodGet, base, nil), http.StatusNotFound)
	restore := fmt.Sprintf("%s/%d/restore", base, got.Snapshots[0].ID)
	decode[map[string]any](t, bob.do(http.MethodPost, restore, nil), http.StatusForbidden)
	res := decode[struct {
		Seq int64 `json:"seq"`
	}](t, alice.do(http.MethodPost, restore, nil), http.StatusOK)
	if res.Seq != 3 {
		t.Fatalf("seq = %d", res.Seq)
	}
	plain := alice.createPage("Báo cáo")
	decode[map[string]any](t, alice.do(http.MethodGet, "/api/v1/pages/"+plain.ID+"/history", nil), http.StatusNotFound)
}
