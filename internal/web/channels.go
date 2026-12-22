package web

import (
	"errors"
	"log"
	"net/http"
	"strconv"
	"teampages/internal/i18n"

	"teampages/internal/audit"
	"teampages/internal/auth"
	"teampages/internal/channels"
	"teampages/internal/pages"
)

func (h pageHandlers) channels(w http.ResponseWriter, r *http.Request) {
	list, err := h.d.Channels.List(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v := h.data(r, "common.notification_channels")
	v.Channels = list
	if v.Workspaces, err = h.d.Pages.Workspaces(r.Context(), v.User); err != nil {
		h.fail(w, r, err)
		return
	}
	switch r.URL.Query().Get("test") {
	case "ok":
		v.Msg = i18n.Phrase(v.Lang, "Đã gửi tin nhắn thử.")
	case "fail":
		v.Msg = i18n.Phrase(v.Lang, "Gửi thử thất bại. Kiểm tra lại webhook hoặc bot, rồi thử lại.")
	}
	render(w, "channels", "layout", http.StatusOK, v)
}

func (h pageHandlers) addChannel(w http.ResponseWriter, r *http.Request) {
	ws, err := optionalID(r, "workspace")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	in := channels.Input{Lang: reqLang(r), Kind: r.PostFormValue("kind"), Name: r.PostFormValue("name"), WebhookURL: r.PostFormValue("webhook_url"),
		BotToken: r.PostFormValue("bot_token"), ChatID: r.PostFormValue("chat_id"), WorkspaceID: ws}
	if err := h.d.Channels.Add(r.Context(), in); err != nil {
		h.fail(w, r, err)
		return
	}
	h.auditAdmin(r, audit.ActionChannelAdd, map[string]any{"kind": in.Kind, "name": in.Name, "workspace": in.WorkspaceID})
	http.Redirect(w, r, "/admin/channels", http.StatusSeeOther)
}

func channelID(r *http.Request) int64 {
	id, _ := strconv.ParseInt(r.PathValue("cid"), 10, 64)
	return id
}

func (h pageHandlers) deleteChannel(w http.ResponseWriter, r *http.Request) {
	if err := h.d.Channels.Delete(r.Context(), channelID(r)); err != nil {
		h.fail(w, r, err)
		return
	}
	h.auditAdmin(r, audit.ActionChannelDelete, map[string]any{"channel": channelID(r)})
	http.Redirect(w, r, "/admin/channels", http.StatusSeeOther)
}

func (h pageHandlers) testChannel(w http.ResponseWriter, r *http.Request) {
	err := h.d.Channels.Test(r.Context(), channelID(r))
	if !errors.Is(err, pages.ErrNotFound) {
		h.auditAdmin(r, audit.ActionChannelTest, map[string]any{"channel": channelID(r), "ok": err == nil})
	}
	switch {
	case errors.Is(err, pages.ErrNotFound):
		h.fail(w, r, err)
	case err != nil:
		log.Printf("channels: test %d: %v", channelID(r), err)
		http.Redirect(w, r, "/admin/channels?test=fail", http.StatusSeeOther)
	default:
		http.Redirect(w, r, "/admin/channels?test=ok", http.StatusSeeOther)
	}
}

func (h pageHandlers) auditAdmin(r *http.Request, action string, details map[string]any) {
	if u, ok := auth.UserFrom(r.Context()); ok && h.d.Audit != nil {
		h.d.Audit.Record(r.Context(), u.ID, action, "", details)
	}
}
