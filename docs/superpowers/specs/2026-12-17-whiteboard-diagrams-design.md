# Whiteboard diagrams (draw.io-style)

## Why

After the drawing tools, the owner wants the whiteboard to draw the diagrams teams make in draw.io, and asked for all of them: flowchart, UML, sequence, ER, architecture/network, BPMN, org chart, mind map, plus better connectors, containers, Mermaid paste and auto-layout. Builds on the plugin API (`docs/superpowers/specs/2026-12-17-whiteboard-plugin-api.md`) and the drawing features (`2026-12-17-whiteboard-drawing-design.md`).

## Non-goals

Importing `.drawio` files; the full AWS/Azure/GCP icon sets; BPMN execution semantics; exact draw.io look. Shapes are original drawings in the board's own style.

## Features

1. **Shape library panel** (editors): a "Thư viện" button opens a searchable panel grouped by category; click places at the view centre, drag drops at the pointer. Categories and shapes:
   - Lưu đồ: terminator, process, decision, data (I/O), document, multi-document, predefined process, manual input, preparation, delay, connector (circle), off-page connector, database, stored data.
   - UML: actor, use case, component, package, note (folded corner), interface (lollipop), node (3D box), class and interface (see records).
   - BPMN: start/intermediate/end event (circle variants), task, sub-process, gateways (exclusive, parallel, inclusive), data object, data store, pool and lanes (see containers).
   - Kiến trúc & mạng: server, database, queue, cache, load balancer, firewall, user, mobile, browser, cloud, storage/bucket, API/gateway, container, function, monitor/laptop, internet/globe.
   - Tổ chức & mind map: org card (name + role), mind-map central topic and branch topic.
2. **Connectors**, extending the core arrow (`type: 'arrow'`):
   - Routing `route: 'orthogonal' | 'straight' | 'curved'` (default orthogonal, today's look).
   - User waypoints `points: [[x,y],…]` (board coordinates); dragging the midpoint handle of a segment adds/moves a waypoint; double-click removes one.
   - Attach anywhere on the outline: `fromAt` / `toAt` = `[fx, fy]` fractions of the target box (0–1); existing `fromSide`/`toSide` keep working.
   - Label on the line: existing `text` drawn at the path middle with a background; `labelAt` (0–1 along the path) optional and draggable.
   - More heads for `headStart`/`headEnd`: `none, arrow, open (V), triangle (hollow, UML inheritance), diamond (filled, composition), diamond-open (aggregation), circle, circle-open, crow-many, crow-one, crow-zero-many, crow-one-many, bar`.
   - Line style/width/colour from the props bar apply as today.
3. **Records** (UML class/interface, ER entity): new type `record` with `x, y, w`, `title`, optional `stereotype` (e.g. «interface»), `sections: [[row, …], …]` (UML: attributes, methods; ER: one section of columns), each row `{ text, key?: 'pk'|'fk'|'pkfk' }`. Height grows with rows (not stored, computed). Editors edit title/rows inline (Enter adds a row, Backspace on empty removes it). Connectors can attach to a specific row via `fromRow`/`toRow` (row index across sections) for ER lines.
4. **Containers**: swimlane/pool `type: 'lanes'` with `x, y, w, h, title, orientation: 'horizontal'|'vertical', lanes: [{ title, size }]`; dropping elements inside makes them move with it (same rule as today's `container`/section). Lane sizes resize by dragging the divider.
5. **Sequence diagrams**: `type: 'lifeline'` with `x, y, w (head width), h (total height), text, kind: 'object'|'actor'`; `activations: [[y0, y1], …]` relative bars. Messages are arrows whose ends attach to lifelines at a height: `fromAt`/`toAt` with `[0.5, fy]` work, plus `msg: 'sync'|'async'|'return'|'create'` choosing heads/dash. Fragment frames `type: 'frame'` with `x, y, w, h, text (alt/loop/opt…), label` and optional `dividers: [y,…]` with guard texts.
6. **Mind map & org chart helpers**: with a mind-map topic or org card selected, Tab adds a child (connected, placed by the layout rule of its kind), Enter adds a sibling.
7. **Mermaid paste**: pasting text that starts with `flowchart`/`graph`, `sequenceDiagram`, `erDiagram` or `classDiagram` (or the same via a "Dán Mermaid" button with a textarea) creates the equivalent editable elements, laid out, selected, one undo step. Unsupported syntax lines are skipped with a toast that counts them.
8. **Auto-layout**: "Sắp xếp" for the selection (or the whole board) with direction top-down / left-right: layered layout for graphs (nodes connected by arrows), tree layout for org/mind maps; one undo step.
9. Claude: MCP `board_write`/`board_read` descriptions document every new type, field, head and stencil kind name so Claude can draw these diagrams directly.

## Formats

- Library shapes are `type: 'shape'` with namespaced kinds: `flow.terminator`, `flow.decision`, `uml.actor`, `bpmn.event-start`, `arch.server`, `org.card`, `mind.topic`, … (lowercase, `[a-z0-9.-]`, at most 40 chars). Unknown kinds keep falling back to rounded. Shapes carry text and colour like any shape; icon-like shapes (arch.*, uml.actor) put the label under the icon.
- All new fields are optional; old boards render unchanged; viewers, public links and thumbnails render everything; only editors see editing UI.
- Server (`internal/live/board.go`): `record`, `lanes`, `lifeline`, `frame` are placed types (need numeric x, y); array fields are type-checked and size-bounded (rows ≤ 200, lanes ≤ 20, waypoints ≤ 50, activations/dividers ≤ 50, strings ≤ 2,000 chars); search text (`BoardText`) includes record titles/rows, lane titles, lifeline and frame text, connector labels.

## Constraints

Same as the drawing spec: plugin modules in their own files, no code comments, Vietnamese UI copy, pointer events, tests first for logic, no new dependencies, nothing committed by agents.

## Module split

- `whiteboard-library@1.js` (+css): library panel, search, place/drag; stencils for Lưu đồ, BPMN shapes, Tổ chức & mind map (feature 1 part, 6).
- `whiteboard-stencils@1.js`: stencils for UML simple shapes and Kiến trúc & mạng, registered into the library's catalogue through the plugin API (feature 1 part).
- `whiteboard-connectors@1.js` (+ core arrow changes): feature 2. Owns the arrow code in `whiteboard@1.js`.
- `whiteboard-records@1.js`: features 3 and 4.
- `whiteboard-sequence@1.js`: feature 5.
- `whiteboard-mermaid@1.js`: features 7 and 8 (wave 2, after the formats exist).
- Integration: feature 9, server validation/search for all new types, browser pass.
