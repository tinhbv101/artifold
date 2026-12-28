package dailyreport

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/live"
	"teampages/internal/live/doc"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
	"teampages/internal/templates"
)

const (
	spareBytes   = 256 << 10
	namesInBlock = 50
)

var dayLayouts = map[string]string{i18n.VI: "02/01/2006", i18n.EN: "Jan 2, 2006"}

func dayText(lang string, day time.Time) string { return day.Format(dayLayouts[lang]) }

func tooLarge() error {
	return i18n.Wrap(pages.ErrInvalid, "có quá nhiều câu trả lời cho một tài liệu, hãy tạo cho từng ngày")
}

// Document makes a private document of u's own from a day, or from its week from Monday to Sunday, with what u may see now.
// Its title names only the days: titles of new pages are in the audit log. Answers go in as plain text.
func (s *Service) Document(ctx context.Context, u auth.User, id, day string, week bool, lang string) (string, error) {
	lang = i18n.Normalize(lang)
	r, err := s.Get(ctx, u, id, day)
	if err != nil {
		return "", err
	}
	if r.Day == nil {
		return "", pages.ErrNotFound
	}
	first, err := time.Parse(time.DateOnly, r.Day.Day)
	if err != nil {
		return "", err
	}
	title, days := i18n.T(lang, "daily.doc_title_0", dayText(lang, first)), []Day{*r.Day}
	if week {
		monday := first.AddDate(0, 0, -(int(first.Weekday())+6)%7)
		sunday := monday.AddDate(0, 0, 6)
		title = i18n.T(lang, "daily.doc_title_week_0_1", dayText(lang, monday), dayText(lang, sunday))
		if days, err = s.week(ctx, u, r, monday, sunday); err != nil {
			return "", err
		}
	}
	blocks, err := blocksOf(lang, r.Title, days)
	if err != nil {
		return "", err
	}
	return s.makePage(ctx, u, title, blocks)
}

func (s *Service) week(ctx context.Context, u auth.User, r Report, monday, sunday time.Time) ([]Day, error) {
	var out []Day
	size := 0
	for at := monday; !at.After(sunday); at = at.AddDate(0, 0, 1) {
		one, err := s.Get(ctx, u, r.ID, at.Format(time.DateOnly))
		if errors.Is(err, pages.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, x := range one.Day.Entries {
			for _, a := range x.Answers {
				size += len(a)
			}
		}
		if size > doc.Kind.Limits.MaxBytes {
			return nil, tooLarge()
		}
		out = append(out, *one.Day)
	}
	return out, nil
}

func blocksOf(lang, title string, days []Day) ([]live.Op, error) {
	plain := func(t string) []doc.Run { return []doc.Run{{T: t}} }
	blocks := []doc.Block{{Type: "heading", Level: 1, Runs: plain(title)}}
	for _, d := range days {
		at, err := time.Parse(time.DateOnly, d.Day)
		if err != nil {
			return nil, err
		}
		blocks = append(blocks, doc.Block{Type: "heading", Level: 2, Runs: plain(dayText(lang, at))})
		var silent, away []string
		for _, x := range d.Entries {
			switch {
			case x.Answers != nil:
				blocks = append(blocks, doc.Block{Type: "heading", Level: 3, Runs: plain(x.Name)}, doc.Block{Type: "paragraph", Runs: x.runs(d.Questions)})
			case x.Away:
				away = append(away, x.Name)
			default:
				silent = append(silent, x.Name)
			}
		}
		for some := range slices.Chunk(silent, namesInBlock) {
			blocks = append(blocks, doc.Block{Type: "paragraph", Runs: plain(i18n.T(lang, "daily.doc_silent_0", strings.Join(some, ", ")))})
		}
		for some := range slices.Chunk(away, namesInBlock) {
			blocks = append(blocks, doc.Block{Type: "paragraph", Runs: plain(i18n.T(lang, "daily.doc_away_0", strings.Join(some, ", ")))})
		}
	}
	keys, err := sheet.NKeysBetween("", "", len(blocks))
	if err != nil {
		return nil, err
	}
	ops, size := make([]live.Op, len(blocks)), 0
	for i, b := range blocks {
		b.At = keys[i]
		data, err := doc.Marshal(b)
		if err != nil {
			return nil, err
		}
		size += len(data)
		ops[i] = live.Op{Op: "set", Coll: "blocks", ID: fmt.Sprint("r", i+1), Data: data}
	}
	if size > doc.Kind.Limits.MaxBytes-spareBytes {
		return nil, tooLarge()
	}
	return ops, nil
}

func (x Entry) runs(questions []string) []doc.Run {
	var out []doc.Run
	for i, q := range questions {
		if i >= len(x.Answers) || x.Answers[i] == "" {
			continue
		}
		if out != nil {
			q = "\n\n" + q
		}
		out = append(out, doc.Run{T: q, B: 1}, doc.Run{T: "\n" + x.Answers[i]})
	}
	return out
}

func (s *Service) makePage(ctx context.Context, u auth.User, title string, blocks []live.Op) (string, error) {
	p, err := s.d.Pages.Create(ctx, u, title, templates.Shell(doc.Kind.Name, title, nil))
	if err != nil {
		return "", err
	}
	_, err = s.d.Live.Update(ctx, u.ID, p.ID, doc.Kind.Name, doc.MaxRecords+1, func(_ int64, recs []live.Record) ([]live.Op, error) {
		var ops []live.Op
		for _, b := range doc.Load(recs).Blocks() {
			ops = append(ops, live.Op{Op: "delete", Coll: "blocks", ID: b.ID})
		}
		return append(ops, blocks...), nil
	})
	if err == nil {
		return p.ID, nil
	}
	if trash := s.d.Pages.Delete(context.WithoutCancel(ctx), u, p.ID); trash != nil {
		log.Printf("trash an unfinished document %s: %v", p.ID, trash)
	}
	if errors.Is(err, live.ErrLimit) {
		return "", tooLarge()
	}
	return "", err
}
