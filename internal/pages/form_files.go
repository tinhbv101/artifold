package pages

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// MaxFormFileBytes caps one file sent as an answer.
	MaxFormFileBytes = 10 << 20

	maxFormFileNameRunes = 120
	maxFormFileExtBytes  = 12
	formFileDir          = "form-files"
	formFileDay          = 24 * time.Hour

	maxFormFilesADay      = 200
	maxFormFileBytesADay  = 500 << 20
	maxUnclaimedFormBytes = 2 << 30
)

var (
	ErrFormFileTooLarge = fmt.Errorf("%w: mỗi tệp tối đa %d MB", ErrInvalid, MaxFormFileBytes>>20)
	ErrFormFileLimit    = errors.New("biểu mẫu đã nhận quá nhiều tệp hôm nay, hãy thử lại vào ngày mai")

	formFileID = regexp.MustCompile(`^[0-9a-f]{32}$`)

	formFileKinds = map[string]string{
		"application/pdf": "pdf", "image/png": "image", "image/jpeg": "image", "image/webp": "image", "image/gif": "image",
		typeDocx: "doc", typeXlsx: "doc", typePptx: "doc",
		"text/plain": "text", "text/csv": "text", "text/markdown": "text", "application/zip": "zip",
	}
)

// FormFileKinds are the groups of file types a question can be limited to.
var FormFileKinds = []string{"pdf", "image", "doc", "text", "zip"}

func ValidFormFileID(id string) bool { return formFileID.MatchString(id) }

// FormFile is a file sent as the answer to a form question; it is never an attachment of the form. Uploader 0 is a visitor.
type FormFile struct {
	ID, FormID, FieldID string
	Uploader            int64
	Name                string
	Size                int64
	ContentType         string
	CreatedAt           time.Time
	Request             int64
}

// FormSender is who uploads and later sends a file: a member, or the visitor holding the random secret Visit.
type FormSender struct {
	UserID int64
	Visit  string
}

func (f FormSender) secret() string {
	if f.UserID != 0 {
		return ""
	}
	sum := sha256.Sum256([]byte(f.Visit))
	return hex.EncodeToString(sum[:])
}

func (s *Service) formFilePath(formID, id string) string {
	return filepath.Join(s.dataDir, "pages", formID, formFileDir, id)
}

func formFileName(name string) string {
	name = strings.ToValidUTF8(name, "")
	name = name[strings.LastIndexAny(name, `/\`)+1:]
	name = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, name)
	name = strings.Join(strings.Fields(name), " ")
	ext := path.Ext(name)
	if len(ext) > maxFormFileExtBytes {
		ext = ""
	}
	base := []rune(strings.TrimSuffix(name, ext))
	base = base[:min(len(base), maxFormFileNameRunes-utf8.RuneCountInString(ext))]
	return cmp.Or(strings.Trim(string(base), " ."), "tep") + ext
}

func acceptsFormFile(kinds []string, contentType string) bool {
	return len(kinds) == 0 || slices.Contains(kinds, formFileKinds[contentType])
}

func (s *Service) formFileRoom(ctx context.Context, q rowQuerier, formID string, by FormSender, size int64) error {
	var owner int64
	if err := q.QueryRowContext(ctx, `SELECT owner_id FROM pages WHERE id = ? AND deleted_at IS NULL`, formID).Scan(&owner); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	var count, bytes, waiting int64
	if err := q.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(size), 0) FROM form_files WHERE form_id = ? AND uploader_id = ? AND created_at > ?`,
		formID, by.UserID, s.now().Add(-formFileDay).Unix()).Scan(&count, &bytes); err != nil {
		return err
	}
	if err := q.QueryRowContext(ctx, `SELECT coalesce(sum(size), 0) FROM form_files WHERE claimed_at IS NULL AND (uploader_id = 0) = ?`,
		by.UserID == 0).Scan(&waiting); err != nil {
		return err
	}
	if count >= maxFormFilesADay || bytes+size > maxFormFileBytesADay || waiting+size > maxUnclaimedFormBytes {
		return ErrFormFileLimit
	}
	return checkQuotaIn(ctx, q, owner, size)
}

// AddFormFile streams r into a new file that waits for the response of the same sender. kinds are the accepted groups, none for all.
func (s *Service) AddFormFile(ctx context.Context, formID, fieldID string, by FormSender, kinds []string, name string, r io.Reader) (FormFile, error) {
	if err := s.formFileRoom(ctx, s.db, formID, by, 1); err != nil {
		return FormFile{}, err
	}
	dir := filepath.Dir(s.formFilePath(formID, "x"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return FormFile{}, err
	}
	tmp, err := os.CreateTemp(dir, ".upload-*")
	if err != nil {
		return FormFile{}, err
	}
	defer os.Remove(tmp.Name())
	size, err := io.Copy(tmp, io.LimitReader(r, MaxFormFileBytes+1))
	var tooBig *http.MaxBytesError
	switch err = errors.Join(err, tmp.Close()); {
	case size > MaxFormFileBytes || errors.As(err, &tooBig):
		return FormFile{}, ErrFormFileTooLarge
	case err != nil:
		return FormFile{}, err
	case size == 0:
		return FormFile{}, fmt.Errorf("%w: tệp rỗng", ErrInvalid)
	}
	ct, name, err := detectAttachment(tmp.Name(), formFileName(name))
	if err != nil {
		return FormFile{}, err
	}
	if !acceptsFormFile(kinds, ct) {
		return FormFile{}, fmt.Errorf("%w: câu hỏi này không nhận loại tệp đó", ErrInvalid)
	}
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return FormFile{}, err
	}
	f := FormFile{ID: hex.EncodeToString(id), FormID: formID, FieldID: fieldID, Uploader: by.UserID, Name: name, Size: size, ContentType: ct,
		CreatedAt: time.Unix(s.now().Unix(), 0).UTC()}
	return f, s.storeFormFile(ctx, f, by, tmp.Name())
}

func (s *Service) storeFormFile(ctx context.Context, f FormFile, by FormSender, tmp string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := s.formFileRoom(ctx, tx, f.FormID, by, f.Size); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO form_files(id, form_id, field_id, uploader_id, visit, name, size, content_type, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, f.ID, f.FormID, f.FieldID, f.Uploader, by.secret(), f.Name, f.Size, f.ContentType, f.CreatedAt.Unix()); err != nil {
		return err
	}
	fp := s.formFilePath(f.FormID, f.ID)
	if err := os.Rename(tmp, fp); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return errors.Join(err, os.Remove(fp))
	}
	return nil
}

// DropFormFile removes a file its sender has not sent yet; for any other file it does nothing.
func (s *Service) DropFormFile(ctx context.Context, formID, id string, by FormSender) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM form_files WHERE id = ? AND form_id = ? AND uploader_id = ? AND visit = ? AND claimed_at IS NULL`,
		id, formID, by.UserID, by.secret())
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return err
	}
	return s.removeFormFile(formID, id)
}

func (s *Service) removeFormFile(formID, id string) error {
	if err := os.Remove(s.formFilePath(formID, id)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// ClaimFormFiles ties the waiting files of one sender to the response being sent, all or none. It returns them by field, or
// the fields with a file that is gone, belongs to someone or somewhere else, was sent before or is no longer accepted.
func (s *Service) ClaimFormFiles(ctx context.Context, formID string, by FormSender, ids, kinds map[string][]string) (map[string][]FormFile, []string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	out, bad := map[string][]FormFile{}, []string{}
	for field, list := range ids {
		for _, id := range list {
			f := FormFile{ID: id, FormID: formID, FieldID: field, Uploader: by.UserID}
			err := tx.QueryRowContext(ctx, `UPDATE form_files SET claimed_at = ? WHERE id = ? AND form_id = ? AND field_id = ? AND uploader_id = ? AND visit = ?
				AND claimed_at IS NULL RETURNING name, size, content_type`, s.now().Unix(), id, formID, field, by.UserID, by.secret()).Scan(&f.Name, &f.Size, &f.ContentType)
			switch {
			case errors.Is(err, sql.ErrNoRows) || err == nil && !acceptsFormFile(kinds[field], f.ContentType):
				if !slices.Contains(bad, field) {
					bad = append(bad, field)
				}
			case err != nil:
				return nil, nil, err
			default:
				out[field] = append(out[field], f)
			}
		}
	}
	if len(bad) > 0 {
		return nil, bad, nil
	}
	return out, nil, tx.Commit()
}

// ReleaseFormFiles undoes ClaimFormFiles for a response that was not stored; files of a request that is still there stay with it.
func (s *Service) ReleaseFormFiles(ctx context.Context, files map[string][]FormFile) error {
	var errs []error
	for _, list := range files {
		for _, f := range list {
			_, err := s.db.ExecContext(ctx, `UPDATE form_files SET claimed_at = NULL, request_id = NULL
				WHERE id = ? AND NOT EXISTS(SELECT 1 FROM form_requests r WHERE r.id = form_files.request_id)`, f.ID)
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

const formFileCols = `id, form_id, field_id, uploader_id, name, size, content_type, created_at, coalesce(request_id, 0)`

func scanFormFile(scan func(...any) error) (FormFile, error) {
	var f FormFile
	var created int64
	err := scan(&f.ID, &f.FormID, &f.FieldID, &f.Uploader, &f.Name, &f.Size, &f.ContentType, &created, &f.Request)
	if errors.Is(err, sql.ErrNoRows) {
		return FormFile{}, ErrNotFound
	}
	f.CreatedAt = time.Unix(created, 0).UTC()
	return f, err
}

// SentFormFile returns a file that is part of a response. The caller checks who may read it.
func (s *Service) SentFormFile(ctx context.Context, id string) (FormFile, error) {
	return scanFormFile(s.db.QueryRowContext(ctx, `SELECT `+formFileCols+` FROM form_files WHERE id = ? AND claimed_at IS NOT NULL`, id).Scan)
}

// SentFormFiles lists the files sent to a form, newest first. The caller checks who may read them.
func (s *Service) SentFormFiles(ctx context.Context, formID string) ([]FormFile, error) {
	return s.formFiles(ctx, `form_id = ? AND claimed_at IS NOT NULL ORDER BY claimed_at DESC, id`, formID)
}

// HasSentFormFiles reports whether a form still has a file of a response.
func (s *Service) HasSentFormFiles(ctx context.Context, formID string) (bool, error) {
	var has bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM form_files WHERE form_id = ? AND claimed_at IS NOT NULL)`, formID).Scan(&has)
	return has, err
}

func (s *Service) formFiles(ctx context.Context, where string, args ...any) ([]FormFile, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+formFileCols+` FROM form_files WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FormFile{}
	for rows.Next() {
		f, err := scanFormFile(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// OpenFormFile opens the bytes of f.
func (s *Service) OpenFormFile(f FormFile) (*os.File, error) {
	file, err := os.Open(s.formFilePath(f.FormID, f.ID))
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	return file, err
}

// DropUnsentFormFiles removes files that waited longer than a day for their response while neither form nor sheet is locked, and files on disk without a row.
func (s *Service) DropUnsentFormFiles(ctx context.Context) error {
	cutoff := s.now().Add(-formFileDay)
	old, err := s.formFiles(ctx, `claimed_at IS NULL AND created_at < ? AND NOT EXISTS (SELECT 1 FROM pages p
		LEFT JOIN form_sheets l ON l.sheet_id = p.id WHERE p.locked_at IS NOT NULL AND form_files.form_id IN (p.id, l.form_id))`, cutoff.Unix())
	if err != nil {
		return err
	}
	var errs []error
	for _, f := range old {
		errs = append(errs, s.deleteFormFile(ctx, f, `claimed_at IS NULL`))
	}
	return errors.Join(append(errs, s.dropStrayFormFiles(ctx, cutoff))...)
}

func (s *Service) deleteFormFile(ctx context.Context, f FormFile, only string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM form_files WHERE id = ? AND `+only, f.ID)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return err
	}
	return s.removeFormFile(f.FormID, f.ID)
}

func (s *Service) dropStrayFormFiles(ctx context.Context, cutoff time.Time) error {
	paths, err := filepath.Glob(filepath.Join(s.dataDir, "pages", "*", formFileDir, "*"))
	if err != nil {
		return err
	}
	var errs []error
	for _, fp := range paths {
		fi, err := os.Lstat(fp)
		if err != nil || !fi.ModTime().Before(cutoff) {
			continue
		}
		var known bool
		if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM form_files WHERE id = ?)`, filepath.Base(fp)).Scan(&known); err != nil {
			return errors.Join(append(errs, err)...)
		}
		if !known {
			errs = append(errs, os.Remove(fp))
		}
	}
	return errors.Join(errs...)
}

// FormsToSweep lists the forms with a sent file that was last checked, or sent, over a day ago.
func (s *Service) FormsToSweep(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT form_id FROM form_files WHERE `+dueFormFile, s.now().Add(-formFileDay).Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

const dueFormFile = `max(claimed_at, coalesce(checked_at, 0)) < ?`

// SweepFormFiles removes the sent files of a form that no response can show again, once two checks in a row, a day apart,
// missed them. inUse gets the ids in question and returns those still referred to; on its error everything stays.
func (s *Service) SweepFormFiles(ctx context.Context, formID string, inUse func(ids []string) (map[string]bool, error)) error {
	due, err := s.formFiles(ctx, dueFormFile+` AND form_id = ?`, s.now().Add(-formFileDay).Unix(), formID)
	if err != nil || len(due) == 0 {
		return err
	}
	ids := make([]string, len(due))
	for i, f := range due {
		ids[i] = f.ID
	}
	used, err := inUse(ids)
	if err != nil {
		return err
	}
	var errs []error
	gone := 0
	for _, f := range due {
		var missed bool
		err := s.db.QueryRowContext(ctx, `UPDATE form_files SET checked_at = ?1, missed_at = CASE WHEN ?2 THEN NULL ELSE coalesce(missed_at, ?1) END
			WHERE id = ?3 RETURNING coalesce(missed_at < ?1, 0)`, s.now().Unix(), used[f.ID], f.ID).Scan(&missed)
		if missed && err == nil {
			err = s.deleteFormFile(ctx, f, `claimed_at IS NOT NULL`)
			gone++
		}
		if !errors.Is(err, sql.ErrNoRows) {
			errs = append(errs, err)
		}
	}
	if gone > 0 {
		log.Printf("form %s: removed %d files no response refers to", formID, gone)
	}
	return errors.Join(errs...)
}
