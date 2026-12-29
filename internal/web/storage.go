package web

import (
	"net/http"
	"strconv"
	"strings"
	"teampages/internal/i18n"

	"teampages/internal/auth"
	"teampages/internal/pages"
)

type storageHandlers struct{ pageHandlers }

func (h storageHandlers) routes(mux *http.ServeMux, read, write func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /admin/storage", read(h.adminOnly(h.page)))
	mux.Handle("POST /admin/storage/trash", write(h.adminOnly(h.userAction(h.setTrashDays))))
	mux.Handle("POST /admin/storage/default", write(h.adminOnly(h.userAction(h.setDefaultQuota))))
	mux.Handle("POST /admin/storage/quota", write(h.adminOnly(h.userAction(h.setQuota))))
	mux.Handle("POST /admin/workspaces/{wid}/retention", write(h.adminOnly(h.userAction(h.setRetention))))
}

func formInt(r *http.Request, key string) (int64, error) {
	n, err := strconv.ParseInt(r.PostFormValue(key), 10, 64)
	if err != nil || n < 0 {
		return 0, i18n.Wrap(pages.ErrInvalid, "{0} phải là số không âm", key)
	}
	return n, nil
}

func (h storageHandlers) page(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "common.storage")
	var err error
	if v.Usages, err = h.d.Pages.Usages(r.Context(), v.User); err != nil {
		h.fail(w, r, err)
		return
	}
	if v.DefaultQuota, err = h.d.Pages.DefaultQuota(r.Context()); err != nil {
		h.fail(w, r, err)
		return
	}
	if v.TrashDays, err = h.d.Pages.TrashDays(r.Context()); err != nil {
		h.fail(w, r, err)
		return
	}
	v.TrashDefault = int(h.d.Cfg.TrashRetention.Hours() / 24)
	render(w, "storage", "layout", http.StatusOK, v)
}

func (h storageHandlers) setTrashDays(r *http.Request, u auth.User) (string, error) {
	days, err := formInt(r, "days")
	if err != nil {
		return "", err
	}
	return "/admin/storage", h.d.Pages.SetTrashDays(r.Context(), u, int(days))
}

func formMB(r *http.Request) (int64, error) {
	mb, err := formInt(r, "mb")
	if err != nil || mb > 1<<30 {
		return 0, i18n.Wrap(pages.ErrInvalid, "hạn mức phải là số MB không âm")
	}
	return mb << 20, nil
}

func (h storageHandlers) setDefaultQuota(r *http.Request, u auth.User) (string, error) {
	n, err := formMB(r)
	if err != nil {
		return "", err
	}
	return "/admin/storage", h.d.Pages.SetDefaultQuota(r.Context(), u, n)
}

// setQuota takes an empty limit as the default one.
func (h storageHandlers) setQuota(r *http.Request, u auth.User) (string, error) {
	uid, err := formInt(r, "user")
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(r.PostFormValue("mb")) == "" {
		return "/admin/storage", h.d.Pages.UseDefaultQuota(r.Context(), u, uid)
	}
	n, err := formMB(r)
	if err != nil {
		return "", err
	}
	return "/admin/storage", h.d.Pages.SetQuota(r.Context(), u, uid, n)
}

func (h storageHandlers) setRetention(r *http.Request, u auth.User) (string, error) {
	wid, err := pathID(r, "wid")
	if err != nil {
		return "", err
	}
	days, err := formInt(r, "days")
	if err != nil {
		return "", err
	}
	grace, err := formInt(r, "grace")
	if err != nil {
		return "", err
	}
	return "/admin/workspaces", h.d.Pages.SetRetention(r.Context(), u, wid, int(days), int(grace))
}
