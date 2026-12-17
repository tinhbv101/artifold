package live

import (
	"encoding/json"
	"errors"
	"fmt"
)

const (
	maxRecordRows     = 200
	maxRecordSections = 20
	maxLanes          = 20
)

var rowKeys = []string{"pk", "fk", "pkfk"}

func validRecord(d map[string]json.RawMessage) error {
	for _, f := range []string{"title", "stereotype"} {
		if err := optString(d, f); err != nil {
			return err
		}
	}
	raw, ok := d["sections"]
	if !ok {
		return nil
	}
	var sections [][]map[string]json.RawMessage
	if json.Unmarshal(raw, &sections) != nil || sections == nil || len(sections) > maxRecordSections {
		return fmt.Errorf("sections phải là danh sách các nhóm hàng {text, key}, tối đa %d nhóm", maxRecordSections)
	}
	n := 0
	for _, rows := range sections {
		n += len(rows)
		for _, row := range rows {
			if row == nil || optString(row, "text") != nil {
				return fmt.Errorf("mỗi hàng phải là {text} với text là chữ, tối đa %d ký tự", maxBoardString)
			}
			if k, has := row["key"]; has && !oneOf(k, rowKeys) {
				return errors.New("key của hàng chỉ nhận pk, fk hoặc pkfk")
			}
		}
	}
	if n > maxRecordRows {
		return fmt.Errorf("bảng tối đa %d hàng", maxRecordRows)
	}
	return nil
}

func validLanes(d map[string]json.RawMessage) error {
	if err := optString(d, "title"); err != nil {
		return err
	}
	if o, has := d["orientation"]; has && !oneOf(o, []string{"horizontal", "vertical"}) {
		return errors.New("orientation chỉ nhận horizontal hoặc vertical")
	}
	raw, ok := d["lanes"]
	if !ok {
		return nil
	}
	var lanes []map[string]json.RawMessage
	if json.Unmarshal(raw, &lanes) != nil || lanes == nil || len(lanes) > maxLanes {
		return fmt.Errorf("lanes phải là danh sách {title, size}, tối đa %d làn", maxLanes)
	}
	for _, l := range lanes {
		if l == nil || optString(l, "title") != nil {
			return fmt.Errorf("mỗi làn phải là {title, size} với title là chữ, tối đa %d ký tự", maxBoardString)
		}
		if s, has := l["size"]; has && !isNumber(s) {
			return errors.New("size của làn phải là số")
		}
	}
	return nil
}

func recordTexts(el map[string]json.RawMessage) []string {
	var typ string
	_ = json.Unmarshal(el["type"], &typ)
	if typ != "record" && typ != "lanes" {
		return nil
	}
	out := []string{Scalar(el["title"])}
	var sections [][]map[string]json.RawMessage
	if typ == "record" && json.Unmarshal(el["sections"], &sections) == nil {
		for _, rows := range sections {
			for _, row := range rows {
				out = append(out, Scalar(row["text"]))
			}
		}
	}
	var lanes []map[string]json.RawMessage
	if typ == "lanes" && json.Unmarshal(el["lanes"], &lanes) == nil {
		for _, l := range lanes {
			out = append(out, Scalar(l["title"]))
		}
	}
	return out
}
