package dashboard

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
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
// confirm accepts those and no others. Restore marks bringing pages back from the trash: Boards names the dashboards
// that show data again and OtherBoards counts those the asker may not see, Pages names the pages that come back on a
// published site without such data, and Audience is the access that would come back, when there is any. Change marks a
// write to a dashboard that is already public.
type PublicDataError struct {
	Site        bool
	Restore     bool
	Change      bool
	Audience    *pages.AudienceError
	Titles      []string
	Others      int
	Boards      []string
	OtherBoards int
	Pages       []string
	Hash        string
	shown       []string
}

func (e *PublicDataError) Error() string {
	msg := "a dashboard has public data on: anyone who opens it will see data from " + e.Sources(i18n.EN)
	if e.Change {
		msg = "this dashboard is public: after this change anyone who opens it will see data from " + e.Sources(i18n.EN)
	}
	if e.Restore {
		msg = e.RestoreText(i18n.EN)
	}
	if g := e.Audience; g != nil {
		msg += fmt.Sprintf("; the change also gives %d more people access (or a higher role) on %d pages", g.Users, g.Pages)
	}
	return msg
}

// Sources lists the quoted titles, then how many pages the asker may not see.
func (e *PublicDataError) Sources(lang string) string { return named(lang, e.Titles, e.Others) }

func named(lang string, titles []string, others int) string {
	var parts []string
	for _, t := range titles {
		parts = append(parts, "“"+t+"”")
	}
	if others > 0 {
		parts = append(parts, i18n.T(lang, "share-dialog.0_pages_you_cannot_open", others))
	}
	return strings.Join(parts, ", ")
}

// RestoreText says what visitors would see again, without the access in Audience.
func (e *PublicDataError) RestoreText(lang string) string {
	var parts []string
	if len(e.Pages) > 0 {
		parts = append(parts, i18n.T(lang, "sites.restore_shows_pages_0", named(lang, e.Pages, 0)))
	}
	if len(e.Titles)+e.Others > 0 {
		parts = append(parts, i18n.T(lang, "sites.restore_shows_data_0", named(lang, e.Boards, e.OtherBoards), e.Sources(lang)))
	}
	return strings.Join(parts, " ")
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

// Restore brings a page back from the trash. When visitors would see it or its data again, that and the access that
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

// RestoreIf is Restore with the caller's own question: accept gets what visitors would see again and
// the access that would come back, nil for none, and its error stops the restore.
func RestoreIf(ctx context.Context, srv *live.Server, ps *pages.Service, u auth.User, id string, accept func(*PublicDataError, *pages.AudienceError) error) error {
	var gains *pages.AudienceError
	err := ps.RestoreIf(ctx, u, id, func(g *pages.AudienceError) error {
		gains = g
		return errPreview
	})
	if !errors.Is(err, errPreview) {
		return err
	}
	ask, err := RestoreShows(ctx, srv, ps, u, gains, id)
	if err != nil {
		return err
	}
	return ps.RestoreIf(ctx, u, id, func(g *pages.AudienceError) error { return accept(ask, g) })
}

var errPreview = errors.New("only a look at what the restore opens")

// RestoreShows tells what visitors would see again once the user's pages among ids are out of the trash, nil for
// nothing: pages of a published site, and data that public dashboards take from the pages or can read again through
// gains, the access that comes back with them.
func RestoreShows(ctx context.Context, srv *live.Server, ps *pages.Service, u auth.User, gains *pages.AudienceError, ids ...string) (*PublicDataError, error) {
	back := &restored{ps: ps, gains: gains, pages: map[string]pages.Page{}}
	for _, id := range ids {
		p, err := ps.Get(ctx, u, id)
		if err != nil && !errors.Is(err, pages.ErrNotFound) {
			return nil, err
		}
		if err == nil && p.DeletedAt != nil && p.OwnerID == u.ID {
			back.pages[id] = p
		}
	}
	if len(back.pages) == 0 {
		return nil, nil
	}
	ask, shows := PublicDataError{Restore: true}, map[string][]MetaItem{}
	for id, p := range maps.Clone(back.pages) {
		listed, err := ps.OnPublishedSite(ctx, id)
		if err != nil {
			return nil, err
		}
		if !listed {
			continue
		}
		if p.LiveKind == Kind.Name {
			if shows[id], err = exposed(ctx, srv, p, back); err != nil {
				return nil, err
			}
		}
		if len(shows[id]) == 0 {
			ask.Pages, ask.shown = append(ask.Pages, p.Title), append(ask.shown, "site|"+id)
		}
	}
	slices.Sort(ask.Pages)
	public, err := ps.VisitorPages(ctx, Kind.Name)
	if err != nil {
		return nil, err
	}
	for _, d := range public {
		if shows[d.ID], err = shownAgain(ctx, srv, d, back); err != nil {
			return nil, err
		}
	}
	var out *PublicDataError
	if err := ask.about(ctx, ps, u, "", shows); err != nil && !errors.As(err, &out) {
		return nil, err
	}
	return out, nil
}

// shownAgain lists the pages whose data the public dashboard shows only once those in back are restored.
func shownAgain(ctx context.Context, srv *live.Server, d pages.VisitorPage, back *restored) ([]MetaItem, error) {
	p, err := back.ps.Access(ctx, d.Owner, d.ID)
	if errors.Is(err, pages.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	after, err := exposed(ctx, srv, p, back)
	if err != nil || !slices.ContainsFunc(after, func(m MetaItem) bool { _, ok := back.page(m.ID); return ok }) {
		return nil, err
	}
	now, err := exposed(ctx, srv, p, nil)
	return slices.DeleteFunc(after, func(m MetaItem) bool { return slices.Contains(now, m) }), err
}

// restored holds the pages that sourcesOf reads as if a restore were done: those in the trash, and those that gains opens
// again, which are added when they are first asked for.
type restored struct {
	ps    *pages.Service
	gains *pages.AudienceError
	pages map[string]pages.Page
}

func (r *restored) page(id string) (pages.Page, bool) {
	if r == nil {
		return pages.Page{}, false
	}
	p, ok := r.pages[id]
	return p, ok
}

func (r *restored) open(ctx context.Context, id string, uid, by int64) error {
	if _, known := r.page(id); known || r == nil || !r.gains.Includes(id, uid) && !r.gains.Includes(id, by) {
		return nil
	}
	p, err := r.ps.Untrashed(ctx, id)
	if errors.Is(err, pages.ErrNotFound) {
		return nil
	}
	if err == nil {
		r.pages[id] = p
	}
	return err
}

func (r *restored) visible(ctx context.Context, uid, by int64, p pages.Page, kind string) error {
	if p.LiveKind != kind {
		return &live.NotLiveError{Kind: p.LiveKind}
	}
	for _, who := range []int64{uid, by} {
		if r.gains.Includes(p.ID, who) {
			continue
		}
		if may, err := r.ps.AccessRestored(ctx, who, p.ID); err != nil || !may {
			return cmp.Or(err, error(pages.ErrForbidden))
		}
	}
	return nil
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
	shows, err := sourcesOf(ctx, srv, p.OwnerID, cards, nil)
	if err != nil {
		return err
	}
	if before.Public {
		shown, err := sourcesOf(ctx, srv, p.OwnerID, before.Cards, nil)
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
		if errors.Is(err, pages.ErrNotFound) || err == nil && (p.LiveKind != Kind.Name || p.DeletedAt != nil) {
			continue
		}
		if err != nil {
			return err
		}
		if shows[id], err = exposed(ctx, srv, p, nil); err != nil {
			return err
		}
	}
	return ask.about(ctx, ps, u, confirm, shows)
}

// about completes the question with the pages each dashboard would show; it is nil when there are none or confirm
// accepts exactly these.
func (ask PublicDataError) about(ctx context.Context, ps *pages.Service, u auth.User, confirm string, shows map[string][]MetaItem) error {
	shown := ask.shown
	seen := map[string]bool{}
	for id, sources := range shows {
		if ask.Restore && len(sources) > 0 {
			switch p, err := ps.Get(ctx, u, id); {
			case err == nil:
				ask.Boards = append(ask.Boards, p.Title)
			case errors.Is(err, pages.ErrNotFound):
				ask.OtherBoards++
			default:
				return err
			}
		}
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
	slices.Sort(ask.Boards)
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

// exposed lists the pages whose data the dashboard shows to anyone once it is served publicly, read as its owner, with
// the pages of back out of the trash. None while public data is off.
func exposed(ctx context.Context, srv *live.Server, p pages.Page, back *restored) ([]MetaItem, error) {
	v, err := srv.PeekPage(ctx, p)
	if err != nil {
		return nil, err
	}
	d := Load(v.Records)
	if !d.Public {
		return nil, nil
	}
	return sourcesOf(ctx, srv, p.OwnerID, d.Cards, back)
}

// sourcesOf lists the pages the cards take values from, as uid and each card's binder may both view them: the sources and
// the databases linked from them that a card draws values from.
func sourcesOf(ctx context.Context, srv *live.Server, uid int64, cards []Card, back *restored) ([]MetaItem, error) {
	var out []MetaItem
	add := func(page, kind string, by int64) (bool, error) {
		if err := back.open(ctx, page, uid, by); err != nil {
			return false, err
		}
		p, again := back.page(page)
		title, err := p.Title, error(nil)
		if again {
			err = back.visible(ctx, uid, by, p, kind)
		} else {
			title, _, err = visible(ctx, srv, uid, by, page, kind)
		}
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
			var src live.View
			if p, again := back.page(s.Page); again {
				src, err = srv.PeekPage(ctx, p)
			} else {
				src, err = srv.View(ctx, uid, s.Page, s.Kind)
			}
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
