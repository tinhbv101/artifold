import { test } from 'node:test';
import assert from 'node:assert/strict';
import { bootBoard, hello, drag, walk, moduleSrc, plain, VIEWER } from './testdata/whiteboard.mjs';

const grabApi = 'window.Whiteboard.register((api) => { window.api = api; });';

function boardWith(elements, me, extra = []) {
  const env = bootBoard([...extra, moduleSrc('sequence'), grabApi]);
  hello(env, elements, me);
  const api = env.window.api;
  api.setView({ x: 0, y: 0, z: 1 });
  return { env, api };
}

const has = (n, c) => n.cls?.has(c) || String(n.attrs?.class || '').split(' ').includes(c);

function all(env, cls) {
  const out = [];
  walk(env.root, (n) => { if (has(n, cls)) out.push(n); });
  return out;
}

function byLabel(env, label) {
  let found = null;
  walk(env.root, (n) => { if (n.attrs?.['aria-label'] === label) found = n; });
  return found;
}

const onHandle = (knob) => ({ target: { closest: (sel) => (sel.includes('.wb-handle') ? knob : null) } });
const life = (x, extra = {}) => ({ type: 'lifeline', x, y: 0, w: 100, h: 300, text: 'A', ...extra });
const frame = (extra = {}) => ({ type: 'frame', x: 0, y: 0, w: 400, h: 200, text: 'alt', ...extra });
const els = (env) => plain(env.board.state.elements);

test('sequence: lifelines draw a head or stick figure, a dashed line and activation bars, for viewers too', () => {
  for (const me of [undefined, VIEWER]) {
    const { env } = boardWith({ o: life(0, { activations: [[10, 60], [100, 140]] }), a: life(200, { kind: 'actor', text: 'Khách' }) }, me);
    const o = env.board.nodes.get('o'), a = env.board.nodes.get('a');
    let heads = 0, bars = 0, dashed = 0, figure = 0, label = '';
    walk(o, (n) => {
      if (has(n, 'wb-seq-head')) heads++;
      if (has(n, 'wb-seq-bar')) bars++;
      if (has(n, 'wb-seq-life')) dashed++;
    });
    walk(a, (n) => {
      if (has(n, 'wb-seq-actor')) figure++;
      if (has(n, 'wb-seq-text')) label = n.textContent;
    });
    assert.deepEqual([heads, bars, dashed, figure, label], [1, 2, 1, 1, 'Khách']);
    const bar = all(env, 'wb-seq-bar')[0];
    assert.equal(bar.attrs.y, 50);
    assert.equal(bar.attrs.height, 50);
  }
});

test('sequence: a lifeline is grabbed by its head, its line or a bar, not the empty column beside the line', () => {
  const { api } = boardWith({ l: life(0, { activations: [[10, 60]] }) });
  assert.deepEqual(plain(api.box('l')), { x: 0, y: 0, w: 100, h: 300 });
  assert.equal(api.hitTest(5, 20), 'l');
  assert.equal(api.hitTest(52, 250), 'l');
  assert.equal(api.hitTest(10, 250), null);
  assert.equal(api.hitTest(52, 310), null);
});

test('sequence: a frame draws its tag, guard, dividers and guards; it is grabbed by its edge, tag or a divider', () => {
  const { env, api } = boardWith({ f: frame({ label: '[đủ tiền]', dividers: [120], guards: ['[thiếu]'] }) }, VIEWER);
  const texts = [];
  walk(env.board.nodes.get('f'), (n) => { if (has(n, 'wb-seq-ftext')) texts.push(n.textContent); });
  assert.deepEqual(texts, ['alt', '[đủ tiền]', '[thiếu]']);
  assert.equal(all(env, 'wb-seq-divider').length, 1);
  assert.equal(api.hitTest(10, 10), 'f');
  assert.equal(api.hitTest(398, 100), 'f');
  assert.equal(api.hitTest(200, 121), 'f');
  assert.equal(api.hitTest(200, 60), null);
});

test('sequence: moving a frame carries what lies inside it, like a section', () => {
  const { env, api } = boardWith({
    f: frame(),
    s: { type: 'shape', x: 100, y: 50, w: 50, h: 50 },
    out: { type: 'shape', x: 500, y: 50, w: 50, h: 50 },
  });
  api.edit(api.moveOps(['f'], 10, 20));
  assert.deepEqual([els(env).f.x, els(env).s.x, els(env).s.y, els(env).out.x], [10, 110, 70, 500]);
});

test('sequence: the panel adds an activation at the picked height and removes it, one undo step each', () => {
  const { env } = boardWith({ l: life(0) });
  env.board.select(['l']);
  const add = byLabel(env, 'Thêm thanh kích hoạt'), del = byLabel(env, 'Xoá thanh kích hoạt');
  assert.equal(env.find('wb-seq-panel').hidden, false);
  env.emitDoc('pointerdown', { clientX: 50, clientY: 140, target: null });
  add.fire('click');
  assert.deepEqual(els(env).l.activations, [[100, 160]]);
  env.board.undo();
  assert.equal(els(env).l.activations, undefined);
  env.board.redo();
  env.emitDoc('pointerdown', { clientX: 50, clientY: 290, target: null });
  add.fire('click');
  assert.deepEqual(els(env).l.activations, [[100, 160], [250, 260]]);
  env.emitDoc('pointerdown', { clientX: 50, clientY: 150, target: null });
  del.fire('click');
  assert.deepEqual(els(env).l.activations, [[250, 260]]);
  env.board.undo();
  assert.deepEqual(els(env).l.activations, [[100, 160], [250, 260]]);
});

test('sequence: dragging a bar end resizes the activation in one undo step', () => {
  const { env } = boardWith({ l: life(0, { activations: [[10, 60]] }) });
  env.board.select(['l']);
  const ends = all(env, 'wb-seq-bar-end');
  assert.equal(ends.length, 2);
  drag(env, [50, 100], [50, 130], onHandle(ends[1]));
  assert.deepEqual(els(env).l.activations, [[10, 90]]);
  drag(env, [50, 50], [50, 200], onHandle(all(env, 'wb-seq-bar-end')[0]));
  assert.deepEqual(els(env).l.activations, [[80, 90]]);
  env.board.undo();
  assert.deepEqual(els(env).l.activations, [[10, 90]]);
});

test('sequence: dividers drag inside the frame; the panel edits the tag, guards and adds a divider', () => {
  const { env } = boardWith({ f: frame({ dividers: [120], guards: ['[x]'] }) });
  env.board.select(['f']);
  drag(env, [200, 120], [200, 150], onHandle(env.find('wb-seq-divider-end')));
  assert.deepEqual(els(env).f.dividers, [150]);
  drag(env, [200, 150], [200, 900], onHandle(env.find('wb-seq-divider-end')));
  assert.deepEqual(els(env).f.dividers, [190]);
  env.board.undo();
  assert.deepEqual(els(env).f.dividers, [150]);
  const label = byLabel(env, 'Điều kiện nhánh 1');
  label.value = '[ok]';
  label.fire('change');
  const guard = byLabel(env, 'Điều kiện nhánh 2');
  guard.value = '[không]';
  guard.fire('change');
  byLabel(env, 'Thêm nhánh').fire('click');
  const f = els(env).f;
  assert.equal(f.label, '[ok]');
  assert.deepEqual(f.guards, ['[không]', '']);
  assert.deepEqual(f.dividers, [150, 175]);
  byLabel(env, 'Xoá nhánh cuối').fire('click');
  assert.deepEqual([els(env).f.dividers, els(env).f.guards], [[150], ['[không]']]);
});

test('sequence: the message tool links two lifelines at the drag height, or loops back on one', () => {
  const { env } = boardWith({ a: life(0), b: life(300) });
  env.board.setTool('message');
  drag(env, [50, 150], [345, 160]);
  let arrows = Object.values(els(env)).filter((e) => e.type === 'arrow');
  assert.deepEqual(arrows, [{ type: 'arrow', from: 'a', to: 'b', fromAt: [0.5, 0.5], toAt: [0.5, 0.5], msg: 'sync', route: 'straight' }]);
  assert.equal(env.board.tool, 'select');
  env.board.undo();
  env.board.setTool('message');
  drag(env, [50, 60], [52, 60]);
  arrows = Object.values(els(env)).filter((e) => e.type === 'arrow');
  assert.deepEqual(arrows, [{ type: 'arrow', from: 'a', to: 'a', fromAt: [0.5, 0.2], toAt: [0.5, 0.3], msg: 'sync', route: 'straight', points: [[90, 60], [90, 90]] }]);
  env.board.undo();
  env.board.setTool('message');
  drag(env, [200, 150], [345, 150]);
  assert.equal(Object.values(els(env)).filter((e) => e.type === 'arrow').length, 0);
});

test('sequence: double-click text editing works on lifeline heads and frame tags; viewers get no panel', () => {
  const { env } = boardWith({ l: life(0), f: frame({ x: 400 }) });
  env.board.startEdit('l');
  assert.equal(env.board.editing, 'l');
  const ta = env.find('wb-editor');
  ta.value = 'Máy chủ';
  ta.fire('input');
  env.board.finishEdit();
  assert.equal(els(env).l.text, 'Máy chủ');
  env.board.startEdit('f');
  assert.equal(env.board.editing, 'f');
  env.board.finishEdit();
  const ro = boardWith({ l: life(0) }, VIEWER).env;
  ro.board.select(['l']);
  assert.equal(ro.find('wb-seq-panel').hidden, true);
  assert.equal(all(ro, 'wb-seq-bar-end').length, 0);
});

test('sequence: library entries register in either load order', () => {
  const fakeLibrary = 'window.Whiteboard.register((api) => { window.added = []; api.library = { add: (c, items) => window.added.push([c, items]) };'
    + ' for (const [c, items] of (api.libraryQueue || []).splice(0)) api.library.add(c, items); });';
  for (const order of [[fakeLibrary, moduleSrc('sequence')], [moduleSrc('sequence'), fakeLibrary]]) {
    const env = bootBoard(order);
    const added = plain(env.window.added);
    assert.equal(added.length, 1);
    assert.equal(added[0][0], 'UML');
    assert.deepEqual(added[0][1].map((i) => i.name), ['Lifeline', 'Actor (sequence)', 'Khung alt/loop']);
    assert.deepEqual(added[0][1].map((i) => i.el.type), ['lifeline', 'lifeline', 'frame']);
    assert.equal(added[0][1][1].el.kind, 'actor');
  }
});

test('sequence: a guard typed before selecting another frame lands on the frame it was typed for', () => {
  const { env } = boardWith({ f: frame(), g: frame({ x: 500 }) });
  env.board.select(['f']);
  const label = byLabel(env, 'Điều kiện nhánh 1');
  env.board.select(['g']);
  label.value = '[f]';
  label.fire('change');
  assert.deepEqual([els(env).f.label, els(env).g.label], ['[f]', undefined]);
});

test('sequence: with the grid on, the message tool keeps the exact drag height', () => {
  const { env } = boardWith({ a: life(0), b: life(300) }, undefined, [moduleSrc('layout')]);
  env.emitDoc('keydown', { key: "'", target: null, preventDefault() {} });
  assert.equal(env.find('wb-grid').hidden, false);
  env.board.setTool('message');
  drag(env, [50, 141], [345, 141]);
  const arrow = Object.values(els(env)).find((e) => e.type === 'arrow');
  assert.deepEqual([arrow.fromAt, arrow.toAt], [[0.5, 0.47], [0.5, 0.47]]);
});

test('sequence: resizing a lifeline keeps its messages and self-loops at the same pixel height', () => {
  const { env } = boardWith({
    a: life(0), b: life(300),
    m: { type: 'arrow', from: 'a', to: 'b', fromAt: [0.5, 0.5], toAt: [0.5, 0.5], msg: 'sync' },
    s: { type: 'arrow', from: 'a', to: 'a', fromAt: [0.5, 0.2], toAt: [0.5, 0.3], points: [[90, 60], [90, 90]] },
  });
  env.board.select(['a']);
  const knob = env.find('wb-se');
  drag(env, [100, 300], [120, 600], onHandle(knob));
  const e = els(env);
  assert.deepEqual([e.a.w, e.a.h], [120, 600]);
  assert.deepEqual([e.m.fromAt, e.m.toAt], [[0.5, 0.25], [0.5, 0.5]]);
  assert.deepEqual([e.s.fromAt, e.s.toAt], [[0.5, 0.1], [0.5, 0.15]]);
  assert.deepEqual(e.s.points, [[100, 60], [100, 90]]);
});
