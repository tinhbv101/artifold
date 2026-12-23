package pages

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"teampages/internal/auth"
)

// Part asks for up to Limit pages of a list (0: all the rest) after the cursor After ("": from the start). IgnorePins
// orders by time only.
type Part struct {
	Limit      int
	After      string
	IgnorePins bool
}

const searchCursor = "q"

// ListPart returns one part of List's result and the cursor of the next, "" at the end. The cursor is a place in the
// order, so pages that stay unchanged are listed once each; a page changed or pinned meanwhile moves towards the front.
func (s *Service) ListPart(ctx context.Context, u auth.User, f ListFilter, part Part) ([]Page, string, error) {
	if part.Limit < 0 {
		return nil, "", fmt.Errorf("%w: limit", ErrInvalid)
	}
	q := strings.TrimSpace(f.Query)
	if q != "" {
		ps, err := s.queryList(ctx, u, f, Part{IgnorePins: part.IgnorePins})
		if err != nil {
			return nil, "", err
		}
		if ps, err = s.match(ctx, ps, q); err != nil {
			return nil, "", err
		}
		return searchPart(ps, part)
	}
	ps, err := s.queryList(ctx, u, f, part)
	if err != nil || part.Limit == 0 || len(ps) <= part.Limit {
		return ps, "", err
	}
	ps = ps[:part.Limit]
	last := ps[len(ps)-1]
	pin := "1"
	if last.Pinned {
		pin = "0"
	}
	return ps, fmt.Sprintf("%s.%d.%s", pin, last.UpdatedAt.Unix(), last.ID), nil
}

func (p Part) cursor() (kind string, n int64, id string, err error) {
	kind, rest, _ := strings.Cut(p.After, ".")
	num, id, ok := strings.Cut(rest, ".")
	n, perr := strconv.ParseInt(num, 10, 64)
	if !ok || perr != nil || n < 0 || !ValidPageID(id) {
		return "", 0, "", fmt.Errorf("%w: cursor", ErrInvalid)
	}
	return kind, n, id, nil
}

// where keeps the pages after the cursor, in queryList's order.
func (p Part) where() (where string, args []any, err error) {
	if p.After == "" {
		return "", nil, nil
	}
	kind, updated, id, err := p.cursor()
	if err != nil {
		return "", nil, err
	}
	if kind != "0" && kind != "1" {
		return "", nil, fmt.Errorf("%w: cursor", ErrInvalid)
	}
	if p.IgnorePins {
		return ` AND (-p.updated_at, p.id) > (?, ?)`, []any{-updated, id}, nil
	}
	return ` AND (pin.user_id IS NULL, -p.updated_at, p.id) > (?, ?, ?)`, []any{kind == "1", -updated, id}, nil
}

func searchPart(ps []Page, part Part) ([]Page, string, error) {
	from := 0
	if part.After != "" {
		kind, n, id, err := part.cursor()
		if err != nil {
			return nil, "", err
		}
		if kind != searchCursor {
			return nil, "", fmt.Errorf("%w: cursor", ErrInvalid)
		}
		from = int(min(n, int64(len(ps))))
		if i := slices.IndexFunc(ps, func(p Page) bool { return p.ID == id }); i >= 0 {
			from = i + 1
		}
	}
	ps = ps[from:]
	if part.Limit == 0 || len(ps) <= part.Limit {
		return ps, "", nil
	}
	ps = ps[:part.Limit]
	return ps, fmt.Sprintf("%s.%d.%s", searchCursor, from+part.Limit, ps[len(ps)-1].ID), nil
}
