package config

import (
	"path/filepath"
	"testing"
)

func TestLoad_Backup(t *testing.T) {
	env := validEnv()
	c, err := Load(getenv(env))
	if err != nil {
		t.Fatal(err)
	}
	if c.BackupDir != filepath.Join(env["TP_DATA_DIR"], "backups") || c.BackupS3.Endpoint != "" {
		t.Fatalf("defaults: %q %+v", c.BackupDir, c.BackupS3)
	}
	env["TP_BACKUP_DIR"] = "/srv/bk"
	env["TP_BACKUP_S3_ENDPOINT"] = "https://s3.example.test"
	env["TP_BACKUP_S3_BUCKET"] = "b"
	env["TP_BACKUP_S3_KEY_ID"] = "k"
	env["TP_BACKUP_S3_SECRET"] = "s"
	env["TP_BACKUP_S3_REGION"] = "r"
	if c, err = Load(getenv(env)); err != nil || c.BackupDir != "/srv/bk" || c.BackupS3.Secret != "s" || c.BackupS3.Region != "r" {
		t.Fatalf("set: %+v %v", c.BackupS3, err)
	}
	for _, bad := range []map[string]string{
		{"TP_BACKUP_S3_ENDPOINT": "http://s3.example.test"},
		{"TP_BACKUP_S3_SECRET": ""},
		{"TP_BACKUP_DIR": filepath.Join(env["TP_DATA_DIR"], "pages", "x")},
	} {
		e := map[string]string{}
		for k, v := range env {
			e[k] = v
		}
		for k, v := range bad {
			e[k] = v
		}
		if _, err := Load(getenv(e)); err == nil {
			t.Errorf("accepted %v", bad)
		}
	}
}
