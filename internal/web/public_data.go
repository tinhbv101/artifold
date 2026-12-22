package web

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/live/dashboard"
)

// exposedError stops a public link that would show dashboard data until the owner confirms; hash names the sources asked about.
type exposedError struct{ titles, hash string }

func (e *exposedError) Error() string { return "public link shows data from " + e.titles }

func (h pageHandlers) confirmExposed(r *http.Request, u auth.User, id string) error {
	p, err := h.d.Pages.Get(r.Context(), u, id)
	if err != nil || p.LiveKind != dashboard.Kind.Name {
		return err
	}
	link, err := h.d.Pages.PublicLinkOptions(r.Context(), u, id)
	if err != nil || link.Token != "" {
		return err
	}
	sources, err := dashboard.Exposed(r.Context(), h.d.Live, u.ID, id)
	if err != nil || len(sources) == 0 {
		return err
	}
	var ids, titles []string
	for _, s := range sources {
		ids, titles = append(ids, s.ID), append(titles, "“"+s.Name+"”")
	}
	sum := sha256.Sum256([]byte(strings.Join(ids, "\n")))
	hash := hex.EncodeToString(sum[:8])
	if r.PostFormValue("confirm") == hash {
		return nil
	}
	return &exposedError{strings.Join(titles, ", "), hash}
}

func (h pageHandlers) askExposed(w http.ResponseWriter, r *http.Request, e *exposedError) {
	h.askConfirm(w, r, map[string]any{"error": i18n.T(reqLang(r), "share-dialog.dashboard_data_public_0", e.titles), "confirm": e.hash},
		audienceView{Exposed: e.titles, Hash: e.hash})
}
