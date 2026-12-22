# Whiteboard plugin API

The seam between `whiteboard@1.js` (core) and the feature modules `whiteboard-<area>@1.js`. Spec: `2026-12-17-whiteboard-drawing-design.md`.

## Registering

```js
window.Whiteboard.register((api) => {
  api.addTool({ ... });
  api.addRenderer('line', { ... });
});
```

- `window.Whiteboard.register(fn)` is defined by the core before it loads any module. `fn(api)` runs once the board is built (at once if it already is). A throw inside `fn` is reported with `reportError` and does not stop the board or other modules.
- Register unconditionally, for viewers too. `api.me` is `null` until the first hello; the core hides the toolbar, panels and handles for anyone without edit rights, so modules never check rights at registration time. Check `api.canEdit()` inside key hooks and gestures that edit.
- Use only `api`. Never reach into `window.__wb.board` (that is for tests).

## Load order

1. The page loads `whiteboard@1.js`, the core's bootstrap. At parse time it records its own `<script src>` (`document.currentScript`, else the first `script[src*="whiteboard@1.js"]`) and inserts right after that tag one `<script async=false>` per core part, from the same directory, in this order:
   - `whiteboard-core-model@1.js`: constants, helpers, `applyOps`, `invert`, `Outbox`, z-order, text layout.
   - `whiteboard-core-geometry@1.js`: boxes, arrow routing, hit tests, move and duplicate sets.
   - `whiteboard-core-draw@1.js`: DOM drawing (`drawEl`, built-in elements, decorators).
   - `whiteboard-core-board@1.js`: board state, rendering, view, local edits, flush, selection.
   - `whiteboard-core-ui@1.js`: toolbar, palette, panels, sheets, action bar, text editing.
   - `whiteboard-core-gestures@1.js`: pointer gestures and keys.
   - `whiteboard-core-live@1.js`: presence, connection, module loading, the plugin API, `window.Whiteboard`, `window.__wb`; it runs `init()` last.

   The bootstrap also defines `window.Whiteboard.register` as a queue, so a `register` call made before the parts have run is kept. The parts share internals through `window.__wbCore`, which only the core uses; modules use `api`. Pages include only `whiteboard@1.js`.
2. `init()` builds the DOM and `api`, runs any `register` calls already queued, then appends to `<head>`, for each area in `shapes, lines, images, props, layout, nav, library, stencils, connectors, records, sequence, diagram-parse, mermaid, export, comments, follow, retro, links, present` (19 areas): `<link rel=stylesheet href=".../whiteboard-<area>@1.css">` and `<script async=false src=".../whiteboard-<area>@1.js">`, from the same directory as the core. `async=false` means modules execute in that list order, so decorators run in that order.
3. The stream connects at once, but every stream event (hello, batch, presence) is held until all 38 tags (19 scripts, 19 stylesheets) fire `load` or `error`, or 2 s pass (`MODULE_WAIT_MS`). Then held events replay in order. So the first snapshot, including the thumbnail's final snapshot, renders with every module's renderers and decorators in place. A final hello that arrives while held closes the stream immediately so the server's end of stream never triggers a reconnect.
4. A missing or failing module file only fires `error`; the board renders without it. A module that arrives after the 2 s cap still works: `addRenderer`, `addShape` and `addDecorator` re-render the whole board.
5. Without a detectable core URL (the core inlined or renamed) the bootstrap loads no parts, so no board renders. The node tests run the bootstrap and the parts as one script (`testdata/whiteboard.mjs` `CORE`), so there nothing is loaded and nothing is held.

Every area ships a `.js` and a `.css` file (an empty `.css` is fine; deleting one makes a 404 in the console). Pages never include module files themselves.

## Reading

| Member | Meaning |
|---|---|
| `api.state` | Current board state `{elements, meta}` (server state plus own pending edits). Treat as immutable. Pass it as `before` to `commit`. |
| `api.elements` | `api.state.elements` or `{}`. |
| `api.selection` | Array copy of the selected ids. |
| `api.view` | Copy of `{x, y, z, left, top}`: screen = board * z + (x, y), offset by the board's client rect `left, top`. |
| `api.me` | Hello's `me` (`{id, name, color, canEdit, client}`) or `null`. |
| `api.canEdit()` | `Boolean(me?.canEdit)`. |
| `api.serverNow()` | The server's clock in Unix ms, corrected from the `now` field of every hello and batch; use it for anything the server stamped, such as the retro timer's `ends`. |
| `api.tool` | Active tool id (`select`, `block`, `sticky`, `text`, `section`, `arrow`, `pen`, or a module tool). |
| `api.editing` | Id whose text is being edited, or `null`. |
| `api.peers` | The live `Map(client -> {by, cursor, sel, t, node})` of other editors. Read only. |
| `api.liveFetch(path, init)` | `fetch` of `<live>/_live/<path>` with the viewer's live token, or `null` when there is none (public-link viewers). Send JSON bodies as strings so no CORS preflight is needed. |
| `api.toBoard(clientX, clientY)` | Client px to board px `{x, y}`. |
| `api.box(id)` | Board-px box `{x, y, w, h}` of any element (arrows: bounding box of the route), using measured text sizes; `null` if missing. |
| `api.extent(id)` | `api.box(id)` grown by what the element draws outside it (a shape kind's `outer`, e.g. BPMN labels under the symbol). Fit, export and the minimap use it. |
| `api.hitTest(x, y, inner)` | Topmost element id at board point, or `null`; `inner` also finds a section by its empty inside. |
| `api.root`, `api.world`, `api.tmpLayer` | `#board`; the transformed board-px layer (append your own overlay layers here); the preview layer. |

## Editing

All edits go through the same path as the core's, so the outbox, live sync, conflict handling and undo work unchanged.

| Member | Meaning |
|---|---|
| `api.edit(ops)` | Apply ops locally at once, queue them for the server, re-render touched ids. Ops: `{op:'set', coll:'elements', id, data}`, `{op:'patch', coll:'elements', id, fields}` (a `null` field deletes it), `{op:'delete', coll:'elements', id}`. No-op without edit rights. |
| `api.commit(before, ops)` | Push one undo step: undo restores `before` for the element ops in `ops`. Call after `edit` (or after a drag) with the state taken before the first edit. |
| `api.create(el, back)` | `edit` a new element on top (or at the back when `back`) and return `{id, ops}`; then `commit(before, ops)`. |
| `api.newId()` | A fresh element id (`<client>:<n>`). For multi-element creates; add the ids to order with `api.orderOp(frontIds, backIds)`. |
| `api.orderOp(front, back = [])` | The meta op that puts `front` on top and `back` at the bottom. Include it in the same `edit`. |
| `api.patchOp(id, fields)` | Builds a patch op. |
| `api.moveOps(ids, dx, dy)` | Patch ops that move `ids` like a selection drag: locked ids stay, a section carries what lies inside it and arrow ends pinned inside it. Pass to `edit`, then `commit`. |
| `api.drag(ops)`, `api.flushDrag()`, `api.dropDrag()` | Frame-throttled edits for drags: `drag` replaces the pending ops and applies them next frame; `flushDrag` applies now (call in `end`); `dropDrag` discards (call in `cancel`, then `edit(invert)` yourself if needed). Compute each frame's ops from positions taken at drag start. |
| `api.select(ids, add)` | Replace (or add to) the selection. |
| `api.setTool(id)` | Switch tool. |
| `api.toast(msg)` | Show a 4 s status message (Vietnamese). |
| `api.startEdit(id)`, `api.finishEdit()`, `api.removeSelected()`, `api.duplicate()`, `api.undo()`, `api.redo()` | The core's own commands. |
| `api.setView({x, y, z})`, `api.zoomAt(clientX, clientY, factor)`, `api.fit()` | Move the camera (`z` clamped to 0.1–4). |

## Tools

```js
api.addTool({ id, label, glyph, key, gesture(p0, e) })
```

- `id`: string. Reusing a core id (`block`, `sticky`, `text`, `section`, `arrow`, `pen`) replaces that tool's gesture and relabels its button; never reuse `select`. New ids get a button before the undo/redo separator.
- `label`: Vietnamese, used for `title` and `aria-label`. `glyph`: button text.
- `key` (optional): one lowercase key that selects the tool when no modifier is held and focus is not in a text field.
- Returns the button, so a module can put extra controls next to it.
- `mobile` (optional): `'primary'` keeps the button in the toolbar on phones; `'more'` (the default for new ids) moves it into the "Thêm" sheet. Reusing a core id keeps the core's slot unless `mobile` is given. Core primary: `select`, `block`, `text`, `arrow`, `pen`, undo, and the Thêm button itself.

## Phones

Phone mode is `(pointer:coarse) and (max-width:600px), (pointer:coarse) and (max-height:500px)`; the core then sets `#board.wb-phone`. Desktop and tablets are unchanged.

- `api.isPhone()`: whether phone mode is on.
- `api.addMore(button)`: list a button that lives outside the toolbar (nav, grid) in the Thêm sheet; hide its own bar for editors with `#board.wb-phone:has(>.wb-tools:not([hidden]))`. Thêm rows copy the button's `aria-label`, text and `aria-pressed` when the sheet opens, and a tap calls `button.click()`.
- `api.openSheet(node, close)` / `api.closeSheet(node)`: call when a popup, panel or dialog opens or closes. On phones opening one calls the previous one's `close`, so only one is open; on desktop it only records it. `#board.wb-sheet-open` hides the zoom bar and minimap meanwhile.
- `api.sheetGrip(node, close)`: prepends a drag handle (shown on phones only); pulling it down 48 px calls `close`.
- Selection panels (`addPanel`) form one bottom sheet on phones: it opens from the action bar's "Kiểu" button, or by itself while a non-`select` tool has a panel (pen options), and has its own close button.
- `gesture(p0, e)` is called on pointerdown on the board (not on `.wb-ui`) while this tool is active and the user can edit. `p0` is the board point, `e` the pointer event. Return a gesture object (any member optional):

```js
{
  move(p, e, g) {},        // pointer moved past the slop (3 px mouse, 8 px touch); p in board px
  end(moved, p, e) {},     // pointer released; moved = whether move ever ran
  cancel() {},             // pointercancel, a second finger, or lost edit rights: undo any preview
}
```

`g` is the gesture itself with `sx, sy` (client start) and `moved`. Draw previews with `api.tmp(...nodes)` (replaces the preview layer's children; `api.tmp()` clears it) and `api.drawEl(el)`, which renders any element (including module types, with decorators) as a node in board px. `api.marquee(rect|null)` shows the dashed rectangle. The core does not switch back to `select`; call `api.setTool('select')` when done, as the core's create tools do.

## Element renderers (new `type`)

```js
api.addRenderer(type, { draw(n, el, id), box(el, id, measure), hit(el, x, y, id, measure), line, resizable, color })
```

- `draw(n, el, id)`: fill `n`, an absolutely positioned `div.wb-el` already placed at `left: el.x, top: el.y` (board px). Build with `api.h(tag, cls, parent)` (HTML) and `api.s(tag, attrs, parent)` (SVG); `.wb-el > svg` is `overflow: visible` at the node's origin. To draw in absolute board px (like strokes), set `n.style.left = n.style.top = '0px'`. Never put raw strings into style properties: use `api.colorOf(c, 'fill'|'stroke')`.
- `box(el, id, measure)` (optional): board-px `{x, y, w, h}` used for selection outlines, marquee, fit, section moves and default hit testing. Default: `x, y, w, h` with 160x80 default size.
- `hit(el, x, y, id, measure)` (optional): `true` when board point x,y grabs the element. Default: inside `box`. `api.nearLine(points, x, y, tol)` and `api.strokePoints(el)` help for polylines.
- `line: true`: drawn like a stroke: no connector dots, never an arrow target.
- `container: true`: moving the element carries what lies fully inside its box, like a section (selection drags, `api.moveOps`, align). Used by `frame` and `lanes`.
- `edit: '<field>'`: double-click (or `api.startEdit(id)`) opens the core text editor on that string field; reposition it in the `editor` event.
- `keepAnchors: true`: when the core resize handles resize the element, arrows attached with `fromAt`/`toAt` keep their pixel height (the y fraction is rescaled) and self-loop waypoints only follow the centre. Used by `lifeline`. Without it, self-loop waypoints scale with the box.
- `resizable: true`: shows the four core resize handles (they patch `x, y, w, h`).
- `color: 'fill'|'stroke'`: the core palette offers that colour mode for this type and patches `color`.
- Moving (`x, y` shift), duplicate, delete, undo, z-order and live sync need nothing from the renderer.

## Shape kinds (new `kind` for `type: 'shape'`)

```js
api.addShape(kind, { draw(svg, w, h, el), hit(x, y, w, h, el), inset, outer(el, box) })
```

- `draw` appends the outline to `svg` (size `w` x `h`, origin top-left) and returns the one element that gets the fill and stroke styles. Leave 1 px for the stroke, as the core kinds do.
- `hit` (optional): local coordinates inside the box; the fifth argument is the element (for label-dependent geometry). Default is the whole box.
- `outer(el, box)` (optional): the board-px area the kind really draws, when it paints outside `x, y, w, h` (a label under the symbol). Only `api.extent`, fit and export use it; hit testing, resizing and connectors keep using the box. Return the box unchanged when nothing sticks out.
- `inset: true`: the label gets the `wb-inset` padding (as ellipse and diamond do).
- Core kinds (`rect, rounded, ellipse, diamond, pill`) cannot be replaced. Unknown kinds still draw as `rounded`.

## Decorators and hit frames

- `api.addDecorator((n, el, id) => {})` runs after every element is drawn (editors, viewers, thumbnails, previews where `id` is `''`), in module load order. Use it for `rotation`, `opacity`, `strokeWidth`, `lineStyle`, `bold`, `fontSize`. It may restyle `n` and its children; it must not edit state. `el` may be any value: check `api.isObj(el)`.
- A throw in `draw` or shape geometry draws that element as an unknown block, and a throwing decorator is skipped for that element (both reported with `reportError`); `box`, `hit` and hit frames still run without isolation, so they must not throw on any stored value.
- `api.addHitFrame((el, id, x, y, measure) => [x2, y2] | undefined)` maps a board point into the element's own unrotated frame before hit testing (rotation). Return `undefined` to leave the point unchanged.

## Selection panels

```js
api.addPanel(node, (ids, tool) => boolean)
```

The core appends `node` to `div.wb-ui.wb-panels` (top centre) and calls `update(ids, tool)` whenever the selection or the tool changes, after the first hello, and after a render that touched a selected id. `node` is shown when `update` returns truthy and the user can edit; the container hides when every panel is hidden. Update the panel's controls inside `update`. Buttons need `type="button"`, a Vietnamese `aria-label`, and `blur()` after click so Space still pans.

## Handles

```js
api.addHandles((ids, add) => { add(x, y, gesture, cls) })
```

Called on every selection render while the user can edit, the tool is `select` and no text is being edited. `add` places a `div.wb-handle` (plus `cls`) at board px `x, y`, sized to stay constant on screen; pointerdown on it starts `gesture(p0, e)` (same object shape as tools). Use for line end points and the rotation knob.

## Arrow heads

Core `arrow` and `line` elements both use `headStart`/`headEnd` (`none|arrow|dot`). For arrows, a missing field falls back to the legacy `heads: [start, end]` (`circle` = dot) or `head` (`both|none`), else start none, end arrow. Head nodes carry the `wb-head-fill` class so line-style decorators leave them undashed.

Arrows also take `none, arrow, open, triangle, diamond, diamond-open, circle, circle-open, crow-many, crow-one, crow-zero-many, crow-one-many, crow-zero-one, bar` (`dot` = `circle`), sized by `strokeWidth`. Stroked head parts carry `wb-head-line` (hollow ones also `wb-head-hollow`, filled with the paper colour); any class containing `wb-head` must be left undashed.

## Connectors

Arrow fields (all optional; without them an arrow routes exactly as before):

- `route`: `orthogonal` (default) | `straight` | `curved`. Curved routes are sampled into the same polyline, so hit tests, boxes and decorators need nothing new.
- `points`: user waypoints `[[x, y], …]` in board px (at most 50, coordinates within ±1,000,000). Moving the whole arrow (selected, duplicated, or both ends moving whole) shifts them; so does moving the one element both ends attach to (self-loops), and resizing it (see `keepAnchors`).
- `fromAt` / `toAt`: `[fx, fy]` fractions (0–1) of the end's box. A point on the outline leaves along that edge's normal; an inside point (lifelines use `[0.5, fy]`) leaves toward the next point. `fromSide` / `toSide` still win for the direction.
- `fromSide` / `toSide`: `top|right|bottom|left` only (the server refuses anything else).
- `label` (falls back to `text`; the label editor opens with `text` and saves it as `label`) at `labelAt` (0–1 of the path length, default 0.5).
- `msg`: `sync` (filled head) | `async` (open head) | `return` / `create` (open head, dashed unless `lineStyle` is set). Explicit `headStart` / `headEnd` win.

API: `api.arrowPoints(el)` is the rendered route of an arrow element (or `null`); `api.pathAt(pts, t)` the point at fraction `t` of a polyline; `api.targetAt(x, y, skip)` the topmost element an arrow end can attach to at a board point (not arrows, strokes or `line` renderers; falls back to any box containing the point). A double-click on a plugin handle (`addHandles`) is left to the handle's gesture; the core does not open the text editor for it.

## Final renders

A thumbnail or export render gets one hello with `final: true` and is captured right after. The core hides its own chrome then; module UI that viewers can see (minimap, export button, grid toggle, laser overlay) must hide itself on `api.on('hello', ({final}) => ...)` when `final` is true.

## Keys

`api.addKey((e) => boolean)` runs on document `keydown` for viewers and editors, after the core skips text fields and handles Space, before the core's own shortcuts. Return `true` to consume the key (the core calls `preventDefault`). Check `api.canEdit()` for editing shortcuts.

## Events

`api.on(name, fn)` returns an unsubscribe function.

| Name | Argument | When |
|---|---|---|
| `select` | ids array | selection changed |
| `render` | ids array | elements were (re)drawn after any edit or stream batch |
| `view` | `{x, y, z, left, top}` | after the camera painted |
| `tool` | tool id | tool changed (also on hello) |
| `hello` | `{final, me, title}` (`title`: the page title, members only, else empty) | a stream hello was applied; a listener added after a hello is called at once with the last one |
| `presence` | the raw presence message | another editor's cursor or selection changed |
| `avatar` | client id | a peer's avatar in the people bar was clicked or activated with Enter/Space |
| `moveend` | `{moved}` | a selection drag ended or was cancelled |
| `editor` | `{id, ta, el}` | the in-place text editor (`ta`, a textarea in board px) was placed or resized for element `id`; restyle it to match decorators (font size, bold, rotation) |

`api.onMove(({dx, dy, ids, boxes, p, e}) => ({dx, dy}) | undefined)` runs on each frame of a selection drag, in registration order, before the core shifts the elements. `ids` are the moving ids, `boxes` a `Map(id -> box at drag start)`. Return an adjusted delta to snap. Clear guides on `moveend`.

`api.onPoint((p, tool, e) => ({x, y}) | undefined)` runs for every board point of a tool gesture (pointerdown, move, up) while the tool is not `select`, in registration order. Return an adjusted point to snap (the grid uses it for every tool except `pen`, `highlighter`, `eraser`, the core `arrow` and the sequence `message` tool, whose height is the message's place in time).

## Presence

`api.setPresence(extra)` merges the fields of `extra` into the fields sent with every presence post until changed (a field set to `null` removes it; `setPresence(null)` removes all) and sends one soon. The server forwards only two extra fields, typed and re-encoded: `laser`, an array of at most 64 `{x, y}` board points (more is a 400), and `view`, `{x, y, z, artboard?, follow?}` (board-px centre of the sender's screen, `|x|, |y|` ≤ 1,000,000, zoom 0.01–10, `artboard` an element id, `follow` the client id being followed; anything else in it is dropped, out of range is a 400); any other field is dropped. Receivers read `p.laser` and `p.view` in the `presence` event. Editors send cursor, selection and the extra fields. Signed-in viewers send presence only while `laser` or `view` is set, and only those fields (the server drops their cursor and selection, same 10/s budget); public-link viewers have no live token and send nothing.

## Helpers

`api.colorOf, api.fontPx, api.strokePoints, api.nearLine, api.dims, api.isObj, api.num, api.str, api.clamp, api.h, api.s, api.FILLS, api.STROKES` are the core's own helpers.

## Tests

A module's tests live in `internal/runtimes/whiteboard_<area>_test.mjs` and use `internal/runtimes/testdata/whiteboard.mjs`:

```js
import { bootBoard, hello, drag, walk, moduleSrc, plain, EDITOR, VIEWER } from './testdata/whiteboard.mjs';

const env = bootBoard([moduleSrc('lines')]);          // core + module on the fake DOM; register runs at once
hello(env, { l: { type: 'line', x: 0, y: 0, points: [0, 0, 50, 0] } });  // snapshot as an editor
env.board.nodes.get('l');                              // rendered node
env.board.setTool('line'); drag(env, [10, 10], [80, 10]); // pointer down, move, up in client px
await env.tick(200);                                   // run timers: flush posts ops to env.posts
env.emitDoc('keydown', { key: 'l', target: null, preventDefault() {} });
```

`env` also has `root`, `find(...classes)`, `streams`, `posts`, `head`, `window`, and `wb` (pure helpers such as `wb.boxOf`, `wb.hitTest`). `bootBoard(srcs, { currentScript: url })` turns the module loader on. `internal/runtimes/whiteboard_plugin_test.mjs` shows each extension point in use.

## Shape library catalogue

The `library` module (`whiteboard-library@1.js`) owns the "Thư viện" panel and adds `api.library` to the shared `api` object. Other modules add their stencils with:

```js
const items = [{ name: 'Máy chủ', en: 'server rack', el: { type: 'shape', kind: 'arch.server', w: 80, h: 90 } }];
if (api.library) api.library.add('Kiến trúc & mạng', items);
else (api.libraryQueue ||= []).push(['Kiến trúc & mạng', items]);
```

- `api.library.add(category, items)`: `category` is the Vietnamese heading. Known headings keep this order whatever the load order: `Lưu đồ`, `UML`, `BPMN`, `Kiến trúc & mạng`, `Tổ chức & mind map`; a new heading goes after them. Adding to an existing heading appends to it.
- Item: `name` (Vietnamese, shown and searched), `en` (optional English words, searched), `el` (the element template; `type` defaults to `shape`; `x, y` are set on placement, centred on `w, h`, default 160x80). Items without a string `name` or an object `el` are skipped. Search folds accents and `đ`, and matches every word against name, `en`, kind and heading.
- `api.libraryQueue`: a module that runs before the library pushes `[category, items]` pairs here; the library drains it when it installs `api.library`. After that, `api.libraryQueue.push(pair)` still works (it calls `add` at once), so either pattern is safe in any load order.
- Clicking an item places it at the view centre (on phones, the centre of the board area above the sheet; if that is under 120 px tall the sheet closes first); dragging drops it at the pointer. Touch: a move under 10 px is a tap; a longer move scrolls the list while the finger stays on the sheet and becomes a drag once it leaves; a 450 ms hold starts a drag at once. Both are one undo step, select the new element and switch to `select`. Editors only.
- Team library (heading `Của nhóm`, first): the list comes from `GET <live>/_live/library` when the panel opens, at most once a minute and again after a save (`{items: [{id, name, author_id, author, created_at, can_delete, preview: [{id, data}]}]}`, newest first). `preview` is made by the server when the item is saved: the first 40 elements with only their geometry, colour and arrow fields (no text, images, rows), arrows whose ends were cut are dropped. The full item comes from `GET <live>/_live/library/item?id=N` (`{id, name, elements}`) on the first insert or drag of that item and is kept for the session. "Lưu vào thư viện nhóm" posts the selection (arrows with an end outside it are dropped; coordinates moved to the group's top-left) to `POST <live>/_live/library` `{name, elements}`; `POST <live>/_live/library/delete` `{id}` removes an item (author or admin). Any signed-in member with a live token may list and add; items are checked with the board validator, at most 200 KB each, 50 per member, 500 items and 20 MB in all; adds and deletes are limited to 5/s and list/item reads to 10/s per user. Inserting makes a fresh copy: new ids; arrow `from`/`to` and `groups` re-pointed (the only id references elements hold; `fromRow`/`toRow` are row indexes and stay; frame, section and lane containment is by geometry and moves with the copy; comments are not copied); one undo step.
- Stencil kinds drawn by the library module: `flow.terminator, flow.process, flow.decision, flow.data, flow.document, flow.multi-document, flow.predefined, flow.manual-input, flow.preparation, flow.delay, flow.connector, flow.offpage, flow.database, flow.stored-data`, `bpmn.event-start, bpmn.event-intermediate, bpmn.event-end, bpmn.task, bpmn.subprocess, bpmn.gateway-exclusive, bpmn.gateway-parallel, bpmn.gateway-inclusive, bpmn.data-object, bpmn.data-store`, `org.card` (first text line is the name, in bold), `mind.topic-central`, `mind.topic`. BPMN events, gateways, data object and data store put their label under the symbol (node class `wb-lib-below`).
- Mind map and org chart helpers: with one `mind.*` topic or `org.card` selected (tool `select`, not editing), Tab adds a child connected by an arrow (`headEnd: 'none'`; mind map: to the right, stacked under the last child; org: below, spread right of the last child) and Enter adds a sibling (a child of the same parent; a root gets an unconnected neighbour). Each is one undo step together with the text typed, and the new element opens in text edit.

## Rows (record rows, lanes)

- Renderer member `rows(el, id)` (optional): array of board-px boxes `{x, y, w, h}`, one per addressable row of the element. Records return one box per row (index across sections); lanes return one box per lane (title band included). Must not throw on any stored value.
- `api.rowBox(id, row)`: board box of row `row` of element `id`, or `null` when the element, its `rows` or that index is missing.
- `api.rowAt(id, x, y)`: index of the row whose box contains board point `x, y`, else `-1`. Use it to set `toRow` when an arrow is dropped on a record.
- Arrows: `fromRow` / `toRow` (integer) on an arrow end that names an element with `rows` routes that end from the row box instead of the element box (core `arrowPoints`). Without an explicit `fromSide` / `toSide`, a row end leaves from the left or right side, whichever faces the other end. An out-of-range row falls back to the whole element.
- Inserting or deleting a record row in the inline editor shifts `fromRow`/`toRow` of attached arrows in the same undo step (an arrow on a deleted row loses its row and side). Removing the last lane clears arrow ends on that lane. Lanes are row targets too: an arrow with `toRow` on a pool attaches to that lane.
- Concurrent row edits: the records module sends row and lane edits as guarded patches. An op may carry a client-only `rebase(latestRecord) -> fields | null` (plus `group`); the outbox re-applies it on the latest server record, sends `if_seq`, and on a `409 {conflict: true}` waits for the newer record, rebases and resends (at most 5 times, then the old drop + toast). `rebase`, `group`, `tries` and `hold` never go on the wire. Two editors changing different rows of one record both keep their change.
- Known limits: undo of a row edit restores the whole `sections`/`lanes` from before, so it can remove another editor's row change made in between; two editors changing the same row at once: the first write wins and the second is dropped without a toast; old clients and MCP still write whole `sections` without `if_seq` and can overwrite a row edit.

## Auto-layout and Mermaid

- `whiteboard-diagram-parse@1.js` holds the pure parsers and the layered/tree layout (`window.__wbDiagram`); `whiteboard-mermaid@1.js` builds elements, owns paste, the "Dán Mermaid" dialog and "Sắp xếp". It does nothing if the parse module failed to load.
- Layered layout inserts dummy nodes for edges that skip ranks; those arrows get `points` through the free slots and explicit `fromSide`/`toSide` along the direction, so they never cross a node. Subgraphs are laid out as blocks (inside first), so a section never covers a node outside it. Nesting is capped at 50, and subgraphs count against the 500-node cap.
- "Sắp xếp" moves sections, frames and pools as one block with everything fully inside them, writes fresh sides on the arrows it lays out (not on row ends), clears stale sides and waypoints on other arrows whose ends moved, and shifts self-loop waypoints with their element.

## Export

- `whiteboard-export@1.js` holds pure functions on `window.__wbExport`: `mermaid(elements, selection, boxOf)` returns `{kind, text}` or `{error}` (flowchart, sequence with notes, frames and activations, ER, class; the selection or the whole board), and `pdf(jpegBytes, w, h, pageW, pageH)` writes a one-page PDF. The nav module builds the "Xuất bảng" menu (PNG, SVG, PDF, Mermaid) and uses them. Text is written with Mermaid entity codes (`#quot;`, `#124;`, `#59;`); the parser decodes `#name;` and `#<decimal>;` codes, so an export re-imports with the same text.
- Known limit: the SVG keeps the board's `foreignObject` HTML text, so it opens in browsers but not in tools such as Inkscape or Illustrator. The PDF is a raster JPEG.

## Follow

- `whiteboard-follow@1.js`: peer avatars (core people bar) carry `data-client`, `role=button` and the label "Theo dõi <tên>"; activating one emits `avatar`. The module then centres the view on that peer's last `view` (zoom clamped to 0.1–4) and keeps doing so on each of their presence posts, showing "Đang theo dõi … · Esc để dừng" with a "Dừng" button. It stops when the user's own view changes (a `view` event that does not match the last applied view), on Escape, on "Dừng", or when the peer leaves or expires.
- Every member sends its `view` (debounced 500 ms, or at once while following or followed), with `follow` set while following. Anyone listed by a peer's `view.follow` sees "Bạn đang được theo dõi".
- The module adds `api.follow` for other modules: `lead` (client being followed or `null`), `start(client)` (follow without toggling), `stop()`, and `present(id|null)`, which adds `artboard: id` to every `view` this member sends until cleared.

## Present

- `whiteboard-present@1.js` owns the "Trình bày" button (all members, also under Thêm on phones), the order panel, the presenting bar and "Gom nhóm bằng AI".
- Frames are elements of type `container` (sections) and `frame`. The order is `meta.board.present` (element ids; the server checks it like `order`), then frames not listed, top to bottom then left to right. Editors reorder with ↑/↓; each move patches `present` only (no undo step).
- Presenting adds `wb-presenting` to `#board` (other `.wb-ui` chrome hidden), asks for full screen on `#board`, and fits each frame (90 % of the board, zoom 0.1–4) with a 450 ms eased camera move: centre linear, zoom geometric; `prefers-reduced-motion` jumps at once. ←/→ (and PageUp/PageDown) step, Esc or "Thoát" or leaving full screen ends.
- Presenter follow: while presenting, the presenter's `view` carries `artboard: <frame id>` (through `api.follow.present`). Every other member who sees a peer's `view.artboard` follows that peer automatically. Stopping (Esc, "Dừng", own pan) opts that member out until the presentation ends; "Theo dõi người trình bày" in the "<tên> đang trình bày" pill rejoins. When the presenter's `view` loses `artboard` (or they leave), followers stop.
- "Gom nhóm bằng AI" (selection panel, editors, two or more selected elements with text, only while `AIBridge.on`): sends `1. text\n2. text…` (at most 200) as AI task `cluster` through the app shell (`AIBridge.ask`, which opens the shell's confirm dialog; nothing is sent without the click there). The reply must hold `{"groups":[{"title","items":[1-based indexes]}]}`: at most 12 groups, titles cut to 60 characters, unknown or repeated indexes dropped, empty groups dropped; anything else toasts and changes nothing. The preview lists each group's notes; "Áp dụng" creates one section per group (row of up to 4, at the selection's top-left), moves the notes into a grid inside, sends the sections to the back, all in one undo step.

## Retro

- `whiteboard-retro@1.js` owns the "Retro" panel (editors), the `vote` tool, vote badges, the shared timer pill, the "Gom nhóm" selection panel, and replaces the core `sticky` tool's gesture (same behaviour, plus `hidden` while "Viết ẩn" is on).
- Data, all in the board's records: `retro/board` `{round, votes (1–20), open, revealed, hide, dur, left, run, ends}` (`ends` in unix ms is stamped by the server whenever `run` starts or `left` changes while running); `votes/u<user id>` `{round, items: {element id: count}}` with `uid` stamped, writable only by that user, accepted only while the round is open and up to `votes` in all. `retro` and `votes` are `Board.Private`. An element's `hidden` is stamped to its creator's user id, can only be set when the element is created, and is removed on reveal; such elements are withheld from public links and renders (`Kind.Withheld`; a public batch gets a delete) and from search text.
- Before reveal each member sees only their own vote counts; after reveal everyone sees totals, never names. Hidden stickies are blurred (and their text editor made read-only) for everyone but their author. Known limits: hidden text and other members' votes still reach every member's browser (it is hiding, not secrecy); the timer compares the server-stamped `ends` against each viewer's own clock, so clock skew shifts what each person sees.

## Comments

- `whiteboard-comments@1.js` owns the `comment` tool (key `c`), pins in `api.world`, thread popovers, the "Bình luận" list button and the @mention picker. Comments live in the board's `comments` collection (`Board.Private`: hidden from public links, renders and history restores), written with `api.edit` and not part of undo.
- On phones the thread and compose popovers open as a bottom sheet through `api.openSheet`, so only one sheet is open at a time.
- Known limit: a thread whose pinned element was deleted has no pin; it stays in the list marked "phần tử đã xoá".

## Language (UI strings)

- Every runtime and plugin file wraps user-facing text in a file-local helper and keeps the Vietnamese text as the source:
  `const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));`
  then `loc('Xoá {0} dòng', n)`. Interpolation is positional (`{0}`, `{1}`) and plural-free; never build a sentence by `+` when the word order could differ in English.
- The English catalog is `internal/i18n/runtime.en.json` (Vietnamese source string → English). `globalThis.TP_I18N` is unset for Vietnamese, so `loc` returns the source text.
- Delivery: when the content host serves an HTML file that loads a runtime (`src="_rt/…"`) to a viewer whose language is English, it inserts `<script src="_rt/i18n.en@1.js"></script>` right after `<head>`. That runtime sets `globalThis.TP_I18N` before any deferred runtime runs. The viewer's language is the member's saved setting (token user) or, for public links and sites, the browser's `Accept-Language`. Uploaded HTML that loads no runtime is never rewritten.
- `internal/i18n` tests fail when a `loc(...)` string has no English entry, when an entry is unused, when placeholders differ, or when a Vietnamese string literal sits outside `loc(...)`. Strings that are data (collation tables, column names matched against user data) stay unwrapped and are allow-listed in `internal/i18n/sources_test.go`.

## Keyboard and themes

- `whiteboard-keys@1.js` makes `#board` one tab stop. With the board focused: Enter picks the first element (or edits the picked one, or places the current tool in the middle), `.` and `,` walk the elements in reading order (Shift adds), arrows move the selection by 10 px (50 with Shift) or pan when nothing is picked. The arrow tool plus Enter joins two picked elements. Selection changes are announced in a status region.
- `api.placeAt(point)` runs the current tool as a click at a board point. `api.inkOn(fill)` gives the text colour for a fill. `api.onPaper(color)` gives a stroke or text colour that sits directly on the board: in dark mode dark colours are lifted, their hue kept. Use `onPaper` for anything not drawn on a fill.
- Colours, shadows and fonts come from `--tp-*` in `internal/runtimes/tokens.css`, which the server puts in front of each runtime's main stylesheet. Exports render inside `.tp-light`.
