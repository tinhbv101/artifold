package live

import (
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestViewerWritesOnlyWhereKindAllows(t *testing.T) {
	e := newHTTPEnv(t)
	op := `{"ops":[{"op":"set","coll":"el","id":"a","data":{}}]}`
	_, vh := e.stream(t, e.memberTok(e.page.ID, e.viewer.ID), 0)
	if status, _ := e.post(t, vh.LiveToken, "ops", op); status != 403 {
		t.Fatalf("viewer ops on a kind without ViewerWrites = %d", status)
	}

	var mu sync.Mutex
	var seen []Author
	k := e.srv.kinds["board"]
	k.ViewerWrites = true
	k.Stamp = func(a Author, _ Op, _, merged map[string]json.RawMessage, _ time.Time) (map[string]json.RawMessage, error) {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, a)
		if a.ViewOnly {
			return nil, errors.New("chỉ đề xuất")
		}
		return merged, nil
	}
	e.srv.kinds["board"] = k

	status, raw := e.openStreamRaw(t, e.memberTok(e.page.ID, e.viewer.ID))
	if status != 200 {
		t.Fatalf("stream %d", status)
	}
	var h struct {
		LiveToken string
		Me        struct{ CanEdit, CanSuggest bool }
	}
	must(t, json.Unmarshal(raw, &h))
	if h.Me.CanEdit || !h.Me.CanSuggest || h.LiveToken == "" {
		t.Fatalf("viewer hello = %+v", h)
	}
	if status, body := e.post(t, h.LiveToken, "ops", op); status != 409 {
		t.Errorf("viewer op refused by stamp = %d %s", status, body)
	}
	_, eh := e.stream(t, e.memberTok(e.page.ID, e.editor.ID), 0)
	if status, body := e.post(t, eh.LiveToken, "ops", op); status != 200 {
		t.Errorf("editor op = %d %s", status, body)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 2 || !seen[0].ViewOnly || seen[0].ID != e.viewer.ID || seen[1].ViewOnly {
		t.Errorf("stamped authors = %+v", seen)
	}
}

func (e *httpEnv) openStreamRaw(t *testing.T, tok string) (int, []byte) {
	t.Helper()
	status, c := e.openStream(t, tok, 0)
	if status != 200 {
		return status, nil
	}
	return status, c.next(t, "hello")
}
