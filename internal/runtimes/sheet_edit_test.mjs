import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';

const read = (f) => readFileSync(new URL('./files/' + f, import.meta.url), 'utf8');

function load() {
  const window = {};
  const ctx = { window, document: { readyState: 'loading', addEventListener() {} } };
  vm.createContext(ctx);
  for (const f of ['live@1.js', 'sheet-engine@1.js', 'sheet-edit@1.js']) vm.runInContext(read(f), ctx);
  return { X: window.SheetEdit, E: window.SheetEngine, L: window.Live };
}
const { X, E, L } = load();
const plain = (v) => (v === undefined ? v : JSON.parse(JSON.stringify(v)));
// Values from the vm context have foreign prototypes, so compare as JSON.
const eq = (a, b, m) => assert.deepEqual(plain(a), plain(b), m);

// A sheet with tabs {name: [rows, cols]}; ids t1, t1:r1.., t1:c1..
function sheet(spec = { 'Trang tính 1': [50, 26] }) {
  const st = { meta: { sheet: { v: 1, title: '', tabs: [] } }, tabs: {}, rows: {}, cols: {} };
  Object.entries(spec).forEach(([name, [nr, nc]], ti) => {
    const t = 't' + (ti + 1);
    st.meta.sheet.tabs.push(t);
    st.tabs[t] = { name };
    E.nKeysBetween('', '', nr).forEach((at, i) => { st.rows[`${t}:r${i + 1}`] = { tab: t, at }; });
    E.nKeysBetween('', '', nc).forEach((at, i) => { st.cols[`${t}:c${i + 1}`] = { tab: t, at }; });
  });
  return st;
}
function ctxOf(st) {
  let n = 0;
  return { state: st, grid: E.loadGrid(st), id: () => 'n:' + ++n };
}
const apply = (st, ops) => L.applyOps(st, ops).state;
const A1 = (st, tab, a1) => {
  const g = E.loadGrid(st), p = g.parse(tab, a1);
  return st.rows[p.row][p.col];
};

test('moveSel: moves the active cell or extends the far corner, clamped', () => {
  const s = { r1: 2, c1: 2, r2: 2, c2: 2 };
  eq(plain(X.moveSel(s, 1, 0, 10, 5, false)), { r1: 3, c1: 2, r2: 3, c2: 2 });
  eq(plain(X.moveSel(s, 0, 1, 10, 5, true)), { r1: 2, c1: 2, r2: 2, c2: 3 });
  eq(plain(X.moveSel({ r1: 2, c1: 2, r2: 4, c2: 3 }, -9, 9, 10, 5, true)), { r1: 2, c1: 2, r2: 0, c2: 4 });
  eq(plain(X.moveSel({ r1: 2, c1: 2, r2: 4, c2: 3 }, 1, 0, 10, 5, false)), { r1: 3, c1: 2, r2: 3, c2: 2 });
  eq(plain(X.box({ r1: 4, c1: 3, r2: 1, c2: 0 })), { t: 1, b: 4, l: 0, r: 3 });
});

test('freshId skips ids already in any collection', () => {
  const st = { rows: { 'c:1': {} }, cols: { 'c:2': {} } };
  eq(X.freshId(st, 'c', 0), ['c:3', 3]);
  eq(X.freshId(st, 'c', 3), ['c:4', 4]);
});

test('insertOps: rows between neighbours, at the start and the end, keys strictly ordered', () => {
  const st = sheet({ S: [4, 2] }), c = ctxOf(st);
  const ops = X.insertOps(c, 't1', 'rows', 2, 2);
  assert.equal(ops.length, 2);
  const g = E.loadGrid(apply(st, ops));
  eq(g.rows.get('t1').ids, ['t1:r1', 't1:r2', 'n:1', 'n:2', 't1:r3', 't1:r4']);
  const g0 = E.loadGrid(apply(st, X.insertOps(ctxOf(st), 't1', 'rows', 0, 1)));
  assert.equal(g0.rows.get('t1').ids[0], 'n:1');
  const gc = E.loadGrid(apply(st, X.insertOps(ctxOf(st), 't1', 'cols', 2, 3)));
  eq(gc.cols.get('t1').ids.slice(2), ['n:1', 'n:2', 'n:3']);
});

test('insertOps between tied rows re-keys the later twin in the same batch', () => {
  const st = sheet({ S: [4, 1] });
  st.rows['t1:r3'] = { ...st.rows['t1:r3'], at: st.rows['t1:r2'].at }; // concurrent inserts gave equal keys
  const ops = X.insertOps(ctxOf(st), 't1', 'rows', 2, 1);
  eq(plain(ops.map((o) => [o.op, o.id])), [['patch', 't1:r3'], ['set', 'n:1']]);
  const g = E.loadGrid(apply(st, ops));
  eq(g.rows.get('t1').ids, ['t1:r1', 't1:r2', 'n:1', 't1:r3', 't1:r4']);
  const ats = g.rows.get('t1').ats;
  for (let i = 1; i < ats.length; i++) assert.ok(ats[i - 1] < ats[i], ats.join(' '));
});

test('removeOps: gone sets keep tab and at, drop cells; removing every row is refused', () => {
  const st = sheet({ S: [3, 2] });
  st.rows['t1:r2']['t1:c1'] = { in: 5 };
  const ops = X.removeOps(ctxOf(st), 't1', 'rows', 1, 1);
  eq(plain(ops), [{ op: 'set', coll: 'rows', id: 't1:r2', data: { tab: 't1', at: st.rows['t1:r2'].at, gone: 1 } }]);
  assert.throws(() => X.removeOps(ctxOf(st), 't1', 'rows', 0, 3), /hết/);
  assert.equal(X.removeOps(ctxOf(st), 't1', 'cols', 0, 1)[0].data.gone, 1);
});

test('inputOps: vi-VN numbers, quote prefix, NFC, booleans, formulas to id form with ","', () => {
  const st = sheet({ S: [5, 3] }), at = (text) => {
    const ops = X.inputOps(ctxOf(st), 't1', 0, 0, text);
    return ops[0].fields['t1:c1'];
  };
  eq(plain(at('1.234,5')), { in: 1234.5 });
  eq(plain(at('12,5%')), { in: 0.125 });
  eq(plain(at("'123")), { in: "'123" });
  eq(plain(at('é')), { in: 'é' });
  eq(plain(at('true')), { in: true });
  eq(plain(at('=SUM(A2;B3)')), { in: '=SUM({r:t1:r2,c:t1:c1},{r:t1:r3,c:t1:c2})' });
  eq(X.inputOps(ctxOf(st), 't1', 0, 0, ''), []); // nothing to clear: no op
});

test('inputOps keeps the cell format and clears to null only when nothing is left', () => {
  const st = sheet({ S: [3, 2] });
  st.rows['t1:r1']['t1:c1'] = { in: 1, fmt: { k: 'pct' }, b: true };
  eq(plain(X.inputOps(ctxOf(st), 't1', 0, 0, '0,5')[0].fields['t1:c1']), { in: 0.5, fmt: { k: 'pct' }, b: true });
  eq(plain(X.inputOps(ctxOf(st), 't1', 0, 0, '')[0].fields['t1:c1']), { fmt: { k: 'pct' }, b: true });
});

test('inputOps grows the extent for a formula beyond it, structure first', () => {
  const st = sheet({ S: [5, 3] });
  const ops = X.inputOps(ctxOf(st), 't1', 0, 0, '=E7+1');
  eq(ops.map((o) => o.coll), ['cols', 'cols', 'rows', 'rows', 'rows']);
  assert.equal(ops[2].op, 'set'); // new rows are sets
  const st2 = apply(st, ops);
  eq(E.loadGrid(st2).extent('t1'), [7, 5]);
  assert.equal(E.toA1Form(E.loadGrid(st2), 't1', A1(st2, 't1', 'A1').in), '=E7+1');
});

test('inputOps refuses unknown tabs, syntax errors and over-long input with a message', () => {
  const st = sheet({ S: [5, 3] });
  assert.throws(() => X.inputOps(ctxOf(st), 't1', 0, 0, "='Không có'!A1"), /Không có/);
  assert.throws(() => X.inputOps(ctxOf(st), 't1', 0, 0, '=SUM(1'), (e) => e.message.length > 0);
  assert.throws(() => X.inputOps(ctxOf(st), 't1', 0, 0, 'x'.repeat(10001)), /10\.000/);
});

test('inputOps past the last row creates the row with the cell inline', () => {
  const st = sheet({ S: [2, 2] });
  const ops = X.inputOps(ctxOf(st), 't1', 2, 1, 'x');
  assert.equal(ops.length, 1);
  assert.equal(ops[0].op, 'set');
  eq(plain(ops[0].data['t1:c2']), { in: 'x' });
});

test('inputOps with reach creates the row Enter moves into, even with no text change', () => {
  const st = sheet({ S: [2, 2] });
  const ops = X.inputOps(ctxOf(st), 't1', 1, 0, 'x', { ri: 2, ci: 0 });
  eq(ops.map((o) => `${o.coll}:${o.op}:${o.id}`), ['rows:set:n:1', 'rows:patch:t1:r2']);
  eq(X.inputOps(ctxOf(st), 't1', 1, 0, null, { ri: 2, ci: 0 }).map((o) => o.op), ['set']);
  eq(X.inputOps(ctxOf(st), 't1', 0, 0, null, { ri: 1, ci: 0 }), []);
});

test('clearOps skips cells a cut-paste just wrote', () => {
  const st = sheet({ S: [3, 2] });
  st.rows['t1:r1']['t1:c1'] = { in: 1 };
  st.rows['t1:r1']['t1:c2'] = { in: 2 };
  eq(X.clearOps(ctxOf(st), 't1', { t: 0, b: 0, l: 0, r: 1 }, (r, c) => c === 1), [{ op: 'patch', coll: 'rows', id: 't1:r1', fields: { 't1:c1': null } }]);
});

test('pasteOps: a block becomes one patch per row; past the end grows, columns first', () => {
  const st = sheet({ S: [3, 2] });
  const clip = X.textClip(E.parsePaste('1\t2\t3\n4\t5\t6\n7\t8\t9\n'));
  const ops = X.pasteOps(ctxOf(st), 't1', { t: 1, b: 1, l: 0, r: 0 }, clip);
  eq(ops.map((o) => `${o.coll}:${o.op}`), ['cols:set', 'rows:set', 'rows:patch', 'rows:patch']);
  const st2 = apply(st, ops);
  eq(plain(A1(st2, 't1', 'C4')), { in: 9 });
  eq(plain(A1(st2, 't1', 'A2')), { in: 1 });
});

test('paste of 500 rows: 500 record ops in chunks of 100, structure in the first chunk', () => {
  const st = sheet({ S: [50, 26] });
  const text = Array.from({ length: 500 }, (_, i) => `${i}\tdòng ${i}\t=A${i + 1}*2`).join('\n');
  const ops = X.pasteOps(ctxOf(st), 't1', { t: 0, b: 0, l: 0, r: 0 }, X.textClip(E.parsePaste(text)));
  assert.equal(ops.length, 500);
  const parts = X.chunks(ops);
  eq(parts.map((p) => p.length), [100, 100, 100, 100, 100]);
  const st2 = apply(st, ops);
  eq(E.loadGrid(st2).extent('t1'), [500, 26]);
  assert.equal(E.evalAll(st2).get(E.cellKey('t1', E.loadGrid(st2).rowId('t1', 500), 't1:c3')).v, 998);
  // Every new row's set comes after nothing it needs: no new columns here, so patches first is fine too.
  assert.ok(ops.slice(0, 50).every((o) => o.op === 'patch') || ops.slice(0, 50).every((o) => o.op === 'set'));
});

test('chunks keep new columns ahead of the rows that use them', () => {
  const st = sheet({ S: [2, 2] });
  const text = Array.from({ length: 150 }, () => 'a\tb\tc\td\te').join('\n');
  const ops = X.pasteOps(ctxOf(st), 't1', { t: 0, b: 0, l: 0, r: 0 }, X.textClip(E.parsePaste(text)));
  const parts = X.chunks(ops);
  eq(parts.map((p) => p.length), [100, 53]);
  eq(parts[0].slice(0, 4).map((o) => o.coll), ['cols', 'cols', 'cols', 'rows']);
});

test('check: limits on columns, records and ops per action', () => {
  const st = sheet({ S: [2, 2] });
  const wide = X.textClip(E.parsePaste(Array.from({ length: 201 }, () => 'x').join('\t')));
  assert.throws(() => X.pasteOps(ctxOf(st), 't1', { t: 0, b: 0, l: 0, r: 0 }, wide), /200 cột/);
  const ok = X.textClip(E.parsePaste(Array.from({ length: 200 }, () => 'x').join('\t')));
  assert.equal(X.check(st, X.pasteOps(ctxOf(st), 't1', { t: 0, b: 0, l: 0, r: 0 }, ok)), null);
  // Over 2,000 ops is chunked by the caller, not refused.
  const tall = X.textClip(E.parsePaste(Array.from({ length: 2001 }, () => 'x').join('\n')));
  assert.equal(X.check(st, X.pasteOps(ctxOf(st), 't1', { t: 0, b: 0, l: 0, r: 0 }, tall)), null);
  const big = sheet({ S: [9990, 2] });
  const ten = X.insertOps(ctxOf(big), 't1', 'rows', 9990, 10);
  assert.match(X.check(big, ten), /10\.000/);
  assert.equal(X.check(big, ten.slice(0, 5)), null);
});

test('copy then paste shifts relative refs, keeps $ refs and the source format', () => {
  const st = sheet({ S: [10, 4] });
  st.rows['t1:r1']['t1:c1'] = { in: '=B1*2+$C$1', fmt: { k: 'cur', cur: 'VND' } };
  st.rows['t1:r1']['t1:c2'] = { in: 3 };
  const c = ctxOf(st), clip = X.clipOf(c, 't1', { t: 0, b: 0, l: 0, r: 1 }, () => 'v');
  assert.equal(clip.text, 'v\tv');
  const ops = X.pasteOps(c, 't1', { t: 2, b: 2, l: 1, r: 1 }, clip);
  const st2 = apply(st, ops), g = E.loadGrid(st2);
  assert.equal(E.toA1Form(g, 't1', A1(st2, 't1', 'B3').in), '=C3*2+$C$1');
  eq(plain(A1(st2, 't1', 'B3').fmt), { k: 'cur', cur: 'VND' });
  eq(plain(A1(st2, 't1', 'C3')), { in: 3 });
});

test('paste tiles a clip into a selection that is a multiple of it', () => {
  const st = sheet({ S: [10, 4] });
  const ops = X.pasteOps(ctxOf(st), 't1', { t: 0, b: 3, l: 0, r: 1 }, X.textClip([['a']]));
  const st2 = apply(st, ops);
  for (const a of ['A1', 'B1', 'A4', 'B4']) eq(plain(A1(st2, 't1', a)), { in: 'a' });
});

test('fill down and right shift relative refs from the first row or column', () => {
  const st = sheet({ S: [10, 4] });
  st.rows['t1:r1']['t1:c2'] = { in: '=A1+1', b: true };
  let st2 = apply(st, X.fillOps(ctxOf(st), 't1', { t: 0, b: 3, l: 1, r: 1 }, 'down'));
  let g = E.loadGrid(st2);
  assert.equal(E.toA1Form(g, 't1', A1(st2, 't1', 'B4').in), '=A4+1');
  assert.equal(A1(st2, 't1', 'B4').b, true);
  // One-row selection fills from the row above.
  st2 = apply(st2, X.fillOps(ctxOf(st2), 't1', { t: 4, b: 4, l: 1, r: 1 }, 'down'));
  g = E.loadGrid(st2);
  assert.equal(E.toA1Form(g, 't1', A1(st2, 't1', 'B5').in), '=A5+1');
  st2 = apply(st2, X.fillOps(ctxOf(st2), 't1', { t: 0, b: 0, l: 1, r: 3 }, 'right'));
  g = E.loadGrid(st2);
  assert.equal(E.toA1Form(g, 't1', A1(st2, 't1', 'D1').in), '=C1+1');
});

test('clearOps drops inputs and keeps formats', () => {
  const st = sheet({ S: [3, 2] });
  st.rows['t1:r1']['t1:c1'] = { in: 1, b: true };
  st.rows['t1:r1']['t1:c2'] = { in: 2 };
  const ops = X.clearOps(ctxOf(st), 't1', { t: 0, b: 2, l: 0, r: 1 });
  eq(plain(ops), [{ op: 'patch', coll: 'rows', id: 't1:r1', fields: { 't1:c1': { b: true }, 't1:c2': null } }]);
});

test('styleOps: bold toggles as a group, fmt and decimals, colours and align validated', () => {
  const st = sheet({ S: [3, 2] });
  st.rows['t1:r1']['t1:c1'] = { in: 1, b: true };
  const box = { t: 0, b: 0, l: 0, r: 1 }, c = ctxOf(st);
  const on = X.styleOps(c, 't1', box, X.style.toggle(c, 't1', box, 'b'));
  eq(plain(on[0].fields), { 't1:c2': { b: true } }); // already-bold cells are not rewritten
  const st2 = apply(st, on), c2 = ctxOf(st2);
  const off = X.styleOps(c2, 't1', box, X.style.toggle(c2, 't1', box, 'b'));
  eq(plain(off[0].fields), { 't1:c1': { in: 1 }, 't1:c2': null });
  eq(plain(X.styleOps(c, 't1', box, X.style.fmt('cur', 'USD'))[0].fields['t1:c1']), { in: 1, b: true, fmt: { k: 'cur', cur: 'USD' } });
  eq(plain(X.style.fmt('')({ in: 1, fmt: { k: 'pct' } })), { in: 1 });
  const dec = X.style.decimals(1, (cell) => (cell?.in === 1.25 ? 2 : 0));
  eq(plain(dec({ in: 1.25 })), { in: 1.25, fmt: { k: 'num', d: 3 } });
  eq(plain(X.style.decimals(-1)({ in: 1, fmt: { k: 'pct', d: 0 } })), { in: 1, fmt: { k: 'pct', d: 0 } });
  eq(plain(X.style.decimals(1)({ in: 1, fmt: { k: 'cur', cur: 'USD' } })), { in: 1, fmt: { k: 'cur', cur: 'USD', d: 3 } });
  eq(plain(X.style.set('color', '#aa0000')({})), { color: '#aa0000' });
  eq(plain(X.style.set('color', 'red')({ color: '#aa0000' })), {});
  eq(plain(X.style.set('align', 'center')({})), { align: 'center' });
});

test('tabs: add with a free default name, rename rules, delete, move', () => {
  const st = sheet({ 'Trang tính 1': [2, 2], 'Trang tính 2': [2, 2] }), c = ctxOf(st);
  assert.equal(X.newTabName(c.grid), 'Trang tính 3');
  const add = X.addTabOps(c, 'Trang tính 3');
  assert.equal(add.length, 1 + 1 + 26 + 50);
  eq([add[0].coll, add[1].coll], ['tabs', 'meta']);
  const st2 = apply(st, add);
  eq(E.loadGrid(st2).extent('n:1'), [50, 26]);
  eq(plain(st2.meta.sheet.tabs), ['t1', 't2', 'n:1']);
  assert.throws(() => X.renameTabOps(c, 't1', 'trang TÍNH 2'), /đã có/);
  assert.throws(() => X.renameTabOps(c, 't1', 'a/b'), /không chứa/);
  assert.throws(() => X.renameTabOps(c, 't1', ''), /1–60/);
  eq(plain(X.renameTabOps(c, 't1', ' Chi phí ')), [{ op: 'patch', coll: 'tabs', id: 't1', fields: { name: 'Chi phí' } }]);
  eq(plain(X.renameTabOps(c, 't1', 'trang tính 1')[0].fields), { name: 'trang tính 1' });
  eq(plain(X.deleteTabOps(c, 't2')), [{ op: 'set', coll: 'tabs', id: 't2', data: { name: 'Trang tính 2', gone: 1 } }]);
  assert.throws(() => X.deleteTabOps(ctxOf(sheet({ A: [1, 1] })), 't1'), /cuối cùng/);
  eq(plain(X.moveTabOps(c, 't2', -1)[0].fields), { tabs: ['t2', 't1'] });
  eq(plain(X.moveTabOps(c, 't2', 1)), []);
  const many = sheet(Object.fromEntries(Array.from({ length: 20 }, (_, i) => ['T' + i, [1, 1]])));
  assert.match(X.check(many, X.addTabOps(ctxOf(many), 'X')), /20 trang/);
});

test('widthOps clamps to 20..2000 px', () => {
  const c = ctxOf(sheet({ S: [1, 1] }));
  eq(plain(X.widthOps(c, 't1:c1', 5.6)), [{ op: 'patch', coll: 'cols', id: 't1:c1', fields: { w: 20 } }]);
  assert.equal(X.widthOps(c, 't1:c1', 9999)[0].fields.w, 2000);
});

test('undo restores own values; redo re-applies; inverted ops are structure-ordered', () => {
  const st = sheet({ S: [3, 2] });
  st.rows['t1:r1']['t1:c1'] = { in: 1 };
  const ops = X.inputOps(ctxOf(st), 't1', 0, 0, '2');
  const entry = X.record(st, ops), st2 = apply(st, ops);
  const u = X.revert(entry, st2, 'undo');
  assert.equal(u.skipped, 0);
  const st3 = apply(st2, u.ops);
  eq(plain(A1(st3, 't1', 'A1')), { in: 1 });
  const r = X.revert(entry, st3, 'redo');
  eq(plain(A1(apply(st3, r.ops), 't1', 'A1')), { in: 2 });
});

test('undo never clobbers a newer remote value, cell by cell in the same row', () => {
  const st = sheet({ S: [3, 2] });
  const ops = X.pasteOps(ctxOf(st), 't1', { t: 0, b: 0, l: 0, r: 0 }, X.textClip([['a', 'b']]));
  const entry = X.record(st, ops);
  let s = apply(st, ops);
  s = apply(s, [{ op: 'patch', coll: 'rows', id: 't1:r1', fields: { 't1:c2': { in: 'remote' } } }]);
  const u = X.revert(entry, s, 'undo');
  assert.equal(u.skipped, 1);
  s = apply(s, u.ops);
  assert.equal(A1(s, 't1', 'A1'), undefined);
  eq(plain(A1(s, 't1', 'B1')), { in: 'remote' });
  // Redo re-applies only what undo restored.
  const r = X.revert(entry, s, 'redo');
  assert.equal(r.skipped, 1);
  s = apply(s, r.ops);
  eq(plain(A1(s, 't1', 'A1')), { in: 'a' });
  eq(plain(A1(s, 't1', 'B1')), { in: 'remote' });
});

test('undo of created rows marks them gone, unless someone typed into them; delete row undo restores cells', () => {
  const st = sheet({ S: [2, 2] });
  const ops = X.insertOps(ctxOf(st), 't1', 'rows', 2, 2);
  const entry = X.record(st, ops);
  let s = apply(st, ops);
  s = apply(s, [{ op: 'patch', coll: 'rows', id: 'n:2', fields: { 't1:c1': { in: 'theirs' } } }]);
  const u = X.revert(entry, s, 'undo');
  assert.equal(u.skipped, 1);
  eq(plain(u.ops), [{ op: 'set', coll: 'rows', id: 'n:1', data: { tab: 't1', at: ops[0].data.at, gone: 1 } }]);
  s = apply(s, u.ops);
  eq(E.loadGrid(s).extent('t1'), [3, 2]);
  // Delete a row with content, then undo.
  const st0 = sheet({ S: [3, 2] });
  st0.rows['t1:r2']['t1:c1'] = { in: 'keep' };
  const del = X.removeOps(ctxOf(st0), 't1', 'rows', 1, 1), e2 = X.record(st0, del);
  const back = apply(apply(st0, del), X.revert(e2, apply(st0, del), 'undo').ops);
  eq(plain(back.rows['t1:r2']), plain(st0.rows['t1:r2']));
});

test('forget drops refused records from an undo entry', () => {
  const st = sheet({ S: [3, 2] });
  const ops = X.pasteOps(ctxOf(st), 't1', { t: 0, b: 0, l: 0, r: 0 }, X.textClip([['a'], ['b']]));
  const entry = X.forget(X.record(st, ops), ['t1:r1']);
  eq(entry.changes.map((c) => c.id), ['t1:r2']);
});

test('toTSV round-trips through parsePaste, quoting tabs, newlines and quotes', () => {
  const m = [['a', 'b\tc', 'd\ne'], ['"q"', '', 'x']];
  eq(plain(E.parsePaste(X.toTSV(m))), m);
});

test('growth past the limits is refused before any keys are made', () => {
  const st = sheet({ S: [50, 26] });
  const t = performance.now();
  assert.throws(() => X.inputOps(ctxOf(st), 't1', 0, 0, '=A200000'), /10\.000 bản ghi/);
  assert.throws(() => X.inputOps(ctxOf(st), 't1', 0, 0, '=SUM(A1:A1000000)'), /10\.000 bản ghi/);
  assert.throws(() => X.inputOps(ctxOf(st), 't1', 0, 0, '=SUM(A1:ZZ2)'), /200 cột/);
  assert.ok(performance.now() - t < 1000);
  assert.equal(X.inputOps(ctxOf(st), 't1', 0, 0, '=A9000').filter((o) => o.coll === 'rows' && o.op === 'set').length, 8950);
});

test('paste refuses a cell over 10,000 characters, naming the cell', () => {
  const st = sheet({ S: [3, 3] });
  assert.throws(() => X.pasteOps(ctxOf(st), 't1', { t: 0, b: 0, l: 0, r: 0 }, X.textClip([['a', 'x'.repeat(10001)]])), /B1.*10\.000 ký tự/);
});

test('undo of a created column skips it once someone else typed into it', () => {
  const st = sheet({ S: [3, 2] });
  const ops = X.insertOps(ctxOf(st), 't1', 'cols', 1, 1), col = ops.find((o) => o.op === 'set').id;
  const entry = X.record(st, ops);
  let s = apply(st, ops);
  s = apply(s, [{ op: 'patch', coll: 'rows', id: 't1:r2', fields: { [col]: { in: 'B typed' } } }]);
  const u = X.revert(entry, s, 'undo');
  assert.equal(u.ops.filter((o) => o.coll === 'cols' && o.id === col).length, 0);
  assert.match(u.note, /cột/i);
  // Untouched, it is undone.
  const clean = X.revert(entry, apply(st, ops), 'undo');
  assert.equal(clean.ops.filter((o) => o.coll === 'cols' && o.id === col && o.data.gone === 1).length, 1);
  assert.equal(clean.note, null);
});

test('undo of a created tab is all or nothing: a rename or a typed cell by someone else keeps it', () => {
  const st = sheet({ S: [3, 2] });
  const ops = X.addTabOps(ctxOf(st), 'Trang tính 2'), tid = ops[0].id;
  const entry = X.record(st, ops), made = apply(st, ops);
  const firstRow = ops.find((o) => o.coll === 'rows').id, firstCol = ops.find((o) => o.coll === 'cols').id;
  for (const touch of [
    { op: 'patch', coll: 'tabs', id: tid, fields: { name: 'Bởi B' } },
    { op: 'patch', coll: 'rows', id: firstRow, fields: { [firstCol]: { in: 'x' } } },
  ]) {
    const s = apply(made, [touch]), u = X.revert(entry, s, 'undo');
    eq(plain(u.ops), []);
    assert.match(u.note, /trang tính/i);
    const g = E.loadGrid(apply(s, u.ops));
    assert.equal(g.rows.get(tid).ids.length, 50);
    assert.equal(g.cols.get(tid).ids.length, 26);
  }
  const u = X.revert(entry, made, 'undo');
  assert.equal(u.note, null);
  assert.equal(E.loadGrid(apply(made, u.ops)).tabs.length, 1);
});

test('undo of an own paste that grew columns removes those columns quietly; redo restores them', () => {
  const st = sheet({ S: [3, 2] });
  const ops = X.pasteOps(ctxOf(st), 't1', { t: 0, b: 0, l: 1, r: 1 }, X.textClip([['x', 'y', 'z']]));
  const entry = X.record(st, ops), s1 = apply(st, ops);
  eq(E.loadGrid(s1).extent('t1'), [3, 4]);
  const u = X.revert(entry, s1, 'undo'), s2 = apply(s1, u.ops);
  assert.equal(u.note, null);
  eq(E.loadGrid(s2).extent('t1'), [3, 2]);
  const r = X.revert(entry, s2, 'redo'), s3 = apply(s2, r.ops);
  eq(E.loadGrid(s3).extent('t1'), [3, 4]);
  eq(plain(A1(s3, 't1', 'D1')), { in: 'z' });
});
