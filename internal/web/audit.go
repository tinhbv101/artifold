package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"teampages/internal/i18n"
	"time"

	"teampages/internal/archive"
	"teampages/internal/audit"
	"teampages/internal/auth"
	"teampages/internal/pages"
)

type auditView struct {
	Entries                        []auditRow
	Actions                        []struct{ Action, Label string }
	User, Action, PageID, From, To string
	Owner                          bool
	PageTitle                      string
}

type auditRow struct {
	audit.Entry
	PageTitle string
	Facts     []string
}

// auditRows adds page titles, only of pages u can open, and reads the details of every entry.
func (h pageHandlers) auditRows(r *http.Request, u auth.User, f audit.Filter) ([]auditRow, error) {
	entries, err := h.d.Audit.List(r.Context(), f)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, e := range entries {
		if e.PageID != "" {
			ids = append(ids, e.PageID)
		}
	}
	titles, err := h.d.Pages.VisibleTitles(r.Context(), u, ids)
	if err != nil {
		return nil, err
	}
	list, err := h.d.Pages.Workspaces(r.Context(), u)
	if err != nil {
		return nil, err
	}
	out := make([]auditRow, len(entries))
	for i, e := range entries {
		title, open := titles[e.PageID]
		details := e.Details
		if e.Action == "goal_edit" {
			details = movedGoal(reqLang(r), details, list)
		}
		out[i] = auditRow{e, title, auditFacts(reqLang(r), details)}
		if e.PageID != "" && !open {
			title, name := i18n.T(reqLang(r), factKeys["title"])+": ", i18n.T(reqLang(r), factKeys["name"])+": "
			out[i].Facts = slices.DeleteFunc(out[i].Facts, func(f string) bool { return strings.HasPrefix(f, title) || strings.HasPrefix(f, name) })
		}
	}
	return out, nil
}

var (
	factKeys = map[string]string{
		"email":          "common.email",
		"title":          "common.title",
		"role":           "audit.fact_role",
		"name":           "audit.fact_name",
		"version":        "audit.fact_version",
		"round":          "audit.fact_round",
		"days":           "audit.fact_days",
		"from":           "audit.fact_from",
		"to":             "audit.fact_to",
		"people":         "audit.fact_people",
		"due":            "audit.fact_due",
		"block":          "audit.fact_block",
		"group":          "audit.fact_group",
		"user":           "audit.fact_user",
		"workspace":      "audit.fact_workspace",
		"decision":       "audit.fact_decision",
		"step":           "audit.fact_step",
		"expires_at":     "audit.fact_expires_at",
		"opens_at":       "audit.fact_opens_at",
		"reviewers":      "audit.fact_reviewers",
		"person":         "audit.fact_person",
		"months":         "audit.fact_months",
		"day":            "audit.fact_day",
		"on":             "audit.fact_on",
		"left_out":       "audit.fact_left_out",
		"keep":           "audit.fact_keep",
		"kind":           "audit.fact_kind",
		"channel":        "audit.fact_channel",
		"ok":             "audit.fact_ok",
		"bytes":          "audit.fact_bytes",
		"attachment":     "audit.fact_attachment",
		"snapshot":       "audit.fact_snapshot",
		"request":        "audit.fact_request",
		"steps":          "audit.fact_steps",
		"allow_self":     "audit.fact_allow_self",
		"questions":      "audit.fact_questions",
		"points":         "audit.fact_points",
		"pass":           "quiz.pass",
		"tries":          "quiz.tries",
		"reveal":         "quiz.reveal",
		"answer":         "audit.fact_answer",
		"changed":        "audit.fact_changed",
		"added_users":    "audit.fact_added_users",
		"added_pages":    "audit.fact_added_pages",
		"grace_days":     "audit.fact_grace_days",
		"site":           "audit.fact_site",
		"stopped":        "audit.fact_stopped",
		"password":       "audit.fact_password",
		"guest_comments": "audit.fact_guest_comments",
		"id":             "audit.fact_id",
		"result":         "goals.result",
		"seq":            "audit.fact_seq",
	}
	factValues = map[string]string{
		"role view":            "view.can_view",
		"role edit":            "view.can_edit",
		"role none":            "audit.no_access",
		"keep view":            "view.can_view",
		"keep edit":            "view.can_edit",
		"keep none":            "audit.no_access",
		"decision approved":    "audit.value_approved",
		"decision changes":     "audit.value_changes",
		"decision refused":     "audit.value_refused",
		"reveal pass":          "quiz.reveal_pass",
		"reveal score":         "quiz.reveal_score",
		"reveal answers":       "quiz.reveal_answers",
		"password kept":        "audit.value_kept",
		"password set":         "audit.value_set",
		"password cleared":     "audit.value_cleared",
		"stopped public_link":  "audit.value_public_link",
		"stopped public_files": "audit.value_public_files",
		"stopped site":         "audit.value_site",
		"stopped public_data":  "audit.value_public_data",
		"stopped data_sources": "audit.value_data_sources",
	}
	pageIDs = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f-]{27}$`)
)

func movedGoal(lang, details string, known []pages.Workspace) string {
	var m map[string]any
	if json.Unmarshal([]byte(details), &m) != nil {
		return details
	}
	for _, k := range []string{"from", "to"} {
		id, ok := m[k].(float64)
		if !ok {
			continue
		}
		m[k] = i18n.T(lang, "audit.workspace_0", int64(id))
		if i := slices.IndexFunc(known, func(w pages.Workspace) bool { return w.ID == int64(id) }); i >= 0 {
			m[k] = known[i].Name
		} else if id == 0 {
			m[k] = i18n.T(lang, "organize.whole_team")
		}
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func auditFacts(lang, details string) []string {
	var m map[string]any
	if err := json.Unmarshal([]byte(details), &m); err != nil {
		return []string{details}
	}
	var out []string
	for _, k := range slices.Sorted(maps.Keys(m)) {
		value := factText(lang, k, m[k])
		if value == "" {
			continue
		}
		label := k
		if key, ok := factKeys[k]; ok {
			label = i18n.T(lang, key)
		}
		out = append(out, label+": "+value)
	}
	return out
}

func factText(lang, name string, v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case bool:
		if v {
			return i18n.T(lang, "audit.yes")
		}
		return i18n.T(lang, "audit.no")
	case float64:
		switch name {
		case "bytes":
			return pages.HumanBytes(int64(v))
		case "expires_at":
			return time.Unix(int64(v), 0).Format(dayLayouts[lang])
		case "group", "user", "workspace":
			if v == 0 {
				return ""
			}
		}
		return strconv.FormatFloat(v, 'f', -1, 64)
	case []any:
		parts := make([]string, len(v))
		for i, x := range v {
			parts[i] = factText(lang, name, x)
		}
		return strings.Join(parts, ", ")
	case map[string]any:
		return strings.Join(slices.Collect(func(yield func(string) bool) {
			for _, k := range slices.Sorted(maps.Keys(v)) {
				if !yield(k + " " + factText(lang, k, v[k])) {
					return
				}
			}
		}), ", ")
	case string:
		if key, ok := factValues[name+" "+v]; ok {
			return i18n.T(lang, key)
		}
		if at, err := time.Parse(time.RFC3339, v); err == nil {
			layout := dayLayouts[lang]
			if name == "opens_at" {
				layout = "15:04 " + layout
			}
			return at.In(time.Local).Format(layout)
		}
		if pageIDs.MatchString(v) {
			return i18n.T(lang, "audit.page_0", v[:8])
		}
		return v
	default:
		return fmt.Sprint(v)
	}
}

func parseDay(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	t, err := time.ParseInLocation("2006-01-02", s, time.Local)
	if err != nil {
		return time.Time{}, i18n.Wrap(pages.ErrInvalid, "ngày không hợp lệ: {0}", strconv.Quote(s))
	}
	return t, nil
}

func (h pageHandlers) adminAudit(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	av := &auditView{Actions: audit.Labels, User: q.Get("user"), Action: q.Get("action"), PageID: q.Get("page"),
		From: q.Get("from"), To: q.Get("to")}
	f := audit.Filter{ActorEmail: av.User, Action: av.Action, PageID: av.PageID}
	from, err := parseDay(av.From)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	to, err := parseDay(av.To)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	f.From = from
	if !to.IsZero() {
		f.To = to.AddDate(0, 0, 1)
	}
	v := h.data(r, "common.audit_log")
	if av.Entries, err = h.auditRows(r, v.User, f); err != nil {
		h.fail(w, r, err)
		return
	}
	v.Audit = av
	render(w, "audit", "layout", http.StatusOK, v)
}

func (h pageHandlers) pageAudit(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "common.page_activity")
	p, err := h.d.Pages.Get(r.Context(), v.User, r.PathValue("id"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if p.MyRole != pages.RoleOwner {
		h.fail(w, r, pages.ErrForbidden)
		return
	}
	av := &auditView{PageID: p.ID, Owner: true, PageTitle: p.Title}
	if av.Entries, err = h.auditRows(r, v.User, audit.Filter{PageID: p.ID}); err != nil {
		h.fail(w, r, err)
		return
	}
	v.Audit = av
	render(w, "audit", "layout", http.StatusOK, v)
}

func (h pageHandlers) exportAll(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	if err := h.d.ZipExport.Start(r.Context(), u.ID); err != nil {
		switch {
		case errors.Is(err, archive.ErrTooBig):
			http.Error(w, i18n.LocalizePage(err, reqLang(r)), http.StatusRequestEntityTooLarge)
		case errors.Is(err, archive.ErrRate):
			http.Error(w, i18n.LocalizePage(err, reqLang(r)), http.StatusTooManyRequests)
		default:
			h.fail(w, r, err)
		}
		return
	}
	if h.d.Audit != nil {
		h.d.Audit.Record(r.Context(), u.ID, audit.ActionExportAll, "", nil)
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="artifold-`+time.Now().Format("20060102")+`.zip"`)
	w.Header().Set("Cache-Control", "no-store")
	if err := h.d.ZipExport.Write(r.Context(), w, u, func() error {
		alive, err := h.d.Auth.SessionAlive(r.Context(), u.Session)
		if err == nil && !alive {
			err = auth.ErrNoSession
		}
		return err
	}); err != nil {
		log.Printf("export all for user %d: %v", u.ID, err)
	}
}
