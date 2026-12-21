package sheet

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"teampages/internal/live"
)

// Limits from the spec.
const (
	MaxRecords    = 10000
	MaxTabs       = 20
	MaxCols       = 200
	MaxInputRunes = 10000
	maxNameRunes  = 60
	maxTitleRunes = 200
	maxSize       = 2000 // column width, row height in px
	maxDecimals   = 10
)

var (
	colorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	tzRe    = regexp.MustCompile(`^[A-Za-z0-9_+/-]{1,64}$`)

	// Row fields that are not cells; column ids may not take these names.
	rowFields  = map[string]bool{"tab": true, "at": true, "h": true, "gone": true}
	fmtKinds   = map[string]bool{"num": true, "cur": true, "pct": true, "date": true, "text": true}
	currencies = map[string]bool{"VND": true, "USD": true, "EUR": true}
	aligns     = map[string]bool{"left": true, "center": true, "right": true}
)

// Validate checks sheet records (meta/sheet, tabs, cols, rows, charts, validations, condfmts); other collections are refused.
// A patch's null fields are removed by the store before this runs, so any null seen here came in a set.
func Validate(coll, id string, d map[string]json.RawMessage) error {
	for k, v := range d {
		if isNull(v) {
			return fmt.Errorf("trường %s không được là null", k)
		}
	}
	switch coll {
	case "meta":
		return validMeta(id, d)
	case "tabs":
		return validTab(d)
	case "cols":
		if rowFields[id] {
			return errors.New("mã cột trùng tên trường của dòng")
		}
		if err := validPlace(d); err != nil {
			return err
		}
		return validSize(d, "w")
	case "rows":
		return validRow(d)
	case "charts", "validations", "condfmts", "names", "protections", "pivots":
		return validObject(coll, d)
	}
	return errors.New("nhóm không thuộc bảng tính")
}

func validMeta(id string, d map[string]json.RawMessage) error {
	if id != "sheet" {
		return errors.New(`nhóm meta chỉ có bản ghi "sheet"`)
	}
	var v int
	if json.Unmarshal(d["v"], &v) != nil || v != 1 {
		return errors.New("meta.v phải là 1")
	}
	var title string
	if json.Unmarshal(d["title"], &title) != nil || utf8.RuneCountInString(title) > maxTitleRunes {
		return fmt.Errorf("tiêu đề phải là chuỗi tối đa %d ký tự", maxTitleRunes)
	}
	var tabs []string
	if json.Unmarshal(d["tabs"], &tabs) != nil || tabs == nil {
		return errors.New("meta.tabs phải là danh sách mã trang tính")
	}
	seen := map[string]bool{}
	for _, t := range tabs {
		if !live.ValidID(t) || seen[t] {
			return errors.New("meta.tabs chứa mã trang tính không hợp lệ hoặc trùng")
		}
		seen[t] = true
	}
	if raw, ok := d["tz"]; ok {
		var tz string
		if json.Unmarshal(raw, &tz) != nil || !tzRe.MatchString(tz) {
			return errors.New("meta.tz không hợp lệ")
		}
	}
	return nil
}

func validTab(d map[string]json.RawMessage) error {
	var name string
	if json.Unmarshal(d["name"], &name) != nil || !ValidTabName(name) {
		return fmt.Errorf("tên trang tính dài 1–%d ký tự, không chứa ' ! [ ] * ? / \\ :", maxNameRunes)
	}
	if err := validFlag(d, "frozen"); err != nil {
		return err
	}
	return validFlag(d, "gone")
}

// ValidTabName applies the spec's tab name rule.
func ValidTabName(name string) bool {
	n := utf8.RuneCountInString(name)
	return n >= 1 && n <= maxNameRunes && !strings.ContainsAny(name, `'![]*?/\:`)
}

// validPlace checks the tab and at fields shared by rows and columns.
func validPlace(d map[string]json.RawMessage) error {
	var tab, at string
	if json.Unmarshal(d["tab"], &tab) != nil || !live.ValidID(tab) {
		return errors.New("thiếu mã trang tính")
	}
	if json.Unmarshal(d["at"], &at) != nil || !ValidKey(at) {
		return errors.New("vị trí (at) không hợp lệ")
	}
	return validFlag(d, "gone")
}

// ErrRowTooBig names the record cap in sheet terms, before the store's generic limit fires.
var ErrRowTooBig = fmt.Errorf("Dòng quá lớn (giới hạn %d KB)", live.MaxRecordBytes>>10)

func validRow(d map[string]json.RawMessage) error {
	if err := validPlace(d); err != nil {
		return err
	}
	if rowTooBig(d) {
		return ErrRowTooBig
	}
	if err := validSize(d, "h"); err != nil {
		return err
	}
	for k, v := range d {
		if rowFields[k] {
			continue
		}
		if !live.ValidID(k) {
			return errors.New("mã cột không hợp lệ")
		}
		if err := validCell(v); err != nil {
			return err
		}
	}
	return nil
}

// validFlag accepts an absent field or the number 1.
func validFlag(d map[string]json.RawMessage, f string) error {
	raw, ok := d[f]
	if !ok {
		return nil
	}
	if !isOne(raw) {
		return fmt.Errorf("%s chỉ nhận giá trị 1", f)
	}
	return nil
}

func validSize(d map[string]json.RawMessage, f string) error {
	raw, ok := d[f]
	if !ok {
		return nil
	}
	var n float64
	if json.Unmarshal(raw, &n) != nil || n < 1 || n > maxSize {
		return fmt.Errorf("%s phải là số từ 1 đến %d", f, maxSize)
	}
	return nil
}

var (
	cellKeys = map[string]bool{"in": true, "fmt": true, "b": true, "i": true, "color": true, "bg": true, "align": true}
	fmtKeys  = map[string]bool{"k": true, "d": true, "cur": true}
)

// object decodes a JSON object whose keys must all be allowed; keys match exactly, unlike struct decoding.
func object(raw json.RawMessage, allowed map[string]bool) (map[string]json.RawMessage, bool) {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return nil, false
	}
	for k, v := range m {
		if !allowed[k] || isNull(v) {
			return nil, false
		}
	}
	return m, true
}

func validCell(raw json.RawMessage) error {
	c, ok := object(raw, cellKeys)
	if !ok {
		return errors.New("ô không hợp lệ")
	}
	var in any // absent: a formatted empty cell
	if raw, ok := c["in"]; ok && json.Unmarshal(raw, &in) != nil {
		return errors.New("ô không hợp lệ")
	}
	switch in := in.(type) {
	case nil, float64, bool: // nil only when absent; null was refused above
	case string:
		if utf8.RuneCountInString(in) > MaxInputRunes {
			return fmt.Errorf("ô tối đa %d ký tự", MaxInputRunes)
		}
	default:
		return errors.New("nội dung ô phải là số, chuỗi hoặc đúng/sai")
	}
	if raw, ok := c["fmt"]; ok && !validFmt(raw) {
		return errors.New("định dạng ô không hợp lệ")
	}
	for _, f := range []string{"b", "i"} {
		var b bool
		if raw, ok := c[f]; ok && json.Unmarshal(raw, &b) != nil {
			return fmt.Errorf("%s phải là true hoặc false", f)
		}
	}
	for _, f := range []string{"color", "bg"} {
		if raw, ok := c[f]; ok && !colorRe.MatchString(str(raw)) {
			return errors.New("màu phải có dạng #rrggbb")
		}
	}
	if raw, ok := c["align"]; ok && !aligns[str(raw)] {
		return errors.New("căn lề chỉ nhận left, center, right")
	}
	return nil
}

func validFmt(raw json.RawMessage) bool {
	f, ok := object(raw, fmtKeys)
	if !ok || !fmtKinds[str(f["k"])] {
		return false
	}
	if raw, ok := f["d"]; ok {
		var d int
		if json.Unmarshal(raw, &d) != nil || d < 0 || d > maxDecimals {
			return false
		}
	}
	if raw, ok := f["cur"]; ok && !currencies[str(raw)] {
		return false
	}
	return true
}

// rowTooBig measures as the store does; the sum of parts bounds the encoding, so most rows skip the encode.
func rowTooBig(d map[string]json.RawMessage) bool {
	n := 2
	for k, v := range d {
		n += len(k) + len(v) + 4
	}
	if n <= live.MaxRecordBytes {
		return false
	}
	b, err := marshal(d)
	return err != nil || len(b) > live.MaxRecordBytes
}

// marshal encodes like the store: no HTML escaping, no trailing newline.
func marshal(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// str reads a JSON string; anything else reads as "".
func str(raw json.RawMessage) string {
	var s string
	_ = json.Unmarshal(raw, &s)
	return s
}

func isNull(raw json.RawMessage) bool { return string(bytes.TrimSpace(raw)) == "null" }

// isOne is the flag rule: exactly the number 1.
func isOne(raw json.RawMessage) bool { return string(bytes.TrimSpace(raw)) == "1" }
