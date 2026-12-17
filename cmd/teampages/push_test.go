package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"teampages/internal/config"
)

func TestNewPushSkipsBrokenProviders(t *testing.T) {
	dir := t.TempDir()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	p8 := filepath.Join(dir, "apns.p8")
	if err := os.WriteFile(p8, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{FCMCredentials: filepath.Join(dir, "missing.json"),
		APNSKey: p8, APNSKeyID: "KEY123", APNSTeamID: "TEAM123", APNSTopic: "com.example.app"}
	senders, providers := newPush(cfg)
	if fmt.Sprint(providers) != "[apns]" || senders["apns"] == nil || senders["apns_sandbox"] == nil || senders["fcm"] != nil {
		t.Errorf("providers = %v, senders = %v", providers, senders)
	}
	if s, p := newPush(config.Config{}); len(s) != 0 || len(p) != 0 {
		t.Errorf("no config: %v %v", s, p)
	}
}
