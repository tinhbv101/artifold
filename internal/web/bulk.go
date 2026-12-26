package web

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/live/dashboard"
	"teampages/internal/pages"
)

type bulkHandlers struct{ pageHandlers }

func (h bulkHandlers) routes(mux *http.ServeMux, write func(http.HandlerFunc) http.Handler) {
	mux.Handle("POST /bulk", write(h.run))
}

type bulkFailure struct {
	ID     string `json:"id"`
	Title  string `json:"title,omitempty"`
	Reason string `json:"reason"`
}

type bulkResult struct {
	Message string        `json:"message"`
	Done    []string      `json:"done"`
	Failed  []bulkFailure `json:"failed"`
	Ask     *bulkQuestion `json:"ask,omitempty"`
	Rest    []string      `json:"rest,omitempty"`
}

type bulkQuestion struct {
	Title   string   `json:"title"`
	Message string   `json:"message"`
	Pages   []string `json:"pages"`
	Others  string   `json:"others,omitempty"`
	Confirm string   `json:"confirm"`
}

type bulkRequest struct {
	op     string
	ids    []string
	tag    string
	folder int64
	to     pages.ShareTarget
	role   pages.Role
}

func (h bulkHandlers) parse(r *http.Request) (bulkRequest, error) {
	q := bulkRequest{op: r.PostFormValue("op")}
	for _, id := range r.PostForm["ids"] {
		if len(q.ids) > pages.MaxBulk {
			break
		}
		if !slices.Contains(q.ids, id) {
			q.ids = append(q.ids, id)
		}
	}
	if n := len(q.ids); n == 0 || n > pages.MaxBulk {
		return q, i18n.Wrap(pages.ErrInvalid, "hãy chọn từ 1 đến {0} trang", strconv.Itoa(pages.MaxBulk))
	}
	ctx := r.Context()
	u, _ := auth.UserFrom(ctx)
	switch q.op {
	case "tag", "untag":
		q.tag = r.PostFormValue("tag")
		return q, pages.CheckTag(q.tag)
	case "folder":
		return q, h.parseFolder(r, u, &q)
	case "share":
		return q, h.parseShare(r, &q)
	case "pin", "trash", "restore":
		return q, nil
	}
	return q, i18n.Wrap(pages.ErrInvalid, "không có thao tác này")
}

func (h bulkHandlers) parseFolder(r *http.Request, u auth.User, q *bulkRequest) error {
	raw := r.PostFormValue("folder")
	if raw == "" {
		return nil
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return i18n.Wrap(pages.ErrInvalid, "không có thư mục này")
	}
	folders, err := h.d.Pages.Folders(r.Context(), u)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(folders, func(f pages.Folder) bool { return f.ID == id }) {
		return i18n.Wrap(pages.ErrInvalid, "không có thư mục này")
	}
	q.folder = id
	return nil
}

func (h bulkHandlers) parseShare(r *http.Request, q *bulkRequest) error {
	switch r.PostFormValue("role") {
	case "view":
		q.role = pages.RoleView
	case "edit":
		q.role = pages.RoleEdit
	default:
		return i18n.Wrap(pages.ErrInvalid, "hãy chọn quyền xem hoặc sửa")
	}
	if raw := r.PostFormValue("group"); raw != "" {
		groups, err := h.d.Pages.Groups(r.Context())
		if err != nil {
			return err
		}
		i := slices.IndexFunc(groups, func(g pages.Group) bool { return strconv.FormatInt(g.ID, 10) == raw })
		if i < 0 {
			return i18n.Wrap(pages.ErrInvalid, "không có nhóm này")
		}
		q.to.Group = groups[i].ID
		return nil
	}
	q.to.Email = auth.NormalizeEmail(r.PostFormValue("email"))
	ok, err := h.d.Auth.IsAllowed(r.Context(), q.to.Email)
	if err == nil && !ok {
		err = i18n.Wrap(pages.ErrInvalid, "{0} chưa có trong danh sách thành viên", strconv.Quote(q.to.Email))
	}
	return err
}

func (h bulkHandlers) run(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		h.fail(w, r, err)
		return
	}
	q, err := h.parse(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	u, _ := auth.UserFrom(r.Context())
	ctx, lang := context.WithoutCancel(r.Context()), reqLang(r)
	out := bulkResult{Done: []string{}, Failed: []bulkFailure{}}
	var todo []pages.Page
	for _, id := range q.ids {
		p, err := h.d.Pages.Get(ctx, u, id)
		switch {
		case err != nil:
			out.Failed = append(out.Failed, bulkFailure{ID: id, Reason: h.reason(lang, err)})
		case (p.DeletedAt != nil) != (q.op == "restore"):
			out.Failed = append(out.Failed, bulkFailure{id, p.Title, i18n.T(lang, map[bool]string{true: "bulk.not_in_trash", false: "bulk.in_trash"}[q.op == "restore"])})
		default:
			todo = append(todo, p)
		}
	}
	apply, ask, err := h.plan(r.Context(), lang, u, q, todo)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if given := r.PostFormValue("confirm"); ask != nil && given != ask.Confirm {
		if q.op == "restore" {
			ask.Message += " " + i18n.T(lang, "bulk.none_restored")
		}
		if given != "" {
			ask.Message = i18n.T(lang, "bulk.changed") + " " + ask.Message
		}
		answerJSON(w, http.StatusConflict, ask)
		return
	}
	var rest []pages.Page
	h.d.Pages.Together(ctx, u, func(ctx context.Context) {
		for _, p := range todo {
			err := apply(ctx, p.ID)
			if shows := (*dashboard.PublicDataError)(nil); errors.As(err, &shows) {
				rest = append(rest, p)
				continue
			}
			if err != nil {
				out.Failed = append(out.Failed, bulkFailure{p.ID, p.Title, h.reason(lang, err)})
				continue
			}
			out.Done = append(out.Done, p.ID)
		}
	})
	slices.SortFunc(out.Failed, func(a, b bulkFailure) int { return slices.Index(q.ids, a.ID) - slices.Index(q.ids, b.ID) })
	out.Message = i18n.T(lang, "bulk.done_"+q.op, len(out.Done))
	if len(rest) > 0 {
		if _, out.Ask, err = h.planRestore(ctx, lang, u, rest); err != nil {
			log.Printf("bulk restore, what is left: %v", err)
		}
		out.Rest = idsOf(rest)
		var titles []string
		for _, p := range rest {
			titles = append(titles, "“"+p.Title+"”")
		}
		out.Message += " " + i18n.T(lang, "bulk.left_0", strings.Join(titles, ", "))
	}
	if len(out.Failed) > 0 {
		out.Message += " " + i18n.T(lang, "bulk.failed_0", len(out.Failed))
	}
	answerJSON(w, http.StatusOK, out)
}

func answerJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("bulk answer: %v", err)
	}
}

var errAlreadyInTrash = errors.New("already in the trash")

func (h bulkHandlers) reason(lang string, err error) string {
	audience := (*pages.AudienceError)(nil)
	switch {
	case errors.As(err, &audience):
		return i18n.T(lang, "bulk.audience_changed")
	case errors.Is(err, pages.ErrHasRole):
		return i18n.T(lang, "bulk.has_role")
	case errors.Is(err, errAlreadyInTrash):
		return i18n.T(lang, "bulk.in_trash")
	}
	status, msg := refusal(lang, err)
	if status == 0 {
		log.Printf("bulk: %v", err)
		return i18n.T(lang, "error.internal")
	}
	return msg
}

type applyPage func(ctx context.Context, id string) error

func (h bulkHandlers) plan(ctx context.Context, lang string, u auth.User, q bulkRequest, todo []pages.Page) (applyPage, *bulkQuestion, error) {
	ps := h.d.Pages
	switch q.op {
	case "tag":
		return func(ctx context.Context, id string) error { return ps.AddTag(ctx, u, id, q.tag) }, nil, nil
	case "untag":
		return func(ctx context.Context, id string) error { return ps.RemoveTag(ctx, u, id, q.tag) }, nil, nil
	case "folder":
		return func(ctx context.Context, id string) error { return ps.MoveToFolder(ctx, u, id, q.folder) }, nil, nil
	case "pin":
		return func(ctx context.Context, id string) error { return ps.Pin(ctx, u, id, true) }, nil, nil
	case "trash":
		return func(ctx context.Context, id string) error {
			moved, err := ps.Trash(ctx, u, id)
			if err == nil && !moved {
				return errAlreadyInTrash
			}
			return err
		}, nil, nil
	case "share":
		return h.planShare(ctx, lang, u, q, todo)
	default:
		return h.planRestore(ctx, lang, u, todo)
	}
}

func (h bulkHandlers) planShare(ctx context.Context, lang string, u auth.User, q bulkRequest, todo []pages.Page) (applyPage, *bulkQuestion, error) {
	allowed, err := h.d.Pages.PreviewShare(ctx, u, idsOf(todo), q.to, q.role)
	if err != nil {
		return nil, nil, err
	}
	apply := func(ctx context.Context, id string) error {
		return h.d.Pages.ShareWithin(ctx, u, id, q.to, q.role, allowed)
	}
	owned := slices.DeleteFunc(slices.Clone(todo), func(p pages.Page) bool { return p.OwnerID != u.ID })
	more := allowed.Beyond(idsOf(owned))
	if more == nil {
		return apply, nil, nil
	}
	ask := &bulkQuestion{Title: i18n.T(lang, "tree.widen_access"), Message: i18n.T(lang, "bulk.ask_share", more.Users, more.Pages),
		Confirm: bulkHash("share", q.to.Email, fmt.Sprint(q.to.Group), q.role.String(), strings.Join(idsOf(todo), ","), allowed.Hash)}
	return apply, ask, h.nameAudience(ctx, lang, u, todo, more, ask)
}

func (h bulkHandlers) planRestore(ctx context.Context, lang string, u auth.User, todo []pages.Page) (applyPage, *bulkQuestion, error) {
	slices.SortStableFunc(todo, func(a, b pages.Page) int {
		return boolInt(a.LiveKind == dashboard.Kind.Name) - boolInt(b.LiveKind == dashboard.Kind.Name)
	})
	ids := idsOf(todo)
	allowed, err := h.d.Pages.PreviewRestore(ctx, u, ids)
	if err != nil {
		return nil, nil, err
	}
	data, err := dashboard.RestoreShows(ctx, h.d.Live, h.d.Pages, u, ids...)
	if err != nil {
		return nil, nil, err
	}
	apply := func(ctx context.Context, id string) error {
		return dashboard.RestoreIf(ctx, h.d.Live, h.d.Pages, u, id, func(shows *dashboard.PublicDataError, g *pages.AudienceError) error {
			if !data.Covers(shows) {
				return shows
			}
			return allowed.Allows(g)
		})
	}
	if allowed == nil && data == nil {
		return apply, nil, nil
	}
	ask := &bulkQuestion{Title: i18n.T(lang, "tree.widen_access"), Pages: []string{}}
	parts := []string{"restore", strings.Join(ids, ",")}
	if data != nil {
		var names []string
		for _, p := range todo {
			if slices.Contains(data.Dashboards(), p.ID) {
				names = append(names, "“"+p.Title+"”")
			}
		}
		ask.Title, ask.Message = i18n.T(lang, "sites.restore_shows_data"), i18n.T(lang, "bulk.ask_public", strings.Join(names, ", "), data.Sources(lang))
		parts = append(parts, data.Hash)
	}
	if allowed != nil {
		ask.Message = strings.TrimSpace(ask.Message + " " + i18n.T(lang, "bulk.ask_restore", allowed.Users, allowed.Pages))
		parts = append(parts, allowed.Hash)
		if err := h.nameAudience(ctx, lang, u, todo, allowed, ask); err != nil {
			return nil, nil, err
		}
	}
	ask.Confirm = bulkHash(parts...)
	return apply, ask, nil
}

func (h bulkHandlers) nameAudience(ctx context.Context, lang string, u auth.User, chosen []pages.Page, g *pages.AudienceError, ask *bulkQuestion) error {
	ids := g.PageIDs()
	titles, err := h.d.Pages.VisibleTitles(ctx, u, ids)
	if err != nil {
		return err
	}
	for _, p := range chosen {
		if slices.Contains(ids, p.ID) {
			titles[p.ID] = p.Title
		}
	}
	ask.Pages = []string{}
	for _, id := range ids {
		if titles[id] != "" {
			ask.Pages = append(ask.Pages, titles[id])
		}
	}
	slices.Sort(ask.Pages)
	if hidden := len(ids) - len(ask.Pages); hidden > 0 {
		ask.Others = i18n.T(lang, "bulk.others_0", hidden)
	}
	return nil
}

func idsOf(list []pages.Page) []string {
	out := make([]string, len(list))
	for i, p := range list {
		out[i] = p.ID
	}
	return out
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func bulkHash(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:8])
}
