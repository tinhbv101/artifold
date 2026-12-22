import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';
import { boot } from './testdata/fakedom.mjs';

const read = (f) => readFileSync(new URL('./files/' + f, import.meta.url), 'utf8');

function load(extra = {}) {
  // readyState 'loading' with a no-op listener keeps init() from touching the stub DOM.
  const window = {};
  const ctx = { window, document: { readyState: 'loading', addEventListener() {} }, ...extra };
  vm.createContext(ctx);
  for (const f of ['live@1.js', 'sheet-engine@1.js', 'sheet-edit@1.js', 'sheet@1.js']) vm.runInContext(read(f), ctx);
  return { U: window.SheetUI, E: window.SheetEngine };
}
const { U, E } = load();
const plain = (v) => JSON.parse(JSON.stringify(v));

test('offsets: prefix sums with per-id sizes and a default', () => {
  const sizes = { b: 40 };
  const off = U.offsets(['a', 'b', 'c'], (id) => sizes[id], 24);
  assert.deepEqual([...off], [0, 24, 64, 88]);
  assert.deepEqual([...U.offsets([], () => 0, 24)], [0]);
});

test('offsets: sizes outside 1..2000 or not numbers fall back to the default', () => {
  const s = { a: 0, b: -5, c: 'x', d: 3000, e: 7 };
  assert.deepEqual([...U.offsets(['a', 'b', 'c', 'd', 'e'], (id) => s[id], 10)], [0, 10, 20, 30, 40, 47]);
});

test('indexAt: binary search, clamped to the axis', () => {
  const off = U.offsets(['a', 'b', 'c'], () => 10, 10);
  assert.equal(U.indexAt(off, -5), 0);
  assert.equal(U.indexAt(off, 0), 0);
  assert.equal(U.indexAt(off, 9.9), 0);
  assert.equal(U.indexAt(off, 10), 1);
  assert.equal(U.indexAt(off, 29), 2);
  assert.equal(U.indexAt(off, 500), 2);
  assert.equal(U.indexAt(U.offsets([], () => 0, 10), 5), -1);
});

test('span: visible window with overscan, clamped; empty axis gives null', () => {
  const off = U.offsets(Array.from({ length: 100 }, (_, i) => 'r' + i), () => 20, 20);
  assert.deepEqual(plain(U.span(off, 0, 100, 2)), [0, 6]);
  assert.deepEqual(plain(U.span(off, 1000, 100, 2)), [48, 56]);
  assert.deepEqual(plain(U.span(off, 1990, 100, 2)), [97, 99]);
  assert.equal(U.span(U.offsets([], () => 0, 20), 0, 100, 2), null);
});

test('span on 10,000 rows stays a small window and is fast', () => {
  const ids = Array.from({ length: 10000 }, (_, i) => 'r' + i);
  const t0 = performance.now();
  const off = U.offsets(ids, () => undefined, 24);
  let n = 0;
  for (let y = 0; y < off[ids.length]; y += 97) {
    const [a, b] = U.span(off, y, 800, 4);
    n = Math.max(n, b - a + 1);
  }
  assert.ok(n <= 43, 'window rows ' + n);
  assert.ok(performance.now() - t0 < 200);
});

test('scroll anchor: a row inserted above keeps the first visible row in place', () => {
  const ids = Array.from({ length: 50 }, (_, i) => 'r' + i);
  const off = U.offsets(ids, () => 20, 20);
  const a = U.anchor(ids, off, 205);
  assert.deepEqual(plain(a), { id: 'r10', delta: 5 });
  const ids2 = ['x0', 'x1', ...ids];
  const off2 = U.offsets(ids2, () => 20, 20);
  assert.equal(U.restore(a, ids2, off2, 205), 245);
  // Anchor row gone: plain pixels.
  assert.equal(U.restore(a, ids2.filter((id) => id !== 'r10'), off2, 205), 205);
  assert.equal(U.restore(null, ids, off, 33), 33);
});

test('display: vi-VN formats, errors and kinds', () => {
  assert.deepEqual(plain(U.display({ k: 'num', v: 1234567 }, { in: 1234567, fmt: { k: 'num' } })), { text: '1.234.567', kind: 'num' });
  assert.deepEqual(plain(U.display({ k: 'num', v: 0.125 }, { in: 0.125, fmt: { k: 'pct' } })), { text: '12,5%', kind: 'num' });
  assert.deepEqual(plain(U.display({ k: 'num', v: 1500000 }, { fmt: { k: 'cur', cur: 'VND' } })), { text: '1.500.000 ₫', kind: 'num' });
  assert.deepEqual(plain(U.display({ k: 'num', v: 1234.5 }, { in: 1234.5 })), { text: '1234,5', kind: 'num' });
  assert.deepEqual(plain(U.display({ k: 'err', v: '#DIV/0!' }, { in: '=1/0' })), { text: '#DIV/0!', kind: 'err' });
  assert.deepEqual(plain(U.display({ k: 'bool', v: true }, { in: true })), { text: 'TRUE', kind: 'bool' });
  assert.deepEqual(plain(U.display({ k: 'str', v: 'chi phí' }, { in: 'chi phí' })), { text: 'chi phí', kind: 'str' });
  assert.deepEqual(plain(U.display(undefined, undefined)), { text: '', kind: '' });
  assert.deepEqual(plain(U.display({ k: 'empty' }, { b: true })), { text: '', kind: '' });
});

test('barText: formulas in A1 form, numbers with decimal comma, text as stored', () => {
  const st = {
    meta: { sheet: { v: 1, title: 't', tabs: ['t1', 't2'] } }, tabs: { t1: { name: 'Một' }, t2: { name: "Chi phí 'x'" } },
    cols: { a: { tab: 't1', at: 'a0' }, b: { tab: 't1', at: 'a1' }, z: { tab: 't2', at: 'a0' } },
    rows: { r1: { tab: 't1', at: 'a0' }, r2: { tab: 't1', at: 'a1' }, q: { tab: 't2', at: 'a0' } },
  };
  const g = E.loadGrid(st);
  assert.equal(U.barText(g, 't1', '=SUM({r:r1,c:a}:{r:r2,c:b})'), '=SUM(A1:B2)');
  assert.equal(U.barText(g, 't1', '={t:t2,r:q,c:z}*2'), "='Chi phí ''x'''!A1*2");
  assert.equal(U.barText(g, 't1', 1234.5), '1234,5');
  assert.equal(U.barText(g, 't1', true), 'TRUE');
  assert.equal(U.barText(g, 't1', "'=x"), "'=x");
  assert.equal(U.barText(g, 't1', undefined), '');
});

test('rangeLabel', () => {
  assert.equal(U.rangeLabel(2, 2, 2, 2), 'B2');
  assert.equal(U.rangeLabel(5, 4, 2, 2), 'B2:D5');
  assert.equal(U.rangeLabel(1, 27, 3, 28), 'AA1:AB3');
});

test('presence selection: ids only, round trip, junk refused', () => {
  const sel = { tab: 't1', r1: 'b9:3', c1: 'c', r2: 'x', c2: 'y' };
  const arr = U.selOut(sel);
  assert.deepEqual(plain(arr), ['t1', 'b9:3', 'c', 'x', 'y']);
  for (const id of arr) assert.match(id, /^[A-Za-z0-9_.~:@+-]{1,40}$/);
  assert.deepEqual(plain(U.selIn(arr)), sel);
  assert.equal(U.selIn(['t1', 'a']), null);
  assert.equal(U.selIn(null), null);
  assert.equal(U.selIn(['t1', 'a', 'b', 'c', 5]), null);
  assert.equal(U.selOut(null), null);
});

test('cellStyle: only validated values reach style properties', () => {
  assert.deepEqual(plain(U.cellStyle({ b: true, i: true, color: '#aa0000', bg: '#ffeeaa', align: 'center' })),
    { fontWeight: '650', fontStyle: 'italic', color: '#aa0000', background: '#ffeeaa', textAlign: 'center' });
  assert.deepEqual(plain(U.cellStyle({ color: 'red;x', bg: 'url(x)', align: 'justify', b: 'yes' })), {});
  assert.deepEqual(plain(U.cellStyle(undefined)), {});
});

test('cellOf: own cell objects only', () => {
  const row = Object.assign(Object.create(null), { tab: 't', at: 'a0', c1: { in: 1 }, c2: 5 });
  assert.deepEqual(plain(U.cellOf(row, 'c1')), { in: 1 });
  assert.equal(U.cellOf(row, 'c2'), null);
  assert.equal(U.cellOf(row, 'toString'), null);
  assert.equal(U.cellOf({}, '__proto__'), null);
  assert.equal(U.cellOf(undefined, 'c1'), null);
});

test('structural: only plain cell edits of live rows skip the layout rebuild', () => {
  const before = { rows: { r1: { tab: 't', at: 'a0', c: { in: 1 } } } };
  const same = { rows: { r1: { tab: 't', at: 'a0', c: { in: 2 } } } };
  const r = [{ coll: 'rows', id: 'r1' }];
  assert.equal(U.structural(r, before, same), false);
  assert.equal(U.structural(r, before, { rows: { r1: { tab: 't', at: 'a1', c: { in: 1 } } } }), true);
  assert.equal(U.structural(r, before, { rows: { r1: { tab: 't', at: 'a0', h: 40 } } }), true);
  assert.equal(U.structural(r, before, { rows: { r1: { tab: 't', at: 'a0', gone: 1 } } }), true);
  assert.equal(U.structural(r, before, { rows: {} }), true);
  assert.equal(U.structural([{ coll: 'rows', id: 'n' }], before, { rows: { ...before.rows, n: { tab: 't', at: 'b' } } }), true);
  assert.equal(U.structural([{ coll: 'cols', id: 'c' }], before, before), true);
  assert.equal(U.structural([{ coll: 'tabs', id: 't' }], before, before), true);
  assert.equal(U.structural([], before, before), false);
});

test('recalcOps: refs become sets of the current state', () => {
  const st = { rows: { r1: { tab: 't', at: 'a0' } } };
  assert.deepEqual(plain(U.recalcOps([{ coll: 'rows', id: 'r1' }, { coll: 'rows', id: 'gone' }], st)),
    [{ op: 'set', coll: 'rows', id: 'r1', data: { tab: 't', at: 'a0' } }, { op: 'delete', coll: 'rows', id: 'gone' }]);
});

test('fitRow: left text overflows into empty neighbours, numbers too wide show ####', () => {
  const m = (t) => t.length * 10; // 10 px per character
  const row = [
    { text: 'một đoạn dài', kind: 'str', w: 60 }, { text: '', kind: '', w: 60 }, { text: '', kind: '', w: 60 }, { text: 'x', kind: 'str', w: 60 },
  ];
  assert.deepEqual(plain(U.fitRow(row, m).map((c) => c.w)), [180, 60, 60, 60]);
  // Stops at the first cell with content.
  assert.deepEqual(plain(U.fitRow([{ text: 'a'.repeat(20), kind: 'str', w: 50 }, { text: 'b', kind: 'str', w: 50 }], m).map((c) => c.w)), [50, 50]);
  // Right- or centre-aligned text and errors stay clipped.
  assert.equal(U.fitRow([{ text: 'a'.repeat(20), kind: 'str', align: 'right', w: 50 }, { text: '', w: 50 }], m)[0].w, 50);
  assert.equal(U.fitRow([{ text: '#DIV/0!#DIV/0!', kind: 'err', w: 50 }, { text: '', w: 50 }], m)[0].w, 50);
  const n = U.fitRow([{ text: '1.234.567.890', kind: 'num', w: 60 }], m)[0];
  assert.equal(n.text, '####');
  assert.equal(U.fitRow([{ text: '12', kind: 'num', w: 60 }], m)[0].text, '12');
});

test('htmlRows: table cells by row from pasted HTML; null without a table', () => {
  const doc = {
    querySelectorAll: () => [{ cells: [{ textContent: 'a' }, { textContent: '1,5' }] }, { cells: [{ textContent: 'b' }] }],
  };
  assert.deepEqual(plain(U.htmlRows('<table>', () => doc)), [['a', '1,5'], ['b']]);
  assert.equal(U.htmlRows('x', () => ({ querySelectorAll: () => [] })), null);
});

test('menuSpec: desktop menu unchanged; touch adds clipboard and format; paste only with a clip', () => {
  const keys = (m) => plain(m.map((x) => x[0]));
  const desk = U.menuSpec(2, 1, {});
  assert.deepEqual(keys(desk), ['rowsAbove', 'rowsBelow', 'colsLeft', 'colsRight', '', 'delRows', 'delCols', 'clear']);
  assert.equal(desk[0][1], 'Chèn 2 dòng phía trên');
  assert.equal(desk[2][1], 'Chèn 1 cột bên trái');
  assert.equal(desk[6][1], 'Xoá 1 cột');
  const touch = U.menuSpec(1, 1, { touch: true });
  assert.deepEqual(keys(touch), ['copy', 'cut', '', 'rowsAbove', 'rowsBelow', 'colsLeft', 'colsRight', '', 'delRows', 'delCols', 'clear', '', 'format']);
  assert.deepEqual(keys(U.menuSpec(1, 1, { touch: true, clip: true })).slice(0, 4), ['copy', 'cut', 'paste', '']);
});

test('handleSel: dragging a handle keeps the opposite corner as the anchor', () => {
  const b = { t: 2, b: 5, l: 1, r: 3 };
  assert.deepEqual(plain(U.handleSel(b, 'end')), { r1: 2, c1: 1, r2: 5, c2: 3 });
  assert.deepEqual(plain(U.handleSel(b, 'start')), { r1: 5, c1: 3, r2: 2, c2: 1 });
});

test('vvBox: the sheet fits the visual viewport only when the keyboard shrinks it', () => {
  assert.equal(U.vvBox(null, 844), null);
  assert.equal(U.vvBox({ scale: 1, offsetTop: 0, height: 844 }, 844), null);
  assert.deepEqual(plain(U.vvBox({ scale: 1, offsetTop: 30, height: 480 }, 844)), { top: 30, height: 480 });
  // Pinch zoom is not a keyboard.
  assert.equal(U.vvBox({ scale: 2, offsetTop: 100, height: 422 }, 844), null);
});

test('sheet: a final hello hides toolbar, formula bar, status, badge and people; a normal read-only hello keeps the badge', () => {
  const files = ['live@1.js', 'sheet-engine@1.js', 'sheet-edit@1.js', 'sheet@1.js'].map(read);
  const me = { id: 0, name: '', canEdit: false, client: 'r1' };
  const fin = boot(files, 'sheet');
  fin.streams[0].emit('hello', { seq: 1, final: true, me, snapshot: [] });
  assert.equal(fin.streams[0].closed, true);
  // Status, badge and people live inside sh-bar.
  for (const cls of ['sh-tools', 'sh-bar']) assert.equal(fin.find(cls).hidden, true, cls);
  assert.equal(fin.find('sh-bar').kids.includes(fin.find('sh-side')), true);
  const ro = boot(files, 'sheet');
  ro.streams[0].emit('hello', { seq: 1, me, snapshot: [] });
  assert.equal(ro.find('sh-ro').hidden, false);
  assert.equal(ro.find('sh-bar').hidden, false);
});

test('sheet: a final hello paints no selection box; a normal read-only hello does', async () => {
  const files = ['live@1.js', 'sheet-engine@1.js', 'sheet-edit@1.js', 'sheet@1.js'].map(read);
  const me = { id: 0, name: '', canEdit: false, client: 'r1' };
  const snapshot = [{ coll: 'tabs', id: 't', data: { name: 'A' } }, { coll: 'rows', id: 'r', data: { tab: 't', at: 'a0' } }, { coll: 'cols', id: 'c', data: { tab: 't', at: 'a0' } }];
  const fin = boot(files, 'sheet');
  fin.streams[0].emit('hello', { seq: 1, final: true, me, snapshot });
  await fin.tick(100);
  assert.equal(fin.find('sh-sel').hidden, true);
  const ro = boot(files, 'sheet');
  ro.streams[0].emit('hello', { seq: 1, me, snapshot });
  await ro.tick(100);
  assert.equal(ro.find('sh-sel').hidden, false);
});

test('a cell with only a background gets readable ink, and only a text colour is lifted on dark paper', () => {
  const readable = (st) => plain(U.readable(st));
  assert.deepEqual(readable({ background: '#fdecea' }), { background: '#fdecea', color: '#2b2622' });
  assert.deepEqual(readable({ background: '#1f2937' }), { background: '#1f2937', color: '#ffffff' });
  assert.deepEqual(readable({ background: '#ddf3e4', color: '#1d6b37' }), { background: '#ddf3e4', color: '#1d6b37' });
  assert.deepEqual(readable({ fontWeight: '650' }), { fontWeight: '650' });
  assert.equal(readable({ color: '#000000' }).color, '#000000');
  assert.equal(load({ CSS: { supports: () => true } }).U.readable({ color: '#000000' }).color, 'oklch(from #000000 max(l, var(--tp-min-l)) c h)');
});
