package live

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"teampages/internal/pages"
)

func TestDiffRecords(t *testing.T) {
	rec := func(coll, id, data string) Record { return Record{Coll: coll, ID: id, Data: json.RawMessage(data)} }
	before := []Record{
		rec("elements", "same", `{"type":"rect","x":1}`),
		rec("elements", "moved", `{"type":"text","text":"Xin chào","x":1,"y":2}`),
		rec("elements", "removed", `{"type":"sticky","text":"Cũ"}`),
		rec("artboards", "a1", `{"name":"Trang chủ","w":10}`),
		rec("artboards", "a2", `{"name":"Đã xoá","gone":1}`),
		rec("cards", "c1", `{"title":"Việc 1","col":"todo"}`),
		{Coll: "elements", ID: "tomb", Deleted: true},
	}
	after := []Record{
		rec("elements", "same", `{"x":1,"type":"rect"}`),
		rec("elements", "moved", `{"type":"text","text":"Xin chào","x":5,"y":2,"w":3}`),
		rec("elements", "new", `{"type":"text","text":"`+strings.Repeat("dài ", 40)+`"}`),
		rec("artboards", "a1", `{"name":"Trang chủ","w":10,"gone":1}`),
		rec("artboards", "a2", `{"name":"Đã xoá","gone":1}`),
		rec("cards", "c1", `{"title":"Việc 1","col":"done"}`),
	}
	got := DiffRecords(before, after)
	want := []RecordChange{
		{Coll: "artboards", ID: "a1", Status: "removed", Summary: "Trang chủ"},
		{Coll: "cards", ID: "c1", Status: "changed", Summary: "Việc 1", Fields: []string{"col"}},
		{Coll: "elements", ID: "moved", Status: "changed", Summary: "Xin chào", Fields: []string{"w", "x"}},
		{Coll: "elements", ID: "new", Status: "added", Summary: strings.TrimSpace(strings.Repeat("dài ", 20)) + "…"},
		{Coll: "elements", ID: "removed", Status: "removed", Summary: "Cũ"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

func TestDiffRecordsSummaryFallsBack(t *testing.T) {
	got := DiffRecords(nil, []Record{{Coll: "elements", ID: "e1", Data: json.RawMessage(`{"type":"line","x":1}`)}, {Coll: "meta", ID: "board", Data: json.RawMessage(`{}`)}})
	if len(got) != 2 || got[0].Summary != "line" || got[1].Summary != "" {
		t.Fatalf("got %+v", got)
	}
}

func (e *httpEnv) tick() { e.clock.add(time.Second) }

func TestDiffSides(t *testing.T) {
	e := newHTTPEnv(t)
	c := context.Background()
	e.write(t, `[{"op":"set","coll":"elements","id":"a","data":{"text":"một"}}]`)
	e.clock.add(time.Minute)
	e.write(t, `[{"op":"set","coll":"elements","id":"a","data":{"text":"hai"}}]`)
	e.clock.add(SnapshotEvery)
	e.write(t, `[{"op":"set","coll":"elements","id":"b","data":{"text":"ba"}}]`)
	snaps := e.snapshots(t)
	if len(snaps) != 2 {
		t.Fatalf("snapshots %+v", snaps)
	}
	newer, older := strconv.FormatInt(snaps[0].ID, 10), strconv.FormatInt(snaps[1].ID, 10)

	k, before, after, err := e.srv.DiffSides(c, e.viewer.ID, e.page.ID, older, newer)
	must(t, err)
	if k != "board" || len(before) != 1 || len(after) != 1 || string(after[0].Data) != `{"text":"hai"}` {
		t.Fatalf("snap vs snap: %s %+v %+v", k, before, after)
	}
	e.tick()
	_, _, after, err = e.srv.DiffSides(c, e.viewer.ID, e.page.ID, newer, "current")
	must(t, err)
	if len(after) != 2 {
		t.Fatalf("current = %+v", after)
	}

	stranger := e.user(t, "stranger@example.com")
	e.tick()
	if _, _, _, err := e.srv.DiffSides(c, stranger.ID, e.page.ID, older, "current"); !errors.Is(err, pages.ErrNotFound) {
		t.Fatalf("stranger = %v", err)
	}
	other, err := e.ps.Create(c, e.owner, "b2", []pages.File{{Path: "index.html", Data: []byte(boardShell)}})
	must(t, err)
	e.tick()
	if _, _, _, err := e.srv.DiffSides(c, e.owner.ID, other.ID, older, "current"); !errors.Is(err, pages.ErrNotFound) {
		t.Fatalf("snapshot of another page = %v", err)
	}
	for _, bad := range []string{"", "abc", "-1", "0"} {
		e.tick()
		if _, _, _, err := e.srv.DiffSides(c, e.viewer.ID, e.page.ID, bad, "current"); !errors.Is(err, pages.ErrInvalid) {
			t.Fatalf("from %q = %v", bad, err)
		}
	}
	e.tick()
	var rateErr error
	for range 5 {
		if _, _, _, rateErr = e.srv.DiffSides(c, e.viewer.ID, e.page.ID, older, newer); rateErr != nil {
			break
		}
	}
	if !errors.Is(rateErr, ErrRate) {
		t.Fatalf("burst = %v", rateErr)
	}
}

func TestDiffSidesHidesPrivateCollections(t *testing.T) {
	e := newHTTPEnv(t)
	c := context.Background()
	e.write(t, `[{"op":"set","coll":"elements","id":"a","data":{"text":"một"}}]`)
	e.clock.add(time.Minute)
	e.write(t, `[{"op":"set","coll":"elements","id":"a","data":{"text":"hai"}}]`)
	_, err := e.srv.store.apply(c, e.page.ID, Author{ID: e.editor.ID}, []Op{set("comments", "c1", `{"text":"bí mật"}`)}, Kind{Name: Board.Name, Limits: Board.Limits}, MaxOps)
	must(t, err)
	snap := strconv.FormatInt(e.snapshots(t)[0].ID, 10)
	_, before, after, err := e.srv.DiffSides(c, e.viewer.ID, e.page.ID, snap, "current")
	must(t, err)
	for _, r := range append(before, after...) {
		if r.Coll == "comments" {
			t.Fatalf("private record leaked: %+v", r)
		}
	}
}
