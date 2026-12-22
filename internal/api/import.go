package api

import (
	"net/http"

	"teampages/internal/auth"
	"teampages/internal/importer"
)

func importReply(r *http.Request, status int, st importer.Status, err error) (int, any, error) {
	if err != nil {
		code, msg := importer.Message(err)
		return code, map[string]string{"error": msg}, nil
	}
	return status, st.In(reqLang(r)), nil
}

func (a api) startImport(r *http.Request, u auth.User) (int, any, error) {
	name, data, err := importer.ReadUpload(r, a.d.Import.MaxUpload())
	if err != nil {
		return importReply(r, 0, importer.Status{}, err)
	}
	st, err := a.d.Import.Start(u, name, data)
	return importReply(r, http.StatusAccepted, st, err)
}

func (a api) importStatus(r *http.Request, u auth.User) (int, any, error) {
	st, err := a.d.Import.Status(u.ID)
	return importReply(r, http.StatusOK, st, err)
}

func (a api) cancelImport(r *http.Request, u auth.User) (int, any, error) {
	st, err := a.d.Import.Cancel(u.ID)
	return importReply(r, http.StatusOK, st, err)
}
