package api

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"teampages/internal/apikey"
	"teampages/internal/auth"
	"teampages/internal/live"
	"teampages/internal/live/doc"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
	"teampages/internal/ratelimit"
	"teampages/internal/templates"
)

const (
	clipBodyLimit    = 512 << 10
	maxClipBlocks    = 1000
	clipsPerMinute   = 30
	maxClipTargets   = 20
	maxClipTitle     = 200
	maxClipImageSide = 10000
	boardImageWidth  = 960
	boardImageGap    = 40
	clipDefaultTitle = "Trang đã lưu"
)

var clipBlockTypes = []string{"paragraph", "heading", "bullet", "number", "check", "quote", "code", "table", "divider"}

type clipIn struct {
	Target   string `json:"target"`
	Title    string `json:"title"`
	URL      string `json:"url"`
	Markdown string `json:"markdown"`
	Image    string `json:"image"`
}

func (a api) clipRoutes(mux *http.ServeMux) {
	limiter := ratelimit.New(clipsPerMinute, time.Minute, time.Now)
	keyed := func(limit int64, h handler) http.Handler { return a.apiKey(limitBody(limit, a.run(h))) }
	mux.Handle("GET /api/v1/clips/whoami", keyed(jsonBodyLimit, a.clipWhoami))
	mux.Handle("GET /api/v1/clips/targets", keyed(jsonBodyLimit, a.clipTargets))
	mux.Handle("POST /api/v1/clips", keyed(clipBodyLimit, func(r *http.Request, u auth.User) (int, any, error) {
		if !limiter.Allow(strconv.FormatInt(u.ID, 10)) {
			return http.StatusTooManyRequests, map[string]string{"error": "Lưu quá nhanh, hãy thử lại sau một phút"}, nil
		}
		return a.createClip(r, u)
	}))
}

func (a api) apiKey(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := r.Header.Get("Authorization")
		if len(h) < 7 || !strings.EqualFold(h[:7], "bearer ") {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		u, err := a.d.Keys.VerifyScope(r.Context(), strings.TrimSpace(h[7:]), apikey.ScopeClips)
		if errors.Is(err, apikey.ErrInvalidKey) {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		if err != nil {
			log.Printf("api key lookup: %v", err)
			writeError(w, http.StatusInternalServerError, "internal error")
			return
		}
		next.ServeHTTP(w, r.WithContext(auth.WithUser(r.Context(), u, "")))
	})
}

func (a api) clipWhoami(_ *http.Request, u auth.User) (int, any, error) {
	return http.StatusOK, map[string]string{"email": u.Email, "name": u.Name}, nil
}

func (a api) clipTargets(r *http.Request, u auth.User) (int, any, error) {
	list, err := a.d.Pages.List(r.Context(), u, pages.ListFilter{Tab: pages.TabAll, Query: strings.TrimSpace(r.URL.Query().Get("q"))})
	if err != nil {
		return 0, nil, err
	}
	out := []map[string]string{}
	for _, p := range list {
		if len(out) == maxClipTargets {
			break
		}
		if p.MyRole >= pages.RoleEdit && (p.LiveKind == doc.Kind.Name || p.LiveKind == live.Board.Name) {
			out = append(out, map[string]string{"id": p.ID, "title": p.Title, "kind": p.LiveKind})
		}
	}
	return http.StatusOK, map[string]any{"targets": out}, nil
}

func invalid(msg string) error { return fmt.Errorf("%w: %s", pages.ErrInvalid, msg) }

func (a api) createClip(r *http.Request, u auth.User) (int, any, error) {
	var in clipIn
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	title := clipTitle(in.Title)
	img, size, err := clipImage(in.Image)
	if err != nil {
		return 0, nil, err
	}
	blocks := slices.DeleteFunc(doc.FromMarkdown(in.Markdown), func(b doc.Block) bool { return !slices.Contains(clipBlockTypes, b.Type) })
	if len(blocks) == 0 && img == "" {
		return 0, nil, invalid("không có nội dung để lưu")
	}
	if len(blocks) > maxClipBlocks {
		return 0, nil, invalid(fmt.Sprintf("tối đa %d khối mỗi lần lưu", maxClipBlocks))
	}
	kind := doc.Kind.Name
	id := in.Target
	if id == "" {
		p, err := a.d.Pages.Create(r.Context(), u, title, templates.Shell(doc.Kind.Name, title, nil))
		if err != nil {
			return 0, nil, err
		}
		id = p.ID
	} else {
		p, err := a.d.Pages.Get(r.Context(), u, id)
		if err != nil {
			return 0, nil, err
		}
		kind = p.LiveKind
	}
	switch kind {
	case doc.Kind.Name:
		if img != "" {
			blocks = append(blocks, doc.Block{Type: "image", Src: img, Alt: title})
		}
		err = a.appendClipBlocks(r, u, id, slices.Insert(blocks, 0, sourceBlock(title, in.URL)), in.Target == "")
	case live.Board.Name:
		if img == "" || len(blocks) > 0 {
			return 0, nil, invalid("bảng trắng chỉ nhận ảnh chụp màn hình")
		}
		err = a.addBoardImage(r, u, id, img, size)
	default:
		return 0, nil, invalid("chỉ lưu được vào tài liệu hoặc bảng trắng")
	}
	if err != nil {
		if in.Target == "" {
			if derr := a.d.Pages.Delete(r.Context(), u, id); derr != nil {
				log.Printf("api clip: trash unfinished page: %v", derr)
			}
		}
		return 0, nil, liveClipErr(err)
	}
	return http.StatusCreated, map[string]string{"id": id, "kind": kind, "url": a.d.Cfg.AppOrigin + "/a/" + id}, nil
}

func clipTitle(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > maxClipTitle {
		s = string([]rune(s)[:maxClipTitle])
	}
	return cmp.Or(s, clipDefaultTitle)
}

func clipImage(src string) (string, image.Point, error) {
	if src == "" {
		return "", image.Point{}, nil
	}
	data, ok := strings.CutPrefix(src, "data:image/png;base64,")
	if !ok {
		data, ok = strings.CutPrefix(src, "data:image/jpeg;base64,")
	}
	if !ok || !live.ValidImageSrc(src) {
		return "", image.Point{}, invalid("ảnh chỉ nhận PNG hoặc JPEG dạng data:, tối đa 200 KB")
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return "", image.Point{}, invalid("ảnh không đọc được")
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxClipImageSide || cfg.Height > maxClipImageSide {
		return "", image.Point{}, invalid("ảnh không đọc được")
	}
	return src, image.Pt(cfg.Width, cfg.Height), nil
}

func sourceBlock(title, url string) doc.Block {
	if !strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "http://") || len(url) > 2000 {
		return doc.Block{Type: "paragraph", Runs: []doc.Run{{T: "Nguồn: " + title}}}
	}
	return doc.Block{Type: "paragraph", Runs: []doc.Run{{T: "Nguồn: "}, {T: title, A: url}}}
}

func (a api) appendClipBlocks(r *http.Request, u auth.User, id string, blocks []doc.Block, fresh bool) error {
	_, err := a.d.Live.Update(r.Context(), u.ID, id, doc.Kind.Name, doc.MaxRecords, func(_ int64, recs []live.Record) ([]live.Op, error) {
		var ops []live.Op
		existing := doc.Load(recs).Blocks()
		last := ""
		if fresh {
			for _, b := range existing {
				ops = append(ops, live.Op{Op: "delete", Coll: "blocks", ID: b.ID})
			}
		} else if len(existing) > 0 {
			last = existing[len(existing)-1].At
		}
		keys, err := sheet.NKeysBetween(last, "", len(blocks))
		if err != nil {
			return nil, err
		}
		prefix, err := randomID()
		if err != nil {
			return nil, err
		}
		for i, b := range blocks {
			b.At = keys[i]
			data, err := doc.Marshal(b)
			if err != nil {
				return nil, err
			}
			ops = append(ops, live.Op{Op: "set", Coll: "blocks", ID: fmt.Sprintf("c%s:%d", prefix, i+1), Data: data})
		}
		return ops, nil
	})
	return err
}

func (a api) addBoardImage(r *http.Request, u auth.User, id, src string, size image.Point) error {
	elemID, err := randomID()
	if err != nil {
		return err
	}
	elemID = "clip" + elemID
	w := min(size.X, boardImageWidth)
	h := size.Y * w / size.X
	_, err = a.d.Live.Update(r.Context(), u.ID, id, live.Board.Name, 2, func(_ int64, recs []live.Record) ([]live.Op, error) {
		bottom, hasMeta, order := -boardImageGap, false, []string{}
		for _, rec := range recs {
			switch rec.Coll {
			case "elements":
				var el struct{ Y, H float64 }
				if json.Unmarshal(rec.Data, &el) == nil {
					bottom = max(bottom, int(el.Y+el.H))
				}
			case "meta":
				var m struct{ Order []string }
				if rec.ID == "board" && json.Unmarshal(rec.Data, &m) == nil {
					hasMeta, order = true, m.Order
				}
			}
		}
		data, err := json.Marshal(map[string]any{"type": "image", "x": 0, "y": bottom + boardImageGap, "w": w, "h": h, "src": src})
		if err != nil {
			return nil, err
		}
		orderJSON, err := json.Marshal(append(slices.Clone(order), elemID))
		if err != nil {
			return nil, err
		}
		meta := live.Op{Op: "set", Coll: "meta", ID: "board", Data: json.RawMessage(`{"v":1,"order":` + string(orderJSON) + `}`)}
		if hasMeta {
			meta = live.Op{Op: "patch", Coll: "meta", ID: "board", Fields: map[string]json.RawMessage{"order": orderJSON}}
		}
		return []live.Op{{Op: "set", Coll: "elements", ID: elemID, Data: data}, meta}, nil
	})
	return err
}

func randomID() (string, error) {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func liveClipErr(err error) error {
	var refused *live.RefusedError
	var notLive *live.NotLiveError
	switch {
	case errors.As(err, &refused):
		return invalid(refused.Reason)
	case errors.As(err, &notLive):
		return invalid("chỉ lưu được vào tài liệu hoặc bảng trắng")
	case errors.Is(err, live.ErrLimit), errors.Is(err, live.ErrRate):
		return invalid(err.Error())
	}
	return err
}
