package web

import (
	"cmp"
	"errors"
	"html/template"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/live/form"
	"teampages/internal/pages"
)

var approvalsTmpl = perLang(func(lang string) *template.Template {
	return template.Must(template.Must(tmpl[lang]["error"].Clone()).ParseFS(templateFS, "templates/approvals.html"))
})

type approverChoice struct {
	ID          int64
	Name, Email string
	On          bool
}

// flowSlot is one step in the owner's editor; the last slot is empty and adds a step once it is filled in.
type flowSlot struct {
	N       int
	Saved   bool
	Name    string
	Mode    string
	Choices []approverChoice
	Lost    int
}

// approvalsView feeds the three approval screens: the two lists, one request, and a form's steps.
type approvalsView struct {
	viewData
	Waiting, Mine, Running []form.Request
	Request                *form.Request
	Substitutes            map[int][]approverChoice
	Slots                  []flowSlot
	AllowSelf              bool
	Error                  string
}

type approvalHandlers struct{ pageHandlers }

func (h approvalHandlers) routes(mux *http.ServeMux, read, write func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /approvals", read(h.lists))
	mux.Handle("GET /approvals/{rid}", read(h.request))
	mux.Handle("POST /approvals/{rid}/decide", write(h.change(h.decide)))
	mux.Handle("POST /approvals/{rid}/withdraw", write(h.change(h.withdraw)))
	mux.Handle("POST /approvals/{rid}/replace", write(h.change(h.replace)))
	mux.Handle("GET /a/{id}/approvals", read(h.steps))
	mux.Handle("POST /a/{id}/approvals", write(h.saveSteps))
}

// waitingFunc counts lazily, like unreadFunc.
func (h pageHandlers) waitingFunc(r *http.Request, u auth.User) func() int {
	return func() int {
		if u.ID == 0 || u.External || h.d.Forms == nil {
			return 0
		}
		list, err := h.d.Forms.Waiting(r.Context(), u)
		if err != nil {
			log.Printf("waiting approvals: %v", err)
		}
		return len(list)
	}
}

// answersBlocked reports to a form's owner that its approval steps refuse every answer because the page has its own script.
func (h pageHandlers) answersBlocked(r *http.Request, v viewData) (bool, error) {
	if h.d.Forms == nil || !v.IsOwner || !v.Live || v.TrustedRuntime || v.Page.LiveKind != form.Kind.Name {
		return false, nil
	}
	fl, _, err := h.d.Forms.Flow(r.Context(), v.User, v.Page.ID)
	return len(fl.Steps) > 0, err
}

func renderApprovals(w http.ResponseWriter, status int, v approvalsView) {
	v.AssetVersion = assetVersion
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := approvalsTmpl.For(v.Lang).ExecuteTemplate(w, "layout", v); err != nil {
		log.Printf("render approvals: %v", err)
	}
}

func (h approvalHandlers) lists(w http.ResponseWriter, r *http.Request) {
	v := approvalsView{viewData: h.data(r, "approvals.title")}
	var err error
	if v.Waiting, err = h.d.Forms.Waiting(r.Context(), v.User); err == nil {
		v.Mine, err = h.d.Forms.Mine(r.Context(), v.User)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	renderApprovals(w, http.StatusOK, v)
}

func (h approvalHandlers) request(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("rid"), 10, 64)
	if err != nil {
		h.fail(w, r, pages.ErrNotFound)
		return
	}
	h.show(w, r, id, http.StatusOK, "")
}

func (h approvalHandlers) show(w http.ResponseWriter, r *http.Request, id int64, status int, problem string) {
	v := approvalsView{viewData: h.data(r, "approvals.request"), Error: problem}
	v.Nav = "approvals.title"
	req, err := h.d.Forms.Request(r.Context(), v.User, id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v.Request = &req
	if req.CanReplace {
		_, members, err := h.d.Forms.Flow(r.Context(), v.User, req.FormID)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		v.Substitutes = map[int][]approverChoice{}
		for _, st := range req.Steps {
			if st.N < req.Step {
				continue
			}
			for _, m := range members {
				if m.ID != req.SubmitterID && !slices.ContainsFunc(st.Approvers, func(a form.Approver) bool { return a.ID == m.ID }) {
					v.Substitutes[st.N] = append(v.Substitutes[st.N], approverChoice{ID: m.ID, Name: cmp.Or(m.Name, m.Email), Email: m.Email})
				}
			}
		}
	}
	renderApprovals(w, status, v)
}

func (h approvalHandlers) change(do func(r *http.Request, u auth.User, id int64) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFrom(r.Context())
		id, err := strconv.ParseInt(r.PathValue("rid"), 10, 64)
		if err != nil {
			h.fail(w, r, pages.ErrNotFound)
			return
		}
		err = do(r, u, id)
		switch {
		case errors.Is(err, form.ErrStepClosed):
			h.show(w, r, id, http.StatusConflict, i18n.T(reqLang(r), "approvals.step_closed"))
		case errors.Is(err, form.ErrSheetLocked):
			h.show(w, r, id, http.StatusConflict, "")
		case errors.Is(err, pages.ErrInvalid):
			h.show(w, r, id, http.StatusBadRequest, plainProblem(err, reqLang(r)))
		case err != nil:
			h.fail(w, r, err)
		default:
			http.Redirect(w, r, "/approvals/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
		}
	}
}

func plainProblem(err error, lang string) string {
	return strings.TrimPrefix(i18n.LocalizePage(err, lang), pages.ErrInvalid.Error()+": ")
}

func (h approvalHandlers) decide(r *http.Request, u auth.User, id int64) error {
	step, err := formInt(r, "step")
	if err != nil {
		return err
	}
	_, err = h.d.Forms.Decide(r.Context(), u, id, int(step), r.PostFormValue("decision"), r.PostFormValue("note"))
	return err
}

func (h approvalHandlers) withdraw(r *http.Request, u auth.User, id int64) error {
	_, err := h.d.Forms.Withdraw(r.Context(), u, id)
	return err
}

func (h approvalHandlers) replace(r *http.Request, u auth.User, id int64) error {
	step, err1 := formInt(r, "step")
	from, err2 := formInt(r, "from")
	to, err3 := formInt(r, "to")
	if err := cmp.Or(err1, err2, err3); err != nil {
		return err
	}
	_, err := h.d.Forms.Replace(r.Context(), u, id, int(step), from, to)
	return err
}

func (h approvalHandlers) steps(w http.ResponseWriter, r *http.Request) {
	h.showSteps(w, r, http.StatusOK, nil, "")
}

func (h approvalHandlers) showSteps(w http.ResponseWriter, r *http.Request, status int, posted *form.Flow, problem string) {
	v, id := approvalsView{viewData: h.data(r, "approvals.steps"), Error: problem}, r.PathValue("id")
	fl, members, err := h.d.Forms.Flow(r.Context(), v.User, id)
	if err == nil {
		v.Page, err = h.d.Pages.Get(r.Context(), v.User, id)
	}
	if err == nil {
		v.Running, err = h.d.Forms.Running(r.Context(), v.User, id)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v.AnswersBlocked = !h.d.Pages.TrustedRuntime(v.Page)
	saved := len(fl.Steps)
	if posted != nil {
		fl = *posted
	}
	v.AllowSelf = fl.AllowSelf
	if len(fl.Steps) < form.MaxSteps {
		fl.Steps = append(fl.Steps, form.Step{Mode: form.ModeAny})
	}
	for i, st := range fl.Steps {
		slot := flowSlot{N: i + 1, Saved: i < saved, Name: st.Name, Mode: st.Mode, Lost: len(st.Approvers)}
		for _, m := range members {
			on := slices.Contains(st.Approvers, m.ID)
			if on {
				slot.Lost--
			}
			slot.Choices = append(slot.Choices, approverChoice{m.ID, cmp.Or(m.Name, m.Email), m.Email, on})
		}
		v.Slots = append(v.Slots, slot)
	}
	renderApprovals(w, status, v)
}

func postedFlow(r *http.Request) (form.Flow, error) {
	if err := r.ParseForm(); err != nil {
		return form.Flow{}, err
	}
	fl := form.Flow{AllowSelf: r.PostFormValue("allow_self") == "1"}
	for n := 1; n <= form.MaxSteps; n++ {
		key := "_" + strconv.Itoa(n)
		st := form.Step{Name: r.PostFormValue("name" + key), Mode: r.PostFormValue("mode" + key)}
		for _, raw := range r.PostForm["approver"+key] {
			id, err := strconv.ParseInt(raw, 10, 64)
			if err != nil {
				return fl, pages.ErrInvalid
			}
			st.Approvers = append(st.Approvers, id)
		}
		empty := r.PostFormValue("saved"+key) == "" && strings.TrimSpace(st.Name) == "" && len(st.Approvers) == 0
		if !empty && r.PostFormValue("remove"+key) == "" {
			fl.Steps = append(fl.Steps, st)
		}
	}
	return fl, nil
}

func (h approvalHandlers) saveSteps(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	fl, err := postedFlow(r)
	if err == nil {
		err = h.d.Forms.SetFlow(r.Context(), u, r.PathValue("id"), fl)
	}
	if errors.Is(err, pages.ErrInvalid) {
		h.showSteps(w, r, http.StatusBadRequest, &fl, plainProblem(err, reqLang(r)))
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/a/"+r.PathValue("id")+"/approvals", http.StatusSeeOther)
}
