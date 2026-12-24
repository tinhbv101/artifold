package archive

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"teampages/internal/db"
)

func seedData(t *testing.T) (string, func() error) {
	t.Helper()
	dataDir := t.TempDir()
	d, err := db.Open(filepath.Join(dataDir, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	for _, q := range []string{
		`INSERT INTO users(id, email, created_at) VALUES (1, 'a@example.test', 0)`,
		`INSERT INTO pages(id, owner_id, title, current_version, created_at, updated_at) VALUES ('p1', 1, 'Trang', 1, 0, 0)`,
	} {
		if _, err := d.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	page := filepath.Join(dataDir, "pages", "p1", "1", "css")
	if err := os.MkdirAll(page, 0o755); err != nil {
		t.Fatal(err)
	}
	must(t, os.WriteFile(filepath.Join(page, "a.css"), []byte("body{}"), 0o644))
	must(t, os.WriteFile(filepath.Join(dataDir, "pages", "p1", "1", "index.html"), []byte("<h1>x</h1>"), 0o644))
	must(t, os.MkdirAll(filepath.Join(dataDir, "pages", "p1", "thumbs"), 0o755))
	must(t, os.WriteFile(filepath.Join(dataDir, "pages", "p1", "thumbs", "live.jpg"), []byte("jpg"), 0o644))
	r := Runner{DB: d, DataDir: dataDir, Dir: filepath.Join(dataDir, "backups")}
	return dataDir, func() error {
		_, err := r.Run(context.Background(), time.Date(2026, 5, 1, 3, 0, 0, 0, time.UTC))
		return err
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func untar(t *testing.T, src, dst string) {
	t.Helper()
	f, err := os.Open(src)
	must(t, err)
	defer f.Close()
	gz, err := gzip.NewReader(f)
	must(t, err)
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return
		}
		must(t, err)
		if strings.Contains(h.Name, "..") {
			t.Fatalf("unsafe entry %q", h.Name)
		}
		p := filepath.Join(dst, filepath.FromSlash(h.Name))
		if h.Typeflag == tar.TypeDir {
			must(t, os.MkdirAll(p, 0o755))
			continue
		}
		must(t, os.MkdirAll(filepath.Dir(p), 0o755))
		b, err := io.ReadAll(tr)
		must(t, err)
		must(t, os.WriteFile(p, b, 0o600))
	}
}

func TestBackupRestoresIntoFreshDataDir(t *testing.T) {
	dataDir, run := seedData(t)
	must(t, run())
	list, err := List(filepath.Join(dataDir, "backups"))
	must(t, err)
	if len(list) != 1 || list[0].Name != "backup-20260501-030000.tar.gz" || list[0].Bytes == 0 {
		t.Fatalf("list = %+v", list)
	}
	leftovers, _ := filepath.Glob(filepath.Join(dataDir, "backups", ".*"))
	if len(leftovers) != 0 {
		t.Fatalf("temp files left: %v", leftovers)
	}

	fresh := t.TempDir()
	untar(t, filepath.Join(dataDir, "backups", list[0].Name), fresh)
	if _, err := os.Stat(filepath.Join(fresh, "backups")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("backup holds the backups dir: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(fresh, "pages", "p1", "1", "css", "a.css"))
	if err != nil || string(b) != "body{}" {
		t.Fatalf("restored file = %q %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(fresh, "pages", "p1", "thumbs")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("backup holds thumbnails: %v", err)
	}
	d, err := db.Open(filepath.Join(fresh, "app.db"))
	must(t, err)
	defer d.Close()
	var title string
	must(t, d.QueryRow(`SELECT title FROM pages WHERE id = 'p1'`).Scan(&title))
	if title != "Trang" {
		t.Fatalf("title = %q", title)
	}
}

func TestBackupWhileFilesArrive(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "pages")
	files := filepath.Join(dir, "p1", "form-files")
	for _, p := range []string{"form-files/.upload-1", "form-files/sent", "attachments/.upload-2", "1/.upload-3", "1/attachments/.upload-4"} {
		p = filepath.Join(dir, "p1", p)
		must(t, os.MkdirAll(filepath.Dir(p), 0o755))
		must(t, os.WriteFile(p, []byte("x"), 0o600))
	}
	out := filepath.Join(t.TempDir(), "b.tar.gz")
	f, err := os.Create(out)
	must(t, err)
	must(t, errors.Join(writeTarGz(f, filepath.Join(files, "sent"), dir), f.Close()))
	fresh := t.TempDir()
	untar(t, out, fresh)
	for p, want := range map[string]bool{"form-files/.upload-1": false, "form-files/sent": true, "attachments/.upload-2": false, "1/.upload-3": true, "1/attachments/.upload-4": true} {
		if _, err := os.Stat(filepath.Join(fresh, "pages", "p1", p)); (err == nil) != want {
			t.Errorf("%s in the backup: %v, want %v", p, err == nil, want)
		}
	}
}

func TestBackupTakesAFileAsLongAsItWasWhenOpened(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f")
	must(t, os.WriteFile(p, []byte("0123"), 0o600))
	st, err := os.Stat(p)
	must(t, err)
	for body, ok := range map[string]bool{"0123456789": true, "0123": true, "01": false} {
		tw := tar.NewWriter(io.Discard)
		err := errors.Join(writeEntry(tw, "f", st, strings.NewReader(body)), tw.Close())
		if (err == nil) != ok {
			t.Errorf("4 bytes when opened, %d when read: %v", len(body), err)
		}
	}
}

func TestRotateKeepsNewest(t *testing.T) {
	dir := t.TempDir()
	for i := 1; i <= Keep+3; i++ {
		name := filepath.Join(dir, "backup-202601"+twoDigits(i)+"-030000.tar.gz")
		must(t, os.WriteFile(name, []byte("x"), 0o600))
	}
	must(t, os.WriteFile(filepath.Join(dir, "notes.txt"), nil, 0o600))
	must(t, Rotate(dir))
	list, err := List(dir)
	must(t, err)
	if len(list) != Keep || list[0].Name != "backup-20260104-030000.tar.gz" || list[Keep-1].Name != "backup-20260117-030000.tar.gz" {
		t.Fatalf("kept = %+v", list)
	}
	if _, err := os.Stat(filepath.Join(dir, "notes.txt")); err != nil {
		t.Fatal("rotation removed a foreign file")
	}
}

func twoDigits(i int) string { return string([]byte{byte('0' + i/10), byte('0' + i%10)}) }

func TestDueOncePerDayAtQuietHour(t *testing.T) {
	dir := t.TempDir()
	r := Runner{Dir: dir}
	at := func(h int) time.Time { return time.Date(2026, 5, 1, h, 30, 0, 0, time.Local) }
	if r.Due(at(QuietHour + 1)) {
		t.Fatal("due outside the quiet hour")
	}
	if !r.Due(at(QuietHour)) {
		t.Fatal("not due with no backup")
	}
	p := filepath.Join(dir, "backup-20260501-030000.tar.gz")
	must(t, os.WriteFile(p, nil, 0o600))
	must(t, os.Chtimes(p, at(QuietHour), at(QuietHour)))
	if r.Due(at(QuietHour).Add(10 * time.Minute)) {
		t.Fatal("due twice in one day")
	}
	if !r.Due(at(QuietHour).Add(24 * time.Hour)) {
		t.Fatal("not due the next day")
	}
}

func TestRunUploadsToS3(t *testing.T) {
	var gotPath, gotAuth, gotSHA string
	var gotBody []byte
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAuth, gotSHA = r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("X-Amz-Content-Sha256")
		gotBody, _ = io.ReadAll(r.Body)
		if r.Method != http.MethodPut {
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()
	dataDir, _ := seedData(t)
	d, err := db.Open(filepath.Join(dataDir, "app.db"))
	must(t, err)
	defer d.Close()
	r := Runner{DB: d, DataDir: dataDir, Dir: filepath.Join(dataDir, "backups"), Client: srv.Client(),
		S3: S3Config{Endpoint: srv.URL, Bucket: "bk", KeyID: "AKID", Secret: "s", Region: "auto"}}
	b, err := r.Run(context.Background(), time.Date(2026, 5, 1, 3, 0, 0, 0, time.UTC))
	must(t, err)
	sum := sha256.Sum256(gotBody)
	if gotPath != "/bk/"+b.Name || !strings.HasPrefix(gotAuth, "AWS4-HMAC-SHA256 Credential=AKID/") ||
		gotSHA != hex.EncodeToString(sum[:]) || int64(len(gotBody)) != b.Bytes || !b.Uploaded {
		t.Fatalf("upload: %s %s %s %d %+v", gotPath, gotAuth, gotSHA, len(gotBody), b)
	}
}

func TestRunReportsUploadFailure(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	dataDir, _ := seedData(t)
	d, err := db.Open(filepath.Join(dataDir, "app.db"))
	must(t, err)
	defer d.Close()
	r := Runner{DB: d, DataDir: dataDir, Dir: filepath.Join(dataDir, "backups"), Client: srv.Client(),
		S3: S3Config{Endpoint: srv.URL, Bucket: "bk", KeyID: "AKID", Secret: "s", Region: "auto"}}
	b, err := r.Run(context.Background(), time.Date(2026, 5, 1, 3, 0, 0, 0, time.UTC))
	if !errors.Is(err, ErrUpload) || b.Name == "" || b.Uploaded {
		t.Fatalf("run = %+v %v", b, err)
	}
}
