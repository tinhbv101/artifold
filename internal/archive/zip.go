package archive

import (
	"archive/zip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"sync"
	"time"

	"teampages/internal/auth"
	"teampages/internal/live"
	"teampages/internal/pages"
)

const (
	ExportEvery    = 10 * time.Minute
	MaxExportBytes = 500 << 20
)

var (
	ErrTooBig = errors.New("dữ liệu quá lớn để tải một lần")
	ErrRate   = errors.New("vừa tải xong, thử lại sau ít phút")
)

// ZipSource reads a user's own pages, a version's files and a live page's records as that user sees them.
type ZipSource struct {
	Pages func(ctx context.Context, u auth.User) ([]pages.Page, error)
	Files func(ctx context.Context, u auth.User, id string, version int) ([]pages.File, error)
	Live  func(ctx context.Context, uid int64, id, kind string) ([]live.Record, error)
	// Attachments calls each for every attachment of a page and stops at its first error.
	Attachments func(ctx context.Context, u auth.User, id string, each func(a pages.Attachment, r io.Reader) error) error
}

// Exporter zips a user's own pages, at most one export per user per ExportEvery and max bytes uncompressed.
type Exporter struct {
	db  *sql.DB
	src ZipSource
	max int64
	now func() time.Time

	mu   sync.Mutex
	last map[int64]time.Time
}

func NewExporter(db *sql.DB, src ZipSource, max int64, now func() time.Time) *Exporter {
	return &Exporter{db: db, src: src, max: max, now: now, last: map[int64]time.Time{}}
}

// OwnedBytes sums the current versions, live data and attachments of a user's pages outside the trash.
func OwnedBytes(ctx context.Context, db *sql.DB, uid int64) (int64, error) {
	var n int64
	err := db.QueryRowContext(ctx, `SELECT coalesce(sum(v.size_bytes), 0) + coalesce(sum(ls.bytes), 0)
		+ coalesce(sum((SELECT sum(a.size) FROM attachments a WHERE a.page_id = p.id)), 0)
		FROM pages p JOIN page_versions v ON v.page_id = p.id AND v.version = p.current_version
		LEFT JOIN live_stores ls ON ls.page_id = p.id
		WHERE p.owner_id = ? AND p.deleted_at IS NULL`, uid).Scan(&n)
	return n, err
}

// Start checks the size cap and claims the user's rate slot; call it before writing any response byte.
func (x *Exporter) Start(ctx context.Context, uid int64) error {
	n, err := OwnedBytes(ctx, x.db, uid)
	if err != nil {
		return err
	}
	if n > x.max {
		return ErrTooBig
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	now := x.now()
	if at, ok := x.last[uid]; ok && now.Sub(at) < ExportEvery {
		return ErrRate
	}
	for id, at := range x.last {
		if now.Sub(at) >= ExportEvery {
			delete(x.last, id)
		}
	}
	x.last[uid] = now
	return nil
}

type indexEntry struct {
	ID       string    `json:"id"`
	Title    string    `json:"title"`
	Version  int       `json:"version"`
	LiveKind string    `json:"live_kind,omitempty"`
	Updated  time.Time `json:"updated_at"`
}

// Write streams pages.json, then each page's current files under <id>/, live records as live/<id>.json and
// attachments as attachments/<id>/<attachment id>-<name>. It stops at the first error of proceed, asked before each page.
func (x *Exporter) Write(ctx context.Context, w io.Writer, u auth.User, proceed func() error) error {
	list, err := x.src.Pages(ctx, u)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(w)
	index := make([]indexEntry, 0, len(list))
	for _, p := range list {
		index = append(index, indexEntry{p.ID, p.Title, p.CurrentVersion, p.LiveKind, p.UpdatedAt})
	}
	if err := writeJSON(zw, "pages.json", index); err != nil {
		return err
	}
	for _, p := range list {
		if err := proceed(); err != nil {
			return err
		}
		if err := x.writePage(ctx, zw, u, p); err != nil {
			return err
		}
	}
	return zw.Close()
}

func (x *Exporter) writePage(ctx context.Context, zw *zip.Writer, u auth.User, p pages.Page) error {
	files, err := x.src.Files(ctx, u, p.ID, p.CurrentVersion)
	if err != nil {
		log.Printf("export all: skip page %s: %v", p.ID, err)
		return nil
	}
	for _, f := range files {
		fw, err := zw.Create(p.ID + "/" + f.Path)
		if err != nil {
			return err
		}
		if _, err := fw.Write(f.Data); err != nil {
			return err
		}
	}
	if err := x.src.Attachments(ctx, u, p.ID, func(a pages.Attachment, r io.Reader) error {
		fw, err := zw.Create(fmt.Sprintf("attachments/%s/%d-%s", p.ID, a.ID, a.Name))
		if err != nil {
			return err
		}
		_, err = io.Copy(fw, r)
		return err
	}); err != nil {
		return err
	}
	if p.LiveKind == "" {
		return nil
	}
	recs, err := x.src.Live(ctx, u.ID, p.ID, p.LiveKind)
	if err != nil {
		log.Printf("export all: skip live data of %s: %v", p.ID, err)
		return nil
	}
	return writeJSON(zw, "live/"+p.ID+".json", recs)
}

func writeJSON(zw *zip.Writer, name string, v any) error {
	fw, err := zw.Create(name)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(fw)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// PageSource reads the owner's pages through the page service and live data as the owner sees it.
func PageSource(ps *pages.Service, ls *live.Server) ZipSource {
	return ZipSource{
		Pages: func(ctx context.Context, u auth.User) ([]pages.Page, error) {
			return ps.List(ctx, u, pages.ListFilter{Tab: pages.TabMine})
		},
		Files: ps.ReadFiles,
		Live: func(ctx context.Context, uid int64, id, kind string) ([]live.Record, error) {
			v, err := ls.Peek(ctx, uid, id, kind)
			return v.Records, err
		},
		Attachments: func(ctx context.Context, u auth.User, id string, each func(pages.Attachment, io.Reader) error) error {
			list, err := ps.ListAttachments(ctx, u, id)
			if err != nil {
				log.Printf("export all: skip attachments of %s: %v", id, err)
				return nil
			}
			for _, a := range list {
				_, f, err := ps.OpenAttachment(ctx, pages.AttachmentViewer{UserID: u.ID}, id, a.ID)
				if err != nil {
					log.Printf("export all: skip attachment %d of %s: %v", a.ID, id, err)
					continue
				}
				err = each(a, f)
				f.Close()
				if err != nil {
					return err
				}
			}
			return nil
		},
	}
}
