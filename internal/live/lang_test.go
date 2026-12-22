package live

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"teampages/internal/pages"
)

func TestRefusedOpsSpeakTheWritersLanguage(t *testing.T) {
	e := newHTTPEnv(t)
	e.srv.SetUserLang(func(ctx context.Context, id int64) (string, error) {
		u, err := e.users.UserByID(ctx, id)
		return u.Lang, err
	})
	must(t, e.users.SetLang(context.Background(), e.editor.ID, "en"))
	_, eh := e.stream(t, e.memberTok(e.page.ID, e.editor.ID), 0)
	status, body := e.post(t, eh.LiveToken, "ops", `{"ops":[]}`)
	if status != 409 || !strings.Contains(body, `"error":"no operations"`) {
		t.Fatalf("en = %d %s", status, body)
	}
	_, vh := e.stream(t, e.memberTok(e.page.ID, e.viewer.ID), 0)
	if status, body := e.post(t, vh.LiveToken, "ops", `{"ops":[]}`); status != 403 || !strings.Contains(body, "bạn chỉ có quyền xem") {
		t.Fatalf("vi viewer = %d %s", status, body)
	}
}

func TestDraftAndFormRepliesSpeakTheReadersLanguage(t *testing.T) {
	e := newHTTPEnv(t)
	e.srv.SetUserLang(func(ctx context.Context, id int64) (string, error) { return "en", nil })
	r := httptest.NewRequest("POST", "/", nil)
	w := httptest.NewRecorder()
	if !e.srv.draftFail(w, r, e.viewer.ID, e.page.ID, pages.ErrForbidden) || strings.Contains(w.Body.String(), "bản nháp") {
		t.Errorf("draft refusal = %s", w.Body)
	}
	reply := map[string]any{"error": "biểu mẫu đã đóng", "fields": map[string]string{"f1": "Câu này bắt buộc"}}
	r.Header.Set("Accept-Language", "en")
	said := e.srv.sayFields(r, 0, reply)
	if got := said["fields"].(map[string]string)["f1"]; strings.Contains(got, "bắt buộc") {
		t.Errorf("field message = %q", got)
	}
}
