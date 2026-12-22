package templates

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/db"
	"teampages/internal/live"
	"teampages/internal/live/dashboard"
	livedb "teampages/internal/live/db"
	"teampages/internal/live/design"
	"teampages/internal/live/doc"
	"teampages/internal/live/form"
	"teampages/internal/live/sheet"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
)

var kinds = []live.Kind{live.Board, sheet.Kind, design.Kind, doc.Kind, tasks.Kind, form.Kind, livedb.Kind, dashboard.Kind}

type access struct {
	*pages.Service
	users *auth.Store
}

func (a access) UserName(ctx context.Context, id int64) (string, error) {
	u, err := a.users.UserByID(ctx, id)
	return u.Name, err
}

type env struct {
	ps    *pages.Service
	srv   *live.Server
	owner auth.User
}

func newEnv(t *testing.T) env {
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
	if err := users.AddAllowed(ctx, "a@example.com"); err != nil {
		t.Fatal(err)
	}
	owner, err := users.UpsertUser(ctx, "a@example.com", "An", "")
	if err != nil {
		t.Fatal(err)
	}
	return env{ps, srv, owner}
}

var wantNames = []string{"retro", "kien-truc", "luu-do-phe-duyet", "so-do-er", "mind-map",
	"landing-page", "app-3-man-hinh", "slide-5-trang", "ngan-sach", "theo-doi-cong-viec", "tai-lieu-trong", "bien-ban-hop", "bang-viec", "bieu-mau-khao-sat", "co-so-du-lieu", "bang-dieu-khien"}

func TestListHasEveryTemplate(t *testing.T) {
	var got []string
	for _, tp := range List() {
		got = append(got, tp.Name)
		if tp.Title == "" || tp.Description == "" || len(tp.Preview.Boxes) == 0 || tp.Preview.ViewBox == "" {
			t.Errorf("%s: title %q, description %q, preview %+v", tp.Name, tp.Title, tp.Description, tp.Preview)
		}
	}
	if !slices.Equal(got, wantNames) {
		t.Fatalf("names = %v, want %v", got, wantNames)
	}
}

func TestEverySeedLoads(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for _, tp := range List() {
		t.Run(tp.Name, func(t *testing.T) {
			files, err := Files(tp.Name)
			if err != nil {
				t.Fatal(err)
			}
			if got := pages.LiveKind(files, live.Markers(kinds)); got != tp.Kind {
				t.Fatalf("live kind = %q, want %q", got, tp.Kind)
			}
			p, err := e.ps.Create(ctx, e.owner, tp.Title, files)
			if err != nil {
				t.Fatal(err)
			}
			k, _ := e.srv.Kind(tp.Kind)
			if err := e.srv.SeedIfEmpty(ctx, k, p.ID, 1); err != nil {
				t.Fatalf("seed: %v", err)
			}
			v, err := e.srv.View(ctx, e.owner.ID, p.ID, tp.Kind)
			if err != nil {
				t.Fatal(err)
			}
			seed := seedOf(t, files, k.SeedFile)
			switch tp.Kind {
			case live.Board.Name:
				checkBoard(t, tp.Name, seed, v.Records)
			case sheet.Kind.Name:
				checkSheet(t, tp.Name, v.Records)
			case design.Kind.Name:
				checkDesign(t, tp.Name, seed, v.Records)
			case doc.Kind.Name:
				if n := len(records(v.Records, "blocks")); n == 0 || (tp.Name == "bien-ban-hop" && n < 8) {
					t.Fatalf("doc has %d blocks", n)
				}
			case form.Kind.Name:
				if f := form.Load(v.Records); len(f.Fields) < 6 || f.Settings.Title == "" {
					t.Fatalf("form has %d fields, title %q", len(f.Fields), f.Settings.Title)
				}
			case livedb.Kind.Name:
				if d := livedb.Load(v.Records); len(d.Props()) < 4 || len(d.Rows()) < 3 || len(d.Views()) < 3 || len(d.Body(d.Rows()[0].ID)) == 0 {
					t.Fatalf("db has %d props, %d rows, %d views", len(d.Props()), len(d.Rows()), len(d.Views()))
				}
			case dashboard.Kind.Name:
				d := dashboard.Load(v.Records)
				if len(d.Cards) < 4 || !slices.ContainsFunc(d.Cards, func(c dashboard.Card) bool { return c.Type == "text" && len(c.Body) > 0 }) {
					t.Fatalf("dashboard has %+v", d.Cards)
				}
			case tasks.Kind.Name:
				if cols, cards := len(records(v.Records, "columns")), len(records(v.Records, "cards")); cols < 3 || cards < 4 || len(records(v.Records, "labels")) == 0 {
					t.Fatalf("task board has %d columns, %d cards", cols, cards)
				}
			}
		})
	}
}

func seedOf(t *testing.T, files []pages.File, name string) []byte {
	t.Helper()
	i := slices.IndexFunc(files, func(f pages.File) bool { return f.Path == name })
	if i < 0 {
		t.Fatalf("no %s in %v", name, files)
	}
	return files[i].Data
}

func records(recs []live.Record, coll string) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, r := range recs {
		if r.Coll != coll || r.Deleted {
			continue
		}
		m := map[string]any{}
		if json.Unmarshal(r.Data, &m) == nil {
			out[r.ID] = m
		}
	}
	return out
}

func checkBoard(t *testing.T, name string, seed []byte, recs []live.Record) {
	var file struct {
		Elements map[string]json.RawMessage `json:"elements"`
	}
	if err := json.Unmarshal(seed, &file); err != nil {
		t.Fatal(err)
	}
	els := records(recs, "elements")
	if len(els) != len(file.Elements) || len(els) == 0 {
		t.Fatalf("board has %d elements, seed %d", len(els), len(file.Elements))
	}
	meta := records(recs, "meta")["board"]
	order, _ := meta["order"].([]any)
	for id := range els {
		if !slices.Contains(order, any(id)) {
			t.Errorf("%s not in meta.order", id)
		}
	}
	if len(order) != len(els) {
		t.Errorf("order has %d ids, %d elements", len(order), len(els))
	}
	count := func(f func(map[string]any) bool) int {
		n := 0
		for _, el := range els {
			if f(el) {
				n++
			}
		}
		return n
	}
	kindPrefix := func(p string) func(map[string]any) bool {
		return func(el map[string]any) bool { k, _ := el["kind"].(string); return strings.HasPrefix(k, p) }
	}
	arrows := count(func(el map[string]any) bool { return el["type"] == "arrow" })
	for id, el := range els {
		if el["type"] != "arrow" {
			continue
		}
		for _, end := range []string{"from", "to"} {
			if ref, ok := el[end].(string); ok && els[ref] == nil {
				t.Errorf("arrow %s %s names missing %q", id, end, ref)
			}
		}
	}
	switch name {
	case "retro":
		for _, col := range []string{"Tốt", "Chưa tốt", "Hành động"} {
			if count(func(el map[string]any) bool { return el["type"] == "container" && el["text"] == col }) != 1 {
				t.Errorf("no column %q", col)
			}
		}
		if n := count(func(el map[string]any) bool { return el["type"] == "shape" && el["kind"] == "rounded" }); n < 6 {
			t.Errorf("sticky notes = %d", n)
		}
	case "kien-truc":
		if n := count(kindPrefix("arch.")); n < 5 || arrows < 4 {
			t.Errorf("arch icons %d, arrows %d", n, arrows)
		}
	case "luu-do-phe-duyet":
		if count(kindPrefix("flow.decision")) < 1 || count(kindPrefix("flow.")) < 5 || arrows < 5 {
			t.Errorf("flow shapes or arrows missing")
		}
	case "so-do-er":
		recsN := count(func(el map[string]any) bool { return el["type"] == "record" })
		keys := map[string]bool{}
		for _, el := range els {
			secs, _ := el["sections"].([]any)
			for _, s := range secs {
				rows, _ := s.([]any)
				for _, r := range rows {
					if k, _ := r.(map[string]any)["key"].(string); k != "" {
						keys[k] = true
					}
				}
			}
		}
		crow := count(func(el map[string]any) bool {
			h, _ := el["headEnd"].(string)
			s, _ := el["headStart"].(string)
			return strings.HasPrefix(h, "crow-") && strings.HasPrefix(s, "crow-")
		})
		if recsN < 3 || !keys["pk"] || !keys["fk"] || crow < 2 {
			t.Errorf("records %d, keys %v, crow arrows %d", recsN, keys, crow)
		}
	case "mind-map":
		if count(kindPrefix("mind.topic-central")) != 1 || count(func(el map[string]any) bool { return el["kind"] == "mind.topic" }) < 6 || arrows < 6 {
			t.Errorf("mind map topics or links missing")
		}
	}
}

func checkSheet(t *testing.T, name string, recs []live.Record) {
	ctx := context.Background()
	g := sheet.Load(recs)
	res, err := sheet.Read(ctx, g, "", "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if res.Tabs[0].Name == sheet.DefaultTabName {
		t.Fatalf("seed fell back to the default sheet: %+v", res.Tabs)
	}
	var formulas int
	var texts []string
	for _, tab := range res.Tabs {
		r, err := sheet.Read(ctx, g, tab.Name, "", time.Now())
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range r.Cells {
			if c.Error {
				t.Errorf("%s!%s = %v (%v)", tab.Name, c.A1, c.Value, c.Input)
			}
			if s, ok := c.Input.(string); ok {
				if strings.HasPrefix(s, "=") {
					formulas++
				} else {
					texts = append(texts, s)
				}
			}
		}
	}
	want := map[string][]string{
		"ngan-sach":          {"Tổng cộng"},
		"theo-doi-cong-viec": {"Trạng thái", "Người phụ trách", "Hạn chót"},
	}[name]
	for _, w := range want {
		if !slices.Contains(texts, w) {
			t.Errorf("no cell %q", w)
		}
	}
	if formulas < 3 {
		t.Errorf("formulas = %d", formulas)
	}
}

var linkRe = regexp.MustCompile(`(?:data-goto="|href="#artboard:)([^"]+)"`)

func checkDesign(t *testing.T, name string, seed []byte, recs []live.Record) {
	var file struct {
		Artboards []struct {
			Name  string `json:"name"`
			Kind  string `json:"kind"`
			HTML  string `json:"html"`
			Start int    `json:"start"`
		} `json:"artboards"`
	}
	dec := json.NewDecoder(strings.NewReader(string(seed)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&file); err != nil {
		t.Fatal(err)
	}
	boards := records(recs, "artboards")
	if len(boards) != len(file.Artboards) {
		t.Fatalf("design has %d artboards, seed %d", len(boards), len(file.Artboards))
	}
	names, kinds := map[string]bool{}, map[string]int{}
	starts := 0
	for _, a := range file.Artboards {
		names[a.Name] = true
		kinds[a.Kind]++
		starts += a.Start
		if !strings.HasPrefix(a.HTML, "<!DOCTYPE html>") {
			t.Errorf("%s is not a full document", a.Name)
		}
	}
	links := 0
	for _, a := range file.Artboards {
		for _, m := range linkRe.FindAllStringSubmatch(a.HTML, -1) {
			links++
			if !names[m[1]] {
				t.Errorf("%s links to missing artboard %q", a.Name, m[1])
			}
		}
	}
	if starts > 1 {
		t.Errorf("start marks = %d", starts)
	}
	switch name {
	case "landing-page":
		if kinds["web"] != 1 {
			t.Errorf("kinds = %v", kinds)
		}
	case "app-3-man-hinh":
		if kinds["mobile"] != 3 || starts != 1 || links < 3 {
			t.Errorf("kinds = %v, starts %d, links %d", kinds, starts, links)
		}
	case "slide-5-trang":
		if kinds["slide"] != 5 {
			t.Errorf("kinds = %v", kinds)
		}
	}
}

func TestApply(t *testing.T) {
	upload := []pages.File{{Path: "index.html", Data: []byte("<p>x</p>")}}
	title, files, err := Apply("", "Của tôi", upload)
	if err != nil || title != "Của tôi" || len(files) != 1 {
		t.Fatalf("no template = %q %v %v", title, files, err)
	}
	title, files, err = Apply("retro", "  ", nil)
	if err != nil || title != "Họp nhìn lại" || len(files) != 2 {
		t.Fatalf("retro = %q %d %v", title, len(files), err)
	}
	if title, _, _ = Apply("retro", "Sprint 12", nil); title != "Sprint 12" {
		t.Errorf("title = %q", title)
	}
	for name, in := range map[string][]pages.File{"retro": upload, "khong-co": nil} {
		if _, _, err := Apply(name, "", in); !errors.Is(err, pages.ErrInvalid) {
			t.Errorf("Apply(%q) = %v, want ErrInvalid", name, err)
		}
	}
}
