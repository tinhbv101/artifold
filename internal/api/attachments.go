package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"teampages/internal/auth"
	"teampages/internal/content"
	"teampages/internal/pages"
)

type attachmentJSON struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	ContentType string `json:"content_type"`
	Uploader    string `json:"uploader"`
	CreatedAt   string `json:"created_at"`
	CanDelete   bool   `json:"can_delete"`
	URL         string `json:"url,omitempty"`
}

func (a api) attachmentRoutes(mux *http.ServeMux, authed func(int64, handler) http.Handler, j func(handler) http.Handler) {
	mux.Handle("GET /api/v1/pages/{id}/attachments", j(a.listAttachments))
	mux.Handle("POST /api/v1/pages/{id}/attachments", authed(pages.MaxAttachmentBytes+1<<20, a.addAttachment))
	mux.Handle("DELETE /api/v1/pages/{id}/attachments/{aid}", j(a.deleteAttachment))
}

func toAttachmentJSON(x pages.Attachment) attachmentJSON {
	return attachmentJSON{ID: x.ID, Name: x.Name, Size: x.Size, ContentType: x.ContentType, Uploader: x.Uploader, CreatedAt: ts(x.CreatedAt), CanDelete: x.CanDelete}
}

func (a api) listAttachments(r *http.Request, u auth.User) (int, any, error) {
	id := r.PathValue("id")
	list, err := a.d.Pages.ListAttachments(r.Context(), u, id)
	if err != nil {
		return 0, nil, err
	}
	out := make([]attachmentJSON, len(list))
	for i, x := range list {
		out[i] = toAttachmentJSON(x)
		tok := content.SignAttachment(a.d.Cfg.SigningKey, content.AttachmentToken{PageID: id, AttID: x.ID, UserID: u.ID, Exp: time.Now().Add(a.d.Cfg.ContentTokenTTL)})
		out[i].URL = content.URL(a.d.Cfg.ContentOrigin, tok, "_att/"+strconv.FormatInt(x.ID, 10))
	}
	return http.StatusOK, map[string]any{"attachments": out, "refresh_after_ms": a.refreshMs()}, nil
}

func (a api) addAttachment(r *http.Request, u auth.User) (int, any, error) {
	mr, err := r.MultipartReader()
	if err != nil {
		return 0, nil, errors.Join(pages.ErrInvalid, err)
	}
	for {
		part, err := mr.NextPart()
		if err != nil {
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) {
				return 0, nil, err
			}
			return 0, nil, errors.Join(pages.ErrInvalid, errors.New("multipart field \"file\" is missing"))
		}
		if part.FormName() != "file" {
			part.Close()
			continue
		}
		x, err := a.d.Pages.AddAttachment(r.Context(), u, r.PathValue("id"), part.FileName(), part)
		part.Close()
		if err != nil {
			return 0, nil, err
		}
		return http.StatusCreated, toAttachmentJSON(x), nil
	}
}

func (a api) deleteAttachment(r *http.Request, u auth.User) (int, any, error) {
	aid, err := strconv.ParseInt(r.PathValue("aid"), 10, 64)
	if err != nil {
		return 0, nil, pages.ErrNotFound
	}
	if err := a.d.Pages.DeleteAttachment(r.Context(), u, r.PathValue("id"), aid); err != nil {
		return 0, nil, err
	}
	return http.StatusNoContent, nil, nil
}
