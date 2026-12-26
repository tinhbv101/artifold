// Package pagediff compares two versions of a plain page or two states of a live page for a member who can view it.
package pagediff

import (
	"context"
	"fmt"
	"strconv"

	"teampages/internal/auth"
	"teampages/internal/diff"
	"teampages/internal/live"
	"teampages/internal/live/doc"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
)

const Plain = "plain"

// Result holds the changes from From to To; only the part for the page's kind is set.
type Result struct {
	Kind    string              `json:"kind"`
	From    string              `json:"from"`
	To      string              `json:"to"`
	Files   []diff.FileChange   `json:"files,omitempty"`
	Blocks  []doc.BlockChange   `json:"blocks,omitempty"`
	Sheet   *sheet.Changes      `json:"sheet,omitempty"`
	Records []live.RecordChange `json:"records,omitempty"`
}

// Compare diffs from and to: version numbers or "current" for plain pages, snapshot ids or "current" for live pages.
func Compare(ctx context.Context, ps *pages.Service, ls *live.Server, u auth.User, pageID, from, to string) (Result, error) {
	p, err := ps.Access(ctx, u.ID, pageID)
	if err != nil {
		return Result{}, err
	}
	if p.LiveKind != "" {
		return compareLive(ctx, ps, ls, u, pageID, from, to)
	}
	a, errA := version(p, from)
	b, errB := version(p, to)
	if errA != nil || errB != nil {
		return Result{}, fmt.Errorf("%w: from and to must be a version number or %q", pages.ErrInvalid, live.CurrentSide)
	}
	if !ls.AllowPreview(u.ID) {
		return Result{}, live.ErrRate
	}
	before, err := files(ctx, ps, u, pageID, a)
	if err != nil {
		return Result{}, err
	}
	after, err := files(ctx, ps, u, pageID, b)
	if err != nil {
		return Result{}, err
	}
	return Result{Kind: Plain, From: strconv.Itoa(a), To: strconv.Itoa(b), Files: diff.Files(before, after)}, nil
}

func version(p pages.Page, v string) (int, error) {
	if v == live.CurrentSide {
		return p.CurrentVersion, nil
	}
	n, err := strconv.Atoi(v)
	if err == nil && n < 1 {
		err = pages.ErrInvalid
	}
	return n, err
}

func files(ctx context.Context, ps *pages.Service, u auth.User, pageID string, v int) (map[string][]byte, error) {
	fs, err := ps.ReadFiles(ctx, u, pageID, v)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]byte, len(fs))
	for _, f := range fs {
		out[f.Path] = f.Data
	}
	return out, nil
}

func compareLive(ctx context.Context, ps *pages.Service, ls *live.Server, u auth.User, pageID, from, to string) (Result, error) {
	kind, before, after, err := ls.DiffSides(ctx, u.ID, pageID, from, to)
	if err != nil {
		return Result{}, err
	}
	res := Result{Kind: kind, From: from, To: to}
	switch kind {
	case doc.Kind.Name:
		viewers, err := ps.Viewers(ctx, pageID)
		if err != nil {
			return Result{}, err
		}
		res.Blocks = doc.Diff(before, after, doc.PeopleOf(viewers, u)...)
	case sheet.Kind.Name:
		ch := sheet.Diff(before, after)
		res.Sheet = &ch
	default:
		res.Records = live.DiffRecords(before, after)
	}
	return res, nil
}
