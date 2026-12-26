package mcpserver

import (
	"context"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/live/dashboard"
	"teampages/internal/pages"
)

type SiteChildIn struct {
	PageID string `json:"page_id" jsonschema:"id of a page you own"`
	Label  string `json:"label,omitempty" jsonschema:"menu label; empty uses the page title"`
	Slug   string `json:"slug,omitempty" jsonschema:"address inside the site, a-z 0-9 and -, up to 40; empty uses the page id"`
}

type SiteNavIn struct {
	PageID   string        `json:"page_id" jsonschema:"id of a page you own"`
	Label    string        `json:"label,omitempty" jsonschema:"menu label; empty uses the page title"`
	Slug     string        `json:"slug,omitempty" jsonschema:"address inside the site, a-z 0-9 and -, up to 40; empty uses the page id"`
	Children []SiteChildIn `json:"children,omitempty" jsonschema:"pages listed under this one (one level only)"`
}

type SiteWriteIn struct {
	ID        int64        `json:"id,omitempty" jsonschema:"site id to change; omit to create a site (slug and title then required)"`
	Slug      *string      `json:"slug,omitempty" jsonschema:"public address /s/<slug>/, 3-40 of a-z 0-9 and -"`
	Title     *string      `json:"title,omitempty"`
	Theme     *string      `json:"theme,omitempty" jsonschema:"light or dark"`
	Accent    *string      `json:"accent,omitempty" jsonschema:"clay, blue, green, violet, rose or slate"`
	Home      *string      `json:"home,omitempty" jsonschema:"page id of the home page; must be in nav; empty uses the first page"`
	Published *bool        `json:"published,omitempty" jsonschema:"true serves the site publicly; false stops it at once"`
	Nav       *[]SiteNavIn `json:"nav,omitempty" jsonschema:"the whole ordered menu, replacing the current one; omit to keep"`
	Confirm   string       `json:"confirm,omitempty" jsonschema:"only after a needs confirm answer and the user's yes: the value it gave"`
}

type SiteChildOut struct {
	PageID    string `json:"page_id"`
	Title     string `json:"title"`
	Label     string `json:"label,omitempty"`
	Slug      string `json:"slug,omitempty"`
	Available bool   `json:"available"`
}

type SiteNavOut struct {
	SiteChildOut
	Children []SiteChildOut `json:"children,omitempty"`
}

type SiteOut struct {
	ID        int64        `json:"id"`
	Slug      string       `json:"slug"`
	Title     string       `json:"title"`
	Theme     string       `json:"theme"`
	Accent    string       `json:"accent"`
	Home      string       `json:"home,omitempty"`
	Published bool         `json:"published"`
	URL       string       `json:"url"`
	Nav       []SiteNavOut `json:"nav"`
}

type SiteListOut struct {
	Sites []SiteOut `json:"sites"`
}

func (h *handler) addSiteTools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{Name: "site_list", Description: "List the websites you own: groups of your pages published together at /s/<slug>/ with a menu, search and theme."}, h.siteList)
	mcp.AddTool(srv, &mcp.Tool{Name: "site_write", Description: "Create a website (omit id) or change one you own. Only your own pages can be listed. " +
		"While published, every listed page is readable by anyone, even without its own public link (its link password, opening time and expiry do not apply); ask the user before publishing. " +
		"Comments and private live data are never shown. Fields you omit are kept; nav replaces the whole menu. When dashboards with public data on would become public, the first call answers needs confirm and names their source pages."}, h.siteWrite)
}

func childOut(e pages.SiteEntry) SiteChildOut {
	return SiteChildOut{PageID: e.PageID, Title: e.Title, Label: e.Label, Slug: e.Slug, Available: e.Available}
}

func (h *handler) siteOut(s pages.Site) SiteOut {
	out := SiteOut{ID: s.ID, Slug: s.Slug, Title: s.Title, Theme: s.Theme, Accent: s.Accent, Home: s.Home, Published: s.Published,
		URL: strings.TrimSuffix(h.appOrigin, "/") + "/s/" + s.Slug + "/", Nav: []SiteNavOut{}}
	for _, e := range s.Nav {
		n := SiteNavOut{SiteChildOut: childOut(e)}
		for _, c := range e.Children {
			n.Children = append(n.Children, childOut(c))
		}
		out.Nav = append(out.Nav, n)
	}
	return out
}

func (h *handler) siteList(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, SiteListOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, SiteListOut{}, toolErr("site_list", err)
	}
	list, err := h.svc.Sites(ctx, u)
	if err != nil {
		return nil, SiteListOut{}, toolErr("site_list", err)
	}
	out := SiteListOut{Sites: make([]SiteOut, len(list))}
	for i, s := range list {
		out.Sites[i] = h.siteOut(s)
	}
	return nil, out, nil
}

func (h *handler) siteWrite(ctx context.Context, req *mcp.CallToolRequest, in SiteWriteIn) (*mcp.CallToolResult, SiteOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, SiteOut{}, toolErr("site_write", err)
	}
	p := pages.SitePatch{Slug: in.Slug, Title: in.Title, Theme: in.Theme, Accent: in.Accent, Home: in.Home, Published: in.Published}
	if in.Nav != nil {
		nav := make([]pages.SiteNav, len(*in.Nav))
		for i, n := range *in.Nav {
			nav[i] = pages.SiteNav{PageID: n.PageID, Label: n.Label, Slug: n.Slug}
			for _, c := range n.Children {
				nav[i].Children = append(nav[i].Children, pages.SiteNav{PageID: c.PageID, Label: c.Label, Slug: c.Slug})
			}
		}
		p.Nav = &nav
	}
	if err := dashboard.ConfirmSite(ctx, h.boards, h.svc, u, in.ID, p, in.Confirm); err != nil {
		return nil, SiteOut{}, toolErr("site_write", err)
	}
	s, err := h.svc.WriteSite(ctx, u, in.ID, p)
	if err != nil {
		return nil, SiteOut{}, toolErr("site_write", err)
	}
	return nil, h.siteOut(s), nil
}
