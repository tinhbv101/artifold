package archive

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"teampages/internal/db"
)

type entry struct {
	h    tar.Header
	body []byte
}

func readEntries(t *testing.T, file string) []entry {
	t.Helper()
	f, err := os.Open(file)
	must(t, err)
	defer f.Close()
	gz, err := gzip.NewReader(f)
	must(t, err)
	var out []entry
	for tr := tar.NewReader(gz); ; {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out
		}
		must(t, err)
		b, err := io.ReadAll(tr)
		must(t, err)
		out = append(out, entry{*h, b})
	}
}

func writeEntries(t *testing.T, file string, list []entry) {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	for _, e := range list {
		e.h.Size, e.h.PAXRecords, e.h.Format = int64(len(e.body)), nil, tar.FormatUnknown
		must(t, tw.WriteHeader(&e.h))
		_, err := tw.Write(e.body)
		must(t, err)
	}
	must(t, errors.Join(tw.Close(), gz.Close()))
	must(t, os.WriteFile(file, b.Bytes(), 0o600))
}

func plenty(string) (uint64, uint64, error) { return 1 << 40, 1 << 41, nil }

type checkEnv struct {
	*Checker
	file   string
	live   *sql.DB
	alerts *[]string
}

func newCheckEnv(t *testing.T) checkEnv {
	t.Helper()
	dataDir, run := seedData(t)
	live, err := db.Open(filepath.Join(dataDir, "app.db"))
	must(t, err)
	t.Cleanup(func() { live.Close() })
	page := filepath.Join(dataDir, "pages", "p1")
	must(t, os.MkdirAll(filepath.Join(page, "attachments"), 0o755))
	must(t, os.WriteFile(filepath.Join(page, "attachments", "7"), []byte("tep"), 0o644))
	must(t, os.MkdirAll(filepath.Join(page, "form-files"), 0o755))
	must(t, os.WriteFile(filepath.Join(page, "form-files", "ab"), []byte("tep!"), 0o644))
	for _, q := range []string{
		`INSERT INTO page_versions(page_id, version, created_by, created_at, size_bytes) VALUES ('p1', 1, 1, 0, 16)`,
		`INSERT INTO attachments(id, page_id, uploader_id, name, size, content_type, created_at) VALUES (7, 'p1', 1, 'a.txt', 3, 'text/plain', 0)`,
		`INSERT INTO form_files(id, form_id, field_id, uploader_id, name, size, content_type, created_at, claimed_at) VALUES ('ab', 'p1', 'q', 1, 'a.txt', 4, 'text/plain', 0, 0)`,
	} {
		_, err := live.Exec(q)
		must(t, err)
	}
	must(t, run())
	alerts := &[]string{}
	c := NewChecker(Runner{DB: live, DataDir: dataDir, Dir: filepath.Join(dataDir, "backups")}, plenty,
		func(_, text string) bool { *alerts = append(*alerts, text); return true })
	return checkEnv{c, filepath.Join(c.Dir, "backup-20260501-030000.tar.gz"), live, alerts}
}

func (e checkEnv) run(t *testing.T) CheckStatus {
	t.Helper()
	before, err := os.ReadDir(e.DataDir)
	must(t, err)
	e.check(context.Background())
	after, err := os.ReadDir(e.DataDir)
	must(t, err)
	if len(before) != len(after) {
		t.Fatalf("the data dir changed: %v -> %v", before, after)
	}
	if _, err := os.Stat(filepath.Join(e.Dir, checkDir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the temporary folder stays: %v", err)
	}
	return e.Status(time.Now())
}

func (e checkEnv) wantBroken(t *testing.T, code string) {
	t.Helper()
	s := e.run(t)
	if s.Last == nil || s.Last.Code != code || s.Skipped != nil {
		t.Fatalf("last = %+v, skipped = %+v, want %s", s.Last, s.Skipped, code)
	}
}

func TestCheckPassesAGoodBackup(t *testing.T) {
	e := newCheckEnv(t)
	st, err := os.Stat(e.file)
	must(t, err)
	s := e.run(t)
	if s.Last == nil || s.Last.Code != CheckOK || s.Last.Bytes != st.Size() || s.Last.Backup != filepath.Base(e.file) || s.Last.At.IsZero() || s.Last.Took <= 0 {
		t.Fatalf("last = %+v skipped = %+v", s.Last, s.Skipped)
	}
	if len(*e.alerts) != 0 || s.Stale {
		t.Fatalf("alerts = %v", *e.alerts)
	}
}

func TestCheckFindsACutOffArchive(t *testing.T) {
	for name, left := range map[string]func(size int64) int64{
		"empty":     func(int64) int64 { return 0 },
		"header":    func(int64) int64 { return 5 },
		"half":      func(size int64) int64 { return size / 2 },
		"trailer":   func(size int64) int64 { return size - 4 },
		"last byte": func(size int64) int64 { return size - 1 },
	} {
		t.Run(name, func(t *testing.T) {
			e := newCheckEnv(t)
			st, err := os.Stat(e.file)
			must(t, err)
			must(t, os.Truncate(e.file, left(st.Size())))
			e.wantBroken(t, CheckArchive)
		})
	}
}

func TestCheckFindsAFlippedChecksum(t *testing.T) {
	e := newCheckEnv(t)
	b, err := os.ReadFile(e.file)
	must(t, err)
	b[len(b)-6] ^= 0xff
	must(t, os.WriteFile(e.file, b, 0o600))
	e.wantBroken(t, CheckArchive)
}

func (e checkEnv) rewrite(t *testing.T, change func([]entry) []entry) {
	t.Helper()
	writeEntries(t, e.file, change(readEntries(t, e.file)))
}

func editDB(t *testing.T, queries ...string) func([]entry) []entry {
	return func(list []entry) []entry {
		p := filepath.Join(t.TempDir(), "x.db")
		must(t, os.WriteFile(p, list[0].body, 0o600))
		d, err := sql.Open("sqlite", p)
		must(t, err)
		for _, q := range queries {
			_, err := d.Exec(q)
			must(t, err)
		}
		must(t, d.Close())
		list[0].body, err = os.ReadFile(p)
		must(t, err)
		return list
	}
}

func TestCheckFindsABrokenDatabase(t *testing.T) {
	for _, object := range []string{"page_versions", "api_keys_user_id"} {
		t.Run("corrupted page of "+object, func(t *testing.T) {
			e := newCheckEnv(t)
			e.rewrite(t, func(list []entry) []entry {
				p := filepath.Join(t.TempDir(), "x.db")
				must(t, os.WriteFile(p, list[0].body, 0o600))
				d, err := sql.Open("sqlite", p)
				must(t, err)
				var root, size int
				must(t, d.QueryRow(`SELECT rootpage, (SELECT page_size FROM pragma_page_size()) FROM sqlite_master WHERE name = ?`, object).Scan(&root, &size))
				must(t, d.Close())
				for i := (root - 1) * size; i < root*size; i++ {
					list[0].body[i] = 0xa5
				}
				return list
			})
			e.wantBroken(t, CheckDatabase)
		})
	}
	t.Run("cut", func(t *testing.T) {
		e := newCheckEnv(t)
		e.rewrite(t, func(list []entry) []entry { list[0].body = list[0].body[:len(list[0].body)/2]; return list })
		e.wantBroken(t, CheckDatabase)
	})
	t.Run("empty", func(t *testing.T) {
		e := newCheckEnv(t)
		e.rewrite(t, func(list []entry) []entry { list[0].body = nil; return list })
		e.wantBroken(t, CheckDatabase)
	})
	t.Run("negative schema version", func(t *testing.T) {
		e := newCheckEnv(t)
		e.rewrite(t, editDB(t, `PRAGMA user_version = -3`))
		e.wantBroken(t, CheckDatabase)
	})
	t.Run("missing", func(t *testing.T) {
		e := newCheckEnv(t)
		e.rewrite(t, func(list []entry) []entry { return list[1:] })
		e.wantBroken(t, CheckArchive)
	})
	t.Run("twice", func(t *testing.T) {
		e := newCheckEnv(t)
		e.rewrite(t, func(list []entry) []entry { return append(list, list[0]) })
		e.wantBroken(t, CheckArchive)
	})
	t.Run("foreign keys", func(t *testing.T) {
		e := newCheckEnv(t)
		e.rewrite(t, editDB(t, `INSERT INTO page_versions(page_id, version, created_by, created_at, size_bytes) VALUES ('gone', 1, 1, 0, 0)`))
		e.wantBroken(t, CheckForeignKeys)
	})
	t.Run("made by a newer program", func(t *testing.T) {
		e := newCheckEnv(t)
		e.rewrite(t, editDB(t, `PRAGMA user_version = 100000`))
		e.wantBroken(t, CheckMigrate)
	})
	t.Run("migration fails", func(t *testing.T) {
		e := newCheckEnv(t)
		e.rewrite(t, editDB(t, `PRAGMA user_version = 1`))
		e.wantBroken(t, CheckMigrate)
	})
}

func TestCheckMigratesAnOlderBackup(t *testing.T) {
	schema, err := os.ReadFile("../db/schema.sql")
	must(t, err)
	e := newCheckEnv(t)
	e.rewrite(t, func(list []entry) []entry {
		p := filepath.Join(t.TempDir(), "old.db")
		d, err := sql.Open("sqlite", p)
		must(t, err)
		for _, q := range []string{string(schema), `PRAGMA user_version = 1`,
			`INSERT INTO users(id, email, created_at) VALUES (1, 'a@example.test', 0)`,
			`INSERT INTO pages(id, owner_id, title, current_version, created_at, updated_at) VALUES ('p1', 1, 'Trang', 1, 0, 0)`,
			`INSERT INTO page_versions(page_id, version, created_by, created_at, size_bytes) VALUES ('p1', 1, 1, 0, 16)`} {
			_, err := d.Exec(q)
			must(t, err)
		}
		must(t, d.Close())
		list[0].body, err = os.ReadFile(p)
		must(t, err)
		return list
	})
	if s := e.run(t); s.Last == nil || s.Last.Code != CheckOK {
		t.Fatalf("last = %+v skipped = %+v", s.Last, s.Skipped)
	}
}

func without(part string) func([]entry) []entry {
	return func(list []entry) []entry {
		var out []entry
		for _, e := range list {
			if !strings.Contains(e.h.Name, part) {
				out = append(out, e)
			}
		}
		return out
	}
}

func TestCheckFindsMissingFiles(t *testing.T) {
	for _, part := range []string{"index.html", "pages/p1/1/", "attachments/7", "form-files/ab"} {
		t.Run(part, func(t *testing.T) {
			e := newCheckEnv(t)
			e.rewrite(t, without(part))
			e.wantBroken(t, CheckFiles)
			if n := e.Status(time.Now()).Last.Missing; n != 1 {
				t.Fatalf("missing = %d", n)
			}
		})
	}
	t.Run("page deleted since", func(t *testing.T) {
		e := newCheckEnv(t)
		e.rewrite(t, without("pages/p1"))
		_, err := e.live.Exec(`DELETE FROM pages WHERE id = 'p1'`)
		must(t, err)
		if s := e.run(t); s.Last == nil || s.Last.Code != CheckOK {
			t.Fatalf("last = %+v", s.Last)
		}
	})
}

func TestCheckRefusesUnsafeEntries(t *testing.T) {
	for name, h := range map[string]tar.Header{
		"leaves the folder": {Typeflag: tar.TypeReg, Name: "pages/../../escaped", Mode: 0o644},
		"absolute":          {Typeflag: tar.TypeReg, Name: "/pages/escaped", Mode: 0o644},
		"unknown place":     {Typeflag: tar.TypeReg, Name: "etc/escaped", Mode: 0o644},
		"symbolic link":     {Typeflag: tar.TypeSymlink, Name: "pages/p1/1/l", Linkname: "/etc/passwd"},
		"hard link":         {Typeflag: tar.TypeLink, Name: "pages/p1/1/l", Linkname: "app.db"},
		"database link":     {Typeflag: tar.TypeSymlink, Name: "app.db", Linkname: "../../app.db"},
		"device":            {Typeflag: tar.TypeChar, Name: "pages/p1/1/d"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newCheckEnv(t)
			e.rewrite(t, func(list []entry) []entry { return append([]entry{{h: h}}, list...) })
			e.wantBroken(t, CheckUnsafe)
			if found, _ := filepath.Glob(filepath.Join(e.DataDir, "*escaped*")); len(found) != 0 {
				t.Fatalf("written outside: %v", found)
			}
		})
	}
}

func TestCheckRefusesASizeTheArchiveCannotHold(t *testing.T) {
	e := newCheckEnv(t)
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	must(t, tar.NewWriter(gz).WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: "app.db", Mode: 0o600, Size: 1 << 50}))
	must(t, gz.Close())
	must(t, os.WriteFile(e.file, b.Bytes(), 0o600))
	e.wantBroken(t, CheckArchive)
}

func TestCheckThatCannotRunIsNotABrokenBackup(t *testing.T) {
	e := newCheckEnv(t)
	e.rewrite(t, without("index.html"))
	e.wantBroken(t, CheckFiles)
	sent := len(*e.alerts)

	e.statfs = func(string) (uint64, uint64, error) { return 11 << 20, 100 << 20, nil }
	s := e.run(t)
	if s.Skipped == nil || s.Skipped.Code != CheckNoDisk || s.Last == nil || s.Last.Code != CheckFiles || !contains(s.Causes(), CheckFiles) {
		t.Fatalf("no disk: last = %+v skipped = %+v", s.Last, s.Skipped)
	}
	must(t, os.Remove(e.file))
	e.statfs = plenty
	if s = e.run(t); s.Skipped == nil || s.Skipped.Code != CheckNoBackup {
		t.Fatalf("no backup: skipped = %+v", s.Skipped)
	}
	if len(*e.alerts) != sent {
		t.Fatalf("a check that could not run alerted: %v", *e.alerts)
	}

	e = newCheckEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	e.check(ctx)
	if s := e.Status(time.Now()); s.Last != nil || s.Skipped != nil || s.Running {
		t.Fatalf("a stopped check left a result: %+v", s)
	}
	ctx, cancel = context.WithDeadline(context.Background(), time.Unix(0, 0))
	defer cancel()
	e.check(ctx)
	if s := e.Status(time.Now()); s.Last != nil || s.Skipped == nil || s.Skipped.Code != CheckTimeout {
		t.Fatalf("a slow check: %+v", s.Skipped)
	}
}

func contains(list []string, want string) bool {
	return strings.Contains(strings.Join(list, ","), want)
}

func (e checkEnv) fresh(t *testing.T) {
	t.Helper()
	now := time.Now()
	must(t, os.Chtimes(e.file, now, now))
}

func TestOneAlertPerCauseUntilAGoodCheck(t *testing.T) {
	e := newCheckEnv(t)
	good, err := os.ReadFile(e.file)
	must(t, err)
	step := func(want int, change func([]entry) []entry) {
		t.Helper()
		must(t, os.WriteFile(e.file, good, 0o600))
		if change != nil {
			e.rewrite(t, change)
		}
		e.fresh(t)
		e.run(t)
		if len(*e.alerts) != want {
			t.Fatalf("alerts = %d %v, want %d", len(*e.alerts), *e.alerts, want)
		}
	}
	bad := without("index.html")
	step(1, bad)
	step(1, bad)
	reopened := NewChecker(e.Runner, plenty, func(_, text string) bool { *e.alerts = append(*e.alerts, text); return true })
	if s := reopened.Status(time.Now()); s.Last == nil || s.Last.Code != CheckFiles || !contains(s.Causes(), CheckFiles) {
		t.Fatalf("the result is lost on restart: %+v", s.Last)
	}
	e.Checker = reopened
	step(1, bad)
	step(2, editDB(t, `PRAGMA user_version = 100000`))
	step(2, nil)
	if c := e.Status(time.Now()).Causes(); len(c) != 0 {
		t.Fatalf("causes after a good check = %v", c)
	}
	step(3, bad)
}

func TestStaleCountsFromTheQuietHour(t *testing.T) {
	at := func(day, h, m int) time.Time { return time.Date(2026, 5, day, h, m, 0, 0, time.Local) }
	dir := t.TempDir()
	c := NewChecker(Runner{Dir: dir}, plenty, func(string, string) bool { return true })
	c.started = at(10, 9, 0)
	if c.Status(at(10, 12, 0)).Stale || c.Status(at(11, 4, 59)).Stale {
		t.Fatal("a new server is late before its first backup is due")
	}
	if !c.Status(at(11, 5, 0)).Stale {
		t.Fatal("no backup after the first quiet hour")
	}
	p := filepath.Join(dir, "backup-20260511-030000.tar.gz")
	must(t, os.WriteFile(p, nil, 0o600))
	must(t, os.Chtimes(p, at(11, 3, 40), at(11, 3, 40)))
	for _, tt := range []struct {
		now  time.Time
		want bool
	}{{at(11, 5, 0), false}, {at(12, 2, 59), false}, {at(12, 4, 59), false}, {at(12, 5, 0), true}, {at(20, 1, 0), true}} {
		if got := c.Status(tt.now).Stale; got != tt.want {
			t.Errorf("%s: stale = %v", tt.now, got)
		}
	}
	n := 0
	c.alert = func(string, string) bool { n++; return true }
	c.Watch(at(12, 6, 0))
	c.Watch(at(13, 6, 0))
	if n != 1 {
		t.Fatalf("late backup alerted %d times", n)
	}
	must(t, os.Chtimes(p, at(14, 3, 10), at(14, 3, 10)))
	c.Watch(at(14, 6, 0))
	c.Watch(at(15, 6, 0))
	if n != 2 {
		t.Fatalf("a new delay alerted %d times in all", n)
	}
}

func TestSlotSkipsADayWithoutTheQuietHour(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Helsinki")
	if err != nil {
		t.Skip(err)
	}
	if got := lastSlot(time.Date(2026, 3, 29, 12, 0, 0, 0, loc)); got.Day() != 28 || got.Hour() != QuietHour {
		t.Fatalf("slot = %v", got)
	}
}

func TestWorkerRunsOnRequestAndClearsACrashLeftover(t *testing.T) {
	e := newCheckEnv(t)
	left := filepath.Join(e.Dir, checkDir)
	must(t, os.MkdirAll(left, 0o700))
	must(t, os.WriteFile(filepath.Join(left, "app.db"), []byte("old"), 0o600))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.Work(ctx); close(done) }()
	waitFor(t, func() bool { _, err := os.Stat(left); return errors.Is(err, os.ErrNotExist) })
	for range 5 {
		e.Request()
	}
	if !e.Status(time.Now()).Running {
		t.Fatal("a requested check is not shown as running")
	}
	waitFor(t, func() bool { return !e.Status(time.Now()).Running })
	if s := e.Status(time.Now()); s.Last == nil || s.Last.Code != CheckOK {
		t.Fatalf("last = %+v", s.Last)
	}
	cancel()
	<-done
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("timed out")
		}
	}
}
