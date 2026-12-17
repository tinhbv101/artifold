# Whiteboard drawing features

## Why

The whiteboard (`internal/runtimes/files/whiteboard@1.js`) can place a few preset blocks, notes, text, sections, connector arrows and one fixed pen. The owner wants it to feel like a real drawing board: "càng nhiều càng tốt". All twelve features below were approved.

## Approved features

Batch 1, drawing:
1. Drag to draw shapes at any size (Shift = square/circle).
2. Shape picker: rect, rounded, ellipse, diamond, pill, triangle, hexagon, star, parallelogram, cylinder, cloud, callout.
3. Free lines and arrows between any two points (not attached to elements), Shift snaps to 15°, both ends draggable.
4. Pen width (thin 2, medium 4, thick 8) and colour; highlighter (wide, translucent).
5. Eraser: sweeping over a pen stroke or highlighter deletes it.
6. Images: paste from clipboard, drag-and-drop a file, upload button; large images are downscaled and re-encoded to fit the server's 200 KB `src` limit.

Batch 2, formatting:
7. A properties bar for the current selection: fill and stroke colour, stroke width, line style (solid/dashed/dotted), opacity, font size, bold, text align, arrow heads per end (none/arrow/dot), change shape kind.
8. More palette colours plus a custom colour input (`#rrggbb`).
9. Rotate shapes, text and images (rotation handle; Shift snaps to 15°).

Batch 3, layout and tools:
10. Align (left/center/right/top/middle/bottom) and distribute (horizontal/vertical); group/ungroup and lock/unlock buttons.
11. Snap guides to other elements' edges and centres while dragging; optional grid (toggle) with snap.
12. Zoom to fit, minimap, laser pointer visible to everyone watching (via presence), export the selection (or whole board) to PNG in the browser.

## Constraints

- Everything is stored as board records and syncs live exactly like today; `board_read`/`board_write` over MCP keep working, and every existing board renders unchanged.
- New element fields are optional with today's behaviour as the default: `rotation` (degrees), `opacity` (0.1–1), `strokeWidth`, `lineStyle` (`solid|dashed|dotted`; existing `dash: true` still means dashed), `bold`, `fontSize` (existing `size` keeps working), `headStart`/`headEnd` (`none|arrow|dot`), `highlight` (strokes). New shape kinds extend `kind`. Free lines are a new placed type `line` with `x, y, points` (pairs relative to x,y, like strokes) and optional `headStart/headEnd`.
- Server validator (`internal/live/board.go`): `line` is a placed type with the same point checks as `stroke`; numeric fields are range-checked where the runtime relies on them. Unknown fields still pass.
- Viewers (read-only, public link, thumbnails) render every new field; only editors load editing tools.
- `whiteboard@1.js` is already ~1,900 lines. New features live in separate files `whiteboard-<area>@1.js` (+ optional `whiteboard-<area>@1.css`) loaded by the core next to itself, so pages already published load them without being republished.
- Vietnamese UI copy; keyboard accessible toolbar buttons with aria-labels; touch works (pointer events).
- No new dependencies. No code comments (repository rule), except doc comments already customary.

## Architecture

The core exposes a small plugin API and loads the module files. Modules register tools, element renderers, render decorators, selection panels and gestures. Modules never reach into the core's closures except through this API, and own their files and tests (`internal/runtimes/whiteboard_<area>_test.mjs`).

Modules and owners:
- `shapes`: features 1, 2 (new kinds' geometry for render and hit test), picker UI.
- `lines`: features 3, 4, 5 (line type render + gesture + endpoint handles, pen options, highlighter, eraser) and the `line` validator change in `board.go`.
- `images`: feature 6.
- `props`: features 7, 8, 9 (properties bar, colours, rotation render decorator + handle).
- `layout`: features 10, 11.
- `nav`: feature 12.

## Left to the builders

Exact plugin API names (the seam task defines them), UI layout within the existing toolbar style, image compression steps, minimap size.
