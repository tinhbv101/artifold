import { test } from 'node:test';
import assert from 'node:assert/strict';
import { bootBoard, hello, drag, walk, moduleSrc, plain, VIEWER } from './testdata/whiteboard.mjs';

const GRAB = 'window.Whiteboard.register((api) => { window.api = api; });';

function board(elements = {}, me, extra = []) {
  const env = bootBoard([...extra, moduleSrc('connectors'), GRAB]);
  hello(env, elements, me);
  env.api = env.window.api;
  env.api.setView({ x: 0, y: 0, z: 1 });
  return env;
}

const box = (x, y, w = 100, h = 60) => ({ type: 'shape', x, y, w, h });
const all = (node, cls) => { const out = []; walk(node, (n) => { if (n.cls?.has(cls)) out.push(n); }); return out; };
const svgCls = (node, cls) => { const out = []; walk(node, (n) => { if (String(n.attrs?.class || '').includes(cls)) out.push(n); }); return out; };
const tagged = (node, tag) => { const out = []; walk(node, (n) => { if (String(n.tagName).toLowerCase() === tag) out.push(n); }); return out; };
const byLabel = (env, label) => { let b = null; walk(env.root, (n) => { if (!b && n.attrs?.['aria-label'] === label) b = n; }); return b; };
const grab = (k) => ({ target: { closest: (sel) => (sel.includes('.wb-handle') ? k : null) } });
const pts = (env, id) => plain(env.wb.arrowPoints(env.board.state, env.board.state.elements[id]));
const axisAligned = (p) => p.slice(1).every((q, i) => q[0] === p[i][0] || q[1] === p[i][1]);
const near = (a, b, tol = 0.01) => Math.abs(a - b) <= tol;

test('connectors: legacy arrows route and draw heads exactly as before', () => {
  const env = board({ a: box(0, 0), b: box(300, 100), r: { type: 'arrow', from: 'a', to: 'b', fromSide: 'right', toSide: 'top' }, h: { type: 'arrow', from: 'a', to: 'b', heads: ['circle', 'arrow'] }, n: { type: 'arrow', from: 'a', to: 'b', head: 'none' } });
  const els = env.board.state.elements;
  assert.deepEqual(pts(env, 'r'), plain(env.wb.routeArrow({ x: 0, y: 0, w: 100, h: 60 }, { x: 300, y: 100, w: 100, h: 60 }, 'right', 'top')));
  assert.deepEqual(pts(env, 'h'), plain(env.wb.routeArrow({ x: 0, y: 0, w: 100, h: 60 }, { x: 300, y: 100, w: 100, h: 60 })));
  assert.equal(svgCls(env.board.nodes.get('h'), 'wb-head-fill').length, 2);
  assert.equal(tagged(env.board.nodes.get('h'), 'circle').length, 1);
  assert.equal(svgCls(env.board.nodes.get('n'), 'wb-head-fill').length, 0);
  assert.equal(svgCls(env.board.nodes.get('r'), 'wb-head-fill').length, 1);
  assert.equal(els.r.route, undefined);
});

test('connectors: straight route goes through waypoints and clips at the box edge', () => {
  const env = board({ a: box(0, 0), b: box(300, 0), s: { type: 'arrow', from: 'a', to: 'b', route: 'straight', points: [[200, 200]] } });
  const p = pts(env, 's');
  assert.equal(p.length, 3);
  assert.deepEqual(p[1], [200, 200]);
  assert.ok(near(p[0][1], 60) && p[0][0] > 50 && p[0][0] < 100, 'leaves the bottom edge toward the waypoint');
  assert.ok(near(p[2][1], 60) && p[2][0] > 300 && p[2][0] < 350, 'enters the bottom edge of b');
});

test('connectors: orthogonal route with waypoints stays axis-aligned and passes every waypoint', () => {
  const env = board({ a: box(0, 0), b: box(400, 300), o: { type: 'arrow', from: 'a', to: 'b', points: [[200, 100], [250, 200]] } });
  const p = pts(env, 'o');
  assert.ok(axisAligned(p), JSON.stringify(p));
  for (const w of [[200, 100], [250, 200]]) assert.ok(p.some((q) => q[0] === w[0] && q[1] === w[1]));
});

test('connectors: curved route samples a smooth path between the side anchors', () => {
  const env = board({ a: box(0, 0), b: box(300, 200), c: { type: 'arrow', from: 'a', to: 'b', route: 'curved' } });
  const p = pts(env, 'c');
  assert.ok(p.length > 8);
  assert.deepEqual(p[0], [100, 30]);
  assert.deepEqual(p.at(-1), [300, 230]);
  assert.ok(!axisAligned(p));
});

test('connectors: fromAt/toAt attach anywhere on the outline; interior points route by direction', () => {
  const env = board({ a: box(0, 0), b: box(300, 0, 100, 400), m: { type: 'arrow', from: 'a', to: 'b', fromAt: [1, 0.25], toAt: [0.5, 0.5] } });
  const p = pts(env, 'm');
  assert.deepEqual(p[0], [100, 15]);
  assert.deepEqual(p.at(-1), [350, 200]);
  assert.ok(axisAligned(p));
  const w = board({ l1: box(0, 0, 100, 400), l2: box(300, 0, 100, 400), m: { type: 'arrow', from: 'l1', to: 'l2', fromAt: [0.5, 0.5], toAt: [0.5, 0.5], route: 'straight' } });
  assert.deepEqual(pts(w, 'm'), [[50, 200], [350, 200]]);
});

test('connectors: every head kind draws undashed head nodes sized by stroke width', () => {
  const kinds = ['arrow', 'open', 'triangle', 'diamond', 'diamond-open', 'circle', 'circle-open', 'crow-many', 'crow-one', 'crow-zero-many', 'crow-one-many', 'crow-zero-one', 'bar'];
  const SIGN = { arrow: [1, 0, 0], open: [0, 1, 0], triangle: [0, 1, 1], diamond: [1, 0, 0], 'diamond-open': [0, 1, 1], circle: [1, 0, 0], 'circle-open': [0, 1, 1],
    'crow-many': [0, 1, 0], 'crow-one': [0, 2, 0], 'crow-zero-many': [0, 2, 1], 'crow-one-many': [0, 2, 0], 'crow-zero-one': [0, 2, 1], bar: [0, 1, 0] };
  const els = {};
  kinds.forEach((k, i) => { els['k' + i] = { type: 'arrow', from: [0, i * 40], to: [200, i * 40], headEnd: k, strokeWidth: 4 }; });
  const env = board(els);
  kinds.forEach((k, i) => {
    const n = env.board.nodes.get('k' + i), heads = [];
    walk(n, (c) => { if (String(c.attrs?.class || '').includes('wb-head')) heads.push(c); });
    const count = (c) => heads.filter((x) => String(x.attrs.class).includes(c)).length;
    assert.deepEqual([count('wb-head-fill'), count('wb-head-line'), count('wb-head-hollow')], SIGN[k], k);
    for (const c of heads) if (c.attrs['stroke-width'] !== undefined) assert.equal(c.attrs['stroke-width'], 4, k);
  });
  const none = board({ z: { type: 'arrow', from: [0, 0], to: [100, 0], headEnd: 'none' } });
  walk(none.board.nodes.get('z'), (c) => assert.ok(!String(c.attrs?.class || '').includes('wb-head')));
  const dot = board({ d: { type: 'arrow', from: [0, 0], to: [100, 0], headStart: 'dot', headEnd: 'none' } });
  assert.equal(tagged(dot.board.nodes.get('d'), 'circle').length, 1);
});

test('connectors: msg presets pick heads and dashes; explicit fields win', () => {
  const env = board({
    s: { type: 'arrow', from: [0, 0], to: [200, 0], msg: 'sync' },
    r: { type: 'arrow', from: [0, 40], to: [200, 40], msg: 'return' },
    c: { type: 'arrow', from: [0, 80], to: [200, 80], msg: 'create', headEnd: 'diamond' },
  });
  const line = (id) => tagged(env.board.nodes.get(id), 'polyline').find((n) => !String(n.attrs.class || '').includes('wb-head'));
  assert.equal(line('s').attrs['stroke-dasharray'], undefined);
  assert.equal(svgCls(env.board.nodes.get('s'), 'wb-head-fill').length, 1);
  assert.equal(line('r').attrs['stroke-dasharray'], '7 6');
  assert.equal(svgCls(env.board.nodes.get('r'), 'wb-head-line').length, 1);
  assert.equal(svgCls(env.board.nodes.get('r'), 'wb-head-fill').length, 0);
  assert.equal(tagged(env.board.nodes.get('c'), 'polygon').length, 1);
});

test('connectors: the label sits at labelAt along the path, falls back to text', () => {
  const env = board({ a: { type: 'arrow', from: [0, 0], to: [200, 0], label: 'x', labelAt: 0.25 }, b: { type: 'arrow', from: [0, 100], to: [200, 100], text: 'y' } });
  const la = all(env.board.nodes.get('a'), 'wb-arrow-label')[0], lb = all(env.board.nodes.get('b'), 'wb-arrow-label')[0];
  assert.equal(la.style.left, '50px');
  assert.equal(lb.style.left, '100px');
  assert.equal(lb.textContent, 'y');
});

test('connectors: an arrow written with text only opens its label editor with that text and saves it as label', () => {
  const env = board({ b: { type: 'arrow', from: [0, 100], to: [200, 100], text: 'y' } });
  env.board.startEdit('b');
  const ta = env.find('wb-editor');
  assert.equal(ta.value, 'y');
  ta.value = 'yz';
  ta.fire('input');
  env.board.finishEdit();
  const el = plain(env.board.state.elements.b);
  assert.equal(el.label, 'yz');
  assert.equal(el.text, undefined);
});

test('connectors: moving or duplicating a whole arrow shifts its waypoints', () => {
  const env = board({ a: { type: 'arrow', from: [0, 0], to: [100, 100], points: [[50, 0]] } });
  assert.deepEqual(plain(env.wb.shifted(env.board.state.elements.a, 10, 5)), { from: [10, 5], to: [110, 105], points: [[60, 5]] });
  assert.deepEqual(plain(env.wb.shifted({ type: 'arrow', from: 'x', to: 'y', points: [[1, 2]] }, 1, 1)), { points: [[2, 3]] });
  assert.equal(env.wb.shifted({ type: 'arrow', from: 'x', to: 'y' }, 1, 1), null);
  assert.deepEqual(plain(env.wb.shifted(env.board.state.elements.a, 10, 5, ['from'])), { from: [10, 5] });
});

test('connectors: a self-loop moves its waypoints with its element on drag, align and nudge', () => {
  const env = board({ l: box(0, 0), o: box(300, 0), m: { type: 'arrow', from: 'l', to: 'l', fromAt: [0.5, 0.2], toAt: [0.5, 0.6], points: [[90, 10], [90, 40]] } });
  assert.equal(env.wb.moveSet(env.board.state.elements, ['l']).get('m'), null);
  drag(env, [20, 20], [70, 50]);
  assert.deepEqual(plain(env.board.state.elements.m.points), [[140, 40], [140, 70]]);
  const api = env.window.api;
  api.edit(api.moveOps(['l'], 5, 0));
  assert.deepEqual(plain(env.board.state.elements.m.points), [[145, 40], [145, 70]]);
});

test('connectors: resizing an element keeps its self-loop waypoints in the same place relative to it', () => {
  const env = board({ l: box(0, 0, 100, 100), m: { type: 'arrow', from: 'l', to: 'l', points: [[150, 20], [150, 60]] } });
  env.board.select(['l']);
  const knob = env.find('wb-nw');
  drag(env, [0, 0], [-100, 0], { target: { closest: (sel) => (sel.includes('.wb-handle') ? knob : null) } });
  assert.deepEqual(plain(env.board.state.elements.l), { type: 'shape', x: -100, y: 0, w: 200, h: 100 });
  assert.deepEqual(plain(env.board.state.elements.m.points), [[200, 20], [200, 60]]);
  env.board.undo();
  assert.deepEqual(plain(env.board.state.elements.m.points), [[150, 20], [150, 60]]);
});

test('connectors: fromRow/toRow use the renderer rows and route from the facing side', () => {
  const rows = `window.Whiteboard.register((api) => { api.addRenderer('rec', { draw() {}, box: (el) => ({ x: el.x, y: el.y, w: 100, h: 100 }), rows: (el) => [0, 1, 2].map((r) => ({ x: el.x, y: el.y + 20 + r * 20, w: 100, h: 20 })) }); });`;
  const env = board({ r: { type: 'rec', x: 0, y: 0 }, b: box(300, 0), e: { type: 'arrow', from: 'r', to: 'b', fromRow: 2 }, f: { type: 'arrow', from: 'r', to: 'b', fromRow: 9 }, g: { type: 'arrow', from: 'r', to: 'b', fromRow: 1, route: 'curved' } }, undefined, [rows]);
  assert.deepEqual(pts(env, 'e')[0], [100, 70]);
  assert.deepEqual(pts(env, 'f')[0], [100, 50]);
  assert.deepEqual(pts(env, 'g')[0], [100, 50]);
});

test('connectors: outline attach snaps to side middles, else stores fractions', () => {
  const C = board().window.__wbConnectors, b = { x: 0, y: 0, w: 100, h: 50 };
  assert.deepEqual(plain(C.outlineAttach(b, 98, 27, 6)), { side: 'right' });
  assert.deepEqual(plain(C.outlineAttach(b, 90, 10, 6)), { at: [1, 0.2] });
  assert.deepEqual(plain(C.outlineAttach(b, 20, -30, 6)), { at: [0.2, 0] });
  assert.deepEqual(plain(C.outlineAttach(b, 52, 48, 6)), { side: 'bottom' });
  assert.ok(near(C.nearestT([[0, 0], [100, 0], [100, 100]], 100, 50), 0.75));
});

test('connectors: dragging an end onto a shape attaches with toAt in one undo step', () => {
  const env = board({ a: box(0, 0), b: box(300, 0), c: box(300, 300), e: { type: 'arrow', from: 'a', to: 'b' } });
  env.board.select(['e']);
  const ends = all(env.root, 'wb-cend');
  assert.equal(ends.length, 2);
  drag(env, [300, 30], [400, 310], grab(ends[1]));
  let el = plain(env.board.state.elements.e);
  assert.equal(el.to, 'c');
  assert.deepEqual(el.toAt, [1, 0.167]);
  env.board.select(['e']);
  drag(env, [400, 310], [348, 302], grab(all(env.root, 'wb-cend')[1]));
  el = plain(env.board.state.elements.e);
  assert.equal(el.toSide, 'top');
  assert.equal(el.toAt, undefined);
  env.board.select(['e']);
  drag(env, [350, 300], [600, 600], grab(all(env.root, 'wb-cend')[1]));
  assert.deepEqual(plain(env.board.state.elements.e.to), [600, 600]);
  env.board.undo();
  env.board.undo();
  env.board.undo();
  el = plain(env.board.state.elements.e);
  assert.equal(el.to, 'b');
  assert.equal(el.toAt, undefined);
  assert.equal(el.toSide, undefined);
});

test('connectors: midpoint handles add waypoints, waypoint handles move them, a double tap removes one', () => {
  const env = board({ e: { type: 'arrow', from: [0, 0], to: [200, 0], route: 'straight' } });
  env.board.select(['e']);
  const adds = all(env.root, 'wb-wpadd');
  assert.equal(adds.length, 1);
  drag(env, [100, 0], [100, 80], grab(adds[0]));
  assert.deepEqual(plain(env.board.state.elements.e.points), [[100, 80]]);
  env.board.select(['e']);
  assert.equal(all(env.root, 'wb-wpadd').length, 2);
  drag(env, [100, 80], [120, 90], grab(all(env.root, 'wb-wp')[0]));
  assert.deepEqual(plain(env.board.state.elements.e.points), [[120, 90]]);
  env.board.undo();
  assert.deepEqual(plain(env.board.state.elements.e.points), [[100, 80]]);
  env.board.select(['e']);
  const wp = all(env.root, 'wb-wp')[0];
  drag(env, [100, 80], [100, 80], grab(wp));
  drag(env, [100, 80], [100, 80], grab(wp));
  assert.equal(env.board.state.elements.e.points, undefined);
  env.board.undo();
  assert.deepEqual(plain(env.board.state.elements.e.points), [[100, 80]]);
});

test('connectors: the label handle drags labelAt along the path', () => {
  const env = board({ e: { type: 'arrow', from: [0, 0], to: [200, 0], label: 'hi' } });
  env.board.select(['e']);
  const [h] = all(env.root, 'wb-clab');
  assert.ok(h);
  drag(env, [100, -18], [150, -30], grab(h));
  assert.ok(near(env.board.state.elements.e.labelAt, 0.75));
  env.board.undo();
  assert.equal(env.board.state.elements.e.labelAt, undefined);
});

test('connectors: double-clicking a plugin handle does not open the label editor', () => {
  const env = board({ e: { type: 'arrow', from: [0, 0], to: [200, 0], label: 'hi' } });
  env.board.select(['e']);
  const wp = all(env.root, 'wb-wpadd')[0];
  env.root.fire('dblclick', { clientX: 100, clientY: 0, target: { closest: (sel) => (sel.includes('.wb-handle') ? wp : null) } });
  assert.equal(env.api.editing, null);
  env.root.fire('dblclick', { clientX: 100, clientY: 0, target: { closest: () => null } });
  assert.equal(env.api.editing, 'e');
});

test('connectors: a real double-click on a handle (event retargeted to the board by pointer capture) does not open the label editor', () => {
  const env = board({ e: { type: 'arrow', from: [0, 0], to: [200, 0], label: 'hi' } });
  env.board.select(['e']);
  const wp = all(env.root, 'wb-wpadd')[0], onKnob = { closest: (sel) => (sel.includes('.wb-handle') ? wp : null) };
  const base = { pointerId: 1, pointerType: 'mouse', isPrimary: true, button: 0, clientX: 100, clientY: 0, preventDefault() {} };
  env.root.fire('pointerdown', { ...base, target: onKnob });
  env.root.fire('pointerup', { ...base, type: 'pointerup', target: onKnob });
  env.root.fire('dblclick', { clientX: 100, clientY: 0, target: { closest: () => null } });
  assert.equal(env.api.editing, null);
  env.root.fire('pointerdown', { ...base, target: { closest: () => null } });
  env.root.fire('pointerup', { ...base, type: 'pointerup', target: { closest: () => null } });
  env.root.fire('dblclick', { clientX: 100, clientY: 0, target: { closest: () => null } });
  assert.equal(env.api.editing, 'e');
});

test('connectors: the panel sets route and message presets; viewers see no editing UI', () => {
  const env = board({ e: { type: 'arrow', from: [0, 0], to: [200, 0] } });
  env.board.select(['e']);
  byLabel(env, 'Nối cong').fire('click');
  assert.equal(env.board.state.elements.e.route, 'curved');
  byLabel(env, 'Nối gấp khúc').fire('click');
  assert.equal(env.board.state.elements.e.route, undefined);
  const sel = byLabel(env, 'Kiểu thông điệp');
  sel.value = 'return';
  sel.fire('change');
  assert.equal(env.board.state.elements.e.msg, 'return');
  env.board.undo();
  assert.equal(env.board.state.elements.e.msg, undefined);
  const v = board({ e: { type: 'arrow', from: [0, 0], to: [200, 0], route: 'curved', points: [[100, 50]], label: 'x' } }, VIEWER);
  v.board.select(['e']);
  assert.equal(all(v.root, 'wb-wp').length + all(v.root, 'wb-cend').length + all(v.root, 'wb-clab').length, 0);
  assert.ok(tagged(v.board.nodes.get('e'), 'polyline').length >= 1);
});

test('connectors: props head pickers keep unknown-to-lines heads and offer every kind for arrows', () => {
  const env = bootBoard([moduleSrc('props'), moduleSrc('connectors'), GRAB]);
  hello(env, { e: { type: 'arrow', from: [0, 0], to: [200, 0], headEnd: 'diamond' } });
  env.window.api.setView({ x: 0, y: 0, z: 1 });
  assert.deepEqual(plain(env.window.__wbProps.headsOf(env.board.state.elements.e)), ['none', 'diamond']);
  env.board.select(['e']);
  byLabel(env, 'Đầu: không').fire('click');
  assert.equal(env.board.state.elements.e.headEnd, 'diamond');
  byLabel(env, 'Đầu: chân gà nhiều').fire('click');
  assert.equal(env.board.state.elements.e.headStart, 'crow-many');
  const P = env.window.__wbProps;
  assert.deepEqual(plain(P.headsOf({ type: 'arrow', msg: 'return' })), ['none', 'open']);
  assert.deepEqual(plain(P.headsOf({ type: 'arrow', headStart: 'circle' })), ['dot', 'arrow']);
  hello(env, { m: { type: 'arrow', from: [0, 0], to: [200, 0], msg: 'return' } });
  env.board.select(['m']);
  byLabel(env, 'Đầu: chấm').fire('click');
  assert.equal(env.board.state.elements.m.headEnd, 'open');
  assert.equal(env.board.state.elements.m.headStart, 'dot');
});

test('connectors: sides, messages or routes named like Object members never stop the board rendering', () => {
  const env = board({
    a: box(0, 0), b: box(300, 0),
    z: { type: 'arrow', from: 'a', to: 'b', toSide: 'toString', fromSide: 'constructor', msg: 'constructor' },
    y: { type: 'arrow', from: 'a', to: [200, 200], fromSide: '__proto__', points: [[50, 50]] },
    w: { type: 'arrow', from: 'a', to: 'b', route: 'hasOwnProperty', toSide: 'valueOf' },
  });
  for (const id of ['a', 'b', 'z', 'y', 'w']) assert.ok(env.board.nodes.get(id), id);
  assert.ok(pts(env, 'z').length >= 2);
});

test('connectors: waypoint handles match the waypoints the core draws when stored points hold junk past the cap', () => {
  const pts50 = Array.from({ length: 50 }, (_, i) => [10 + i * 4, 100]);
  const env = board({ e: { type: 'arrow', from: [0, 0], to: [400, 0], route: 'straight', points: [null, ...pts50] } });
  env.board.select(['e']);
  assert.equal(all(env.root, 'wb-wp').length, pts(env, 'e').length - 2);
});

test('connectors: patching an arrow that holds an invalid side clears that side in the same patch, so the server accepts it', async () => {
  const env = board({ a: box(0, 0), b: box(300, 0), z: { type: 'arrow', from: 'a', to: 'b', fromSide: 'constructor', toSide: 'left' } });
  env.api.edit([env.api.patchOp('z', { label: 'x' })]);
  const el = plain(env.board.state.elements.z);
  assert.equal(el.fromSide, undefined);
  assert.equal(el.toSide, 'left');
  await env.tick(300);
  const sent = env.posts.filter((p) => p.url.endsWith('/ops')).flatMap((p) => JSON.parse(p.init.body).ops || []).find((o) => o.id === 'z');
  assert.deepEqual(plain(sent.fields), { label: 'x', fromSide: null });
});
