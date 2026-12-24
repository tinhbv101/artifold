package web

import (
	"errors"
	"net/http"
	"slices"
	"strconv"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/notify"
	"teampages/internal/pages"
)

const maxHandoverList = 1000

// handoverView is the screen that changes the owner of pages; Member is set on the administrator's one.
type handoverView struct {
	Path, Error, Keep, To string
	Member                *pages.UserUsage
	Own                   []pages.Page
	More, Below, Changed  bool
	Chosen                []string
	Plan                  *pages.Handover
	Stops                 []string
}

type handoverHandlers struct{ pageHandlers }

func (h handoverHandlers) routes(mux *http.ServeMux, read, write func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /handover", read(h.form))
	mux.Handle("POST /handover", write(h.submit))
	mux.Handle("GET /admin/handover", read(h.adminOnly(h.form)))
	mux.Handle("POST /admin/handover", write(h.adminOnly(h.submit)))
}

func (h handoverHandlers) form(w http.ResponseWriter, r *http.Request) {
	h.show(w, r, http.StatusOK, handoverView{Keep: "edit", Chosen: r.URL.Query()["page"]})
}

func (h handoverHandlers) show(w http.ResponseWriter, r *http.Request, status int, hv handoverView) {
	v := h.data(r, "handover.title")
	var err error
	switch {
	case v.User.External:
		err = pages.ErrNotFound
	case r.URL.Path == "/admin/handover":
		hv.Member, err = h.member(r, v.User)
	case hv.Plan == nil:
		err = h.ownPages(r, v.User, &hv)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	hv.Path = r.URL.Path
	v.Handover = &hv
	render(w, "handover", "layout", status, v)
}

func (h handoverHandlers) member(r *http.Request, u auth.User) (*pages.UserUsage, error) {
	id, err := strconv.ParseInt(r.FormValue("user"), 10, 64)
	if err != nil {
		return nil, pages.ErrNotFound
	}
	all, err := h.d.Pages.Usages(r.Context(), u)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(all, func(x pages.UserUsage) bool { return x.ID == id })
	if i < 0 {
		return nil, pages.ErrNotFound
	}
	return &all[i], nil
}

func (h handoverHandlers) ownPages(r *http.Request, u auth.User, hv *handoverView) error {
	if len(hv.Chosen) == 1 {
		p, err := h.d.Pages.Get(r.Context(), u, hv.Chosen[0])
		if err == nil && (p.MyRole != pages.RoleOwner || p.DeletedAt != nil) {
			err = pages.ErrNotFound
		}
		if err == nil {
			hv.Own = []pages.Page{p}
		}
		if err == nil || r.Method == http.MethodGet {
			return err
		}
	}
	all, err := h.d.Pages.List(r.Context(), u, pages.ListFilter{Tab: pages.TabMine})
	hv.More = len(all) > maxHandoverList
	hv.Own = all[:min(len(all), maxHandoverList)]
	return err
}

func (h handoverHandlers) request(r *http.Request) (pages.HandoverRequest, error) {
	if err := r.ParseForm(); err != nil {
		return pages.HandoverRequest{}, err
	}
	req := pages.HandoverRequest{IDs: r.PostForm["page"], Below: r.PostFormValue("below") == "1", To: r.PostFormValue("email"), Confirm: r.PostFormValue("confirm")}
	if r.URL.Path == "/admin/handover" {
		id, err := strconv.ParseInt(r.PostFormValue("user"), 10, 64)
		if err != nil || id <= 0 {
			return req, pages.ErrNotFound
		}
		req.From, req.IDs = id, nil
	}
	if keep := r.PostFormValue("keep"); keep != "none" {
		role, err := pages.ParseRole(keep)
		if err != nil {
			return req, err
		}
		req.Keep = role
	}
	return req, nil
}

func (h handoverHandlers) submit(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	req, err := h.request(r)
	if errors.Is(err, pages.ErrNotFound) {
		h.fail(w, r, err)
		return
	}
	hv := handoverView{Keep: r.PostFormValue("keep"), To: req.To, Below: req.Below, Chosen: req.IDs}
	if err == nil && req.Confirm != "" {
		_, err = h.d.Pages.HandOver(r.Context(), u, req)
		if err == nil {
			to := "/activity"
			if req.From != 0 {
				to = "/admin/storage"
			}
			http.Redirect(w, r, to, http.StatusSeeOther)
			return
		}
		if changed := (*pages.HandoverChanged)(nil); errors.As(err, &changed) {
			hv.Changed, err = true, nil
		}
	}
	if err == nil {
		var plan pages.Handover
		if plan, err = h.d.Pages.PlanHandover(r.Context(), u, req); err == nil {
			hv.Plan, hv.Stops, hv.Keep = &plan, notify.StopNames(plan.Stops), keepName(plan.Keep)
			status := http.StatusOK
			if hv.Changed {
				status = http.StatusConflict
			}
			h.show(w, r, status, hv)
			return
		}
	}
	if !errors.Is(err, pages.ErrInvalid) {
		h.fail(w, r, err)
		return
	}
	hv.Error = i18n.LocalizePage(err, reqLang(r))
	h.show(w, r, http.StatusBadRequest, hv)
}

func keepName(r pages.Role) string {
	if r == pages.RoleNone {
		return "none"
	}
	return r.String()
}
