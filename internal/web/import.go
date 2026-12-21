package web

import (
	"encoding/json"
	"net/http"

	"teampages/internal/auth"
	"teampages/internal/importer"
)

const importOverhead = 1 << 20

func writeImport(w http.ResponseWriter, status int, st importer.Status, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	var body any = st
	if err != nil {
		code, msg := importer.Message(err)
		status, body = code, map[string]string{"error": msg}
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func (h pageHandlers) importStart(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	name, data, err := importer.ReadUpload(r, h.d.Import.MaxUpload())
	if err != nil {
		writeImport(w, 0, importer.Status{}, err)
		return
	}
	st, err := h.d.Import.StartAs(u, name, data, r.URL.Query().Get("as"))
	writeImport(w, http.StatusAccepted, st, err)
}

func (h pageHandlers) importStatus(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	st, err := h.d.Import.Status(u.ID)
	writeImport(w, http.StatusOK, st, err)
}

func (h pageHandlers) importCancel(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	st, err := h.d.Import.Cancel(u.ID)
	writeImport(w, http.StatusOK, st, err)
}
