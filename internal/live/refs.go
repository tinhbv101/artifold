package live

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"slices"
	"strings"

	"teampages/internal/content"
	"teampages/internal/pages"
)

const (
	minEmbedSide = 40
	maxEmbedSide = 4000
	maxLinkLen   = 2000
)

// RecordRefs lists the pages a snapshot links to: /a/<id> in any record and the page of embed records.
func RecordRefs(recs []Record) []string {
	var texts []string
	for _, r := range recs {
		if r.Deleted {
			continue
		}
		texts = append(texts, string(r.Data))
		var e struct{ Type, Page string }
		if json.Unmarshal(r.Data, &e) == nil && e.Type == "embed" && pages.ValidPageID(e.Page) {
			texts = append(texts, "/a/"+e.Page)
		}
	}
	return pages.RefIDs(texts...)
}

// onlyShared lists the pages a snapshot names in shared blocks and nowhere else.
func onlyShared(recs []Record) []string {
	var shared, rest []Record
	for _, r := range recs {
		var e struct{ Type, Block string }
		if json.Unmarshal(r.Data, &e) == nil && e.Type == "embed" && e.Block != "" {
			shared = append(shared, r)
		} else {
			rest = append(rest, r)
		}
	}
	open := RecordRefs(rest)
	return slices.DeleteFunc(RecordRefs(shared), func(id string) bool { return slices.Contains(open, id) })
}

func validEmbed(d map[string]json.RawMessage) error {
	var page string
	if json.Unmarshal(d["page"], &page) != nil || !pages.ValidPageID(page) {
		return errors.New("phần tử nhúng thiếu mã trang")
	}
	for _, f := range []string{"w", "h"} {
		var v float64
		if !isNumber(d[f]) || json.Unmarshal(d[f], &v) != nil || v < minEmbedSide || v > maxEmbedSide || math.IsNaN(v) {
			return fmt.Errorf("%s của phần tử nhúng phải từ %d đến %d", f, minEmbedSide, maxEmbedSide)
		}
	}
	return nil
}

func validLink(d map[string]json.RawMessage) error {
	raw, ok := d["link"]
	if !ok {
		return nil
	}
	var s string
	_ = json.Unmarshal(raw, &s)
	l := strings.ToLower(s)
	if s == "" || len(s) > maxLinkLen || strings.ContainsAny(s, " \t\r\n\"<>") || !(strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "http://")) {
		return errors.New("liên kết chỉ nhận http hoặc https")
	}
	return nil
}

// embeds answers GET _live/embeds with the titles of the pages this page links to that are open by public link,
// for viewers without the app bridge (public links and thumbnails). A page named only by shared blocks is left out.
func (s *Server) embeds(w http.ResponseWriter, r *http.Request, rawTok string) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	ct, err := content.Verify(s.key, rawTok, s.now())
	if err != nil || ct.Snapshot > 0 || (!ct.Render && !ct.Public && ct.UserID == 0) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": statusText[http.StatusForbidden]})
		return
	}
	uid := ct.UserID
	if ct.Render {
		uid = ct.RenderFor
	}
	a, status := s.authorizeTitled(r.Context(), ct.PageID, uid, ct.Public, ct.LinkGen)
	if status != 0 && !ct.Render {
		writeJSON(w, status, map[string]string{"error": statusText[status]})
		return
	}
	titles, err := s.pages.PublicEmbedTitles(r.Context(), ct.PageID)
	var recs []Record
	if err == nil && len(titles) > 0 {
		_, recs, err = s.store.Snapshot(r.Context(), ct.PageID)
	}
	var shown []Record
	if err == nil {
		shown, err = s.kinds[a.kind].ShownOf(recs)
	}
	if err != nil {
		log.Printf("live embeds %s: %v", ct.PageID, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": statusText[http.StatusInternalServerError]})
		return
	}
	for _, id := range onlyShared(shown) {
		delete(titles, id)
	}
	open := RecordRefs(shown)
	for _, id := range RecordRefs(recs) {
		if !slices.Contains(open, id) {
			delete(titles, id)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"titles": titles})
}
