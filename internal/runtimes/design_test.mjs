import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';
import { boot } from './testdata/fakedom.mjs';

const read = (f) => readFileSync(new URL('./files/' + f, import.meta.url), 'utf8');

function load() {
  // readyState 'loading' with a no-op listener keeps init() from touching the stub DOM.
  const window = {};
  const ctx = { window, TextEncoder, document: { readyState: 'loading', addEventListener() {} } };
  vm.createContext(ctx);
  for (const f of ['live@1.js', 'design-edit@1.js', 'design-comments@1.js', 'design-text@1.js', 'design@1.js']) vm.runInContext(read(f), ctx);
  return window;
}
const { DesignCore: D, DesignEdit: E, DesignComments: C, DesignText: X, Live } = load();
const plain = (v) => JSON.parse(JSON.stringify(v));

const state = (boards, order, html = {}) => ({
  meta: { design: { v: 1, title: 'Bản thiết kế', order } },
  artboards: boards,
  html,
});

test('load: boards in meta.order, gone left out, unlisted appended by x then id', () => {
  const d = D.load(state({
    a: { name: 'A', kind: 'web', x: 0, y: 0, w: 1440, h: 900 },
    b: { name: 'B', kind: 'mobile', x: 2000, y: 0, w: 390, h: 844, gone: 1 },
    c: { name: 'C', kind: 'slide', x: 500, y: 0, w: 1920, h: 1080 },
    z: { name: 'Z', kind: 'web', x: 100, y: 0, w: 10, h: 10 },
    y: { name: 'Y', kind: 'web', x: 100, y: 0, w: 10, h: 10 },
  }, ['c', 'b', 'missing', 'a', 'c']));
  assert.deepEqual(plain(d.order().map((b) => b.id)), ['c', 'a', 'y', 'z']);
  assert.equal(d.title, 'Bản thiết kế');
  assert.equal(d.order()[0].name, 'C');
});

test('load: empty or broken state gives no boards; bad sizes fall back to the kind default', () => {
  assert.deepEqual(plain(D.load({}).order()), []);
  const d = D.load(state({ a: { name: 'A', kind: 'mobile', x: 'x', y: null } }, 'nope'));
  assert.deepEqual(plain(d.order()[0]), { id: 'a', name: 'A', kind: 'mobile', x: 0, y: 0, w: 390, h: 844, start: false });
});

test('load: start is the first start:1 in order; byName takes the first match in order', () => {
  const d = D.load(state({
    a: { name: 'Trang chủ', kind: 'web', x: 0, y: 0, w: 10, h: 10 },
    b: { name: 'Đăng ký', kind: 'web', x: 0, y: 0, w: 10, h: 10, start: 1 },
    c: { name: 'Đăng ký', kind: 'web', x: 0, y: 0, w: 10, h: 10, start: 1 },
    g: { name: 'Gone', kind: 'web', x: 0, y: 0, w: 10, h: 10, start: 1, gone: 1 },
  }, ['g', 'c', 'a', 'b'], { a: { html: '<p>x</p>' } }));
  assert.equal(d.start, 'c');
  assert.equal(d.byName('Đăng ký').id, 'c');
  assert.equal(d.byName('Gone'), null);
  assert.equal(d.byName('nope'), null);
  assert.equal(d.html('a'), '<p>x</p>');
  assert.equal(d.html('b'), '');
  assert.equal(D.load(state({ a: { name: 'A', x: 0, y: 0 } }, ['a'])).start, null);
});

test('withBridge: the bridge is the last child of body, before the last </body>', () => {
  const html = '<!DOCTYPE html><html><body><p>a</p><script>var s="</BODY>"</script>\n</BODY></html>';
  const out = D.withBridge(html, 'tok123');
  const at = out.lastIndexOf('</BODY>');
  assert.ok(out.startsWith('<!DOCTYPE html><html><body><p>a</p><script>var s="</BODY>"</script>\n<script>'));
  assert.ok(out.slice(0, at).endsWith('</script>'));
  assert.equal(out.slice(at), '</BODY></html>');
  assert.ok(out.includes('"tok123"'));
});

test('withBridge: without </body> the bridge goes at the end of the document', () => {
  const out = D.withBridge('<h1>Xin chào</h1>', 'abc');
  assert.ok(out.startsWith('<h1>Xin chào</h1><script>'));
  assert.ok(out.endsWith('</script>'));
  // Only the closing tag may contain "</script", or the bridge would end early.
  assert.equal(out.toLowerCase().split('</script').length, 2);
});

test('withBridge: the token is embedded as a JS string, never raw', () => {
  const out = D.withBridge('', 'a"b');
  assert.ok(out.includes(JSON.stringify('a"b')));
});

test('token: 32 hex characters from the given random source', () => {
  const t = D.token((a) => a.fill(171));
  assert.equal(t, 'ab'.repeat(16));
});

const B = (id, x, y, w = 100, h = 100) => ({ id, x, y, w, h });

test('visibleFrames: off-screen boards and boards drawn under 120 px wide get no frame', () => {
  const vp = { x: 0, y: 0, w: 1000, h: 800 };
  const boards = [B('in', 10, 10, 400, 300), B('off', 2000, 0, 400, 300), B('edge', 990, 790, 400, 300), B('tiny', 10, 400, 100, 100)];
  assert.deepEqual(plain(D.visibleFrames(boards, vp, 1)), ['in', 'edge']);
  assert.deepEqual(plain(D.visibleFrames(boards, vp, 0.25)), []);
  assert.deepEqual(plain(D.visibleFrames(boards, { x: 0, y: 0, w: 4000, h: 3200 }, 0.5)), ['in', 'off', 'edge']);
});

test('visibleFrames: capped at max, larger on-screen area first, order breaks ties', () => {
  const vp = { x: 0, y: 0, w: 10000, h: 10000 };
  const boards = Array.from({ length: 20 }, (_, i) => B('b' + i, i * 300, 0, 200, 200));
  boards.push(B('big', 0, 5000, 2000, 2000));
  const ids = D.visibleFrames(boards, vp, 1);
  assert.equal(ids.length, 12);
  assert.equal(ids[0], 'big');
  assert.deepEqual(plain(ids.slice(1)), boards.slice(0, 11).map((b) => b.id));
  assert.equal(D.visibleFrames(boards, vp, 1, 3).length, 3);
});

test('load(...).visibleFrames ranks the loaded boards', () => {
  const d = D.load(state({ a: { name: 'A', x: 0, y: 0, w: 400, h: 300 }, b: { name: 'B', x: 5000, y: 0, w: 400, h: 300 } }, ['a', 'b']));
  assert.deepEqual(plain(d.visibleFrames({ x: 0, y: 0, w: 1000, h: 800 }, 1)), ['a']);
});

test('readMessage: needs the frame token and a known kind', () => {
  assert.equal(D.readMessage({ t: 'x', k: 'ready' }, 'tok'), null);
  assert.equal(D.readMessage({ k: 'ready' }, 'tok'), null);
  assert.equal(D.readMessage(null, 'tok'), null);
  assert.equal(D.readMessage('ready', 'tok'), null);
  assert.equal(D.readMessage({ t: 'tok', k: 'eval' }, 'tok'), null);
  assert.deepEqual(plain(D.readMessage({ t: 'tok', k: 'ready', extra: 1 }, 'tok')), { k: 'ready' });
});

test('readMessage: goto, height, key and edit fields are checked', () => {
  const m = (o) => plain(D.readMessage({ t: 'tok', ...o }, 'tok'));
  assert.deepEqual(m({ k: 'goto', name: 'Đăng ký' }), { k: 'goto', name: 'Đăng ký' });
  assert.equal(m({ k: 'goto', name: '' }), null);
  assert.equal(m({ k: 'goto', name: 5 }), null);
  assert.equal(m({ k: 'goto', name: 'x'.repeat(201) }), null);
  assert.deepEqual(m({ k: 'height', px: 1234.2 }), { k: 'height', px: 1235 });
  assert.deepEqual(m({ k: 'height', px: 99999 }), { k: 'height', px: 10000 });
  assert.equal(m({ k: 'height', px: 0 }), null);
  assert.equal(m({ k: 'height', px: 'big' }), null);
  assert.deepEqual(m({ k: 'key', key: 'Escape' }), { k: 'key', key: 'Escape' });
  assert.equal(m({ k: 'key', key: 'a' }), null);
  assert.deepEqual(m({ k: 'edit', path: [1, 0], old: 'a', text: 'b' }), { k: 'edit', path: [1, 0], old: 'a', text: 'b' });
  assert.equal(m({ k: 'edit', path: [-1], old: 'a', text: 'b' }), null);
  assert.equal(m({ k: 'edit', path: [1.5], old: 'a', text: 'b' }), null);
  assert.equal(m({ k: 'edit', path: 'x', old: 'a', text: 'b' }), null);
  assert.equal(m({ k: 'edit', path: [0], old: 1, text: 'b' }), null);
});

// A minimal element tree: children, parentElement, textContent; innerHTML is refused so text must go in as text.
function el(tag, kids = []) {
  const n = { tagName: tag, nodeType: 1, nodeName: tag.toUpperCase(), children: [], parentElement: null, text: '' };
  n.closest = (sel) => (sel.split(',').includes(tag) ? n : null);
  Object.defineProperty(n, 'childNodes', { get: () => [...(n.text ? [{ nodeType: 3, data: n.text }] : []), ...n.children] });
  for (const k of kids) {
    if (typeof k === 'string') n.text += k;
    else k.parentElement = n, n.children.push(k);
  }
  Object.defineProperty(n, 'textContent', {
    get() { return n.text + n.children.map((c) => c.textContent).join(''); },
    set(v) { n.children = []; n.text = String(v); },
  });
  Object.defineProperty(n, 'innerHTML', { set() { throw new Error('innerHTML used'); } });
  const esc = (s) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
  Object.defineProperty(n, 'outerHTML', {
    get() { return `<${tag}>${esc(n.text)}${n.children.map((c) => c.outerHTML).join('')}</${tag}>`; },
  });
  return n;
}
function doc() {
  const h1 = el('h1', ['Đặt lịch hẹn']), p = el('p', ['Khách tự chọn']);
  const body = el('body', [el('header', [el('span', ['Lịch Hẹn'])]), el('section', [h1, p])]);
  return { body, documentElement: el('html', [el('head'), body]), doctype: { name: 'html' }, h1, p };
}

test('editPath: element indexes from body; null outside body', () => {
  const d = doc();
  assert.deepEqual(plain(D.editPath(d.body, d.p)), [1, 1]);
  assert.deepEqual(plain(D.editPath(d.body, d.body)), []);
  assert.equal(D.editPath(d.body, el('div')), null);
});

test('applyTextEdit: replaces the text at the path and keeps the doctype', () => {
  const d = doc();
  const out = D.applyTextEdit('<html>', [1, 0], 'Đặt lịch hẹn', 'Đặt lịch trong ba chạm', () => d);
  assert.equal(d.h1.textContent, 'Đặt lịch trong ba chạm');
  assert.ok(out.startsWith('<!DOCTYPE html><html><head></head><body>'));
  assert.ok(out.includes('<h1>Đặt lịch trong ba chạm</h1>'));
});

test('applyTextEdit: old text mismatch or a missing path gives null', () => {
  assert.equal(D.applyTextEdit('', [1, 0], 'Khác', 'x', () => doc()), null);
  assert.equal(D.applyTextEdit('', [5], 'x', 'y', () => doc()), null);
  assert.equal(D.applyTextEdit('', [1, 0, 0], 'x', 'y', () => doc()), null);
});

test('applyTextEdit: new text goes in as text, never as HTML', () => {
  const d = doc();
  const out = D.applyTextEdit('', [1, 1], 'Khách tự chọn', '<b>đậm</b> & "x"', () => d);
  assert.ok(out.includes('<p>&lt;b&gt;đậm&lt;/b&gt; &amp; "x"</p>'));
});

test('fitScale: focus fits the width up to 100%; present fits both sides and may enlarge', () => {
  assert.equal(D.fitScale(1440, 900, 1200, 800, false), 1200 / 1440);
  assert.equal(D.fitScale(390, 844, 1200, 800, false), 1);
  assert.equal(D.fitScale(1920, 1080, 1280, 600, true), 600 / 1080);
  assert.equal(D.fitScale(1920, 1080, 3840, 2160, true), 2);
});

test('presentKey: slides@1 keys, digits and Enter; modifiers ignored', () => {
  const k = (key, o = {}) => D.presentKey({ key, ...o });
  assert.equal(k('ArrowRight'), 'next');
  assert.equal(k('PageDown'), 'next');
  assert.equal(k(' '), 'next');
  assert.equal(k(' ', { shiftKey: true }), 'prev');
  assert.equal(k('ArrowLeft'), 'prev');
  assert.equal(k('Home'), 'first');
  assert.equal(k('End'), 'last');
  assert.equal(k('f'), 'fullscreen');
  assert.equal(k('7'), 'digit');
  assert.equal(k('Enter'), 'enter');
  assert.equal(k('Escape'), 'exit');
  assert.equal(k('ArrowRight', { ctrlKey: true }), null);
  assert.equal(k('x'), null);
});

test('fileName: artboard name as a safe .html file name', () => {
  assert.equal(D.fileName('Trang chủ'), 'Trang chủ.html');
  assert.equal(D.fileName('a/b:c*?"<>|\\d'), 'a-b-c-------d.html');
  assert.equal(D.fileName('  '), 'artboard.html');
});

test('growDoc: real content grows once; a viewport-dependent doc stops after small steps and a few rounds', () => {
  const g1 = D.growDoc(undefined, 1600, 'h', 3000);
  assert.deepEqual(plain(g1), { h: 3000, html: 'h', n: 1 });
  assert.equal(D.growDoc(g1, 1600, 'h', 3010), null); // min-height:100vh + 8 px margins: +16 a round
  assert.equal(D.growDoc(undefined, 1600, 'h', 1616), null);
  assert.equal(D.growDoc(undefined, 1600, 'h', 1500), null);
  let g = undefined;
  for (let i = 0; i < 10; i++) g = D.growDoc(g, 1600, 'h', (g?.h ?? 1600) + 200) ?? g;
  assert.equal(g.n, 3);
  assert.equal(g.h, 2200);
  assert.deepEqual(plain(D.growDoc(g, 1600, 'new', 2000)), { h: 2000, html: 'new', n: 1 });
  assert.equal(D.growDoc(undefined, 1600, 'h', 99999).h, 10000);
});

test('route: only the frame’s own window with its token; canvas frames only report height', () => {
  const win = (n) => ({ n }), over = { el: { contentWindow: win('o') }, tok: 'O' }, cf = { el: { contentWindow: win('c') }, tok: 'C' };
  const ev = (source, data) => ({ source, data });
  assert.equal(D.route(ev(win('x'), { t: 'O', k: 'ready' }), over, [cf], false), null);
  assert.equal(D.route(ev(over.el.contentWindow, { t: 'C', k: 'goto', name: 'A' }), over, [cf], false), null);
  assert.equal(D.route(ev(cf.el.contentWindow, { t: 'C', k: 'goto', name: 'A' }), over, [cf], false), null);
  assert.equal(D.route(ev(cf.el.contentWindow, { t: 'C', k: 'key', key: 'Escape' }), over, [cf], false), null);
  const h = D.route(ev(cf.el.contentWindow, { t: 'C', k: 'height', px: 2000 }), over, [cf], false);
  assert.equal(h.f, cf);
  assert.equal(h.m.px, 2000);
  const g = D.route(ev(over.el.contentWindow, { t: 'O', k: 'goto', name: 'A' }), over, [cf], false);
  assert.equal(g.f, over);
  assert.equal(g.m.name, 'A');
  assert.equal(D.route(ev(over.el.contentWindow, { t: 'O', k: 'goto', name: 'A' }), over, [cf], true), null);
  assert.equal(D.route(ev(over.el.contentWindow, { t: 'O', k: 'ready' }), null, [cf], false), null);
});

// ---- editing (design-edit@1.js) ----
const board = (name, x = 0, more = {}) => ({ name, kind: 'slide', x, y: 0, w: 1920, h: 1080, ...more });
const deck = () => state({
  a: board('A', 0, { start: 1 }),
  b: board('B', 2000),
  g: board('G', 4000, { gone: 1, start: 1 }),
  c: board('C', 6000),
}, ['a', 'g', 'b'], { a: { html: '<p>a</p>' } });
const after = (st, ops) => Live.applyOps(st, ops).state;

test('moveOps: rounded x/y patches, unknown ids dropped', () => {
  assert.deepEqual(plain(E.moveOps(deck(), [{ id: 'a', x: 10.4, y: -3.6 }, { id: 'nope', x: 1, y: 1 }])),
    [{ op: 'patch', coll: 'artboards', id: 'a', fields: { x: 10, y: -4 } }]);
});

test('renameOps: trimmed, 1–100 characters, nothing when unchanged or blank', () => {
  assert.deepEqual(plain(E.renameOps(deck(), 'a', '  Trang chủ ')), [{ op: 'patch', coll: 'artboards', id: 'a', fields: { name: 'Trang chủ' } }]);
  assert.deepEqual(plain(E.renameOps(deck(), 'a', 'A')), []);
  assert.deepEqual(plain(E.renameOps(deck(), 'a', '   ')), []);
  assert.equal([...E.renameOps(deck(), 'a', 'ế'.repeat(150))[0].fields.name].length, 100);
});

test('duplicateOps: copy without start, to the right of the source, html copied, id right after the source in order', () => {
  const ops = E.duplicateOps(deck(), 'a', 'n1');
  assert.deepEqual(plain(ops), [
    { op: 'set', coll: 'artboards', id: 'n1', data: { name: 'A (bản sao)', kind: 'slide', x: 2000, y: 0, w: 1920, h: 1080 } },
    { op: 'set', coll: 'html', id: 'n1', data: { html: '<p>a</p>' } },
    { op: 'patch', coll: 'meta', id: 'design', fields: { order: ['a', 'n1', 'g', 'b', 'c'] } },
  ]);
  const long = E.duplicateOps(state({ a: board('ế'.repeat(100)) }, []), 'a', 'n1');
  assert.equal([...long[0].data.name].length, 100);
  assert.ok(long[0].data.name.endsWith(' (bản sao)'));
  assert.deepEqual(plain(long[1].data), { html: '' });
});

test('deleteOps is soft; startOps clears every other start, gone ones too', () => {
  assert.deepEqual(plain(E.deleteOps(deck(), ['b', 'g', 'nope'])), [{ op: 'patch', coll: 'artboards', id: 'b', fields: { gone: 1 } }]);
  assert.deepEqual(plain(E.startOps(deck(), 'b')), [
    { op: 'patch', coll: 'artboards', id: 'b', fields: { start: 1 } },
    { op: 'patch', coll: 'artboards', id: 'a', fields: { start: null } },
    { op: 'patch', coll: 'artboards', id: 'g', fields: { start: null } },
  ]);
  assert.deepEqual(plain(E.startOps(state({ a: board('A', 0, { start: 1 }) }, ['a']), 'a')), []);
});

test('stepOps: swaps with the nearest live neighbour toward the front (start of order) or back; unlisted boards join the order', () => {
  const order = (ops) => plain(ops[0].fields.order);
  assert.deepEqual(order(E.stepOps(deck(), 'b', -1)), ['b', 'g', 'a', 'c']);
  assert.deepEqual(order(E.stepOps(deck(), 'a', 1)), ['b', 'g', 'a', 'c']);
  assert.deepEqual(order(E.stepOps(deck(), 'c', -1)), ['a', 'g', 'c', 'b']);
  assert.deepEqual(plain(E.stepOps(deck(), 'a', -1)), []);
  assert.deepEqual(plain(E.stepOps(deck(), 'c', 1)), []);
  const d = D.load(after(deck(), E.stepOps(deck(), 'b', -1)));
  assert.deepEqual(plain(d.order().map((b) => b.id)), ['b', 'a', 'c']);
});

test('freshId: client-scoped and unused in any collection', () => {
  const st = { artboards: { 'c1:1': {} }, html: { 'c1:2': {} } };
  assert.deepEqual(plain(E.freshId(st, 'c1', 0)), ['c1:3', 3]);
});

test('undo/redo: move, rename, delete, order, start and duplicate round-trip', () => {
  const cases = [
    (st) => E.moveOps(st, [{ id: 'a', x: 5, y: 6 }, { id: 'b', x: 7, y: 8 }]),
    (st) => E.renameOps(st, 'b', 'Mới'),
    (st) => E.deleteOps(st, ['a', 'b']),
    (st) => E.stepOps(st, 'b', -1),
    (st) => E.startOps(st, 'b'),
    (st) => E.duplicateOps(st, 'a', 'n1'),
  ];
  for (const build of cases) {
    const st0 = deck(), ops = build(st0), entry = E.record(st0, ops), st1 = after(st0, ops);
    const u = E.revert(entry, st1, 'undo');
    assert.equal(u.skipped, 0);
    const st2 = after(st1, u.ops), view = (st) => plain(D.load(st).order());
    assert.deepEqual(view(st2), view(st0));
    assert.ok(u.ops.every((o) => o.op === 'patch'), 'undo never hard-deletes');
    const r = E.revert(entry, st2, 'redo');
    assert.deepEqual(view(after(st2, r.ops)), view(st1));
  }
});

test('undo skips a record changed remotely since, and keeps the rest', () => {
  const st0 = deck(), ops = E.moveOps(st0, [{ id: 'a', x: 5, y: 6 }, { id: 'b', x: 7, y: 8 }]), entry = E.record(st0, ops);
  const st1 = after(after(st0, ops), [{ op: 'patch', coll: 'artboards', id: 'a', fields: { x: 99 } }]);
  const u = E.revert(entry, st1, 'undo');
  assert.equal(u.skipped, 1);
  assert.deepEqual(plain(u.ops), [{ op: 'patch', coll: 'artboards', id: 'b', fields: { x: 2000, y: 0 } }]);
  const o0 = deck(), oo = E.stepOps(o0, 'b', -1), oe = E.record(o0, oo);
  const o1 = after(after(o0, oo), E.duplicateOps(after(o0, oo), 'c', 'n9'));
  assert.equal(E.revert(oe, o1, 'undo').skipped, 1);
  assert.deepEqual(plain(E.forget(entry, ['a']).changes.map((c) => c.id)), ['b', 'b']);
});

test('fitView: no fit for a zero-size canvas; otherwise all boards centred, zoom 2–100%', () => {
  const bs = [{ x: 0, y: 0, w: 1000, h: 500 }, { x: 1100, y: 0, w: 900, h: 500 }];
  assert.equal(D.fitView(bs, 0, 600), null);
  assert.equal(D.fitView(bs, 800, 0), null);
  const v = D.fitView(bs, 1096, 724);
  assert.equal(v.z, 0.5);
  assert.deepEqual(plain([v.x, v.y]), [48, 251]);
  assert.equal(D.fitView(bs, 4000, 4000).z, 1);
  assert.equal(D.fitView(bs, 150, 150).z, (150 - 96) / 2000);
  assert.equal(D.fitView(bs, 60, 60).z, 0.02);
  assert.deepEqual(plain(D.fitView([], 400, 300)), { x: 200, y: 164, z: 1 });
});

test('fitView: a phone fits the 4-artboard sample whole, inside the margin, centred', () => {
  const bs = [{ x: 0, y: 0, w: 1440, h: 900 }, { x: 1540, y: 0, w: 390, h: 844 }, { x: 0, y: 1000, w: 1920, h: 1080 }, { x: 2020, y: 1000, w: 1920, h: 1080 }];
  for (const [W, H] of [[390, 756], [360, 552]]) {
    const v = D.fitView(bs, W, H), x0 = v.x, x1 = v.x + 3940 * v.z, y0 = v.y, y1 = v.y + 2080 * v.z;
    assert.ok(x0 >= 47.9 && x1 <= W - 47.9, `x ${x0}..${x1} in ${W}`);
    assert.ok(y0 >= 47.9 + 28 && y1 <= H - 47.9, `y ${y0}..${y1} in ${H}`);
    assert.ok(Math.abs(x0 - (W - x1)) < 1e-6);
  }
});

test('zoomTo: manual zoom stays within 10–200%, or down to the last fit when that fit was below 10%', () => {
  assert.equal(D.zoomTo(0.5, 0.01, 1), 0.1);
  assert.equal(D.zoomTo(1.5, 2, 1), 2);
  assert.equal(D.zoomTo(0.5, 0.5, 1), 0.25);
  // A pinch that jitters above a 7.5% fit can still zoom back out to it, not below.
  assert.equal(D.zoomTo(0.08, 0.5, 0.075), 0.075);
  assert.equal(D.zoomTo(0.075, 1 / 1.25, 0.075), 0.075);
  assert.equal(D.zoomTo(0.075, 1.25, 0.075), 0.075 * 1.25);
});

test('headRoom: free space above each board under boards that overlap it sideways', () => {
  const bs = [
    { id: 'a', x: 0, y: 0, w: 1440, h: 900 }, { id: 'b', x: 1540, y: 0, w: 390, h: 844 },
    { id: 'c', x: 0, y: 1000, w: 1920, h: 1080 }, { id: 'd', x: 2020, y: 1000, w: 1920, h: 1080 },
    { id: 'e', x: 100, y: 1500, w: 50, h: 50 },
  ];
  assert.deepEqual(plain(Object.fromEntries(D.headRoom(bs))), { a: null, b: null, c: 100, d: null, e: -580 });
  // Touching edges are not an overlap; the nearest board above wins.
  assert.deepEqual(plain(Object.fromEntries(D.headRoom([{ id: 'p', x: 0, y: 0, w: 10, h: 10 }, { id: 'q', x: 10, y: 50, w: 10, h: 10 }, { id: 'r', x: 0, y: 30, w: 20, h: 5 }, { id: 's', x: 5, y: 100, w: 5, h: 5 }]))),
    { p: null, q: 15, r: 20, s: 65 });
});

test('gesture: tap is short and still; a swipe is mostly sideways past 50 px; anything else is nothing', () => {
  assert.equal(D.gesture(0, 0, 100), 'tap');
  assert.equal(D.gesture(5, -6, 499), 'tap');
  assert.equal(D.gesture(0, 8, 499), 'tap');
  assert.equal(D.gesture(6, 6, 100), null);
  assert.equal(D.gesture(0, 0, 500), null);
  assert.equal(D.gesture(-51, 10, 900), 'next');
  assert.equal(D.gesture(60, -59, 200), 'prev');
  assert.equal(D.gesture(-50, 0, 200), null);
  assert.equal(D.gesture(-80, 80, 200), null);
  assert.equal(D.gesture(5, 200, 200), null);
});

// ---- comments (design-comments@1.js) ----
const talk = () => ({
  artboards: { a: board('A'), b: board('B', 2000), g: board('G', 4000, { gone: 1 }) },
  comments: {
    t1: { board: 'a', x: 0.5, y: 0.25, text: 'Một', by: 'An', uid: 1, at: 100 },
    t2: { board: 'b', x: 0, y: 1, text: 'Hai', by: 'Bình', uid: 2, at: 50, resolved: 1 },
    t3: { board: 'a', x: 0.1, y: 0.1, text: 'Ba', by: 'Bình', uid: 2, at: 200 },
    tg: { board: 'g', x: 0.1, y: 0.1, text: 'Trên artboard đã xoá', by: 'An', uid: 1, at: 10 },
    tx: { board: 'a', x: 0.2, y: 0.2, text: 'Đã xoá', by: 'An', uid: 1, at: 20, gone: 1 },
    r2: { board: 'a', parent: 't1', text: 'Trả lời sau', by: 'An', uid: 1, at: 300 },
    r1: { board: 'a', parent: 't1', text: 'Trả lời trước', by: 'Bình', uid: 2, at: 150 },
    rx: { board: 'a', parent: 't1', text: 'Trả lời đã xoá', by: 'Bình', uid: 2, at: 160, gone: 1 },
    rp: { board: 'a', parent: 't1', text: 'Đang gửi' },
    tp: { board: 'b', x: 0.3, y: 0.3, text: 'Chưa có giờ' },
  },
});
const liveIds = (st) => (id) => Boolean(st.artboards[id]) && !st.artboards[id].gone;

test('comments: pin fractions from a point and back, unchanged by a resize', () => {
  assert.deepEqual(plain(C.toFrac(360, 225, 1440, 900)), { x: 0.25, y: 0.25 });
  assert.deepEqual(plain(C.toFrac(-10, 2000, 1440, 900)), { x: 0, y: 1 });
  assert.deepEqual(plain(C.toFrac(1, 1, 3, 3)), { x: 0.3333, y: 0.3333 });
  assert.equal(C.toFrac(1, 1, 0, 900), null);
  const pin = C.toFrac(360, 225, 1440, 900);
  assert.deepEqual(plain(C.toPx(pin, 1440, 900)), { x: 360, y: 225 });
  assert.deepEqual(plain(C.toPx(pin, 390, 844)), { x: 97.5, y: 211 });
  assert.deepEqual(plain(C.toPx({ x: 'a', y: null }, 100, 100)), { x: 0, y: 0 });
});

test('comments: threads group replies by time, hide gone ones and gone artboards, open first, numbers by creation', () => {
  const st = talk(), list = C.threads(st, liveIds(st));
  assert.deepEqual(plain(list.map((t) => t.id)), ['t1', 't3', 'tp', 't2']);
  // Gone threads tg and tx still hold numbers 1 and 2.
  assert.deepEqual(plain(list.map((t) => t.n)), [4, 5, 6, 3]);
  assert.deepEqual(plain(list[0].replies.map((r) => r.id)), ['r1', 'r2', 'rp']);
  assert.equal(list[3].resolved, true);
  assert.equal(list[0].resolved, false);
  assert.deepEqual(plain(C.forBoard(list, 'a').map((t) => t.id)), ['t1', 't3']);
  assert.deepEqual(plain(C.forBoard(list, null).map((t) => t.id)), ['t1', 't3', 'tp', 't2']);
  assert.deepEqual(plain(C.threads({}, () => true)), []);
});

test('comments: own means the same uid, or a pending record without one; public visitors own nothing', () => {
  const me = { id: 2 };
  assert.equal(C.isOwn({ uid: 2 }, me), true);
  assert.equal(C.isOwn({ uid: 1 }, me), false);
  assert.equal(C.isOwn({}, me), true);
  assert.equal(C.isOwn({ uid: 0 }, { id: 0 }), false);
  assert.equal(C.isOwn({}, null), false);
});

test('comments: text trimmed, 1–4,000 characters', () => {
  assert.equal(C.cleanText('  xin chào \n'), 'xin chào');
  assert.equal(C.cleanText('   '), null);
  assert.equal(C.cleanText('ế'.repeat(4000)).length, 4000);
  assert.equal(C.cleanText('ế'.repeat(4001)), null);
  assert.equal(C.cleanText('😀'.repeat(4000)).length, 8000);
});

test('comments: ops for new, reply, resolve, reopen, edit and soft delete', () => {
  assert.deepEqual(plain(C.newOps('c:1', 'a', { x: 0.5, y: 0.25 }, 'Một')),
    [{ op: 'set', coll: 'comments', id: 'c:1', data: { board: 'a', x: 0.5, y: 0.25, text: 'Một' } }]);
  assert.deepEqual(plain(C.replyOps('c:2', { id: 't1', board: 'a' }, 'Ừ')),
    [{ op: 'set', coll: 'comments', id: 'c:2', data: { board: 'a', parent: 't1', text: 'Ừ' } }]);
  assert.deepEqual(plain(C.resolveOps('t1', true)), [{ op: 'patch', coll: 'comments', id: 't1', fields: { resolved: 1 } }]);
  assert.deepEqual(plain(C.resolveOps('t1', false)), [{ op: 'patch', coll: 'comments', id: 't1', fields: { resolved: null } }]);
  assert.deepEqual(plain(C.editOps('t1', 'Mới')), [{ op: 'patch', coll: 'comments', id: 't1', fields: { text: 'Mới' } }]);
  assert.deepEqual(plain(C.removeOps('t1')), [{ op: 'patch', coll: 'comments', id: 't1', fields: { gone: 1 } }]);
  const st = after(talk(), C.resolveOps('t1', true));
  assert.equal(C.threads(st, liveIds(st)).at(-1).id, 't1');
  const st2 = after(st, C.resolveOps('t1', false));
  assert.equal(st2.comments.t1.resolved, undefined);
});

test('comments: numbers stay put when a thread or an artboard is deleted', () => {
  const st = talk(), n = (s) => Object.fromEntries(C.threads(s, liveIds(s)).map((t) => [t.id, t.n]));
  const before = n(st);
  const noT2 = after(st, C.removeOps('t2'));
  assert.deepEqual(plain(n(noT2)), { t1: before.t1, t3: before.t3, tp: before.tp });
  const noA = after(st, [{ op: 'patch', coll: 'artboards', id: 'a', fields: { gone: 1 } }]);
  assert.deepEqual(plain(n(noA)), { tp: before.tp, t2: before.t2 });
});

test('comments: freshId skips an id taken in any collection', () => {
  const st = { comments: { 'k:c1': {} }, artboards: { 'k:c2': {} } };
  assert.deepEqual(plain(C.freshId(st, 'k', 0)), ['k:c3', 3]);
  assert.deepEqual(plain(C.freshId({}, 'k', 5)), ['k:c6', 6]);
});

// ---- text editing (design-text@1.js) ----
const LB = ' ';
// A DOM-ish node with real childNodes order, for br handling.
function tnode(tag, kids = []) {
  const n = {
    nodeType: 1, nodeName: tag.toUpperCase(), childNodes: [], ownerDocument: { createElement: (t) => tnode(t) },
    replaceChildren(...k) { n.childNodes = k.map((c) => (typeof c === 'string' ? { nodeType: 3, data: c } : c)); },
    closest: (sel) => (sel.split(',').includes(tag) ? n : null),
  };
  n.replaceChildren(...kids);
  Object.defineProperty(n, 'textContent', {
    get: () => n.childNodes.map((c) => (c.nodeType === 3 ? c.data : c.textContent)).join(''),
    set(v) { n.childNodes = [{ nodeType: 3, data: String(v) }]; },
  });
  return n;
}

test('textOf/setText: a br is a line separator both ways, written as an element, never as HTML', () => {
  const p = tnode('p', ['Dòng một', tnode('br'), 'Dòng <hai>']);
  assert.equal(D.textOf(p), 'Dòng một' + LB + 'Dòng <hai>');
  D.setText(p, 'A' + LB + LB + 'b & c');
  assert.deepEqual(p.childNodes.map((c) => c.nodeName || c.data), ['A', 'BR', 'BR', 'b & c']);
  D.setText(p, 'plain');
  assert.deepEqual(p.childNodes.map((c) => c.data), ['plain']);
});

test('applyTextEdit: an element with a br keeps its line break; old text compared with the br as a separator', () => {
  const p = tnode('p', ['a', tnode('br'), 'b']), body = { children: [p] };
  const d = { body, documentElement: { outerHTML: 'X' }, doctype: null };
  assert.equal(D.applyTextEdit('', [0], 'ab', 'z', () => d), null);
  assert.equal(D.applyTextEdit('', [0], 'a' + LB + 'b', 'a' + LB + 'c', () => d), 'X');
  assert.deepEqual(p.childNodes.map((c) => c.nodeName || c.data), ['a', 'BR', 'c']);
});

test('isEditable: only text and br children, no form, script or raw-text content, not body, not blank', () => {
  assert.equal(D.isEditable(tnode('h1', ['Tiêu đề'])), true);
  assert.equal(D.isEditable(tnode('p', ['a', tnode('br'), 'b'])), true);
  assert.equal(D.isEditable(tnode('p', ['a ', tnode('b', ['đậm'])])), false);
  assert.equal(D.isEditable(tnode('p', ['  '])), false);
  assert.equal(D.isEditable(tnode('p')), false);
  for (const t of ['textarea', 'script', 'style', 'xmp', 'noembed', 'noframes', 'plaintext', 'body']) assert.equal(D.isEditable(tnode(t, ['x'])), false, t);
  assert.equal(D.isEditable(null), false);
});

test('applyTextEdit: refuses a node that is not editable (a forged edit cannot rewrite a script or xmp)', () => {
  for (const t of ['script', 'style', 'xmp']) {
    const n = tnode(t, ['old']);
    const d = { body: { children: [n] }, documentElement: { outerHTML: 'X' }, doctype: null };
    assert.equal(D.applyTextEdit('', [0], 'old', '</' + t + '><img src=x onerror=alert(1)>', () => d), null, t);
  }
});

test('editKey: Enter commits, Shift+Enter breaks, Escape cancels; Enter while composing (IME) does nothing', () => {
  assert.equal(X.editKey({ key: 'Enter' }), 'commit');
  assert.equal(X.editKey({ key: 'Enter', shiftKey: true }), 'break');
  assert.equal(X.editKey({ key: 'Escape' }), 'cancel');
  assert.equal(X.editKey({ key: 'Enter', isComposing: true }), null);
  assert.equal(X.editKey({ key: 'Enter', keyCode: 229 }), null);
  assert.equal(X.editKey({ key: 'Process', keyCode: 229 }), null);
  assert.equal(X.editKey({ key: 'a' }), null);
});

test('route: edit only from the overlay frame while text editing, never from canvas frames or present', () => {
  const win = (n) => ({ n }), over = { el: { contentWindow: win('o') }, tok: 'O' }, cf = { el: { contentWindow: win('c') }, tok: 'C' };
  const ev = (source, t) => ({ source, data: { t, k: 'edit', path: [0], old: 'a', text: 'b' } });
  assert.equal(D.route(ev(over.el.contentWindow, 'O'), over, [cf], false), null);
  assert.equal(D.route(ev(over.el.contentWindow, 'O'), over, [cf], false, false), null);
  assert.equal(D.route(ev(cf.el.contentWindow, 'C'), over, [cf], false, true), null);
  assert.equal(D.route(ev(over.el.contentWindow, 'O'), over, [cf], true, true), null);
  const r = D.route(ev(over.el.contentWindow, 'O'), over, [cf], false, true);
  assert.equal(r.f, over);
  assert.equal(r.m.text, 'b');
});

test('withBridge: edit mode adds the text-editing script and turns off prototype links', () => {
  const plainB = D.withBridge('<body></body>', 'tok');
  const ed = D.withBridge('<body></body>', 'tok', true);
  assert.ok(!plainB.includes('contentEditable'));
  assert.ok(ed.includes('contentEditable'));
  assert.ok(ed.includes('("tok",true)'));
  assert.ok(plainB.includes('("tok",false)'));
  assert.ok(ed.endsWith('</body>'));
  // The frame script runs without the runtime's scope: a pointerdown on a heading must make it editable there.
  const src = ed.slice(ed.lastIndexOf('<script>(') + 8, ed.lastIndexOf('</script>'));
  const on = {}, body = { nodeName: 'BODY', contains: () => true, children: [] };
  const hd = tnode('h1', ['Tiêu đề']);
  hd.parentElement = body;
  body.children.push(hd);
  vm.runInNewContext(src, { addEventListener: (k, fn) => { on[k] = fn; }, parent: {}, document: { body, createElement: () => ({}), head: { append() {} } } });
  on.pointerdown({ target: hd, stopImmediatePropagation() {} });
  assert.equal(hd.contentEditable, 'true');
});

// A writer with a fake clock and a recorded send; apply is a plain string replace.
function rig(opts = {}) {
  const timers = [], sent = [], refused = [], shown = [], done = [];
  const resolveSend = [];
  const w = X.writer({
    later: (fn, ms) => (timers.push({ fn, ms }), timers.length),
    cancel: (t) => { if (timers[t - 1]) timers[t - 1].fn = null; },
    apply: (html, path, old, text) => (html.includes(`>${old}<`) ? html.replace(`>${old}<`, `>${text}<`) : null),
    html: (id) => opts.stored?.[id] ?? '',
    send: (ops) => (sent.push(plain(ops)), new Promise((r) => resolveSend.push(r))),
    onSent: (id, html, undo) => shown.push({ id, html, undo }),
    onRefused: (id, text, why) => refused.push({ id, text, why }),
    onDone: () => done.push(1),
    max: opts.max,
  });
  const tick = () => { const t = timers.splice(0); t.forEach((x) => x.fn?.()); };
  const reply = async (r) => { resolveSend.shift()(r); await new Promise((ok) => setImmediate(ok)); };
  const ok = (seq) => reply({ ok: true, refused: [], skipped: [], seq });
  return { w, timers, sent, refused, shown, done, tick, reply, ok };
}
const H0 = '<h1>Xin chào</h1><p>Mô tả</p>';
const html = (id, h) => ({ op: 'set', coll: 'html', id, data: { html: h } });
const ed = (path, old, text) => ({ path, old, text });

test('writer: edits within 1 s on one artboard go as one write guarded by the seq the frame was built at', () => {
  const t = rig();
  t.w.hello([{ coll: 'html', id: 'a', seq: 7, data: { html: H0 } }, { coll: 'artboards', id: 'a', seq: 9 }]);
  t.w.framed('a', H0);
  t.w.edit('a', ed([0], 'Xin chào', 'Chào bạn'));
  t.w.edit('a', ed([1], 'Mô tả', 'Mô tả mới'));
  assert.equal(t.timers.length, 1);
  assert.equal(t.timers[0].ms, 1000);
  assert.equal(t.sent.length, 0);
  t.tick();
  const out = '<h1>Chào bạn</h1><p>Mô tả mới</p>';
  assert.deepEqual(t.sent, [[{ op: 'patch', coll: 'html', id: 'a', fields: { html: out }, if_seq: 7 }]]);
  assert.deepEqual(plain(t.shown), [{ id: 'a', html: out, undo: false }]);
  assert.equal(t.w.busy, true);
});

test('writer: the next write on an artboard waits for the last one’s result and is guarded by the seq it returned', async () => {
  const t = rig();
  t.w.hello([{ coll: 'html', id: 'a', seq: 7, data: { html: H0 } }]);
  t.w.framed('a', H0);
  t.w.edit('a', ed([0], 'Xin chào', 'Một'));
  t.tick();
  t.w.edit('a', ed([0], 'Một', 'Hai'));
  t.tick();
  assert.equal(t.sent.length, 1, 'held while the first is in flight');
  await t.ok(12);
  assert.equal(t.sent.length, 2);
  assert.deepEqual(t.sent[1][0], { op: 'patch', coll: 'html', id: 'a', fields: { html: '<h1>Hai</h1><p>Mô tả</p>' }, if_seq: 12 });
  await t.ok(13);
  assert.equal(t.w.busy, false);
  assert.equal(t.done.length, 2, 'the page repaints (undo button) when each write resolves');
});

test('writer: an edit on another artboard is never merged into a pending one, even while that one waits (slow echo)', async () => {
  const t = rig();
  const X0 = '<h1>Hi</h1><b>Đăng ký</b>', Y0 = '<h1>Y</h1><b>Đăng ký</b>';
  t.w.hello([{ coll: 'html', id: 'X', seq: 5, data: { html: X0 } }, { coll: 'html', id: 'Y', seq: 6, data: { html: Y0 } }]);
  const bx = t.w.framed('X', X0);
  t.w.edit('X', ed([0], 'Hi', 'Hello'));
  t.tick();
  t.w.edit('X', ed([0], 'Hello', 'Hey'));
  t.tick();
  const by = t.w.framed('Y', Y0);
  t.w.edit('Y', ed([1], 'Đăng ký', 'Mua ngay'));
  t.tick();
  assert.deepEqual(t.sent[1], [{ op: 'patch', coll: 'html', id: 'Y', fields: { html: '<h1>Y</h1><b>Mua ngay</b>' }, if_seq: 6 }]);
  // A forged or late edit naming Y with X's base is dropped.
  t.w.edit('Y', ed([0], 'Hi', 'x'), bx);
  t.w.batch([html('X', '<h1>Hello</h1><b>Đăng ký</b>')], 7);
  await t.ok(7);
  assert.deepEqual(t.sent[2], [{ op: 'patch', coll: 'html', id: 'X', fields: { html: '<h1>Hey</h1><b>Đăng ký</b>' }, if_seq: 7 }]);
  assert.equal(t.sent.length, 3);
  assert.equal(by.html, '<h1>Y</h1><b>Đăng ký</b>', 'Y’s base untouched until its own write resolves');
  assert.deepEqual(plain(t.refused), []);
});

test('writer: never stuck after a reconnect that replays newer HTML: the held write goes, is refused, and the box shows', async () => {
  const t = rig();
  t.w.hello([{ coll: 'html', id: 'X', seq: 5, data: { html: '<h1>Hi</h1>' } }]);
  t.w.framed('X', '<h1>Hi</h1>');
  t.w.edit('X', ed([0], 'Hi', 'Hello'));
  t.tick();
  t.w.edit('X', ed([0], 'Hello', 'Hey'));
  t.tick();
  t.w.hello([{ coll: 'html', id: 'X', seq: 8, data: { html: '<h1>Claude</h1>' } }]);
  t.w.batch([html('Z', 'z')], 9);
  await t.ok(6);
  assert.equal(t.sent.length, 2);
  assert.equal(t.sent[1][0].if_seq, 6);
  await t.reply({ ok: false, refused: ['X'], skipped: [], error: 'dữ liệu đã bị thay đổi' });
  assert.deepEqual(plain(t.refused), [{ id: 'X', text: 'Hey', why: 'changed' }]);
  assert.equal(t.w.busy, false);
  assert.equal(t.w.canUndo, true);
});

test('writer: a remote change inside the window keeps the frame’s guard, so the server refuses; the box gets the person’s text', async () => {
  const t = rig();
  t.w.hello([{ coll: 'html', id: 'a', seq: 7, data: { html: H0 } }]);
  t.w.framed('a', H0);
  t.w.edit('a', ed([0], 'Xin chào', 'Dòng 1' + LB + 'Dòng 2'));
  t.w.batch([html('a', '<h1>Khác</h1>')], 8);
  t.w.hello([]);
  assert.equal(t.sent.length, 0, 'a stream batch or hello does not cut the 1 s window');
  t.tick();
  assert.equal(t.sent[0][0].if_seq, 7);
  await t.reply({ ok: false, refused: ['a'], skipped: [], error: 'dữ liệu đã bị thay đổi' });
  assert.deepEqual(plain(t.refused), [{ id: 'a', text: 'Dòng 1\nDòng 2', why: 'changed' }]);
  assert.equal(t.w.busy, false);
  assert.equal(t.w.canUndo, false);
});

test('writer: a refusal also drops the edits held behind it and puts their text in the same box', async () => {
  const t = rig();
  t.w.framed('a', H0);
  t.w.edit('a', ed([0], 'Xin chào', 'Một'));
  t.tick();
  t.w.edit('a', ed([1], 'Mô tả', 'Hai'));
  t.tick();
  await t.reply({ ok: false, refused: ['a'], skipped: [], error: 'dữ liệu đã bị thay đổi' });
  assert.equal(t.sent.length, 1);
  assert.deepEqual(plain(t.refused), [{ id: 'a', text: 'Một\n\nHai', why: 'changed' }]);
  assert.equal(t.w.busy, false);
});

test('writer: text that no longer matches the frame’s HTML is refused locally, nothing sent', () => {
  const t = rig();
  t.w.framed('a', H0);
  t.w.edit('a', ed([0], 'Không có', 'Mới'));
  t.tick();
  assert.equal(t.sent.length, 0);
  assert.deepEqual(plain(t.refused), [{ id: 'a', text: 'Mới', why: 'changed' }]);
});

test('writer: over 700 KB is refused locally with the limit message', () => {
  const t = rig({ max: 40 });
  t.w.framed('a', H0);
  t.w.edit('a', ed([0], 'Xin chào', 'đ'.repeat(10)));
  t.tick();
  assert.equal(t.sent.length, 0);
  assert.equal(t.refused[0].why, 'HTML của artboard tối đa 700 KB');
});

test('writer: an edit for another artboard than its frame is ignored', () => {
  const t = rig();
  t.w.framed('a', H0);
  t.w.edit('b', ed([0], 'Xin chào', 'x'));
  assert.equal(t.timers.length, 0);
});

test('writer: framing the same HTML again keeps the frame’s base (a rebuild keeps its guard)', async () => {
  const t = rig();
  t.w.hello([{ coll: 'html', id: 'a', seq: 7, data: { html: H0 } }]);
  const b1 = t.w.framed('a', H0);
  t.w.edit('a', ed([0], 'Xin chào', 'Một'));
  t.tick();
  const b2 = t.w.framed('a', '<h1>Một</h1><p>Mô tả</p>');
  await t.ok(9);
  assert.equal(b2.seq, 9, 'a frame built from the HTML in flight takes its seq');
  assert.equal(b1.seq, 9);
  assert.equal(t.w.framed('a', '<h1>Một</h1><p>Mô tả</p>'), b2);
});

test('writer: undo writes back the element’s previous text with a guard; a refused undo shows the box', async () => {
  const t = rig({ stored: { a: H0 } });
  t.w.hello([{ coll: 'html', id: 'a', seq: 7, data: { html: H0 } }]);
  t.w.framed('a', H0);
  t.w.edit('a', ed([0], 'Xin chào', 'Một'));
  t.tick();
  assert.equal(t.w.undo(), false, 'not while in flight');
  await t.ok(9);
  assert.equal(t.w.canUndo, true);
  assert.equal(t.w.undo(), true);
  assert.deepEqual(t.sent[1], [{ op: 'patch', coll: 'html', id: 'a', fields: { html: H0 }, if_seq: 9 }]);
  assert.equal(t.shown[1].undo, true);
  await t.reply({ ok: false, refused: ['a'], skipped: [], error: 'dữ liệu đã bị thay đổi' });
  assert.deepEqual(plain(t.refused), [{ id: 'a', text: 'Xin chào', why: 'changed' }]);
  assert.equal(t.w.canUndo, false);
});

test('writer: undo of an artboard not on screen uses its stored HTML and last seen seq', async () => {
  const one = '<h1>Một</h1><p>Mô tả</p>';
  const t = rig({ stored: { a: one } });
  t.w.hello([{ coll: 'html', id: 'a', seq: 7, data: { html: H0 } }]);
  t.w.framed('a', H0);
  t.w.edit('a', ed([0], 'Xin chào', 'Một'));
  t.tick();
  await t.ok(9);
  t.w.framed('b', '<h1>B</h1>');
  assert.equal(t.w.undo(), true);
  assert.deepEqual(t.sent[1][0], { op: 'patch', coll: 'html', id: 'a', fields: { html: H0 }, if_seq: 9 });
});

test('writer: flush sends pending edits at once (leaving the view); a refused write for another reason names it', async () => {
  const t = rig();
  t.w.framed('a', H0);
  t.w.edit('a', ed([0], 'Xin chào', 'x'));
  t.w.flush();
  assert.equal(t.sent.length, 1);
  assert.equal(t.sent[0][0].if_seq, 0);
  await t.reply({ ok: false, refused: ['a'], skipped: [], error: 'Không đủ quyền' });
  assert.equal(t.refused[0].why, 'Không đủ quyền');
});

test('writer: a late edit from a frame just replaced (blur commit on a click) is guarded by that frame’s base', () => {
  const t = rig();
  t.w.hello([{ coll: 'html', id: 'a', seq: 7, data: { html: H0 } }]);
  const old = t.w.framed('a', H0);
  t.w.framed('b', '<h1>B</h1>');
  t.w.edit('a', ed([0], 'Xin chào', 'Muộn'), old);
  t.tick();
  assert.deepEqual(t.sent[0], [{ op: 'patch', coll: 'html', id: 'a', fields: { html: '<h1>Muộn</h1><p>Mô tả</p>' }, if_seq: 7 }]);
});

test('hear: a dropped text-mode frame is heard for edits only, and only until its deadline', () => {
  const win = (n) => ({ n }), over = { el: { contentWindow: win('o') }, tok: 'O' }, old = { el: { contentWindow: win('x') }, tok: 'X', id: 'a' };
  const ev = (source, t, k = 'edit') => ({ source, data: k === 'edit' ? { t, k, path: [0], old: 'a', text: 'b' } : { t, k, name: 'A' } });
  const last = { f: old, until: 1000 };
  assert.equal(D.hear(ev(old.el.contentWindow, 'X'), over, [], false, false, last, 999).f, old);
  assert.equal(D.hear(ev(old.el.contentWindow, 'X'), over, [], false, false, last, 1001), null);
  assert.equal(D.hear(ev(old.el.contentWindow, 'X', 'goto'), over, [], false, false, last, 999), null);
  assert.equal(D.hear(ev(old.el.contentWindow, 'O'), over, [], false, false, last, 999), null);
  assert.equal(D.hear(ev(over.el.contentWindow, 'O', 'goto'), over, [], false, false, last, 999).m.k, 'goto');
  assert.equal(D.hear(ev(old.el.contentWindow, 'X'), over, [], false, false, null, 0), null);
});

test('applyTextEdit: an element emptied by an edit can be filled again (undo of a clear); raw-text targets still refused', () => {
  const h = tnode('h1', []);
  const d = { body: { children: [h] }, documentElement: { outerHTML: 'X' }, doctype: null };
  assert.equal(D.applyTextEdit('', [0], '', 'Tiêu đề cũ', () => d), 'X');
  assert.equal(D.textOf(h), 'Tiêu đề cũ');
  const sc = tnode('script', []);
  assert.equal(D.applyTextEdit('', [0], '', 'alert(1)', () => ({ body: { children: [sc] }, documentElement: { outerHTML: 'X' }, doctype: null })), null);
});

test('writer: clearing an element’s text and undoing it restores the text (real applyTextEdit)', async () => {
  const doc = (s) => {
    const m = /^<h1>(.*)<\/h1>$/.exec(s), h = tnode('h1', m[1] ? [m[1]] : []);
    return { body: { children: [h] }, doctype: null, get documentElement() { return { outerHTML: '<h1>' + D.textOf(h) + '</h1>' }; } };
  };
  const timers = [], sent = [], refused = [], res = [];
  const w = X.writer({
    later: (fn) => (timers.push(fn), timers.length), cancel() {},
    apply: (html, path, old, text) => D.applyTextEdit(html, path, old, text, doc),
    html: () => '', send: (ops) => (sent.push(plain(ops)), new Promise((r) => res.push(r))),
    onSent() {}, onRefused: (id, text, why) => refused.push(why),
  });
  w.hello([{ coll: 'html', id: 'a', seq: 3, data: { html: '<h1>Cũ</h1>' } }]);
  w.framed('a', '<h1>Cũ</h1>');
  w.edit('a', { path: [0], old: 'Cũ', text: '' });
  timers.splice(0).forEach((f) => f());
  assert.equal(sent[0][0].fields.html, '<h1></h1>');
  res.shift()({ ok: true, refused: [], skipped: [], seq: 4 });
  await new Promise((ok) => setImmediate(ok));
  assert.equal(w.undo(), true);
  assert.deepEqual(sent[1], [{ op: 'patch', coll: 'html', id: 'a', fields: { html: '<h1>Cũ</h1>' }, if_seq: 4 }]);
  assert.deepEqual(refused, []);
});

test('design: a final hello hides the bar controls, status, badge and people but keeps the title; a normal read-only hello keeps the badge', () => {
  const files = ['live@1.js', 'design-edit@1.js', 'design-comments@1.js', 'design-text@1.js', 'design@1.js'].map(read);
  const me = { id: 0, name: '', canEdit: false, client: 'r1' };
  const fin = boot(files, 'design');
  fin.streams[0].emit('hello', { seq: 1, final: true, me, snapshot: [] });
  assert.equal(fin.streams[0].closed, true);
  const bar = fin.find('dz-bar');
  for (const n of bar.children) assert.equal(n.hidden, !n.classList.contains('dz-title'), n.className);
  const ro = boot(files, 'design');
  ro.streams[0].emit('hello', { seq: 1, me, snapshot: [] });
  assert.equal(ro.find('dz-ro').hidden, false);
  assert.equal(ro.find('dz-side').hidden, false);
});

test('exportMode: only on a final hello; #only=<id> and #print=slides; bad ids and other hashes give null', () => {
  assert.equal(D.exportMode('#only=a', false), null);
  assert.equal(D.exportMode('#print=slides', undefined), null);
  assert.deepEqual(plain(D.exportMode('#only=c1:3', true)), { k: 'only', id: 'c1:3' });
  assert.deepEqual(plain(D.exportMode('#only=c1%3A3', true)), { k: 'only', id: 'c1:3' });
  assert.deepEqual(plain(D.exportMode('#print=slides', true)), { k: 'slides' });
  for (const h of ['#only=', '#only=a b', '#only=<x>', '#only=%E0%A4%A', '#only=' + 'x'.repeat(41), '#print=all', '', '#x']) assert.equal(D.exportMode(h, true), null, h);
});

test('printCSS: one named @page per size, each block on its page with a forced break, colours kept', () => {
  const css = D.printCSS([{ w: 1920, h: 1080 }, { w: 1080, h: 1920 }, { w: 1920, h: 1080 }]);
  assert.equal(css.match(/@page /g).length, 2);
  assert.match(css, /@page dz-p1920x1080\{size:1920px 1080px;margin:0\}/);
  assert.match(css, /@page dz-p1080x1920\{size:1080px 1920px;margin:0\}/);
  assert.match(css, /\.dz-p1080x1920\{page:dz-p1080x1920;width:1080px;height:1920px\}/);
  assert.match(css, /\.dz-xbox\{[^}]*break-after:page/);
  assert.match(css, /-webkit-print-color-adjust:exact;print-color-adjust:exact/);
});

const exportSnap = [
  { coll: 'meta', id: 'design', data: { v: 1, order: ['s2', 'w', 's1'] } },
  { coll: 'artboards', id: 's1', data: { name: 'Một', kind: 'slide', x: 0, y: 0, w: 1920, h: 1080 } },
  { coll: 'artboards', id: 'w', data: { name: 'Web', kind: 'web', x: 0, y: 2000, w: 1440, h: 900 } },
  { coll: 'artboards', id: 's2', data: { name: 'Hai', kind: 'slide', x: 3000, y: 0, w: 1080, h: 1920 } },
  { coll: 'html', id: 's1', data: { html: '<h1>1</h1>' } },
];
const designFiles = () => ['live@1.js', 'design-edit@1.js', 'design-comments@1.js', 'design-text@1.js', 'design@1.js'].map(read);
const meR = { id: 0, name: '', canEdit: false, client: 'r1' };
// The export layout: the visible root children and the frame titles of its blocks.
function exported(t) {
  const shown = t.root.kids.filter((n) => !n.hidden);
  const blocks = shown.length === 1 ? shown[0].kids.filter((n) => n.cls.has('dz-xbox')) : [];
  return { shown: shown.map((n) => n.className), titles: blocks.map((b) => b.kids.map((f) => f.tagName + ':' + f.title).join()), blocks };
}

test('design: a final hello with #print=slides shows only the slide frames, in canvas order, with the print CSS', () => {
  const t = boot(designFiles(), 'design', { hash: '#print=slides' });
  t.streams[0].emit('hello', { seq: 1, final: true, me: meR, snapshot: exportSnap });
  const x = exported(t);
  assert.deepEqual(x.shown, ['dz-xport']);
  assert.deepEqual(x.titles, ['IFRAME:Hai', 'IFRAME:Một']);
  assert.ok(x.blocks[0].cls.has('dz-p1080x1920'));
  assert.equal(x.blocks[0].children[0].attrs.sandbox, 'allow-scripts allow-forms allow-modals');
  assert.match(t.root.kids.at(-1).kids.find((n) => n.tagName === 'STYLE').textContent, /@page dz-p1920x1080/);
  assert.equal(t.window.__design.frames.size, 0, 'no canvas frames');
  assert.ok(t.root.cls.has('dz-export'));
});

test('design: a final hello with #only=<id> shows that frame alone at its size', () => {
  const t = boot(designFiles(), 'design', { hash: '#only=w' });
  t.streams[0].emit('hello', { seq: 1, final: true, me: meR, snapshot: exportSnap });
  const x = exported(t);
  assert.deepEqual(x.shown, ['dz-xport']);
  assert.deepEqual(x.titles, ['IFRAME:Web']);
  assert.equal(x.blocks[0].style.width, '1440px');
  assert.equal(x.blocks[0].style.height, '900px');
  assert.equal(t.window.__design.frames.size, 0);
});

test('design: the export hash is ignored on a normal hello and a final hello without it stays a thumbnail', () => {
  for (const [hash, final] of [['#print=slides', false], ['#only=w', false], ['', true]]) {
    const t = boot(designFiles(), 'design', { hash });
    t.streams[0].emit('hello', { seq: 1, final, me: meR, snapshot: exportSnap });
    assert.equal(t.root.cls.has('dz-export'), false, hash);
    assert.equal(t.find('dz-xport'), null, hash);
    assert.equal(t.find('dz-canvas').hidden, false, hash);
  }
});

test('design: the focus view "Tải PNG" posts export-png with the artboard id to the view page', () => {
  const t = boot(designFiles(), 'design');
  const got = [];
  t.window.parent = { postMessage: (m, o) => got.push([plain(m), o]) };
  t.streams[0].emit('hello', { seq: 1, me: meR, snapshot: exportSnap });
  t.emit('message', { source: t.window.parent, data: { k: 'export-ready' } });
  t.window.__design.openMode('focus', 's1');
  const png = t.find('dz-obar').kids.find((n) => n.textContent === 'Tải PNG');
  assert.ok(png, 'button present');
  assert.equal(png.hidden, false);
  png.fire('click');
  assert.deepEqual(got, [[{ k: 'export-png', artboard: 's1' }, '*']]);
});

test('design: "Tải PNG" is hidden when the page is not inside a view page', () => {
  const t = boot(designFiles(), 'design');
  t.window.parent = t.window;
  t.streams[0].emit('hello', { seq: 1, me: meR, snapshot: exportSnap });
  t.window.__design.openMode('focus', 's1');
  assert.equal(t.find('dz-obar').kids.find((n) => n.textContent === 'Tải PNG').hidden, true);
});

test('design: "Tải PNG" is hidden on a final hello even when embedded', () => {
  const t = boot(designFiles(), 'design');
  t.window.parent = { postMessage() {} };
  t.streams[0].emit('hello', { seq: 1, final: true, me: meR, snapshot: exportSnap });
  t.window.__design.openMode('focus', 's1');
  assert.equal(t.find('dz-obar').kids.find((n) => n.textContent === 'Tải PNG').hidden, true);
});

test('design: "Tải PNG" stays hidden until the view page itself says export is ready', () => {
  const t = boot(designFiles(), 'design');
  t.window.parent = { postMessage() {} };
  t.streams[0].emit('hello', { seq: 1, me: meR, snapshot: exportSnap });
  t.window.__design.openMode('focus', 's1');
  const png = () => t.find('dz-obar').kids.find((n) => n.textContent === 'Tải PNG');
  assert.equal(png().hidden, true, 'no ready message (public view, old version, export off)');
  t.emit('message', { source: {}, data: { k: 'export-ready' } });
  assert.equal(png().hidden, true, 'ready from another window');
  t.emit('message', { source: t.window.parent, data: { k: 'export-ready' } });
  assert.equal(png().hidden, false, 'shown once the parent is ready');
  t.window.__design.openMode('present', 's1');
  assert.equal(png().hidden, true, 'focus view only');
});

test('design: a toast never shows over an export layout', () => {
  const t = boot(designFiles(), 'design', { hash: '#print=slides' });
  t.streams[0].emit('hello', { seq: 1, final: true, me: meR, snapshot: exportSnap });
  t.window.__design.goto('nope');
  assert.equal(t.find('dz-toast').hidden, true);
  assert.deepEqual(exported(t).shown, ['dz-xport']);
});

// ---- mentions and deep links ----
// The view page sends name and token only, never emails.
const folk = [
  { name: 'Lê Văn An', token: '@an@a.example.com' },
  { name: 'Trần An', token: '@an@b.example.com' },
  { name: 'Bùi Tính', token: '@tinh' },
  { name: 'Đỗ Hà', token: '@ha' },
  { name: 'Chủ Trang', token: '@owner' },
];

test('mentions: the query is the @word before the caret, after a non-word character or the start', () => {
  assert.deepEqual(plain(C.mentionAt('Chào @ti', 8)), { start: 5, q: 'ti' });
  assert.deepEqual(plain(C.mentionAt('@', 1)), { start: 0, q: '' });
  assert.deepEqual(plain(C.mentionAt('(@an@b.ex', 9)), { start: 1, q: 'an@b.ex' });
  assert.equal(C.mentionAt('mail@ti', 7), null, 'part of an email');
  assert.equal(C.mentionAt('@ti xong', 8), null, 'a space ends it');
});

test('mentions: filter by name (accents and đ folded) or token, at most 6', () => {
  assert.deepEqual(C.matchPeople(folk, 'ti').map((p) => p.name), ['Bùi Tính']);
  assert.deepEqual(C.matchPeople(folk, 'do').map((p) => p.name), ['Đỗ Hà']);
  assert.deepEqual(C.matchPeople(folk, 'B.EX').map((p) => p.name), ['Trần An']);
  assert.deepEqual(C.matchPeople(folk, 'own').map((p) => p.name), ['Chủ Trang'], 'token local part');
  assert.equal(C.matchPeople(folk, '').length, 5);
  assert.equal(C.matchPeople(Array.from({ length: 9 }, (_, i) => ({ name: 'N' + i, token: '@n' + i })), 'n').length, 6);
});

test('mentions: word-start matches rank before mid-word ones, then the cap applies', () => {
  assert.deepEqual(C.matchPeople(folk, 'an').map((p) => p.name), ['Lê Văn An', 'Trần An', 'Chủ Trang']);
  const many = [...Array.from({ length: 6 }, (_, i) => ({ name: 'Xan ' + i, token: '@x' + i })), { name: 'An Cuối', token: '@cuoi' }];
  assert.equal(C.matchPeople(many, 'an')[0].name, 'An Cuối', 'a word-start match is never cut by mid-word ones');
});

test('mentions: only tokens of listed people are marked; the rest stays plain text', () => {
  assert.deepEqual(plain(C.mentionParts('Hi @Tinh. và @<b>x</b> @an mail@tinh @an@b.example.com', folk)), [
    { t: 'Hi ' }, { t: '@Tinh', m: true }, { t: '. và @<b>x</b> @an mail@tinh ' }, { t: '@an@b.example.com', m: true },
  ]);
  assert.deepEqual(plain(C.mentionParts('@<b>', folk)), [{ t: '@<b>' }]);
  assert.deepEqual(plain(C.mentionParts('không có', [])), [{ t: 'không có' }]);
  assert.deepEqual(plain(C.mentionParts('chào @~12, nhé', [{ name: 'Thành viên', token: '@~12' }])), [{ t: 'chào ' }, { t: '@~12', m: true }, { t: ', nhé' }]);
});

const meE = { id: 5, name: 'Tôi', canEdit: true, client: 'k5' };
const talkSnap = [
  ...exportSnap,
  { coll: 'comments', id: 'c1', data: { board: 's2', x: 0.5, y: 0.5, text: 'Xem @tinh và @<b>', by: 'An', uid: 1, at: 100 } },
];
function designAt(hash) {
  const t = boot(designFiles(), 'design', { hash });
  t.window.parent = { postMessage() {} };
  return t;
}
const say = (t, data) => t.emit('message', { source: t.window.parent, data });

test('mention picker: "ti" lists Tính; Enter inserts the token and a space; Escape closes only the picker', () => {
  const t = designAt('');
  t.streams[0].emit('hello', { seq: 1, me: meE, snapshot: talkSnap });
  say(t, { k: 'people', list: folk });
  const ta = t.find('dz-cinput'), pk = t.find('dz-mpick');
  ta.value = 'Chào @ti';
  ta.selectionStart = ta.selectionEnd = 8;
  ta.fire('input');
  assert.equal(pk.hidden, false);
  assert.equal(pk.attrs.role, 'listbox');
  assert.deepEqual(pk.kids.map((o) => [o.attrs.role, o.textContent]), [['option', 'Bùi Tính · @tinh']]);
  assert.equal(ta.attrs['aria-activedescendant'], pk.children[0].id);
  let stopped = 0;
  ta.fire('keydown', { key: 'Enter', preventDefault() {}, stopPropagation() { stopped++; } });
  assert.equal(ta.value, 'Chào @tinh ');
  assert.equal(ta.selectionStart, 11);
  assert.equal(pk.hidden, true);
  assert.equal(ta.attrs['aria-activedescendant'], undefined);
  ta.value = '@';
  ta.selectionStart = ta.selectionEnd = 1;
  ta.fire('input');
  assert.equal(pk.children.length, 5);
  ta.fire('keydown', { key: 'Escape', preventDefault() {}, stopPropagation() {} });
  assert.equal(pk.hidden, true);
  assert.equal(ta.value, '@', 'Escape kept the text');
});

test('mention picker: an ambiguous local part inserts the full-email token; arrows move the active option', () => {
  const t = designAt('');
  t.streams[0].emit('hello', { seq: 1, me: meE, snapshot: talkSnap });
  say(t, { k: 'people', list: folk });
  const ta = t.find('dz-cinput'), pk = t.find('dz-mpick');
  ta.value = '@an';
  ta.selectionStart = ta.selectionEnd = 3;
  ta.fire('input');
  assert.deepEqual(pk.kids.map((o) => o.textContent), ['Lê Văn An · @an@a.example.com', 'Trần An · @an@b.example.com', 'Chủ Trang · @owner'], 'word starts first');
  const key = (k) => ta.fire('keydown', { key: k, preventDefault() {}, stopPropagation() {} });
  key('ArrowDown');
  assert.equal(ta.attrs['aria-activedescendant'], pk.children[1].id);
  assert.equal(pk.children[1].attrs['aria-selected'], 'true');
  key('Enter');
  assert.equal(ta.value, '@an@b.example.com ');
});

test('mention picker: people from another window are ignored', () => {
  const t = designAt('');
  t.streams[0].emit('hello', { seq: 1, me: meE, snapshot: talkSnap });
  t.emit('message', { source: {}, data: { k: 'people', list: folk } });
  const ta = t.find('dz-cinput');
  ta.value = '@ti';
  ta.selectionStart = ta.selectionEnd = 3;
  ta.fire('input');
  assert.equal(t.find('dz-mpick').hidden, true);
});

test('deep link: #thread=c1 opens c1’s artboard in the focus view and selects the thread', () => {
  const t = designAt('#thread=c1');
  t.streams[0].emit('hello', { seq: 1, me: meE, snapshot: talkSnap });
  const g = t.window.__design;
  assert.deepEqual([g.mode?.k, g.mode?.id], ['focus', 's2']);
  assert.equal(g.comments.pick, 'c1');
  assert.equal(g.comments.open, true);
});

test('deep link: open-thread from the view page, before or after hello; unknown ids change nothing', () => {
  const t = designAt('');
  say(t, { k: 'open-thread', id: 'c1' });
  t.streams[0].emit('hello', { seq: 1, me: meE, snapshot: talkSnap });
  assert.equal(t.window.__design.mode?.id, 's2', 'held until the state arrives');
  const u = designAt('#thread=zz');
  u.streams[0].emit('hello', { seq: 1, me: meE, snapshot: talkSnap });
  say(u, { k: 'open-thread', id: 'zz' });
  assert.equal(u.window.__design.mode, null);
  assert.equal(u.window.__design.comments.pick, null);
  assert.equal(u.window.__design.comments.open, false);
  say(u, { k: 'open-thread', id: 'c1' });
  assert.equal(u.window.__design.mode?.id, 's2');
});

test('mentions: a rendered comment wraps listed tokens in span.mention and keeps the rest as text', () => {
  const t = designAt('#thread=c1');
  t.streams[0].emit('hello', { seq: 1, me: meE, snapshot: talkSnap });
  say(t, { k: 'people', list: folk });
  const txt = t.find('dz-ctext');
  assert.deepEqual(txt.kids.map((n) => [n.tagName, n.className, n.textContent]), [
    ['#TEXT', '', 'Xem '], ['SPAN', 'mention', '@tinh'], ['#TEXT', '', ' và @<b>'],
  ]);
});

test('mention picker: a scroll elsewhere or a resize closes it; scrolling the list or the box does not', () => {
  const t = designAt('');
  t.streams[0].emit('hello', { seq: 1, me: meE, snapshot: talkSnap });
  say(t, { k: 'people', list: folk });
  const ta = t.find('dz-cinput'), pk = t.find('dz-mpick');
  const open = () => { ta.value = '@'; ta.selectionStart = ta.selectionEnd = 1; ta.fire('input'); assert.equal(pk.hidden, false); };
  open();
  t.emit('scroll', { target: pk });
  t.emit('scroll', { target: ta });
  assert.equal(pk.hidden, false);
  t.emit('scroll', { target: {} });
  assert.equal(pk.hidden, true);
  open();
  t.emit('resize', {});
  assert.equal(pk.hidden, true);
});

test('mention picker: people entries without a name or token are dropped; email is never needed', () => {
  const t = designAt('');
  t.streams[0].emit('hello', { seq: 1, me: meE, snapshot: talkSnap });
  say(t, { k: 'people', list: [{ name: 'Bùi Tính', token: '@tinh' }, { name: 'X' }, null, { token: '@y' }] });
  const ta = t.find('dz-cinput');
  ta.value = '@';
  ta.selectionStart = ta.selectionEnd = 1;
  ta.fire('input');
  assert.deepEqual(t.find('dz-mpick').kids.map((o) => o.textContent), ['Bùi Tính · @tinh']);
});
