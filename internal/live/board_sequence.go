package live

import (
	"encoding/json"
	"errors"
	"fmt"
	"unicode/utf8"
)

const maxSequenceItems = 50

func validSequence(typ string, d map[string]json.RawMessage) error {
	for _, f := range []string{"text", "label", "kind"} {
		if err := optString(d, f); err != nil {
			return err
		}
	}
	if typ == "lifeline" {
		return optList(d, "activations", func(raw json.RawMessage) bool {
			var p []json.RawMessage
			return json.Unmarshal(raw, &p) == nil && len(p) == 2 && isNumber(p[0]) && isNumber(p[1])
		})
	}
	if err := optList(d, "dividers", isNumber); err != nil {
		return err
	}
	return optList(d, "guards", func(raw json.RawMessage) bool {
		var s string
		return json.Unmarshal(raw, &s) == nil && utf8.RuneCountInString(s) <= maxBoardString
	})
}

func optList(d map[string]json.RawMessage, f string, ok func(json.RawMessage) bool) error {
	raw, has := d[f]
	if !has {
		return nil
	}
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil || items == nil || len(items) > maxSequenceItems {
		return fmt.Errorf("%s phải là danh sách, tối đa %d mục", f, maxSequenceItems)
	}
	for _, it := range items {
		if !ok(it) {
			return errors.New(f + " chứa mục không hợp lệ")
		}
	}
	return nil
}

func guardTexts(el map[string]json.RawMessage) []string {
	var guards []json.RawMessage
	if json.Unmarshal(el["guards"], &guards) != nil {
		return nil
	}
	out := make([]string, 0, len(guards))
	for _, g := range guards {
		out = append(out, Scalar(g))
	}
	return out
}
