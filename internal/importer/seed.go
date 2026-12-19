package importer

import (
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strings"

	"teampages/internal/live"
	"teampages/internal/live/doc"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
)

func resolveRuns(runs []doc.Run, look func(string) (string, bool)) ([]doc.Run, bool) {
	pending, changed := false, false
	out := slices.Clone(runs)
	for i, r := range out {
		if !strings.HasPrefix(r.A, refPrefix) {
			continue
		}
		p, err := url.PathUnescape(strings.TrimPrefix(r.A, refPrefix))
		u, wait := "", false
		if err == nil {
			u, wait = look(p)
		}
		switch {
		case u != "":
			out[i].A, changed = u, true
		case wait:
			pending = true
		default:
			out[i].A, changed = "", true
		}
	}
	if changed {
		out = doc.Normalize(out)
	}
	return out, pending
}

func resolveLinks(blocks []doc.Block, look func(string) (string, bool)) ([]doc.Block, bool) {
	out := slices.Clone(blocks)
	pending := false
	for i := range out {
		var p bool
		out[i].Runs, p = resolveRuns(out[i].Runs, look)
		pending = pending || p
		if out[i].Rows == nil {
			continue
		}
		rows := make([][][]doc.Run, len(out[i].Rows))
		for j, row := range out[i].Rows {
			rows[j] = make([][]doc.Run, len(row))
			for k, cell := range row {
				rows[j][k], p = resolveRuns(cell, look)
				if rows[j][k] == nil {
					rows[j][k] = []doc.Run{}
				}
				pending = pending || p
			}
		}
		out[i].Rows = rows
	}
	return out, pending
}

func validBlock(b doc.Block) error {
	at, err := sheet.KeyBetween("", "")
	if err != nil {
		return err
	}
	b.At = at
	data, err := doc.Marshal(b)
	if err != nil {
		return err
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil {
		return err
	}
	return doc.Validate("blocks", "b1", m)
}

func blockBytes(b doc.Block) int {
	data, err := doc.Marshal(b)
	if err != nil {
		return math.MaxInt
	}
	return len(data) + 64
}

func fitRecord(name string, b doc.Block) (doc.Block, *Skipped) {
	limit := cmp.Or(doc.Kind.MaxRecordBytes, live.MaxRecordBytes)
	if blockBytes(b) <= limit {
		return b, nil
	}
	if b.Type != "table" {
		return doc.Block{}, &Skipped{name, "bỏ một khối " + b.Type + " quá lớn"}
	}
	for len(b.Rows) > 1 && blockBytes(b) > limit {
		b.Rows = b.Rows[:len(b.Rows)*3/4]
	}
	if blockBytes(b) > limit {
		return doc.Block{}, &Skipped{name, "bỏ một bảng quá lớn"}
	}
	return b, &Skipped{name, fmt.Sprintf("bảng quá lớn nên chỉ giữ %d hàng đầu", len(b.Rows))}
}

func docSeed(name string, blocks []doc.Block, max int) ([]byte, []Skipped, error) {
	var skipped []Skipped
	kept := blocks[:0:0]
	for _, b := range blocks {
		b, note := fitRecord(name, b)
		if note != nil {
			skipped = append(skipped, *note)
		}
		if b.Type == "" {
			continue
		}
		if err := validBlock(b); err != nil {
			skipped = append(skipped, Skipped{name, "bỏ một khối " + b.Type + ": " + err.Error()})
			continue
		}
		kept = append(kept, b)
	}
	for {
		seed, err := json.Marshal(map[string]string{"markdown": doc.ToMarkdown(kept)})
		if err != nil || len(seed) <= max {
			return seed, skipped, err
		}
		big := -1
		for i, b := range kept {
			if b.Type == "image" && (big < 0 || len(b.Src) > len(kept[big].Src)) {
				big = i
			}
		}
		if big < 0 {
			return nil, skipped, fmt.Errorf("%w: tài liệu quá lớn sau khi chuyển đổi", pages.ErrInvalid)
		}
		skipped = append(skipped, Skipped{cmp.Or(kept[big].Alt, name), "ảnh bị bỏ vì tài liệu vượt dung lượng một trang"})
		kept = slices.Delete(kept, big, big+1)
	}
}

func checkSeed(k live.Kind, seed []byte) ([]live.Op, error) {
	ops, err := k.ParseSeed(seed)
	if err != nil {
		return nil, err
	}
	if len(ops) > k.MaxRecords {
		return nil, fmt.Errorf("%w: quá %d phần tử", pages.ErrInvalid, k.MaxRecords)
	}
	total, recMax := 0, cmp.Or(k.MaxRecordBytes, live.MaxRecordBytes)
	for _, op := range ops {
		total += len(op.Data)
		if len(op.Data) > recMax {
			return nil, fmt.Errorf("%w: một phần tử vượt %d KB", pages.ErrInvalid, recMax>>10)
		}
		var m map[string]json.RawMessage
		if err := json.Unmarshal(op.Data, &m); err != nil {
			return nil, err
		}
		if err := k.Validate(op.Coll, op.ID, m); err != nil {
			return nil, fmt.Errorf("%w: %v", pages.ErrInvalid, err)
		}
	}
	if total > k.MaxBytes {
		return nil, fmt.Errorf("%w: nội dung vượt %d MB", pages.ErrInvalid, k.MaxBytes>>20)
	}
	return ops, nil
}

func hasTab(ops []live.Op, name string) bool {
	return slices.ContainsFunc(ops, func(op live.Op) bool {
		var tab struct{ Name string }
		return op.Coll == "tabs" && json.Unmarshal(op.Data, &tab) == nil && tab.Name == name
	})
}
