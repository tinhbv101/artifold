package web

import (
	"html/template"
	"log"
	"net/http"
	"strconv"

	"teampages/internal/auth"
	"teampages/internal/pages"
	"teampages/internal/qr"
)

var qrTmpl = perLang(func(lang string) *template.Template {
	return template.Must(template.Must(tmpl[lang]["error"].Clone()).ParseFS(templateFS, "templates/qr.html"))
})

type qrHandlers struct{ pageHandlers }

func (h qrHandlers) routes(mux *http.ServeMux, read func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /a/{id}/public/qr", read(h.sheet))
	mux.Handle("GET /a/{id}/public/qr.svg", read(h.picture("image/svg+xml", func(c qr.Code) ([]byte, error) { return c.SVG(), nil })))
	mux.Handle("GET /a/{id}/public/qr.png", read(h.picture("image/png", qr.Code.PNG)))
}

func (h qrHandlers) link(r *http.Request) (string, error) {
	u, _ := auth.UserFrom(r.Context())
	tok, err := h.d.Pages.PublicLink(r.Context(), u, r.PathValue("id"))
	if err != nil {
		return "", err
	}
	if tok == "" {
		return "", pages.ErrNotFound
	}
	return h.d.Cfg.AppOrigin + publicPath(tok, false), nil
}

func (h qrHandlers) picture(kind string, draw func(qr.Code) ([]byte, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		link, err := h.link(r)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		code, err := qr.Encode(link)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		b, err := draw(code)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		w.Header().Set("Content-Type", kind)
		w.Header().Set("Content-Length", strconv.Itoa(len(b)))
		w.Header().Set("Cache-Control", "no-store")
		if _, err := w.Write(b); err != nil {
			log.Printf("qr: %v", err)
		}
	}
}

func (h qrHandlers) sheet(w http.ResponseWriter, r *http.Request) {
	link, err := h.link(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v := h.data(r, "share-dialog.qr_code")
	if v.Page, err = h.d.Pages.Get(r.Context(), v.User, r.PathValue("id")); err != nil {
		h.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	v.AssetVersion = assetVersion
	if err := qrTmpl.For(v.Lang).ExecuteTemplate(w, "qr-sheet", struct {
		viewData
		URL string
	}{v, link}); err != nil {
		log.Printf("render qr: %v", err)
	}
}
