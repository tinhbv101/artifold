package api

import (
	"net/http"
	"slices"
	"strconv"

	"teampages/internal/auth"
	"teampages/internal/glossary"
	"teampages/internal/pages"
)

func (a api) glossaryRoutes(mux *http.ServeMux, j func(handler) http.Handler) {
	mux.Handle("GET /api/v1/glossary", j(a.listTerms))
	mux.Handle("POST /api/v1/glossary", j(a.addTerm))
	mux.Handle("PATCH /api/v1/glossary/{tid}", j(a.setTerm))
	mux.Handle("DELETE /api/v1/glossary/{tid}", j(a.deleteTerm))
}

func (a api) listTerms(r *http.Request, u auth.User) (int, any, error) {
	q := r.URL.Query()
	list, err := a.d.Glossary.List(r.Context(), u)
	if err != nil {
		return 0, nil, err
	}
	list = glossary.Search(list, q.Get("q"))
	if q.Has("workspace_id") {
		ws, err := strconv.ParseInt(q.Get("workspace_id"), 10, 64)
		if err != nil {
			return 0, nil, pages.ErrInvalid
		}
		list = slices.DeleteFunc(list, func(t glossary.Term) bool { return t.WorkspaceID != ws })
	}
	return http.StatusOK, map[string]any{"items": list}, nil
}

func (a api) addTerm(r *http.Request, u auth.User) (int, any, error) {
	var in struct {
		Term        string   `json:"term"`
		Spellings   []string `json:"spellings"`
		Meaning     string   `json:"meaning"`
		WorkspaceID int64    `json:"workspace_id"`
		PageID      string   `json:"page_id"`
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	t, err := a.d.Glossary.Add(r.Context(), u, glossary.Input{Term: in.Term, Spellings: in.Spellings, Meaning: in.Meaning, Workspace: in.WorkspaceID, Page: in.PageID})
	return http.StatusCreated, t, err
}

func termID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("tid"), 10, 64)
	if err != nil {
		return 0, pages.ErrNotFound
	}
	return id, nil
}

func (a api) setTerm(r *http.Request, u auth.User) (int, any, error) {
	id, err := termID(r)
	if err != nil {
		return 0, nil, err
	}
	var in glossary.Patch
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	t, err := a.d.Glossary.Update(r.Context(), u, id, in)
	return http.StatusOK, t, err
}

func (a api) deleteTerm(r *http.Request, u auth.User) (int, any, error) {
	id, err := termID(r)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusNoContent, nil, a.d.Glossary.Delete(r.Context(), u, id)
}
