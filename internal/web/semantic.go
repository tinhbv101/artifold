package web

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"teampages/internal/i18n"

	"teampages/internal/ai"
	"teampages/internal/auth"
	"teampages/internal/semantic"
)

const semOffMsg = "Bạn chưa bật Tìm theo ý nghĩa. Vào Cài đặt › Trợ lý AI để bật."

type semOption struct{ ID, Name, Model string }

type semanticView struct {
	Status    semantic.Status
	Options   []semOption
	Building  bool
	Done, Max int
}

func (h pageHandlers) semanticData(r *http.Request, uid int64, keys []ai.KeyInfo) (*semanticView, error) {
	st, err := h.d.Semantic.Status(r.Context(), uid)
	if err != nil {
		return nil, err
	}
	view := &semanticView{Status: st, Building: st.On && st.Pending > 0 && !st.Paused && !st.Capped, Done: st.Pages - st.Pending, Max: semantic.MaxChunks}
	for _, p := range ai.Providers {
		model, _, ok := ai.EmbedDefault(p.ID)
		if !ok {
			continue
		}
		for _, k := range keys {
			if k.Provider == p.ID {
				view.Options = append(view.Options, semOption{p.ID, p.Name, model})
			}
		}
	}
	return view, nil
}

func (h pageHandlers) semSettings(w http.ResponseWriter, r *http.Request) {
	v, err := h.aiData(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	render(w, "ai", "ai-semantic", http.StatusOK, v)
}

// semAction runs a settings change that may reach the provider, so like every AI request it must come from the app shell.
func (h pageHandlers) semAction(do func(r *http.Request, u auth.User) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !fromAppShell(r, h.d.Cfg.AppOrigin) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		u, _ := auth.UserFrom(r.Context())
		if err := do(r, u); err != nil {
			h.aiFail(w, r, err)
			return
		}
		h.semSettings(w, r)
	}
}

func (h pageHandlers) semEnable(r *http.Request, u auth.User) error {
	return h.d.Semantic.Enable(r.Context(), u.ID, r.PostFormValue("provider"), r.PostFormValue("model"))
}

func (h pageHandlers) semControl(r *http.Request, u auth.User) error {
	ctx := r.Context()
	switch r.PathValue("action") {
	case "pause":
		return h.d.Semantic.SetPaused(ctx, u.ID, true)
	case "resume":
		return h.d.Semantic.SetPaused(ctx, u.ID, false)
	case "cancel":
		return h.d.Semantic.Cancel(ctx, u.ID)
	case "delete":
		return h.d.Semantic.Disable(ctx, u.ID)
	}
	return &ai.Error{Kind: ai.KindInput, Detail: "Thao tác không hợp lệ."}
}

func (h pageHandlers) semStatus(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	st, err := h.d.Semantic.Status(r.Context(), u.ID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(map[string]bool{"on": st.On})
}

func (h pageHandlers) semFail(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, semantic.ErrOff) {
		http.Error(w, i18n.Phrase(reqLang(r), semOffMsg), http.StatusConflict)
		return
	}
	h.aiFail(w, r, err)
}

func (h pageHandlers) semQuestion(w http.ResponseWriter, r *http.Request) (auth.User, string, bool) {
	if !fromAppShell(r, h.d.Cfg.AppOrigin) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return auth.User{}, "", false
	}
	var in struct {
		Q string `json:"q"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, aiBodyLimit)).Decode(&in); err != nil {
		http.Error(w, i18n.Phrase(reqLang(r), "Yêu cầu không hợp lệ."), http.StatusBadRequest)
		return auth.User{}, "", false
	}
	u, _ := auth.UserFrom(r.Context())
	return u, in.Q, true
}

func (h pageHandlers) semSearch(w http.ResponseWriter, r *http.Request) {
	u, q, ok := h.semQuestion(w, r)
	if !ok {
		return
	}
	hits, err := h.d.Semantic.Search(r.Context(), u.ID, q)
	if err != nil {
		h.semFail(w, r, err)
		return
	}
	if hits == nil {
		hits = []semantic.Hit{}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(map[string]any{"pages": hits})
}

// semAsk streams NDJSON: {"sources":[…]} first, then {"t":…} pieces, then {"done":true} or {"error":…}.
func (h pageHandlers) semAsk(w http.ResponseWriter, r *http.Request) {
	u, q, ok := h.semQuestion(w, r)
	if !ok {
		return
	}
	rc := http.NewResponseController(w)
	enc := json.NewEncoder(w)
	started := false
	send := func(v any) error {
		if !started {
			started = true
			w.Header().Set("Content-Type", "application/x-ndjson")
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Accel-Buffering", "no")
			w.WriteHeader(http.StatusOK)
		}
		if err := enc.Encode(v); err != nil {
			return err
		}
		return rc.Flush()
	}
	err := h.d.Semantic.Ask(r.Context(), u.ID, q,
		func(s []semantic.Source) error {
			if s == nil {
				s = []semantic.Source{}
			}
			return send(map[string]any{"sources": s})
		},
		func(t string) error { return send(map[string]string{"t": t}) })
	if !started && err != nil {
		h.semFail(w, r, err)
		return
	}
	if err != nil {
		enc.Encode(map[string]string{"error": i18n.LocalizeText(ai.UserMessage(err), reqLang(r))})
		return
	}
	enc.Encode(map[string]bool{"done": true})
}
