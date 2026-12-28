// Package db is the live kind for Notion-like databases: typed properties, rows with a doc-block body, shared views,
// relations to other database pages and rollups over them.
package db

import (
	"bytes"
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

var Kind = live.Kind{Name: "db", Marker: "_rt/db@1.js", SeedFile: "db.json", Label: "Cơ sở dữ liệu",
	Colls:    []string{"props", "rows", "views", "body", "comments"},
	Validate: Validate, Stamp: Stamp, ParseSeed: ParseSeed, Text: Text, Guard: Guard, Targets: Targets, Import: Import, Check: CheckDeps,
	Private: []string{"comments"}, RefColls: []string{"props", "rows"}, Copy: copyRules, Reveals: reveals, Shown: shownRecords,
	Limits: live.Limits{MaxRecords: MaxRecords, MaxBytes: 16 << 20, MaxRecordBytes: 256 << 10}}

const (
	MaxRecords    = 10000
	MaxNameRunes  = 100
	MaxTitleRunes = 500
	MaxTextRunes  = 2000
	MaxOptions    = 100
	MaxListItems  = 100
	MaxPeople     = 20
	MaxRowFields  = 200
	MaxFilters    = 20
	MaxSorts      = 5
	MaxVisible    = 200
	maxFilterVal  = 500
	DateLayout    = "2006-01-02"
	TitleProp     = "title"
	NoAccess      = "Không có quyền"
)

var (
	Types      = []string{"text", "number", "select", "multi", "date", "person", "checkbox", "url", "relation", "rollup"}
	ViewTypes  = []string{"table", "board", "calendar", "gallery", "timeline"}
	Fns        = []string{"count", "sum", "avg", "min", "max"}
	FilterOps  = []string{"eq", "neq", "contains", "empty", "notempty", "gt", "lt", "checked", "unchecked"}
	Colors     = []string{"gray", "yellow", "peach", "pink", "green", "blue", "purple"}
	pageRe     = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	propFields = []string{"at", "name", "type", "options", "target", "rollup"}
	viewFields = []string{"at", "name", "type", "filters", "sorts", "group", "date", "end", "deps", "props"}
	suggestRun = []string{"s", "k", "u", "n", "w"}
)

func Validate(coll, id string, d map[string]json.RawMessage) error {
	for k, v := range d {
		if string(bytes.TrimSpace(v)) == "null" {
			return fmt.Errorf("trường %s không được là null", k)
		}
	}
	switch coll {
	case "props":
		return validProp(d)
	case "rows":
		return validRow(d)
	case "views":
		return validView(d)
	case "body":
		return validBody(id, d)
	case "comments":
		return validComment(id, d)
	}
	return errors.New("nhóm không thuộc cơ sở dữ liệu")
}

func only(d map[string]json.RawMessage, fields []string) error {
	for k := range d {
		if !slices.Contains(fields, k) {
			return fmt.Errorf("trường %s không được hỗ trợ", k)
		}
	}
	return nil
}

func validProp(d map[string]json.RawMessage) error {
	if err := only(d, propFields); err != nil {
		return err
	}
	if !validKey(d["at"]) {
		return errors.New("vị trí thuộc tính không hợp lệ")
	}
	if err := text(d["name"], MaxNameRunes, "tên thuộc tính"); err != nil {
		return err
	}
	typ := str(d["type"])
	if !slices.Contains(Types, typ) {
		return fmt.Errorf("loại thuộc tính chỉ nhận %s", strings.Join(Types, ", "))
	}
	has := func(f string) bool { _, ok := d[f]; return ok }
	choice := typ == "select" || typ == "multi"
	switch {
	case has("options") && !choice:
		return errors.New("chỉ thuộc tính chọn mới có lựa chọn")
	case has("target") != (typ == "relation"):
		return errors.New("thuộc tính quan hệ cần đúng một trang đích")
	case has("rollup") != (typ == "rollup"):
		return errors.New("thuộc tính tổng hợp cần cách tính")
	case typ == "relation" && !pageRe.MatchString(str(d["target"])):
		return errors.New("trang đích của quan hệ không hợp lệ")
	case choice && has("options"):
		return validOptions(d["options"])
	case typ == "rollup":
		return validRollup(d["rollup"])
	}
	return nil
}

func validOptions(raw json.RawMessage) error {
	var opts []map[string]json.RawMessage
	if json.Unmarshal(raw, &opts) != nil || len(opts) > MaxOptions {
		return fmt.Errorf("tối đa %d lựa chọn", MaxOptions)
	}
	seen := map[string]bool{}
	for _, o := range opts {
		if err := only(o, []string{"id", "name", "color"}); err != nil {
			return err
		}
		id := str(o["id"])
		if !live.ValidID(id) || seen[id] {
			return errors.New("mã lựa chọn không hợp lệ hoặc trùng")
		}
		seen[id] = true
		if err := text(o["name"], MaxNameRunes, "tên lựa chọn"); err != nil {
			return err
		}
		if !slices.Contains(Colors, str(o["color"])) {
			return fmt.Errorf("màu chỉ nhận %s", strings.Join(Colors, ", "))
		}
	}
	return nil
}

func validRollup(raw json.RawMessage) error {
	var r map[string]json.RawMessage
	if json.Unmarshal(raw, &r) != nil || only(r, []string{"rel", "prop", "fn"}) != nil {
		return errors.New("tổng hợp chỉ có rel, prop, fn")
	}
	if !live.ValidID(str(r["rel"])) || !live.ValidID(str(r["prop"])) || !slices.Contains(Fns, str(r["fn"])) {
		return fmt.Errorf("tổng hợp cần thuộc tính quan hệ, thuộc tính đích và cách tính %s", strings.Join(Fns, ", "))
	}
	return nil
}

func validRow(d map[string]json.RawMessage) error {
	if !validKey(d["at"]) {
		return errors.New("vị trí dòng không hợp lệ")
	}
	if len(d) > MaxRowFields+2 {
		return fmt.Errorf("một dòng tối đa %d giá trị", MaxRowFields)
	}
	if raw, ok := d[TitleProp]; ok {
		var s string
		if json.Unmarshal(raw, &s) != nil || utf8.RuneCountInString(s) > MaxTitleRunes {
			return fmt.Errorf("tên dòng tối đa %d ký tự", MaxTitleRunes)
		}
	}
	for k, v := range d {
		if k == "at" || k == TitleProp {
			continue
		}
		if !live.ValidID(k) {
			return fmt.Errorf("mã thuộc tính %q không hợp lệ", k)
		}
		if err := validValue(v); err != nil {
			return fmt.Errorf("giá trị %s: %w", k, err)
		}
	}
	return nil
}

func validValue(raw json.RawMessage) error {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return errors.New("trống")
	}
	switch raw[0] {
	case '"':
		var s string
		if json.Unmarshal(raw, &s) != nil || utf8.RuneCountInString(s) > MaxTextRunes {
			return fmt.Errorf("chữ tối đa %d ký tự", MaxTextRunes)
		}
		return nil
	case '[':
		return validList(raw)
	}
	var f float64
	if json.Unmarshal(raw, &f) != nil || math.IsInf(f, 0) {
		return errors.New("chỉ nhận chữ, số hoặc danh sách")
	}
	return nil
}

func validList(raw json.RawMessage) error {
	var ids []string
	if json.Unmarshal(raw, &ids) == nil {
		if len(ids) == 0 || len(ids) > MaxListItems || slices.ContainsFunc(ids, func(s string) bool { return !live.ValidID(s) }) || hasDup(ids) {
			return fmt.Errorf("danh sách có 1–%d mã khác nhau", MaxListItems)
		}
		return nil
	}
	var uids []int64
	if json.Unmarshal(raw, &uids) != nil || len(uids) == 0 || len(uids) > MaxPeople || slices.ContainsFunc(uids, func(id int64) bool { return id <= 0 }) || hasDup(uids) {
		return fmt.Errorf("người là 1–%d mã thành viên khác nhau", MaxPeople)
	}
	return nil
}

func validView(d map[string]json.RawMessage) error {
	if err := only(d, viewFields); err != nil {
		return err
	}
	if !validKey(d["at"]) {
		return errors.New("vị trí chế độ xem không hợp lệ")
	}
	if err := text(d["name"], MaxNameRunes, "tên chế độ xem"); err != nil {
		return err
	}
	if !slices.Contains(ViewTypes, str(d["type"])) {
		return fmt.Errorf("chế độ xem chỉ nhận %s", strings.Join(ViewTypes, ", "))
	}
	for _, f := range []string{"group", "date", "end", "deps"} {
		if raw, ok := d[f]; ok && !live.ValidID(str(raw)) {
			return fmt.Errorf("%s phải là mã thuộc tính", f)
		}
	}
	if raw, ok := d["props"]; ok {
		var ids []string
		if json.Unmarshal(raw, &ids) != nil || len(ids) > MaxVisible || slices.ContainsFunc(ids, func(s string) bool { return !live.ValidID(s) }) || hasDup(ids) {
			return errors.New("danh sách cột hiện không hợp lệ")
		}
	}
	return errors.Join(validFilters(d["filters"]), validSorts(d["sorts"]))
}

func validFilters(raw json.RawMessage) error {
	if raw == nil {
		return nil
	}
	var fs []map[string]json.RawMessage
	if json.Unmarshal(raw, &fs) != nil || len(fs) > MaxFilters {
		return fmt.Errorf("tối đa %d bộ lọc", MaxFilters)
	}
	for _, f := range fs {
		if only(f, []string{"prop", "op", "val"}) != nil || !live.ValidID(str(f["prop"])) || !slices.Contains(FilterOps, str(f["op"])) {
			return errors.New("bộ lọc cần prop, op hợp lệ")
		}
		if v, ok := f["val"]; ok {
			var s string
			var n float64
			if (json.Unmarshal(v, &s) != nil || utf8.RuneCountInString(s) > maxFilterVal) && json.Unmarshal(v, &n) != nil {
				return errors.New("giá trị lọc là chữ hoặc số")
			}
		}
	}
	return nil
}

func validSorts(raw json.RawMessage) error {
	if raw == nil {
		return nil
	}
	var ss []map[string]json.RawMessage
	if json.Unmarshal(raw, &ss) != nil || len(ss) > MaxSorts {
		return fmt.Errorf("tối đa %d cách sắp xếp", MaxSorts)
	}
	for _, s := range ss {
		if only(s, []string{"prop", "dir"}) != nil || !live.ValidID(str(s["prop"])) || (str(s["dir"]) != "asc" && str(s["dir"]) != "desc") {
			return errors.New("sắp xếp cần prop và dir asc hoặc desc")
		}
	}
	return nil
}

func validBody(id string, d map[string]json.RawMessage) error {
	if !live.ValidID(str(d["row"])) {
		return errors.New("khối nội dung thiếu mã dòng")
	}
	block := maps.Clone(d)
	delete(block, "row")
	if d["who"] != nil || d["due"] != nil {
		return errors.New("nội dung dòng của cơ sở dữ liệu không nhận người được giao hay hạn")
	}
	if d["status"] != nil || d["newer"] != nil || str(d["tone"]) == doc.DecisionTone {
		return errors.New("nội dung dòng của cơ sở dữ liệu không nhận quyết định")
	}
	if _, ok := d["poll"]; ok {
		return errors.New("nội dung dòng của cơ sở dữ liệu không nhận bình chọn")
	}
	if raw, ok := block["runs"]; ok {
		var runs []map[string]json.RawMessage
		if json.Unmarshal(raw, &runs) == nil && slices.ContainsFunc(runs, func(r map[string]json.RawMessage) bool {
			return slices.ContainsFunc(suggestRun, func(k string) bool { _, ok := r[k]; return ok })
		}) {
			return errors.New("cơ sở dữ liệu không nhận đề xuất sửa")
		}
	}
	return doc.Validate("blocks", id, block)
}

func validComment(id string, d map[string]json.RawMessage) error {
	if !live.ValidID(str(d["row"])) {
		return errors.New("thiếu mã dòng của bình luận")
	}
	block := maps.Clone(d)
	delete(block, "row")
	block["block"] = d["row"]
	return doc.Validate("comments", id, block)
}

func Stamp(a live.Author, op live.Op, old, merged map[string]json.RawMessage, now time.Time) (map[string]json.RawMessage, error) {
	if op.Coll != "comments" {
		return merged, nil
	}
	return live.StampComment(a, old, merged, now, "row", "parent")
}

func opFields(o live.Op) map[string]json.RawMessage {
	if o.Op != "set" {
		return o.Fields
	}
	var d map[string]json.RawMessage
	_ = json.Unmarshal(o.Data, &d)
	return d
}

// Guard refuses person values naming members who cannot view the page; lists of member ids are person values.
func Guard(ops []live.Op, canView func(uid int64) (bool, error)) error {
	for _, o := range ops {
		if o.Coll != "rows" {
			continue
		}
		for k, v := range opFields(o) {
			var ids []int64
			if k == "at" || json.Unmarshal(v, &ids) != nil {
				continue
			}
			for _, id := range ids {
				ok, err := canView(id)
				if err != nil {
					return err
				}
				if !ok {
					return &live.RefusedError{IDs: []string{o.ID}, Reason: "người được chọn phải là thành viên xem được trang"}
				}
			}
		}
	}
	return nil
}

// Targets lists the relation target pages a batch writes.
func Targets(ops []live.Op) []string {
	var out []string
	for _, o := range ops {
		if o.Coll != "props" {
			continue
		}
		if t := str(opFields(o)["target"]); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func text(raw json.RawMessage, max int, what string) error {
	var s string
	if json.Unmarshal(raw, &s) != nil || strings.TrimSpace(s) == "" || utf8.RuneCountInString(s) > max {
		return fmt.Errorf("%s dài 1–%d ký tự", what, max)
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
