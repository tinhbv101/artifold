package ai

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Providers lists the supported providers in the order the settings page shows them.
var Providers = []ProviderInfo{
	{ID: "anthropic", Name: "Anthropic (Claude)", Models: []string{"claude-sonnet-5-5", "claude-opus-5-5", "claude-haiku-5-5"}},
	{ID: "openai", Name: "OpenAI (GPT, Codex)", Models: []string{"gpt-6.2-sol"}},
	{ID: "gemini", Name: "Google Gemini", Models: []string{"gemini-2.5-flash"}},
	{ID: "openrouter", Name: "OpenRouter", Models: []string{"anthropic/claude-sonnet-5-5", "openai/gpt-6.2-sol", "google/gemini-2.5-flash"}},
	{ID: "custom", Name: "Máy chủ tương thích OpenAI", Custom: true},
}

type ProviderInfo struct {
	ID, Name string
	Models   []string
	Custom   bool
}

func providerInfo(id string) (ProviderInfo, bool) {
	i := slices.IndexFunc(Providers, func(p ProviderInfo) bool { return p.ID == id })
	if i < 0 {
		return ProviderInfo{}, false
	}
	return Providers[i], true
}

// Sealer encrypts keys at rest bound to their user; notion.Sealer implements it.
type Sealer interface {
	Seal(user int64, plain []byte) ([]byte, error)
	Open(user int64, sealed []byte) ([]byte, error)
}

// KeyInfo is what the browser may see of a saved key: never the key itself.
type KeyInfo struct {
	Provider, Hint, Model, BaseURL string
	Default                        bool
}

type Cred struct {
	Provider, Key, Model, BaseURL string
}

type Store struct {
	db  *sql.DB
	s   Sealer
	now func() time.Time
}

func NewStore(db *sql.DB, s Sealer, now func() time.Time) *Store {
	return &Store{db: db, s: s, now: now}
}

const (
	maxKeyLen   = 500
	maxModelLen = 100
	maxURLLen   = 300
)

func hint(key string) string {
	if utf8.RuneCountInString(key) < 12 {
		return "••••"
	}
	return "…" + key[len(key)-4:]
}

func validKey(k string) bool {
	return k != "" && len(k) <= maxKeyLen && !strings.ContainsFunc(k, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || r > unicode.MaxASCII })
}

func validModel(m string) bool {
	return len(m) <= maxModelLen && !strings.ContainsFunc(m, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}

// Save adds or replaces a key; an empty key keeps the saved one and only changes model and base URL.
func (st *Store) Save(ctx context.Context, uid int64, provider, key, model, baseURL string) error {
	if _, ok := providerInfo(provider); !ok {
		return inputErr("Nhà cung cấp không được hỗ trợ.")
	}
	key, model, baseURL = strings.TrimSpace(key), strings.TrimSpace(model), strings.TrimSpace(baseURL)
	if !validModel(model) {
		return inputErr("Tên mô hình tối đa 100 ký tự, không có khoảng trắng.")
	}
	if len(baseURL) > maxURLLen {
		return inputErr("Địa chỉ máy chủ quá dài.")
	}
	now := st.now().Unix()
	if key == "" {
		var stored string
		err := st.db.QueryRowContext(ctx, `SELECT base_url FROM ai_keys WHERE user_id = ? AND provider = ?`, uid, provider).Scan(&stored)
		if err == nil && stored != baseURL {
			return inputErr("Đổi địa chỉ máy chủ thì hãy nhập lại khoá API.")
		}
		res, err := st.db.ExecContext(ctx, `UPDATE ai_keys SET model = ?, base_url = ?, updated_at = ? WHERE user_id = ? AND provider = ?`,
			model, baseURL, now, uid, provider)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return errors.Join(err, inputErr("Nhập khoá API."))
		}
		return nil
	}
	if !validKey(key) {
		return inputErr("Khoá API không hợp lệ: tối đa 500 ký tự, không có khoảng trắng.")
	}
	sealed, err := st.s.Seal(uid, []byte(key))
	if err != nil {
		return err
	}
	_, err = st.db.ExecContext(ctx, `INSERT INTO ai_keys(user_id, provider, sealed, hint, model, base_url, is_default, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, NOT EXISTS (SELECT 1 FROM ai_keys WHERE user_id = ? AND is_default = 1), ?)
		ON CONFLICT(user_id, provider) DO UPDATE SET sealed = excluded.sealed, hint = excluded.hint, model = excluded.model,
		base_url = excluded.base_url, updated_at = excluded.updated_at`,
		uid, provider, sealed, hint(key), model, baseURL, uid, now)
	return err
}

func (st *Store) List(ctx context.Context, uid int64) ([]KeyInfo, error) {
	rows, err := st.db.QueryContext(ctx, `SELECT provider, hint, model, base_url, is_default FROM ai_keys WHERE user_id = ?`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []KeyInfo
	for rows.Next() {
		var k KeyInfo
		if err := rows.Scan(&k.Provider, &k.Hint, &k.Model, &k.BaseURL, &k.Default); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	slices.SortFunc(out, func(a, b KeyInfo) int { return providerOrder(a.Provider) - providerOrder(b.Provider) })
	return out, rows.Err()
}

func providerOrder(id string) int {
	return slices.IndexFunc(Providers, func(p ProviderInfo) bool { return p.ID == id })
}

func (st *Store) Delete(ctx context.Context, uid int64, provider string) error {
	_, err := st.db.ExecContext(ctx, `DELETE FROM ai_keys WHERE user_id = ? AND provider = ?`, uid, provider)
	return err
}

func (st *Store) SetDefault(ctx context.Context, uid int64, provider string) error {
	tx, err := st.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE ai_keys SET is_default = (provider = ?) WHERE user_id = ?`, provider, uid)
	if err != nil {
		return err
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM ai_keys WHERE user_id = ? AND provider = ?`, uid, provider).Scan(&n); err != nil {
		return err
	}
	if _, err := res.RowsAffected(); err != nil || n == 0 {
		return errors.Join(err, &Error{Kind: KindNoKey})
	}
	return tx.Commit()
}

func (st *Store) HasKey(ctx context.Context, uid int64) (bool, error) {
	var n int
	err := st.db.QueryRowContext(ctx, `SELECT count(*) FROM ai_keys WHERE user_id = ?`, uid).Scan(&n)
	return n > 0, err
}

// Credential opens uid's key for provider, or the default (then the first saved) when provider is "".
func (st *Store) Credential(ctx context.Context, uid int64, provider string) (Cred, error) {
	list, err := st.List(ctx, uid)
	if err != nil {
		return Cred{}, err
	}
	i := slices.IndexFunc(list, func(k KeyInfo) bool { return k.Provider == provider || (provider == "" && k.Default) })
	if i < 0 && provider == "" && len(list) > 0 {
		i = 0
	}
	if i < 0 {
		return Cred{}, &Error{Kind: KindNoKey}
	}
	k := list[i]
	var sealed []byte
	if err := st.db.QueryRowContext(ctx, `SELECT sealed FROM ai_keys WHERE user_id = ? AND provider = ?`, uid, k.Provider).Scan(&sealed); err != nil {
		return Cred{}, err
	}
	plain, err := st.s.Open(uid, sealed)
	if err != nil {
		return Cred{}, &Error{Kind: KindKey}
	}
	return Cred{Provider: k.Provider, Key: string(plain), Model: k.Model, BaseURL: k.BaseURL}, nil
}
