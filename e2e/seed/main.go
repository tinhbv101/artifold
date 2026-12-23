// Command seed prepares and adjusts the temporary data directory of the browser suite.
package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"teampages/internal/archive"
	"teampages/internal/auth"
	"teampages/internal/db"
)

type person struct {
	Email string `json:"email"`
	Name  string `json:"name"`
	Guest bool   `json:"guest"`
	Fresh bool   `json:"fresh"`
	Lang  string `json:"lang"`
}

type account struct {
	ID      int64  `json:"id"`
	Session string `json:"session"`
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "seed:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) < 2 {
		return errors.New("usage: seed users|cert|backup|expire|session <dir> [page or user id]")
	}
	switch args[0] {
	case "users":
		return users(args[1])
	case "cert":
		return cert(args[1])
	case "expire":
		return expire(args[1], args[2])
	case "backup":
		return backup(args[1])
	case "session":
		return session(args[1], args[2])
	}
	return fmt.Errorf("unknown command %q", args[0])
}

func users(dir string) error {
	var people []person
	if err := json.NewDecoder(os.Stdin).Decode(&people); err != nil {
		return err
	}
	d, err := db.Open(filepath.Join(dir, "app.db"))
	if err != nil {
		return err
	}
	defer d.Close()
	ctx := context.Background()
	store := auth.NewStore(d, os.Getenv("TP_ADMIN_EMAIL"), 24*time.Hour, time.Now)
	out := map[string]account{}
	for _, p := range people {
		if out[p.Email], err = add(ctx, store, p); err != nil {
			return fmt.Errorf("%s: %w", p.Email, err)
		}
	}
	return json.NewEncoder(os.Stdout).Encode(out)
}

func add(ctx context.Context, store *auth.Store, p person) (account, error) {
	if !p.Guest {
		if err := store.AddAllowed(ctx, p.Email); err != nil {
			return account{}, err
		}
	}
	u, err := store.UpsertUser(ctx, p.Email, p.Name, "")
	if err != nil {
		return account{}, err
	}
	if p.Lang != "" {
		if err := store.SetLang(ctx, u.ID, p.Lang); err != nil {
			return account{}, err
		}
	}
	if !p.Fresh {
		for _, tour := range []string{"list", "board", "doc"} {
			if err := store.FinishTour(ctx, u.ID, tour); err != nil {
				return account{}, err
			}
		}
	}
	session, err := store.CreateSession(ctx, u.ID)
	return account{u.ID, session}, err
}

func openLive(dir string) (*sql.DB, error) {
	return sql.Open("sqlite", "file:"+filepath.Join(dir, "app.db")+"?_pragma=busy_timeout(5000)")
}

func backup(dir string) error {
	d, err := openLive(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	_, err = archive.Runner{DB: d, DataDir: dir, Dir: filepath.Join(dir, "backups")}.Run(context.Background(), time.Now())
	return err
}

func session(dir, user string) error {
	id, err := strconv.ParseInt(user, 10, 64)
	if err != nil {
		return err
	}
	d, err := openLive(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	token, err := auth.NewStore(d, os.Getenv("TP_ADMIN_EMAIL"), 24*time.Hour, time.Now).CreateSession(context.Background(), id)
	if err != nil {
		return err
	}
	_, err = fmt.Print(token)
	return err
}

func expire(dir, page string) error {
	d, err := openLive(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	res, err := d.Exec(`UPDATE page_links SET expires_at = ? WHERE page_id = ?`, time.Now().Add(-time.Hour).Unix(), page)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return fmt.Errorf("page %s: %d links changed: %w", page, n, err)
	}
	return nil
}

func cert(dir string) error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	tmpl := x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "e2e fake AI provider"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		return err
	}
	priv, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	return errors.Join(
		os.WriteFile(filepath.Join(dir, "cert.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600),
		os.WriteFile(filepath.Join(dir, "key.pem"), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: priv}), 0o600))
}
