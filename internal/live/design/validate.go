package design

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"teampages/internal/live"
)

// Limits from the spec.
const (
	MaxRecords            = 1000
	MaxHTMLBytes          = 700 << 10
	maxHTMLJSON           = 1000000 // encoded html string, so the record stays under the 1 MB cap
	MaxTextRunes          = 4000
	MaxComponentHTMLBytes = 200 << 10
	MaxComponentCSSBytes  = 100 << 10
	MaxSize               = 10000
	maxNameRunes          = 100
	maxTitleRunes         = 200
	maxCoord              = 1e7
)

// Sizes are each kind's default artboard size; doc's height is a start, the runtime grows it to the content.
var Sizes = map[string][2]float64{
	"web": {1440, 900}, "mobile": {390, 844}, "slide": {1920, 1080}, "doc": {1200, 1600}, "other": {1440, 900},
}

var (
	metaKeys     = map[string]bool{"v": true, "title": true, "order": true}
	artboardKeys = map[string]bool{"name": true, "kind": true, "x": true, "y": true, "w": true, "h": true, "start": true, "gone": true}
	htmlKeys     = map[string]bool{"html": true}
	commentKeys  = map[string]bool{"board": true, "x": true, "y": true, "text": true, "by": true, "uid": true, "at": true,
		"parent": true, "resolved": true, "gone": true, "guest": true, "re": true}
	componentKeys = map[string]bool{"name": true, "html": true, "css": true}
)

// Validate checks design records (meta/design, artboards, html, comments, components); other collections are refused.
func Validate(coll, id string, d map[string]json.RawMessage) error {
	allowed := map[string]map[string]bool{"meta": metaKeys, "artboards": artboardKeys, "html": htmlKeys, "comments": commentKeys, "components": componentKeys}[coll]
	if allowed == nil {
		return errors.New("nhóm không thuộc bản thiết kế")
	}
	for k, v := range d {
		if !allowed[k] {
			return fmt.Errorf("trường %s không được hỗ trợ", k)
		}
		if isNull(v) {
			return fmt.Errorf("trường %s không được là null", k)
		}
	}
	switch coll {
	case "meta":
		return validMeta(id, d)
	case "artboards":
		return validArtboard(d)
	case "html":
		var s string
		if json.Unmarshal(d["html"], &s) != nil {
			return errors.New("html phải là chuỗi")
		}
		if len(s) > MaxHTMLBytes {
			return fmt.Errorf("HTML của artboard tối đa %d KB", MaxHTMLBytes>>10)
		}
		// Escapes grow a byte to at most 6, so only large HTML needs the encode.
		if len(s) > maxHTMLJSON/6 {
			if b, err := Marshal(s); err != nil || len(b) > maxHTMLJSON {
				return errors.New("HTML quá lớn sau khi mã hoá (giới hạn ~1 MB)")
			}
		}
		return nil
	case "components":
		return validComponent(d)
	}
	return validComment(id, d)
}

func validComponent(d map[string]json.RawMessage) error {
	var name, html, css string
	if json.Unmarshal(d["name"], &name) != nil || strings.TrimSpace(name) == "" || utf8.RuneCountInString(name) > maxNameRunes {
		return fmt.Errorf("tên component dài 1–%d ký tự", maxNameRunes)
	}
	if json.Unmarshal(d["html"], &html) != nil || len(html) > MaxComponentHTMLBytes {
		return fmt.Errorf("html của component là chuỗi tối đa %d KB", MaxComponentHTMLBytes>>10)
	}
	if raw, ok := d["css"]; ok && (json.Unmarshal(raw, &css) != nil || len(css) > MaxComponentCSSBytes) {
		return fmt.Errorf("css của component là chuỗi tối đa %d KB", MaxComponentCSSBytes>>10)
	}
	return nil
}

func validMeta(id string, d map[string]json.RawMessage) error {
	if id != "design" {
		return errors.New(`nhóm meta chỉ có bản ghi "design"`)
	}
	var v int
	if json.Unmarshal(d["v"], &v) != nil || v != 1 {
		return errors.New("meta.v phải là 1")
	}
	var title string
	if json.Unmarshal(d["title"], &title) != nil || utf8.RuneCountInString(title) > maxTitleRunes {
		return fmt.Errorf("tiêu đề phải là chuỗi tối đa %d ký tự", maxTitleRunes)
	}
	var order []string
	if json.Unmarshal(d["order"], &order) != nil || order == nil {
		return errors.New("meta.order phải là danh sách mã artboard")
	}
	seen := map[string]bool{}
	for _, o := range order {
		if !live.ValidID(o) || seen[o] {
			return errors.New("meta.order chứa mã artboard không hợp lệ hoặc trùng")
		}
		seen[o] = true
	}
	return nil
}

func validArtboard(d map[string]json.RawMessage) error {
	var name string
	if json.Unmarshal(d["name"], &name) != nil || strings.TrimSpace(name) == "" || utf8.RuneCountInString(name) > maxNameRunes {
		return fmt.Errorf("tên artboard dài 1–%d ký tự", maxNameRunes)
	}
	if _, ok := Sizes[str(d["kind"])]; !ok {
		return errors.New("kind chỉ nhận web, mobile, slide, doc, other")
	}
	for _, f := range []string{"x", "y"} {
		if n, ok := num(d[f]); !ok || math.Abs(n) > maxCoord {
			return fmt.Errorf("%s phải là số", f)
		}
	}
	for _, f := range []string{"w", "h"} {
		if n, ok := num(d[f]); !ok || n < 1 || n > MaxSize {
			return fmt.Errorf("%s phải là số từ 1 đến %d", f, MaxSize)
		}
	}
	return flags(d, "start", "gone")
}

func validComment(id string, d map[string]json.RawMessage) error {
	if !live.ValidID(str(d["board"])) {
		return errors.New("thiếu mã artboard của bình luận")
	}
	if raw, ok := d["re"]; ok {
		if err := live.ValidReactions(raw); err != nil {
			return err
		}
	}
	var text string
	if json.Unmarshal(d["text"], &text) != nil || strings.TrimSpace(text) == "" || utf8.RuneCountInString(text) > MaxTextRunes {
		return fmt.Errorf("bình luận dài 1–%d ký tự", MaxTextRunes)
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
		// Replies carry no pin and cannot be resolved on their own.
		if d["x"] != nil || d["y"] != nil || d["resolved"] != nil {
			return errors.New("trả lời không có ghim và không đóng riêng được")
		}
	} else {
		for _, f := range []string{"x", "y"} {
			if n, ok := num(d[f]); !ok || n < 0 || n > 1 {
				return fmt.Errorf("%s của ghim phải từ 0 đến 1", f)
			}
		}
	}
	return flags(d, "resolved", "gone", "guest")
}

// flags accepts each field absent or the number 1.
func flags(d map[string]json.RawMessage, fs ...string) error {
	for _, f := range fs {
		if raw, ok := d[f]; ok && !isOne(raw) {
			return fmt.Errorf("%s chỉ nhận giá trị 1", f)
		}
	}
	return nil
}

func num(raw json.RawMessage) (float64, bool) {
	var n float64
	return n, json.Unmarshal(raw, &n) == nil
}

// Marshal encodes like the store: no HTML escaping, no trailing newline.
func Marshal(v any) ([]byte, error) {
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
