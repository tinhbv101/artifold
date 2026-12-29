package live

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"math"
	"os"
	"regexp"
	"slices"
	"strings"

	"teampages/internal/pages"
)

const (
	maxStrokeNumbers = 8000
	maxImageSrc      = 200 << 10
)

// Board is the whiteboard kind.
var Board = Kind{Name: "board", Marker: "_rt/whiteboard@1.js", SeedFile: "board.json", Label: "Bảng trắng",
	Colls:    []string{"meta", "elements", "comments", "retro", "votes"},
	Validate: BoardValidator, Limits: Limits{MaxRecords: MaxRecords, MaxBytes: MaxPageBytes}, ParseSeed: parseSeed, Text: BoardText,
	Stamp: boardStamp, Check: boardChecks, Private: []string{"comments", "votes", "retro"}, Withheld: hiddenElement, Copy: boardCopy}

// ErrRate refuses writes above the per-user batch rate.
var ErrRate = errors.New("thao tác quá nhanh, hãy thử lại")

// The [;,] after the subtype stops prefixes like image/pngx from passing.
var imageSrcRe = regexp.MustCompile(`^data:image/(svg\+xml|png|jpeg|webp)[;,]`)

// placed types are drawn at x,y; arrows hang off other elements instead.
var placed = map[string]bool{"shape": true, "container": true, "text": true, "stroke": true, "line": true, "table": true, "image": true, "lifeline": true, "frame": true, "record": true, "lanes": true, "embed": true}

// BoardValidator checks the board fields the runtime relies on; unknown types and fields pass.
func BoardValidator(coll, id string, d map[string]json.RawMessage) error {
	switch coll {
	case "meta":
		return validMeta(id, d)
	case "elements":
		return validElement(d)
	case "comments":
		return validBoardComment(id, d)
	case "retro":
		return validRetro(id, d)
	case "votes":
		return validVotes(d)
	}
	return nil
}

func validMeta(id string, d map[string]json.RawMessage) error {
	if id != "board" {
		return errors.New(`nhóm meta chỉ có bản ghi "board"`)
	}
	for _, field := range []string{"order", "present"} {
		if err := validIDList(field, d[field]); err != nil {
			return err
		}
	}
	return nil
}

func validIDList(field string, raw json.RawMessage) error {
	if raw == nil {
		return nil
	}
	var ids []any
	if json.Unmarshal(raw, &ids) != nil || ids == nil {
		return errors.New(field + " phải là danh sách mã phần tử")
	}
	for _, x := range ids {
		s, ok := x.(string)
		if !ok || !idRe.MatchString(s) || strings.Trim(s, ".") == "" {
			return errors.New(field + " chứa mã phần tử không hợp lệ")
		}
	}
	return nil
}

func validElement(d map[string]json.RawMessage) error {
	var typ string
	if json.Unmarshal(d["type"], &typ) != nil || typ == "" {
		return errors.New("phần tử thiếu type")
	}
	if err := validStyle(d); err != nil {
		return err
	}
	if err := validHidden(d); err != nil {
		return err
	}
	if err := validLink(d); err != nil {
		return err
	}
	if typ == "arrow" {
		if err := validConnector(d); err != nil {
			return err
		}
	}
	if !placed[typ] {
		return nil
	}
	if !isNumber(d["x"]) || !isNumber(d["y"]) {
		return errors.New("phần tử thiếu toạ độ x, y")
	}
	switch typ {
	case "stroke", "line":
		var pts []any
		if json.Unmarshal(d["points"], &pts) != nil || pts == nil || len(pts)%2 != 0 || len(pts) > maxStrokeNumbers {
			return fmt.Errorf("points phải là số chẵn phần tử, tối đa %d số", maxStrokeNumbers)
		}
		for _, p := range pts {
			if _, ok := p.(float64); !ok {
				return errors.New("points chỉ chứa số")
			}
		}
	case "image":
		var src string
		if json.Unmarshal(d["src"], &src) != nil || len(src) > maxImageSrc || !imageSrcRe.MatchString(src) {
			return errors.New("ảnh chỉ nhận data:image/svg+xml, png, jpeg hoặc webp, tối đa 200 KB")
		}
	case "lifeline", "frame":
		return validSequence(typ, d)
	case "record":
		return validRecord(d)
	case "lanes":
		return validLanes(d)
	case "embed":
		return validEmbed(d)
	}
	return nil
}

var (
	styleNumbers = []string{"rotation", "opacity", "strokeWidth", "labelAt"}
	styleWords   = []string{"lineStyle", "headStart", "headEnd", "route", "msg"}
)

const maxWaypoints = 50

func numberPair(v []any) bool {
	if len(v) != 2 {
		return false
	}
	x, a := v[0].(float64)
	y, b := v[1].(float64)
	return a && b && math.Abs(x) <= maxStyleNumber && math.Abs(y) <= maxStyleNumber
}

var arrowSides = []string{"top", "right", "bottom", "left"}

func validConnector(d map[string]json.RawMessage) error {
	if raw, ok := d["points"]; ok {
		var pts [][]any
		if json.Unmarshal(raw, &pts) != nil || pts == nil || len(pts) > maxWaypoints || slices.ContainsFunc(pts, func(p []any) bool { return !numberPair(p) }) {
			return fmt.Errorf("points của mũi tên là danh sách [x, y], tối đa %d điểm", maxWaypoints)
		}
	}
	for _, f := range []string{"fromAt", "toAt"} {
		raw, ok := d[f]
		if !ok {
			continue
		}
		var v []any
		if json.Unmarshal(raw, &v) != nil || !numberPair(v) {
			return fmt.Errorf("%s phải là hai số [x, y]", f)
		}
	}
	for _, f := range []string{"fromRow", "toRow"} {
		raw, ok := d[f]
		if !ok {
			continue
		}
		var v float64
		if !isNumber(raw) || json.Unmarshal(raw, &v) != nil || v < 0 || v > maxStyleNumber || v != math.Trunc(v) {
			return fmt.Errorf("%s phải là số thứ tự dòng", f)
		}
	}
	for _, f := range []string{"fromSide", "toSide"} {
		if raw, ok := d[f]; ok && !oneOf(raw, arrowSides) {
			return fmt.Errorf("%s chỉ nhận top, right, bottom hoặc left", f)
		}
	}
	return nil
}

const (
	maxStyleNumber = 1e6
	maxStyleWord   = 16
)

func validStyle(d map[string]json.RawMessage) error {
	for _, f := range styleNumbers {
		raw, ok := d[f]
		if !ok {
			continue
		}
		var v float64
		if !isNumber(raw) || json.Unmarshal(raw, &v) != nil || math.Abs(v) > maxStyleNumber {
			return fmt.Errorf("%s phải là số", f)
		}
	}
	for _, f := range styleWords {
		raw, ok := d[f]
		if !ok {
			continue
		}
		var s string
		if json.Unmarshal(raw, &s) != nil || len(s) > maxStyleWord {
			return fmt.Errorf("%s phải là chữ ngắn", f)
		}
	}
	return nil
}

func isNumber(raw json.RawMessage) bool {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return false
	}
	_, ok := v.(float64)
	return ok
}

// SeedIfEmpty loads a never-written store from the version's root seed file as one batch by whoever published
// that version; only the owner's seed sets what the kind keeps for owners.
func (s *Server) SeedIfEmpty(ctx context.Context, k Kind, pageID string, version int) error {
	// One hold of the lock for check and apply, so concurrent opens seed once.
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.seedLocked(ctx, k, pageID, version)
}

func (s *Server) seedLocked(ctx context.Context, k Kind, pageID string, version int) error {
	if k.ParseSeed == nil {
		return nil
	}
	seq, err := s.store.Seq(ctx, pageID)
	sk := seedKey{pageID, version}
	if err != nil || seq > 0 || s.seedFailed[sk] {
		return err
	}
	b, err := os.ReadFile(s.pages.FileOnDisk(pageID, version, k.SeedFile))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if errors.Is(err, os.ErrNotExist) {
		b, err = nil, nil
	}
	var ops []Op
	if err == nil {
		ops, err = k.ParseSeed(b)
	}
	if err == nil && len(ops) > 0 {
		s.seedApplies++
		if err = s.commitSeed(ctx, pageID, version, ops, k); err == nil {
			return nil
		}
		var refused *RefusedError
		if !errors.Is(err, ErrLimit) && !errors.As(err, &refused) {
			return err // transient: retry on the next open
		}
		// A refused seed file falls back to the kind's default content, if it has one.
		if def, derr := k.ParseSeed(nil); b != nil && derr == nil && len(def) > 0 {
			log.Printf("live seed %s: %v; seeding the default", pageID, err)
			if err = s.commitSeed(ctx, pageID, version, def, k); err == nil {
				return nil
			}
		}
	}
	// A missing, broken or refused seed stays that way for this version, so opens stop re-applying it.
	if len(s.seedFailed) > 1000 {
		clear(s.seedFailed)
	}
	s.seedFailed[sk] = true
	return err
}

func parseSeed(b []byte) ([]Op, error) {
	if b == nil {
		return nil, nil
	}
	var file struct {
		Meta     json.RawMessage            `json:"meta"`
		Elements map[string]json.RawMessage `json:"elements"`
	}
	if err := json.Unmarshal(b, &file); err != nil {
		return nil, fmt.Errorf("board.json: %w", err)
	}
	var ops []Op
	if len(file.Meta) > 0 && !isNull(file.Meta) {
		ops = append(ops, Op{Op: "set", Coll: "meta", ID: "board", Data: file.Meta})
	}
	for _, id := range slices.Sorted(maps.Keys(file.Elements)) {
		ops = append(ops, Op{Op: "set", Coll: "elements", ID: id, Data: file.Elements[id]})
	}
	return ops, nil
}

func (s *Server) commitSeed(ctx context.Context, pageID string, version int, ops []Op, k Kind) error {
	by, ops, err := s.seedAs(ctx, k, pageID, version, ops)
	if err != nil {
		return err
	}
	a, err := s.author(ctx, by)
	if err != nil {
		return err
	}
	a.Upkeep = true
	// Record, byte and page limits still apply; only the per-batch op cap is lifted.
	_, err = s.commitAllowed(ctx, pageID, a, ops, k, k.MaxRecords+1)
	return err
}

func (s *Server) seedAs(ctx context.Context, k Kind, pageID string, version int, ops []Op) (int64, []Op, error) {
	by, err := s.pages.VersionAuthor(ctx, pageID, version)
	if err != nil {
		return 0, nil, err
	}
	owner, _, err := s.pages.OwnerVersion(ctx, pageID)
	if err != nil || by == owner || k.OwnerOnly == nil {
		return by, ops, err
	}
	out := make([]Op, 0, len(ops))
	for _, o := range ops {
		if k.OwnerOnly([]Op{o}) == nil {
			out = append(out, o)
			continue
		}
		fields, _ := parseObject(o.Data)
		for f, v := range fields {
			if k.OwnerOnly([]Op{{Op: "patch", Coll: o.Coll, ID: o.ID, Fields: map[string]json.RawMessage{f: v}}}) != nil {
				delete(fields, f)
			}
		}
		if len(fields) == 0 {
			continue
		}
		if o.Data, err = marshal(fields); err != nil {
			return 0, nil, err
		}
		out = append(out, o)
	}
	return by, out, nil
}

// seedCurrent seeds from the current version, never the version a token was signed for.
func (s *Server) seedCurrent(ctx context.Context, k Kind, pageID string) error {
	if k.ParseSeed == nil {
		return nil
	}
	if seq, err := s.store.Seq(ctx, pageID); err != nil || seq > 0 {
		return err
	}
	_, version, err := s.pages.OwnerVersion(ctx, pageID)
	if err != nil {
		return err
	}
	return s.SeedIfEmpty(ctx, k, pageID, version)
}

// livePage authorizes a user on a live page of kind want, seeding it on first touch.
func (s *Server) livePage(ctx context.Context, userID int64, pageID, want string) (pages.Page, Kind, error) {
	p, err := s.pages.Access(ctx, userID, pageID)
	if err != nil {
		return p, Kind{}, err
	}
	k, ok := s.kinds[p.LiveKind]
	if !ok || k.Name != want {
		if !ok {
			return p, Kind{}, &NotLiveError{}
		}
		return p, Kind{}, &NotLiveError{Kind: k.Name}
	}
	if err := s.SeedIfEmpty(ctx, k, pageID, p.CurrentVersion); err != nil {
		log.Printf("live seed %s: %v", pageID, err)
	}
	return p, k, nil
}

// Read returns a board for any member who can view it; online lists editors with an open stream.
func (s *Server) Read(ctx context.Context, userID int64, pageID string) (seq int64, meta json.RawMessage, elements []Record, online []Author, err error) {
	if _, _, err = s.livePage(ctx, userID, pageID, Board.Name); err != nil {
		return 0, nil, nil, nil, err
	}
	seq, recs, err := s.store.Snapshot(ctx, pageID)
	if err != nil {
		return 0, nil, nil, nil, err
	}
	elements = []Record{}
	for _, r := range recs {
		switch {
		case r.Coll == "meta" && r.ID == "board":
			meta = r.Data
		case r.Coll == "elements":
			elements = append(elements, r)
		}
	}
	return seq, meta, elements, s.hub.Editors(pageID), nil
}

// Write applies ops for a user with edit access and broadcasts them like a browser POST.
func (s *Server) Write(ctx context.Context, userID int64, pageID string, ops []Op) (int64, error) {
	p, k, err := s.livePage(ctx, userID, pageID, Board.Name)
	if err != nil {
		return 0, err
	}
	if p.MyRole < pages.RoleEdit {
		return 0, pages.ErrForbidden
	}
	if !s.allow(rateKey{userID, pageID, false}, batchesPerSecond) {
		return 0, ErrRate
	}
	a, err := s.author(ctx, userID)
	if err != nil {
		return 0, err
	}
	if err := s.quota(ctx, pageID, a, ops); err != nil {
		return 0, err
	}
	ctx = apiWrite(ctx)
	s.beforeCommit(ctx, pageID, k, a, ops)
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	res, err := s.commit(ctx, pageID, a, ops, k, MaxOps)
	return res.Seq, err
}
