package ai

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/db"
	"teampages/internal/live"
	"teampages/internal/live/design"
	"teampages/internal/live/doc"
	"teampages/internal/notion"
	"teampages/internal/pages"
)

type liveAccess struct {
	*pages.Service
	users *auth.Store
}

func (a liveAccess) UserName(ctx context.Context, id int64) (string, error) {
	u, err := a.users.UserByID(ctx, id)
	return u.Name, err
}

type gatedProvider struct {
	*fakeProvider
	gate chan struct{}
}

func (g gatedProvider) Stream(ctx context.Context, key string, req Request, emit func(string) error) error {
	<-g.gate
	return g.fakeProvider.Stream(ctx, key, req, emit)
}

func commentsOf(t *testing.T, srv *live.Server, uid int64, pageID, kind string) map[string]map[string]any {
	t.Helper()
	v, err := srv.View(context.Background(), uid, pageID, kind)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]map[string]any{}
	for _, r := range v.Records {
		if r.Coll == "comments" {
			var d map[string]any
			_ = json.Unmarshal(r.Data, &d)
			out[r.ID] = d
		}
	}
	return out
}

// TestThreadReplyPlaceholderThenAnswer commits through a real live.Server for each kind, so the kind validators see the replies.
func TestThreadReplyPlaceholderThenAnswer(t *testing.T) {
	ctx := context.Background()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	kinds := []live.Kind{live.Board, doc.Kind, design.Kind}
	users := auth.NewStore(d, "admin@example.com", time.Hour, time.Now)
	ps := pages.NewService(d, users, t.TempDir(), pages.Limits{MaxFileBytes: 1 << 20, MaxVersionBytes: 1 << 20, MaxFiles: 10}, live.Markers(kinds), time.Now)
	srv := live.NewServer(live.NewStore(d, time.Now), live.NewHub(), liveAccess{ps, users}, []byte("k"), kinds, time.Now)
	var ids []int64
	for _, email := range []string{"lan@example.com", "minh@example.com"} {
		if err := users.AddAllowed(ctx, email); err != nil {
			t.Fatal(err)
		}
		u, err := users.UpsertUser(ctx, email, email[:3], "")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, u.ID)
	}
	lan, _ := users.UserByID(ctx, ids[0])
	sealer, _ := notion.NewSealer([]byte("0123456789abcdef0123456789abcdef"))
	fp := &fakeProvider{reply: "Trả lời của AI."}
	gate := make(chan struct{})
	s := NewService(NewStore(d, sealer, time.Now), Guard{}, func(context.Context, string) (string, string, error) { return "t", "x", nil }, time.Now)
	s.NewProvider = func(Cred) (Provider, error) { return gatedProvider{fp, gate}, nil }
	asker := live.Author{ID: lan.ID, Name: "Lan"}
	if _, err := s.ReplyInThread(ctx, srv, "p1", "board", asker); !IsKind(err, KindNoKey) {
		t.Fatalf("no key: %v", err)
	}
	if err := s.Store.Save(ctx, lan.ID, "openai", "sk-lan-key-00001", "", ""); err != nil {
		t.Fatal(err)
	}
	set := func(coll, id, data string) live.Op {
		return live.Op{Op: "set", Coll: coll, ID: id, Data: json.RawMessage(data)}
	}
	for _, tc := range []struct {
		kind, marker string
		setup        []live.Op
		ask, plain   live.Op
		anchor       string
	}{
		{"board", "whiteboard@1.js", nil, set("comments", "c1", `{"x":10,"y":20,"text":"@ai mục tiêu là gì?"}`), set("comments", "c0", `{"x":1,"y":2,"text":"chào"}`), ""},
		{"doc", "doc@1.js", []live.Op{set("blocks", "b1", `{"type":"paragraph","at":"a0","runs":[{"t":"Mục tiêu"}]}`)},
			set("comments", "c1", `{"block":"b1","text":"@ai mục tiêu là gì?"}`), set("comments", "c0", `{"block":"b1","text":"chào"}`), "block"},
		{"design", "design@1.js", []live.Op{set("artboards", "ab1", `{"name":"Trang chủ","kind":"web","x":0,"y":0,"w":1280,"h":800}`)},
			set("comments", "c1", `{"board":"ab1","x":0.5,"y":0.5,"text":"@ai mục tiêu là gì?"}`), set("comments", "c0", `{"board":"ab1","x":0.5,"y":0.5,"text":"chào"}`), "board"},
	} {
		p, err := ps.Create(ctx, lan, tc.kind, []pages.File{{Path: "index.html", Data: []byte(`<script src="_rt/` + tc.marker + `"></script>`)}})
		if err != nil {
			t.Fatal(err)
		}
		if err := ps.SetShare(ctx, lan, p.ID, "minh@example.com", pages.RoleEdit); err != nil {
			t.Fatal(err)
		}
		ops := append(append(tc.setup, tc.plain), tc.ask)
		if _, err := srv.Update(ctx, lan.ID, p.ID, tc.kind, live.MaxOps, func(int64, []live.Record) ([]live.Op, error) { return ops, nil }); err != nil {
			t.Fatalf("%s setup: %v", tc.kind, err)
		}
		if _, err := s.ReplyInThread(ctx, srv, p.ID, tc.kind, live.Author{ID: ids[1], Name: "Minh"}); !IsKind(err, KindNoKey) {
			t.Fatalf("%s: another member without a key: %v", tc.kind, err)
		}
		done, err := s.ReplyInThread(ctx, srv, p.ID, tc.kind, asker)
		if err != nil {
			t.Fatalf("%s: %v", tc.kind, err)
		}
		var replyID string
		for id, c := range commentsOf(t, srv, lan.ID, p.ID, tc.kind) {
			if id != "c0" && id != "c1" {
				replyID = id
				if c["by"] != "AI (Lan)" || c["parent"] != "c1" || !strings.Contains(c["text"].(string), "đang trả lời") {
					t.Fatalf("%s: placeholder %v", tc.kind, c)
				}
				if tc.anchor != "" && c[tc.anchor] == nil {
					t.Fatalf("%s: anchor missing %v", tc.kind, c)
				}
			}
		}
		if replyID == "" {
			t.Fatalf("%s: no placeholder before the provider answers", tc.kind)
		}
		gate <- struct{}{}
		<-done
		c := commentsOf(t, srv, lan.ID, p.ID, tc.kind)[replyID]
		if c["text"] != "Trả lời của AI." || c["by"] != "AI (Lan)" {
			t.Fatalf("%s: reply %v", tc.kind, c)
		}
		if _, err := s.ReplyInThread(ctx, srv, p.ID, tc.kind, asker); !IsKind(err, KindInput) {
			t.Fatalf("%s: answered twice: %v", tc.kind, err)
		}
	}
	for _, k := range fp.keys {
		if k != "sk-lan-key-00001" {
			t.Fatalf("used key %q", k)
		}
	}
}

func TestThreadReplyPostsPlainErrors(t *testing.T) {
	ctx := context.Background()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	kinds := []live.Kind{live.Board}
	users := auth.NewStore(d, "admin@example.com", time.Hour, time.Now)
	ps := pages.NewService(d, users, t.TempDir(), pages.Limits{MaxFileBytes: 1 << 20, MaxVersionBytes: 1 << 20, MaxFiles: 10}, live.Markers(kinds), time.Now)
	srv := live.NewServer(live.NewStore(d, time.Now), live.NewHub(), liveAccess{ps, users}, []byte("k"), kinds, time.Now)
	if err := users.AddAllowed(ctx, "lan@example.com"); err != nil {
		t.Fatal(err)
	}
	u, _ := users.UpsertUser(ctx, "lan@example.com", "Lan", "")
	sealer, _ := notion.NewSealer([]byte("0123456789abcdef0123456789abcdef"))
	fp := &fakeProvider{err: errors.New("raw upstream detail sk-lan-key-00001")}
	s := NewService(NewStore(d, sealer, time.Now), Guard{}, func(context.Context, string) (string, string, error) { return "t", "x", nil }, time.Now)
	s.NewProvider = func(Cred) (Provider, error) { return fp, nil }
	if err := s.Store.Save(ctx, u.ID, "openai", "sk-lan-key-00001", "", ""); err != nil {
		t.Fatal(err)
	}
	p, _ := ps.Create(ctx, u, "b", []pages.File{{Path: "index.html", Data: []byte(`<script src="_rt/whiteboard@1.js"></script>`)}})
	if _, err := srv.Update(ctx, u.ID, p.ID, "board", live.MaxOps, func(int64, []live.Record) ([]live.Op, error) {
		return []live.Op{{Op: "set", Coll: "comments", ID: "c1", Data: json.RawMessage(`{"x":1,"y":1,"text":"@ai hỏi"}`)}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	done, err := s.ReplyInThread(ctx, srv, p.ID, "board", live.Author{ID: u.ID, Name: "Lan"})
	if err != nil {
		t.Fatal(err)
	}
	<-done
	for id, c := range commentsOf(t, srv, u.ID, p.ID, "board") {
		if id != "c1" && c["text"] != (&Error{Kind: KindUpstream}).Error() {
			t.Fatalf("unmapped errors must not be posted verbatim: %v", c)
		}
	}
}
