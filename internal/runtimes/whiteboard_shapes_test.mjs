import { test } from 'node:test';
import assert from 'node:assert/strict';
import { bootBoard, hello, drag, walk, moduleSrc, plain, VIEWER } from './testdata/whiteboard.mjs';

const NEW_KINDS = ['triangle', 'hexagon', 'star', 'parallelogram', 'cylinder', 'cloud', 'callout'];
const grabApi = 'window.Whiteboard.register((api) => { window.api = api; });';

function boardWith(elements, me) {
  const env = bootBoard([moduleSrc('shapes'), grabApi]);
  hello(env, elements, me);
  const api = env.window.api;
  api.setView({ x: 0, y: 0, z: 1 });
  return { env, api };
}

function byLabel(env, label) {
  let found = null;
  walk(env.root, (n) => { if (n.attrs?.['aria-label'] === label) found = n; });
  return found;
}

const shape = (kind, extra = {}) => ({ type: 'shape', kind, x: 0, y: 0, w: 100, h: 100, color: 'blue', text: 'Nhãn', ...extra });

test('shapes: every new kind renders its own outline with fill, stroke and label, for viewers too', () => {
  for (const me of [undefined, VIEWER]) {
    const els = Object.fromEntries(NEW_KINDS.map((k) => [k, shape(k)]));
    const { env } = boardWith(els, me);
    for (const k of NEW_KINDS) {
      const n = env.board.nodes.get(k), svg = n.children[0], outline = svg.children[0];
      assert.equal(svg.tagName, 'SVG', k);
      assert.ok(['POLYGON', 'PATH'].includes(outline.tagName), k);
      assert.ok(outline.style.fill && outline.style.fill !== 'none', k);
      assert.ok(outline.style.stroke, k);
      assert.ok(n.kids.some((c) => c.cls?.has('wb-label')), k);
    }
  }
});

test('shapes: polygon kinds hit inside the outline only; cloud and callout hit their box', () => {
  const at = (kind, x, y) => {
    const { api } = boardWith({ s: shape(kind) });
    return api.hitTest(x, y);
  };
  for (const k of NEW_KINDS) assert.equal(at(k, 50, 55), 's', k);
  assert.equal(at('triangle', 3, 5), null);
  assert.equal(at('triangle', 97, 5), null);
  assert.equal(at('hexagon', 2, 2), null);
  assert.equal(at('hexagon', 98, 98), null);
  assert.equal(at('star', 3, 97), null);
  assert.equal(at('star', 50, 3), 's');
  assert.equal(at('parallelogram', 2, 2), null);
  assert.equal(at('parallelogram', 98, 98), null);
  assert.equal(at('cylinder', 2, 2), null);
  assert.equal(at('cylinder', 98, 98), null);
  assert.equal(at('cylinder', 50, 3), 's');
  assert.equal(at('cloud', 2, 2), 's');
  assert.equal(at('callout', 98, 98), 's');
});

test('shapes: the callout label stays in the bubble above its tail', () => {
  const { env } = boardWith({ c: shape('callout') });
  const label = env.board.nodes.get('c').kids.find((c) => c.cls?.has('wb-label'));
  assert.ok(label.cls.has('wb-callout-label'));
});

test('shapes: dragging with the shape tool draws a shape of that size; a click places the default size', () => {
  const { env, api } = boardWith({});
  env.emitDoc('keydown', { key: 'r', target: null, preventDefault() {} });
  assert.equal(env.board.tool, 'block');
  drag(env, [100, 100], [180, 140]);
  let els = Object.values(plain(env.board.state.elements));
  assert.deepEqual(els[0], { type: 'shape', kind: 'rounded', color: 'green', x: 100, y: 100, w: 80, h: 40 });
  assert.equal(env.board.tool, 'select');
  assert.deepEqual(plain(api.selection), Object.keys(env.board.state.elements));
  env.board.undo();
  env.board.setTool('block');
  drag(env, [300, 300], [300, 300]);
  els = Object.values(plain(env.board.state.elements));
  assert.deepEqual(els[0], { type: 'shape', kind: 'rounded', color: 'green', x: 220, y: 260, w: 160, h: 80 });
});

test('shapes: Shift keeps the drawn shape square in the drag direction', () => {
  const { env } = boardWith({});
  env.board.setTool('block');
  drag(env, [200, 200], [120, 170], { shiftKey: true });
  const [el] = Object.values(plain(env.board.state.elements));
  assert.deepEqual([el.x, el.y, el.w, el.h], [120, 120, 80, 80]);
});

test('shapes: the drag shows a preview of the shape and a cancel clears it', () => {
  const { env, api } = boardWith({});
  env.board.setTool('block');
  const base = { pointerId: 1, pointerType: 'mouse', isPrimary: true, button: 0, target: { closest: () => null }, preventDefault() {} };
  env.root.fire('pointerdown', { ...base, clientX: 10, clientY: 10 });
  env.root.fire('pointermove', { ...base, clientX: 90, clientY: 60 });
  assert.equal(api.tmpLayer.children.length, 1);
  env.root.fire('pointercancel', { ...base, type: 'pointercancel' });
  assert.equal(api.tmpLayer.children.length, 0);
  assert.deepEqual(plain(env.board.state.elements || {}), {});
});

test('shapes: the picker lists every kind, picks one for the next drawing and remembers it', () => {
  const { env } = boardWith({});
  const btn = byLabel(env, 'Hình');
  assert.ok(btn);
  assert.equal(byLabel(env, 'Khối'), null);
  const pop = env.find('wb-shape-pick');
  assert.equal(pop.hidden, true);
  btn.fire('click');
  assert.equal(env.board.tool, 'block');
  assert.equal(pop.hidden, false);
  assert.equal(btn.attrs['aria-expanded'], 'true');
  const kinds = pop.kids.map((c) => c.dataset.kind);
  assert.deepEqual(kinds, ['rect', 'rounded', 'ellipse', 'diamond', 'pill', ...NEW_KINDS]);
  assert.ok(pop.kids.every((c) => c.attrs['aria-label'] && c.type === 'button'));
  pop.kids.find((c) => c.dataset.kind === 'star').fire('click');
  assert.equal(pop.hidden, true);
  assert.equal(env.board.tool, 'block');
  drag(env, [100, 100], [200, 200]);
  assert.equal(Object.values(env.board.state.elements)[0].kind, 'star');
  env.emitDoc('keydown', { key: 'r', target: null, preventDefault() {} });
  drag(env, [400, 100], [500, 200]);
  assert.deepEqual(Object.values(env.board.state.elements).map((e) => e.kind), ['star', 'star']);
});

test('shapes: the picker closes on Escape and when another tool is chosen', () => {
  const { env } = boardWith({});
  const btn = byLabel(env, 'Hình'), pop = env.find('wb-shape-pick');
  btn.fire('click');
  env.emitDoc('keydown', { key: 'Escape', target: null, preventDefault() {} });
  assert.equal(pop.hidden, true);
  btn.fire('click');
  env.board.setTool('pen');
  assert.equal(pop.hidden, true);
  assert.equal(btn.attrs['aria-expanded'], 'false');
});

test('shapes: geometry never throws on odd sizes', () => {
  const els = {};
  for (const k of NEW_KINDS) for (const [w, h] of [[0, 0], [1, 1], [-5, 'x'], [3000, 2]]) els[`${k}${w}${h}`] = shape(k, { w, h });
  const { env, api } = boardWith(els);
  assert.equal(env.board.nodes.size, Object.keys(els).length);
  api.hitTest(0, 0);
});
