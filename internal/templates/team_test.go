package templates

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
	"teampages/internal/pages"
)

type teamEnv struct {
	env
	team               *Team
	users              *auth.Store
	admin, other, peer auth.User
}

func newTeamEnv(t *testing.T) teamEnv {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	ctx := context.Background()
	users := auth.NewStore(d, "admin@example.com", time.Hour, time.Now)
	ps := pages.NewService(d, users, t.TempDir(), pages.Limits{MaxFileBytes: 1 << 20, MaxVersionBytes: 4 << 20, MaxFiles: 10},
		live.Markers(kinds), time.Now)
	srv := live.NewServer(live.NewStore(d, time.Now), live.NewHub(), access{ps, users}, []byte("k"), kinds, time.Now)
	mk := func(email, name string) auth.User {
		if err := users.AddAllowed(ctx, email); err != nil {
			t.Fatal(err)
		}
		u, err := users.UpsertUser(ctx, email, name, "")
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	e := teamEnv{env: env{ps, srv, mk("a@example.com", "An")}, users: users}
	e.admin, e.other, e.peer = mk("admin@example.com", "Quản trị"), mk("b@example.com", "Bình"), mk("c@example.com", "Chi")
	e.team = NewTeam(d, ps, srv, time.Now)
	return e
}

func (e teamEnv) fromBuiltin(t *testing.T, name string) pages.Page {
	t.Helper()
	tp, _ := find(name)
	files, err := Files(name)
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.ps.Create(context.Background(), e.owner, tp.Title, files)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func publicRecords(t *testing.T, e teamEnv, u auth.User, id string) map[string]string {
	t.Helper()
	_, recs, err := e.srv.TemplateRecords(context.Background(), u.ID, id)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, r := range recs {
		var v any
		if err := json.Unmarshal(r.Data, &v); err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(v)
		out[r.Coll+"/"+r.ID] = string(b)
	}
	return out
}

func TestTeamTemplateSaveAndCreateEveryKind(t *testing.T) {
	e := newTeamEnv(t)
	ctx := context.Background()
	done := map[string]bool{}
	for _, tp := range List() {
		if done[tp.Kind] {
			continue
		}
		done[tp.Kind] = true
		t.Run(tp.Kind, func(t *testing.T) {
			src := e.fromBuiltin(t, tp.Name)
			want := publicRecords(t, e, e.owner, src.ID)
			if len(want) == 0 {
				t.Fatal("source has no records")
			}
			tt, err := e.team.Save(ctx, e.owner, src.ID, "Mẫu "+tp.Title, "mô tả", 0)
			if err != nil {
				t.Fatal(err)
			}
			if tt.Kind != tp.Kind || !strings.HasPrefix(tt.Name, "team-") || !tt.CanDelete {
				t.Fatalf("saved = %+v", tt)
			}
			p, err := e.team.Create(ctx, e.other, tt.Name, "", nil)
			if err != nil {
				t.Fatal(err)
			}
			if p.Title != "Mẫu "+tp.Title || p.OwnerID != e.other.ID || p.LiveKind != tp.Kind {
				t.Fatalf("page = %+v", p)
			}
			got := publicRecords(t, e, e.other, p.ID)
			if len(got) != len(want) {
				t.Fatalf("records: got %d, want %d", len(got), len(want))
			}
			for k, v := range want {
				if got[k] != v {
					t.Errorf("%s = %s, want %s", k, got[k], v)
				}
			}
			files, err := e.ps.ReadFiles(ctx, e.other, p.ID, 0)
			if err != nil {
				t.Fatal(err)
			}
			k, _ := e.srv.Kind(tp.Kind)
			for _, f := range files {
				if f.Path == k.SeedFile {
					t.Fatalf("stale seed file %s copied", f.Path)
				}
			}
		})
	}
}

func TestTeamTemplatePlainPagePlaceholders(t *testing.T) {
	e := newTeamEnv(t)
	ctx := context.Background()
	index := `<!DOCTYPE html><html><head><title>{{tên dự án}}</title><style>p::after{content:"{{ngày}}"}</style></head>` +
		`<body><h1 title="{{tên dự án}}">Họp {{ tên dự án }}</h1><p>Ngày {{ngày}} · {{khác}}</p>` +
		`<script>var x = "{{tên dự án}}" < 2;</script><!-- {{ẩn}} --></body></html>`
	src, err := e.ps.Create(ctx, e.owner, "Biên bản", []pages.File{{Path: "index.html", Data: []byte(index)}, {Path: "a.css", Data: []byte("p{}")}})
	if err != nil {
		t.Fatal(err)
	}
	tt, err := e.team.Save(ctx, e.owner, src.ID, "Biên bản họp", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(tt.Placeholders, ",") != "tên dự án,ngày,khác" || tt.Kind != "" {
		t.Fatalf("placeholders = %q kind %q", tt.Placeholders, tt.Kind)
	}
	p, err := e.team.Create(ctx, e.owner, tt.Name, "Họp tuần", map[string]string{"tên dự án": `<b>A&B</b>`, "ngày": "1/12"})
	if err != nil {
		t.Fatal(err)
	}
	files, err := e.ps.ReadFiles(ctx, e.owner, p.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range files {
		got[f.Path] = string(f.Data)
	}
	want := `<!DOCTYPE html><html><head><title>&lt;b&gt;A&amp;B&lt;/b&gt;</title><style>p::after{content:"{{ngày}}"}</style></head>` +
		`<body><h1 title="{{tên dự án}}">Họp &lt;b&gt;A&amp;B&lt;/b&gt;</h1><p>Ngày 1/12 · {{khác}}</p>` +
		`<script>var x = "{{tên dự án}}" < 2;</script><!-- {{ẩn}} --></body></html>`
	if got["index.html"] != want || got["a.css"] != "p{}" || p.Title != "Họp tuần" {
		t.Fatalf("index.html =\n%s\nwant\n%s", got["index.html"], want)
	}
}

func TestTeamTemplateLivePlaceholders(t *testing.T) {
	e := newTeamEnv(t)
	ctx := context.Background()
	src := e.fromBuiltin(t, "retro")
	if _, err := e.srv.Update(ctx, e.owner.ID, src.ID, "board", live.MaxOps, func(int64, []live.Record) ([]live.Op, error) {
		return []live.Op{{Op: "set", Coll: "elements", ID: "n1", Data: json.RawMessage(`{"type":"shape","x":0,"y":0,"text":"Dự án {{tên}} \"x\""}`)}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	tt, err := e.team.Save(ctx, e.owner, src.ID, "Retro", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(tt.Placeholders, ",") != "tên" {
		t.Fatalf("placeholders = %q", tt.Placeholders)
	}
	p, err := e.team.Create(ctx, e.owner, tt.Name, "", map[string]string{"tên": `Sao "Hỏa"`})
	if err != nil {
		t.Fatal(err)
	}
	if got := publicRecords(t, e, e.owner, p.ID)["elements/n1"]; !strings.Contains(got, `"text":"Dự án Sao \"Hỏa\" \"x\""`) {
		t.Fatalf("n1 = %s", got)
	}
}

func TestTeamTemplateLeavesPrivateDataOut(t *testing.T) {
	e := newTeamEnv(t)
	ctx := context.Background()
	src := e.fromBuiltin(t, "retro")
	if _, err := e.srv.Update(ctx, e.owner.ID, src.ID, "board", live.MaxOps, func(int64, []live.Record) ([]live.Op, error) {
		return []live.Op{
			{Op: "set", Coll: "comments", ID: "c1", Data: json.RawMessage(`{"x":10,"y":20,"text":"bí mật bình luận"}`)},
			{Op: "set", Coll: "retro", ID: "board", Data: json.RawMessage(`{"round":"r1","votes":3,"open":1}`)},
			{Op: "set", Coll: "elements", ID: "h1", Data: json.RawMessage(`{"type":"shape","x":0,"y":0,"text":"ghi chú ẩn","hidden":1}`)},
		}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.srv.Update(ctx, e.owner.ID, src.ID, "board", live.MaxOps, func(int64, []live.Record) ([]live.Op, error) {
		return []live.Op{{Op: "set", Coll: "votes", ID: "u" + itoa(e.owner.ID), Data: json.RawMessage(`{"round":"r1","items":{"h1":1}}`)}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	tt, err := e.team.Save(ctx, e.owner, src.ID, "Retro", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	var blob string
	if err := e.team.db.QueryRowContext(ctx, `SELECT content FROM team_templates WHERE id = ?`, tt.ID).Scan(&blob); err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"bí mật bình luận", "ghi chú ẩn", `"coll":"comments"`, `"coll":"votes"`, `"coll":"retro"`} {
		if strings.Contains(blob, secret) {
			t.Errorf("template holds %q", secret)
		}
	}
	p, err := e.team.Create(ctx, e.owner, tt.Name, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	v, err := e.srv.Peek(ctx, e.owner.ID, p.ID, "board")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range v.Records {
		if r.Coll != "elements" && r.Coll != "meta" || r.ID == "h1" {
			t.Errorf("new page has %s/%s", r.Coll, r.ID)
		}
	}
	snaps, err := e.srv.History(ctx, e.owner.ID, p.ID)
	if err != nil || len(snaps) != 0 {
		t.Fatalf("new page history = %v, %v", snaps, err)
	}

	d := e.fromBuiltin(t, "bien-ban-hop")
	if _, err := e.srv.Update(ctx, e.owner.ID, d.ID, "doc", live.MaxOps, func(_ int64, recs []live.Record) ([]live.Op, error) {
		for _, r := range recs {
			if r.Coll == "blocks" {
				return []live.Op{{Op: "set", Coll: "comments", ID: "dc1", Data: json.RawMessage(`{"block":"` + r.ID + `","text":"góp ý riêng"}`)}}, nil
			}
		}
		return nil, errors.New("no block")
	}); err != nil {
		t.Fatal(err)
	}
	dt, err := e.team.Save(ctx, e.owner, d.ID, "Biên bản", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.team.db.QueryRowContext(ctx, `SELECT content FROM team_templates WHERE id = ?`, dt.ID).Scan(&blob); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(blob, "góp ý riêng") || strings.Contains(blob, `"coll":"comments"`) {
		t.Error("doc template holds comments")
	}
}

func itoa(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func TestTeamTemplateScopeAndRights(t *testing.T) {
	e := newTeamEnv(t)
	ctx := context.Background()
	src := e.fromBuiltin(t, "mind-map")
	if err := e.ps.SetShare(ctx, e.owner, src.ID, e.other.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	if _, err := e.team.Save(ctx, e.other, src.ID, "X", "", 0); !errors.Is(err, pages.ErrForbidden) {
		t.Fatalf("viewer save: %v", err)
	}
	if _, err := e.team.Save(ctx, e.peer, src.ID, "X", "", 0); !errors.Is(err, pages.ErrNotFound) {
		t.Fatalf("stranger save: %v", err)
	}
	if _, err := e.team.Save(ctx, e.owner, src.ID, "  ", "", 0); !errors.Is(err, pages.ErrInvalid) {
		t.Fatalf("empty name: %v", err)
	}
	ws, err := e.ps.CreateWorkspace(ctx, e.admin, "Nhóm A")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.team.Save(ctx, e.owner, src.ID, "X", "", ws.ID); !errors.Is(err, pages.ErrForbidden) {
		t.Fatalf("save into a workspace I am not in: %v", err)
	}
	if err := e.ps.AddWorkspaceMember(ctx, e.admin, ws.ID, e.owner.ID, 0); err != nil {
		t.Fatal(err)
	}
	if err := e.ps.AddWorkspaceMember(ctx, e.admin, ws.ID, e.other.ID, 0); err != nil {
		t.Fatal(err)
	}
	inWS, err := e.team.Save(ctx, e.owner, src.ID, "Của nhóm A", "", ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	all, err := e.team.Save(ctx, e.owner, src.ID, "Cả đội", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	names := func(u auth.User) string {
		l, err := e.team.List(ctx, u)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, tt := range l {
			out = append(out, tt.Title)
		}
		return strings.Join(out, ",")
	}
	if got := names(e.other); got != "Cả đội,Của nhóm A" {
		t.Fatalf("member sees %q", got)
	}
	if got := names(e.peer); got != "Cả đội" {
		t.Fatalf("non-member sees %q", got)
	}
	if got := names(e.admin); got != "Cả đội,Của nhóm A" {
		t.Fatalf("admin sees %q", got)
	}
	if _, err := e.team.Create(ctx, e.peer, inWS.Name, "", nil); !errors.Is(err, pages.ErrNotFound) {
		t.Fatalf("non-member create: %v", err)
	}
	if err := e.ps.RemoveWorkspaceMember(ctx, e.admin, ws.ID, e.other.ID, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := e.team.Create(ctx, e.other, inWS.Name, "", nil); !errors.Is(err, pages.ErrNotFound) {
		t.Fatalf("removed member create: %v", err)
	}
	if err := e.team.Delete(ctx, e.peer, all.ID); !errors.Is(err, pages.ErrForbidden) {
		t.Fatalf("other member delete: %v", err)
	}
	if err := e.team.Delete(ctx, e.admin, all.ID); err != nil {
		t.Fatalf("admin delete: %v", err)
	}
	if err := e.team.Delete(ctx, e.owner, inWS.ID); err != nil {
		t.Fatalf("author delete: %v", err)
	}
	if got := names(e.owner); got != "" {
		t.Fatalf("after deletes: %q", got)
	}
	ws2, err := e.ps.CreateWorkspace(ctx, e.admin, "Nhóm B")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ps.AddWorkspaceMember(ctx, e.admin, ws2.ID, e.owner.ID, 0); err != nil {
		t.Fatal(err)
	}
	if err := e.ps.MoveToWorkspace(ctx, e.owner, src.ID, ws.ID, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.team.Save(ctx, e.owner, src.ID, "Lộ ra cả đội", "", 0); !errors.Is(err, pages.ErrForbidden) {
		t.Fatalf("workspace page saved team-wide: %v", err)
	}
	if _, err := e.team.Save(ctx, e.owner, src.ID, "Sang nhóm B", "", ws2.ID); !errors.Is(err, pages.ErrForbidden) {
		t.Fatalf("workspace page saved into another workspace: %v", err)
	}
	if _, err := e.team.Save(ctx, e.owner, src.ID, "Trong nhóm A", "", ws.ID); err != nil {
		t.Fatalf("workspace page saved into its workspace: %v", err)
	}
	if err := e.ps.SetShare(ctx, e.owner, src.ID, e.admin.Email, pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	if _, err := e.team.Save(ctx, e.admin, src.ID, "Quản trị mở rộng", "", 0); err != nil {
		t.Fatalf("admin saved a workspace page team-wide: %v", err)
	}
	plain := e.fromBuiltin(t, "mind-map")
	if err := e.ps.SetShare(ctx, e.owner, plain.ID, e.peer.Email, pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	if _, err := e.team.Save(ctx, e.peer, plain.ID, "Biên tập viên", "", 0); !errors.Is(err, pages.ErrForbidden) {
		t.Fatalf("editor saved team-wide: %v", err)
	}
	if _, err := e.team.Create(ctx, e.owner, "team-x", "", nil); !errors.Is(err, pages.ErrInvalid) {
		t.Fatalf("bad name: %v", err)
	}
	if _, err := e.team.Create(ctx, e.owner, all.Name, "", map[string]string{"a": strings.Repeat("x", 501)}); err == nil {
		t.Fatal("over-long value accepted")
	}
}

func firstID(t *testing.T, e teamEnv, u auth.User, pageID, coll string) string {
	t.Helper()
	_, recs, err := e.srv.TemplateRecords(context.Background(), u.ID, pageID)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range recs {
		if r.Coll == coll {
			return r.ID
		}
	}
	t.Fatalf("no %s record", coll)
	return ""
}

func patch(t *testing.T, e teamEnv, pageID, kind, coll, id, fields string) {
	t.Helper()
	var f map[string]json.RawMessage
	if err := json.Unmarshal([]byte(fields), &f); err != nil {
		t.Fatal(err)
	}
	if _, err := e.srv.Update(context.Background(), e.owner.ID, pageID, kind, live.MaxOps, func(int64, []live.Record) ([]live.Op, error) {
		return []live.Op{{Op: "patch", Coll: coll, ID: id, Fields: f}}, nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestTeamTemplateDropsPeopleSwitchesAndLeftovers(t *testing.T) {
	e := newTeamEnv(t)
	ctx := context.Background()
	create := func(src pages.Page) map[string]string {
		t.Helper()
		tt, err := e.team.Save(ctx, e.owner, src.ID, "Mẫu "+src.Title, "", 0)
		if err != nil {
			t.Fatal(err)
		}
		p, err := e.team.Create(ctx, e.other, tt.Name, "", nil)
		if err != nil {
			t.Fatalf("create from %s: %v", src.LiveKind, err)
		}
		return publicRecords(t, e, e.other, p.ID)
	}

	board := e.fromBuiltin(t, "bang-viec")
	if err := e.ps.SetShare(ctx, e.owner, board.ID, e.peer.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	card := firstID(t, e, e.owner, board.ID, "cards")
	patch(t, e, board.ID, "tasks", "cards", card, `{"estimate":2.5,"assignees":[`+itoa(e.peer.ID)+`]}`)
	if got := create(board)["cards/"+card]; !strings.Contains(got, `"estimate":2.5`) || strings.Contains(got, "assignees") {
		t.Fatalf("card = %s", got)
	}

	f := e.fromBuiltin(t, "bieu-mau-khao-sat")
	set := firstID(t, e, e.owner, f.ID, "settings")
	patch(t, e, f.ID, "form", "settings", set, `{"public":1,"files":1}`)
	if got := create(f)["settings/"+set]; got == "" || strings.Contains(got, `"public"`) || strings.Contains(got, `"files"`) {
		t.Fatalf("form settings = %s", got)
	}

	d := e.fromBuiltin(t, "tai-lieu-trong")
	blk := firstID(t, e, e.owner, d.ID, "blocks")
	patch(t, e, d.ID, "doc", "blocks", blk, `{"runs":[{"t":"Giữ"},{"t":" bỏ","s":"x1","k":"+","u":`+itoa(e.owner.ID)+`,"n":"An","w":1},{"t":" còn","s":"x2","k":"-","u":`+itoa(e.owner.ID)+`,"n":"An","w":1}]}`)
	if got := create(d)["blocks/"+blk]; !strings.Contains(got, `"runs":[{"t":"Giữ còn"}]`) {
		t.Fatalf("doc block = %s", got)
	}

	ds := e.fromBuiltin(t, "app-3-man-hinh")
	ab := firstID(t, e, e.owner, ds.ID, "artboards")
	patch(t, e, ds.ID, "design", "artboards", ab, `{"gone":1}`)
	got := create(ds)
	if got["artboards/"+ab] != "" || got["html/"+ab] != "" {
		t.Fatalf("the template kept a deleted artboard: %s %s", got["artboards/"+ab], got["html/"+ab])
	}
}
