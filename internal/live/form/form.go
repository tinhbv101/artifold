// Package form is the live kind for forms: settings, ordered fields and server-owned response state.
package form

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"teampages/internal/live"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
)

var Kind = live.Kind{Name: "form", Marker: "_rt/form@1.js", SeedFile: "form.json", Label: "Biểu mẫu",
	Colls:    []string{"settings", "fields", "sys"},
	Validate: Validate, Stamp: Stamp, Check: Check, ParseSeed: ParseSeed, Text: Text, Private: []string{"sys"}, OwnerOnly: OwnerOnly, Copy: copyRules, Index: followKey, Reveals: reveals, Shown: shownRecords,
	Limits: live.Limits{MaxRecords: MaxFields + 20, MaxBytes: 4 << 20, MaxRecordBytes: 64 << 10}}

const (
	MaxFields       = 100
	MaxOptions      = 50
	MaxOptionRunes  = 200
	MaxLabelRunes   = 300
	MaxHelpRunes    = 1000
	MaxTitleRunes   = 200
	MaxDescRunes    = 2000
	MaxConfirmRunes = 500
	MaxAnswerRunes  = 5000
	MaxTotalRunes   = 30000
	MaxResponses    = 5000
	MaxRating       = 5
	DateLayout      = "2006-01-02"
	TimeKey         = "#time"
	WhoKey          = "#who"
	StateKey        = "#state"

	renamedKey = "renamed"
)

var (
	Types       = []string{"text", "longtext", "number", "date", "choice", "multi", "rating", "file", "heading"}
	fieldKeys   = []string{"at", "type", "label", "help", "required", "options", "page", "show", "kinds"}
	settingKeys = []string{"title", "description", "confirm", "public", "closed", "files"}
	sysKeys     = []string{"sheet", "count", "tab", "head", "cols", "labels", "steps", "quiz", "tries"}
)

type Settings struct {
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	Confirm     string `json:"confirm,omitempty"`
	Public      int    `json:"public,omitempty"`
	Closed      int    `json:"closed,omitempty"`
	Files       int    `json:"files,omitempty"`
}

// Field is a question, a section title, or with Page a section title that starts a new page.
type Field struct {
	ID       string   `json:"-"`
	At       string   `json:"at"`
	Type     string   `json:"type"`
	Label    string   `json:"label"`
	Help     string   `json:"help,omitempty"`
	Required int      `json:"required,omitempty"`
	Options  []string `json:"options,omitempty"`
	Page     int      `json:"page,omitempty"`
	Show     *Show    `json:"show,omitempty"`
	Kinds    []string `json:"kinds,omitempty"`
}

type Sys struct {
	Sheet string `json:"sheet,omitempty"`
	Count int    `json:"count,omitempty"`
	Steps int    `json:"steps,omitempty"`
	Quiz  int    `json:"quiz,omitempty"`
	Tries int    `json:"tries,omitempty"`
	Layout
}

type Form struct {
	Settings Settings
	Fields   []Field
	Sys      Sys
	HasSys   bool
}

func Validate(coll, id string, d map[string]json.RawMessage) error {
	for k, v := range d {
		if string(bytes.TrimSpace(v)) == "null" {
			return fmt.Errorf("trường %s không được là null", k)
		}
	}
	switch coll {
	case "settings":
		return validSettings(id, d)
	case "fields":
		return validField(d)
	case "sys":
		return validSys(id, d)
	}
	return errors.New("nhóm không thuộc biểu mẫu")
}

func onlyKeys(d map[string]json.RawMessage, keys []string) error {
	for k := range d {
		if !slices.Contains(keys, k) {
			return fmt.Errorf("trường %s không được hỗ trợ", k)
		}
	}
	return nil
}

func validSettings(id string, d map[string]json.RawMessage) error {
	if id != "form" {
		return errors.New(`nhóm settings chỉ có bản ghi "form"`)
	}
	return errors.Join(onlyKeys(d, settingKeys),
		optText(d["title"], MaxTitleRunes, "tiêu đề"), optText(d["description"], MaxDescRunes, "mô tả"),
		optText(d["confirm"], MaxConfirmRunes, "lời cảm ơn"), flag(d, "public"), flag(d, "closed"), flag(d, "files"))
}

func validField(d map[string]json.RawMessage) error {
	if err := onlyKeys(d, fieldKeys); err != nil {
		return err
	}
	if !sheet.ValidKey(str(d["at"])) {
		return errors.New("vị trí câu hỏi không hợp lệ")
	}
	typ := str(d["type"])
	if !slices.Contains(Types, typ) {
		return fmt.Errorf("loại câu hỏi %q không được hỗ trợ", typ)
	}
	if err := errors.Join(text(d["label"], MaxLabelRunes, "nội dung câu hỏi"), optText(d["help"], MaxHelpRunes, "gợi ý"), flag(d, "required"), flag(d, "page")); err != nil {
		return err
	}
	if typ == "heading" && d["required"] != nil {
		return errors.New("tiêu đề phần không có bắt buộc")
	}
	if d["page"] != nil && (typ != "heading" || d["show"] != nil) {
		return errors.New("chỉ tiêu đề phần mở được trang mới, và trang không có điều kiện riêng")
	}
	if d["show"] != nil {
		if err := validShow(d["show"]); err != nil {
			return err
		}
	}
	if d["kinds"] != nil {
		if err := validKinds(typ, d["kinds"]); err != nil {
			return err
		}
	}
	hasOptions := typ == "choice" || typ == "multi"
	if raw, ok := d["options"]; ok != hasOptions {
		return errors.New("chỉ câu chọn một hoặc chọn nhiều có lựa chọn, và phải có ít nhất một")
	} else if ok {
		return validOptions(raw)
	}
	return nil
}

func validOptions(raw json.RawMessage) error {
	var opts []string
	if json.Unmarshal(raw, &opts) != nil || len(opts) == 0 || len(opts) > MaxOptions {
		return fmt.Errorf("câu hỏi có 1–%d lựa chọn", MaxOptions)
	}
	seen := map[string]bool{}
	for _, o := range opts {
		if strings.TrimSpace(o) == "" || utf8.RuneCountInString(o) > MaxOptionRunes || seen[o] {
			return fmt.Errorf("lựa chọn dài 1–%d ký tự và không trùng nhau", MaxOptionRunes)
		}
		seen[o] = true
	}
	return nil
}

func validKinds(typ string, raw json.RawMessage) error {
	var kinds []string
	if typ != "file" || json.Unmarshal(raw, &kinds) != nil || len(kinds) == 0 || len(slices.Compact(slices.Sorted(slices.Values(kinds)))) != len(kinds) ||
		slices.ContainsFunc(kinds, func(k string) bool { return !slices.Contains(pages.FormFileKinds, k) }) {
		return errors.New("loại tệp được nhận không hợp lệ")
	}
	return nil
}

func validSys(id string, d map[string]json.RawMessage) error {
	if id != "form" {
		return errors.New(`nhóm sys chỉ có bản ghi "form"`)
	}
	if err := onlyKeys(d, sysKeys); err != nil {
		return err
	}
	if raw, ok := d["sheet"]; ok && !pages.ValidPageID(str(raw)) {
		return errors.New("mã bảng câu trả lời không hợp lệ")
	}
	if raw, ok := d["count"]; ok {
		var n int
		if json.Unmarshal(raw, &n) != nil || n < 0 {
			return errors.New("số câu trả lời không hợp lệ")
		}
	}
	if raw, ok := d["steps"]; ok {
		var n int
		if json.Unmarshal(raw, &n) != nil || n < 0 || n > MaxSteps {
			return errors.New("số bước duyệt không hợp lệ")
		}
	}
	if err := flag(d, "quiz"); err != nil {
		return err
	}
	if raw, ok := d["tries"]; ok {
		var n int
		if json.Unmarshal(raw, &n) != nil || n < 0 || n > MaxTries {
			return errors.New("số lượt làm bài không hợp lệ")
		}
	}
	for _, k := range []string{"tab", "head"} {
		if raw, ok := d[k]; ok && !live.ValidID(str(raw)) {
			return errors.New("vị trí bảng câu trả lời không hợp lệ")
		}
	}
	for _, k := range []string{"cols", "labels"} {
		var m map[string]string
		if raw, ok := d[k]; ok && (json.Unmarshal(raw, &m) != nil || len(m) > sheet.MaxCols ||
			slices.ContainsFunc(slices.Collect(maps.Values(m)), func(c string) bool { return !live.ValidID(c) })) {
			return errors.New("bảng cột câu trả lời không hợp lệ")
		}
	}
	return nil
}

// Stamp keeps sys server-owned: only system edits may write it. The old and new words of a renamed option are for the answer key alone.
func Stamp(a live.Author, op live.Op, old, merged map[string]json.RawMessage, now time.Time) (map[string]json.RawMessage, error) {
	if op.Coll == "sys" && !a.System() {
		return nil, errors.New("chỉ máy chủ được ghi trạng thái câu trả lời")
	}
	if op.Coll == "fields" {
		delete(merged, renamedKey)
	}
	return merged, nil
}

// OwnerOnly keeps opening public answers and closing or reopening the form to the owner: others may only patch other settings.
func OwnerOnly(ops []live.Op) error {
	for _, o := range ops {
		if o.Coll == "settings" && (o.Op != "patch" || o.Fields["public"] != nil || o.Fields["closed"] != nil || o.Fields["files"] != nil) {
			return &live.RefusedError{IDs: []string{o.ID}, Reason: "chỉ chủ biểu mẫu được đóng, mở lại, nhận câu trả lời hoặc nhận tệp qua liên kết công khai"}
		}
	}
	return nil
}

const publicWithSteps = "biểu mẫu có bước duyệt chỉ nhận câu trả lời của thành viên, hãy bỏ các bước duyệt trước"

// Check caps the number of fields of a form and keeps public answers from being on together with approval steps or a limit on tries.
func Check(read func(coll string) ([]live.Record, error), ops []live.Op) error {
	if slices.ContainsFunc(ops, func(o live.Op) bool { return o.Coll == "settings" || o.Coll == "sys" }) {
		settings, err := read("settings")
		if err != nil {
			return err
		}
		sys, err := read("sys")
		if err != nil {
			return err
		}
		f := Load(append(settings, sys...))
		if f.Settings.Public == 1 && f.Sys.Steps > 0 {
			return errors.New(publicWithSteps)
		}
		if f.Settings.Public == 1 && f.Sys.Tries > 0 {
			return errors.New(publicWithTries)
		}
	}
	if !slices.ContainsFunc(ops, func(o live.Op) bool { return o.Coll == "fields" }) {
		return nil
	}
	recs, err := read("fields")
	if err != nil {
		return err
	}
	if len(recs) > MaxFields {
		return fmt.Errorf("%w: biểu mẫu tối đa %d câu hỏi", live.ErrLimit, MaxFields)
	}
	return nil
}

func Load(recs []live.Record) *Form {
	f := &Form{}
	for _, r := range recs {
		if r.Deleted {
			continue
		}
		switch {
		case r.Coll == "settings" && r.ID == "form":
			_ = json.Unmarshal(r.Data, &f.Settings)
		case r.Coll == "sys" && r.ID == "form":
			f.HasSys = json.Unmarshal(r.Data, &f.Sys) == nil
		case r.Coll == "fields":
			var fl Field
			if json.Unmarshal(r.Data, &fl) == nil {
				fl.ID = r.ID
				f.Fields = append(f.Fields, fl)
			}
		}
	}
	slices.SortFunc(f.Fields, func(a, b Field) int { return cmp.Or(strings.Compare(a.At, b.At), strings.Compare(a.ID, b.ID)) })
	return f
}

func Text(recs []live.Record) string {
	f := Load(recs)
	parts := []string{f.Settings.Title, f.Settings.Description}
	for _, fl := range f.Fields {
		parts = append(parts, fl.Label, fl.Help)
		parts = append(parts, fl.Options...)
	}
	return live.JoinText(parts)
}

type seedField struct {
	Type     string   `json:"type"`
	Label    string   `json:"label"`
	Help     string   `json:"help,omitempty"`
	Required bool     `json:"required,omitempty"`
	Options  []string `json:"options,omitempty"`
}

func ParseSeed(b []byte) ([]live.Op, error) {
	var file struct {
		Title       string      `json:"title"`
		Description string      `json:"description"`
		Confirm     string      `json:"confirm"`
		Public      bool        `json:"public"`
		Fields      []seedField `json:"fields"`
	}
	if len(bytes.TrimSpace(b)) > 0 {
		if err := json.Unmarshal(b, &file); err != nil {
			log.Printf("form.json: %v; seeding an empty form", err)
			file.Fields = nil
		}
	}
	set := Settings{Title: file.Title, Description: file.Description, Confirm: file.Confirm}
	if file.Public {
		set.Public = 1
	}
	data, err := json.Marshal(set)
	if err != nil {
		return nil, err
	}
	ops := []live.Op{{Op: "set", Coll: "settings", ID: "form", Data: data}}
	keys, err := sheet.NKeysBetween("", "", max(len(file.Fields), 1))
	if err != nil {
		return nil, err
	}
	for i, sf := range file.Fields[:min(len(file.Fields), MaxFields)] {
		fl := Field{At: keys[i], Type: sf.Type, Label: sf.Label, Help: sf.Help, Options: sf.Options}
		if sf.Required && sf.Type != "heading" {
			fl.Required = 1
		}
		data, err := json.Marshal(fl)
		if err != nil {
			return nil, err
		}
		ops = append(ops, live.Op{Op: "set", Coll: "fields", ID: fmt.Sprint("f", i+1), Data: data})
	}
	return ops, nil
}

func text(raw json.RawMessage, max int, what string) error {
	var s string
	if json.Unmarshal(raw, &s) != nil || strings.TrimSpace(s) == "" || utf8.RuneCountInString(s) > max {
		return fmt.Errorf("%s dài 1–%d ký tự", what, max)
	}
	return nil
}

func optText(raw json.RawMessage, max int, what string) error {
	if raw == nil {
		return nil
	}
	var s string
	if json.Unmarshal(raw, &s) != nil || utf8.RuneCountInString(s) > max {
		return fmt.Errorf("%s tối đa %d ký tự", what, max)
	}
	return nil
}

func flag(d map[string]json.RawMessage, k string) error {
	if raw, ok := d[k]; ok && string(bytes.TrimSpace(raw)) != "1" {
		return fmt.Errorf("%s chỉ nhận giá trị 1", k)
	}
	return nil
}

func str(raw json.RawMessage) string {
	var s string
	_ = json.Unmarshal(raw, &s)
	return s
}
