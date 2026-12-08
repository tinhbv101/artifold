package live

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Limits from the spec; constants for now, may become config later.
const (
	MaxRecords     = 2000
	MaxRecordBytes = 200 << 10
	MaxPageBytes   = 4 << 20
	MaxOps         = 100
)

var (
	ErrLimit    = errors.New("vượt giới hạn")
	ErrConflict = errors.New("dữ liệu đã bị thay đổi")
	// ErrStale means the requested changes were purged; the caller must take a full snapshot.
	ErrStale = errors.New("dữ liệu quá cũ")

	idRe   = regexp.MustCompile(`^[A-Za-z0-9_.~:@+-]{1,40}$`)
	collRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,19}$`)
)

type Author struct {
	ID   int64
	Name string
}

type Op struct {
	Op     string                     `json:"op"`
	Coll   string                     `json:"coll"`
	ID     string                     `json:"id"`
	Data   json.RawMessage            `json:"data,omitempty"`
	Fields map[string]json.RawMessage `json:"fields,omitempty"`
	IfSeq  *int64                     `json:"if_seq,omitempty"`
}

type Record struct {
	Coll    string          `json:"coll"`
	ID      string          `json:"id"`
	Data    json.RawMessage `json:"data,omitempty"`
	Seq     int64           `json:"seq"`
	Deleted bool            `json:"deleted,omitempty"`
}

// Validator checks the merged object of a set or patch; its error text is shown to users.
// It runs inside Apply's transaction on a single-connection pool, so it must not touch the database.
type Validator func(coll, id string, data map[string]json.RawMessage) error

// Result of Apply; Skipped lists ids of patch/delete ops dropped because the record was missing or deleted.
type Result struct {
	Seq     int64    `json:"seq"`
	Applied []Record `json:"applied"`
	Skipped []string `json:"skipped"`
}

type RefusedError struct {
	IDs    []string
	Reason string
}

func (e *RefusedError) Error() string { return e.Reason }

// ConflictError names the record whose if_seq was stale; it matches ErrConflict.
type ConflictError struct{ ID string }

func (e *ConflictError) Error() string        { return ErrConflict.Error() + ": " + e.ID }
func (e *ConflictError) Is(target error) bool { return target == ErrConflict }

func refuse(id, reason string) *RefusedError {
	return &RefusedError{IDs: []string{id}, Reason: reason}
}

func checkOpShape(o Op) error {
	if !collRe.MatchString(o.Coll) {
		return refuse(o.ID, "tên nhóm không hợp lệ")
	}
	if !idRe.MatchString(o.ID) || strings.Trim(o.ID, ".") == "" {
		return refuse(o.ID, "mã phần tử không hợp lệ")
	}
	switch o.Op {
	case "patch":
		if len(o.Fields) == 0 {
			return refuse(o.ID, "thiếu trường cần sửa")
		}
		return nil
	case "set", "delete":
		return nil
	}
	return refuse(o.ID, "thao tác không hợp lệ")
}

// parseObject accepts only a JSON object.
func parseObject(raw json.RawMessage) (map[string]json.RawMessage, bool) {
	var m map[string]json.RawMessage
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || t[0] != '{' || json.Unmarshal(t, &m) != nil {
		return nil, false
	}
	return m, true
}

func isNull(v json.RawMessage) bool { return string(bytes.TrimSpace(v)) == "null" }

func limitErr(format string, a ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrLimit}, a...)...)
}
