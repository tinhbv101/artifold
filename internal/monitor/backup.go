package monitor

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"
)

// ErrUpload marks a backup that was written locally but not uploaded.
var ErrUpload = errors.New("upload failed")

// BackupStatus is the last backup; Result is a fixed label, never the raw error.
type BackupStatus struct {
	At     time.Time
	Bytes  int64
	Result string
	Failed bool
}

type backupState struct {
	mu   sync.Mutex
	last *BackupStatus
}

// UserStorage is the disk a user's pages take: every version's files plus live data, trash included.
type UserStorage struct {
	Email string
	Pages int
	Bytes int64
}

// RecordBackup keeps the last backup's outcome and alerts on failure; err wrapping ErrUpload means only the upload failed.
func (m *Monitor) RecordBackup(at time.Time, bytes int64, uploaded bool, err error) {
	s, kind := BackupStatus{At: at, Bytes: bytes, Result: "Thành công"}, "backup"
	switch {
	case errors.Is(err, ErrUpload):
		s.Result, s.Failed, kind = "Đã sao lưu trên máy, tải lên kho S3 thất bại", true, "backup_upload"
	case err != nil:
		s.Result, s.Failed = "Sao lưu thất bại", true
	case uploaded:
		s.Result = "Thành công, đã tải lên kho S3"
	}
	m.bk.mu.Lock()
	m.bk.last = &s
	m.bk.mu.Unlock()
	if err != nil {
		log.Printf("backup: %v", err)
		m.Alert(kind, "Sao lưu: "+s.Result+"; xem nhật ký máy chủ")
	}
}

func (m *Monitor) lastBackup() *BackupStatus {
	m.bk.mu.Lock()
	defer m.bk.mu.Unlock()
	if m.bk.last == nil {
		return nil
	}
	s := *m.bk.last
	return &s
}

func (m *Monitor) storage(ctx context.Context) ([]UserStorage, error) {
	rows, err := m.o.DB.QueryContext(ctx, `SELECT u.email, count(p.id),
		coalesce(sum((SELECT sum(v.size_bytes) FROM page_versions v WHERE v.page_id = p.id)), 0) +
		coalesce(sum((SELECT ls.bytes FROM live_stores ls WHERE ls.page_id = p.id)), 0) AS total
		FROM users u JOIN pages p ON p.owner_id = u.id GROUP BY u.id ORDER BY total DESC, u.email`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UserStorage
	for rows.Next() {
		var s UserStorage
		if err := rows.Scan(&s.Email, &s.Pages, &s.Bytes); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
