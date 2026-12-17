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

1. The page loads `whiteboard@1.js` (core). At parse time it records its own `<script src>` (`document.currentScript`, else the first `script[src*="whiteboard@1.js"]`).
2. `init()` builds the DOM and `api`, runs any `register` calls already queued, then appends to `<head>`, for each area in `shapes, lines, images, props, layout, nav`: `<link rel=stylesheet href=".../whiteboard-<area>@1.css">` and `<script async=false src=".../whiteboard-<area>@1.js">`, from the same directory as the core. `async=false` means modules execute in that list order, so decorators run in that order.
3. The stream connects at once, but every stream event (hello, batch, presence) is held until all 12 tags fire `load` or `error`, or 2 s pass (`MODULE_WAIT_MS`). Then held events replay in order. So the first snapshot, including the thumbnail's final snapshot, renders with every module's renderers and decorators in place. A final hello that arrives while held closes the stream immediately so the server's end of stream never triggers a reconnect.
4. A missing or failing module file only fires `error`; the board renders without it. A module that arrives after the 2 s cap still works: `addRenderer`, `addShape` and `addDecorator` re-render the whole board.
5. Without a detectable core URL (the node tests) nothing is loaded and nothing is held.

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
| `api.tool` | Active tool id (`select`, `block`, `sticky`, `text`, `section`, `arrow`, `pen`, or a module tool). |
| `api.editing` | Id whose text is being edited, or `null`. |
| `api.peers` | The live `Map(client -> {by, cursor, sel, t, node})` of other editors. Read only. |
| `api.toBoard(clientX, clientY)` | Client px to board px `{x, y}`. |
| `api.box(id)` | Board-px box `{x, y, w, h}` of any element (arrows: bounding box of the route), using measured text sizes; `null` if missing. |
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
- `resizable: true`: shows the four core resize handles (they patch `x, y, w, h`).
- `color: 'fill'|'stroke'`: the core palette offers that colour mode for this type and patches `color`.
- Moving (`x, y` shift), duplicate, delete, undo, z-order and live sync need nothing from the renderer.

## Shape kinds (new `kind` for `type: 'shape'`)

```js
api.addShape(kind, { draw(svg, w, h, el), hit(x, y, w, h), inset })
```

- `draw` appends the outline to `svg` (size `w` x `h`, origin top-left) and returns the one element that gets the fill and stroke styles. Leave 1 px for the stroke, as the core kinds do.
- `hit` (optional): local coordinates inside the box; default is the whole box.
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
| `hello` | `{final, me}` | a stream hello was applied; a listener added after a hello is called at once with the last one |
| `presence` | the raw presence message | another editor's cursor or selection changed |
| `moveend` | `{moved}` | a selection drag ended or was cancelled |
| `editor` | `{id, ta, el}` | the in-place text editor (`ta`, a textarea in board px) was placed or resized for element `id`; restyle it to match decorators (font size, bold, rotation) |

`api.onMove(({dx, dy, ids, boxes, p, e}) => ({dx, dy}) | undefined)` runs on each frame of a selection drag, in registration order, before the core shifts the elements. `ids` are the moving ids, `boxes` a `Map(id -> box at drag start)`. Return an adjusted delta to snap. Clear guides on `moveend`.

`api.onPoint((p, tool, e) => ({x, y}) | undefined)` runs for every board point of a tool gesture (pointerdown, move, up) while the tool is not `select`, in registration order. Return an adjusted point to snap (the grid uses it for every tool except `pen`, `highlighter`, `eraser` and the core `arrow`).

## Presence

`api.setPresence(extra)` merges `extra` into every presence post until changed (`null` clears it) and sends one soon. The server forwards only `laser`: an array of at most 64 `{x, y}` board points (more is a 400); any other field is dropped. Receivers read `p.laser` in the `presence` event. Editors send cursor, selection and `extra`. Signed-in viewers send presence only while `extra.laser` is set, and only that field (the server drops their cursor and selection, same 10/s budget); public-link viewers have no live token and send nothing.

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
