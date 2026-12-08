// Package mcpserver exposes pages to Claude Code over MCP (streamable HTTP, Bearer API key).
package mcpserver

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/apikey"
	"teampages/internal/auth"
	"teampages/internal/live"
	"teampages/internal/livedata"
	"teampages/internal/pages"
)

const pageNotes = " New pages are private; share them on the web. Pages run sandboxed: no localStorage and no cookies." +
	" Page code can fetch attached Notion data as JSON from `${base}/_data/<name>`, where" +
	" base = location.pathname.split(\"/\").slice(0, 3).join(\"/\"); attach sources first with set_data_sources (owner only)." +
	" Public links get no data." +
	" Shared runtimes are served at _rt/ (from root files; `${base}/_rt/` from nested files)." +
	" Docs: _rt/docs@1.css + <script src=\"_rt/docs@1.js\" defer>; content in <article>; adds heading anchors, fills an empty <nav data-toc></nav>, callouts <aside class=\"note|tip|warn\">." +
	" Slides: _rt/slides@1.css + _rt/slides@1.js (defer); <main class=\"deck\"> with one <section> per 1920x1080 slide, <aside class=\"notes\"> hidden; keys ←/→, F, #n." +
	" Dashboards: _rt/d3@7.js (optional), _rt/dash@1.css, then set window.DASH_SOURCES = {name: {rows:[...]} | {csv:\"f.csv\"} | {notion:true} (key = the attached source name, set_data_sources) | {empty:true}}" +
	" before _rt/dash@1.js, which provides the claude.ai dashboard API `dash` (dash.data, dash.loader, dash.calc, dash.draw, dash.params)." +
	" Wrap content in <div id=\"dash-root\">; dash.draw(\"name\", fn) renders into each <div data-draw=\"name\">; dash.data(id) returns {status, data, columns, message}." +
	" Whiteboard: _rt/whiteboard@1.css + <div id=\"board\"></div> + <script src=\"_rt/whiteboard@1.js\" defer>; the board is live and shared, so its content goes through board_read/board_write, not files" +
	" (a root board.json {meta, elements:{id:{...}}} seeds an empty board once). meta id board = {v:1, title, order:[ids back to front]};" +
	" elements (x,y = top-left px): shape {kind rect|rounded|ellipse|diamond|pill, x, y, w, h, color yellow|peach|pink|green|blue|purple|white, text}," +
	" container {x, y, w, h, text}, text {x, y, text, size small|body|large|title|huge}, arrow {from, to: id or [x,y], label}," +
	" stroke {x, y, points}, table {x, y, cols, rows}, image {x, y, w, h, src: data:image/...}; new ids e1, e2, ...." +
	" Lead with a title and short summary, one block per thing people move, at most 4 colours each meaning one thing, about 1500x750 with 24 px gaps (64 where arrows run)." +
	" Tables for point-by-point comparison, time left to right, align centres of what an arrow joins; add new ids to meta.order." +
	" Read before changing a board others edit and write only what changes; never rebuild it."

// Clients that never send DELETE would otherwise leak sessions.
const sessionIdleTimeout = 30 * time.Minute

var textExts = map[string]bool{
	"html": true, "htm": true, "css": true, "js": true, "mjs": true, "json": true,
	"svg": true, "txt": true, "md": true, "csv": true, "xml": true,
}

type FileIn struct {
	Path     string `json:"path" jsonschema:"slash path relative to the page root, e.g. index.html or css/main.css"`
	Content  string `json:"content" jsonschema:"file content, as text or base64 per encoding"`
	Encoding string `json:"encoding,omitempty" jsonschema:"utf8 (default) or base64 for binary files"`
}

type PublishIn struct {
	Title string   `json:"title" jsonschema:"page title, 1-200 characters"`
	Files []FileIn `json:"files" jsonschema:"all files of the page; index.html at the root is required"`
}

type PublishOut struct {
	ID      string `json:"id" jsonschema:"page id"`
	Version int    `json:"version" jsonschema:"version number just created"`
	URL     string `json:"url" jsonschema:"page URL in the web app"`
}

type UpdateIn struct {
	ID          string   `json:"id" jsonschema:"page id"`
	BaseVersion int      `json:"base_version" jsonschema:"the version your changes are based on, from read"`
	Files       []FileIn `json:"files" jsonschema:"the complete file set of the new version, not a diff"`
	Title       *string  `json:"title,omitempty" jsonschema:"new title; omit to keep the current one"`
}

type ListIn struct {
	Query string `json:"query,omitempty" jsonschema:"case-insensitive title filter"`
}

type PageOut struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Owner     string `json:"owner" jsonschema:"owner email"`
	Role      string `json:"role" jsonschema:"your role: owner, edit or view"`
	Version   int    `json:"version" jsonschema:"current version"`
	UpdatedAt string `json:"updated_at" jsonschema:"RFC 3339 time"`
}

type ListOut struct {
	Pages []PageOut `json:"pages"`
}

type ReadIn struct {
	ID      string `json:"id" jsonschema:"page id"`
	Version int    `json:"version,omitempty" jsonschema:"version to read; 0 or omitted means current"`
}

type FileOut struct {
	Path    string `json:"path"`
	Content string `json:"content" jsonschema:"file text; empty for binary files"`
	Size    int    `json:"size" jsonschema:"size in bytes"`
	Binary  bool   `json:"binary" jsonschema:"true when content is omitted because the file is not text"`
}

type ReadOut struct {
	Version     int       `json:"version"`
	Files       []FileOut `json:"files"`
	DataSources []string  `json:"data_sources" jsonschema:"names of attached Notion sources, fetched at <base>/_data/<name>"`
}

type SourceIn struct {
	Name       string   `json:"name" jsonschema:"1-40 lowercase letters, digits, - or _; page code fetches <base>/_data/<name>"`
	Notion     string   `json:"notion" jsonschema:"Notion database or data source link or id"`
	Properties []string `json:"properties,omitempty" jsonschema:"property names to return; omit for all"`
}

type SetDataSourcesIn struct {
	PageID  string     `json:"page_id" jsonschema:"page id"`
	Sources []SourceIn `json:"sources" jsonschema:"the complete list; replaces the current one, empty removes all"`
}

type SourceOut struct {
	Name         string   `json:"name"`
	Title        string   `json:"title" jsonschema:"Notion data source title"`
	DataSourceID string   `json:"data_source_id"`
	Properties   []string `json:"properties"`
}

type SetDataSourcesOut struct {
	Sources []SourceOut `json:"sources"`
}

type BoardReadIn struct {
	ID string `json:"id" jsonschema:"page id of a whiteboard page"`
}

type BoardReadOut struct {
	Seq           int64            `json:"seq" jsonschema:"board version; pass as if_seq to refuse writes over newer changes"`
	Meta          map[string]any   `json:"meta" jsonschema:"{v, title, order: element ids back to front}"`
	Elements      []map[string]any `json:"elements" jsonschema:"each element with its id"`
	EditorsOnline []string         `json:"editors_online" jsonschema:"names of editors with the board open"`
}

type BoardOp struct {
	Op     string         `json:"op" jsonschema:"set (whole object), patch (listed fields; null removes one) or delete"`
	Coll   string         `json:"coll" jsonschema:"elements, or meta with id board"`
	ID     string         `json:"id" jsonschema:"1-40 chars of A-Za-z0-9_.~:@+-"`
	Data   map[string]any `json:"data,omitempty" jsonschema:"the full object, for set"`
	Fields map[string]any `json:"fields,omitempty" jsonschema:"changed fields, for patch"`
	IfSeq  *int64         `json:"if_seq,omitempty" jsonschema:"refuse when the record changed after this seq"`
}

type BoardWriteIn struct {
	ID  string    `json:"id" jsonschema:"page id of a whiteboard page"`
	Ops []BoardOp `json:"ops" jsonschema:"up to 100 ops, applied atomically"`
}

type BoardWriteOut struct {
	Seq int64 `json:"seq" jsonschema:"board version after the write"`
}

type handler struct {
	svc       *pages.Service
	data      *livedata.Service
	boards    *live.Server
	users     func(ctx context.Context, id int64) (auth.User, error)
	appOrigin string
}

// New returns the /mcp handler; every request must carry a valid API key.
func New(keys *apikey.Service, svc *pages.Service, data *livedata.Service, boards *live.Server, users func(ctx context.Context, id int64) (auth.User, error), appOrigin string) http.Handler {
	h := &handler{svc: svc, data: data, boards: boards, users: users, appOrigin: appOrigin}
	srv := mcp.NewServer(&mcp.Implementation{Name: "artifold", Version: "1"}, nil)
	mcp.AddTool(srv, &mcp.Tool{Name: "publish", Description: "Publish a new HTML page from a set of files." + pageNotes}, h.publish)
	mcp.AddTool(srv, &mcp.Tool{Name: "update", Description: "Publish a new version of a page you can edit. Send the complete file set; files left out are dropped. On a conflict, call read and retry." + pageNotes}, h.update)
	mcp.AddTool(srv, &mcp.Tool{Name: "list", Description: "List the pages you can view (owned, shared with you, or open to the team), newest first."}, h.list)
	mcp.AddTool(srv, &mcp.Tool{Name: "read", Description: "Read the files of a page version. Text files include their content; binary files only their size. data_sources lists the attached Notion sources."}, h.read)
	mcp.AddTool(srv, &mcp.Tool{Name: "set_data_sources", Description: "Attach Notion databases to a page you own, replacing its whole list. Connect Notion in Settings first and share each database with the integration. Page code reads each source at <base>/_data/<name>."}, h.setDataSources)
	mcp.AddTool(srv, &mcp.Tool{Name: "board_read", Description: "Read a whiteboard page's live board: meta, elements and who is editing now. Any member who can view the page may read."}, h.boardRead)
	mcp.AddTool(srv, &mcp.Tool{Name: "board_write", Description: "Change a whiteboard page's live board (edit access needed); people watching see it at once under your name. Send only what changes. Ops are {op: set|patch|delete, coll, id, data|fields, if_seq?}."}, h.boardWrite)
	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv },
		&mcp.StreamableHTTPOptions{
			MaxRequestBodyBytes: maxBodyBytes(svc.Limits()),
			SessionTimeout:      sessionIdleTimeout,
			// Safe: every request needs a bearer key, and web.NewServer pins Host to APP_ORIGIN.
			DisableLocalhostProtection: true,
		})
	return mcpauth.RequireBearerToken(verifier(keys), nil)(mcpHandler)
}

// maxBodyBytes fits a full upload as base64 plus JSON overhead, so the service limits decide.
// shortcut: heavily JSON-escaped utf8 text can still hit this cap first; raise it if users report 413s.
func maxBodyBytes(lim pages.Limits) int64 {
	return lim.MaxVersionBytes/3*4 + int64(lim.MaxFiles)*1024 + 1<<20
}

func verifier(keys *apikey.Service) mcpauth.TokenVerifier {
	return func(ctx context.Context, token string, _ *http.Request) (*mcpauth.TokenInfo, error) {
		u, err := keys.Verify(ctx, token)
		if errors.Is(err, apikey.ErrInvalidKey) {
			return nil, fmt.Errorf("%w: invalid api key", mcpauth.ErrInvalidToken)
		}
		if err != nil {
			log.Printf("mcp: verify api key: %v", err)
			return nil, errors.New("internal error")
		}
		return &mcpauth.TokenInfo{UserID: strconv.FormatInt(u.ID, 10), Expiration: time.Now().Add(time.Hour)}, nil
	}
}

func (h *handler) user(ctx context.Context, req *mcp.CallToolRequest) (auth.User, error) {
	ti := req.Extra.TokenInfo
	if ti == nil {
		return auth.User{}, errors.New("missing token info")
	}
	id, err := strconv.ParseInt(ti.UserID, 10, 64)
	if err != nil {
		return auth.User{}, err
	}
	return h.users(ctx, id)
}

// toolErr turns a service error into a short tool error; internal details are only logged.
func toolErr(tool string, err error) error {
	var ce *pages.ConflictError
	switch {
	case errors.As(err, &ce):
		return fmt.Errorf("conflict: current version is %d; call read and retry", ce.Current)
	case errors.Is(err, pages.ErrInvalid), errors.Is(err, livedata.ErrNotConnected):
		return err
	case errors.Is(err, pages.ErrNotFound):
		return errors.New("not found")
	case errors.Is(err, pages.ErrForbidden):
		return errors.New("forbidden: you need edit access to this page")
	}
	log.Printf("mcp %s: %v", tool, err)
	return errors.New("internal error")
}

func decodeFiles(in []FileIn) ([]pages.File, error) {
	out := make([]pages.File, len(in))
	for i, f := range in {
		switch f.Encoding {
		case "", "utf8":
			out[i] = pages.File{Path: f.Path, Data: []byte(f.Content)}
		case "base64":
			b, err := base64.StdEncoding.Strict().DecodeString(f.Content)
			if err != nil {
				return nil, fmt.Errorf("invalid base64 in %s", f.Path)
			}
			out[i] = pages.File{Path: f.Path, Data: b}
		default:
			return nil, fmt.Errorf("unknown encoding %q for %s; use utf8 or base64", f.Encoding, f.Path)
		}
	}
	return out, nil
}

func (h *handler) out(p pages.Page) PublishOut {
	return PublishOut{ID: p.ID, Version: p.CurrentVersion, URL: h.appOrigin + "/a/" + p.ID}
}

func (h *handler) publish(ctx context.Context, req *mcp.CallToolRequest, in PublishIn) (*mcp.CallToolResult, PublishOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, PublishOut{}, toolErr("publish", err)
	}
	files, err := decodeFiles(in.Files)
	if err != nil {
		return nil, PublishOut{}, err
	}
	p, err := h.svc.Create(ctx, u, in.Title, files)
	if err != nil {
		return nil, PublishOut{}, toolErr("publish", err)
	}
	return nil, h.out(p), nil
}

func (h *handler) update(ctx context.Context, req *mcp.CallToolRequest, in UpdateIn) (*mcp.CallToolResult, PublishOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, PublishOut{}, toolErr("update", err)
	}
	files, err := decodeFiles(in.Files)
	if err != nil {
		return nil, PublishOut{}, err
	}
	p, err := h.svc.NewVersion(ctx, u, in.ID, in.BaseVersion, files, in.Title)
	if err != nil {
		return nil, PublishOut{}, toolErr("update", err)
	}
	return nil, h.out(p), nil
}

func (h *handler) list(ctx context.Context, req *mcp.CallToolRequest, in ListIn) (*mcp.CallToolResult, ListOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, ListOut{}, toolErr("list", err)
	}
	byID := map[string]pages.Page{}
	for _, tab := range []pages.Tab{pages.TabMine, pages.TabShared, pages.TabTeam} {
		ps, err := h.svc.List(ctx, u, pages.ListFilter{Tab: tab, Query: in.Query})
		if err != nil {
			return nil, ListOut{}, toolErr("list", err)
		}
		for _, p := range ps {
			if old, ok := byID[p.ID]; !ok || p.MyRole > old.MyRole {
				byID[p.ID] = p
			}
		}
	}
	merged := slices.SortedFunc(maps.Values(byID), func(a, b pages.Page) int {
		return cmp.Or(b.UpdatedAt.Compare(a.UpdatedAt), strings.Compare(a.ID, b.ID))
	})
	out := ListOut{Pages: make([]PageOut, 0, len(merged))}
	for _, p := range merged {
		out.Pages = append(out.Pages, PageOut{ID: p.ID, Title: p.Title, Owner: p.OwnerEmail, Role: p.MyRole.String(),
			Version: p.CurrentVersion, UpdatedAt: p.UpdatedAt.UTC().Format(time.RFC3339)})
	}
	return nil, out, nil
}

func (h *handler) read(ctx context.Context, req *mcp.CallToolRequest, in ReadIn) (*mcp.CallToolResult, ReadOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, ReadOut{}, toolErr("read", err)
	}
	p, err := h.svc.Get(ctx, u, in.ID)
	if err != nil {
		return nil, ReadOut{}, toolErr("read", err)
	}
	version := cmp.Or(in.Version, p.CurrentVersion)
	files, err := h.svc.ReadFiles(ctx, u, in.ID, version)
	if err != nil {
		return nil, ReadOut{}, toolErr("read", err)
	}
	var srcs []livedata.Source
	// Trashed pages stay readable but serve no data.
	if p.DeletedAt == nil {
		if srcs, err = h.data.Sources(ctx, u, in.ID); err != nil {
			return nil, ReadOut{}, toolErr("read", err)
		}
	}
	out := ReadOut{Version: version, Files: make([]FileOut, 0, len(files)), DataSources: make([]string, 0, len(srcs))}
	for _, s := range srcs {
		out.DataSources = append(out.DataSources, s.Name)
	}
	for _, f := range files {
		fo := FileOut{Path: f.Path, Size: len(f.Data), Binary: !isText(f)}
		if !fo.Binary {
			fo.Content = string(f.Data)
		}
		out.Files = append(out.Files, fo)
	}
	return nil, out, nil
}

func (h *handler) setDataSources(ctx context.Context, req *mcp.CallToolRequest, in SetDataSourcesIn) (*mcp.CallToolResult, SetDataSourcesOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, SetDataSourcesOut{}, toolErr("set_data_sources", err)
	}
	srcIn := make([]livedata.SourceInput, len(in.Sources))
	for i, x := range in.Sources {
		srcIn[i] = livedata.SourceInput{Name: x.Name, Notion: x.Notion, Properties: x.Properties}
	}
	srcs, err := h.data.SetSources(ctx, u, in.PageID, srcIn)
	if errors.Is(err, pages.ErrForbidden) {
		return nil, SetDataSourcesOut{}, errors.New("forbidden: only the page owner can set data sources")
	}
	if err != nil {
		return nil, SetDataSourcesOut{}, toolErr("set_data_sources", err)
	}
	out := SetDataSourcesOut{Sources: make([]SourceOut, 0, len(srcs))}
	for _, s := range srcs {
		out.Sources = append(out.Sources, SourceOut{Name: s.Name, Title: s.Title, DataSourceID: s.DataSourceID, Properties: s.Properties})
	}
	return nil, out, nil
}

func isText(f pages.File) bool {
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(f.Path), "."))
	return textExts[ext] && utf8.Valid(f.Data)
}

// boardErr names the refused ids so Claude can fix just those ops.
func boardErr(tool string, err error) error {
	var refused *live.RefusedError
	var conflict *live.ConflictError
	switch {
	case errors.As(err, &refused) && len(refused.IDs) == 0:
		return fmt.Errorf("refused: %s", refused.Reason)
	case errors.As(err, &refused):
		return fmt.Errorf("refused (%s): %s", strings.Join(refused.IDs, ", "), refused.Reason)
	case errors.As(err, &conflict):
		return fmt.Errorf("conflict on %s: it changed after if_seq; call board_read and retry", conflict.ID)
	case errors.Is(err, live.ErrLimit), errors.Is(err, live.ErrRate):
		return err
	case errors.Is(err, live.ErrNotLive):
		return errors.New("not a whiteboard page: its index.html must load _rt/whiteboard@1.js")
	}
	return toolErr(tool, err)
}

func (h *handler) boardRead(ctx context.Context, req *mcp.CallToolRequest, in BoardReadIn) (*mcp.CallToolResult, BoardReadOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, BoardReadOut{}, toolErr("board_read", err)
	}
	seq, meta, els, online, err := h.boards.Read(ctx, u.ID, in.ID)
	if err != nil {
		return nil, BoardReadOut{}, boardErr("board_read", err)
	}
	out := BoardReadOut{Seq: seq, Meta: map[string]any{}, Elements: make([]map[string]any, 0, len(els)), EditorsOnline: make([]string, 0, len(online))}
	if meta != nil {
		if err := json.Unmarshal(meta, &out.Meta); err != nil {
			return nil, BoardReadOut{}, toolErr("board_read", err)
		}
	}
	for _, r := range els {
		el := map[string]any{}
		if err := json.Unmarshal(r.Data, &el); err != nil {
			return nil, BoardReadOut{}, toolErr("board_read", err)
		}
		el["id"] = r.ID
		out.Elements = append(out.Elements, el)
	}
	for _, a := range online {
		out.EditorsOnline = append(out.EditorsOnline, a.Name)
	}
	return nil, out, nil
}

func (h *handler) boardWrite(ctx context.Context, req *mcp.CallToolRequest, in BoardWriteIn) (*mcp.CallToolResult, BoardWriteOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, BoardWriteOut{}, toolErr("board_write", err)
	}
	ops := make([]live.Op, len(in.Ops))
	for i, o := range in.Ops {
		ops[i] = live.Op{Op: o.Op, Coll: o.Coll, ID: o.ID, IfSeq: o.IfSeq}
		if o.Data != nil {
			if ops[i].Data, err = json.Marshal(o.Data); err != nil {
				return nil, BoardWriteOut{}, fmt.Errorf("invalid data for %s", o.ID)
			}
		}
		if len(o.Fields) > 0 {
			ops[i].Fields = make(map[string]json.RawMessage, len(o.Fields))
			for k, v := range o.Fields {
				if ops[i].Fields[k], err = json.Marshal(v); err != nil {
					return nil, BoardWriteOut{}, fmt.Errorf("invalid field %s for %s", k, o.ID)
				}
			}
		}
	}
	seq, err := h.boards.Write(ctx, u.ID, in.ID, ops)
	if err != nil {
		return nil, BoardWriteOut{}, boardErr("board_write", err)
	}
	return nil, BoardWriteOut{Seq: seq}, nil
}
