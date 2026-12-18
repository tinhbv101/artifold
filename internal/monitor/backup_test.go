package monitor

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestBackupStatusAndAlert(t *testing.T) {
	clk, h := newClock(), newHook(t, http.StatusOK)
	m := healthMonitor(t, clk, 50, ChromeOK, NewAlerter(h.srv.URL, "app", clk.now))
	at := clk.now()
	m.RecordBackup(at, 2048, true, nil)
	h.none(t)
	r, err := m.Report(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if r.Backup == nil || !r.Backup.At.Equal(at) || r.Backup.Bytes != 2048 || r.Backup.Result != "Thành công, đã tải lên kho S3" || r.Backup.Failed {
		t.Fatalf("backup = %+v", r.Backup)
	}
	m.RecordBackup(at, 0, false, errors.New("disk full at /secret/path"))
	if got := h.next(t); !strings.Contains(got, "Sao lưu") || strings.Contains(got, "/secret") {
		t.Fatalf("alert = %q", got)
	}
	if r, _ := m.Report(context.Background()); !r.Backup.Failed || r.Backup.Result != "Sao lưu thất bại" {
		t.Fatalf("failed backup = %+v", r.Backup)
	}
	m.RecordBackup(at, 100, false, ErrUpload)
	if got := h.next(t); !strings.Contains(got, "tải lên") {
		t.Fatalf("upload alert = %q", got)
	}
	if r, _ := m.Report(context.Background()); !r.Backup.Failed || r.Backup.Bytes != 100 || r.Backup.Result != "Đã sao lưu trên máy, tải lên kho S3 thất bại" {
		t.Fatalf("upload failed = %+v", r.Backup)
	}
}

func TestStorageByUser(t *testing.T) {
	clk := newClock()
	m := healthMonitor(t, clk, 50, ChromeOK, nil)
	ctx := context.Background()
	for _, q := range []string{
		`INSERT INTO users (id, email, created_at) VALUES (1, 'a@x.test', 0), (2, 'b@x.test', 0), (3, 'c@x.test', 0)`,
		`INSERT INTO pages (id, owner_id, title, current_version, created_at, updated_at, deleted_at) VALUES
			('p1', 1, 't', 2, 0, 0, NULL), ('p2', 2, 't', 1, 0, 0, NULL), ('p3', 2, 't', 1, 0, 0, 5)`,
		`INSERT INTO page_versions(page_id, version, created_by, created_at, size_bytes) VALUES
			('p1', 1, 1, 0, 100), ('p1', 2, 1, 0, 50), ('p2', 1, 2, 0, 10), ('p3', 1, 2, 0, 1000)`,
		`INSERT INTO live_stores(page_id, seq, bytes, records) VALUES ('p2', 1, 7, 1)`,
	} {
		if _, err := m.o.DB.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	r, err := m.Report(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []UserStorage{{"b@x.test", 2, 1017}, {"a@x.test", 1, 150}}
	if len(r.Storage) != 2 || r.Storage[0] != want[0] || r.Storage[1] != want[1] {
		t.Fatalf("storage = %+v", r.Storage)
	}
}
