// Package mcpserver exposes pages to Claude Code over MCP (streamable HTTP, Bearer API key).
package mcpserver

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/agenda"
	"teampages/internal/apikey"
	"teampages/internal/auth"
	"teampages/internal/automations"
	"teampages/internal/calfeed"
	"teampages/internal/dailyreport"
	"teampages/internal/export"
	"teampages/internal/glossary"
	"teampages/internal/goals"
	"teampages/internal/importer"
	"teampages/internal/live"
	"teampages/internal/live/dashboard"
	livedb "teampages/internal/live/db"
	"teampages/internal/live/design"
	"teampages/internal/live/doc"
	"teampages/internal/live/form"
	"teampages/internal/live/sheet"
	"teampages/internal/live/tasks"
	"teampages/internal/livedata"
	"teampages/internal/notify"
	"teampages/internal/pages"
	"teampages/internal/paths"
	"teampages/internal/teamevents"
	"teampages/internal/templates"
	"teampages/internal/timechoice"
	"teampages/internal/timelog"
	"teampages/internal/timeoff"
	"teampages/internal/webhooks"
)

const boardElements = " meta id board = {v:1, title, order:[ids back to front]};" +
	" elements (x,y = top-left px): shape {kind rect|rounded|ellipse|diamond|pill|triangle|hexagon|star|parallelogram|cylinder|cloud|callout, x, y, w, h, color yellow|peach|pink|green|blue|purple|white or #rrggbb, stroke (outline colour), text}," +
	" container {x, y, w, h, text}, text {x, y, text, size small|body|large|title|huge}, arrow {from, to: id or [x,y], label, headStart/headEnd none|arrow|dot}," +
	" stroke {x, y, points: [dx, dy, ...] relative to x,y, width, color, highlight}, line {x, y, points: [0, 0, dx, dy], color, strokeWidth, lineStyle solid|dashed|dotted, headStart/headEnd none|arrow|dot} (free line or arrow not tied to elements), table {x, y, cols, rows}, image {x, y, w, h, src: data:image/...}; optional on any element: rotation (degrees; shape, text, image), opacity 0.1-1, strokeWidth 0.5-32, lineStyle solid|dashed|dotted, bold, textAlign left|center|right, locked, groups [group ids]; new ids e1, e2, ...."

const boardDiagrams = " Diagrams (all fields optional unless named):" +
	" arrow also takes route orthogonal|straight|curved, points [[x,y],...] waypoints (board px, at most 50), fromSide/toSide top|right|bottom|left," +
	" fromAt/toAt [fx, fy] (0-1 fractions of the end's box), fromRow/toRow (0-based row of a record across its sections, or lane of a pool), label + labelAt 0-1," +
	" headStart/headEnd none|arrow|dot|open|triangle|diamond|diamond-open|circle|circle-open|crow-many|crow-one|crow-zero-many|crow-one-many|crow-zero-one|bar" +
	" (UML: triangle inheritance, diamond composition, diamond-open aggregation, open dependency; ER: crow-one, crow-zero-one, crow-many, crow-zero-many, crow-one-many)," +
	" msg sync|async|return|create (sequence message heads; return/create dashed). Write arrow text as label." +
	" record {x, y, w (220), title, stereotype e.g. «interface», color, sections: [[{text, key pk|fk|pkfk}], ...]} for UML classes (2 sections: attributes, methods) and ER tables (1 section);" +
	" height is computed: 34 + 16 with stereotype + per section 8 + 26 per row; at most 20 sections, 200 rows." +
	" lanes {x, y, w, h, title, orientation horizontal|vertical, lanes: [{title, size (relative weight)}] at most 20, color}: BPMN pool; elements fully inside move with it; put pools, frames and containers first in meta.order." +
	" lifeline {x, y, w (120), h (320), text, kind object|actor, color, activations [[y0, y1], ...] px from the head bottom (head 40, actor 64)};" +
	" messages are arrows from/to lifelines with fromAt/toAt [0.5, fy] (fy = height fraction of the lifeline box), msg, route straight; a self-message adds points [[cx+40, y], [cx+40, y+30]]." +
	" frame {x, y, w, h, text alt|loop|opt|par|..., label (first guard), dividers [y, ...] px from the frame top, guards [text, ...] one per divider}." +
	" Shape kinds with default w x h:" +
	" flow.terminator 140x56, flow.process 140x70, flow.decision 140x100, flow.data 150x70, flow.document 140x80, flow.multi-document 150x90, flow.predefined 150x70," +
	" flow.manual-input 140x70, flow.preparation 150x70, flow.delay 130x70, flow.connector 50x50, flow.offpage 60x70, flow.database 100x110, flow.stored-data 140x70;" +
	" bpmn.event-start, bpmn.event-intermediate, bpmn.event-end 48x48, bpmn.task 140x80, bpmn.subprocess 150x90, bpmn.gateway-exclusive, bpmn.gateway-parallel, bpmn.gateway-inclusive 60x60," +
	" bpmn.data-object 50x66, bpmn.data-store 70x66 (events, gateways and data draw their text under the symbol);" +
	" uml.actor 60x110, uml.usecase 180x80, uml.component 180x90, uml.package 180x110, uml.note 160x90, uml.interface 90x60, uml.node 180x110;" +
	" arch.server, arch.database, arch.queue, arch.cache, arch.loadbalancer, arch.firewall, arch.user, arch.mobile, arch.browser, arch.cloud, arch.storage, arch.api," +
	" arch.container, arch.function, arch.monitor, arch.internet 80x90 (icon with text under it);" +
	" org.card 180x70 with text \"Name\\nRole\" (first line bold), mind.topic-central 200x100, mind.topic 140x44; link org/mind nodes with arrows headEnd none." +
	" Lay out top-down or left-right with 50 px between nodes and 80 between ranks."

const pageNotes = " New pages are private; share them on the web. Pages run sandboxed: no localStorage and no cookies." +
	" Page code can fetch attached Notion data as JSON from `${base}/_data/<name>`, where" +
	" base = location.pathname.split(\"/\").slice(0, 3).join(\"/\"); attach sources first with set_data_sources (owner only)." +
	" Public links get no data." +
	" live@1.js and whiteboard@1.js load ai-bridge@1.js (the in-app AI assistant bridge), theme-swap@1.js (follows the app's light or dark theme), unsent@1.js (gives unsaved text back when the page is locked), remind@1.js (the button that reminds a person of a comment thread) themselves, so pages never include it." +
	" tasks@1.js loads timeline@1.js, timeline@1.css and tasks-timeline@1.js, and db@1.js loads timeline@1.js and timeline@1.css (the shared timeline view), so pages never include them." +
	" doc@1.js loads doc-draft@1.js (private drafts) itself, so pages never include it." +
	" It also loads text-marks@1.js and doc-code@1.js (code blocks), doc-diagram@1.js (diagrams), doc-math@1.js and katex@0.19.1.min.js (formulas), doc-task@1.js (people and days on check blocks), doc-poll@1.js (polls), doc-decision@1.js (decisions) when a document has such a block, and doc-glossary@1.js (glossary terms) for members; pages never include them." +
	" When someone presents a document, doc@1.js loads slides@1.js, doc-present@1.js and doc-present@1.css itself: a slide starts at each level 1 or 2 heading and at each divider." +
	" doc@1.js and sheet@1.js load text-marks@1.js, text-find@1.js, text-find@1.css and doc-find@1.js or sheet-find@1.js (find and replace) themselves, so pages never include them." +
	" attach-viewer@1.js, attach-viewer@1.css, pdfjs@6.5.438.mjs and pdfjs-worker@6.5.438.mjs belong to the attachment viewer, so pages never include them; attach files with attachment_write." +
	" Shared runtimes are served at _rt/ (from root files; `${base}/_rt/` from nested files)." +
	" Docs: _rt/docs@1.css + <script src=\"_rt/docs@1.js\" defer>; content in <article>; adds heading anchors, fills an empty <nav data-toc></nav>, callouts <aside class=\"note|tip|warn\">." +
	" Slides: _rt/slides@1.css + _rt/slides@1.js (defer); <main class=\"deck\"> with one <section> per 1920x1080 slide, <aside class=\"notes\"> hidden; keys ←/→, F, #n." +
	" Dashboards: _rt/d3@7.js (optional), _rt/dash@1.css, then set window.DASH_SOURCES = {name: {rows:[...]} | {csv:\"f.csv\"} | {notion:true} (key = the attached source name, set_data_sources) | {empty:true}}" +
	" before _rt/dash@1.js, which provides the claude.ai dashboard API `dash` (dash.data, dash.loader, dash.calc, dash.draw, dash.params)." +
	" Wrap content in <div id=\"dash-root\">; dash.draw(\"name\", fn) renders into each <div data-draw=\"name\">; dash.data(id) returns {status, data, columns, message}." +
	" Whiteboard: _rt/whiteboard@1.css + <div id=\"board\"></div> + <script src=\"_rt/whiteboard@1.js\" defer>; the board is live and shared, so its content goes through board_read/board_write, not files;" +
	" it loads its own core parts (whiteboard-core-model@1.js, whiteboard-core-geometry@1.js, whiteboard-core-draw@1.js, whiteboard-core-board@1.js, whiteboard-core-ui@1.js, whiteboard-core-gestures@1.js, whiteboard-core-live@1.js), modules (whiteboard-shapes@1.js, whiteboard-lines@1.js, whiteboard-images@1.js, whiteboard-props@1.js, whiteboard-layout@1.js, whiteboard-nav@1.js, whiteboard-library@1.js, whiteboard-stencils@1.js, whiteboard-connectors@1.js, whiteboard-records@1.js, whiteboard-sequence@1.js, whiteboard-diagram-parse@1.js, whiteboard-mermaid@1.js, whiteboard-export@1.js, whiteboard-comments@1.js, whiteboard-follow@1.js, whiteboard-retro@1.js, whiteboard-links@1.js, whiteboard-present@1.js, whiteboard-keys@1.js" +
	" and whiteboard-shapes@1.css, whiteboard-lines@1.css, whiteboard-images@1.css, whiteboard-props@1.css, whiteboard-layout@1.css, whiteboard-nav@1.css, whiteboard-library@1.css, whiteboard-stencils@1.css, whiteboard-connectors@1.css, whiteboard-records@1.css, whiteboard-sequence@1.css, whiteboard-diagram-parse@1.css, whiteboard-mermaid@1.css, whiteboard-export@1.css, whiteboard-comments@1.css, whiteboard-follow@1.css, whiteboard-retro@1.css, whiteboard-links@1.css, whiteboard-present@1.css, whiteboard-keys@1.css), so pages never include them" +
	" (a root board.json {meta, elements:{id:{...}}} seeds an empty board once)." +
	boardElements + boardDiagrams +
	" Lead with a title and short summary, one block per thing people move, at most 4 colours each meaning one thing, about 1500x750 with 24 px gaps (64 where arrows run)." +
	" Tables for point-by-point comparison, time left to right, align centres of what an arrow joins; add new ids to meta.order." +
	" Read before changing a board others edit and write only what changes; never rebuild it." +
	" Sheets: _rt/sheet@1.css + <div id=\"sheet\"></div> + <script src=\"_rt/live@1.js\" defer> + <script src=\"_rt/sheet-engine@1.js\" defer> + <script src=\"_rt/sheet-edit@1.js\" defer> + <script src=\"_rt/sheet-extras@1.js\" defer> + <script src=\"_rt/sheet@1.js\" defer>, in that order;" +
	" the sheet is live and shared, so its content goes through sheet_read/sheet_write, not files" +
	" (a root sheet.json seeds an empty sheet once: {\"tabs\":{\"name\":[[row…]…]}} in tab order, or a sheet_write op list run on a new sheet whose one tab is \"Trang tính 1\";" +
	" without it a new sheet has that tab with 26 columns and 50 rows)." +
	" sheet_write ops are A1-addressed, applied in order and atomically, each with an optional tab name: {set:\"B2\", input, fmt?}," +
	" {set:\"A1\" or \"A1:C2\", inputs:[[…]]}, {clear:\"A1:C9\"}, {format:\"C:C\", fmt}, {width:\"A:B\", px}, {insert_rows|delete_rows|insert_cols|delete_cols:{at, count}}," +
	" {add_tab:name}, {rename_tab:[old, new]}, {delete_tab:name}. Inputs are read as typed: numbers, true/false, text ('=x stays text)," +
	" formulas starting with = in A1 form (A1, $B$2, A1:C9, A:A, 2:2, 'Tab name'!B2); text such as 1.500 reads as 1500 (vi-VN), so send numbers as JSON numbers," +
	" dates as =DATE(y,m,d) or serials with fmt date. fmt = {k: num|cur|pct|date|text, d?: decimals, cur?: VND|USD|EUR}." +
	" Writing past the last row or column grows the sheet; one call may change at most 2,000 records (each touched row, column or tab counts once)." +
	" Functions: SUM, AVERAGE, MIN, MAX, COUNT, COUNTA, COUNTIF, SUMIF, IF, IFERROR, AND, OR, NOT, ROUND, ROUNDUP, ROUNDDOWN, ABS, INT, MOD," +
	" VLOOKUP, XLOOKUP, MATCH, INDEX, CONCAT, LEN, LEFT, RIGHT, MID, UPPER, LOWER, TRIM, TEXT, TODAY, NOW, DATE, YEAR, MONTH, DAY." +
	" Design: _rt/design@1.css + <div id=\"design\"></div> + <script src=\"_rt/live@1.js\" defer> + <script src=\"_rt/design-edit@1.js\" defer> + <script src=\"_rt/design-comments@1.js\" defer> + <script src=\"_rt/design-text@1.js\" defer> + <script src=\"_rt/design@1.js\" defer>, in that order;" +
	" a canvas of HTML artboards (screens, slides, one-pagers) that people move, comment on and edit as text, live and shared, so its content goes through design_read/design_write, not files" +
	" (a root design.json {\"artboards\":[{name, kind?, html, w?, h?, x?, y?, start?}]} seeds an empty design once; without it one blank web artboard)." +
	" kind web 1440x900, mobile 390x844, slide 1920x1080 (decks: presented in order), doc 1200 wide, other." +
	" Each artboard is one complete HTML document, inline CSS and scripts, plain text in text elements;" +
	" prototype links <a href=\"#artboard:Name\"> or data-goto=\"Name\"; start:1 marks the prototype start." +
	" Read open comments with design_read, apply them, then reply and resolve with design_write." +
	" Documents: _rt/doc@1.css + <div id=\"doc\"></div> + <script src=\"_rt/live@1.js\" defer> + <script src=\"_rt/sheet-engine@1.js\" defer> + <script src=\"_rt/doc-edit@1.js\" defer> + <script src=\"_rt/design-comments@1.js\" defer> + <script src=\"_rt/doc@1.js\" defer>, in that order;" +
	" rich text people edit together block by block, so its content goes through doc_read/doc_write, not files (a root doc.json {\"markdown\":\"…\"} seeds it once)." +
	" Docs and boards load _rt/page-embed@1.js themselves for page embeds (doc block {type:\"embed\", page, chart?}, board element {type:\"embed\", x, y, w, h, page}) and [[ page links; pages never include it. Docs also load _rt/doc-shared@1.js for blocks shared from another doc." +
	" Keep a live page's index.html to the runtime tags only (doctype, html/head/body, meta, title, the _rt/ stylesheet, _rt/ scripts and the root div): a shell with any other tag or script or an extra html, svg or xml file, still works but gets no page embeds, [[ page search, AI actions, live dashboard data, database relations, private drafts, PR/MR status or team library." +
	" Task boards: _rt/tasks@1.css + <div id=\"tasks\"></div> + <script src=\"_rt/live@1.js\" defer> + <script src=\"_rt/sheet-engine@1.js\" defer> + <script src=\"_rt/design-comments@1.js\" defer> + <script src=\"_rt/tasks-edit@1.js\" defer> + <script src=\"_rt/tasks@1.js\" defer>, in that order;" +
	" a kanban of columns and cards people edit together, so its content goes through tasks_read/tasks_write, not files" +
	" (a root tasks.json {\"columns\":[{title, color?}], \"labels\":[{name, color}], \"cards\":[{column: index, title, desc?, labels?: [names], checklist?: [texts], due?, estimate?: hours}]} seeds it once)." +
	" Databases: _rt/db@1.css + <div id=\"db\"></div> + <script src=\"_rt/live@1.js\" defer> + <script src=\"_rt/sheet-engine@1.js\" defer> + <script src=\"_rt/doc-edit@1.js\" defer> + <script src=\"_rt/db-edit@1.js\" defer> + <script src=\"_rt/db-body@1.js\" defer> + <script src=\"_rt/db-ui@1.js\" defer> + <script src=\"_rt/db@1.js\" defer>, in that order;" +
	" typed properties, rows with a page body and table/board/calendar/gallery/timeline views, edited through db_read/db_write, not files" +
	" (a root db.json {\"props\":[{name, type, options?: [names]}], \"rows\":[{title, values?: {prop name: value}, body?: markdown}], \"views\":[{name, type, group?, date?: prop name}]} seeds it once)." +
	" Forms: _rt/form@1.css + <div id=\"form\"></div> + <script src=\"_rt/live@1.js\" defer> + <script src=\"_rt/sheet-engine@1.js\" defer> + <script src=\"_rt/form-edit@1.js\" defer> + <script src=\"_rt/form@1.js\" defer>, in that order;" +
	" questions people answer, edited through form_read/form_write, not files (a root form.json {\"title\", \"description\"?, \"confirm\"?, \"public\"?: bool," +
	" \"fields\":[{type, label, help?, required?, options?}]} seeds it once); each form gets a linked sheet page with one row per response (read it with sheet_read)." +
	" Live dashboards (unlike the dash@1.js pages above): _rt/dashboard@1.css + <div id=\"dashboard\"></div> + <script src=\"_rt/live@1.js\" defer> + <script src=\"_rt/sheet-engine@1.js\" defer> + <script src=\"_rt/sheet-extras@1.js\" defer> + <script src=\"_rt/dashboard@1.js\" defer>, in that order;" +
	" cards (number, chart, table, text) on a 12-column grid computed live from sheet ranges and database views with each reader's own access, edited through dashboard_read/dashboard_write, not files" +
	" (a root dashboard.json {\"cards\":[{type, x, y, w, h, title?, text?: inline markdown}]} seeds it once)."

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
	Title    string            `json:"title,omitempty" jsonschema:"page title, 1-200 characters; required unless template is given"`
	Files    []FileIn          `json:"files,omitempty" jsonschema:"all files of the page; index.html at the root is required; omit when template is given"`
	Template string            `json:"template,omitempty" jsonschema:"name of a starter template (see the templates tool) to create the page from instead of files; title then defaults to the template's"`
	Values   map[string]string `json:"values,omitempty" jsonschema:"team templates only: text for each {{placeholder}} the template lists; placeholders left out stay as they are"`
}

type PublishOut struct {
	ID      string `json:"id" jsonschema:"page id"`
	Version int    `json:"version" jsonschema:"version number just created"`
	URL     string `json:"url" jsonschema:"page URL in the web app"`
	DecisionNotes
}

type UpdateIn struct {
	ID          string   `json:"id" jsonschema:"page id"`
	BaseVersion int      `json:"base_version" jsonschema:"the version your changes are based on, from read"`
	Files       []FileIn `json:"files" jsonschema:"the new and changed files; with keep, the complete file set of the new version"`
	Keep        []string `json:"keep,omitempty" jsonschema:"paths of base_version files to carry over unchanged, such as images"`
	Title       *string  `json:"title,omitempty" jsonschema:"new title; omit to keep the current one"`
}

type UpdateOut struct {
	PublishOut
	Removed []string `json:"removed,omitempty" jsonschema:"files of base_version that the new version no longer has, neither sent nor kept"`
}

type DeleteIn struct {
	ID string `json:"id" jsonschema:"page id"`
}

type DeleteOut struct {
	ID      string `json:"id"`
	Trashed bool   `json:"trashed"`
}

type ListIn struct {
	Query       string `json:"query,omitempty" jsonschema:"search words: matches titles, page text, comments, tags and owner names"`
	Trash       bool   `json:"trash,omitempty" jsonschema:"list your trashed pages instead"`
	Kind        string `json:"kind,omitempty" jsonschema:"only this kind: board, sheet, design, doc, tasks, form or plain"`
	Owner       string `json:"owner,omitempty" jsonschema:"only pages owned by this email"`
	Tag         string `json:"tag,omitempty" jsonschema:"only pages with this tag"`
	Folder      int64  `json:"folder,omitempty" jsonschema:"only pages in this folder or its subfolders (ids from folders)"`
	UpdatedFrom string `json:"updated_from,omitempty" jsonschema:"only pages updated on or after this UTC day, YYYY-MM-DD"`
	UpdatedTo   string `json:"updated_to,omitempty" jsonschema:"only pages updated on or before this UTC day, YYYY-MM-DD"`
	Review      string `json:"review,omitempty" jsonschema:"only pages with this review status: draft, pending, changes or approved"`
	Outdated    bool   `json:"outdated,omitempty" jsonschema:"only pages whose review day has come"`
	Locked      bool   `json:"locked,omitempty" jsonschema:"only locked pages"`
	Workspace   int64  `json:"workspace,omitempty" jsonschema:"only pages in this workspace (ids from workspaces)"`
	Parent      string `json:"parent,omitempty" jsonschema:"only the direct subpages of this page"`
	Limit       int    `json:"limit,omitempty" jsonschema:"at most this many pages; omit for the whole list"`
	Cursor      string `json:"cursor,omitempty" jsonschema:"next_cursor of the previous answer, with the same filters"`
}

type PageOut struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Owner       string   `json:"owner" jsonschema:"owner email"`
	Role        string   `json:"role" jsonschema:"your role: owner, edit or view"`
	Version     int      `json:"version" jsonschema:"current version"`
	UpdatedAt   string   `json:"updated_at" jsonschema:"RFC 3339 time"`
	Kind        string   `json:"kind,omitempty" jsonschema:"live kind; omitted for a plain page"`
	Tags        []string `json:"tags,omitempty"`
	FolderID    int64    `json:"folder_id,omitempty"`
	WorkspaceID int64    `json:"workspace_id,omitempty"`
	Outdated    bool     `json:"outdated,omitempty" jsonschema:"its review day has come, so the content may be out of date"`
	Locked      bool     `json:"locked,omitempty" jsonschema:"nobody can change its content until it is unlocked (see lock)"`
}

type ListOut struct {
	Pages      []PageOut `json:"pages"`
	NextCursor string    `json:"next_cursor,omitempty" jsonschema:"set when a limit left pages out"`

	Matches []MatchOut `json:"matches,omitempty" jsonschema:"with a query: attachments and comments on the listed pages found by their own text, at most 20"`
}

type ReadIn struct {
	ID      string `json:"id" jsonschema:"page id"`
	Version int    `json:"version,omitempty" jsonschema:"version to read; 0 or omitted means current"`

	Paths []string `json:"paths,omitempty" jsonschema:"only these files; omit for all"`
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
	Others      []string  `json:"others,omitempty" jsonschema:"with paths: the files left out"`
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
	Threads       []BoardThreadOut `json:"threads" jsonschema:"open comment threads, oldest first, with replies"`
	Retro         *BoardRetroOut   `json:"retro,omitempty" jsonschema:"retro state and vote counts of the current round, when a retro was started"`
}

type BoardOp struct {
	Op     string         `json:"op" jsonschema:"set (whole object), patch (listed fields; null removes one) or delete"`
	Coll   string         `json:"coll" jsonschema:"elements, comments, retro or votes, or meta with id board"`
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

type SheetReadIn struct {
	ID    string `json:"id" jsonschema:"page id of a sheet page"`
	Tab   string `json:"tab,omitempty" jsonschema:"tab name; default the first tab"`
	Range string `json:"range,omitempty" jsonschema:"A1 range such as A1:F40, C:C or 2:5; default A1 to the last cell with content"`
}

type SheetReadOut struct {
	Seq           int64           `json:"seq" jsonschema:"sheet version; pass as if_seq to sheet_write to refuse writing over newer changes"`
	Title         string          `json:"title"`
	Tabs          []sheet.TabInfo `json:"tabs" jsonschema:"every tab in order with its row and column count"`
	Tab           string          `json:"tab" jsonschema:"the tab read"`
	Range         string          `json:"range" jsonschema:"the area read; empty when the tab has no content"`
	Cells         []sheet.CellOut `json:"cells" jsonschema:"cells with content or a number format, row by row"`
	Truncated     bool            `json:"truncated,omitempty" jsonschema:"true when the area was cut to 5,000 cells; read the rest by range"`
	EditorsOnline []string        `json:"editors_online" jsonschema:"names of editors with the sheet open"`

	Objects []sheet.ObjectOut `json:"objects" jsonschema:"charts, dropdown lists and colour rules on every tab, with ids for delete_object"`
}

type SheetWriteIn struct {
	ID    string       `json:"id" jsonschema:"page id of a sheet page"`
	Ops   []sheet.A1Op `json:"ops" jsonschema:"A1-addressed ops, applied in order and atomically"`
	IfSeq *int64       `json:"if_seq,omitempty" jsonschema:"refuse when the sheet changed after this seq (from sheet_read)"`
}

type SheetWriteOut struct {
	Seq int64 `json:"seq" jsonschema:"sheet version after the write"`
}

type handler struct {
	done      context.Context
	svc       *pages.Service
	data      *livedata.Service
	boards    *live.Server
	exp       *export.Service
	notes     *notify.Store
	users     notify.Namer
	appOrigin string
	importer  *importer.Service
	hooks     *webhooks.Service
	cal       *calfeed.Service
	autos     *automations.Service
	team      *templates.Team
	forms     *form.Service
	agenda    *agenda.Service
	glossary  *glossary.Service
	events    *teamevents.Service
	times     *timechoice.Service
	reports   *dailyreport.Service
	timeOff   *timeoff.Service
	hours     *timelog.Service
	goals     *goals.Service
	decisions *doc.DecisionIndex
	paths     *paths.Service
	polls     *doc.Polls
}

// Option adds an optional service to the /mcp handler.
type Option func(*handler)

// WithImporter adds the import tool.
func WithImporter(s *importer.Service) Option { return func(h *handler) { h.importer = s } }

// New returns the /mcp handler; every request must carry a valid API key.
func New(keys *apikey.Service, svc *pages.Service, data *livedata.Service, boards *live.Server, exp *export.Service, notes *notify.Store, users notify.Namer, appOrigin string, opts ...Option) http.Handler {
	h := &handler{svc: svc, data: data, boards: boards, exp: exp, notes: notes, users: users, appOrigin: appOrigin}
	for _, o := range opts {
		o(h)
	}
	srv := mcp.NewServer(&mcp.Implementation{Name: "artifold", Version: "1"}, nil)
	srv.AddReceivingMiddleware(readScope)
	mcp.AddTool(srv, &mcp.Tool{Name: "publish", Description: "Publish a new HTML page from a set of files, or from a starter template by name (list them with templates)." + pageNotes}, h.publish)
	mcp.AddTool(srv, &mcp.Tool{Name: "templates", Description: templatesDesc}, h.templates)
	mcp.AddTool(srv, &mcp.Tool{Name: "update", Description: "Publish a new version of a page you can edit. Send the new and changed files, and list in keep the files to carry over unchanged, such as images; files in neither are dropped and named in removed. On a conflict, call read and retry." + pageNotes}, h.update)
	mcp.AddTool(srv, &mcp.Tool{Name: "delete", Description: "Move a page you own to the trash. It disappears from every list and its public link stops working; the owner can bring it back with restore (or the Trash tab on the web) until it is purged."}, h.delete)
	mcp.AddTool(srv, &mcp.Tool{Name: "list", Description: "List the pages you can view (owned, shared with you, or open to the team), newest first, or best match first with a query; a query also answers matches, the attachments and comments whose own text has the words. Filter by kind, owner, tag, folder and updated days. It answers the whole list unless you pass limit; then next_cursor, when present, is the cursor for the next part, and a page changed meanwhile moves to the front. trash:true lists your trashed pages instead."}, h.list)
	h.addManageTools(srv)
	h.addOrganizeTools(srv)
	h.addTaskTools(srv)
	h.addDBTools(srv)
	h.addFormTools(srv)
	h.addDashboardTools(srv)
	h.addReviewTools(srv)
	h.addHistoryTools(srv)
	h.addSiteTools(srv)
	h.addDiffTools(srv)
	h.addGroupTools(srv)
	h.addAttachmentTools(srv)
	h.addReminderTools(srv)
	mcp.AddTool(srv, &mcp.Tool{Name: "read", Description: "Read the files of a page version. Text files include their content; binary files only their size: carry them over with keep in update. paths reads only the files you name. data_sources lists the attached Notion sources."}, h.read)
	mcp.AddTool(srv, &mcp.Tool{Name: "set_data_sources", Description: "Attach Notion databases to a page you own, replacing its whole list. Connect Notion in Settings first and share each database with the integration. Page code reads each source at <base>/_data/<name>."}, h.setDataSources)
	mcp.AddTool(srv, &mcp.Tool{Name: "board_read", Description: "Read a whiteboard page's live board: meta, elements, open comment threads with replies, and who is editing now. Any member who can view the page may read. Element and comment formats are listed in board_write."}, h.boardRead)
	mcp.AddTool(srv, &mcp.Tool{Name: "board_write", Description: "Change a whiteboard page's live board (edit access needed); people watching see it at once under your name. Send only what changes. Ops are {op: set|patch|delete, coll, id, data|fields, if_seq?}; a null field in patch deletes it." + boardElements + boardDiagrams + boardComments + boardRetro}, h.boardWrite)
	mcp.AddTool(srv, &mcp.Tool{Name: "sheet_read", Description: "Read a sheet page's live cells: input as typed (formulas in A1 form) and the computed value, plus its tabs and who is editing now. Any member who can view the page may read."}, h.sheetRead)
	mcp.AddTool(srv, &mcp.Tool{Name: "sheet_write", Description: "Change a sheet page's live cells with A1-addressed ops (edit access needed); people watching see it at once under your name." +
		" Ops: {set:\"B2\", input, fmt?}, {set:\"A1:C2\", inputs:[[…]]}, {clear:range}, {format:range, fmt}, {width:\"A:B\", px}, {insert_rows|delete_rows|insert_cols|delete_cols:{at, count}}," +
		" {add_tab:name}, {rename_tab:[old, new]}, {delete_tab:name}," +
		" {chart:{type: bar|line|pie, range, at?, w?, h?, title?}}, {validation:{range, list:[…]}}, {cond_format:{range, rule: gt|lt|between|eq|text|scale, value?, value2?, style: red|orange|yellow|green|blue|purple|gray}}," +
		" {delete_object:id} (ids from sheet_read objects), {sort:{range, by: column letter, desc?}} (moves whole rows)," +
		" {name:{name, range}} adds or moves a named range used in formulas ({name:{name, rename}} or {name:{name, delete:true}}; formulas using an old name show #NAME?)," +
		" {protect:{range, members?: user ids}} (page owner only; others' writes there are refused), {pivot:{range with headers, at?, rows?: [col letters], cols?, values: [{col, fn: sum|count|avg|min|max}], title?}}," +
		" FILTER, SORT and UNIQUE spill into the cells below and right (#SPILL! when blocked)," +
		" each with an optional tab. Read first and write only what changes; at most 2,000 record changes per call."}, h.sheetWrite)
	mcp.AddTool(srv, &mcp.Tool{Name: "design_read", Description: designReadDesc}, h.designRead)
	mcp.AddTool(srv, &mcp.Tool{Name: "design_write", Description: designWriteDesc}, h.designWrite)
	mcp.AddTool(srv, &mcp.Tool{Name: "doc_read", Description: docReadDesc}, h.docRead)
	mcp.AddTool(srv, &mcp.Tool{Name: "doc_write", Description: docWriteDesc}, h.docWrite)
	mcp.AddTool(srv, &mcp.Tool{Name: "doc_draft", Description: docDraftDesc}, h.docDraft)
	mcp.AddTool(srv, &mcp.Tool{Name: "export", Description: exportDesc}, h.export)
	if h.hooks != nil {
		h.addWebhookTools(srv)
	}
	if h.autos != nil {
		h.addAutomationTools(srv)
	}
	if h.forms != nil {
		h.addApprovalTools(srv)
		h.addQuizTools(srv)
	}
	if h.agenda != nil {
		h.addAgendaTools(srv)
	}
	if h.glossary != nil {
		h.addGlossaryTools(srv)
	}
	if h.events != nil {
		h.addEventTools(srv)
	}
	if h.times != nil {
		h.addTimeChoiceTools(srv)
	}
	if h.reports != nil {
		h.addDailyReportTools(srv)
	}
	if h.timeOff != nil {
		h.addTimeOffTools(srv)
	}
	if h.hours != nil {
		h.addTimeLogTools(srv)
	}
	if h.goals != nil {
		h.addGoalTools(srv)
	}
	if h.paths != nil {
		h.addPathTools(srv)
	}
	if h.decisions != nil {
		mcp.AddTool(srv, &mcp.Tool{Name: "decisions", Description: decisionsDesc}, h.decisionList)
	}
	bodyCap := max(maxBodyBytes(svc.Limits()), attachmentBodyBytes)
	if h.importer != nil {
		mcp.AddTool(srv, &mcp.Tool{Name: "import", Description: importDesc}, h.importFile)
		bodyCap = max(bodyCap, importBodyBytes)
	}
	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv },
		&mcp.StreamableHTTPOptions{
			MaxRequestBodyBytes: bodyCap,
			SessionTimeout:      sessionIdleTimeout,
			// Safe: every request needs a bearer key, and web.NewServer pins Host to APP_ORIGIN.
			DisableLocalhostProtection: true,
		})
	return endsWith(h.done, mcpauth.RequireBearerToken(verifier(keys), nil)(mcpHandler))
}

// WithDone ends the event streams clients hold open when ctx ends, so that they do not delay a restart.
func WithDone(ctx context.Context) Option { return func(h *handler) { h.done = ctx } }

// endsWith cuts next's GET requests, the event streams, when done ends; a call in progress still finishes.
func endsWith(done context.Context, next http.Handler) http.Handler {
	if done == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			ctx, cancel := context.WithCancel(r.Context())
			defer cancel()
			defer context.AfterFunc(done, cancel)()
			r = r.WithContext(ctx)
		}
		next.ServeHTTP(w, r)
	})
}

// maxBodyBytes fits a full upload as base64 plus JSON overhead, so the service limits decide.
// shortcut: heavily JSON-escaped utf8 text can still hit this cap first; raise it if users report 413s.
func maxBodyBytes(lim pages.Limits) int64 {
	return lim.MaxVersionBytes/3*4 + int64(lim.MaxFiles)*1024 + 1<<20
}

func verifier(keys *apikey.Service) mcpauth.TokenVerifier {
	return func(ctx context.Context, token string, _ *http.Request) (*mcpauth.TokenInfo, error) {
		u, scope, err := keys.Lookup(ctx, token)
		if errors.Is(err, apikey.ErrInvalidKey) || err == nil && scope != apikey.ScopeFull && scope != apikey.ScopeRead {
			return nil, fmt.Errorf("%w: invalid api key", mcpauth.ErrInvalidToken)
		}
		if err != nil {
			log.Printf("mcp: verify api key: %v", err)
			return nil, errors.New("internal error")
		}
		return &mcpauth.TokenInfo{UserID: strconv.FormatInt(u.ID, 10), Scopes: []string{scope}, Expiration: time.Now().Add(time.Hour)}, nil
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
	return h.users.UserByID(ctx, id)
}

// toolErr turns a service error into a short tool error; internal details are only logged.
func toolErr(tool string, err error) error {
	var ce *pages.ConflictError
	var exposed *dashboard.PublicDataError
	switch {
	case errors.As(err, &exposed):
		return fmt.Errorf("needs confirm: %w; tell the user, and if they agree call again with confirm: %q", exposed, exposed.Hash)
	case errors.As(err, &ce):
		return fmt.Errorf("conflict: current version is %d; call read and retry", ce.Current)
	case errors.Is(err, pages.ErrInvalid), errors.Is(err, livedata.ErrNotConnected), errors.Is(err, pages.ErrTooFast), errors.Is(err, pages.ErrCopyBusy):
		return err
	case errors.Is(err, pages.ErrNotFound):
		return errors.New("not found")
	case errors.Is(err, pages.ErrForbidden):
		return errors.New("forbidden: you need edit access to this page")
	case errors.Is(err, pages.ErrLocked):
		return fmt.Errorf("refused: %w", err)
	}
	log.Printf("mcp %s: %v", tool, err)
	OnInternalError(tool)
	return errors.New("internal error")
}

// OnInternalError is told the tool name of every internal tool error; set it once before serving.
var OnInternalError = func(tool string) {}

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
	if _, team := templates.TeamID(in.Template); team && h.team != nil {
		return h.publishTeam(ctx, u, in, len(files))
	}
	title, files, err := templates.Apply(in.Template, in.Title, files)
	if err != nil {
		return nil, PublishOut{}, toolErr("publish", err)
	}
	p, err := h.svc.Create(ctx, u, title, files)
	if err != nil {
		return nil, PublishOut{}, toolErr("publish", err)
	}
	return nil, h.out(p).noting(p, files), nil
}

func (h *handler) update(ctx context.Context, req *mcp.CallToolRequest, in UpdateIn) (*mcp.CallToolResult, UpdateOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, UpdateOut{}, toolErr("update", err)
	}
	files, err := decodeFiles(in.Files)
	if err != nil {
		return nil, UpdateOut{}, err
	}
	if !slices.Contains(in.Keep, "index.html") {
		files = pages.Unwrapped(files)
	}
	base, err := h.svc.ReadFiles(ctx, u, in.ID, in.BaseVersion)
	if err != nil && !errors.Is(err, pages.ErrNotFound) {
		return nil, UpdateOut{}, toolErr("update", err)
	}
	if err == nil {
		if files, err = keepFiles(files, base, in.Keep); err != nil {
			return nil, UpdateOut{}, err
		}
	}
	p, err := h.svc.NewVersion(ctx, u, in.ID, in.BaseVersion, files, in.Title)
	if err != nil {
		return nil, UpdateOut{}, toolErr("update", err)
	}
	out := UpdateOut{PublishOut: h.out(p)}
	for _, f := range base {
		if !hasFile(files, f.Path) {
			out.Removed = append(out.Removed, f.Path)
		}
	}
	if v, err := h.boards.PeekPage(ctx, p); err != nil || v.Seq == 0 {
		out.PublishOut = out.noting(p, files)
	}
	return nil, out, nil
}

func hasFile(files []pages.File, path string) bool {
	return slices.ContainsFunc(files, func(f pages.File) bool { return f.Path == path })
}

// keepFiles adds the kept files of base to those sent.
func keepFiles(sent, base []pages.File, keep []string) ([]pages.File, error) {
	for _, path := range keep {
		i := slices.IndexFunc(base, func(f pages.File) bool { return f.Path == path })
		switch {
		case i < 0:
			return nil, fmt.Errorf("invalid: keep names %q, which base_version does not have; call read for its files", path)
		case hasFile(sent, path):
			return nil, fmt.Errorf("invalid: %q is sent or kept twice", path)
		}
		sent = append(sent, base[i])
	}
	return sent, nil
}

func (h *handler) list(ctx context.Context, req *mcp.CallToolRequest, in ListIn) (*mcp.CallToolResult, ListOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, ListOut{}, toolErr("list", err)
	}
	tab := pages.TabAll
	if in.Trash {
		tab = pages.TabTrash
	}
	f, err := listFilter(in, tab)
	if err != nil {
		return nil, ListOut{}, toolErr("list", err)
	}
	ps, next, err := h.svc.ListPart(ctx, u, f, pages.Part{Limit: in.Limit, After: in.Cursor, IgnorePins: true})
	if err != nil {
		return nil, ListOut{}, toolErr("list", err)
	}
	out := ListOut{Pages: make([]PageOut, 0, len(ps)), NextCursor: next}
	for _, p := range ps {
		out.Pages = append(out.Pages, PageOut{ID: p.ID, Title: p.Title, Owner: p.OwnerEmail, Role: p.MyRole.String(),
			Version: p.CurrentVersion, UpdatedAt: p.UpdatedAt.UTC().Format(time.RFC3339), Kind: p.LiveKind, Tags: p.Tags, FolderID: p.FolderID, WorkspaceID: p.WorkspaceID, Outdated: p.Outdated, Locked: p.LockedAt != nil})
	}
	if in.Cursor == "" {
		ms, err := h.svc.Matches(ctx, u, f, maxMatches)
		if err != nil {
			return nil, ListOut{}, toolErr("list", err)
		}
		out.Matches = matchesOut(h.appOrigin, ms)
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
	for _, path := range in.Paths {
		if !hasFile(files, path) {
			return nil, ReadOut{}, fmt.Errorf("not found: version %d has no file %q", version, path)
		}
	}
	for _, f := range files {
		if len(in.Paths) > 0 && !slices.Contains(in.Paths, f.Path) {
			out.Others = append(out.Others, f.Path)
			continue
		}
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

func (h *handler) delete(ctx context.Context, req *mcp.CallToolRequest, in DeleteIn) (*mcp.CallToolResult, DeleteOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, DeleteOut{}, toolErr("delete", err)
	}
	err = h.svc.Delete(ctx, u, in.ID)
	if errors.Is(err, pages.ErrForbidden) {
		return nil, DeleteOut{}, errors.New("forbidden: only the page owner can delete it")
	}
	if err != nil {
		return nil, DeleteOut{}, toolErr("delete", err)
	}
	return nil, DeleteOut{ID: in.ID, Trashed: true}, nil
}

func isText(f pages.File) bool {
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(f.Path), "."))
	return textExts[ext] && utf8.Valid(f.Data)
}

// liveTools names each live kind and its tools, for errors that point Claude at the right ones.
var liveTools = map[string]struct{ noun, read, write, marker string }{
	live.Board.Name:     {"whiteboard", "board_read", "board_write", live.Board.Marker},
	sheet.Kind.Name:     {"sheet", "sheet_read", "sheet_write", sheet.Kind.Marker},
	design.Kind.Name:    {"design", "design_read", "design_write", design.Kind.Marker},
	doc.Kind.Name:       {"document", "doc_read", "doc_write", doc.Kind.Marker},
	tasks.Kind.Name:     {"task board", "tasks_read", "tasks_write", tasks.Kind.Marker},
	livedb.Kind.Name:    {"database", "db_read", "db_write", livedb.Kind.Marker},
	form.Kind.Name:      {"form", "form_read", "form_write", form.Kind.Marker},
	dashboard.Kind.Name: {"dashboard", "dashboard_read", "dashboard_write", dashboard.Kind.Marker},
}

// liveErr names the refused ids so Claude can fix just those ops; want is the kind the tool works on.
func liveErr(tool, want string, err error) error {
	var refused *live.RefusedError
	var conflict *live.ConflictError
	var notLive *live.NotLiveError
	w := liveTools[want]
	switch {
	case errors.As(err, &refused) && len(refused.IDs) == 0:
		return fmt.Errorf("refused: %s", refused.Reason)
	case errors.As(err, &refused):
		return fmt.Errorf("refused (%s): %s", strings.Join(refused.IDs, ", "), refused.Reason)
	case errors.As(err, &conflict):
		return fmt.Errorf("conflict on %s: it changed after if_seq; call %s and retry", conflict.ID, w.read)
	case errors.Is(err, live.ErrLimit), errors.Is(err, live.ErrRate):
		return err
	case errors.As(err, &notLive):
		if other, ok := liveTools[notLive.Kind]; ok {
			return fmt.Errorf("not a %s page: this page is a %s; use %s and %s", w.noun, other.noun, other.read, other.write)
		}
		return fmt.Errorf("not a %s page: its index.html must load %s", w.noun, w.marker)
	}
	return toolErr(tool, err)
}

func (h *handler) boardRead(ctx context.Context, req *mcp.CallToolRequest, in BoardReadIn) (*mcp.CallToolResult, BoardReadOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, BoardReadOut{}, toolErr("board_read", err)
	}
	v, err := h.boards.View(ctx, u.ID, in.ID, live.Board.Name)
	if err != nil {
		return nil, BoardReadOut{}, liveErr("board_read", live.Board.Name, err)
	}
	online := v.Online
	out := BoardReadOut{Seq: v.Seq, Meta: map[string]any{}, Elements: []map[string]any{}, EditorsOnline: make([]string, 0, len(online)), Threads: openThreads(v.Records), Retro: retroOut(v.Records, u.ID)}
	for _, r := range v.Records {
		if r.Deleted || r.Coll != "meta" || r.ID != "board" {
			continue
		}
		if err := json.Unmarshal(r.Data, &out.Meta); err != nil {
			return nil, BoardReadOut{}, toolErr("board_read", err)
		}
	}
	for _, r := range v.Records {
		if r.Deleted || r.Coll != "elements" {
			continue
		}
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
		return nil, BoardWriteOut{}, liveErr("board_write", live.Board.Name, err)
	}
	return nil, BoardWriteOut{Seq: seq}, nil
}

func (h *handler) sheetRead(ctx context.Context, req *mcp.CallToolRequest, in SheetReadIn) (*mcp.CallToolResult, SheetReadOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, SheetReadOut{}, toolErr("sheet_read", err)
	}
	release, err := sheet.AcquireRead(ctx)
	if err != nil {
		return nil, SheetReadOut{}, err // busy, in Vietnamese
	}
	defer release()
	v, err := h.boards.View(ctx, u.ID, in.ID, sheet.Kind.Name)
	if err != nil {
		return nil, SheetReadOut{}, liveErr("sheet_read", sheet.Kind.Name, err)
	}
	res, err := sheet.Read(ctx, sheet.Load(v.Records), in.Tab, in.Range, time.Now())
	if err != nil {
		return nil, SheetReadOut{}, err // an unknown tab, a bad range or ErrHeavy, already in Vietnamese
	}
	out := SheetReadOut{Seq: v.Seq, Title: v.Page.Title, Tabs: res.Tabs, Tab: res.Tab, Range: res.Range, Cells: res.Cells,
		Truncated: res.Truncated, EditorsOnline: make([]string, 0, len(v.Online)), Objects: res.Objects}
	for _, a := range v.Online {
		out.EditorsOnline = append(out.EditorsOnline, a.Name)
	}
	return nil, out, nil
}

func (h *handler) sheetWrite(ctx context.Context, req *mcp.CallToolRequest, in SheetWriteIn) (*mcp.CallToolResult, SheetWriteOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, SheetWriteOut{}, toolErr("sheet_write", err)
	}
	ids, err := idGen()
	if err != nil {
		return nil, SheetWriteOut{}, toolErr("sheet_write", err)
	}
	seq, err := h.boards.Update(ctx, u.ID, in.ID, sheet.Kind.Name, sheet.MaxWriteOps, func(seq int64, recs []live.Record) ([]live.Op, error) {
		if in.IfSeq != nil && seq > *in.IfSeq {
			return nil, &live.ConflictError{ID: "the sheet"}
		}
		ops, err := sheet.Expand(sheet.Load(recs), in.Ops, ids)
		if err != nil {
			return nil, &live.RefusedError{Reason: err.Error()}
		}
		return ops, nil
	})
	if err != nil {
		return nil, SheetWriteOut{}, liveErr("sheet_write", sheet.Kind.Name, err)
	}
	return nil, SheetWriteOut{Seq: seq}, nil
}

// idGen makes ids for one call: a random prefix, so calls never collide, and a counter.
func idGen() (func() string, error) {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	prefix, n := "m"+hex.EncodeToString(b)+":", 0
	return func() string { n++; return prefix + strconv.Itoa(n) }, nil
}
