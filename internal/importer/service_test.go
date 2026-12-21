package importer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/db"
	"teampages/internal/live"
	livedb "teampages/internal/live/db"
	"teampages/internal/live/doc"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
)

const testOrigin = "https://app.example.test"

type access struct {
	*pages.Service
	users *auth.Store
}

func (a access) UserName(ctx context.Context, id int64) (string, error) {
	u, err := a.users.UserByID(ctx, id)
	return u.Email, err
}

type env struct {
	svc   *Service
	ps    *pages.Service
	live  *live.Server
	store *auth.Store
}

func newEnv(t *testing.T, lim Limits) env {
	t.Helper()
	return newEnvFile(t, lim, 4<<20)
}

func newEnvFile(t *testing.T, lim Limits, maxFile int64) env {
	t.Helper()
	dir := t.TempDir()
	d, err := db.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	store := auth.NewStore(d, "admin@example.com", time.Hour, time.Now)
	kinds := []live.Kind{live.Board, sheet.Kind, doc.Kind, livedb.Kind}
	ps := pages.NewService(d, store, filepath.Join(dir, "data"), pages.Limits{MaxFileBytes: maxFile, MaxVersionBytes: 8 << 20, MaxFiles: 20}, live.Markers(kinds), time.Now)
	ls := live.NewServer(live.NewStore(d, time.Now), live.NewHub(), access{ps, store}, []byte("0123456789abcdef0123456789abcdef"), kinds, time.Now)
	return env{New(Deps{Pages: ps, Live: ls, AppOrigin: testOrigin, Limits: lim}), ps, ls, store}
}

func (e env) user(t *testing.T, email string) auth.User {
	t.Helper()
	if err := e.store.AddAllowed(context.Background(), email); err != nil {
		t.Fatal(err)
	}
	u, err := e.store.UpsertUser(context.Background(), email, "", "")
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func (e env) run(t *testing.T, u auth.User, name string, data []byte) Status {
	t.Helper()
	if _, err := e.svc.Start(u, name, data); err != nil {
		t.Fatal(err)
	}
	st, err := e.svc.Wait(context.Background(), u.ID)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func (e env) records(t *testing.T, u auth.User, id, kind string) string {
	t.Helper()
	v, err := e.live.View(context.Background(), u.ID, id, kind)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, r := range v.Records {
		b.Write(r.Data)
		b.WriteByte('\n')
	}
	return b.String()
}

const nid = " 0123456789abcdef0123456789abcdef"

func TestNotionExportBecomesLinkedPagesInFolders(t *testing.T) {
	e := newEnv(t, DefaultLimits)
	u := e.user(t, "a@example.com")
	z := makeZip(t,
		entry("Export"+nid+"/Trang A"+nid+".md", "# Trang A\n\nXem [Trang B](Trang%20A%20"+nid[1:]+"/Trang%20B%20"+nid[1:]+".md) và [bảng](Vi%E1%BB%87c%20"+nid[1:]+".csv)\n\n![h](img.png)\n"),
		entry("Export"+nid+"/Trang A"+nid+"/Trang B"+nid+".md", "Quay lại [A](../Trang%20A%20"+nid[1:]+".md)\n"),
		entry("Export"+nid+"/Việc"+nid+".csv", "Tên,Số\nAn,1\n"),
		zipEntry{name: "Export" + nid + "/img.png", data: tinyPNG(t, 2)},
		entry("Export"+nid+"/notes.pdf", "x"),
	)
	st := e.run(t, u, "export.zip", z)
	if st.State != StateDone || st.Format != "Notion" || st.Done != 3 || st.Total != 3 || len(st.Created) != 3 {
		t.Fatalf("status %+v", st)
	}
	byTitle := map[string]Created{}
	for _, c := range st.Created {
		byTitle[c.Title] = c
		if c.URL != testOrigin+"/a/"+c.ID {
			t.Errorf("url %q", c.URL)
		}
		p, err := e.ps.Get(context.Background(), u, c.ID)
		if err != nil || p.OwnerID != u.ID {
			t.Fatalf("owner of %s: %+v %v", c.Title, p, err)
		}
	}
	a, b, s := byTitle["Trang A"], byTitle["Trang B"], byTitle["Việc"]
	if a.Kind != "doc" || b.Kind != "doc" || s.Kind != "sheet" {
		t.Fatalf("created %+v", st.Created)
	}
	docA := e.records(t, u, a.ID, doc.Kind.Name)
	if !strings.Contains(docA, b.URL) || !strings.Contains(docA, s.URL) || !strings.Contains(docA, "data:image/png;base64,") || strings.Contains(docA, refPrefix) {
		t.Errorf("doc A links not rewritten:\n%s", docA)
	}
	if docB := e.records(t, u, b.ID, doc.Kind.Name); !strings.Contains(docB, a.URL) {
		t.Errorf("doc B lacks link back:\n%s", docB)
	}
	if sh := e.records(t, u, s.ID, sheet.Kind.Name); !strings.Contains(sh, `"An"`) || !strings.Contains(sh, `"Việc"`) {
		t.Errorf("sheet:\n%s", sh)
	}
	folders, err := e.ps.Folders(context.Background(), u)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range folders {
		names = append(names, f.Name)
	}
	if strings.Join(names, "|") != "Export|Trang A" {
		t.Fatalf("folders %v", names)
	}
	if len(st.Skipped) != 1 || st.Skipped[0].Name != "Export"+nid+"/notes.pdf" {
		t.Fatalf("skipped %+v", st.Skipped)
	}
}

func TestSingleFilesBecomeDocsAndBoards(t *testing.T) {
	e := newEnv(t, DefaultLimits)
	u := e.user(t, "a@example.com")
	st := e.run(t, u, "Báo cáo.docx", docxFixture(t))
	if st.State != StateDone || st.Format != "Word" || len(st.Created) != 1 {
		t.Fatalf("docx %+v", st)
	}
	if d := e.records(t, u, st.Created[0].ID, doc.Kind.Name); !strings.Contains(d, "Báo cáo") || !strings.Contains(d, `"table"`) {
		t.Fatalf("docx doc:\n%s", d)
	}
	st = e.run(t, u, "flow.drawio", []byte(`<mxfile><diagram name="A">`+drawioModel+`</diagram></mxfile>`))
	if st.State != StateDone || len(st.Created) != 1 || st.Created[0].Kind != "board" {
		t.Fatalf("drawio %+v", st)
	}
	if b := e.records(t, u, st.Created[0].ID, live.Board.Name); !strings.Contains(b, `"kind":"diamond"`) || !strings.Contains(b, `"type":"arrow"`) || !strings.Contains(b, `"type":"lanes"`) {
		t.Fatalf("board:\n%s", b)
	}
	st = e.run(t, u, "ghi chú.md", []byte("# Xin chào\n\n- một\n"))
	if st.State != StateDone || st.Created[0].Title != "ghi chú" {
		t.Fatalf("md %+v", st)
	}
}

func TestStartRefusesUnsafeAndUnknownFiles(t *testing.T) {
	e := newEnv(t, DefaultLimits)
	u := e.user(t, "a@example.com")
	if _, err := e.svc.Start(u, "x.zip", makeZip(t, entry("../x.md", "x"))); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("traversal: %v", err)
	}
	if _, err := e.svc.Start(u, "x.bin", []byte{0, 1, 2}); !errors.Is(err, ErrFormat) {
		t.Fatalf("unknown: %v", err)
	}
	lim := DefaultLimits
	lim.Upload = 10
	small := newEnv(t, lim)
	if _, err := small.svc.Start(small.user(t, "a@example.com"), "a.md", []byte(strings.Repeat("x", 11))); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("too large: %v", err)
	}
}

func TestBombFailsTheJob(t *testing.T) {
	lim := DefaultLimits
	lim.Total = 1 << 20
	e := newEnv(t, lim)
	u := e.user(t, "a@example.com")
	st := e.run(t, u, "b.zip", makeZip(t, zipEntry{name: "a.md", data: make([]byte, 3<<20)}))
	if st.State != StateFailed || st.Error != ErrBomb.Error() || len(st.Created) != 0 {
		t.Fatalf("status %+v", st)
	}
}

func TestCancelStillFinishesLinkRewriting(t *testing.T) {
	e := newEnv(t, DefaultLimits)
	u := e.user(t, "a@example.com")
	z := makeZip(t,
		entry("Export"+nid+"/Trang A"+nid+".md", "# Trang A\n\nXem [Trang B](Trang%20A%20"+nid[1:]+"/Trang%20B%20"+nid[1:]+".md)\n"),
		entry("Export"+nid+"/Trang A"+nid+"/Trang B"+nid+".md", "Quay lại [A](../Trang%20A%20"+nid[1:]+".md)\n"),
	)
	e.svc.created = func() {
		if _, err := e.svc.Cancel(u.ID); err != nil {
			t.Error(err)
		}
	}
	st := e.run(t, u, "export.zip", z)
	if st.State != StateCanceled || len(st.Created) != 1 {
		t.Fatalf("status %+v", st)
	}
	if got := e.records(t, u, st.Created[0].ID, doc.Kind.Name); strings.Contains(got, refPrefix) || !strings.Contains(got, "Trang B") {
		t.Fatalf("a cancelled import left placeholder links:\n%s", got)
	}
}

func TestJobLifecycleBusyCancelAndAuthz(t *testing.T) {
	e := newEnv(t, DefaultLimits)
	u, other := e.user(t, "a@example.com"), e.user(t, "b@example.com")
	gate := make(chan struct{})
	e.svc.gate = gate
	st, err := e.svc.Start(u, "a.md", []byte("x"))
	if err != nil || st.State != StateRunning || st.Total != 1 {
		t.Fatalf("start %+v %v", st, err)
	}
	if _, err := e.svc.Start(u, "b.md", []byte("y")); !errors.Is(err, ErrBusy) {
		t.Fatalf("second start: %v", err)
	}
	if _, err := e.svc.Status(other.ID); !errors.Is(err, ErrNoJob) {
		t.Fatalf("other status: %v", err)
	}
	if _, err := e.svc.Cancel(other.ID); !errors.Is(err, ErrNoJob) {
		t.Fatalf("other cancel: %v", err)
	}
	if _, err := e.svc.Cancel(u.ID); err != nil {
		t.Fatal(err)
	}
	close(gate)
	st, err = e.svc.Wait(context.Background(), u.ID)
	if err != nil || st.State != StateCanceled || len(st.Created) != 0 {
		t.Fatalf("after cancel %+v %v", st, err)
	}
	e.svc.gate = nil
	if st := e.run(t, u, "c.md", []byte("z")); st.State != StateDone {
		t.Fatalf("restart %+v", st)
	}
}

func noisyPNG(t *testing.T, side int) []byte {
	t.Helper()
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, side, side))
	x := uint32(2463534242)
	for i := range img.Pix {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		img.Pix[i] = byte(x)
	}
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func reasons(st Status) string {
	var b strings.Builder
	for _, s := range st.Skipped {
		b.WriteString(s.Name + ": " + s.Reason + "\n")
	}
	return b.String()
}

func TestOversizedContentIsTrimmedNotLost(t *testing.T) {
	e := newEnvFile(t, DefaultLimits, 450<<10)
	u := e.user(t, "a@example.com")
	var md strings.Builder
	md.WriteString("# Bảng lớn\n\n|" + strings.Repeat(" Cột |", 20) + "\n|" + strings.Repeat(" --- |", 20) + "\n")
	cell := strings.Repeat("chữ tiếng Việt ", 20)
	for i := range 150 {
		fmt.Fprintf(&md, "| %d %s |%s\n", i, cell, strings.Repeat(" "+cell+" |", 19))
	}
	md.WriteString("\n![một](a.png)\n\n![hai](b.png)\n\n![ba](c.png)\n")
	img := noisyPNG(t, 140)
	if int64(len(img)) > DefaultLimits.Image || len(img) < 50<<10 {
		t.Fatalf("fixture image is %d bytes", len(img))
	}
	z := makeZip(t, entry("lớn.md", md.String()), zipEntry{name: "a.png", data: img}, zipEntry{name: "b.png", data: img}, zipEntry{name: "c.png", data: img})
	st := e.run(t, u, "lon.zip", z)
	if st.State != StateDone || len(st.Created) != 1 {
		t.Fatalf("status %+v\n%s", st, reasons(st))
	}
	recs := e.records(t, u, st.Created[0].ID, doc.Kind.Name)
	if !strings.Contains(recs, `"table"`) || !strings.Contains(recs, "Bảng lớn") || !strings.Contains(recs, "data:image/png") {
		t.Fatalf("content lost:\n%.2000s", recs)
	}
	why := reasons(st)
	for _, want := range []string{"bảng lớn hơn 100 hàng", "bảng quá lớn", "ảnh bị bỏ vì tài liệu vượt dung lượng"} {
		if !strings.Contains(why, want) {
			t.Errorf("no %q in skipped:\n%s", want, why)
		}
	}
}

func TestCSVTabNamesWithMarkupSurvive(t *testing.T) {
	e := newEnv(t, DefaultLimits)
	u := e.user(t, "a@example.com")
	st := e.run(t, u, "Q&A <1>.csv", []byte("Hỏi,Đáp\nA,B\n"))
	if st.State != StateDone || len(st.Created) != 1 {
		t.Fatalf("status %+v\n%s", st, reasons(st))
	}
	if sh := e.records(t, u, st.Created[0].ID, sheet.Kind.Name); !strings.Contains(sh, "Hỏi") {
		t.Fatalf("sheet:\n%s", sh)
	}
}

func TestPagesPerImportAreCapped(t *testing.T) {
	lim := DefaultLimits
	lim.Pages = 1
	e := newEnv(t, lim)
	u := e.user(t, "a@example.com")
	st := e.run(t, u, "two.zip", makeZip(t, entry("a.md", "a"), entry("b.md", "b")))
	if st.State != StateDone || len(st.Created) != 1 || !strings.Contains(reasons(st), "b.md: tối đa 1 trang") {
		t.Fatalf("status %+v", st)
	}
}
