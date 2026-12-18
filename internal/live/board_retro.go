package live

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strconv"
	"time"
)

const (
	MaxRetroVotes   = 20
	maxRetroTimerMs = 24 * 60 * 60 * 1000
	maxVoteItems    = 200
	retroID         = "board"
)

var retroFlags = []string{"open", "revealed", "hide", "run"}

func validRetro(id string, d map[string]json.RawMessage) error {
	if id != retroID {
		return errors.New(`nhóm retro chỉ có bản ghi "board"`)
	}
	for k, v := range d {
		switch k {
		case "round":
			var s string
			if json.Unmarshal(v, &s) != nil || !ValidID(s) {
				return errors.New("mã vòng bỏ phiếu không hợp lệ")
			}
		case "votes":
			if n, ok := wholeNumber(v); !ok || n < 1 || n > MaxRetroVotes {
				return fmt.Errorf("số phiếu mỗi người từ 1 đến %d", MaxRetroVotes)
			}
		case "dur", "left":
			if n, ok := wholeNumber(v); !ok || n < 0 || n > maxRetroTimerMs {
				return errors.New("thời gian đếm ngược không hợp lệ")
			}
		case "ends":
			if n, ok := wholeNumber(v); !ok || n < 0 {
				return errors.New("thời điểm hết giờ không hợp lệ")
			}
		case "open", "revealed", "hide", "run":
		default:
			return fmt.Errorf("trường %s không được hỗ trợ", k)
		}
	}
	return oneFlags(d, retroFlags...)
}

type voteRecord struct {
	Round string         `json:"round"`
	Items map[string]int `json:"items"`
	UID   int64          `json:"uid"`
}

func validVotes(d map[string]json.RawMessage) error {
	for k := range d {
		if k != "round" && k != "items" && k != "uid" {
			return fmt.Errorf("trường %s không được hỗ trợ", k)
		}
	}
	var round string
	if json.Unmarshal(d["round"], &round) != nil || !ValidID(round) {
		return errors.New("phiếu thiếu vòng bỏ phiếu")
	}
	if uid, ok := wholeNumber(d["uid"]); !ok || uid < 0 {
		return errors.New("phiếu thiếu người bỏ")
	}
	var items map[string]json.RawMessage
	if json.Unmarshal(d["items"], &items) != nil || items == nil || len(items) > maxVoteItems {
		return fmt.Errorf("items là danh sách mã phần tử và số phiếu, tối đa %d mục", maxVoteItems)
	}
	for id, v := range items {
		if n, ok := wholeNumber(v); !ValidID(id) || !ok || n < 1 || n > MaxRetroVotes {
			return errors.New("phiếu bầu không hợp lệ")
		}
	}
	return nil
}

func validHidden(d map[string]json.RawMessage) error {
	raw, ok := d["hidden"]
	if !ok {
		return nil
	}
	if n, ok := wholeNumber(raw); !ok || n < 0 {
		return errors.New("hidden phải là mã người viết")
	}
	return nil
}

func wholeNumber(raw json.RawMessage) (int64, bool) {
	n, err := strconv.ParseInt(string(bytes.TrimSpace(raw)), 10, 64)
	return n, err == nil
}

func retroStamp(a Author, op Op, old, merged map[string]json.RawMessage, now time.Time) (map[string]json.RawMessage, error) {
	switch op.Coll {
	case "votes":
		if !a.System() && (a.Guest || op.ID != "u"+strconv.FormatInt(a.ID, 10)) {
			return nil, errors.New("chỉ bỏ phiếu được cho chính mình")
		}
		if merged == nil {
			return nil, nil
		}
		out := maps.Clone(merged)
		out["uid"] = json.RawMessage(strconv.FormatInt(a.ID, 10))
		return out, nil
	case "retro":
		if merged == nil {
			return nil, nil
		}
		return stampTimer(old, merged, now), nil
	case "elements":
		return stampHidden(a, old, merged)
	}
	return merged, nil
}

func stampTimer(old, merged map[string]json.RawMessage, now time.Time) map[string]json.RawMessage {
	out := maps.Clone(merged)
	if _, run := merged["run"]; !run {
		delete(out, "ends")
		return out
	}
	_, wasRunning := old["run"]
	if wasRunning && sameJSON(old["left"], merged["left"]) && old["ends"] != nil {
		out["ends"] = old["ends"]
		return out
	}
	left, _ := wholeNumber(merged["left"])
	out["ends"] = json.RawMessage(strconv.FormatInt(now.UnixMilli()+left, 10))
	return out
}

func stampHidden(a Author, old, merged map[string]json.RawMessage) (map[string]json.RawMessage, error) {
	if merged == nil {
		return nil, nil
	}
	if _, ok := merged["hidden"]; !ok {
		return merged, nil
	}
	out := maps.Clone(merged)
	if old == nil {
		out["hidden"] = json.RawMessage(strconv.FormatInt(a.ID, 10))
		return out, nil
	}
	if prev, had := old["hidden"]; had {
		out["hidden"] = prev
	} else {
		delete(out, "hidden")
	}
	return out, nil
}

func checkVotes(read func(coll string) ([]Record, error), ops []Op) error {
	touched := false
	for _, o := range ops {
		touched = touched || (o.Coll == "votes" && o.Op != "delete")
	}
	if !touched {
		return nil
	}
	retros, err := read("retro")
	if err != nil {
		return err
	}
	var st struct {
		Round string `json:"round"`
		Votes int    `json:"votes"`
		Open  int    `json:"open"`
	}
	for _, r := range retros {
		if r.ID == retroID {
			_ = json.Unmarshal(r.Data, &st)
		}
	}
	votes, err := read("votes")
	if err != nil {
		return err
	}
	byID := map[string]voteRecord{}
	for _, r := range votes {
		var v voteRecord
		_ = json.Unmarshal(r.Data, &v)
		byID[r.ID] = v
	}
	for _, o := range ops {
		v, ok := byID[o.ID]
		if o.Coll != "votes" || o.Op == "delete" || !ok {
			continue
		}
		refuse := func(reason string) error { return &RefusedError{IDs: []string{o.ID}, Reason: reason} }
		if st.Open != 1 || v.Round != st.Round {
			return refuse("không có vòng bỏ phiếu nào đang mở")
		}
		total := 0
		for _, n := range v.Items {
			total += n
		}
		if total > st.Votes {
			return refuse(fmt.Sprintf("mỗi người có %d phiếu", st.Votes))
		}
	}
	return nil
}

func boardChecks(read func(coll string) ([]Record, error), ops []Op) error {
	if err := boardCheck(read, ops); err != nil {
		return err
	}
	return checkVotes(read, ops)
}

func hiddenElement(r Record) bool {
	if r.Deleted || r.Coll != "elements" || !bytes.Contains(r.Data, []byte(`"hidden"`)) {
		return false
	}
	var el map[string]json.RawMessage
	if json.Unmarshal(r.Data, &el) != nil {
		return false
	}
	_, ok := el["hidden"]
	return ok
}
