package config

import (
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
)

// S3 is an S3-compatible bucket for backup uploads; an empty Endpoint turns upload off.
type S3 struct {
	Endpoint, Bucket, KeyID, Secret, Region string
}

func loadBackup(getenv func(string) string, dataDir string) (string, S3, error) {
	dir := getenv("TP_BACKUP_DIR")
	if dir == "" {
		dir = filepath.Join(dataDir, "backups")
	}
	dir, pages := filepath.Clean(dir), filepath.Join(dataDir, "pages")
	if dir == pages || strings.HasPrefix(dir, pages+string(filepath.Separator)) {
		return "", S3{}, fmt.Errorf("TP_BACKUP_DIR must be outside %s", pages)
	}
	s := S3{getenv("TP_BACKUP_S3_ENDPOINT"), getenv("TP_BACKUP_S3_BUCKET"), getenv("TP_BACKUP_S3_KEY_ID"),
		getenv("TP_BACKUP_S3_SECRET"), getenv("TP_BACKUP_S3_REGION")}
	if s.Endpoint == "" {
		return dir, S3{}, nil
	}
	if s.Bucket == "" || s.KeyID == "" || s.Secret == "" || s.Region == "" {
		return "", S3{}, fmt.Errorf("TP_BACKUP_S3_BUCKET, _KEY_ID, _SECRET and _REGION are required with TP_BACKUP_S3_ENDPOINT")
	}
	u, err := url.Parse(s.Endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" {
		return "", S3{}, fmt.Errorf("TP_BACKUP_S3_ENDPOINT must be a bare https URL")
	}
	return dir, s, nil
}
