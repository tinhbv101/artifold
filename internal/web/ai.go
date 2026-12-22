package web

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"teampages/internal/i18n"
	"unicode/utf16"
	"unicode/utf8"

	"teampages/internal/ai"
	"teampages/internal/auth"
	"teampages/internal/live"
	"teampages/internal/pages"
)

const (
	aiBodyLimit  = 256 << 10
	aiNoKeyToast = "Bạn chưa thêm khoá AI nên AI không trả lời. Vào Cài đặt › Trợ lý AI để thêm khoá của bạn."
)

type aiRow struct {
	ai.ProviderInfo
	Key *ai.KeyInfo
}

type aiView struct {
	Rows     []aiRow
	Semantic *semanticView
}

func (h pageHandlers) aiData(r *http.Request) (viewData, error) {
	v := h.data(r, "nav.settings")
	keys, err := h.d.AI.Store.List(r.Context(), v.User.ID)
	if err != nil {
		return v, err
	}
	view := &aiView{}
	for _, p := range ai.Providers {
		row := aiRow{ProviderInfo: p}
		for i := range keys {
			if keys[i].Provider == p.ID {
				row.Key = &keys[i]
			}
		}
		view.Rows = append(view.Rows, row)
	}
	if h.d.Semantic != nil {
		if view.Semantic, err = h.semanticData(r, v.User.ID, keys); err != nil {
			return v, err
		}
	}
	v.AI = view
	return v, nil
}

func (h pageHandlers) aiSettings(w http.ResponseWriter, r *http.Request) {
	v, err := h.aiData(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	render(w, "ai", "layout", http.StatusOK, v)
}

func (h pageHandlers) aiKeys(w http.ResponseWriter, r *http.Request) {
	v, err := h.aiData(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	render(w, "ai", "ai-keys", http.StatusOK, v)
}

func (h pageHandlers) aiAction(do func(r *http.Request, u auth.User) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFrom(r.Context())
		if err := do(r, u); err != nil {
			h.aiFail(w, r, err)
			return
		}
		if r.Header.Get("HX-Request") != "true" {
			http.Redirect(w, r, "/settings/ai", http.StatusSeeOther)
			return
		}
		h.aiKeys(w, r)
	}
}

func (h pageHandlers) aiSave(r *http.Request, u auth.User) error {
	return h.d.AI.SaveKey(r.Context(), u.ID, r.PostFormValue("provider"), r.PostFormValue("key"), r.PostFormValue("model"), r.PostFormValue("base_url"))
}

func (h pageHandlers) aiDelete(r *http.Request, u auth.User) error {
	return h.d.AI.Store.Delete(r.Context(), u.ID, r.PathValue("provider"))
}

func (h pageHandlers) aiDefault(r *http.Request, u auth.User) error {
	return h.d.AI.Store.SetDefault(r.Context(), u.ID, r.PathValue("provider"))
}

func (h pageHandlers) aiTest(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	if err := h.d.AI.Test(r.Context(), u.ID, r.PathValue("provider")); err != nil {
		h.aiFail(w, r, err)
		return
	}
	setToast(w, i18n.Phrase(reqLang(r), "Khoá hoạt động tốt."))
	w.WriteHeader(http.StatusOK)
}

func (h pageHandlers) aiStatus(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(map[string]bool{"on": ai.HasKey(r.Context(), h.d.AI, u.ID)})
}

// setToast escapes non-ASCII as \uXXXX: browsers read response headers as Latin-1, so raw UTF-8 would arrive garbled.
func setToast(w http.ResponseWriter, msg string) {
	b, _ := json.Marshal(map[string]string{"ai-toast": msg})
	var out strings.Builder
	for _, r := range string(b) {
		if r < utf8.RuneSelf {
			out.WriteRune(r)
			continue
		}
		for _, u := range utf16.Encode([]rune{r}) {
			fmt.Fprintf(&out, `\u%04x`, u)
		}
	}
	w.Header().Set("HX-Trigger", out.String())
}

func aiStatusCode(k ai.Kind) int {
	switch k {
	case ai.KindNoKey:
		return http.StatusConflict
	case ai.KindRate, ai.KindQuota:
		return http.StatusTooManyRequests
	case ai.KindTimeout:
		return http.StatusGatewayTimeout
	case ai.KindBusy:
		return http.StatusServiceUnavailable
	case ai.KindUpstream:
		return http.StatusBadGateway
	}
	return http.StatusBadRequest
}

// aiFail answers with the mapped Vietnamese message; anything that is not an *ai.Error goes through fail.
func (h pageHandlers) aiFail(w http.ResponseWriter, r *http.Request, err error) {
	var e *ai.Error
	if !errors.As(err, &e) {
		h.fail(w, r, err)
		return
	}
	http.Error(w, i18n.LocalizeText(e.Error(), reqLang(r)), aiStatusCode(e.Kind))
}

// aiRun streams one AI task for a member as NDJSON lines {"t":…}, then {"done":true} or {"error":…}.
func (h pageHandlers) aiRun(w http.ResponseWriter, r *http.Request) {
	if !fromAppShell(r, h.d.Cfg.AppOrigin) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	u, _ := auth.UserFrom(r.Context())
	var t ai.Task
	if err := json.NewDecoder(io.LimitReader(r.Body, aiBodyLimit)).Decode(&t); err != nil {
		http.Error(w, i18n.Phrase(reqLang(r), "Yêu cầu AI không hợp lệ."), http.StatusBadRequest)
		return
	}
	p, err := h.d.Pages.Get(r.Context(), u, r.PathValue("id"))
	if err == nil && p.DeletedAt != nil {
		err = pages.ErrNotFound
	}
	if err == nil && ai.NeedsEdit(t.Kind) && p.MyRole < pages.RoleEdit {
		err = pages.ErrForbidden
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	rc := http.NewResponseController(w)
	enc := json.NewEncoder(w)
	started := false
	err = h.d.AI.Run(r.Context(), u.ID, p.ID, t, func(s string) error {
		if !started {
			started = true
			w.Header().Set("Content-Type", "application/x-ndjson")
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Accel-Buffering", "no")
			w.WriteHeader(http.StatusOK)
		}
		if err := enc.Encode(map[string]string{"t": s}); err != nil {
			return err
		}
		return rc.Flush()
	})
	if !started {
		if err != nil {
			h.aiFail(w, r, err)
			return
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		w.Header().Set("Cache-Control", "no-store")
	}
	if err != nil {
		enc.Encode(map[string]string{"error": i18n.LocalizeText(ai.UserMessage(err), reqLang(r))})
		return
	}
	enc.Encode(map[string]bool{"done": true})
}

// aiReply answers the member's newest unanswered "@ai" comment in a live thread; the reply lands in the thread in the background.
func (h pageHandlers) aiReply(w http.ResponseWriter, r *http.Request) {
	if !fromAppShell(r, h.d.Cfg.AppOrigin) || h.d.Live == nil {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	u, _ := auth.UserFrom(r.Context())
	p, err := h.d.Pages.Get(r.Context(), u, r.PathValue("id"))
	if err == nil && p.DeletedAt != nil {
		err = pages.ErrNotFound
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if _, err := h.d.AI.ReplyInThread(r.Context(), h.d.Live, p.ID, p.LiveKind, live.Author{ID: u.ID, Name: cmp.Or(u.Name, u.Email)}); err != nil {
		h.aiFail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	io.WriteString(w, `{"ok":true}`)
}

// postComment adds a page comment; "@ai question" also gets an AI reply with the asker's own key, or a private hint.
func (h pageHandlers) postComment(w http.ResponseWriter, r *http.Request) {
	h.commentAction(func(r *http.Request, u auth.User, id string) error {
		body := r.PostFormValue("body")
		if _, err := h.d.Pages.AddComment(r.Context(), u, id, body); err != nil {
			return err
		}
		q, ok := ai.IsAsk(body)
		if !ok || h.d.AI == nil {
			return nil
		}
		if !ai.HasKey(r.Context(), h.d.AI, u.ID) {
			setToast(w, i18n.Phrase(reqLang(r), aiNoKeyToast))
			return nil
		}
		c, err := h.d.Pages.AddBotComment(r.Context(), u, id, ai.BotName(cmp.Or(u.Name, u.Email)), ai.Placeholder)
		if err != nil {
			return err
		}
		go h.answerComment(context.WithoutCancel(r.Context()), u.ID, id, c.ID, q)
		return nil
	})(w, r)
}

func (h pageHandlers) answerComment(ctx context.Context, uid int64, pageID string, commentID int64, q string) {
	ctx, cancel := context.WithTimeout(ctx, ai.ReplyTimeout)
	defer cancel()
	defer func() {
		if p := recover(); p != nil {
			log.Printf("ai comment %s: panic: %v", pageID, p)
		}
	}()
	reply := h.d.AI.AskOrMessage(ctx, uid, pageID, q)
	if err := h.d.Pages.SetBotComment(ctx, pageID, commentID, reply); err != nil {
		log.Printf("ai comment %s: %v", pageID, err)
	}
}
