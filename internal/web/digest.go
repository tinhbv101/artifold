package web

import (
	"log"
	"net/http"
	"teampages/internal/i18n"
	"time"

	"teampages/internal/digest"
)

type digestView struct {
	Enabled bool
	Freq    string
	Token   string
	Done    bool
}

func (h pageHandlers) digestSettings(v *viewData, r *http.Request) error {
	if h.d.Digest == nil {
		return nil
	}
	f, err := h.d.Digest.Freq(r.Context(), v.User.ID)
	v.Digest = &digestView{Enabled: h.d.Digest.Enabled(), Freq: f}
	return err
}

func (h pageHandlers) setDigest(w http.ResponseWriter, r *http.Request) {
	u := h.data(r, "").User
	if err := h.d.Digest.SetFreq(r.Context(), u.ID, r.PostFormValue("freq"), time.Now()); err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/keys#digest-title", http.StatusSeeOther)
}

// unsubscribe needs no session: the signed token in the path is the credential, and mail clients POST it cross-site (RFC 8058).
func (h pageHandlers) unsubscribe(w http.ResponseWriter, r *http.Request) {
	tok, now := r.PathValue("token"), time.Now()
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if _, err := digest.VerifyUnsubscribe(h.d.Cfg.SigningKey, tok, now); err != nil {
		render(w, "error", "layout", http.StatusBadRequest, viewData{Lang: i18n.ForRequest(r, ""), Title: i18n.T(i18n.ForRequest(r, ""), "unsubscribe.unsubscribe"), Status: http.StatusBadRequest, Msg: i18n.LocalizePage(err, i18n.ForRequest(r, ""))})
		return
	}
	v := viewData{Lang: i18n.ForRequest(r, ""), Title: i18n.T(i18n.ForRequest(r, ""), "unsubscribe.unsubscribe"), Digest: &digestView{Token: tok}}
	if r.Method == http.MethodPost {
		if err := h.d.Digest.Unsubscribe(r.Context(), tok, now); err != nil {
			log.Printf("digest unsubscribe: %v", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		v.Digest.Done = true
	}
	render(w, "unsubscribe", "layout", http.StatusOK, v)
}
