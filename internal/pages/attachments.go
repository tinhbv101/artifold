package pages

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"teampages/internal/auth"
)

// MaxAttachmentBytes caps one attachment.
const MaxAttachmentBytes = 25 << 20

const maxAttachmentNameRunes = 200

// Attachment is a file attached to a page, stored outside its versions.
type Attachment struct {
	ID          int64
	PageID      string
	UploaderID  int64
	Uploader    string
	Name        string
	Size        int64
	ContentType string
	CreatedAt   time.Time
	CanDelete   bool
}

// AttachmentViewer is who reads an attachment through a content token: a member's id, or a public link or site.
type AttachmentViewer struct {
	UserID int64
	Public bool
}

func (s *Service) attachmentDir(pageID string) string {
	return filepath.Join(s.dataDir, "pages", pageID, "attachments")
}

func (s *Service) attachmentPath(pageID string, id int64) string {
	return filepath.Join(s.attachmentDir(pageID), strconv.FormatInt(id, 10))
}

func attachmentName(name string) (string, error) {
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.TrimSpace(name)
	n := utf8.RuneCountInString(name)
	if n == 0 || n > maxAttachmentNameRunes || name == "." || name == ".." || !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl) {
		return "", fmt.Errorf("%w: tên tệp phải có 1-%d ký tự", ErrInvalid, maxAttachmentNameRunes)
	}
	return name, nil
}

// AddAttachment streams r into a new attachment of a page the user can edit, refusing more than MaxAttachmentBytes,
// types outside the allow-list and writes over the page owner's quota.
func (s *Service) AddAttachment(ctx context.Context, u auth.User, pageID, name string, r io.Reader) (Attachment, error) {
	p, err := s.authorize(ctx, u, pageID, RoleEdit)
	if err != nil {
		return Attachment{}, err
	}
	if p.DeletedAt != nil {
		return Attachment{}, ErrNotFound
	}
	if name, err = attachmentName(name); err != nil {
		return Attachment{}, err
	}
	dir := s.attachmentDir(pageID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Attachment{}, err
	}
	tmp, err := os.CreateTemp(dir, ".upload-*")
	if err != nil {
		return Attachment{}, err
	}
	defer os.Remove(tmp.Name())
	size, err := io.Copy(tmp, io.LimitReader(r, MaxAttachmentBytes+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	switch {
	case err != nil:
		return Attachment{}, err
	case size > MaxAttachmentBytes:
		return Attachment{}, fmt.Errorf("%w: tệp vượt quá %d MB", ErrInvalid, MaxAttachmentBytes>>20)
	case size == 0:
		return Attachment{}, fmt.Errorf("%w: tệp rỗng", ErrInvalid)
	}
	ct, name, err := detectAttachment(tmp.Name(), name)
	if err != nil {
		return Attachment{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Attachment{}, err
	}
	defer tx.Rollback()
	if err := CheckUnlocked(ctx, tx, pageID); err != nil {
		return Attachment{}, err
	}
	if err := checkQuotaIn(ctx, tx, p.OwnerID, size); err != nil {
		return Attachment{}, err
	}
	a := Attachment{PageID: pageID, UploaderID: u.ID, Uploader: u.Name, Name: name, Size: size, ContentType: ct,
		CreatedAt: time.Unix(s.now().Unix(), 0).UTC(), CanDelete: true}
	if err := tx.QueryRowContext(ctx, `INSERT INTO attachments(page_id, uploader_id, name, size, content_type, created_at)
		VALUES (?, ?, ?, ?, ?, ?) RETURNING id`, pageID, u.ID, name, size, ct, a.CreatedAt.Unix()).Scan(&a.ID); err != nil {
		return Attachment{}, err
	}
	if err := os.Rename(tmp.Name(), s.attachmentPath(pageID, a.ID)); err != nil {
		return Attachment{}, err
	}
	if err := tx.Commit(); err != nil {
		return Attachment{}, errors.Join(err, os.Remove(s.attachmentPath(pageID, a.ID)))
	}
	s.audit(ctx, u.ID, "attachment_add", pageID, map[string]any{"attachment": a.ID, "name": name, "bytes": size})
	if s.onAttachmentAdded != nil {
		s.onAttachmentAdded()
	}
	return a, nil
}

// ListAttachments lists a viewable page's attachments, oldest first.
func (s *Service) ListAttachments(ctx context.Context, u auth.User, pageID string) ([]Attachment, error) {
	p, err := s.authorize(ctx, u, pageID, RoleView)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT a.id, a.uploader_id, coalesce(nullif(us.name, ''), 'Thành viên'), a.name, a.size, a.content_type, a.created_at
		FROM attachments a LEFT JOIN users us ON us.id = a.uploader_id WHERE a.page_id = ? ORDER BY a.id`, pageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Attachment{}
	for rows.Next() {
		a := Attachment{PageID: pageID}
		var created int64
		if err := rows.Scan(&a.ID, &a.UploaderID, &a.Uploader, &a.Name, &a.Size, &a.ContentType, &created); err != nil {
			return nil, err
		}
		a.CreatedAt = time.Unix(created, 0).UTC()
		a.CanDelete = p.LockedAt == nil && (a.UploaderID == u.ID || p.MyRole >= RoleEdit)
		out = append(out, a)
	}
	return out, rows.Err()
}

// DeleteAttachment removes an attachment for its uploader or anyone who can edit the page.
func (s *Service) DeleteAttachment(ctx context.Context, u auth.User, pageID string, id int64) error {
	p, err := s.authorize(ctx, u, pageID, RoleView)
	if err != nil {
		return err
	}
	var uploader int64
	err = s.db.QueryRowContext(ctx, `SELECT uploader_id FROM attachments WHERE id = ? AND page_id = ?`, id, pageID).Scan(&uploader)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if uploader != u.ID && p.MyRole < RoleEdit {
		return ErrForbidden
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := CheckUnlocked(ctx, tx, pageID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM attachments WHERE id = ?`, id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.audit(ctx, u.ID, "attachment_delete", pageID, map[string]any{"attachment": id})
	if err := os.Remove(s.attachmentPath(pageID, id)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// SetAttachmentsPublic lets the page owner offer attachments through the page's public link and sites.
func (s *Service) SetAttachmentsPublic(ctx context.Context, u auth.User, pageID string, on bool) error {
	if _, err := s.authorize(ctx, u, pageID, RoleOwner); err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE pages SET attachments_public = ? WHERE id = ? AND owner_id = ?`, on, pageID, u.ID)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return cmp.Or(err, ErrForbidden)
	}
	s.audit(ctx, u.ID, "attachments_public", pageID, map[string]any{"on": on})
	return nil
}

// AttachmentsPublic reports whether the owner offers the page's attachments publicly.
func (s *Service) AttachmentsPublic(ctx context.Context, pageID string) (bool, error) {
	var on bool
	err := s.db.QueryRowContext(ctx, `SELECT attachments_public FROM pages WHERE id = ? AND deleted_at IS NULL`, pageID).Scan(&on)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	return on, err
}

// OpenAttachment opens an attachment for a member who can view the page now, or for a public reader when the
// owner allows it; the caller has already checked that a public token's link or site still grants the page.
func (s *Service) OpenAttachment(ctx context.Context, v AttachmentViewer, pageID string, id int64) (Attachment, *os.File, error) {
	if v.Public {
		on, err := s.AttachmentsPublic(ctx, pageID)
		if err != nil {
			return Attachment{}, nil, err
		}
		if !on {
			return Attachment{}, nil, ErrNotFound
		}
	} else if _, err := s.Access(ctx, v.UserID, pageID); err != nil {
		return Attachment{}, nil, err
	}
	a, err := s.attachment(ctx, pageID, id)
	if err != nil {
		return Attachment{}, nil, err
	}
	f, err := os.Open(s.attachmentPath(pageID, id))
	if errors.Is(err, os.ErrNotExist) {
		return Attachment{}, nil, ErrNotFound
	}
	return a, f, err
}

func (s *Service) attachment(ctx context.Context, pageID string, id int64) (Attachment, error) {
	a := Attachment{ID: id, PageID: pageID}
	var created int64
	err := s.db.QueryRowContext(ctx, `SELECT uploader_id, name, size, content_type, created_at FROM attachments WHERE id = ? AND page_id = ?`,
		id, pageID).Scan(&a.UploaderID, &a.Name, &a.Size, &a.ContentType, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return Attachment{}, ErrNotFound
	}
	a.CreatedAt = time.Unix(created, 0).UTC()
	return a, err
}

// PublicAttachments lists a page's attachments for public readers, empty unless the owner allows it;
// the caller has already resolved the page through a live public link or site.
func (s *Service) PublicAttachments(ctx context.Context, pageID string) ([]Attachment, error) {
	on, err := s.AttachmentsPublic(ctx, pageID)
	if err != nil || !on {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, size, content_type, created_at FROM attachments WHERE page_id = ? ORDER BY id`, pageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Attachment
	for rows.Next() {
		a := Attachment{PageID: pageID}
		var created int64
		if err := rows.Scan(&a.ID, &a.Name, &a.Size, &a.ContentType, &created); err != nil {
			return nil, err
		}
		a.CreatedAt = time.Unix(created, 0).UTC()
		out = append(out, a)
	}
	return out, rows.Err()
}
