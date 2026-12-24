package web

import (
	"html/template"
	"log"
	"net/http"
	"time"

	"teampages/internal/auth"
	"teampages/internal/content"
	"teampages/internal/live/form"
	"teampages/internal/live/sheet"
)

const formFileTTL = 2 * time.Minute

var formFilesTmpl = perLang(func(lang string) *template.Template {
	return template.Must(template.Must(tmpl[lang]["error"].Clone()).ParseFS(templateFS, "templates/formfiles.html"))
})

type formFilesView struct {
	viewData
	Files []form.SentFile
}

type formFileHandlers struct{ pageHandlers }

func (h formFileHandlers) routes(mux *http.ServeMux, read func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /form-files/{fid}", read(h.download))
	mux.Handle("GET /a/{id}/form-files", read(h.list))
}

func (h formFileHandlers) download(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	f, err := h.d.Forms.File(r.Context(), u.ID, r.PathValue("fid"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	tok := content.SignFormFile(h.d.Cfg.SigningKey, content.FormFileToken{File: f.ID, UserID: u.ID, Exp: time.Now().Add(formFileTTL)})
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, content.URL(h.d.Cfg.ContentOrigin, tok, "_ff/"+f.ID), http.StatusFound)
}

func (h formFileHandlers) list(w http.ResponseWriter, r *http.Request) {
	v := formFilesView{viewData: h.data(r, "formfiles.title")}
	id := r.PathValue("id")
	var err error
	if v.Page, err = h.d.Pages.Get(r.Context(), v.User, id); err == nil {
		v.Files, err = h.d.Forms.Files(r.Context(), v.User, id)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v.AssetVersion = assetVersion
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := formFilesTmpl.For(v.Lang).ExecuteTemplate(w, "layout", v); err != nil {
		log.Printf("render form files: %v", err)
	}
}

// hasFormFiles reports whether the page menu links to the files sent with the answers.
func (h pageHandlers) hasFormFiles(r *http.Request, v viewData) (bool, error) {
	if h.d.Forms == nil || v.Page.DeletedAt != nil || v.Page.LiveKind != form.Kind.Name && v.Page.LiveKind != sheet.Kind.Name {
		return false, nil
	}
	return h.d.Forms.ReadsAnswers(r.Context(), v.User, v.Page.ID)
}
