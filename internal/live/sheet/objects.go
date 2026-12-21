package sheet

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

const (
	MaxCharts      = 30
	MaxValidations = 100
	MaxCondFmts    = 100
	MaxNames       = 200
	MaxProtections = 50
	MaxPivots      = 20
	maxMembers     = 100
	maxPivotFields = 4
	maxPivotVals   = 8
	maxChartTitle  = 100
	maxListItems   = 100
	maxListRunes   = 100
	minChartSize   = 120
	maxChartW      = 1600
	maxChartH      = 1000
)

var (
	objectCaps = map[string]int{"charts": MaxCharts, "validations": MaxValidations, "condfmts": MaxCondFmts,
		"names": MaxNames, "protections": MaxProtections, "pivots": MaxPivots}
	chartTypes  = map[string]bool{"bar": true, "line": true, "pie": true}
	cfRules     = map[string]bool{"gt": true, "lt": true, "between": true, "eq": true, "text": true, "scale": true}
	cfPalette   = map[string]bool{"red": true, "orange": true, "yellow": true, "green": true, "blue": true, "purple": true, "gray": true}
	chartKeys   = map[string]bool{"tab": true, "type": true, "range": true, "at": true, "w": true, "h": true, "title": true, "gone": true}
	listKeys    = map[string]bool{"tab": true, "range": true, "list": true, "gone": true}
	condFmtKeys = map[string]bool{"tab": true, "range": true, "rule": true, "a": true, "b": true, "style": true, "gone": true}
	nameKeys    = map[string]bool{"tab": true, "range": true, "name": true, "gone": true}
	protectKeys = map[string]bool{"tab": true, "range": true, "members": true, "gone": true}
	pivotKeys   = map[string]bool{"tab": true, "range": true, "at": true, "rows": true, "cols": true, "vals": true, "title": true, "gone": true}
	pivotFns    = map[string]bool{"sum": true, "count": true, "avg": true, "min": true, "max": true}
	pivotVal    = map[string]bool{"c": true, "fn": true}
)

func validObject(coll string, d map[string]json.RawMessage) error {
	keys := map[string]map[string]bool{"charts": chartKeys, "validations": listKeys, "condfmts": condFmtKeys,
		"names": nameKeys, "protections": protectKeys, "pivots": pivotKeys}[coll]
	for k := range d {
		if !keys[k] {
			return fmt.Errorf("trường %s không hợp lệ", k)
		}
	}
	var tab string
	if json.Unmarshal(d["tab"], &tab) != nil || !live.ValidID(tab) {
		return errors.New("thiếu mã trang tính")
	}
	if !validRef(str(d["range"]), true) {
		return errors.New("vùng ô không hợp lệ")
	}
	if err := validFlag(d, "gone"); err != nil {
		return err
	}
	switch coll {
	case "charts":
		return validChart(d)
	case "validations":
		return validList(d)
	case "names":
		if !ValidName(str(d["name"])) {
			return fmt.Errorf("tên vùng dài 1–%d ký tự, bắt đầu bằng chữ hoặc _, không có dấu cách và không giống địa chỉ ô", maxNameRunes)
		}
		return nil
	case "protections":
		return validMembers(d["members"])
	case "pivots":
		return validPivot(d)
	}
	return validCondFmt(d)
}

// ValidName is the named-range rule: a formula identifier that is not an address or TRUE/FALSE.
func ValidName(name string) bool {
	if n := utf8.RuneCountInString(name); n < 1 || n > maxNameRunes {
		return false
	}
	switch strings.ToUpper(name) {
	case "TRUE", "FALSE":
		return false
	}
	toks, err := lex("="+name, false)
	return err == nil && len(toks) == 2 && toks[0].kind == tIdent && toks[0].text == name
}

func validMembers(raw json.RawMessage) error {
	var ids []json.Number
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if raw == nil || dec.Decode(&ids) != nil || ids == nil || len(ids) > maxMembers {
		return fmt.Errorf("danh sách người được sửa cần tối đa %d mã thành viên", maxMembers)
	}
	for _, n := range ids {
		if id, err := n.Int64(); err != nil || id < 1 {
			return errors.New("mã thành viên phải là số nguyên dương")
		}
	}
	return nil
}

func validPivot(d map[string]json.RawMessage) error {
	if !validRef(str(d["at"]), false) {
		return errors.New("ô đặt bảng tổng hợp không hợp lệ")
	}
	for _, f := range []string{"rows", "cols"} {
		var ids []string
		if json.Unmarshal(d[f], &ids) != nil || ids == nil || len(ids) > maxPivotFields {
			return fmt.Errorf("%s cần tối đa %d cột", f, maxPivotFields)
		}
		for _, id := range ids {
			if !live.ValidID(id) {
				return errors.New("mã cột không hợp lệ")
			}
		}
	}
	var vals []json.RawMessage
	if json.Unmarshal(d["vals"], &vals) != nil || len(vals) < 1 || len(vals) > maxPivotVals {
		return fmt.Errorf("cần 1–%d giá trị tổng hợp", maxPivotVals)
	}
	for _, raw := range vals {
		v, ok := object(raw, pivotVal)
		if !ok || !live.ValidID(str(v["c"])) || !pivotFns[str(v["fn"])] {
			return errors.New("giá trị tổng hợp cần cột và phép sum, count, avg, min hoặc max")
		}
	}
	if raw, ok := d["title"]; ok {
		var s string
		if json.Unmarshal(raw, &s) != nil || utf8.RuneCountInString(s) > maxChartTitle {
			return fmt.Errorf("tiêu đề tối đa %d ký tự", maxChartTitle)
		}
	}
	return nil
}

func validRef(s string, rangeOK bool) bool {
	toks, err := lex("="+s, true)
	if err != nil || len(toks) != 2 || toks[0].kind != tRef || toks[0].start != 1 || toks[1].kind != tEOF {
		return false
	}
	r := toks[0].ref
	return !r.hasTab && r.a.hasR && r.a.hasC && (rangeOK || !r.isRange)
}

func validChart(d map[string]json.RawMessage) error {
	if !chartTypes[str(d["type"])] {
		return errors.New("biểu đồ chỉ nhận bar, line, pie")
	}
	if !validRef(str(d["at"]), false) {
		return errors.New("ô neo biểu đồ không hợp lệ")
	}
	for f, hi := range map[string]float64{"w": maxChartW, "h": maxChartH} {
		var n float64
		if json.Unmarshal(d[f], &n) != nil || n < minChartSize || n > hi {
			return fmt.Errorf("%s phải từ %d đến %g", f, minChartSize, hi)
		}
	}
	if raw, ok := d["title"]; ok {
		var s string
		if json.Unmarshal(raw, &s) != nil || utf8.RuneCountInString(s) > maxChartTitle {
			return fmt.Errorf("tiêu đề biểu đồ tối đa %d ký tự", maxChartTitle)
		}
	}
	return nil
}

func validList(d map[string]json.RawMessage) error {
	var list []string
	if json.Unmarshal(d["list"], &list) != nil || len(list) < 1 || len(list) > maxListItems {
		return fmt.Errorf("danh sách cần 1–%d mục", maxListItems)
	}
	for _, s := range list {
		if n := utf8.RuneCountInString(s); n < 1 || n > maxListRunes {
			return fmt.Errorf("mỗi mục dài 1–%d ký tự", maxListRunes)
		}
	}
	return nil
}

func validCondFmt(d map[string]json.RawMessage) error {
	rule := str(d["rule"])
	if !cfRules[rule] {
		return errors.New("quy tắc chỉ nhận gt, lt, between, eq, text, scale")
	}
	if !cfPalette[str(d["style"])] {
		return errors.New("kiểu tô màu không có trong bảng màu")
	}
	_, hasA := d["a"]
	_, hasB := d["b"]
	numA, numB := finite(d["a"]), finite(d["b"])
	textA := utf8.RuneCountInString(str(d["a"]))
	ok := false
	switch rule {
	case "gt", "lt":
		ok = numA && !hasB
	case "between":
		ok = numA && numB
	case "eq":
		ok = (numA || textA >= 1 && textA <= maxListRunes) && !hasB
	case "text":
		ok = textA >= 1 && textA <= maxListRunes && !hasB
	case "scale":
		ok = !hasA && !hasB
	}
	if !ok {
		return fmt.Errorf("giá trị của quy tắc %s không hợp lệ", rule)
	}
	return nil
}

func finite(raw json.RawMessage) bool {
	var n float64
	return raw != nil && json.Unmarshal(raw, &n) == nil && !math.IsInf(n, 0) && !math.IsNaN(n)
}

func checkObjectCaps(read func(coll string) ([]live.Record, error), ops []live.Op) error {
	touched := map[string]bool{}
	for _, o := range ops {
		if _, ok := objectCaps[o.Coll]; ok {
			touched[o.Coll] = true
		}
	}
	for coll := range touched {
		recs, err := read(coll)
		if err != nil {
			return err
		}
		n := 0
		for _, r := range recs {
			if !r.Deleted && !decode(r).gone {
				n++
			}
		}
		if n > objectCaps[coll] {
			return fmt.Errorf("%w: tối đa %d %s", live.ErrLimit, objectCaps[coll], objectNames[coll])
		}
	}
	return nil
}

var objectNames = map[string]string{"charts": "biểu đồ", "validations": "danh sách thả xuống", "condfmts": "quy tắc tô màu",
	"names": "vùng được đặt tên", "protections": "vùng được bảo vệ", "pivots": "bảng tổng hợp"}

func objectRefs(d map[string]json.RawMessage, refs map[string]bool) {
	for _, f := range []string{"range", "at"} {
		if s := str(d[f]); s != "" {
			addRefs(js(map[string]string{"in": "=" + s}), refs)
		}
	}
}
