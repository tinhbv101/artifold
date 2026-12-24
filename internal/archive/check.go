package archive

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"teampages/internal/db"
)

// Codes of a Check: CheckOK, then what is wrong with the backup, then why a check could not run.
const (
	CheckOK = "ok"

	CheckArchive     = "archive"
	CheckUnsafe      = "unsafe"
	CheckDatabase    = "database"
	CheckForeignKeys = "foreign_keys"
	CheckMigrate     = "migrate"
	CheckFiles       = "files"

	CheckNoBackup = "no_backup"
	CheckNoDisk   = "no_disk"
	CheckTimeout  = "timeout"
	CheckFailed   = "failed"
)

const (
	checkDir     = ".check"
	checkTimeout = 2 * time.Hour
	dbName       = "app.db"
	maxDeflate   = 1100
	maxReserve   = 1 << 30
)

// Check is one attempt to restore a backup; Missing counts the versions, attachments and files of form answers without their files.
type Check struct {
	Backup   string
	BackupAt time.Time
	At       time.Time
	Took     time.Duration
	Bytes    int64
	Code     string
	Missing  int
}

func (c Check) ran() bool {
	switch c.Code {
	case CheckNoBackup, CheckNoDisk, CheckTimeout, CheckFailed:
		return false
	}
	return true
}

type checkError struct {
	code    string
	missing int
	err     error
}

func (e *checkError) Error() string { return e.code + ": " + e.err.Error() }
func (e *checkError) Unwrap() error { return e.err }

func broken(code string, err error) error {
	if err == nil {
		return nil
	}
	return &checkError{code: code, err: err}
}

func checkCode(err error) (code string, missing int) {
	var se *sqlite.Error
	var ce *checkError
	switch {
	case err == nil:
		return CheckOK, 0
	case errors.Is(err, context.DeadlineExceeded):
		return CheckTimeout, 0
	case errors.Is(err, syscall.ENOSPC):
		return CheckNoDisk, 0
	case errors.As(err, &se) && se.Code() != sqlite3.SQLITE_IOERR_SHORT_READ:
		switch se.Code() & 0xff {
		case sqlite3.SQLITE_FULL:
			return CheckNoDisk, 0
		case sqlite3.SQLITE_IOERR, sqlite3.SQLITE_CANTOPEN, sqlite3.SQLITE_NOMEM:
			return CheckFailed, 0
		}
	}
	if errors.As(err, &ce) {
		return ce.code, ce.missing
	}
	return CheckFailed, 0
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (r ctxReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

type tempWriter struct {
	w   io.Writer
	err error
}

func (w *tempWriter) Write(p []byte) (int, error) {
	n, err := w.w.Write(p)
	w.err = err
	return n, err
}

// verify restores b into the check folder and removes the folder again; only the database is written, pages are read through.
func (c *Checker) verify(ctx context.Context, b Backup) (err error) {
	dir := filepath.Join(c.Dir, checkDir)
	if err := errors.Join(os.RemoveAll(dir), os.Mkdir(dir, 0o700)); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
	dbFile := filepath.Join(dir, dbName)
	sizes, err := c.unpack(ctx, b, dbFile)
	if err != nil {
		return err
	}
	if err := inspect(ctx, dbFile); err != nil {
		return err
	}
	d, err := db.Open(dbFile)
	if err != nil {
		return broken(CheckMigrate, err)
	}
	defer d.Close()
	var got, want int
	if err := d.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&got); err != nil {
		return broken(CheckMigrate, err)
	}
	if err := c.DB.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&want); err != nil {
		return err
	}
	if got != want {
		return broken(CheckMigrate, fmt.Errorf("schema version %d, want %d", got, want))
	}
	if err := foreignKeys(ctx, d); err != nil {
		return err
	}
	return c.compare(ctx, d, sizes)
}

func (c *Checker) unpack(ctx context.Context, b Backup, dbFile string) (map[string]int64, error) {
	f, err := os.Open(filepath.Join(c.Dir, b.Name))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(ctxReader{ctx, f})
	if err != nil {
		return nil, broken(CheckArchive, err)
	}
	limit := b.Bytes*maxDeflate + 1<<20
	sizes := map[string]int64{}
	var total int64
	hasDB := false
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, broken(CheckArchive, err)
		}
		if !safeEntry(h) {
			return nil, broken(CheckUnsafe, fmt.Errorf("entry %q of type %q", h.Name, h.Typeflag))
		}
		if h.Size > limit-total {
			return nil, broken(CheckArchive, fmt.Errorf("entry %q claims %d bytes", h.Name, h.Size))
		}
		total += h.Size
		if h.Name != dbName {
			if _, err := io.Copy(io.Discard, tr); err != nil {
				return nil, broken(CheckArchive, err)
			}
			if key := sizeKey(h.Name); key != "" {
				sizes[key] += h.Size
			}
			continue
		}
		if hasDB {
			return nil, broken(CheckArchive, errors.New("two databases"))
		}
		hasDB = true
		if err := c.writeDB(tr, h.Size, dbFile); err != nil {
			return nil, err
		}
	}
	if _, err := io.Copy(io.Discard, gz); err != nil {
		return nil, broken(CheckArchive, err)
	}
	if !hasDB {
		return nil, broken(CheckArchive, errors.New("no database"))
	}
	return sizes, nil
}

func safeEntry(h *tar.Header) bool {
	if h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeDir {
		return false
	}
	name := strings.TrimSuffix(h.Name, "/")
	if !filepath.IsLocal(name) || path.Clean(name) != name {
		return false
	}
	return h.Name == dbName && h.Typeflag == tar.TypeReg || name == "pages" || strings.HasPrefix(name, "pages/")
}

func sizeKey(name string) string {
	p := strings.Split(strings.TrimSuffix(name, "/"), "/")
	switch {
	case len(p) < 3:
		return ""
	case p[2] != "attachments" && p[2] != "form-files":
		return p[1] + "/" + p[2]
	case len(p) == 4:
		return p[1] + "/" + p[2] + "/" + p[3]
	}
	return ""
}

func (c *Checker) writeDB(r io.Reader, size int64, dbFile string) error {
	free, total, err := c.statfs(c.Dir)
	if err != nil {
		return err
	}
	if need := uint64(size)*2 + min(total/10, maxReserve); free < need {
		return broken(CheckNoDisk, fmt.Errorf("%d bytes free, %d needed", free, need))
	}
	f, err := os.OpenFile(dbFile, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	w := &tempWriter{w: f}
	_, err = io.Copy(w, r)
	if err = errors.Join(err, f.Close()); err != nil && w.err == nil {
		return broken(CheckArchive, err)
	}
	return err
}

func inspect(ctx context.Context, dbFile string) error {
	d, err := sql.Open("sqlite", dbFile+"?_pragma=query_only(1)")
	if err != nil {
		return err
	}
	defer d.Close()
	var version int
	var result string
	if err := d.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
		return broken(CheckDatabase, err)
	}
	if version <= 0 {
		return broken(CheckDatabase, fmt.Errorf("schema version %d", version))
	}
	if err := d.QueryRowContext(ctx, `PRAGMA integrity_check(1)`).Scan(&result); err != nil {
		return broken(CheckDatabase, err)
	}
	if result != "ok" {
		return broken(CheckDatabase, errors.New(result))
	}
	return foreignKeys(ctx, d)
}

func foreignKeys(ctx context.Context, d *sql.DB) error {
	var table string
	var row sql.NullInt64
	var parent string
	var key int
	err := d.QueryRowContext(ctx, `PRAGMA foreign_key_check`).Scan(&table, &row, &parent, &key)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return broken(CheckDatabase, err)
	}
	return broken(CheckForeignKeys, fmt.Errorf("%s row %d has no %s", table, row.Int64, parent))
}

const storedSQL = `SELECT page_id || '/' || version, size_bytes FROM page_versions
	UNION ALL SELECT page_id || '/attachments/' || id, size FROM attachments
	UNION ALL SELECT form_id || '/form-files/' || id, size FROM form_files WHERE claimed_at IS NOT NULL`

func eachStored(ctx context.Context, d *sql.DB, fn func(key string, size int64)) error {
	rows, err := d.QueryContext(ctx, storedSQL)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var size int64
		if err := rows.Scan(&key, &size); err != nil {
			return err
		}
		fn(key, size)
	}
	return rows.Err()
}

// compare reports stored files the archive lacks, except those deleted since: a page can go away while its backup is written.
func (c *Checker) compare(ctx context.Context, d *sql.DB, sizes map[string]int64) error {
	missing := map[string]bool{}
	if err := eachStored(ctx, d, func(key string, size int64) {
		if got, ok := sizes[key]; !ok || got != size {
			missing[key] = true
		}
	}); err != nil {
		return broken(CheckDatabase, err)
	}
	if len(missing) == 0 {
		return nil
	}
	n, first := 0, ""
	if err := eachStored(ctx, c.DB, func(key string, _ int64) {
		if missing[key] {
			n++
			first = key
		}
	}); err != nil {
		return err
	}
	if n == 0 {
		return nil
	}
	return &checkError{code: CheckFiles, missing: n, err: fmt.Errorf("%d without files, such as %s", n, first)}
}
