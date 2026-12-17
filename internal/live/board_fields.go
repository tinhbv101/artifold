package live

import (
	"encoding/json"
	"fmt"
	"slices"
	"unicode/utf8"
)

const maxBoardString = 2000

func optString(d map[string]json.RawMessage, f string) error {
	raw, ok := d[f]
	if !ok {
		return nil
	}
	var s string
	if json.Unmarshal(raw, &s) != nil || utf8.RuneCountInString(s) > maxBoardString {
		return fmt.Errorf("%s phải là chữ, tối đa %d ký tự", f, maxBoardString)
	}
	return nil
}

func oneOf(raw json.RawMessage, words []string) bool {
	var s string
	return json.Unmarshal(raw, &s) == nil && slices.Contains(words, s)
}
