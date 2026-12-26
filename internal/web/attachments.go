package web

import (
	"context"
	"errors"
	"html/template"
	"io"
	"log"
	"net/http"
	"strconv"
	"teampages/internal/i18n"
	"time"

	"teampages/internal/auth"
	"teampages/internal/content"
	"teampages/internal/pages"
)

var attachmentsTmpl = perLang(func(lang string) *template.Template {
	return template.Must(template.Must(tmpl[lang]["error"].Clone()).ParseFS(templateFS, "templates/attachments.html", "templates/_reminders.html"))
})

var viewableTypes = map[string]bool{"application/pdf": true, "image/png": true, "image/jpeg": true, "image/webp": true, "image/gif": true}

type attachmentsView struct {
	viewData
	PageID          string
	Attachments     []pages.Attachment
	Attachment      pages.Attachment
	Viewable        map[string]bool
	CanEdit, Public bool
	Error           string
	URLs            map[int64]string
}

type attachHandlers struct{ pageHandlers }

func (h attachHandlers) routes(mux *http.ServeMux, read func(http.HandlerFunc) http.Handler, writeN func(int64, http.HandlerFunc) http.Handler) {
	write := func(f http.HandlerFunc) http.Handler { return writeN(formBodyLimit, f) }
	mux.Handle("GET /a/{id}/attachments", read(h.panel))
	mux.Handle("POST /a/{id}/attachments", writeN(pages.MaxAttachmentBytes+1<<20, h.upload))
	mux.Handle("POST /a/{id}/attachments/public", write(h.setPublic))
	mux.Handle("GET /a/{id}/attachments/{aid}", read(h.viewer))
	mux.Handle("GET /a/{id}/attachments/{aid}/download", read(h.download))
	mux.Handle("POST /a/{id}/attachments/{aid}/delete", write(h.remove))
	mux.HandleFunc("GET /p/{token}/attachments", h.publicList)
}

func renderAttachments(w http.ResponseWriter, block string, status int, v attachmentsView) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	v.AssetVersion = assetVersion
	if err := attachmentsTmpl.For(v.Lang).ExecuteTemplate(w, block, v); err != nil {
		log.Printf("render attachments: %v", err)
	}
}

func (h attachHandlers) panelView(r *http.Request, id string) (attachmentsView, error) {
	v := attachmentsView{viewData: h.data(r, ""), PageID: id, Viewable: viewableTypes}
	ctx := r.Context()
	p, err := h.d.Pages.Get(ctx, v.User, id)
	if err != nil {
		return v, err
	}
	v.Page, v.CanEdit, v.IsOwner = p, p.MyRole >= pages.RoleEdit && p.DeletedAt == nil && p.LockedAt == nil && !v.User.External, p.MyRole == pages.RoleOwner
	if v.Attachments, err = h.d.Pages.ListAttachments(ctx, v.User, id); err != nil {
		return v, err
	}
	for i := range v.Attachments {
		v.Attachments[i].CanDelete = v.Attachments[i].CanDelete && !v.User.External
	}
	if v.IsOwner || v.CanEdit {
		v.Public, err = h.d.Pages.AttachmentsPublic(ctx, id)
		if errors.Is(err, pages.ErrNotFound) {
			err = nil
		}
	}
	return v, err
}

func (h attachHandlers) panel(w http.ResponseWriter, r *http.Request) {
	h.showPanel(w, r, http.StatusOK, "")
}

func (h attachHandlers) showPanel(w http.ResponseWriter, r *http.Request, status int, msg string) {
	v, err := h.panelView(r, r.PathValue("id"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v.Error = msg
	renderAttachments(w, "attachments-panel", status, v)
}

func (h attachHandlers) done(w http.ResponseWriter, r *http.Request, err error) {
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &tooBig):
		err = errors.New(i18n.Phrase(reqLang(r), "tệp vượt quá 25 MB"))
		if r.Header.Get("HX-Request") == "true" {
			h.showPanel(w, r, http.StatusRequestEntityTooLarge, i18n.LocalizePage(err, reqLang(r)))
			return
		}
		http.Error(w, i18n.LocalizePage(err, reqLang(r)), http.StatusRequestEntityTooLarge)
		return
	case err != nil:
		h.fail(w, r, err)
	case r.Header.Get("HX-Request") == "true":
		h.showPanel(w, r, http.StatusOK, "")
	default:
		http.Redirect(w, r, "/a/"+r.PathValue("id")+"#attachments", http.StatusSeeOther)
	}
}

func uploadedFile(r *http.Request) (string, io.ReadCloser, error) {
	mr, err := r.MultipartReader()
	if err != nil {
		f, fh, ferr := r.FormFile("file")
		if ferr != nil {
			return "", nil, errors.Join(pages.ErrInvalid, ferr)
		}
		return fh.Filename, f, nil
	}
	for {
		part, err := mr.NextPart()
		if err != nil {
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) {
				return "", nil, err
			}
			return "", nil, i18n.Wrap(pages.ErrInvalid, "không thấy tệp tải lên")
		}
		if part.FormName() == "file" {
			return part.FileName(), part, nil
		}
		part.Close()
	}
}

func (h attachHandlers) upload(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	name, f, err := uploadedFile(r)
	if err == nil {
		_, err = h.d.Pages.AddAttachment(r.Context(), u, r.PathValue("id"), name, f)
		f.Close()
	}
	h.done(w, r, err)
}

func (h attachHandlers) remove(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	aid, err := pathID(r, "aid")
	if err == nil {
		err = h.d.Pages.DeleteAttachment(r.Context(), u, r.PathValue("id"), aid)
	}
	h.done(w, r, err)
}

func (h attachHandlers) setPublic(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	h.done(w, r, h.d.Pages.SetAttachmentsPublic(r.Context(), u, r.PathValue("id"), r.PostFormValue("on") == "1"))
}

func (h attachHandlers) find(r *http.Request) (attachmentsView, error) {
	v, err := h.panelView(r, r.PathValue("id"))
	if err != nil {
		return v, err
	}
	aid, err := pathID(r, "aid")
	if err != nil {
		return v, err
	}
	for _, a := range v.Attachments {
		if a.ID == aid {
			v.Attachment = a
			return v, nil
		}
	}
	return v, pages.ErrNotFound
}

func (h attachHandlers) signed(v attachmentsView, comments bool, sub string) string {
	tok := content.SignAttachment(h.d.Cfg.SigningKey, content.AttachmentToken{PageID: v.PageID, AttID: v.Attachment.ID, UserID: v.User.ID,
		Comments: comments, Exp: time.Now().Add(h.d.Cfg.ContentTokenTTL)})
	return content.URL(h.d.Cfg.ContentOrigin, tok, "_att/"+strconv.FormatInt(v.Attachment.ID, 10)+sub)
}

func (h attachHandlers) download(w http.ResponseWriter, r *http.Request) {
	v, err := h.find(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, h.signed(v, false, ""), http.StatusFound)
}

func (h attachHandlers) viewer(w http.ResponseWriter, r *http.Request) {
	v, err := h.find(r)
	if err == nil && !viewableTypes[v.Attachment.ContentType] {
		err = pages.ErrNotFound
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v.Title, v.FrameURL = v.Attachment.Name, h.signed(v, true, "/view")+viewerPlace(r)
	renderAttachments(w, "layout", http.StatusOK, v)
}

// viewerPlace passes a match's PDF page or comment on to the viewer frame.
func viewerPlace(r *http.Request) string {
	for _, key := range []string{"page", "comment"} {
		if n, err := strconv.ParseInt(r.URL.Query().Get(key), 10, 64); err == nil && n > 0 {
			return "#" + key + "=" + strconv.FormatInt(n, 10)
		}
	}
	return ""
}

func (h attachHandlers) publicList(w http.ResponseWriter, r *http.Request) {
	p, ok := newLinkHandlers(h.pageHandlers).resolve(w, r, true)
	if !ok {
		return
	}
	list, err := h.d.Pages.PublicAttachments(r.Context(), p.ID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	exp := time.Now().Add(h.d.Cfg.ContentTokenTTL)
	if !p.ExpiresAt.IsZero() && p.ExpiresAt.Before(exp) {
		exp = p.ExpiresAt
	}
	tok := content.Sign(h.d.Cfg.SigningKey, content.Token{PageID: p.ID, Version: p.CurrentVersion, Exp: exp, Public: true, LinkGen: p.Gen})
	urls := map[int64]string{}
	for _, a := range list {
		urls[a.ID] = content.URL(h.d.Cfg.ContentOrigin, tok, "_att/"+strconv.FormatInt(a.ID, 10))
	}
	renderAttachments(w, "attachments-public", http.StatusOK, attachmentsView{Attachments: list, URLs: urls})
}

type siteAttachment struct {
	Name, URL string
	Size      int64
}

// siteAttachments lists a published site page's attachments when its owner allows it, signed for the site's generation.
func (h siteHandlers) siteAttachments(ctx context.Context, st pages.Site, e pages.SiteEntry) []siteAttachment {
	list, err := h.d.Pages.PublicAttachments(ctx, e.PageID)
	if err != nil {
		log.Printf("site %s attachments: %v", st.Slug, err)
		return nil
	}
	if len(list) == 0 {
		return nil
	}
	tok := content.Sign(h.d.Cfg.SigningKey, content.Token{PageID: e.PageID, Version: e.Version, Exp: time.Now().Add(h.d.Cfg.ContentTokenTTL), Public: true, LinkGen: st.Gen})
	out := make([]siteAttachment, len(list))
	for i, a := range list {
		out[i] = siteAttachment{Name: a.Name, Size: a.Size, URL: content.URL(h.d.Cfg.ContentOrigin, tok, "_att/"+strconv.FormatInt(a.ID, 10))}
	}
	return out
}
