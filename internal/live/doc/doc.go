package doc

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"teampages/internal/live"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
)

var Kind = live.Kind{Name: "doc", Marker: "_rt/doc@1.js", SeedFile: "doc.json", Label: "Tài liệu",
	Colls:    []string{"blocks", "comments"},
	Validate: Validate, Merge: Merge, Expand: Expand, Stamp: Stamp, ParseSeed: ParseSeed, Text: Text, Private: []string{"comments"}, ViewerWrites: true, PublicRecord: publicBlock, PublicStream: hideSource, Binds: Binds, Index: indexBlocks, Restored: keepPolls, Assignees: newAssignees, NoAssignee: errAssignee, RefColls: []string{"blocks"},
	Limits: live.Limits{MaxRecords: MaxRecords, MaxBytes: 8 << 20, MaxRecordBytes: 256 << 10}, Draft: draftRules, Copy: copyRules}

const (
	MaxRecords      = 5000
	MaxTextRunes    = 20000
	MaxRuns         = 2000
	MaxTableRows    = 100
	MaxTableCols    = 20
	MaxCommentRunes = 4000
	maxHrefLen      = 2000
	maxAltRunes     = 300
)

type Run struct {
	T string `json:"t"`
	B int    `json:"b,omitempty"`
	I int    `json:"i,omitempty"`
	C int    `json:"c,omitempty"`
	A string `json:"a,omitempty"`
	S string `json:"s,omitempty"`
	K string `json:"k,omitempty"`
	U int64  `json:"u,omitempty"`
	N string `json:"n,omitempty"`
	W int64  `json:"w,omitempty"`
}

type Block struct {
	ID      string    `json:"-"`
	At      string    `json:"at,omitempty"`
	Type    string    `json:"type"`
	Level   int       `json:"level,omitempty"`
	Runs    []Run     `json:"runs,omitempty"`
	Checked int       `json:"checked,omitempty"`
	Rows    [][][]Run `json:"rows,omitempty"`
	Src     string    `json:"src,omitempty"`
	Alt     string    `json:"alt,omitempty"`
	Page    string    `json:"page,omitempty"`
	Chart   string    `json:"chart,omitempty"`
	// Block is the block of Page an embed shows, a heading with its section; empty for the whole page.
	Block string `json:"block,omitempty"`
	// Tone makes a quote a callout, Lang names the language of a code block, Fold ("open" or "closed" at first) lets a heading fold its section.
	Tone string `json:"tone,omitempty"`
	Lang string `json:"lang,omitempty"`
	Fold string `json:"fold,omitempty"`
	// Who is the user a check block is assigned to and Due its day (YYYY-MM-DD); another text type only carries them along.
	Who int64  `json:"who,omitempty"`
	Due string `json:"due,omitempty"`
	// Status and Newer belong to a decision, a quote with that tone; Newer is the decision that replaced it, "#block" here or "page#block".
	// Who and Due are who decided and the day. Another text type only carries them along.
	Status string `json:"status,omitempty"`
	Newer  string `json:"newer,omitempty"`
	// Poll makes a text block a poll, whatever its type; Runs then follow from it.
	Poll *Poll `json:"poll,omitempty"`
}

type Comment struct {
	ID       string    `json:"id"`
	Block    string    `json:"block"`
	Text     string    `json:"text"`
	By       string    `json:"by"`
	UID      int64     `json:"uid"`
	At       int64     `json:"at"`
	Parent   string    `json:"parent,omitempty"`
	Resolved int       `json:"resolved,omitempty"`
	Gone     int       `json:"gone,omitempty"`
	Replies  []Comment `json:"replies,omitempty"`
}

var (
	textTypes   = map[string]bool{"heading": true, "paragraph": true, "bullet": true, "number": true, "check": true, "quote": true, "code": true}
	fieldsOf    = map[string][]string{"heading": {"level", "runs"}, "check": {"checked", "runs"}, "table": {"rows"}, "image": {"src", "alt"}, "divider": nil, "embed": {"page", "chart", "block"}, "toc": nil}
	styleFields = map[string]*regexp.Regexp{"tone": regexp.MustCompile(`^(note|tip|warning|danger|decision)$`), "status": regexp.MustCompile(`^(proposed|decided|replaced)$`), "newer": newerRe, "lang": regexp.MustCompile(`^[a-z0-9][a-z0-9+#._-]{0,29}$`), "fold": regexp.MustCompile(`^(open|closed)$`)}
	runKeys     = map[string]bool{"t": true, "b": true, "i": true, "c": true, "a": true}
	comKeys     = map[string]bool{"block": true, "text": true, "parent": true, "resolved": true, "gone": true, "by": true, "uid": true, "at": true, "guest": true, "re": true}
)

func allowedFields(typ string) ([]string, bool) {
	if f, ok := fieldsOf[typ]; ok {
		return f, true
	}
	if textTypes[typ] {
		return []string{"runs"}, true
	}
	return nil, false
}

func Validate(coll, id string, d map[string]json.RawMessage) error {
	for k, v := range d {
		if isNull(v) {
			return fmt.Errorf("trường %s không được là null", k)
		}
	}
	switch coll {
	case "blocks":
		return validBlock(d)
	case "comments":
		return validComment(id, d)
	}
	return errors.New("nhóm không thuộc tài liệu")
}

func validBlock(d map[string]json.RawMessage) error {
	if !sheet.ValidKey(str(d["at"])) {
		return errors.New("vị trí khối không hợp lệ")
	}
	typ := str(d["type"])
	fields, ok := allowedFields(typ)
	if !ok {
		return fmt.Errorf("loại khối %q không được hỗ trợ", typ)
	}
	for k, v := range d {
		if style := styleFields[k]; style != nil && textTypes[typ] {
			if !style.MatchString(str(v)) {
				return fmt.Errorf("giá trị của %s không hợp lệ", k)
			}
			continue
		}
		if textTypes[typ] && (k == "who" || k == "due" || k == "poll") {
			continue
		}
		if k != "at" && k != "type" && !slices.Contains(fields, k) {
			return fmt.Errorf("trường %s không dùng cho khối %s", k, typ)
		}
	}
	if raw, ok := d["who"]; ok && !validWho(raw) {
		return errors.New("người được giao phải là mã của một thành viên")
	}
	if raw, ok := d["due"]; ok && !validDay(str(raw)) {
		return errors.New("hạn phải là ngày có thật, dạng YYYY-MM-DD")
	}
	if raw, ok := d["poll"]; ok {
		if err := validPoll(raw); err != nil {
			return err
		}
	}
	if raw, ok := d["runs"]; ok {
		if err := validRuns(raw, true); err != nil {
			return err
		}
	}
	switch typ {
	case "heading":
		var n int
		if json.Unmarshal(d["level"], &n) != nil || n < 1 || n > 3 {
			return errors.New("tiêu đề chỉ có cấp 1, 2 hoặc 3")
		}
	case "check":
		if raw, ok := d["checked"]; ok && !isOne(raw) {
			return errors.New("checked chỉ nhận giá trị 1")
		}
	case "table":
		return validTable(d["rows"])
	case "embed":
		if !pages.ValidPageID(str(d["page"])) {
			return errors.New("khối nhúng thiếu mã trang")
		}
		if raw, ok := d["chart"]; ok && !live.ValidID(str(raw)) {
			return errors.New("mã biểu đồ không hợp lệ")
		}
		if raw, ok := d["block"]; ok && (!live.ValidID(str(raw)) || d["chart"] != nil) {
			return errors.New("mã khối dùng chung không hợp lệ")
		}
	case "image":
		var alt string
		if !live.ValidImageSrc(str(d["src"])) {
			return errors.New("ảnh chỉ nhận data:image/svg+xml, png, jpeg hoặc webp, tối đa 200 KB")
		}
		if raw, ok := d["alt"]; ok && (json.Unmarshal(raw, &alt) != nil || utf8.RuneCountInString(alt) > maxAltRunes) {
			return fmt.Errorf("mô tả ảnh tối đa %d ký tự", maxAltRunes)
		}
	}
	return nil
}

func validTable(raw json.RawMessage) error {
	var rows [][]json.RawMessage
	if json.Unmarshal(raw, &rows) != nil || len(rows) == 0 || len(rows) > MaxTableRows {
		return fmt.Errorf("bảng có 1–%d hàng", MaxTableRows)
	}
	for _, r := range rows {
		if len(r) == 0 || len(r) > MaxTableCols {
			return fmt.Errorf("mỗi hàng của bảng có 1–%d cột", MaxTableCols)
		}
		for _, c := range r {
			if err := validRuns(c, false); err != nil {
				return err
			}
		}
	}
	return nil
}

func validRuns(raw json.RawMessage, suggest bool) error {
	var runs []map[string]json.RawMessage
	if json.Unmarshal(raw, &runs) != nil || len(runs) > MaxRuns {
		return fmt.Errorf("nội dung khối phải là danh sách tối đa %d đoạn chữ", MaxRuns)
	}
	total := 0
	for _, r := range runs {
		var t string
		if json.Unmarshal(r["t"], &t) != nil {
			return errors.New("đoạn chữ thiếu nội dung")
		}
		total += utf8.RuneCountInString(t)
		if err := validSuggestion(r, suggest); err != nil {
			return err
		}
		for k, v := range r {
			switch {
			case suggestKeys[k]:
			case !runKeys[k]:
				return fmt.Errorf("định dạng %s không được hỗ trợ", k)
			case k == "a":
				if !ValidHref(str(v)) {
					return errors.New("liên kết chỉ nhận http, https hoặc mailto")
				}
			case k != "t" && !isOne(v):
				return fmt.Errorf("%s chỉ nhận giá trị 1", k)
			}
		}
	}
	if total > MaxTextRunes {
		return fmt.Errorf("một khối tối đa %d ký tự", MaxTextRunes)
	}
	return nil
}

func ValidHref(h string) bool {
	if h == "" || len(h) > maxHrefLen || strings.ContainsAny(h, " \t\r\n\"<>") {
		return false
	}
	l := strings.ToLower(h)
	return strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "mailto:")
}

func validComment(id string, d map[string]json.RawMessage) error {
	for k := range d {
		if !comKeys[k] {
			return fmt.Errorf("trường %s không được hỗ trợ", k)
		}
	}
	if !live.ValidID(str(d["block"])) {
		return errors.New("thiếu mã khối của bình luận")
	}
	if raw, ok := d["re"]; ok {
		if err := live.ValidReactions(raw); err != nil {
			return err
		}
	}
	var text string
	if json.Unmarshal(d["text"], &text) != nil || strings.TrimSpace(text) == "" || utf8.RuneCountInString(text) > MaxCommentRunes {
		return fmt.Errorf("bình luận dài 1–%d ký tự", MaxCommentRunes)
	}
	var by string
	var uid, at int64
	if json.Unmarshal(d["by"], &by) != nil || json.Unmarshal(d["uid"], &uid) != nil || json.Unmarshal(d["at"], &at) != nil || uid < 0 || at < 0 {
		return errors.New("thiếu người viết hoặc thời gian của bình luận")
	}
	if raw, ok := d["parent"]; ok {
		if p := str(raw); !live.ValidID(p) || p == id {
			return errors.New("parent không hợp lệ")
		}
		if d["resolved"] != nil {
			return errors.New("trả lời không đóng riêng được")
		}
	}
	for _, f := range []string{"resolved", "gone", "guest"} {
		if raw, ok := d[f]; ok && !isOne(raw) {
			return fmt.Errorf("%s chỉ nhận giá trị 1", f)
		}
	}
	return nil
}

func Stamp(a live.Author, op live.Op, old, merged map[string]json.RawMessage, now time.Time) (map[string]json.RawMessage, error) {
	if op.Coll == "blocks" {
		if op.Moved {
			return merged, nil
		}
		if !a.Restore {
			merged = apartFromTasks(op, old, merged)
		}
		return stampBlock(a, old, merged, now)
	}
	if op.Coll != "comments" {
		if a.ViewOnly {
			return nil, errViewOnly
		}
		return merged, nil
	}
	out, err := live.StampComment(a, old, merged, now, "block", "parent")
	if err == nil && a.ViewOnly && old != nil && string(old["uid"]) != strconv.FormatInt(a.ID, 10) && !sameValue(old["resolved"], out["resolved"]) {
		return nil, errViewOnly
	}
	return out, err
}

type Doc struct {
	blocks   []Block
	comments []Comment
}

func Load(recs []live.Record) *Doc {
	d := &Doc{}
	for _, r := range recs {
		if r.Deleted {
			continue
		}
		switch r.Coll {
		case "blocks":
			var b Block
			if json.Unmarshal(r.Data, &b) == nil {
				b.ID = r.ID
				d.blocks = append(d.blocks, b)
			}
		case "comments":
			var c Comment
			if json.Unmarshal(r.Data, &c) == nil {
				c.ID = r.ID
				d.comments = append(d.comments, c)
			}
		}
	}
	slices.SortFunc(d.blocks, func(a, b Block) int { return cmp.Or(strings.Compare(a.At, b.At), strings.Compare(a.ID, b.ID)) })
	return d
}

func (d *Doc) Blocks() []Block { return slices.Clone(d.blocks) }

func (d *Doc) Threads() []Comment {
	alive := map[string]bool{}
	for _, b := range d.blocks {
		alive[b.ID] = true
	}
	replies := map[string][]Comment{}
	var out []Comment
	for _, c := range d.comments {
		switch {
		case c.Gone == 1:
		case c.Parent != "":
			replies[c.Parent] = append(replies[c.Parent], c)
		case alive[c.Block]:
			out = append(out, c)
		}
	}
	byTime := func(a, b Comment) int { return cmp.Or(cmp.Compare(a.At, b.At), strings.Compare(a.ID, b.ID)) }
	for i := range out {
		out[i].Replies = slices.SortedFunc(slices.Values(replies[out[i].ID]), byTime)
	}
	slices.SortFunc(out, func(a, b Comment) int { return cmp.Or(cmp.Compare(a.Resolved, b.Resolved), byTime(a, b)) })
	return out
}

func PlainText(runs []Run) string {
	var b strings.Builder
	for _, r := range runs {
		b.WriteString(r.T)
	}
	return b.String()
}

func Text(recs []live.Record) string {
	d := Load(recs)
	var parts []string
	for _, b := range d.blocks {
		parts = append(parts, PlainText(BaseRuns(b.Runs)), b.Alt)
		for _, row := range b.Rows {
			for _, c := range row {
				parts = append(parts, PlainText(c))
			}
		}
	}
	for _, c := range d.Threads() {
		parts = append(parts, c.Text)
		for _, r := range c.Replies {
			parts = append(parts, r.Text)
		}
	}
	return live.JoinText(parts)
}

func readSeed(b []byte) ([]Block, Notes) {
	var file struct {
		Markdown string `json:"markdown"`
	}
	if b != nil {
		if err := json.Unmarshal(b, &file); err != nil {
			log.Printf("doc.json: %v; seeding an empty document", err)
			file.Markdown = ""
		}
	}
	return ReadNewPage(file.Markdown)
}

// SeedNotes says what a new page leaves out of its seed file b.
func SeedNotes(b []byte) Notes {
	_, notes := readSeed(b)
	return notes
}

func ParseSeed(b []byte) ([]live.Op, error) {
	blocks, _ := readSeed(b)
	if len(blocks) == 0 {
		blocks = []Block{{Type: "paragraph"}}
	}
	keys, err := sheet.NKeysBetween("", "", len(blocks))
	if err != nil {
		return nil, err
	}
	ops := make([]live.Op, 0, len(blocks))
	for i, blk := range blocks {
		blk.At = keys[i]
		data, err := Marshal(blk)
		if err != nil {
			return nil, err
		}
		ops = append(ops, live.Op{Op: "set", Coll: "blocks", ID: fmt.Sprint("b", i+1), Data: data})
	}
	return ops, nil
}

func Marshal(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

func str(raw json.RawMessage) string {
	var s string
	_ = json.Unmarshal(raw, &s)
	return s
}

func isNull(raw json.RawMessage) bool { return string(bytes.TrimSpace(raw)) == "null" }

func isOne(raw json.RawMessage) bool { return string(bytes.TrimSpace(raw)) == "1" }
