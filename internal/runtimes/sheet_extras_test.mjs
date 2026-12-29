import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';
import { boot } from './testdata/fakedom.mjs';

const read = (f) => readFileSync(new URL('./files/' + f, import.meta.url), 'utf8');

function load() {
  const window = {};
  const ctx = { window, document: { readyState: 'loading', addEventListener() {} } };
  vm.createContext(ctx);
  for (const f of ['live@1.js', 'sheet-engine@1.js', 'sheet-edit@1.js', 'sheet-extras@1.js', 'sheet@1.js']) vm.runInContext(read(f), ctx);
  return { XT: window.SheetExtras, X: window.SheetEdit, E: window.SheetEngine, L: window.Live };
}
const { XT, X, E, L } = load();
const plain = (v) => (v === undefined ? v : JSON.parse(JSON.stringify(v)));
const eq = (a, b, ...m) => assert.deepEqual(plain(a), plain(b), ...m);

function sheet(rows, nr = 10, nc = 5) {
  const st = { meta: { sheet: { v: 1, title: '', tabs: ['t1'] } }, tabs: { t1: { name: 'S' } }, rows: {}, cols: {} };
  E.nKeysBetween('', '', nr).forEach((at, i) => { st.rows[`r${i + 1}`] = { tab: 't1', at }; });
  E.nKeysBetween('', '', nc).forEach((at, i) => { st.cols[`c${i + 1}`] = { tab: 't1', at }; });
  rows.forEach((row, i) => row.forEach((v, j) => { if (v !== null) st.rows[`r${i + 1}`][`c${j + 1}`] = { in: v }; }));
  const g = E.loadGrid(st);
  for (const row of Object.values(st.rows)) {
    for (const c of Object.values(row)) if (typeof c?.in === 'string' && c.in.startsWith('=')) c.in = E.toIdForm(g, 't1', c.in);
  }
  return st;
}
function ctxOf(st) {
  let n = 0;
  return { state: st, grid: E.loadGrid(st), id: () => 'n:' + ++n };
}
const valuesOf = (st) => new E.Recalc(st).values;
const apply = (st, ops) => L.applyOps(st, ops).state;
const inputAt = (st, a1) => {
  const g = E.loadGrid(st), p = g.parse('t1', a1), v = st.rows[p.row][p.col]?.in;
  return typeof v === 'string' ? E.toA1Form(g, 't1', v) : v;
};

test('ranges convert between A1 and id form and follow inserted rows', () => {
  const st = sheet([]), g = E.loadGrid(st);
  const id = XT.toIdRange(g, 't1', 'B2:C4');
  assert.equal(id, '{r:r2,c:c2}:{r:r4,c:c3}');
  eq(XT.boxOf(g, 't1', id), { t: 1, b: 3, l: 1, r: 2 });
  const st2 = apply(st, X.insertOps(ctxOf(st), 't1', 'rows', 0, 1));
  eq(XT.boxOf(E.loadGrid(st2), 't1', id), { t: 2, b: 4, l: 1, r: 2 });
  assert.equal(XT.boxOf(g, 't1', '{r:zz,c:c1}'), null);
  assert.throws(() => XT.toIdRange(g, 't1', 'B:B'));
});

test('chartData: first column labels, a text first row names the series, non-numbers are gaps', () => {
  const st = sheet([['Tháng', 'Thu', 'Chi'], ['T1', 10, 4], ['T2', 'x', 6], ['T3', '=B2*3', 9]]);
  const d = XT.chartData(E.loadGrid(st), valuesOf(st), 't1', { t: 0, b: 3, l: 0, r: 2 });
  eq(d, { labels: ['T1', 'T2', 'T3'], series: [{ name: 'Thu', values: [10, null, 30] }, { name: 'Chi', values: [4, 6, 9] }] });
  const one = XT.chartData(E.loadGrid(st), valuesOf(st), 't1', { t: 1, b: 3, l: 2, r: 2 });
  eq(one, { labels: ['1', '2', '3'], series: [{ name: 'Chuỗi 1', values: [4, 6, 9] }] });
});

test('chartShapes: one bar per value, a line per series, pie slices that close the circle', () => {
  const data = { labels: ['a', 'b', 'c'], series: [{ name: 'S1', values: [1, 2, null] }, { name: 'S2', values: [3, -1, 2] }] };
  const bars = XT.chartShapes('bar', data, 400, 240).filter((s) => s.cls === 'sx-bar');
  assert.equal(bars.length, 5);
  assert.ok(bars.every((b) => b.a.height >= 0 && b.a.width > 0));
  const gap = { labels: ['a', 'b', 'c'], series: [{ name: 'S1', values: [1, null, 2] }, { name: 'S2', values: [3, -1, 2] }] };
  const lines = XT.chartShapes('line', gap, 400, 240).filter((s) => s.t === 'polyline');
  assert.equal(lines.length, 3);
  const pie = XT.chartShapes('pie', { labels: ['a', 'b', 'c'], series: [{ name: 'S', values: [1, 1, 2] }] }, 300, 300);
  const slices = pie.filter((s) => s.cls === 'sx-slice');
  assert.equal(slices.length, 3);
  assert.ok(pie.some((s) => s.t === 'text' && s.text.includes('50')));
  assert.equal(XT.chartShapes('pie', { labels: [], series: [] }, 300, 300).filter((s) => s.cls === 'sx-slice').length, 0);
});

test('cfMatch: value rules', () => {
  const n = (v) => ({ k: 'num', v }), s = (v) => ({ k: 'str', v });
  assert.equal(XT.cfMatch({ rule: 'gt', a: 5 }, n(6)), true);
  assert.equal(XT.cfMatch({ rule: 'gt', a: 5 }, n(5)), false);
  assert.equal(XT.cfMatch({ rule: 'lt', a: 5 }, n(4)), true);
  assert.equal(XT.cfMatch({ rule: 'between', a: 9, b: 1 }, n(5)), true);
  assert.equal(XT.cfMatch({ rule: 'between', a: 1, b: 4 }, n(5)), false);
  assert.equal(XT.cfMatch({ rule: 'eq', a: 'Xong' }, s('xong')), true);
  assert.equal(XT.cfMatch({ rule: 'eq', a: 3 }, n(3)), true);
  assert.equal(XT.cfMatch({ rule: 'text', a: 'TRỄ' }, s('Giao trễ hạn')), true);
  assert.equal(XT.cfMatch({ rule: 'gt', a: 5 }, s('9')), false);
  assert.equal(XT.cfMatch({ rule: 'gt', a: 5 }, undefined), false);
});

test('cfStyles: rules colour their range; a colour scale runs white to the palette colour', () => {
  const st = sheet([[1, 'Xong'], [5, 'Mới'], [9, 'Xong']]);
  const g = E.loadGrid(st);
  st.condfmts = {
    f1: { tab: 't1', range: XT.toIdRange(g, 't1', 'B1:B3'), rule: 'eq', a: 'Xong', style: 'green' },
    f2: { tab: 't1', range: XT.toIdRange(g, 't1', 'A1:A3'), rule: 'scale', style: 'blue' },
    f3: { tab: 't1', range: XT.toIdRange(g, 't1', 'B1:B3'), rule: 'text', a: 'x', style: 'red', gone: 1 },
  };
  const style = XT.cfStyles(st, g, valuesOf(st), 't1');
  eq(style('r1', 'c2'), { background: XT.PALETTE.green.bg, color: XT.PALETTE.green.fg });
  assert.equal(style('r2', 'c2'), null);
  assert.equal(style('r1', 'c1').background, '#ffffff');
  assert.equal(style('r3', 'c1').background, XT.PALETTE.blue.solid);
  assert.match(style('r2', 'c1').background, /^#[0-9a-f]{6}$/);
  assert.equal(style('r9', 'c1'), null);
});

test('listFor and listOk: the dropdown of a cell and whether its value is one of the choices', () => {
  const st = sheet([['Mới'], ['Khác'], [null]]);
  const g = E.loadGrid(st);
  st.validations = { v1: { tab: 't1', range: XT.toIdRange(g, 't1', 'A1:A3'), list: ['Mới', 'Xong'] } };
  eq(XT.listFor(st, g, 't1', 'r2', 'c1'), ['Mới', 'Xong']);
  assert.equal(XT.listFor(st, g, 't1', 'r2', 'c2'), null);
  assert.equal(XT.listOk(['Mới', 'Xong'], 'Mới'), true);
  assert.equal(XT.listOk(['Mới', 'Xong'], 'Khác'), false);
  assert.equal(XT.listOk(['Mới', 'Xong'], ''), true);
});

test('viewIds: a per-user filter and sort keeps the header and never touches data', () => {
  const st = sheet([['Tên', 'Điểm'], ['An', 5], ['Bình', 9], ['Chi', null], ['Dũng', 7]], 5, 2);
  const vals = valuesOf(st), g = E.loadGrid(st), ids = g.rows.get('t1').ids;
  const valueOf = (id, col) => vals.get(E.cellKey('t1', id, col));
  const textOf = (id, col) => String(valueOf(id, col)?.v ?? '');
  eq(XT.viewIds(ids, { header: true, sort: { col: 'c2', desc: true }, filters: {} }, valueOf, textOf), ['r1', 'r3', 'r5', 'r2', 'r4']);
  eq(XT.viewIds(ids, { header: true, sort: null, filters: { c1: 'n' } }, valueOf, textOf), ['r1', 'r2', 'r3', 'r5']);
  eq(XT.viewIds(ids, { header: false, sort: { col: 'c1', desc: false }, filters: {} }, valueOf, textOf), ['r2', 'r3', 'r4', 'r5', 'r1']);
  const vg = XT.viewGrid(g, new Map([['t1', { header: true, sort: { col: 'c2', desc: false }, filters: {} }]]), (tab, id, col) => valueOf(id, col), (tab, id, col) => textOf(id, col));
  eq(vg.rows.get('t1').ids, ['r1', 'r2', 'r5', 'r3', 'r4']);
  assert.equal(vg.rowId('t1', 2), 'r2');
  assert.equal(vg.rowId('t1', 3), 'r5');
  assert.equal(g.rowId('t1', 3), 'r3');
  assert.equal(XT.viewGrid(g, new Map(), null, null), g);
});

test('sortOps: rewrites whole rows in one undoable step; same-row formulas follow, totals stay', () => {
  const st = sheet([['Tên', 'Điểm', 'x2'], ['An', 5, '=B2*2'], ['Bình', 9, '=B3*2'], ['Chi', null, '=B4*2'], ['Dũng', 7, '=B5*2'], ['Tổng', '=SUM(B2:B5)', null]], 6, 3);
  const c = ctxOf(st), ops = XT.sortOps(c, valuesOf(st), 't1', 1, 4, 'c2', true);
  assert.ok(ops.every((o) => o.op === 'patch' && o.coll === 'rows'));
  const after = apply(st, ops);
  eq(['A2', 'A3', 'A4', 'A5'].map((a) => inputAt(after, a)), ['Bình', 'Dũng', 'An', 'Chi']);
  eq(['C2', 'C3', 'C4', 'C5'].map((a) => inputAt(after, a)), ['=B2*2', '=B3*2', '=B4*2', '=B5*2']);
  assert.equal(inputAt(after, 'B6'), '=SUM(B2:B5)');
  assert.equal(inputAt(after, 'B5'), undefined);
  const undo = X.revert(X.record(st, ops), after, 'undo');
  eq(['A2', 'A3', 'A4', 'A5'].map((a) => inputAt(apply(after, undo.ops), a)), ['An', 'Bình', 'Chi', 'Dũng']);
});

test('parseCSV: commas, semicolons or tabs, quotes and blank lines', () => {
  eq(XT.parseCSV('a,b\n"x, y","say ""hi"""\r\n1,2\n'), [['a', 'b'], ['x, y', 'say "hi"'], ['1', '2']]);
  eq(XT.parseCSV('a;b;c\n1;2;3'), [['a', 'b', 'c'], ['1', '2', '3']]);
  eq(XT.parseCSV('a\tb\n"multi\nline"\tz'), [['a', 'b'], ['multi\nline', 'z']]);
  eq(XT.parseCSV('"Họ, tên";Số\nAn;5'), [['Họ, tên', 'Số'], ['An', '5']]);
  eq(XT.parseCSV('T,Size (S; M; L)\na,5'), [['T', 'Size (S; M; L)'], ['a', '5']]);
  eq(XT.parseCSV('T,Số\t\na,5'), [['T', 'Số\t'], ['a', '5']]);
  eq(XT.parseCSV('Hàng;Giá (VND, nghìn)\nTáo;1,5'), [['Hàng', 'Giá (VND, nghìn)'], ['Táo', '1,5']]);
  eq(XT.parseCSV(''), []);
});

test('csvImportOps: a new tab holding the rows, sized to fit', () => {
  const st = sheet([]), c = ctxOf(st);
  const rows = [['Tên', 'Tiền'], ['An', '1.500'], ['Bình', '=1+1']];
  const ops = XT.csvImportOps(c, 'S', rows);
  const after = apply(st, ops), g = E.loadGrid(after), tab = g.tabByName('S (2)');
  assert.ok(tab);
  const p = (a1) => { const x = g.parse(tab.id, a1); return after.rows[x.row][x.col]?.in; };
  assert.equal(p('A1'), 'Tên');
  assert.equal(p('B2'), 1500);
  assert.equal(p('B3'), "'=1+1");
  assert.equal(X.check(st, ops), null);
});

test('csvImportOps keeps codes, long numbers and decimals as the file has them', () => {
  const st = sheet([]);
  const got = (rows, semicolons) => {
    const after = apply(st, XT.csvImportOps(ctxOf(st), 'M', rows, semicolons)), g = E.loadGrid(after), tab = g.tabByName('M');
    return rows.map((r, i) => r.map((_, j) => { const x = g.parse(tab.id, 'ABCDE'[j] + (i + 1)); return after.rows[x.row][x.col]?.in; })).slice(1);
  };
  eq(got([['Mã', 'Số', 'Tiền', 'Chữ', 'Lẻ'], ['0912345678', '1.125', '1.500', "'=a", '1,500'], ['1234567890123456789', '2.5', '200.000', '=1', '12%']]),
    [["'0912345678", 1.125, 1500, "'=a", "'1,500"], ["'1234567890123456789", 2.5, 200000, "'=1", 0.12]]);
  eq(got([['T', 'Số'], ['a', '1.250'], ['b', '2.375']]), [['a', "'1.250"], ['b', "'2.375"]]);
  eq(got([['T', 'Số'], ['a', '1.250'], ['b', '2.375'], ['c', '0.5']]), [['a', 1.25], ['b', 2.375], ['c', 0.5]]);
  eq(got([['T', 'Số'], ['a', '1.125']], true), [['a', 1125]]);
  eq(got([['T', 'Số'], ['a', '1.125'], ['b', '2.5']], true), [['a', 1.125], ['b', 2.5]]);
});

test('chartAnchor: the anchor cell ids of a chart', () => {
  eq(XT.anchorIds('{r:r2,c:c5}'), { row: 'r2', col: 'c5' });
  assert.equal(XT.anchorIds('nope'), null);
});

test('undoing a new chart, list or colour rule marks it gone', () => {
  const st = sheet([]);
  for (const coll of ['charts', 'validations', 'condfmts']) {
    const ops = [{ op: 'set', coll, id: 'o1', data: { tab: 't1', range: '{r:r1,c:c1}' } }];
    const after = apply(st, ops), undo = X.revert(X.record(st, ops), after, 'undo');
    eq(apply(after, undo.ops)[coll].o1, { tab: 't1', range: '{r:r1,c:c1}', gone: 1 });
  }
});

function bootSheet(extra = []) {
  const files = ['live@1.js', 'sheet-engine@1.js', 'sheet-edit@1.js', 'sheet-extras@1.js', 'sheet@1.js'].map(read);
  const st = sheet([['Tên', 'Điểm'], ['An', 5], ['Bình', 9], ['Chi', 7]], 6, 4), g = E.loadGrid(st);
  const snapshot = [];
  for (const [coll, recs] of Object.entries(st)) for (const [id, data] of Object.entries(recs)) snapshot.push({ coll, id, data });
  snapshot.push(
    { coll: 'charts', id: 'k1', data: { tab: 't1', type: 'bar', range: XT.toIdRange(g, 't1', 'A1:B4'), at: '{r:r1,c:c4}', w: 400, h: 260, title: 'Điểm' } },
    { coll: 'validations', id: 'v1', data: { tab: 't1', range: XT.toIdRange(g, 't1', 'C2:C4'), list: ['Đạt', 'Chưa'] } },
    { coll: 'condfmts', id: 'f1', data: { tab: 't1', range: XT.toIdRange(g, 't1', 'B2:B4'), rule: 'gt', a: 6, style: 'red' } },
    ...extra,
  );
  const dom = boot(files, 'sheet');
  dom.streams[0].emit('hello', { seq: 1, me: { id: 1, name: 'A', canEdit: true, client: 'c1' }, snapshot, liveToken: 'tok' });
  return { dom, S: dom.window.SheetUI.sheet };
}
const walk = (n, f) => { if (f(n)) return n; for (const c of n.kids || []) { const r = walk(c, f); if (r) return r; } return null; };
const all = (n, f, out = []) => { if (f(n)) out.push(n); for (const c of n.kids || []) all(c, f, out); return out; };

test('sheet page: charts draw as SVG, colour rules paint cells, a list cell shows its dropdown', async () => {
  const { dom, S } = bootSheet();
  await dom.tick(100);
  const chart = dom.find('sx-chart');
  assert.ok(chart, 'chart box');
  const bars = all(chart, (n) => n.attrs?.class === 'sx-bar');
  assert.equal(bars.length, 3);
  assert.equal(walk(chart, (n) => n.cls?.has('sx-ctitle')).textContent, 'Điểm');
  assert.equal(S.cellNodes.get('r3 c2').style.background, XT.PALETTE.red.bg);
  assert.equal(S.cellNodes.get('r2 c2').style.background, undefined);
  assert.equal(dom.find('sx-dd').hidden, true);
  S.select(2, 2);
  await dom.tick(50);
  assert.equal(dom.find('sx-dd').hidden, false);
  assert.ok(walk(dom.find('sh-tools'), (n) => n.textContent === 'Biểu đồ'));
});

test('sheet page: a filter/sort view reorders rows for this user only and pauses editing', async () => {
  const { dom, S } = bootSheet();
  await dom.tick(100);
  const before = JSON.stringify(S.state);
  dom.find('sx-viewbtn').click();
  const p = dom.find('sx-panel'), inputs = all(p, (n) => n.cls?.has('sx-in'));
  const [col, , dir] = inputs;
  col.value = 'c2';
  col.fire('change');
  dir.value = 'desc';
  walk(p, (n) => n.cls?.has('sx-ok')).click();
  await dom.tick(50);
  eq(S.grid.rows.get('t1').ids.slice(0, 4), ['r1', 'r3', 'r4', 'r2']);
  assert.equal(S.data.rowId('t1', 2), 'r2');
  assert.equal(dom.find('sx-badge').hidden, false);
  assert.equal(dom.find('sh-tools').hidden, true);
  assert.equal(await S.act([{ op: 'patch', coll: 'rows', id: 'r2', fields: { c1: { in: 'x' } } }]), false);
  assert.equal(JSON.stringify(S.state), before);
  dom.find('sx-badge').click();
  walk(dom.find('sx-panel'), (n) => n.cls?.has('sx-off')).click();
  await dom.tick(50);
  assert.equal(S.grid.rows.get('t1').ids[1], 'r2');
  assert.equal(dom.find('sh-tools').hidden, false);
});

test('sheet page: an editor in a view sees a read-only banner whose button turns the view off', async () => {
  const { dom, S } = bootSheet();
  await dom.tick(100);
  assert.equal(dom.find('sx-banner').hidden, true);
  dom.find('sx-viewbtn').click();
  const p = dom.find('sx-panel'), [col, , dir] = all(p, (n) => n.cls?.has('sx-in'));
  col.value = 'c2';
  col.fire('change');
  dir.value = 'desc';
  walk(p, (n) => n.cls?.has('sx-ok')).click();
  await dom.tick(50);
  const banner = dom.find('sx-banner');
  assert.equal(banner.hidden, false);
  assert.equal(banner.attrs.role, 'status');
  assert.ok(walk(banner, (n) => /chỉ đọc/.test(n.textContent || '')));
  walk(banner, (n) => n.tagName === 'BUTTON').click();
  await dom.tick(50);
  assert.equal(dom.find('sx-banner').hidden, true);
  assert.equal(dom.find('sh-tools').hidden, false);
});

test('sheet page: an .xlsx upload posts the file to the live import route and opens the new tab', async () => {
  const { dom, S } = bootSheet();
  await dom.tick(100);
  const picker = walk(dom.find('sh-tools'), (n) => n.type === 'file');
  picker.files = [{ name: 'Báo cáo.xlsx', size: 10, arrayBuffer: async () => new ArrayBuffer(4) }];
  picker.fire('change');
  await dom.tick(50);
  const post = dom.posts.find((x) => x.url.endsWith('/_live/import'));
  assert.equal(post.url, '/t/tok/_live/import');
  assert.equal(post.init.method, 'POST');
  void S;
});

test('extras: text sorts in Vietnamese order, the same vector the Go sort uses', () => {
  assert.equal(new Intl.Collator('vi').resolvedOptions().locale, 'vi');
  const { sorted } = JSON.parse(readFileSync(new URL('./testdata/vi_sort.json', import.meta.url), 'utf8'));
  const shuffled = [...sorted].reverse();
  const got = shuffled.map((v) => ({ k: 'str', v })).sort((a, b) => XT.compare(a, b, false)).map((x) => x.v);
  eq(got, sorted);
  const desc = shuffled.map((v) => ({ k: 'str', v })).sort((a, b) => XT.compare(a, b, true)).map((x) => x.v);
  eq(desc, [...sorted].reverse());
});

test('extras: y-axis labels of large values fit inside the chart', () => {
  const shapes = XT.chartShapes('bar', { labels: ['Lương'], series: [{ name: 'Dự kiến', values: [60000000] }] }, 420, 260);
  const ticks = shapes.filter((s) => s.t === 'text' && s.a['text-anchor'] === 'end');
  assert.ok(ticks.length >= 5);
  for (const t of ticks) assert.ok(t.a.x - 6.5 * t.text.length >= 0, `${t.text} at x=${t.a.x} is cut off`);
});

test('protectedHit: other members are stopped at protected cells, rows and columns; the owner and listed members are not', () => {
  const st = sheet([[1, 2, 3], [4, 5, 6]]);
  st.protections = { p1: { tab: 't1', range: '{r:r1,c:c1}:{r:r2,c:c2}', members: [7] }, p2: { tab: 't1', range: '{r:r1,c:c3}', members: [], gone: 1 } };
  const g = E.loadGrid(st), other = { id: 5 }, member = { id: 7 }, owner = { id: 1, owner: true };
  const cell = (row, col, v) => [{ op: 'patch', coll: 'rows', id: row, fields: { [col]: { in: v } } }];
  assert.ok(XT.protectedHit(g, st, other, cell('r1', 'c2', 9)).includes('bảo vệ'));
  assert.equal(XT.protectedHit(g, st, member, cell('r1', 'c2', 9)), null);
  assert.equal(XT.protectedHit(g, st, owner, cell('r1', 'c2', 9)), null);
  assert.equal(XT.protectedHit(g, st, other, cell('r1', 'c3', 9)), null);
  assert.equal(XT.protectedHit(g, st, other, [{ op: 'patch', coll: 'rows', id: 'r1', fields: { h: 40 } }]), null);
  assert.ok(XT.protectedHit(g, st, other, [{ op: 'set', coll: 'rows', id: 'r2', data: { ...st.rows.r2, gone: 1 } }]));
  assert.ok(XT.protectedHit(g, st, other, [{ op: 'set', coll: 'cols', id: 'c1', data: { ...st.cols.c1, gone: 1 } }]));
  assert.equal(XT.protectedHit(g, st, other, [{ op: 'set', coll: 'cols', id: 'c4', data: { ...st.cols.c4, gone: 1 } }]), null);
});

test('pivotRows: the pivot table as display text', () => {
  const st = sheet([['Khu', 'Số'], ['Bắc', 2], ['Nam', 3], ['Bắc', 4]]);
  const rec = { tab: 't1', range: '{r:r1,c:c1}:{r:r4,c:c2}', at: '{r:r1,c:c4}', rows: ['c1'], cols: [], vals: [{ c: 'c2', fn: 'sum' }] };
  eq(XT.pivotRows(E.loadGrid(st), valuesOf(st), rec), [['Khu', 'Tổng Số'], ['Bắc', '6'], ['Nam', '3'], ['Tổng cộng', '9']]);
  eq(XT.pivotRows(E.loadGrid(st), valuesOf(st), { ...rec, vals: [{ c: 'zz', fn: 'sum' }] }), null);
});

test('sheet page: a pivot draws as a read-only table, a protected range shows a lock and refuses edits with a toast', async () => {
  const st = sheet([], 6, 4), g = E.loadGrid(st);
  const { dom, S } = bootSheet([
    { coll: 'pivots', id: 'pv1', data: { tab: 't1', range: XT.toIdRange(g, 't1', 'A1:B4'), at: '{r:r5,c:c1}', rows: ['c1'], cols: [], vals: [{ c: 'c2', fn: 'sum' }], title: 'Điểm theo tên' } },
    { coll: 'protections', id: 'p1', data: { tab: 't1', range: XT.toIdRange(g, 't1', 'A1:B2'), members: [] } },
  ]);
  await dom.tick(100);
  const pivot = dom.find('sx-pivot');
  assert.ok(pivot, 'pivot box');
  const cells = all(pivot, (n) => n.tagName === 'TD').map((n) => n.textContent);
  eq(cells.slice(0, 2), ['An', '5']);
  eq(cells.slice(-2), ['Tổng cộng', '21']);
  const lock = dom.find('sx-lock');
  assert.ok(lock && /không sửa được/.test(lock.title));
  const before = JSON.stringify(S.state);
  assert.equal(await S.act([{ op: 'patch', coll: 'rows', id: 'r2', fields: { c2: { in: 1 } } }]), false);
  assert.equal(JSON.stringify(S.state), before);
  assert.ok(walk(dom.find('sh-toast') || {}, (n) => /bảo vệ/.test(n.textContent || '')), 'toast');
  S.act([{ op: 'patch', coll: 'rows', id: 'r3', fields: { c3: { in: 'ok' } } }]);
  assert.equal(S.state.rows.r3.c3.in, 'ok');
});

test('protectWho: names from the people list, ids only for unknown members', () => {
  const people = [{ id: 7, name: 'An' }, { id: 9, name: 'Bình' }];
  assert.equal(XT.protectWho(people, [7, 9]), 'cho phép An, Bình');
  assert.equal(XT.protectWho(people, [7, 12]), 'cho phép An, #12');
  assert.equal(XT.protectWho(people, []), 'chỉ chủ trang');
  assert.equal(XT.protectWho([], [3]), 'cho phép #3');
});
