package api

import (
	"net/http"

	"teampages/internal/auth"
	"teampages/internal/importer"
)

func importReply(status int, st importer.Status, err error) (int, any, error) {
	if err != nil {
		code, msg := importer.Message(err)
		return code, map[string]string{"error": msg}, nil
	}
	return status, st, nil
}

func (a api) startImport(r *http.Request, u auth.User) (int, any, error) {
	name, data, err := importer.ReadUpload(r, a.d.Import.MaxUpload())
	if err != nil {
		return importReply(0, importer.Status{}, err)
	}
	st, err := a.d.Import.Start(u, name, data)
	return importReply(http.StatusAccepted, st, err)
}

func (a api) importStatus(_ *http.Request, u auth.User) (int, any, error) {
	st, err := a.d.Import.Status(u.ID)
	return importReply(http.StatusOK, st, err)
}

func (a api) cancelImport(_ *http.Request, u auth.User) (int, any, error) {
	st, err := a.d.Import.Cancel(u.ID)
	return importReply(http.StatusOK, st, err)
}
