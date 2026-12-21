package live

import (
	"encoding/json"
	"errors"
	"slices"

	"teampages/internal/pages"
)

// Reactions is the fixed emoji set a comment can be reacted to with, shared with page comments.
var Reactions = pages.Reactions

const maxReactors = 1000

var errReactions = errors.New("cảm xúc không hợp lệ")

// ValidReactions checks a comment's "re" field: emoji of the set mapped to distinct, positive user ids.
func ValidReactions(raw json.RawMessage) error {
	var m map[string][]int64
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return errReactions
	}
	for e, ids := range m {
		if !slices.Contains(Reactions, e) || len(ids) == 0 || len(ids) > maxReactors {
			return errReactions
		}
		for i, id := range ids {
			if id <= 0 || slices.Contains(ids[:i], id) {
				return errReactions
			}
		}
	}
	return nil
}

// stampReactions keeps everyone else's reactions from old and takes only the writer's own from merged.
func stampReactions(uid int64, old, merged json.RawMessage) (json.RawMessage, error) {
	var was, want map[string][]int64
	_ = json.Unmarshal(old, &was)
	if merged != nil && json.Unmarshal(merged, &want) != nil {
		return nil, errReactions
	}
	for e := range want {
		if !slices.Contains(Reactions, e) {
			return nil, errReactions
		}
	}
	out := map[string][]int64{}
	for _, e := range Reactions {
		ids := slices.DeleteFunc(slices.Clone(was[e]), func(id int64) bool { return id == uid })
		if slices.Contains(want[e], uid) {
			ids = append(ids, uid)
		}
		if len(ids) > 0 {
			out[e] = ids
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	return json.Marshal(out)
}
