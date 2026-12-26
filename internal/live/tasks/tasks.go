// Package tasks is the live kind for task boards: columns, cards, labels and private card comments.
package tasks

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"teampages/internal/live"
	"teampages/internal/live/doc"
	"teampages/internal/live/sheet"
)

var Kind = live.Kind{Name: "tasks", Marker: "_rt/tasks@1.js", SeedFile: "tasks.json", Label: "Bảng việc",
	Colls:    []string{"columns", "cards", "labels", "comments"},
	Validate: Validate, Stamp: Stamp, ParseSeed: ParseSeed, Text: Text, Guard: Guard, Check: CheckDeps, Private: []string{"comments"}, Copy: copyRules,
	Limits: live.Limits{MaxRecords: MaxRecords, MaxBytes: 8 << 20, MaxRecordBytes: 128 << 10}}

const (
	MaxRecords     = 3000
	MaxColumnRunes = 100
	MaxTitleRunes  = 300
	MaxDescRunes   = 10000
	MaxLabelRunes  = 40
	MaxAssignees   = 10
	MaxCardLabels  = 10
	MaxChecklist   = 50
	MaxCheckRunes  = 300
	MaxLinks       = 20
	MaxLinkRunes   = 200
	MinEstimate    = 0.25
	MaxEstimate    = 1000
	DateLayout     = "2006-01-02"
)

const segment = `[A-Za-z0-9_][A-Za-z0-9_.-]*`

var (
	Colors   = []string{"yellow", "peach", "pink", "green", "blue", "purple", "white"}
	pageRe   = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	githubRe = regexp.MustCompile(`^https://github\.com/` + segment + `/` + segment + `/pull/[0-9]{1,9}$`)
	gitlabRe = regexp.MustCompile(`^https://[a-z0-9.-]+(:[0-9]{1,5})?(/` + segment + `){2,}/-/merge_requests/[0-9]{1,9}$`)
	allowed  = map[string][]string{
		"columns": {"at", "title", "color", "done"},
		"cards":   {"column", "at", "title", "desc", "assignees", "due", "labels", "checklist", "links", "start", "deps", "milestone", "recur", "from", "estimate"},
		"labels":  {"name", "color"},
	}
)

type Column struct {
	ID    string `json:"-"`
	At    string `json:"at"`
	Title string `json:"title"`
	Color string `json:"color,omitempty"`
	Done  *int   `json:"done,omitempty"`
}

// IsDone reports whether cards in the column count as finished: its done flag, or by default a column titled "Xong".
func (c Column) IsDone() bool {
	if c.Done != nil {
		return *c.Done == 1
	}
	return strings.EqualFold(strings.TrimSpace(c.Title), "xong")
}

type Check struct {
	T    string `json:"t"`
	Done int    `json:"done,omitempty"`
}

// Link is a page link (ID and Title) or a GitHub pull request or GitLab merge request (URL).
type Link struct {
	ID    string `json:"id,omitempty"`
	Title string `json:"title,omitempty"`
	URL   string `json:"url,omitempty"`
}

type Card struct {
	ID        string    `json:"-"`
	Column    string    `json:"column"`
	At        string    `json:"at"`
	Title     string    `json:"title"`
	Desc      []doc.Run `json:"desc,omitempty"`
	Assignees []int64   `json:"assignees,omitempty"`
	Due       string    `json:"due,omitempty"`
	Labels    []string  `json:"labels,omitempty"`
	Checklist []Check   `json:"checklist,omitempty"`
	Links     []Link    `json:"links,omitempty"`
	Start     string    `json:"start,omitempty"`
	Deps      []string  `json:"deps,omitempty"`
	Milestone int       `json:"milestone,omitempty"`
	Recur     *Recur    `json:"recur,omitempty"`
	From      string    `json:"from,omitempty"`
	Estimate  float64   `json:"estimate,omitempty"`
}

type Label struct {
	ID    string `json:"-"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

type Comment struct {
	ID       string `json:"id"`
	Card     string `json:"card"`
	Text     string `json:"text"`
	By       string `json:"by"`
	UID      int64  `json:"uid"`
	At       int64  `json:"at"`
	Parent   string `json:"parent,omitempty"`
	Resolved int    `json:"resolved,omitempty"`
	Gone     int    `json:"gone,omitempty"`
}

func Validate(coll, id string, d map[string]json.RawMessage) error {
	for k, v := range d {
		if string(bytes.TrimSpace(v)) == "null" {
			return fmt.Errorf("trường %s không được là null", k)
		}
	}
	if coll == "comments" {
		return validComment(id, d)
	}
	fields, ok := allowed[coll]
	if !ok {
		return errors.New("nhóm không thuộc bảng việc")
	}
	for k := range d {
		if !slices.Contains(fields, k) {
			return fmt.Errorf("trường %s không được hỗ trợ", k)
		}
	}
	switch coll {
	case "columns":
		return validColumn(d)
	case "labels":
		return errors.Join(text(d["name"], MaxLabelRunes, "tên nhãn"), color(d["color"], true))
	}
	return validCard(id, d)
}

func validColumn(d map[string]json.RawMessage) error {
	if !validKey(d["at"]) {
		return errors.New("vị trí cột không hợp lệ")
	}
	var done error
	if raw, ok := d["done"]; ok && string(raw) != "0" && string(raw) != "1" {
		done = errors.New("cột xong chỉ nhận 0 hoặc 1")
	}
	return errors.Join(text(d["title"], MaxColumnRunes, "tên cột"), color(d["color"], false), done)
}

func validCard(id string, d map[string]json.RawMessage) error {
	if !live.ValidID(str(d["column"])) {
		return errors.New("thẻ thiếu cột")
	}
	if !validKey(d["at"]) {
		return errors.New("vị trí thẻ không hợp lệ")
	}
	if err := text(d["title"], MaxTitleRunes, "tên việc"); err != nil {
		return err
	}
	if raw, ok := d["desc"]; ok {
		if err := validDesc(raw); err != nil {
			return err
		}
	}
	if raw, ok := d["due"]; ok {
		if _, err := time.Parse(DateLayout, str(raw)); err != nil || len(str(raw)) != len(DateLayout) {
			return errors.New("hạn chót phải có dạng YYYY-MM-DD")
		}
	}
	checks := []func() error{
		func() error { return validAssignees(d["assignees"]) },
		func() error { return validLabels(d["labels"]) },
		func() error { return validChecklist(d["checklist"]) },
		func() error { return validLinks(d["links"]) },
		func() error { return validSchedule(id, d) },
		func() error { return validEstimate(d["estimate"]) },
	}
	for _, c := range checks {
		if err := c(); err != nil {
			return err
		}
	}
	return nil
}

func validEstimate(raw json.RawMessage) error {
	if raw == nil {
		return nil
	}
	var h float64
	if json.Unmarshal(raw, &h) != nil || h < MinEstimate || h > MaxEstimate || h*4 != math.Trunc(h*4) {
		return errors.New("ước lượng từ 0.25 đến 1000 giờ, theo bước 0.25")
	}
	return nil
}

func validDesc(raw json.RawMessage) error {
	var runs []doc.Run
	if json.Unmarshal(raw, &runs) == nil && utf8.RuneCountInString(doc.PlainText(runs)) > MaxDescRunes {
		return fmt.Errorf("mô tả tối đa %d ký tự", MaxDescRunes)
	}
	return doc.Validate("blocks", "desc", map[string]json.RawMessage{"at": json.RawMessage(`"a0"`), "type": json.RawMessage(`"paragraph"`), "runs": raw})
}

func validAssignees(raw json.RawMessage) error {
	if raw == nil {
		return nil
	}
	var ids []int64
	if json.Unmarshal(raw, &ids) != nil || len(ids) > MaxAssignees || slices.ContainsFunc(ids, func(id int64) bool { return id <= 0 }) || hasDup(ids) {
		return fmt.Errorf("người được giao là tối đa %d mã thành viên khác nhau", MaxAssignees)
	}
	return nil
}

func validLabels(raw json.RawMessage) error {
	if raw == nil {
		return nil
	}
	var ids []string
	if json.Unmarshal(raw, &ids) != nil || len(ids) > MaxCardLabels || slices.ContainsFunc(ids, func(id string) bool { return !live.ValidID(id) }) || hasDup(ids) {
		return fmt.Errorf("thẻ có tối đa %d nhãn khác nhau", MaxCardLabels)
	}
	return nil
}

func validChecklist(raw json.RawMessage) error {
	if raw == nil {
		return nil
	}
	var items []map[string]json.RawMessage
	if json.Unmarshal(raw, &items) != nil || len(items) > MaxChecklist {
		return fmt.Errorf("danh sách kiểm tối đa %d mục", MaxChecklist)
	}
	for _, it := range items {
		for k, v := range it {
			if k != "t" && (k != "done" || string(v) != "1") {
				return errors.New("mục kiểm chỉ có t và done = 1")
			}
		}
		if err := text(it["t"], MaxCheckRunes, "mục kiểm"); err != nil {
			return err
		}
	}
	return nil
}

func validLinks(raw json.RawMessage) error {
	if raw == nil {
		return nil
	}
	var links []map[string]json.RawMessage
	if json.Unmarshal(raw, &links) != nil || len(links) > MaxLinks {
		return fmt.Errorf("thẻ có tối đa %d liên kết trang", MaxLinks)
	}
	for _, l := range links {
		if len(l) == 1 && l["url"] != nil {
			if u := str(l["url"]); len(u) > MaxLinkRunes || strings.Contains(u, "..") || !(githubRe.MatchString(u) || gitlabRe.MatchString(u) && !strings.HasPrefix(u, "https://github.com/")) {
				return errors.New("liên kết PR/MR phải là https://…/pull/số hoặc https://…/-/merge_requests/số")
			}
			continue
		}
		if len(l) != 2 || !pageRe.MatchString(str(l["id"])) {
			return errors.New("liên kết trang cần id trang và tiêu đề")
		}
		if err := text(l["title"], MaxLinkRunes, "tiêu đề liên kết"); err != nil {
			return err
		}
	}
	return nil
}

func validComment(id string, d map[string]json.RawMessage) error {
	if !live.ValidID(str(d["card"])) {
		return errors.New("thiếu mã thẻ của bình luận")
	}
	block := maps.Clone(d)
	delete(block, "card")
	block["block"] = d["card"]
	return doc.Validate("comments", id, block)
}

func Stamp(a live.Author, op live.Op, old, merged map[string]json.RawMessage, now time.Time) (map[string]json.RawMessage, error) {
	if op.Coll != "comments" {
		return merged, nil
	}
	return live.StampComment(a, old, merged, now, "card", "parent")
}

// Guard refuses assignees who cannot view the page; only ops that write assignees are checked.
func Guard(ops []live.Op, canView func(uid int64) (bool, error)) error {
	for _, o := range ops {
		if o.Coll != "cards" {
			continue
		}
		raw := o.Fields["assignees"]
		if o.Op == "set" {
			var d struct {
				Assignees json.RawMessage `json:"assignees"`
			}
			_ = json.Unmarshal(o.Data, &d)
			raw = d.Assignees
		}
		var ids []int64
		_ = json.Unmarshal(raw, &ids)
		for _, id := range ids {
			ok, err := canView(id)
			if err != nil {
				return err
			}
			if !ok {
				return &live.RefusedError{IDs: []string{o.ID}, Reason: "người được giao phải là thành viên xem được trang"}
			}
		}
	}
	return nil
}

func text(raw json.RawMessage, max int, what string) error {
	var s string
	if json.Unmarshal(raw, &s) != nil || strings.TrimSpace(s) == "" || utf8.RuneCountInString(s) > max {
		return fmt.Errorf("%s dài 1–%d ký tự", what, max)
	}
	return nil
}

func color(raw json.RawMessage, required bool) error {
	if raw == nil && !required {
		return nil
	}
	if !slices.Contains(Colors, str(raw)) {
		return fmt.Errorf("màu chỉ nhận %s", strings.Join(Colors, ", "))
	}
	return nil
}

func validKey(raw json.RawMessage) bool {
	var s string
	return json.Unmarshal(raw, &s) == nil && sheet.ValidKey(s)
}

func hasDup[T comparable](xs []T) bool {
	seen := map[T]bool{}
	for _, x := range xs {
		if seen[x] {
			return true
		}
		seen[x] = true
	}
	return false
}

func str(raw json.RawMessage) string {
	var s string
	_ = json.Unmarshal(raw, &s)
	return s
}

// Board is a loaded task board in display order.
type Board struct {
	columns  []Column
	cards    map[string][]Card
	labels   map[string]Label
	comments []Comment
}

func Load(recs []live.Record) *Board {
	b := &Board{cards: map[string][]Card{}, labels: map[string]Label{}}
	var cards []Card
	for _, r := range recs {
		if r.Deleted {
			continue
		}
		switch r.Coll {
		case "columns":
			var c Column
			if json.Unmarshal(r.Data, &c) == nil {
				c.ID = r.ID
				b.columns = append(b.columns, c)
			}
		case "cards":
			var c Card
			if json.Unmarshal(r.Data, &c) == nil {
				c.ID = r.ID
				cards = append(cards, c)
			}
		case "labels":
			var l Label
			if json.Unmarshal(r.Data, &l) == nil {
				l.ID = r.ID
				b.labels[r.ID] = l
			}
		case "comments":
			var c Comment
			if json.Unmarshal(r.Data, &c) == nil && c.Gone != 1 {
				c.ID = r.ID
				b.comments = append(b.comments, c)
			}
		}
	}
	slices.SortFunc(b.columns, func(x, y Column) int { return cmp.Or(strings.Compare(x.At, y.At), strings.Compare(x.ID, y.ID)) })
	slices.SortFunc(cards, func(x, y Card) int { return cmp.Or(strings.Compare(x.At, y.At), strings.Compare(x.ID, y.ID)) })
	known := map[string]bool{}
	for _, c := range b.columns {
		known[c.ID] = true
	}
	for _, c := range cards {
		col := c.Column
		if !known[col] && len(b.columns) > 0 {
			col = b.columns[0].ID
		}
		b.cards[col] = append(b.cards[col], c)
	}
	return b
}

func (b *Board) Columns() []Column { return slices.Clone(b.columns) }

// Cards lists a column's cards in order; cards of a missing column show in the first one.
func (b *Board) Cards(column string) []Card { return slices.Clone(b.cards[column]) }

func (b *Board) Label(id string) (Label, bool) {
	l, ok := b.labels[id]
	return l, ok
}

func (b *Board) Labels() []Label {
	out := slices.Collect(maps.Values(b.labels))
	slices.SortFunc(out, func(x, y Label) int { return strings.Compare(x.ID, y.ID) })
	return out
}

// Comments lists live comments by time, replies included.
func (b *Board) Comments() []Comment {
	return slices.SortedFunc(slices.Values(b.comments), func(x, y Comment) int { return cmp.Or(cmp.Compare(x.At, y.At), strings.Compare(x.ID, y.ID)) })
}

func Text(recs []live.Record) string {
	b := Load(recs)
	var parts []string
	for _, col := range b.columns {
		parts = append(parts, col.Title)
		for _, c := range b.cards[col.ID] {
			parts = append(parts, c.Title, doc.PlainText(c.Desc))
			for _, it := range c.Checklist {
				parts = append(parts, it.T)
			}
		}
	}
	for _, c := range b.Comments() {
		parts = append(parts, c.Text)
	}
	return live.JoinText(parts)
}
