package dashboard

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/live"
	livedb "teampages/internal/live/db"
	"teampages/internal/pages"
)

// PublicDataError stops a change that would show dashboard data to anyone. Titles names the source pages the asker may
// see and Others counts the rest. Hash names exactly which sources of which dashboards; repeating the change with it as
// confirm accepts those and no others. Restore marks bringing a page back from the trash, with the access that
// would come back in Audience when there is any. Change marks a write to a dashboard that is already public.
type PublicDataError struct {
	Site     bool
	Restore  bool
	Change   bool
	Audience *pages.AudienceError
	Titles   []string
	Others   int
	Hash     string
	shown    []string
}

func (e *PublicDataError) Error() string {
	msg := "a dashboard has public data on: anyone who opens it will see data from " + e.Sources(i18n.EN)
	if e.Change {
		msg = "this dashboard is public: after this change anyone who opens it will see data from " + e.Sources(i18n.EN)
	}
	if g := e.Audience; g != nil {
		msg += fmt.Sprintf("; the change also gives %d more people access (or a higher role) on %d pages", g.Users, g.Pages)
	}
	return msg
}

// Sources lists the quoted titles, then how many pages the asker may not see.
func (e *PublicDataError) Sources(lang string) string {
	var parts []string
	for _, t := range e.Titles {
		parts = append(parts, "“"+t+"”")
	}
	if e.Others > 0 {
		parts = append(parts, i18n.T(lang, "share-dialog.0_pages_you_cannot_open", e.Others))
	}
	return strings.Join(parts, ", ")
}

// EnableLink turns the page's public link on with the options of p, asking first about the data it would show. A link
// that is on only gets the options: when someone switches it off meanwhile, the change is refused.
func EnableLink(ctx context.Context, srv *live.Server, ps *pages.Service, u auth.User, id string, p pages.LinkPatch, confirm string) (pages.LinkOptions, error) {
	link, err := ps.PublicLinkOptions(ctx, u, id)
	if err != nil {
		return pages.LinkOptions{}, err
	}
	if link.Token == "" {
		return ps.EnablePublicLinkWith(ctx, u, id, p, func() error {
			return confirmPublic(ctx, srv, ps, u, confirm, PublicDataError{}, id)
		})
	}
	if p == (pages.LinkPatch{}) {
		return link, nil
	}
	if err := ConfirmLinkTimes(ctx, srv, ps, u, id, p.Expires, p.OpensAt, confirm); err != nil {
		return pages.LinkOptions{}, err
	}
	return ps.PatchPublicLinkOptions(ctx, u, id, p)
}

// ConfirmLinkTimes asks before a new last day or opening time lets visitors in who are kept out now.
func ConfirmLinkTimes(ctx context.Context, srv *live.Server, ps *pages.Service, u auth.User, id string, expires, opens *string, confirm string) error {
	if reopens, err := ps.LinkReopens(ctx, u, id, expires, opens); err != nil || !reopens {
		return err
	}
	return confirmPublic(ctx, srv, ps, u, confirm, PublicDataError{}, id)
}

// Restore brings a page back from the trash. When a published site would show its data again, that and the access that
// comes back are one question with one confirm value.
func Restore(ctx context.Context, srv *live.Server, ps *pages.Service, u auth.User, id, confirm string) error {
	return RestoreIf(ctx, srv, ps, u, id, func(ask *PublicDataError, g *pages.AudienceError) error {
		switch {
		case ask == nil && (g == nil || confirm == g.Hash):
			return nil
		case ask == nil:
			return g
		case g != nil:
			ask.Audience, ask.Hash = g, shortHash(ask.Hash, g.Hash)
		}
		if confirm == ask.Hash {
			return nil
		}
		return ask
	})
}

// RestoreIf is Restore with the caller's own question: accept gets the data that a published site would show again and
// the access that would come back, nil for none, and its error stops the restore.
func RestoreIf(ctx context.Context, srv *live.Server, ps *pages.Service, u auth.User, id string, accept func(*PublicDataError, *pages.AudienceError) error) error {
	ask, err := RestoreShows(ctx, srv, ps, u, id)
	if err != nil {
		return err
	}
	return ps.RestoreIf(ctx, u, id, func(g *pages.AudienceError) error { return accept(ask, g) })
}

// RestoreShows tells which data published sites would show again once the user's pages among ids are out of the trash,
// nil for none.
func RestoreShows(ctx context.Context, srv *live.Server, ps *pages.Service, u auth.User, ids ...string) (*PublicDataError, error) {
	var back []string
	for _, id := range ids {
		p, err := ps.Get(ctx, u, id)
		if err != nil && !errors.Is(err, pages.ErrNotFound) {
			return nil, err
		}
		if err != nil || p.DeletedAt == nil || p.OwnerID != u.ID {
			continue
		}
		listed, err := ps.OnPublishedSite(ctx, id)
		if err != nil {
			return nil, err
		}
		if listed {
			back = append(back, id)
		}
	}
	var ask *PublicDataError
	if err := confirmPublic(ctx, srv, ps, u, "", PublicDataError{Site: true, Restore: true}, back...); err != nil && !errors.As(err, &ask) {
		return nil, err
	}
	return ask, nil
}

// Dashboards lists the dashboards that would show data.
func (e *PublicDataError) Dashboards() []string {
	var out []string
	for _, s := range e.shown {
		_, id, _ := strings.Cut(s, "|")
		out = append(out, id)
	}
	return out
}

// Covers tells whether everything that o would show is part of e.
func (e *PublicDataError) Covers(o *PublicDataError) bool {
	return o == nil || !slices.ContainsFunc(o.shown, func(s string) bool { return e == nil || !slices.Contains(e.shown, s) })
}

// ConfirmSite asks before a site change makes more of the user's pages public, whatever their own links say: a site
// ignores a link's password and expiry. Pages the user may not add are left for WriteSite to refuse.
func ConfirmSite(ctx context.Context, srv *live.Server, ps *pages.Service, u auth.User, siteID int64, p pages.SitePatch, confirm string) error {
	opened, err := ps.SitePagesOpened(ctx, u, siteID, p)
	if err != nil {
		return err
	}
	return confirmPublic(ctx, srv, ps, u, confirm, PublicDataError{Site: true}, opened...)
}

// ConfirmChange asks before a write to a dashboard that visitors can open, now or once its link opens, shows them data of pages it did not
// show before. next returns the dashboard as the write would leave it, or nil when the write will be refused anyway; a
// card that keeps its source keeps its binder. Whoever may not edit the page is left for the write to refuse.
func ConfirmChange(ctx context.Context, srv *live.Server, ps *pages.Service, u auth.User, id, confirm string, next func(p pages.Page, now []live.Record) (*Dashboard, error)) error {
	p, err := ps.Get(ctx, u, id)
	if errors.Is(err, pages.ErrNotFound) || err == nil && (p.LiveKind != Kind.Name || p.DeletedAt != nil || p.MyRole < pages.RoleEdit) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := ps.PublicLinkGen(ctx, id); errors.Is(err, pages.ErrNotFound) {
		if listed, err := ps.OnPublishedSite(ctx, id); err != nil || !listed {
			return err
		}
	} else if err != nil {
		return err
	}
	v, err := srv.PeekPage(ctx, p)
	if err != nil {
		return err
	}
	after, err := next(p, v.Records)
	if err != nil || after == nil || !after.Public {
		return err
	}
	before := Load(v.Records)
	cards := slices.Clone(after.Cards)
	for i, c := range cards {
		if j := slices.IndexFunc(before.Cards, func(o Card) bool { return o.ID == c.ID }); j >= 0 && equalSource(before.Cards[j].Source, c.Source) {
			cards[i].By = before.Cards[j].By
		}
	}
	shows, err := sourcesOf(ctx, srv, p.OwnerID, cards)
	if err != nil {
		return err
	}
	if before.Public {
		shown, err := sourcesOf(ctx, srv, p.OwnerID, before.Cards)
		if err != nil {
			return err
		}
		shows = slices.DeleteFunc(shows, func(m MetaItem) bool {
			return slices.ContainsFunc(shown, func(o MetaItem) bool { return o.ID == m.ID })
		})
	}
	return PublicDataError{Change: true}.about(ctx, ps, u, confirm, map[string][]MetaItem{id: shows})
}

func confirmPublic(ctx context.Context, srv *live.Server, ps *pages.Service, u auth.User, confirm string, ask PublicDataError, ids ...string) error {
	shows := map[string][]MetaItem{}
	for _, id := range ids {
		p, err := ps.Get(ctx, u, id)
		if errors.Is(err, pages.ErrNotFound) || err == nil && (p.LiveKind != Kind.Name || p.DeletedAt != nil && !ask.Restore) {
			continue
		}
		if err != nil {
			return err
		}
		if shows[id], err = exposed(ctx, srv, p); err != nil {
			return err
		}
	}
	return ask.about(ctx, ps, u, confirm, shows)
}

// about completes the question with the pages each dashboard would show; it is nil when there are none or confirm
// accepts exactly these.
func (ask PublicDataError) about(ctx context.Context, ps *pages.Service, u auth.User, confirm string, shows map[string][]MetaItem) error {
	var shown []string
	seen := map[string]bool{}
	for id, sources := range shows {
		for _, s := range sources {
			shown = append(shown, s.ID+"|"+id)
			if seen[s.ID] {
				continue
			}
			seen[s.ID] = true
			switch _, err := ps.Get(ctx, u, s.ID); {
			case err == nil:
				ask.Titles = append(ask.Titles, s.Name)
			case errors.Is(err, pages.ErrNotFound):
				ask.Others++
			default:
				return err
			}
		}
	}
	if len(shown) == 0 {
		return nil
	}
	slices.Sort(shown)
	slices.Sort(ask.Titles)
	ask.shown = shown
	if ask.Hash = shortHash(shown...); confirm == ask.Hash {
		return nil
	}
	return &ask
}

func shortHash(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\n")))
	return hex.EncodeToString(sum[:8])
}

// exposed lists the pages whose data the dashboard shows to anyone once it is served publicly, read as its owner. None
// while public data is off.
func exposed(ctx context.Context, srv *live.Server, p pages.Page) ([]MetaItem, error) {
	v, err := srv.PeekPage(ctx, p)
	if err != nil {
		return nil, err
	}
	d := Load(v.Records)
	if !d.Public {
		return nil, nil
	}
	return sourcesOf(ctx, srv, p.OwnerID, d.Cards)
}

// sourcesOf lists the pages the cards take values from, as uid and each card's binder may both view them: the sources and
// the databases linked from them that a card draws values from.
func sourcesOf(ctx context.Context, srv *live.Server, uid int64, cards []Card) ([]MetaItem, error) {
	var out []MetaItem
	add := func(page, kind string, by int64) (bool, error) {
		title, _, err := visible(ctx, srv, uid, by, page, kind)
		var notLive *live.NotLiveError
		switch {
		case errors.Is(err, pages.ErrForbidden), errors.Is(err, pages.ErrNotFound), errors.As(err, &notLive):
			return false, nil
		case err != nil:
			return false, err
		}
		if !slices.ContainsFunc(out, func(m MetaItem) bool { return m.ID == page }) {
			out = append(out, MetaItem{ID: page, Name: title})
		}
		return true, nil
	}
	databases := map[string]*livedb.DB{}
	for _, c := range cards {
		if c.Type == "text" || c.Source == nil {
			continue
		}
		s := c.Source
		ok, err := add(s.Page, s.Kind, c.By)
		if err != nil {
			return nil, err
		}
		if !ok || s.Kind != livedb.Kind.Name {
			continue
		}
		if databases[s.Page] == nil {
			src, err := srv.View(ctx, uid, s.Page, s.Kind)
			if err != nil {
				return nil, err
			}
			databases[s.Page] = livedb.Load(src.Records)
		}
		for _, page := range linkedPages(c, databases[s.Page]) {
			if _, err := add(page, livedb.Kind.Name, c.By); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// RestoredFrom is ConfirmChange's next for restoring snapshot snap; the public data switch only follows for the owner.
func RestoredFrom(ctx context.Context, srv *live.Server, u auth.User, snap int64) func(pages.Page, []live.Record) (*Dashboard, error) {
	return func(p pages.Page, now []live.Record) (*Dashboard, error) {
		_, recs, _, err := srv.DiffSides(ctx, u.ID, p.ID, strconv.FormatInt(snap, 10), live.CurrentSide)
		if err != nil {
			return nil, err
		}
		d := Load(recs)
		if p.OwnerID != u.ID {
			d.Public = Load(now).Public
		}
		return d, nil
	}
}
