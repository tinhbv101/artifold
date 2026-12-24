import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';
import { boot } from './testdata/fakedom.mjs';

const read = (f) => readFileSync(new URL('./files/' + f, import.meta.url), 'utf8');
const plain = (v) => (v === undefined ? v : JSON.parse(JSON.stringify(v)));
const eq = (a, b, ...m) => assert.deepEqual(plain(a), plain(b), ...m);
const FILES = ['live@1.js', 'sheet-engine@1.js', 'sheet-edit@1.js', 'sheet-extras@1.js', 'sheet@1.js', 'text-marks@1.js', 'text-find@1.js', 'sheet-find@1.js'];
const walk = (n, f, out = []) => { if (f(n)) out.push(n); for (const c of n.kids || []) walk(c, f, out); return out; };

function open(tabs, { me = {}, extra = [], fetch } = {}) {
  let seq = 9, refuse = fetch;
  const ok = (body) => ({ ok: true, status: 200, json: async () => body });
  const dom = boot(FILES.map(read), 'sheet', { fetch: async (url, init) => {
    const { ops = [] } = /ops$/.test(url) && init?.body ? JSON.parse(init.body) : {}, no = ops.length && refuse?.(ops);
    if (no) return no;
    if (!ops.length) return ok({});
    const at = ++seq;
    setTimeout(() => dom.streams[0].emit('batch', { seq: at, ops }));
    return ok({ seq: at, skipped: [] });
  } });
  const { SheetEngine: E, SheetUI, SheetFind } = dom.window, st = { meta: { sheet: { v: 1, title: '', tabs: Object.keys(tabs) } }, tabs: {}, rows: {}, cols: {} };
  for (const [t, rows] of Object.entries(tabs)) {
    const nc = Math.max(3, ...rows.map((r) => r.length));
    st.tabs[t] = { name: t.toUpperCase() };
    E.nKeysBetween('', '', nc).forEach((at, i) => { st.cols[`${t}c${i + 1}`] = { tab: t, at }; });
    E.nKeysBetween('', '', rows.length).forEach((at, i) => { st.rows[`${t}r${i + 1}`] = { tab: t, at }; });
    rows.forEach((row, i) => row.forEach((v, j) => { if (v !== null) st.rows[`${t}r${i + 1}`][`${t}c${j + 1}`] = v && typeof v === 'object' ? { ...v } : { in: v }; }));
  }
  const g = E.loadGrid(st);
  for (const row of Object.values(st.rows)) for (const c of Object.values(row)) if (typeof c?.in === 'string' && c.in.startsWith('=')) c.in = E.toIdForm(g, row.tab, c.in);
  const snapshot = Object.entries(st).flatMap(([coll, recs]) => Object.entries(recs).map(([id, data]) => ({ coll, id, data })));
  dom.streams[0].emit('hello', { seq: 1, me: { id: 1, name: 'An', canEdit: true, client: 'c1', ...me }, snapshot: [...snapshot, ...(typeof extra === 'function' ? extra(E, g, dom.window.SheetExtras) : extra)], liveToken: 'tok' });
  const S = SheetUI.sheet, ui = SheetFind.create(S), one = (cls) => dom.find(cls), box = (label) => walk(ui.el, (n) => n.kids?.[1]?.textContent === label && n.cls.has('tf-opt'))[0].kids[0];
  const put = async (el, value) => { el.value = value; el.fire('input', {}); await dom.tick(300); };
  const inputs = (t = 't') => Object.values(tabs[t]).map((r, i) => r.map((_, j) => { const v = S.state.rows[`${t}r${i + 1}`][`${t}c${j + 1}`]?.in ?? null; return typeof v === 'string' ? E.toA1Form(S.grid, t, v) : v; }));
  return { dom, S, E, ui, one, box, put, inputs, texts: () => plain(ui.found.map((m) => m.unit.text)), at: () => S.sel.label,
    async find(q, { formulas, scope } = {}) {
      ui.show();
      await dom.tick(20);
      if (formulas) box('Tìm trong công thức').checked = true;
      if (scope) one('tf-scope').value = scope, one('tf-scope').fire('change');
      await put(one('tf-q'), q);
    },
    async replace(to) {
      if (one('tf-more').hidden) one('tf-swap').click();
      await dom.tick(50);
      one('tf-to').value = to;
      one('tf-all').click();
      await dom.tick(4000);
      return one('tf-said').kids[0].textContent;
    } };
}

test('cells are matched on what the person sees, and walking selects them', async () => {
  const p = open({ t: [['Mã 12', 12500, null], [{ in: 1.5, fmt: { k: 'num', d: 0 } }, 'x', '=B1*2'], [null, "'12", null]] });
  await p.find('12');
  eq(p.texts(), ['Mã 12', '12500', '12']);
  assert.equal(p.one('tf-count').textContent, '1 trong 3 chỗ');
  p.one('tf-q').value = '25000';
  await p.put(p.one('tf-q'), '25000');
  eq([p.texts(), p.at()], [['25000'], 'C2']);
  await p.put(p.one('tf-q'), 'mã');
  assert.equal(p.at(), 'A1');
  assert.ok(p.S.cellNodes.get('tr1 tc1').cls.has('tf-now'));
  p.ui.close();
  await p.dom.tick(20);
  assert.ok(!p.S.cellNodes.get('tr1 tc1').cls.has('tf-has'));
});

test('one tab, every tab, or the cells that were selected', async () => {
  const p = open({ t: [['cũ', 'cũ', 'cũ'], ['cũ', 'cũ', 'cũ']], u: [['cũ']] });
  p.S.setSel({ r1: 0, c1: 1, r2: 1, c2: 2 });
  await p.find('cũ');
  assert.equal(p.ui.found.length, 6);
  assert.equal(p.at(), 'B1', 'starts from the active cell');
  p.one('tf-scope').value = 'all';
  p.one('tf-scope').fire('change');
  await p.dom.tick(50);
  assert.equal(p.ui.found.length, 7);
  p.one('tf-scope').value = 'sel';
  p.one('tf-scope').fire('change');
  await p.dom.tick(50);
  assert.equal(p.ui.found.length, 4);
  assert.match(await p.replace('mới'), /Đã thay 4 chỗ/);
  eq(p.inputs(), [['cũ', 'mới', 'mới'], ['cũ', 'mới', 'mới']]);
});

test('a cell never changes its kind', async () => {
  const p = open({ t: [[12, "'12", 'A12'], [{ in: 12500, fmt: { k: 'num', d: 0 } }, { in: 0.12, fmt: { k: 'pct', d: 0 } }, { in: 45000.12, fmt: { k: 'num', d: 0 } }], [{ in: 46016, fmt: { k: 'date' } }, true, '12']] });
  await p.find('12');
  const said = await p.replace('13');
  eq(p.inputs(), [[13, "'13", 'A13'], [13500, 0.13, 45000.12], [46016, true, "'13"]]);
  assert.match(said, /Đã thay 6 chỗ/);
  assert.match(said, /1 chỗ giữ nguyên vì số/);
  await p.put(p.one('tf-q'), '13');
  await p.replace('mười ba');
  eq(p.inputs()[0], [13, "'mười ba", 'Amười ba']);
  await p.put(p.one('tf-q'), 'Amười ba');
  await p.replace('=1+1');
  assert.equal(p.inputs()[0][2], "'=1+1");
});

test('formulas are touched only when asked for, and must stay formulas', async () => {
  const p = open({ t: [[1, 2, '=A1+B1'], ['A1', '=SUM(A1:B1)', null]] });
  await p.find('A1');
  eq(p.texts(), ['A1']);
  await p.put(p.one('tf-q'), '3');
  assert.match(await p.replace('4'), /^$/);
  assert.match(p.one('tf-note').textContent, /2 chỗ là kết quả của công thức/);
  eq(p.inputs(), [[1, 2, '=A1+B1'], ['A1', '=SUM(A1:B1)', null]]);
  p.box('Tìm trong công thức').checked = true;
  await p.put(p.one('tf-q'), 'A1');
  eq(p.texts(), ['=A1+B1', 'A1', '=SUM(A1:B1)']);
  await p.replace('B1');
  eq(p.inputs(), [[1, 2, '=B1+B1'], ['B1', '=SUM(B1:B1)', null]]);
  await p.put(p.one('tf-q'), 'SUM(');
  assert.match(await p.replace('SUM'), /1 chỗ giữ nguyên/);
  assert.equal(p.inputs()[1][1], '=SUM(B1:B1)');
});

test('protected cells are left out and counted, the rest goes through', async () => {
  const p = open({ t: [['cũ', 'cũ'], ['cũ', null]] }, { extra: (E, g, XT) => [{ coll: 'protections', id: 'p1', data: { tab: 't', range: XT.toIdRange(g, 't', 'A1:A1'), members: [] } }] });
  await p.find('cũ');
  const said = await p.replace('mới');
  assert.match(p.one('tf-note').textContent, /1 chỗ nằm trong vùng được bảo vệ/);
  assert.match(said, /Đã thay 2 chỗ/);
  eq(p.inputs(), [['cũ', 'mới'], ['mới', null]]);
});

test('one undo for 250 rows, writes carry the sequence they were checked against, and format stays', async () => {
  const p = open({ t: Array.from({ length: 250 }, () => [{ in: 'cũ', b: true }]) });
  await p.find('cũ');
  await p.replace('mới');
  const batches = p.dom.posts.filter((x) => /ops$/.test(x.url) && x.init?.body).map((x) => JSON.parse(x.init.body).ops).filter((ops) => ops.length);
  assert.ok(batches.length >= 3);
  assert.ok(batches.flat().every((o) => o.if_seq === 1));
  eq(p.S.state.rows.tr250.tc1, { in: 'mới', b: true });
  assert.equal(p.S.undo, 1);
  walk(p.ui.el, (n) => n.textContent === 'Hoàn tác')[0].click();
  await p.dom.tick(1500);
  assert.ok(p.inputs().every((r) => r[0] === 'cũ'));
});

test('a cell changed since the preview, and a row the server refused, are left out and counted', async () => {
  let n = 0;
  const p = open({ t: [['cũ'], ['cũ'], ['cũ']] }, { fetch: () => (n++ ? null : { ok: false, status: 409, json: async () => ({ error: 'x', refused: ['tr2'], conflict: true }) }) });
  await p.find('cũ');
  p.one('tf-swap').click();
  await p.dom.tick(50);
  p.dom.streams[0].emit('batch', { seq: 2, ops: [{ op: 'patch', coll: 'rows', id: 'tr1', fields: { tc1: { in: 'cũ khác' } } }] });
  const said = await p.replace('mới');
  assert.match(said, /Đã thay 1 chỗ\. 1 chỗ đã đổi từ lúc xem trước nên giữ nguyên\. 1 chỗ không lưu được\./);
  eq(p.inputs(), [['cũ khác'], ['cũ'], ['mới']]);
});

test('a reader finds in a sheet and cannot replace', async () => {
  const p = open({ t: [['cũ']] }, { me: { canEdit: false, id: 0 } });
  await p.find('cu');
  assert.equal(p.ui.found.length, 1);
  assert.equal(p.one('tf-swap').hidden, true);
});

test('50,000 cells are searched in short slices', async () => {
  const p = open({ t: Array.from({ length: 1000 }, (_, i) => Array.from({ length: 50 }, (_, j) => (j % 2 ? i * j : `ô ${i} ${j}`))) });
  const real = globalThis.performance;
  p.dom.context.performance = { now: () => real.now() };
  p.ui.show();
  await p.dom.tick(20);
  p.one('tf-q').value = 'ô 999';
  p.one('tf-q').fire('input', {});
  const later = p.dom.context.setTimeout, slices = [], t = real.now();
  let woke = t;
  p.dom.context.setTimeout = (fn, ms) => {
    if (!ms) slices.push(real.now() - woke);
    return later(() => { woke = real.now(); fn(); }, ms);
  };
  await p.dom.tick(500);
  if (process.env.SHOW) console.log('whole', Math.round(real.now() - t), 'slices', slices.length, 'longest', Math.round(Math.max(...slices)));
  assert.equal(p.ui.found.length, 25);
  assert.ok(slices.length > 1);
  assert.ok(slices.sort((a, b) => a - b)[slices.length >> 1] < 50);
});

const saidText = (p) => p.one('tf-said').kids[0].textContent;
for (const late of [0, 400]) {
  test(`rows whose reply was lost count as replaced and come back with undo${late ? ', also when the stream is late' : ''}`, async () => {
    let n = 0;
    const p = open({ t: [['cũ a', 'x'], ['cũ b'], ['cũ c']] }, { fetch: (ops) => {
      n++;
      if (n === 1) {
        const mine = ops.filter((o) => o.id !== 'tr3');
        p.dom.context.setTimeout(() => p.dom.streams[0].emit('batch', { seq: 5, ops: [...mine, { op: 'patch', coll: 'rows', id: 'tr3', fields: { tc1: { in: 'cũ của Bình' } } }] }), late);
        throw new Error('reply lost');
      }
      return n <= 4 ? { ok: false, status: 409, json: async () => ({ error: 'x', refused: [ops[0].id], conflict: true }) } : null;
    } });
    await p.find('cũ');
    assert.match(await p.replace('mới'), /Đã thay 2 chỗ\. 1 chỗ đã đổi từ lúc xem trước/);
    eq(p.inputs().map((r) => r[0]), ['mới a', 'mới b', 'cũ của Bình']);
    walk(p.ui.el, (x) => x.textContent === 'Hoàn tác')[0].click();
    await p.dom.tick(1500);
    eq(p.inputs(), [['cũ a', 'x'], ['cũ b'], ['cũ của Bình']]);
    assert.equal(saidText(p), 'Đã hoàn tác.');
  });
}

test('undo in a sheet does not claim success when every cell was changed by others', async () => {
  const p = open({ t: [['cũ'], ['cũ']] });
  await p.find('cũ');
  await p.replace('mới');
  p.dom.streams[0].emit('batch', { seq: 90, ops: ['tr1', 'tr2'].map((id) => ({ op: 'patch', coll: 'rows', id, fields: { tc1: { in: 'khác' } } })) });
  await p.dom.tick(100);
  walk(p.ui.el, (x) => x.textContent === 'Hoàn tác')[0].click();
  await p.dom.tick(1500);
  assert.equal(saidText(p), '2 chỗ không quay lại được vì đã bị người khác sửa.');
});
