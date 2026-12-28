package api

import (
	"net/http"

	"teampages/internal/auth"
	"teampages/internal/paths"
)

func (a api) pathRoutes(mux *http.ServeMux, j func(handler) http.Handler) {
	mux.Handle("GET /api/v1/paths", j(a.listPaths))
	mux.Handle("POST /api/v1/paths", j(a.addPath))
	mux.Handle("GET /api/v1/paths/{pid}", j(a.getPath))
	mux.Handle("PATCH /api/v1/paths/{pid}", j(a.setPath))
	mux.Handle("DELETE /api/v1/paths/{pid}", j(a.deletePath))
	mux.Handle("POST /api/v1/paths/{pid}/assign", j(a.assignPath))
	mux.Handle("POST /api/v1/paths/{pid}/unassign", j(a.unassignPath))
	mux.Handle("PUT /api/v1/paths/{pid}/leads", j(a.leadPath))
	mux.Handle("PUT /api/v1/paths/{pid}/steps/{sid}/read", j(a.readStep))
	mux.Handle("DELETE /api/v1/paths/{pid}/steps/{sid}/read", j(a.readStep))
}

func (a api) pathOut(status int, p paths.Path, err error) (int, any, error) {
	if err != nil {
		return 0, nil, err
	}
	return status, p.JSON(a.d.Cfg.AppOrigin), nil
}

func (a api) listPaths(r *http.Request, u auth.User) (int, any, error) {
	out, err := a.d.Paths.Listing(r.Context(), u, a.d.Cfg.AppOrigin)
	return http.StatusOK, out, err
}

func (a api) addPath(r *http.Request, u auth.User) (int, any, error) {
	var in paths.Body
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	p, err := a.d.Paths.CreateFrom(r.Context(), u, in)
	return a.pathOut(http.StatusCreated, p, err)
}

func (a api) getPath(r *http.Request, u auth.User) (int, any, error) {
	p, err := a.d.Paths.Get(r.Context(), u, r.PathValue("pid"))
	if readOnlyKey(r) {
		p.People = nil
	}
	return a.pathOut(http.StatusOK, p, err)
}

func (a api) setPath(r *http.Request, u auth.User) (int, any, error) {
	var in paths.Body
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	p, err := a.d.Paths.UpdateFrom(r.Context(), u, r.PathValue("pid"), in)
	return a.pathOut(http.StatusOK, p, err)
}

func (a api) deletePath(r *http.Request, u auth.User) (int, any, error) {
	return http.StatusNoContent, nil, a.d.Paths.Delete(r.Context(), u, r.PathValue("pid"))
}

func (a api) assignPath(r *http.Request, u auth.User) (int, any, error) {
	var in paths.AssignBody
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	out, err := a.d.Paths.AssignFrom(r.Context(), u, r.PathValue("pid"), in)
	return http.StatusOK, out, err
}

func (a api) unassignPath(r *http.Request, u auth.User) (int, any, error) {
	var in struct {
		Email string `json:"email"`
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	return http.StatusNoContent, nil, a.d.Paths.RemoveFrom(r.Context(), u, r.PathValue("pid"), in.Email)
}

func (a api) leadPath(r *http.Request, u auth.User) (int, any, error) {
	var in struct {
		People []string `json:"people"`
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	return http.StatusNoContent, nil, a.d.Paths.LeadsFrom(r.Context(), u, r.PathValue("pid"), in.People)
}

func (a api) readStep(r *http.Request, u auth.User) (int, any, error) {
	_, err := a.d.Paths.Tick(r.Context(), u, r.PathValue("pid"), r.PathValue("sid"), r.Method == http.MethodPut)
	return http.StatusNoContent, nil, err
}
