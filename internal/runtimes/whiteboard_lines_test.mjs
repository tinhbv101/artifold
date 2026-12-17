import { test } from 'node:test';
import assert from 'node:assert/strict';
import { bootBoard, hello, drag, walk, moduleSrc, plain, VIEWER } from './testdata/whiteboard.mjs';

const GRAB = 'window.Whiteboard.register((api) => { window.api = api; });';

function board(elements = {}, me) {
  const env = bootBoard([moduleSrc('lines'), GRAB]);
  hello(env, elements, me);
  env.window.api.setView({ x: 0, y: 0, z: 1 });
  return env;
}

function sweep(env, pts, opts = {}) {
  const base = { pointerId: 1, pointerType: 'mouse', isPrimary: true, button: 0, target: { closest: () => null }, preventDefault() {}, ...opts };
  env.root.fire('pointerdown', { ...base, clientX: pts[0][0], clientY: pts[0][1] });
  for (const [x, y] of pts.slice(1)) env.root.fire('pointermove', { ...base, clientX: x, clientY: y });
  const [x, y] = pts.at(-1);
  env.root.fire('pointerup', { ...base, type: 'pointerup', clientX: x, clientY: y });
}

const created = (env) => Object.values(plain(env.board.state.elements || {}));
const all = (node, cls) => { const out = []; walk(node, (n) => { if (n.cls?.has(cls)) out.push(n); }); return out; };
const button = (env, label) => { let b = null; walk(env.root, (n) => { if (n.attrs?.['aria-label'] === label) b = n; }); return b; };
const key = (env, k) => env.emitDoc('keydown', { key: k, target: null, preventDefault() {} });

test('lines: the line tool draws a free line and selects it', () => {
  const env = board();
  env.board.setTool('line');
  drag(env, [100, 100], [200, 150]);
  const [el] = created(env);
  assert.deepEqual(el, { type: 'line', x: 100, y: 100, points: [0, 0, 100, 50], color: 'ink', strokeWidth: 2 });
  assert.equal(env.board.tool, 'select');
  assert.equal(env.window.api.selection.length, 1);
  env.board.undo();
  assert.deepEqual(created(env), []);
});

test('lines: the free arrow tool sets headEnd arrow; a click without drag creates nothing', () => {
  const env = board();
  env.board.setTool('freearrow');
  drag(env, [10, 10], [10, 10]);
  assert.deepEqual(created(env), []);
  drag(env, [10, 10], [60, 10]);
  assert.equal(created(env)[0].headEnd, 'arrow');
});

test('lines: shift snaps the angle to 15 degrees', () => {
  const env = board();
  env.board.setTool('line');
  drag(env, [0, 0], [100, 8], { shiftKey: true });
  assert.deepEqual(created(env)[0].points, [0, 0, 100.3, 0]);
  env.board.setTool('line');
  drag(env, [0, 0], [100, 30], { shiftKey: true });
  const [, , dx, dy] = created(env)[1].points;
  assert.ok(Math.abs(Math.atan2(dy, dx) * 180 / Math.PI - 15) < 0.1, `${dx},${dy}`);
});

test('lines: a line renders for viewers with heads, width and dash, and hit-tests near its segment', () => {
  const env = board({ l: { type: 'line', x: 100, y: 100, points: [0, 0, 100, 0], headStart: 'dot', headEnd: 'arrow', strokeWidth: 4, lineStyle: 'dashed', color: 'blue' } }, VIEWER);
  const n = env.board.nodes.get('l');
  assert.equal(n.style.left, '0px');
  const svg = n.children[0], [line, dot, arrow] = svg.children;
  assert.equal(line.tagName, 'POLYLINE');
  assert.equal(line.attrs['stroke-width'], 4);
  assert.ok(line.attrs['stroke-dasharray']);
  assert.equal(svg.style.color, '#3a6ea5');
  assert.equal(dot.tagName, 'CIRCLE');
  assert.equal(arrow.tagName, 'POLYGON');
  const api = env.window.api;
  assert.equal(api.hitTest(150, 103), 'l');
  assert.equal(api.hitTest(150, 120), null);
  assert.deepEqual(plain(api.box('l')), { x: 100, y: 100, w: 100, h: 0 });
  assert.equal(button(env, 'Đường thẳng') && env.find('wb-tools').hidden, true);
});

test('lines: malformed lines render without throwing', () => {
  const env = board({ a: { type: 'line', x: 0, y: 0 }, b: { type: 'line', x: 0, y: 0, points: [1, 'x', 2] }, c: { type: 'line', x: 1, y: 1, points: [0, 0, 0, 0], headEnd: 'arrow' } });
  assert.ok(env.board.nodes.get('a'));
  assert.ok(env.board.nodes.get('c'));
  assert.equal(env.window.api.hitTest(500, 500), null);
});

test('lines: both end handles drag the ends in one undo step', () => {
  const env = board({ l: { type: 'line', x: 100, y: 100, points: [0, 0, 100, 0] } });
  env.board.select(['l']);
  const ends = all(env.root, 'wb-line-end');
  assert.equal(ends.length, 2);
  const grab = (k) => ({ target: { closest: (sel) => (sel.includes('.wb-handle') ? k : null) } });
  drag(env, [200, 100], [250, 160], grab(ends[1]));
  assert.deepEqual(plain(env.board.state.elements.l.points), [0, 0, 150, 60]);
  env.board.select(['l']);
  drag(env, [100, 100], [80, 90], grab(all(env.root, 'wb-line-end')[0]));
  const el = plain(env.board.state.elements.l);
  assert.deepEqual([el.x, el.y, el.points], [100, 100, [-20, -10, 150, 60]]);
  env.board.undo();
  assert.deepEqual(plain(env.board.state.elements.l.points), [0, 0, 150, 60]);
  env.board.undo();
  assert.deepEqual(plain(env.board.state.elements.l.points), [0, 0, 100, 0]);
});

test('lines: cancelling an end drag restores only the points and never revives a deleted line', () => {
  const env = board({ l: { type: 'line', x: 100, y: 100, points: [0, 0, 100, 0] } });
  env.board.select(['l']);
  const [, end] = all(env.root, 'wb-line-end');
  const base = { pointerId: 1, pointerType: 'mouse', isPrimary: true, button: 0, preventDefault() {}, target: { closest: (sel) => (sel.includes('.wb-handle') ? end : null) } };
  env.root.fire('pointerdown', { ...base, clientX: 200, clientY: 100 });
  env.root.fire('pointermove', { ...base, clientX: 250, clientY: 160 });
  env.streams.at(-1).emit('batch', { seq: 2, ops: [{ op: 'patch', coll: 'elements', id: 'l', fields: { color: 'blue' } }] });
  env.root.fire('pointercancel', { ...base, type: 'pointercancel' });
  assert.deepEqual(plain(env.board.state.elements.l.points), [0, 0, 100, 0]);
  assert.equal(env.board.state.elements.l.color, 'blue');

  env.board.select(['l']);
  const [, end2] = all(env.root, 'wb-line-end');
  const b2 = { ...base, target: { closest: (sel) => (sel.includes('.wb-handle') ? end2 : null) } };
  env.root.fire('pointerdown', { ...b2, clientX: 200, clientY: 100 });
  env.root.fire('pointermove', { ...b2, clientX: 250, clientY: 160 });
  env.streams.at(-1).emit('batch', { seq: 3, ops: [{ op: 'delete', coll: 'elements', id: 'l' }] });
  env.root.fire('pointercancel', { ...b2, type: 'pointercancel' });
  assert.equal(env.board.state.elements.l, undefined);
});

test('lines: locked lines and multi-selections get no end handles', () => {
  const env = board({ l: { type: 'line', x: 0, y: 0, points: [0, 0, 10, 0], locked: true }, m: { type: 'line', x: 0, y: 50, points: [0, 0, 10, 0] } });
  env.board.select(['l']);
  assert.equal(all(env.root, 'wb-line-end').length, 0);
  env.board.select(['l', 'm']);
  assert.equal(all(env.root, 'wb-line-end').length, 0);
});

test('lines: pen draws with the chosen width and colour', () => {
  const env = board();
  env.board.setTool('pen');
  const panel = env.find('wb-pen-opts');
  assert.equal(panel.hidden, false);
  button(env, 'Nét dày').fire('click');
  button(env, 'Màu xanh lá').fire('click');
  sweep(env, [[10, 10], [30, 20], [60, 40]]);
  const [el] = created(env);
  assert.equal(el.type, 'stroke');
  assert.equal(el.width, 8);
  assert.equal(el.color, 'green');
  assert.equal(el.highlight, undefined);
  assert.equal(env.board.tool, 'pen');
  env.board.setTool('select');
  assert.equal(panel.hidden, true);
});

test('lines: the options panel keeps its buttons and only repaints their state', () => {
  const env = board();
  env.board.setTool('pen');
  const thick = button(env, 'Nét dày');
  thick.fire('click');
  assert.equal(button(env, 'Nét dày'), thick);
  assert.equal(thick.attrs['aria-pressed'], 'true');
  assert.equal(button(env, 'Nét vừa').attrs['aria-pressed'], 'false');
  env.board.setTool('highlighter');
  assert.equal(thick.parentNode.hidden || thick.hidden, true);
  assert.equal(button(env, 'Màu vàng').attrs['aria-pressed'], 'true');
  env.board.setTool('pen');
  assert.equal(Boolean(thick.parentNode.hidden || thick.hidden), false);
});

test('lines: highlighter draws a wide translucent stroke; old strokes keep width 3', () => {
  const env = board({ old: { type: 'stroke', x: 0, y: 0, points: [0, 0, 10, 10] } });
  env.board.setTool('highlighter');
  sweep(env, [[100, 100], [140, 100], [180, 100]]);
  const el = created(env).find((e) => e.highlight);
  assert.equal(el.width, 16);
  const id = Object.keys(env.board.state.elements).find((k) => env.board.state.elements[k].highlight);
  const n = env.board.nodes.get(id);
  assert.equal(n.style.opacity, '0.35');
  assert.equal(n.style.mixBlendMode, 'multiply');
  const old = env.board.nodes.get('old');
  assert.equal(old.children[0].children[0].attrs['stroke-width'], 3);
  assert.equal(old.style.opacity, undefined);
});

test('lines: the eraser deletes touched strokes and lines in one undo step, never other types', () => {
  const env = board({
    s: { type: 'stroke', x: 0, y: 100, points: [0, 0, 300, 0] },
    hl: { type: 'stroke', x: 0, y: 200, points: [0, 0, 300, 0], width: 16, highlight: true },
    l: { type: 'line', x: 150, y: 0, points: [0, 0, 0, 280] },
    far: { type: 'stroke', x: 500, y: 500, points: [0, 0, 10, 0] },
    box: { type: 'shape', x: 40, y: 80, w: 40, h: 160 },
  });
  env.board.setTool('eraser');
  sweep(env, [[60, 60], [60, 300], [200, 300]]);
  assert.deepEqual(Object.keys(env.board.state.elements).sort(), ['box', 'far', 'l']);
  sweep(env, [[100, 250], [200, 250]]);
  assert.deepEqual(Object.keys(env.board.state.elements).sort(), ['box', 'far']);
  env.board.undo();
  assert.deepEqual(Object.keys(env.board.state.elements).sort(), ['box', 'far', 'l']);
  env.board.undo();
  assert.deepEqual(Object.keys(env.board.state.elements).sort(), ['box', 'far', 'hl', 'l', 's']);
});

test('lines: a fast eraser swipe catches strokes between pointer samples', () => {
  const env = board({ s: { type: 'stroke', x: 100, y: 0, points: [0, 0, 0, 10] } });
  env.board.setTool('eraser');
  sweep(env, [[0, 5], [300, 5]]);
  assert.deepEqual(Object.keys(env.board.state.elements), []);
});

test('lines: the eraser reach is the segment distance to the ink, tolerance plus half the width', () => {
  const env = board({ s: { type: 'stroke', x: 100, y: 0, points: [0, 0, 10, 0] }, far: { type: 'line', x: 2000, y: 2000, points: [0, 0, 5, 5] } });
  env.board.setTool('eraser');
  sweep(env, [[0, 10], [300, 10]]);
  assert.deepEqual(Object.keys(env.board.state.elements).sort(), ['far', 's']);
  sweep(env, [[0, 9], [300, 9]]);
  assert.deepEqual(Object.keys(env.board.state.elements), ['far']);
});

test('lines: keys select the tools for editors only', () => {
  const env = board();
  for (const [k, t] of [['l', 'line'], ['a', 'freearrow'], ['p', 'pen'], ['h', 'highlighter'], ['e', 'eraser']]) {
    key(env, k);
    assert.equal(env.board.tool, t);
  }
  const ro = board({}, VIEWER);
  key(ro, 'l');
  assert.equal(ro.board.tool, 'select');
});
