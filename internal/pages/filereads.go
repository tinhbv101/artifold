package pages

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"unicode"
)

const typePDF = "application/pdf"

const maxFileTries = 3

// FileRead is one attachment whose text is being read for search; its ID is never used for another file.
type FileRead struct {
	ID, AttachmentID int64
	PageID           string
	ContentType      string
}

func (f FileRead) IsPDF() bool { return f.ContentType == typePDF }

// OnAttachmentAdded registers fn to run after an attachment is stored.
func (s *Service) OnAttachmentAdded(fn func()) { s.onAttachmentAdded = fn }

// FileCounts counts attachments by how far reading them for search got; WaitingPDF is apart from Waiting.
type FileCounts struct{ Waiting, WaitingPDF, Done, Empty, Unreadable int }

// NextFile takes the newest file still to be read and counts the try before the read starts, so that a file that
// crashes the server, or is being read at every stop, is given up. PutBackFile takes the try back.
func (s *Service) NextFile(ctx context.Context, readsPDF bool) (FileRead, bool, error) {
	var f FileRead
	if _, err := s.db.ExecContext(ctx, `UPDATE file_reads SET state = 'unreadable' WHERE state = 'waiting' AND tries >= ?`, maxFileTries); err != nil {
		return f, false, err
	}
	err := s.db.QueryRowContext(ctx, `SELECT r.id, a.id, a.page_id, a.content_type FROM file_reads r
		JOIN attachments a ON a.id = r.attachment_id JOIN pages p ON p.id = a.page_id AND p.deleted_at IS NULL
		WHERE r.state = 'waiting' AND (? OR a.content_type <> ?) ORDER BY r.tries, r.id DESC LIMIT 1`, readsPDF, typePDF).
		Scan(&f.ID, &f.AttachmentID, &f.PageID, &f.ContentType)
	if errors.Is(err, sql.ErrNoRows) {
		return f, false, nil
	}
	if err != nil {
		return f, false, err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE file_reads SET tries = tries + 1 WHERE id = ?`, f.ID)
	return f, err == nil, err
}

func (s *Service) OpenFileRead(f FileRead) (*os.File, error) {
	return os.Open(s.attachmentPath(f.PageID, f.AttachmentID))
}

// PutBackFile returns a file whose read never started because Chrome could not.
func (s *Service) PutBackFile(ctx context.Context, f FileRead) error {
	_, err := s.db.ExecContext(ctx, `UPDATE file_reads SET tries = max(tries - 1, 0) WHERE id = ? AND state = 'waiting'`, f.ID)
	return err
}

// FailFile marks a file that cannot be read; it is not tried again.
func (s *Service) FailFile(ctx context.Context, f FileRead) error {
	_, err := s.db.ExecContext(ctx, `UPDATE file_reads SET state = 'unreadable' WHERE id = ? AND state = 'waiting'`, f.ID)
	return err
}

// StoreFileText makes a file's text findable, its pages parted by form feeds. Text of a file deleted meanwhile is dropped.
func (s *Service) StoreFileText(ctx context.Context, f FileRead, text string) error {
	text = strings.NewReplacer("\x00", " ", "\x02", " ", "\x03", " ").Replace(text)
	state := "done"
	if strings.IndexFunc(text, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }) < 0 {
		state = "empty"
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE file_reads SET state = ? WHERE id = ? AND state = 'waiting'`, state, f.ID)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return err
	}
	if state == "done" {
		if _, err := tx.ExecContext(ctx, `INSERT INTO file_search(rowid, body) VALUES (?, ?)`, f.ID, text); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// FileCounts leaves out files of trashed pages, which are not read.
func (s *Service) FileCounts(ctx context.Context) (FileCounts, error) {
	var c FileCounts
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE r.state = 'waiting' AND a.content_type <> ?1),
			count(*) FILTER (WHERE r.state = 'waiting' AND a.content_type = ?1), count(*) FILTER (WHERE r.state = 'done'),
			count(*) FILTER (WHERE r.state = 'empty'), count(*) FILTER (WHERE r.state = 'unreadable')
		FROM file_reads r JOIN attachments a ON a.id = r.attachment_id JOIN pages p ON p.id = a.page_id AND p.deleted_at IS NULL`, typePDF).
		Scan(&c.Waiting, &c.WaitingPDF, &c.Done, &c.Empty, &c.Unreadable)
	return c, err
}
