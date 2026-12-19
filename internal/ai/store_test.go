package ai

import (
	"bytes"
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"teampages/internal/db"
	"teampages/internal/notion"
)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	for i, email := range []string{"a@example.com", "b@example.com"} {
		if _, err := d.Exec(`INSERT INTO users(id, email, name, created_at) VALUES (?, ?, ?, 0)`, i+1, email, strings.ToUpper(email[:1])); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func testStore(t *testing.T) (*Store, *sql.DB) {
	t.Helper()
	d := testDB(t)
	s, err := notion.NewSealer([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	return NewStore(d, s, func() time.Time { return time.Unix(1000, 0) }), d
}

func TestStoreSealsAndMasks(t *testing.T) {
	st, d := testStore(t)
	ctx := context.Background()
	if err := st.Save(ctx, 1, "anthropic", "sk-ant-api03-abcdefWXYZ", "claude-x", ""); err != nil {
		t.Fatal(err)
	}
	var sealed []byte
	var hint string
	if err := d.QueryRow(`SELECT sealed, hint FROM ai_keys WHERE user_id = 1`).Scan(&sealed, &hint); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("abcdefWXYZ")) || strings.Contains(hint, "abcdef") || hint != "…WXYZ" {
		t.Fatalf("sealed %q hint %q", sealed, hint)
	}
	list, err := st.List(ctx, 1)
	if err != nil || len(list) != 1 || list[0].Hint != "…WXYZ" || list[0].Model != "claude-x" || !list[0].Default {
		t.Fatalf("list = %+v, %v", list, err)
	}
	c, err := st.Credential(ctx, 1, "")
	if err != nil || c.Key != "sk-ant-api03-abcdefWXYZ" || c.Provider != "anthropic" || c.Model != "claude-x" {
		t.Fatalf("cred = %+v, %v", c, err)
	}
	if _, err := st.Credential(ctx, 2, ""); !IsKind(err, KindNoKey) {
		t.Fatalf("other user must not get a key: %v", err)
	}
	if _, err := d.Exec(`UPDATE ai_keys SET user_id = 2 WHERE user_id = 1`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Credential(ctx, 2, ""); err == nil {
		t.Fatal("a sealed key copied to another user must not open")
	}
}

func TestStoreShortKeyHint(t *testing.T) {
	st, _ := testStore(t)
	ctx := context.Background()
	if err := st.Save(ctx, 1, "openai", "short", "", ""); err != nil {
		t.Fatal(err)
	}
	list, _ := st.List(ctx, 1)
	if list[0].Hint != "••••" {
		t.Fatalf("hint = %q", list[0].Hint)
	}
}

func TestStoreUpdateKeepsKeyAndDefault(t *testing.T) {
	st, _ := testStore(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.Save(ctx, 1, "openai", "sk-first-key-1111", "gpt-a", ""))
	must(st.Save(ctx, 1, "gemini", "AIza-second-2222", "gem-a", ""))
	must(st.Save(ctx, 1, "openai", "", "gpt-b", ""))
	c, err := st.Credential(ctx, 1, "")
	if err != nil || c.Provider != "openai" || c.Key != "sk-first-key-1111" || c.Model != "gpt-b" {
		t.Fatalf("cred = %+v, %v", c, err)
	}
	must(st.SetDefault(ctx, 1, "gemini"))
	if c, _ := st.Credential(ctx, 1, ""); c.Provider != "gemini" {
		t.Fatalf("default = %s", c.Provider)
	}
	must(st.Delete(ctx, 1, "gemini"))
	if c, _ := st.Credential(ctx, 1, ""); c.Provider != "openai" {
		t.Fatalf("after delete default = %s", c.Provider)
	}
	if err := st.Save(ctx, 1, "anthropic", "", "", ""); !IsKind(err, KindInput) {
		t.Fatalf("new provider without key: %v", err)
	}
	if err := st.Save(ctx, 1, "nope", "k", "", ""); !IsKind(err, KindInput) {
		t.Fatalf("unknown provider: %v", err)
	}
	if err := st.Save(ctx, 1, "openai", "has space", "", ""); !IsKind(err, KindInput) {
		t.Fatalf("bad key: %v", err)
	}
	if err := st.Save(ctx, 1, "openai", "", strings.Repeat("m", 101), ""); !IsKind(err, KindInput) {
		t.Fatalf("long model: %v", err)
	}
	if err := st.SetDefault(ctx, 1, "anthropic"); err == nil {
		t.Fatal("default for a provider with no key")
	}
}

func TestChangingCustomBaseURLNeedsTheKeyAgain(t *testing.T) {
	st, _ := testStore(t)
	ctx := context.Background()
	if err := st.Save(ctx, 1, "custom", "sk-custom-key-0001", "m1", "https://a.example.test/v1"); err != nil {
		t.Fatal(err)
	}
	if err := st.Save(ctx, 1, "custom", "", "m2", "https://a.example.test/v1"); err != nil {
		t.Fatalf("same address, new model: %v", err)
	}
	if err := st.Save(ctx, 1, "custom", "", "m2", "https://b.example.test/v1"); !IsKind(err, KindInput) {
		t.Fatalf("a new address kept the old key: %v", err)
	}
	if err := st.Save(ctx, 1, "custom", "sk-custom-key-0002", "m2", "https://b.example.test/v1"); err != nil {
		t.Fatal(err)
	}
}
