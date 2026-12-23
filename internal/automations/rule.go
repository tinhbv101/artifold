// Package automations runs per-page and per-workspace rules "khi <trigger> thì <action>" as their owner.
package automations

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"teampages/internal/events"
	"teampages/internal/pages"
)

const (
	TriggerComment  = "comment"
	TriggerSchedule = "schedule"

	ActCreateCard  = "create_card"
	ActMoveCard    = "move_card"
	ActAddLabel    = "add_label"
	ActAddTag      = "add_tag"
	ActNotify      = "notify"
	ActPostChannel = "post_channel"
	ActWebhook     = "webhook"
	ActAppendRow   = "append_row"

	StatusOK     = "ok"
	StatusError  = "error"
	StatusCapped = "capped"
	StatusPaused = "paused"

	MaxRunsPerHour   = 50
	maxRulesPerUser  = 50
	maxActions       = 10
	maxConditions    = 5
	maxCells         = 26
	maxNotifyUsers   = 20
	maxNameRunes     = 100
	maxTemplateRunes = 2000
	maxKeywordRunes  = 50
	runRetention     = 30 * 24 * time.Hour
)

// Zone is the team's local time for schedules and dates in templates.
var Zone = time.FixedZone("ICT", 7*3600)

// Option is a value and its Vietnamese label for the editor's dropdowns.
type Option struct{ ID, Label string }

// Triggers lists every trigger type in display order.
var Triggers = []Option{
	{events.FormResponse, "Có câu trả lời biểu mẫu"},
	{events.FormApproval, "Kết quả duyệt biểu mẫu"},
	{events.TaskCreated, "Thẻ mới"},
	{events.TaskMoved, "Thẻ đổi cột"},
	{events.TaskAssigned, "Thẻ được giao"},
	{events.TaskDue, "Thẻ đến hạn hôm nay"},
	{events.ReviewRequested, "Yêu cầu duyệt"},
	{events.ReviewDecided, "Kết quả duyệt"},
	{events.PageCreated, "Trang mới"},
	{events.PageVersioned, "Phiên bản mới"},
	{TriggerComment, "Bình luận có từ khoá"},
	{TriggerSchedule, "Theo lịch"},
}

// Actions lists every action type in display order.
var Actions = []Option{
	{ActCreateCard, "Tạo thẻ việc"},
	{ActMoveCard, "Chuyển thẻ sang cột"},
	{ActAddLabel, "Gắn nhãn cho thẻ"},
	{ActAddTag, "Gắn thẻ (tag) cho trang"},
	{ActNotify, "Thông báo cho người"},
	{ActPostChannel, "Đăng lên kênh"},
	{ActWebhook, "Gửi webhook"},
	{ActAppendRow, "Thêm dòng vào bảng tính"},
}

// Fields lists the template fields a trigger may fill, for the editor's help text.
var Fields = []string{"rule", "event", "page_title", "page_url", "actor_name", "date", "time", "card_id", "card_title", "column_title",
	"from_column_title", "to_column_title", "assignee_names", "due", "decision", "version", "comment", "answer_1"}

func label(list []Option, id string) string {
	for _, o := range list {
		if o.ID == id {
			return o.Label
		}
	}
	return id
}

type Trigger struct {
	Type    string `json:"type"`
	Keyword string `json:"keyword,omitempty"`
	Every   string `json:"every,omitempty"`
	Weekday int    `json:"weekday,omitempty"`
	At      string `json:"at,omitempty"`
}

type Condition struct {
	Field string `json:"field"`
	Op    string `json:"op"`
	Value string `json:"value"`
}

type Cell struct {
	Col   string `json:"col"`
	Value string `json:"value"`
}

// Action is one step; PageID names its target page and Text is the label, tag, message or card description template.
type Action struct {
	Type      string  `json:"type"`
	PageID    string  `json:"page_id,omitempty"`
	Column    string  `json:"column,omitempty"`
	Card      string  `json:"card,omitempty"`
	Title     string  `json:"title,omitempty"`
	Text      string  `json:"text,omitempty"`
	Users     []int64 `json:"users,omitempty"`
	ChannelID int64   `json:"channel_id,omitempty"`
	WebhookID int64   `json:"webhook_id,omitempty"`
	Tab       string  `json:"tab,omitempty"`
	Cells     []Cell  `json:"cells,omitempty"`
}

type Rule struct {
	ID            int64       `json:"id"`
	Name          string      `json:"name"`
	PageID        string      `json:"page_id,omitempty"`
	PageTitle     string      `json:"page_title,omitempty"`
	WorkspaceID   int64       `json:"workspace_id,omitempty"`
	WorkspaceName string      `json:"workspace_name,omitempty"`
	Trigger       Trigger     `json:"trigger"`
	Conditions    []Condition `json:"conditions,omitempty"`
	Actions       []Action    `json:"actions"`
	Enabled       bool        `json:"enabled"`
	Paused        string      `json:"paused,omitempty"`
	CreatedAt     time.Time   `json:"created_at"`
}

type Run struct {
	ID     int64     `json:"id"`
	At     time.Time `json:"at"`
	Cause  string    `json:"cause"`
	Status string    `json:"status"`
	Error  string    `json:"error,omitempty"`
}

var (
	fieldRe = regexp.MustCompile(`\{\{\s*([a-z_][a-z0-9_]*)\s*\}\}`)
	timeRe  = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
	colRe   = regexp.MustCompile(`^[A-Z]{1,2}$`)
)

// render replaces each {{field}} with its payload value, once and without evaluating anything else.
func render(tmpl string, payload map[string]string) string {
	return fieldRe.ReplaceAllStringFunc(tmpl, func(m string) string {
		return payload[fieldRe.FindStringSubmatch(m)[1]]
	})
}

func matches(conds []Condition, payload map[string]string) bool {
	for _, c := range conds {
		got, want := strings.ToLower(strings.TrimSpace(payload[c.Field])), strings.ToLower(strings.TrimSpace(c.Value))
		if (c.Op == "equals" && got != want) || (c.Op == "contains" && !strings.Contains(got, want)) {
			return false
		}
	}
	return true
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", pages.ErrInvalid, fmt.Sprintf(format, args...))
}

func runes(s string, max int, what string) error {
	if utf8.RuneCountInString(s) > max {
		return invalid("%s dài tối đa %d ký tự", what, max)
	}
	return nil
}

func cleanTrigger(t Trigger) (Trigger, error) {
	if !slices.ContainsFunc(Triggers, func(o Option) bool { return o.ID == t.Type }) {
		return t, invalid("không có kiểu kích hoạt %q", t.Type)
	}
	out := Trigger{Type: t.Type}
	switch t.Type {
	case TriggerComment:
		out.Keyword = strings.TrimSpace(t.Keyword)
		if out.Keyword == "" {
			return t, invalid("nhập từ khoá bình luận")
		}
		return out, runes(out.Keyword, maxKeywordRunes, "từ khoá")
	case TriggerSchedule:
		if t.Every != "daily" && t.Every != "weekly" {
			return t, invalid("lịch chỉ nhận hằng ngày hoặc hằng tuần")
		}
		if t.Weekday < 0 || t.Weekday > 6 {
			return t, invalid("thứ trong tuần không hợp lệ")
		}
		out.Every, out.Weekday = t.Every, t.Weekday
		fallthrough
	case events.TaskDue:
		if !timeRe.MatchString(t.At) {
			return t, invalid("giờ phải có dạng HH:MM")
		}
		out.At = t.At
	}
	return out, nil
}

func cleanConditions(in []Condition) ([]Condition, error) {
	if len(in) > maxConditions {
		return nil, invalid("tối đa %d điều kiện", maxConditions)
	}
	var out []Condition
	for _, c := range in {
		c.Field = strings.TrimSpace(c.Field)
		if !slices.Contains(Fields, c.Field) || (c.Op != "equals" && c.Op != "contains") {
			return nil, invalid("điều kiện cần một trường và phép so sánh bằng hoặc chứa")
		}
		if err := runes(c.Value, maxTemplateRunes, "giá trị điều kiện"); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// cleanAction checks an action's shape; checks that need the database run in Service.checkTargets.
func cleanAction(a Action) (Action, error) {
	if !slices.ContainsFunc(Actions, func(o Option) bool { return o.ID == a.Type }) {
		return a, invalid("không có hành động %q", a.Type)
	}
	for _, s := range []string{a.Column, a.Card, a.Title, a.Text, a.Tab} {
		if err := runes(s, maxTemplateRunes, "nội dung hành động"); err != nil {
			return a, err
		}
	}
	need := func(ok bool, msg string) error {
		if !ok {
			return invalid("%s: %s", label(Actions, a.Type), msg)
		}
		return nil
	}
	switch a.Type {
	case ActCreateCard:
		return a, errors.Join(need(a.PageID != "", "chọn bảng việc"), need(strings.TrimSpace(a.Title) != "", "nhập tên thẻ"))
	case ActMoveCard:
		return a, need(strings.TrimSpace(a.Column) != "", "chọn cột")
	case ActAddLabel, ActAddTag:
		return a, need(strings.TrimSpace(a.Text) != "", "nhập tên nhãn")
	case ActNotify:
		return a, errors.Join(need(len(a.Users) > 0 && len(a.Users) <= maxNotifyUsers, fmt.Sprintf("chọn 1–%d người", maxNotifyUsers)),
			need(strings.TrimSpace(a.Text) != "", "nhập nội dung"))
	case ActPostChannel:
		return a, errors.Join(need(a.ChannelID > 0, "chọn kênh"), need(strings.TrimSpace(a.Text) != "", "nhập nội dung"))
	case ActWebhook:
		return a, need(a.WebhookID > 0, "chọn webhook gửi")
	}
	if err := need(a.PageID != "" && len(a.Cells) > 0 && len(a.Cells) <= maxCells, "chọn bảng tính và cột"); err != nil {
		return a, err
	}
	for _, c := range a.Cells {
		if !colRe.MatchString(c.Col) {
			return a, invalid("cột %q không hợp lệ, dùng A–ZZ", c.Col)
		}
		if err := runes(c.Value, maxTemplateRunes, "giá trị ô"); err != nil {
			return a, err
		}
	}
	return a, nil
}

func cleanRule(r Rule) (Rule, error) {
	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" {
		return r, invalid("nhập tên quy tắc")
	}
	if err := runes(r.Name, maxNameRunes, "tên quy tắc"); err != nil {
		return r, err
	}
	if (r.PageID == "") == (r.WorkspaceID == 0) {
		return r, invalid("chọn một trang hoặc một không gian")
	}
	var err error
	if r.Trigger, err = cleanTrigger(r.Trigger); err != nil {
		return r, err
	}
	if r.Trigger.Type == events.TaskDue && r.PageID == "" {
		return r, invalid("kích hoạt theo hạn thẻ cần một bảng việc")
	}
	if r.Conditions, err = cleanConditions(r.Conditions); err != nil {
		return r, err
	}
	if len(r.Actions) == 0 || len(r.Actions) > maxActions {
		return r, invalid("cần 1–%d hành động", maxActions)
	}
	actions := make([]Action, 0, len(r.Actions))
	for _, a := range r.Actions {
		if a, err = cleanAction(a); err != nil {
			return r, err
		}
		if r.PageID == "" && r.Trigger.Type == TriggerSchedule && a.Type != ActPostChannel && a.PageID == "" {
			return r, invalid("%s: lịch của cả không gian cần chọn trang đích", label(Actions, a.Type))
		}
		actions = append(actions, a)
	}
	r.Actions = actions
	return r, nil
}
