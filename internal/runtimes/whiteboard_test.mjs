import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';
import { boot } from './testdata/fakedom.mjs';

const SRC = readFileSync(new URL('./files/whiteboard@1.js', import.meta.url), 'utf8');

function load() {
  // readyState 'loading' with a no-op listener keeps init() from touching the stub DOM.
  const window = {};
  const ctx = { window, document: { readyState: 'loading', addEventListener() {} } };
  vm.createContext(ctx);
  vm.runInContext(SRC, ctx);
  return window.__wb;
}

const wb = load();
// Values cross the vm boundary, so compare as plain JSON.
const plain = (v) => JSON.parse(JSON.stringify(v));
const set = (id, data, coll = 'elements') => ({ op: 'set', coll, id, data });
const patch = (id, fields) => ({ op: 'patch', coll: 'elements', id, fields });
const del = (id) => ({ op: 'delete', coll: 'elements', id });
const els = (st) => plain(st.elements || {});

test('applyOps: set replaces, patch merges top-level fields', () => {
  let { state } = wb.applyOps({}, [set('a', { type: 'shape', x: 1, text: 'hi' }), set('board', { v: 1 }, 'meta')]);
  assert.deepEqual(plain(state.meta), { board: { v: 1 } });
  state = wb.applyOps(state, [patch('a', { x: 5 })]).state;
  state = wb.applyOps(state, [patch('a', { text: 'yo' })]).state;
  assert.deepEqual(els(state), { a: { type: 'shape', x: 5, text: 'yo' } });
  state = wb.applyOps(state, [set('a', { type: 'text', x: 0, y: 0 })]).state;
  assert.deepEqual(els(state), { a: { type: 'text', x: 0, y: 0 } });
});

test('applyOps: null in a patch removes the field', () => {
  let { state } = wb.applyOps({}, [set('a', { type: 'shape', x: 1 })]);
  state = wb.applyOps(state, [patch('a', { x: null, type: null })]).state;
  assert.deepEqual(els(state), { a: {} });
});

test('applyOps: patch or delete on a missing or deleted record is skipped', () => {
  let { state } = wb.applyOps({}, [set('a', { x: 1 })]);
  state = wb.applyOps(state, [del('a')]).state;
  let r = wb.applyOps(state, [patch('a', { x: 2 }), del('a'), patch('missing', { x: 1 })]);
  assert.deepEqual(plain(r.skipped), ['a', 'a', 'missing']);
  assert.deepEqual(els(r.state), {});
  r = wb.applyOps(r.state, [set('b', { y: 1 }), patch('a', { x: 2 })]);
  assert.deepEqual(plain(r.skipped), ['a']);
  assert.deepEqual(els(r.state), { b: { y: 1 } });
});

test('applyOps: same id twice in one batch applies in order', () => {
  let r = wb.applyOps({}, [set('a', { x: 1 }), patch('a', { y: 2 })]);
  assert.deepEqual(els(r.state), { a: { x: 1, y: 2 } });
  r = wb.applyOps(r.state, [patch('a', { x: 5 }), del('a')]);
  assert.deepEqual(els(r.state), {});
  r = wb.applyOps({ elements: { b: { x: 1 } } }, [del('b'), set('b', { z: 10 })]);
  assert.deepEqual(els(r.state), { b: { z: 10 } });
  assert.deepEqual(plain(r.skipped), []);
});

test('applyOps never mutates its input and keeps unknown colls and fields', () => {
  const before = { elements: { a: { type: 'note', odd: [1, 2] } }, other: { k: { v: 1 } } };
  const snap = JSON.stringify(before);
  const { state } = wb.applyOps(before, [patch('a', { x: 3 }), set('n', { type: 'sticker' })]);
  assert.equal(JSON.stringify(before), snap);
  assert.deepEqual(plain(state.other), { k: { v: 1 } });
  assert.deepEqual(els(state).a, { type: 'note', odd: [1, 2], x: 3 });
});

test('layoutText estimates size, wraps at wrap width and maps size names', () => {
  const short = wb.layoutText('Xin chào', 'body');
  const long = wb.layoutText('Xin chào các bạn trong nhóm thiết kế', 'body');
  assert.ok(long.w > short.w && short.w > 0);
  assert.equal(short.h, long.h);
  const wrapped = wb.layoutText('Xin chào các bạn trong nhóm thiết kế', 'body', 120);
  assert.equal(wrapped.w, 120);
  assert.ok(wrapped.lines > 1 && wrapped.h > long.h);
  assert.ok(wb.layoutText('A', 'title').h > wb.layoutText('A', 'small').h);
  assert.equal(wb.layoutText('A', 48).h, wb.layoutText('A', 'title').h);
  assert.equal(wb.layoutText('a\nb\nc', 16).lines, 3);
  // Marks do not count toward width.
  assert.equal(wb.layoutText('**đậm**', 16).w, wb.layoutText('đậm', 16).w);
});

const box = (x, y, w = 100, h = 60) => ({ x, y, w, h });
const orthogonal = (pts) => pts.slice(1).every((p, i) => p[0] === pts[i][0] || p[1] === pts[i][1]);

test('routeArrow: facing sides less than 44 apart go straight', () => {
  // right side at x=100 to left side at x=130: a 30 px gap, even with a 100 px offset
  const pts = plain(wb.routeArrow(box(0, 0), box(130, 100)));
  assert.deepEqual(pts, [[100, 30], [130, 130]]);
  const v = plain(wb.routeArrow(box(0, 0), box(20, 90), 'bottom', 'top'));
  assert.deepEqual(v, [[50, 60], [70, 90]]);
  // Aligned anchors stay one segment at any distance.
  assert.deepEqual(plain(wb.routeArrow(box(0, 0), box(400, 0))), [[100, 30], [400, 30]]);
});

test('routeArrow: facing sides 44 or more apart get right-angle legs', () => {
  const pts = plain(wb.routeArrow(box(0, 0), box(300, 100)));
  assert.deepEqual(pts[0], [100, 30]);
  assert.deepEqual(pts.at(-1), [300, 130]);
  assert.ok(pts.length > 2 && orthogonal(pts));
  // A wide gap with a small offset still jogs at the middle.
  assert.deepEqual(plain(wb.routeArrow(box(0, 0), box(300, 30))), [[100, 30], [200, 30], [200, 60], [300, 60]]);
  // Mixed sides: right to top gives one corner.
  const l = plain(wb.routeArrow(box(0, 0), box(300, 200), 'right', 'top'));
  assert.deepEqual(l, [[100, 30], [350, 30], [350, 200]]);
  // Sides that cannot meet directly still route orthogonally.
  const back = plain(wb.routeArrow(box(300, 0), box(0, 200), 'right', 'left'));
  assert.deepEqual(back[0], [400, 30]);
  assert.deepEqual(back.at(-1), [0, 230]);
  assert.ok(orthogonal(back));
});

test('routeArrow: a point is a zero-size box and sides follow the dominant axis', () => {
  const pts = plain(wb.routeArrow(box(0, 0), { x: 50, y: 400, w: 0, h: 0 }));
  assert.deepEqual(pts, [[50, 60], [50, 400]]);
});

test('hitTest respects z-order from meta.order', () => {
  const state = {
    elements: {
      a: { type: 'shape', x: 0, y: 0, w: 100, h: 100 },
      b: { type: 'shape', x: 50, y: 50, w: 100, h: 100 },
    },
    meta: { board: { v: 1, order: ['a', 'b'] } },
  };
  assert.equal(wb.hitTest(state, 75, 75), 'b');
  assert.equal(wb.hitTest(state, 10, 10), 'a');
  assert.equal(wb.hitTest(state, 500, 500), null);
  const flipped = { ...state, meta: { board: { v: 1, order: ['b', 'a'] } } };
  assert.equal(wb.hitTest(flipped, 75, 75), 'a');
  // Ids missing from order sit above listed ones.
  const extra = { ...state, elements: { ...state.elements, c: { type: 'shape', x: 60, y: 60, w: 10, h: 10 } } };
  assert.equal(wb.hitTest(extra, 65, 65), 'c');
});

test('hitTest: sections by title or edge, arrows near their line, text by measured size', () => {
  const state = {
    elements: {
      s: { type: 'container', x: 0, y: 0, w: 400, h: 300, text: 'Nhóm' },
      a: { type: 'shape', x: 500, y: 0, w: 100, h: 60 },
      r: { type: 'arrow', from: 's', to: 'a' },
      t: { type: 'text', x: 0, y: 400, text: 'Ghi chú' },
    },
    meta: { board: { order: ['s', 'a', 'r', 't'] } },
  };
  assert.equal(wb.hitTest(state, 200, 150), null);
  assert.equal(wb.hitTest(state, 20, -10), 's');
  assert.equal(wb.hitTest(state, 2, 150), 's');
  assert.equal(wb.hitTest(state, 450, 32), 'r');
  assert.equal(wb.hitTest(state, 5, 405), 't');
  assert.equal(wb.hitTest(state, 300, 405), null);
  assert.equal(wb.hitTest(state, 300, 405, () => ({ w: 400, h: 30 })), 't');
});

test('toBoard inverts the pan and zoom', () => {
  const view = { x: 100, y: 50, z: 2 };
  assert.deepEqual(plain(wb.toBoard(view, 300, 250)), { x: 100, y: 100 });
  assert.deepEqual(plain(wb.toBoard({ ...view, left: 20, top: 10 }, 320, 260)), { x: 100, y: 100 });
});

test('parseInline splits marks and keeps only http(s) links', () => {
  const p = (s) => plain(wb.parseInline(s));
  assert.deepEqual(p('a **b** *c* ***d*** `e`'), [
    { t: 'text', s: 'a ' }, { t: 'b', s: 'b' }, { t: 'text', s: ' ' }, { t: 'i', s: 'c' },
    { t: 'text', s: ' ' }, { t: 'bi', s: 'd' }, { t: 'text', s: ' ' }, { t: 'code', s: 'e' },
  ]);
  assert.deepEqual(p('[xem](https://example.com/a)'), [{ t: 'link', s: 'xem', href: 'https://example.com/a' }]);
  assert.deepEqual(p('[x](javascript:alert(1))'), [{ t: 'text', s: '[x](javascript:alert(1))' }]);
});

test('colorOf accepts palette names and hex only', () => {
  assert.equal(wb.colorOf('nope', 'fill'), null);
  assert.equal(wb.colorOf('url(https://example.com/x)', 'fill'), null);
  assert.equal(wb.colorOf('#a1B2c3', 'fill'), '#a1B2c3');
  assert.ok(wb.colorOf('yellow', 'fill'));
  assert.ok(wb.colorOf('terracotta', 'stroke'));
});

test('applyOps: id and field named __proto__ are ordinary keys', () => {
  let { state } = wb.applyOps({}, [set('__proto__', { type: 'shape', x: 1, y: 2, w: 10, h: 10 })]);
  assert.equal(Object.hasOwn(state.elements, '__proto__'), true);
  assert.equal(wb.hitTest(state, 5, 5), '__proto__');
  state = wb.applyOps(state, [patch('__proto__', { x: 3, __proto__: null })]).state;
  // A patch field "__proto__" built from JSON, as the stream delivers it.
  state = wb.applyOps(state, [{ op: 'patch', coll: 'elements', id: '__proto__', fields: JSON.parse('{"__proto__":{"a":1}}') }]).state;
  assert.deepEqual(plain(state.elements['__proto__']), { type: 'shape', x: 3, y: 2, w: 10, h: 10, ['__proto__']: { a: 1 } });
  assert.equal(JSON.stringify(state.elements['__proto__']).includes('"__proto__":{"a":1}'), true);
  const r = wb.applyOps(state, [del('__proto__')]);
  assert.deepEqual(Object.keys(r.state.elements), []);
  assert.deepEqual(plain(r.skipped), []);
});

test('applyOps skips a patch whose fields is not an object', () => {
  const start = { elements: { a: { x: 1 } } };
  for (const fields of [null, [1], 'x', 3]) {
    const r = wb.applyOps(start, [{ op: 'patch', coll: 'elements', id: 'a', fields }]);
    assert.deepEqual(plain(r.skipped), ['a']);
    assert.deepEqual(els(r.state), { a: { x: 1 } });
  }
});

test('boxOf defaults match drawn sizes and clamp negatives', () => {
  const b = (el) => plain(wb.boxOf(el, 'id'));
  assert.deepEqual(b({ type: 'image', x: 0, y: 0 }), { x: 0, y: 0, w: 160, h: 120 });
  assert.deepEqual(b({ type: 'container', x: 0, y: 0 }), { x: 0, y: 0, w: 400, h: 300 });
  assert.deepEqual(b({ type: 'shape', x: 0, y: 0 }), { x: 0, y: 0, w: 160, h: 80 });
  assert.deepEqual(b({ type: 'shape', x: 0, y: 0, w: -5, h: -1 }), { x: 0, y: 0, w: 0, h: 0 });
});

test('invert round-trips set, patch and delete, in order', () => {
  const before = wb.applyOps({}, [
    set('a', { type: 'shape', x: 1, y: 2, text: 'hi' }), set('b', { type: 'text', x: 0, y: 0 }), set('board', { v: 1, order: ['a', 'b'] }, 'meta'),
  ]).state;
  const ops = [
    set('n', { type: 'shape', x: 5, y: 5 }), patch('n', { text: 'new' }),
    patch('a', { x: 10, color: 'blue', text: null }),
    del('b'),
    set('a', { type: 'text', x: 3, y: 3 }), patch('a', { y: 4 }),
    patch('gone', { x: 1 }),
  ];
  const after = wb.applyOps(before, ops).state;
  const back = wb.applyOps(after, wb.invert(ops, before)).state;
  assert.deepEqual(plain(back), plain(before));
  // A patch's inverse names only the fields it touched; absent ones become null.
  assert.deepEqual(plain(wb.invert([patch('a', { x: 10, color: 'blue' })], before)), [patch('a', { x: 1, color: null })]);
  assert.deepEqual(plain(wb.invert([patch('gone', { x: 1 })], before)), []);
});

test('Outbox coalesces queued patches to one id and folds them into a queued set', () => {
  const ob = wb.Outbox({ elements: { a: { x: 0 }, b: { x: 0 } } });
  ob.push([patch('a', { x: 1 }), patch('b', { x: 1 })]);
  ob.push([patch('a', { y: 2 })]);
  ob.push([patch('a', { x: 3 })]);
  assert.deepEqual(plain(ob.take()), [patch('a', { x: 3, y: 2 }), patch('b', { x: 1 })]);
  assert.equal(ob.take(), null, 'one batch in flight at a time');
  // Not merged into the in-flight batch.
  ob.push([patch('a', { x: 4 })]);
  ob.push([set('n', { x: 1, t: 'a' }), patch('n', { x: 2, t: null }), del('b'), patch('b', { x: 9 })]);
  ob.ack(5, []);
  assert.deepEqual(plain(ob.take()), [patch('a', { x: 4 }), set('n', { x: 2 }), del('b'), patch('b', { x: 9 })]);
});

test('Outbox caps a batch at 100 ops', () => {
  const ob = wb.Outbox({});
  ob.push(Array.from({ length: 150 }, (_, i) => set('e' + i, { x: i })));
  assert.equal(ob.take().length, 100);
  ob.ack(1, []);
  assert.equal(ob.take().length, 50);
});

test('Outbox view is server state plus pending ops; acks prune once the stream reaches them', () => {
  const ob = wb.Outbox({ elements: { a: { x: 0 } } });
  ob.push([patch('a', { x: 1 })]);
  ob.take();
  // Someone else's batch arrives first: pending stays on top.
  ob.remote(1, [set('a', { x: 7, y: 7 })]);
  assert.deepEqual(els(ob.view()), { a: { x: 1, y: 7 } });
  // Reply before echo: kept until the stream reaches seq 2.
  assert.deepEqual(plain(ob.ack(2, [])), []);
  assert.deepEqual(els(ob.view()), { a: { x: 1, y: 7 } });
  assert.deepEqual(plain(ob.remote(2, [set('a', { x: 1, y: 7 })])), ['a']);
  assert.equal(ob.pending, 0);
  // Echo before reply: dropped at once on ack.
  ob.push([patch('a', { x: 2 })]);
  ob.take();
  ob.remote(3, [set('a', { x: 2, y: 7 })]);
  ob.ack(3, []);
  assert.equal(ob.pending, 0);
  assert.deepEqual(els(ob.view()), { a: { x: 2, y: 7 } });
});

test('Outbox rollback on 409 restores server state for refused ids only and resends the rest', () => {
  const ob = wb.Outbox({ elements: { a: { x: 0 }, b: { x: 0 }, c: { x: 0 } } });
  ob.push([patch('a', { x: 1 }), patch('b', { x: 1 })]);
  ob.take();
  ob.push([patch('c', { x: 1 })]);
  assert.deepEqual(plain(ob.refuse(['b'])), ['b']);
  assert.deepEqual(els(ob.view()), { a: { x: 1 }, b: { x: 0 }, c: { x: 1 } });
  assert.deepEqual(plain(ob.take()), [patch('a', { x: 1 }), patch('c', { x: 1 })]);
});

test('Outbox: a refusal without ids (413, 403, 400) drops the whole batch; retry (429, 5xx) keeps it', () => {
  const ob = wb.Outbox({ elements: { a: { x: 0 } } });
  ob.push([patch('a', { x: 1 }), set('n', { x: 1 })]);
  ob.take();
  ob.retry();
  assert.deepEqual(els(ob.view()), { a: { x: 1 }, n: { x: 1 } });
  assert.equal(ob.take().length, 2);
  assert.deepEqual(plain(ob.refuse(null)).sort(), ['a', 'n']);
  assert.deepEqual(els(ob.view()), { a: { x: 0 } });
  assert.equal(ob.take(), null);
  assert.equal(ob.pending, 0);
});

test('Outbox: skipped ids in a 200 reply are dropped from pending; reset keeps pending', () => {
  const ob = wb.Outbox({ elements: { a: { x: 0 } } });
  ob.push([patch('a', { x: 1 })]);
  ob.take();
  assert.deepEqual(plain(ob.ack(4, ['a'])), ['a']);
  ob.push([set('n', { x: 1 })]);
  ob.reset({ elements: { z: { x: 0 } } }, 9);
  assert.deepEqual(els(ob.view()), { z: { x: 0 }, n: { x: 1 } });
  assert.equal(ob.seq, 9);
});

test('hitTest inner: a click inside a section selects it, but its contents win', () => {
  const st = wb.applyOps({}, [set('s', { type: 'container', x: 0, y: 0, w: 400, h: 300 }), set('b', { type: 'shape', x: 100, y: 100, w: 50, h: 50 })]).state;
  assert.equal(wb.hitTest(st, 200, 200), null);
  assert.equal(wb.hitTest(st, 200, 200, null, true), 's');
  assert.equal(wb.hitTest(st, 120, 120, null, true), 'b');
  assert.equal(wb.hitTest(st, 600, 600, null, true), null);
});

test('Outbox refuse also drops queued ops for the refused ids', () => {
  const ob = wb.Outbox({ elements: { a: { x: 0 }, b: { x: 0 } } });
  ob.push([patch('a', { x: 1 })]);
  ob.take();
  ob.push([patch('a', { y: 2 }), patch('b', { x: 2 })]);
  assert.deepEqual(plain(ob.refuse(['a'])), ['a']);
  assert.deepEqual(els(ob.view()), { a: { x: 0 }, b: { x: 2 } });
  assert.deepEqual(plain(ob.take()), [patch('b', { x: 2 })]);
});

test('Outbox dropAll discards queued and in-flight ops, keeps acked ones', () => {
  const ob = wb.Outbox({ elements: { a: { x: 0 } } });
  ob.push([patch('a', { x: 1 })]);
  ob.take();
  ob.ack(5, []);
  ob.push([patch('a', { y: 1 })]);
  ob.take();
  ob.push([set('n', { x: 1 })]);
  assert.deepEqual(plain(ob.dropAll()).sort(), ['a', 'n']);
  assert.equal(ob.busy, false);
  assert.deepEqual(els(ob.view()), { a: { x: 1 } });
});

test('Outbox ack keeps a skipped id that a set in the same batch applied', () => {
  const ob = wb.Outbox({ elements: {} });
  ob.push([patch('x', { y: 1 }), set('x', { x: 1 }), patch('z', { x: 1 })]);
  ob.take();
  ob.ack(3, ['x', 'z']);
  assert.deepEqual(els(ob.view()), { x: { x: 1 } });
  assert.equal(ob.pending, 2);
});

test('netSkipped: an id a set in the same batch applied is not skipped', () => {
  const ops = [patch('x', { y: 1 }), set('x', { x: 1 }), patch('z', { x: 1 }), patch('z', { y: 1 })];
  assert.deepEqual(plain(wb.netSkipped(ops, ['x', 'z', 'z'])), ['z']);
  assert.deepEqual(plain(wb.netSkipped(ops, [])), []);
});

test('moveSet: a section carries what lies inside it and the inside point ends of arrows', () => {
  const st = wb.applyOps({}, [
    set('s', { type: 'container', x: 0, y: 0, w: 400, h: 300 }),
    set('in', { type: 'shape', x: 10, y: 10, w: 50, h: 50 }),
    set('out', { type: 'shape', x: 500, y: 10, w: 50, h: 50 }),
    set('lk', { type: 'shape', x: 20, y: 20, w: 50, h: 50, locked: true }),
    set('a1', { type: 'arrow', from: 'out', to: [100, 100] }),
    set('a2', { type: 'arrow', from: [10, 10], to: [20, 20] }),
    set('a3', { type: 'arrow', from: [10, 10], to: 'out' }),
    set('a4', { type: 'arrow', from: 'out', to: [600, 600] }),
  ]).state;
  const m = wb.moveSet(st.elements, ['s'], null);
  assert.deepEqual(Object.fromEntries(plain([...m])), { s: null, in: null, a1: ['to'], a2: null, a3: ['from'] });
  // A selected arrow moves whole even inside a section.
  assert.equal(wb.moveSet(st.elements, ['a1', 's'], null).get('a1'), null);
  assert.deepEqual(plain(wb.shifted(st.elements.a1, 5, 7, ['to'])), { to: [105, 107] });
  assert.deepEqual(plain(wb.shifted(st.elements.a2, 5, 7, null)), { from: [15, 17], to: [25, 27] });
  assert.equal(wb.shifted(st.elements.a1, 5, 7, ['from']), null);
  assert.deepEqual(plain(wb.shifted(st.elements.in, 5, 7, null)), { x: 15, y: 17 });
});

test('dupEls copies with an offset, remaps arrow ends and groups inside the copy', () => {
  const els = {
    a: { type: 'shape', x: 0, y: 0, groups: ['g1'] },
    b: { type: 'shape', x: 100, y: 0, groups: ['g1', 'g2'] },
    c: { type: 'shape', x: 300, y: 0 },
    ab: { type: 'arrow', from: 'a', to: 'b' },
    ac: { type: 'arrow', from: 'a', to: 'c' },
    p: { type: 'arrow', from: [0, 0], to: 'c' },
    st: { type: 'stroke', x: 5, y: 5, points: [0, 0, 1, 1] },
  };
  let n = 0;
  const out = plain(wb.dupEls(els, ['a', 'b', 'ab', 'ac', 'p', 'st'], () => 'n' + ++n, 24));
  assert.deepEqual(out, [
    ['n1', { type: 'shape', x: 24, y: 24, groups: ['n7'] }],
    ['n2', { type: 'shape', x: 124, y: 24, groups: ['n7', 'n8'] }],
    ['n3', { type: 'arrow', from: 'n1', to: 'n2' }],
    ['n4', { type: 'arrow', from: 'n1', to: 'c' }],
    ['n5', { type: 'arrow', from: [24, 24], to: 'c' }],
    ['n6', { type: 'stroke', x: 29, y: 29, points: [0, 0, 1, 1] }],
  ]);
});

test('orderWith puts ids on top or at the back and keeps the rest in z-order', () => {
  const st = wb.applyOps({}, [set('a', { type: 'shape' }), set('b', { type: 'shape' }), set('c', { type: 'shape' }), set('s', { type: 'container' }),
    set('board', { v: 1, order: ['a', 'dead', 'b', 'c'] }, 'meta')]).state;
  assert.deepEqual(plain(wb.orderWith(st, ['a'], [])), ['dead', 'b', 'c', 's', 'a']);
  assert.deepEqual(plain(wb.orderWith(st, ['n'], ['s'])), ['s', 'a', 'dead', 'b', 'c', 'n']);
});

test('placeBar sits above the selection, else below, else at the top; null when off screen', () => {
  const area = { x: 0, y: 50, w: 390, h: 700 };
  assert.deepEqual(plain(wb.placeBar({ x: 100, y: 300, w: 100, h: 50 }, 200, 40, area, 20)), { x: 50, y: 240 });
  assert.deepEqual(plain(wb.placeBar({ x: 0, y: 80, w: 100, h: 50 }, 200, 40, area, 20)), { x: 0, y: 150 });
  assert.deepEqual(plain(wb.placeBar({ x: 300, y: 60, w: 200, h: 680 }, 200, 40, area, 20)), { x: 190, y: 50 });
  assert.equal(wb.placeBar({ x: 500, y: 300, w: 50, h: 50 }, 200, 40, area, 20), null);
});

test('viewportContent adds viewport-fit and maximum-scale once, without a stray comma', () => {
  assert.equal(wb.viewportContent('width=device-width, initial-scale=1'), 'width=device-width, initial-scale=1, viewport-fit=cover, maximum-scale=1');
  assert.equal(wb.viewportContent(''), 'viewport-fit=cover, maximum-scale=1');
  assert.equal(wb.viewportContent('width=device-width, viewport-fit=auto, maximum-scale=2'), 'width=device-width, viewport-fit=auto, maximum-scale=2');
});

const SNAP = [{ coll: 'elements', id: 'a', data: { type: 'shape', x: 1, y: 2 } }];
const VIEWER = { id: 0, name: '', canEdit: false, client: 'r1' };
const wbBoot = () => {
  const env = boot([SRC], 'board');
  return { ...env, wb: env.window.__wb, statusEl: () => [...env.find('wb-head').children].find((c) => c.cls.has('wb-status') && !c.cls.has('wb-ro')) };
};

test('board: a final hello renders the snapshot, closes the stream, never reconnects nor shows lost', async () => {
  const { wb: b, streams, posts, tick, statusEl } = wbBoot();
  // Editor rights and a live token, so presence would post if the hello did not stop.
  streams[0].emit('hello', { seq: 4, final: true, me: { ...VIEWER, id: 1, canEdit: true }, liveToken: 'tok', snapshot: SNAP });
  assert.deepEqual(plain(b.board.state.elements), { a: { type: 'shape', x: 1, y: 2 } });
  assert.equal(streams[0].closed, true, 'stream closed');
  streams[0].onerror();
  await tick(120000);
  assert.equal(streams.length, 1, 'no reconnect');
  assert.equal(posts.length, 0, 'no network');
  assert.equal(statusEl().hidden, true);
  assert.equal(statusEl().classList.contains('wb-lost'), false);
});

test('board: a final hello hides viewer chrome; a normal read-only hello still shows the badge', () => {
  const fin = wbBoot();
  fin.streams[0].emit('hello', { seq: 4, final: true, me: VIEWER, snapshot: SNAP });
  for (const cls of ['wb-ro', 'wb-people', 'wb-zoom', 'wb-tools', 'wb-colors', 'wb-actions']) assert.equal(fin.find(cls).hidden, true, cls);
  const ro = wbBoot();
  ro.streams[0].emit('hello', { seq: 4, me: VIEWER, snapshot: SNAP });
  assert.equal(ro.find('wb-ro').hidden, false);
  assert.equal(ro.find('wb-people').hidden, false);
});

test('board: a normal hello keeps the stream and reconnects after an error', async () => {
  const { streams, tick, statusEl } = wbBoot();
  streams[0].emit('hello', { seq: 4, me: VIEWER, snapshot: SNAP });
  assert.equal(streams[0].closed, false);
  streams[0].onerror();
  assert.equal(statusEl().classList.contains('wb-lost'), true);
  await tick(40000);
  assert.equal(streams.length, 2);
});

test('board: a final hello closes the stream even when rendering it throws', async () => {
  const { streams, tick } = wbBoot();
  // A non-array snapshot makes the hello throw.
  assert.throws(() => streams[0].emit('hello', { seq: 4, final: true, me: VIEWER, snapshot: {} }));
  assert.equal(streams[0].closed, true);
  streams[0].onerror();
  await tick(120000);
  assert.equal(streams.length, 1);
});
