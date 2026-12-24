package archive

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/db"
	"teampages/internal/live"
	"teampages/internal/pages"
)

func zipEnv(t *testing.T) (*sql.DB, ZipSource) {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "z.db"))
	must(t, err)
	t.Cleanup(func() { d.Close() })
	for _, q := range []string{
		`INSERT INTO users(id, email, created_at) VALUES (1, 'a@example.test', 0), (2, 'b@example.test', 0)`,
		`INSERT INTO pages(id, owner_id, title, current_version, created_at, updated_at, live_kind) VALUES
			('p1', 1, 'Một', 2, 0, 0, ''), ('p2', 1, 'Bảng', 1, 0, 0, 'board'), ('p3', 2, 'Khác', 1, 0, 0, '')`,
		`INSERT INTO page_versions(page_id, version, created_by, created_at, size_bytes) VALUES
			('p1', 1, 1, 0, 1000), ('p1', 2, 1, 0, 10), ('p2', 1, 1, 0, 20), ('p3', 1, 2, 0, 5000)`,
		`INSERT INTO live_stores(page_id, seq, bytes, records) VALUES ('p2', 1, 30, 1)`,
	} {
		if _, err := d.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.Exec(`INSERT INTO attachments(id, page_id, uploader_id, name, size, content_type, created_at) VALUES (4, 'p1', 1, 'tệp.txt', 5, 'text/plain', 0)`); err != nil {
		t.Fatal(err)
	}
	src := ZipSource{
		Attachments: func(_ context.Context, _ auth.User, id string, each func(pages.Attachment, io.Reader) error) error {
			if id != "p1" {
				return nil
			}
			return each(pages.Attachment{ID: 4, Name: "tệp.txt"}, strings.NewReader("hello"))
		},
		Pages: func(_ context.Context, u auth.User) ([]pages.Page, error) {
			return []pages.Page{{ID: "p1", Title: "Một", CurrentVersion: 2}, {ID: "p2", Title: "Bảng", CurrentVersion: 1, LiveKind: "board"}}, nil
		},
		Files: func(_ context.Context, _ auth.User, id string, v int) ([]pages.File, error) {
			return []pages.File{{Path: "index.html", Data: []byte(id + " v" + string(rune('0'+v)))}, {Path: "css/a.css", Data: []byte("x")}}, nil
		},
		Live: func(_ context.Context, uid int64, id, kind string) ([]live.Record, error) {
			return []live.Record{{Coll: "elements", ID: "e1", Data: json.RawMessage(`{"t":1}`), Seq: 1}}, nil
		},
	}
	return d, src
}

func TestZipContents(t *testing.T) {
	d, src := zipEnv(t)
	now := time.Unix(1000, 0)
	x := NewExporter(d, src, 1<<20, func() time.Time { return now })
	u := auth.User{ID: 1}
	if n, err := OwnedBytes(context.Background(), d, 1); err != nil || n != 65 {
		t.Fatalf("owned bytes = %d %v", n, err)
	}
	must(t, x.Start(context.Background(), 1))
	var buf bytes.Buffer
	must(t, x.Write(context.Background(), &buf, u, func() error { return nil }))
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	must(t, err)
	got := map[string]string{}
	for _, f := range zr.File {
		rc, err := f.Open()
		must(t, err)
		b, _ := io.ReadAll(rc)
		rc.Close()
		got[f.Name] = string(b)
	}
	if got["p1/index.html"] != "p1 v2" || got["p2/css/a.css"] != "x" || len(got) != 7 || got["attachments/p1/4-tệp.txt"] != "hello" {
		t.Fatalf("entries = %v", got)
	}
	var recs []live.Record
	if err := json.Unmarshal([]byte(got["live/p2.json"]), &recs); err != nil || len(recs) != 1 || recs[0].ID != "e1" {
		t.Fatalf("live.json = %s %v", got["live/p2.json"], err)
	}
	if _, ok := got["live/p1.json"]; ok {
		t.Fatal("plain page got live.json")
	}
	var index []map[string]any
	if err := json.Unmarshal([]byte(got["pages.json"]), &index); err != nil || len(index) != 2 || index[0]["title"] != "Một" {
		t.Fatalf("pages.json = %s %v", got["pages.json"], err)
	}
}

func TestZipLimits(t *testing.T) {
	d, src := zipEnv(t)
	now := time.Unix(1000, 0)
	x := NewExporter(d, src, 64, func() time.Time { return now })
	if err := x.Start(context.Background(), 1); !errors.Is(err, ErrTooBig) {
		t.Fatalf("over cap = %v", err)
	}
	x = NewExporter(d, src, 65, func() time.Time { return now })
	must(t, x.Start(context.Background(), 1))
	if err := x.Start(context.Background(), 2); !errors.Is(err, ErrTooBig) {
		t.Fatalf("other user's pages counted wrong: %v", err)
	}
	x = NewExporter(d, src, 1<<20, func() time.Time { return now })
	must(t, x.Start(context.Background(), 1))
	if err := x.Start(context.Background(), 1); !errors.Is(err, ErrRate) {
		t.Fatalf("second export = %v", err)
	}
	must(t, x.Start(context.Background(), 2))
	now = now.Add(ExportEvery)
	must(t, x.Start(context.Background(), 1))
}

func TestZipSkipsPagesThatFailToRead(t *testing.T) {
	d, src := zipEnv(t)
	files := src.Files
	src.Files = func(ctx context.Context, u auth.User, id string, v int) ([]pages.File, error) {
		if id == "p1" {
			return nil, pages.ErrNotFound
		}
		return files(ctx, u, id, v)
	}
	src.Live = func(context.Context, int64, string, string) ([]live.Record, error) {
		return nil, errors.New("live down")
	}
	x := NewExporter(d, src, 1<<20, time.Now)
	var buf bytes.Buffer
	must(t, x.Write(context.Background(), &buf, auth.User{ID: 1}, func() error { return nil }))
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	must(t, err)
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	if len(names) != 3 || names[1] != "p2/index.html" {
		t.Fatalf("entries = %v", names)
	}
}
