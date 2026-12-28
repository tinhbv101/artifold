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

var quizTmpl = perLang(func(lang string) *template.Template {
	return template.Must(template.Must(tmpl[lang]["error"].Clone()).ParseFS(templateFS, "templates/quiz.html"))
})

type quizOption struct {
	Text string
	On   bool
}

type quizQuestion struct {
	form.Field
	N                                   int
	Points, Number, Tolerance, Spelling string
	Choices                             []quizOption
	Stale                               bool
	Gone                                []string
}

type quizView struct {
	viewData
	Quiz       *form.QuizState
	Questions  []quizQuestion
	Unmarkable int
	Papers     []form.Paper
	Done, More bool
	HasSteps   bool
	OwnScript  bool
	Error      string
	Reload     bool
	MaxTries   int
}

type quizHandlers struct{ pageHandlers }

func (h quizHandlers) routes(mux *http.ServeMux, read, write func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /a/{id}/quiz", read(func(w http.ResponseWriter, r *http.Request) { h.show(w, r, http.StatusOK, nil, nil) }))
	mux.Handle("POST /a/{id}/quiz", write(h.save))
	mux.Handle("POST /a/{id}/quiz/remark", write(h.remark))
	mux.Handle("GET /a/{id}/quiz/papers", read(func(w http.ResponseWriter, r *http.Request) { h.papers(w, r, http.StatusOK, nil) }))
	mux.Handle("POST /a/{id}/quiz/papers/{rid}", write(h.mark))
}

func (h pageHandlers) quizBlocked(r *http.Request, v viewData) (bool, error) {
	if h.d.Forms == nil || !v.CanInvite || !v.Live || v.TrustedRuntime || v.Page.LiveKind != form.Kind.Name {
		return false, nil
	}
	return h.d.Forms.Marks(r.Context(), v.Page.ID)
}

func (v *quizView) refuse(err error, lang string) {
	if v.Reload = errors.Is(err, form.ErrQuizChanged); v.Reload {
		v.Error = i18n.LocalizeText(err.Error(), lang)
	} else if err != nil {
		v.Error = plainProblem(err, lang)
	}
}

func problemStatus(err error) (int, bool) {
	switch {
	case errors.Is(err, form.ErrQuizChanged):
		return http.StatusConflict, true
	case errors.Is(err, pages.ErrInvalid):
		return http.StatusBadRequest, true
	}
	return 0, false
}

func (h quizHandlers) render(w http.ResponseWriter, r *http.Request, status int, v quizView) {
	var err error
	if v.Page, err = h.d.Pages.Get(r.Context(), v.User, r.PathValue("id")); err != nil {
		h.fail(w, r, err)
		return
	}
	v.OwnScript = !h.d.Pages.TrustedRuntime(v.Page)
	v.AssetVersion = assetVersion
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := quizTmpl.For(v.Lang).ExecuteTemplate(w, "layout", v); err != nil {
		log.Printf("render quiz: %v", err)
	}
}

func (h quizHandlers) show(w http.ResponseWriter, r *http.Request, status int, posted *form.Quiz, problem error) {
	v := quizView{viewData: h.data(r, "quiz.title"), MaxTries: form.MaxTries}
	v.refuse(problem, v.Lang)
	st, err := h.d.Forms.Quiz(r.Context(), v.User, r.PathValue("id"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v.HasSteps = st.Steps > 0
	if posted != nil {
		st.Quiz = *posted
	}
	v.Quiz = &st
	for _, f := range st.Fields {
		if f.Type == "heading" {
			continue
		}
		if !slices.Contains(form.QuizTypes, f.Type) {
			v.Unmarkable++
			continue
		}
		v.Questions = append(v.Questions, questionOf(f, st, len(v.Questions)+1))
	}
	h.render(w, r, status, v)
}

func questionOf(f form.Field, st form.QuizState, n int) quizQuestion {
	q := quizQuestion{Field: f, N: n}
	var it form.QuizItem
	if i := slices.IndexFunc(st.Items, func(it form.QuizItem) bool { return it.ID == f.ID }); i >= 0 {
		it = st.Items[i]
		q.Points = strconv.Itoa(it.Points)
		q.Stale = slices.Contains(st.Stale, f.ID)
	}
	switch f.Type {
	case "choice", "multi":
		for _, o := range f.Options {
			q.Choices = append(q.Choices, quizOption{o, slices.Contains(it.Right, o)})
		}
		for _, right := range it.Right {
			if !slices.Contains(f.Options, right) {
				q.Gone = append(q.Gone, right)
			}
		}
	case "number":
		if it.Number != nil {
			q.Number = strconv.FormatFloat(*it.Number, 'f', -1, 64)
		}
		q.Tolerance = strconv.FormatFloat(it.Tolerance, 'f', -1, 64)
	case "text":
		q.Spelling = strings.Join(it.Right, "\n")
	}
	return q
}

func postedQuiz(r *http.Request, fields []form.Field) form.Quiz {
	whole := func(name string) int {
		n, err := strconv.Atoi(strings.TrimSpace(r.PostFormValue(name)))
		if err != nil {
			return -1
		}
		return n
	}
	number := func(name string) *float64 {
		n, err := strconv.ParseFloat(strings.TrimSpace(r.PostFormValue(name)), 64)
		if err != nil {
			return nil
		}
		return &n
	}
	q := form.Quiz{On: r.PostFormValue("on") == "1", Pass: whole("pass"), Reveal: r.PostFormValue("reveal"), Items: []form.QuizItem{}}
	if strings.TrimSpace(r.PostFormValue("tries")) != "" {
		q.Tries = whole("tries")
	}
	q.Rev, _ = strconv.ParseInt(r.PostFormValue("rev"), 10, 64)
	for _, f := range fields {
		if strings.TrimSpace(r.PostFormValue("points_"+f.ID)) == "" {
			continue
		}
		it := form.QuizItem{ID: f.ID, Type: f.Type, Points: whole("points_" + f.ID)}
		switch f.Type {
		case "choice", "multi":
			it.Right = r.PostForm["right_"+f.ID]
		case "number":
			it.Number = number("number_" + f.ID)
			if strings.TrimSpace(r.PostFormValue("tolerance_"+f.ID)) != "" {
				off := -1.0
				it.Tolerance = *cmp.Or(number("tolerance_"+f.ID), &off)
			}
		case "text":
			it.Right = strings.Split(r.PostFormValue("text_"+f.ID), "\n")
		}
		q.Items = append(q.Items, it)
	}
	return q
}

func (h quizHandlers) save(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	id := r.PathValue("id")
	st, err := h.d.Forms.Quiz(r.Context(), u, id)
	if err == nil {
		err = r.ParseForm()
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	q := postedQuiz(r, st.Fields)
	_, err = h.d.Forms.SaveQuiz(r.Context(), u, id, q)
	if status, ok := problemStatus(err); ok {
		h.show(w, r, status, &q, err)
		return
	}
	h.done(w, r, "/a/"+id+"/quiz", err)
}

func (h quizHandlers) done(w http.ResponseWriter, r *http.Request, next string, err error) {
	if err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (h quizHandlers) remark(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	rev, err := formInt(r, "rev")
	if err == nil {
		_, err = h.d.Forms.MarkAgain(r.Context(), u, r.PathValue("id"), rev)
	}
	if status, ok := problemStatus(err); ok {
		h.show(w, r, status, nil, err)
		return
	}
	h.done(w, r, "/a/"+r.PathValue("id")+"/quiz", err)
}

func (h quizHandlers) papers(w http.ResponseWriter, r *http.Request, status int, problem error) {
	v := quizView{viewData: h.data(r, "quiz.papers"), Done: r.FormValue("done") == "1"}
	v.refuse(problem, v.Lang)
	var err error
	if v.Papers, v.More, err = h.d.Forms.Papers(r.Context(), v.User, r.PathValue("id"), v.Done); err != nil {
		h.fail(w, r, err)
		return
	}
	h.render(w, r, status, v)
}

func (h quizHandlers) mark(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	paper, err := strconv.ParseInt(r.PathValue("rid"), 10, 64)
	if err != nil {
		h.fail(w, r, pages.ErrNotFound)
		return
	}
	rev, err := formInt(r, "rev")
	points := map[string]int{}
	for name := range r.PostForm {
		id, ok := strings.CutPrefix(name, "got_")
		if !ok || strings.TrimSpace(r.PostFormValue(name)) == "" {
			continue
		}
		n, bad := strconv.Atoi(strings.TrimSpace(r.PostFormValue(name)))
		if bad != nil {
			n = -1
		}
		points[id] = n
	}
	if err == nil {
		err = h.d.Forms.MarkPaper(r.Context(), u, r.PathValue("id"), paper, rev, points)
	}
	if status, ok := problemStatus(err); ok {
		h.papers(w, r, status, err)
		return
	}
	next := "/a/" + r.PathValue("id") + "/quiz/papers"
	if r.PostFormValue("done") == "1" {
		next += "?done=1"
	}
	h.done(w, r, next, err)
}
