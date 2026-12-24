// Package archive writes daily backups, uploads them to S3-compatible storage and zips a user's own pages.
package archive

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	Keep      = 14
	QuietHour = 3
	minGap    = 20 * time.Hour
	prefix    = "backup-"
	suffix    = ".tar.gz"
)

type Backup struct {
	Name     string
	At       time.Time
	Bytes    int64
	Uploaded bool
}

// Runner backs up DataDir's app.db and pages/ into Dir; S3 with an Endpoint also uploads each backup.
type Runner struct {
	DB      *sql.DB
	DataDir string
	Dir     string
	S3      S3Config
	Client  *http.Client
}

// Due reports whether now is in the quiet hour and the newest backup is older than a day's gap.
func (r Runner) Due(now time.Time) bool {
	if now.Hour() != QuietHour {
		return false
	}
	list, err := List(r.Dir)
	return err != nil || len(list) == 0 || now.Sub(list[len(list)-1].At) >= minGap
}

// Run writes one backup, rotates old ones and uploads when S3 is set; an upload error still returns the local backup.
func (r Runner) Run(ctx context.Context, now time.Time) (Backup, error) {
	if err := os.MkdirAll(r.Dir, 0o700); err != nil {
		return Backup{}, err
	}
	b, sha, err := r.create(ctx, now)
	if err != nil {
		return Backup{}, err
	}
	if err := Rotate(r.Dir); err != nil {
		return b, err
	}
	if !r.S3.Enabled() {
		return b, nil
	}
	c := r.Client
	if c == nil {
		c = http.DefaultClient
	}
	if err := Upload(ctx, c, r.S3, filepath.Join(r.Dir, b.Name), b.Name, sha, b.Bytes); err != nil {
		return b, fmt.Errorf("%w: %w", ErrUpload, err)
	}
	b.Uploaded = true
	return b, nil
}

func (r Runner) create(ctx context.Context, now time.Time) (Backup, string, error) {
	name := prefix + now.Format("20060102-150405") + suffix
	tmpDB := filepath.Join(r.Dir, ".tmp-"+name+".db")
	tmpTar := filepath.Join(r.Dir, ".tmp-"+name)
	defer os.Remove(tmpDB)
	defer os.Remove(tmpTar)
	if err := os.Remove(tmpDB); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Backup{}, "", err
	}
	if _, err := r.DB.ExecContext(ctx, `VACUUM INTO ?`, tmpDB); err != nil {
		return Backup{}, "", err
	}
	f, err := os.OpenFile(tmpTar, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return Backup{}, "", err
	}
	h := sha256.New()
	err = writeTarGz(io.MultiWriter(f, h), tmpDB, filepath.Join(r.DataDir, "pages"))
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return Backup{}, "", err
	}
	final := filepath.Join(r.Dir, name)
	if err := os.Rename(tmpTar, final); err != nil {
		return Backup{}, "", err
	}
	st, err := os.Stat(final)
	if err != nil {
		return Backup{}, "", err
	}
	return Backup{Name: name, At: st.ModTime(), Bytes: st.Size()}, hex.EncodeToString(h.Sum(nil)), nil
}

func writeTarGz(w io.Writer, dbFile, pagesDir string) error {
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	err := addFile(tw, dbFile, "app.db")
	if _, statErr := os.Stat(pagesDir); err == nil && statErr == nil {
		err = filepath.WalkDir(pagesDir, func(p string, d fs.DirEntry, err error) error {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(filepath.Dir(pagesDir), p)
			if err != nil {
				return err
			}
			name := filepath.ToSlash(rel)
			switch {
			case d.IsDir() && d.Name() == "thumbs" && filepath.Dir(filepath.Dir(p)) == pagesDir:
				return filepath.SkipDir
			case d.IsDir():
				return tw.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: name + "/", Mode: 0o755, ModTime: time.Now()})
			case d.Type().IsRegular() && !arriving(name):
				if err := addFile(tw, p, name); !errors.Is(err, fs.ErrNotExist) {
					return err
				}
			}
			return nil
		})
	} else if err == nil && !errors.Is(statErr, fs.ErrNotExist) {
		err = statErr
	}
	return errors.Join(err, tw.Close(), gz.Close())
}

// arriving reports whether name is an attachment or form file still being uploaded; a published page may use the same file name.
func arriving(name string) bool {
	p := strings.Split(name, "/")
	return len(p) == 4 && (p[2] == "attachments" || p[2] == "form-files") && strings.HasPrefix(p[3], ".upload-")
}

func addFile(tw *tar.Writer, path, name string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	return writeEntry(tw, name, st, f)
}

func writeEntry(tw *tar.Writer, name string, st fs.FileInfo, r io.Reader) error {
	if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: 0o644, Size: st.Size(), ModTime: st.ModTime()}); err != nil {
		return err
	}
	_, err := io.CopyN(tw, r, st.Size())
	return err
}

// List returns the backups in dir, oldest first; a missing dir has none.
func List(dir string) ([]Backup, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Backup
	for _, e := range entries {
		n := e.Name()
		if !e.Type().IsRegular() || !strings.HasPrefix(n, prefix) || !strings.HasSuffix(n, suffix) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			return nil, err
		}
		out = append(out, Backup{Name: n, At: info.ModTime(), Bytes: info.Size()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Rotate deletes all but the newest Keep backups.
func Rotate(dir string) error {
	list, err := List(dir)
	if err != nil || len(list) <= Keep {
		return err
	}
	var errs []error
	for _, b := range list[:len(list)-Keep] {
		errs = append(errs, os.Remove(filepath.Join(dir, b.Name)))
	}
	return errors.Join(errs...)
}
