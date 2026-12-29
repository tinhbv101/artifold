package notify

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"testing"

	"teampages/internal/auth"
	"teampages/internal/live"
	"teampages/internal/pages"
)

type fakePages struct {
	viewers []auth.User
	owner   int64
}

func (f fakePages) Viewers(context.Context, string) ([]auth.User, error) { return f.viewers, nil }
func (f fakePages) OwnerVersion(context.Context, string) (int64, int, error) {
	return f.owner, 1, nil
}
func (f fakePages) Access(context.Context, int64, string) (pages.Page, error) {
	return pages.Page{}, nil
}
func (f fakePages) VisibleTitles(context.Context, auth.User, []string) (map[string]string, error) {
	return nil, nil
}

type fakeUsers map[string]auth.User

func (f fakeUsers) UserByEmail(_ context.Context, email string) (auth.User, error) {
	u, ok := f[auth.NormalizeEmail(email)]
	if !ok {
		return auth.User{}, fmt.Errorf("user %s: %w", email, sql.ErrNoRows)
	}
	return u, nil
}

// Users 1-3 come from newTestStore; 4 is the page owner here.
var (
	uA = auth.User{ID: 1, Email: "a@example.com"}
	uB = auth.User{ID: 2, Email: "b@example.com"}
	uC = auth.User{ID: 3, Email: "c@example.com"}
	uO = auth.User{ID: 4, Email: "o@example.com"}
)

func newTestService(t *testing.T, viewers ...auth.User) (*Service, *Store, *[][]Note) {
	t.Helper()
	st, d, _ := newTestStore(t)
	if _, err := d.Exec(`INSERT INTO users(id, email, created_at) VALUES (4, 'o@example.com', 0)`); err != nil {
		t.Fatal(err)
	}
	users := fakeUsers{}
	for _, u := range []auth.User{uA, uB, uC, uO} {
		users[u.Email] = u
	}
	s := New(st, fakePages{viewers: viewers, owner: uO.ID}, users)
	var got [][]Note
	s.OnNew(func(n []Note) { got = append(got, n) })
	return s, st, &got
}

// kinds returns "userID:kind:ref" for every stored note, sorted.
func kinds(t *testing.T, st *Store) []string {
	t.Helper()
	var out []string
	for _, uid := range []int64{1, 2, 3, 4} {
		list, err := st.List(context.Background(), uid, 0, 100)
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range list {
			if n.PageID != "p1" {
				t.Errorf("note page = %q", n.PageID)
			}
			out = append(out, fmt.Sprintf("%d:%s:%s:%d", n.UserID, n.Kind, n.Ref, n.ActorID))
		}
	}
	sort.Strings(out)
	return out
}

func eq(t *testing.T, got []string, want ...string) {
	t.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("notes = %v, want %v", got, want)
	}
}

func TestPageCommentKinds(t *testing.T) {
	s, st, onNew := newTestService(t, uA, uB, uO)
	ctx := context.Background()
	s.PageComment(ctx, "p1", uA, 7, "xem giúp @b")
	eq(t, kinds(t, st), "2:mention:c7:1", "4:comment:c7:1")
	if len(*onNew) != 1 || len((*onNew)[0]) != 2 || (*onNew)[0][0].ID == 0 {
		t.Errorf("OnNew calls = %+v", *onNew)
	}
	s.PageComment(ctx, "p1", uO, 8, "ok")
	eq(t, kinds(t, st), "2:mention:c7:1", "4:comment:c7:1")
	if len(*onNew) != 1 {
		t.Errorf("OnNew called for an event with no recipients")
	}
}

func TestPageCommentSkipsNonViewers(t *testing.T) {
	// C was mentioned but cannot view; the owner was de-whitelisted so is not a viewer either.
	s, st, _ := newTestService(t, uA, uB)
	s.PageComment(context.Background(), "p1", uA, 1, "@c @o")
	eq(t, kinds(t, st))
}

func comment(id string, seq int64, uid int64, parent, text string) live.Record {
	m := map[string]any{"board": "b1", "x": 0, "y": 0, "text": text, "by": "n", "uid": uid, "at": 0}
	if parent != "" {
		m["parent"] = parent
	}
	b, _ := json.Marshal(m)
	return live.Record{Coll: "comments", ID: id, Data: b, Seq: seq}
}

func TestDesignThreadReplies(t *testing.T) {
	s, st, _ := newTestService(t, uA, uB, uC, uO)
	root, r1 := comment("t1", 1, uA.ID, "", "thread"), comment("r1", 2, uB.ID, "t1", "reply")
	r2 := comment("r2", 3, uC.ID, "t1", "@a xem nhé")
	// A later reply by O and another thread by B must not count as earlier participants.
	later, other := comment("r3", 4, uO.ID, "t1", "later"), comment("t2", 1, uB.ID, "", "x")
	s.ReadLive(func(context.Context, string) (int64, []live.Record, error) {
		return 4, []live.Record{root, r1, r2, later, other}, nil
	})
	s.LiveComments(context.Background(), "p1", live.Author{ID: uC.ID, Name: "c"}, []live.Record{r2})
	eq(t, kinds(t, st), "1:mention:tt1:3", "2:reply:tt1:3", "4:comment:tt1:3")
}

func TestDesignNewThreadNotifiesOwner(t *testing.T) {
	s, st, _ := newTestService(t, uA, uO)
	root := comment("t9", 5, uA.ID, "", "hello")
	s.ReadLive(func(context.Context, string) (int64, []live.Record, error) { return 5, []live.Record{root}, nil })
	s.LiveComments(context.Background(), "p1", live.Author{ID: uA.ID}, []live.Record{root, {Coll: "artboards", ID: "b1", Seq: 5}})
	eq(t, kinds(t, st), "4:comment:tt9:1")
}

func TestDesignEditDoesNotNotify(t *testing.T) {
	s, st, _ := newTestService(t, uA, uB, uO)
	s.ReadLive(func(context.Context, string) (int64, []live.Record, error) {
		t.Error("read live store for an event with no created comments")
		return 0, nil, nil
	})
	s.LiveComments(context.Background(), "p1", live.Author{ID: uA.ID}, nil)
	s.LiveComments(context.Background(), "p1", live.Author{ID: uA.ID}, []live.Record{{Coll: "artboards", ID: "b1"}})
	eq(t, kinds(t, st))
}

func TestShareNotifiesNewOnly(t *testing.T) {
	s, st, _ := newTestService(t, uB, uO)
	ctx := context.Background()
	s.Share(ctx, "p1", uO, "B@example.com")
	s.Share(ctx, "p1", uO, "nobody@example.com")
	s.Share(ctx, "p1", uO, "o@example.com") // the actor
	s.Share(ctx, "p1", uO, "c@example.com") // a user who still cannot view
	eq(t, kinds(t, st), "2:share::4")
}

func TestSystemAuthorIgnored(t *testing.T) {
	s, st, _ := newTestService(t, uA, uB, uO)
	ctx := context.Background()
	s.ReadLive(func(context.Context, string) (int64, []live.Record, error) {
		return 1, []live.Record{comment("t1", 1, 0, "", "@a")}, nil
	})
	s.PageComment(ctx, "p1", auth.User{}, 1, "@a")
	s.LiveComments(ctx, "p1", live.Author{}, []live.Record{comment("t1", 1, 0, "", "@a")})
	s.Share(ctx, "p1", auth.User{}, "a@example.com")
	eq(t, kinds(t, st))
}

func TestPageCommentTellsEarlierCommenters(t *testing.T) {
	s, st, _ := newTestService(t, uA, uB, uO)
	ctx := context.Background()
	for i, u := range []auth.User{uB, uC, uA, uO} {
		if _, err := st.db.Exec(`INSERT INTO page_comments(id, page_id, user_id, body, created_at) VALUES (?, 'p1', ?, 'x', 0)`, i+1, u.ID); err != nil {
			t.Fatal(err)
		}
	}
	s.PageComment(ctx, "p1", uA, 3, "ok")
	eq(t, kinds(t, st), "2:reply:c3:1", "4:comment:c3:1")
}
