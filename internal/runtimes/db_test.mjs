import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';
import { boot } from './testdata/fakedom.mjs';
import { walk } from './testdata/whiteboard.mjs';

const read = (f) => readFileSync(new URL('./files/' + f, import.meta.url), 'utf8');
const window = {};
const ctx = { window, document: { readyState: 'loading', addEventListener() {} } };
vm.createContext(ctx);
for (const f of ['live@1.js', 'sheet-engine@1.js', 'doc-edit@1.js', 'db-edit@1.js']) vm.runInContext(read(f), ctx);
const B = window.DbEdit, E = window.SheetEngine, L = window.Live;
const keys = { keyBetween: E.keyBetween, rekey: E.rekey };
const plain = (v) => JSON.parse(JSON.stringify(v));
const eq = (a, b, m) => assert.deepEqual(plain(a), plain(b), m);
const apply = (st, ops) => L.applyOps(st, ops).state;
const TARGET = '0f8fad5b-d9cb-469f-a165-70867728950e';

function sample() {
  const ks = E.rekey(5);
  return {
    props: {
      st: { at: ks[0], name: 'Trạng thái', type: 'select', options: [{ id: 'o1', name: 'Mới', color: 'blue' }, { id: 'o2', name: 'Xong', color: 'green' }] },
      pts: { at: ks[1], name: 'Điểm', type: 'number' },
      due: { at: ks[2], name: 'Hạn', type: 'date' },
      ok: { at: ks[3], name: 'Xong', type: 'checkbox' },
      pr: { at: ks[4], name: 'Dự án', type: 'relation', target: TARGET },
      sum: { at: ks[4] + 'V', name: 'Tổng', type: 'rollup', rollup: { rel: 'pr', prop: 'cost', fn: 'sum' } },
    },
    rows: {
      r1: { at: ks[0], title: 'Gamma', st: 'o1', pts: 3, due: '2026-12-05' },
      r2: { at: ks[1], title: 'alpha', st: 'o2', pts: 10, ok: 1, pr: ['x1', 'x2'] },
      r3: { at: ks[2], title: 'Beta', pts: 1, due: '2026-12-05' },
    },
    views: { v1: { at: ks[0], name: 'Bảng', type: 'table' } },
    body: {
      b2: { at: ks[1], row: 'r1', type: 'paragraph', runs: [{ t: 'hai' }] },
      b1: { at: ks[0], row: 'r1', type: 'heading', level: 1, runs: [{ t: 'một' }] },
      b9: { at: ks[0], row: 'gone', type: 'paragraph' },
    },
  };
}
const refs = (ok = true) => new Map([[TARGET, ok ? B.refModel([
  { coll: 'rows', id: 'x1', data: { at: 'a0', title: 'Web', cost: 10 } },
  { coll: 'rows', id: 'x2', data: { at: 'a1', title: 'App', cost: 5 } },
  { coll: 'secret', id: 's', data: { at: 'a0' } },
]) : null]]);
const ctxOf = (st, ok = true) => ({ props: B.model(st).props, refs: refs(ok), people: [{ id: 3, name: 'An' }] });
const titles = (rows) => rows.map((r) => r.title);

test('model orders props, rows and views and keeps bodies of live rows only', () => {
  const m = B.model(sample());
  eq(m.props.map((p) => p.id), ['st', 'pts', 'due', 'ok', 'pr', 'sum']);
  eq(titles(m.rows), ['Gamma', 'alpha', 'Beta']);
  eq(m.body.get('r1').map((b) => b.id), ['b1', 'b2']);
  assert.equal(m.body.has('gone'), false);
});

test('cells show choices, relations, rollups and no access', () => {
  const st = sample(), m = B.model(st), c = ctxOf(st);
  const p = (id) => m.props.find((x) => x.id === id);
  const [r1, r2] = m.rows;
  assert.equal(B.cell(p('st'), r2, c).text, 'Xong');
  assert.equal(B.cell(p('pr'), r2, c).text, 'Web, App');
  eq(B.cell(p('sum'), r2, c), { text: '15', num: 15 });
  eq(B.cell(p('sum'), r1, c), { text: '0', num: 0 });
  assert.equal(B.cell(p('ok'), r2, c).on, true);
  const denied = ctxOf(st, false);
  assert.equal(B.cell(p('pr'), r2, denied).text, 'Không có quyền');
  assert.equal(B.cell(p('sum'), r2, denied).text, 'Không có quyền');
  eq(B.rollup('avg', [], 0), null);
  eq(B.rollup('max', [1, 7, 3], 3), 7);
});

test('filters and sorts', () => {
  const st = sample(), m = B.model(st), c = ctxOf(st);
  const q = (view) => titles(B.query(m.rows, view, m.props, c));
  eq(q({ filters: [{ prop: 'st', op: 'eq', val: 'o1' }] }), ['Gamma']);
  eq(q({ filters: [{ prop: 'st', op: 'empty' }] }), ['Beta']);
  eq(q({ filters: [{ prop: 'pts', op: 'gt', val: 2 }] }), ['Gamma', 'alpha']);
  eq(q({ filters: [{ prop: 'title', op: 'contains', val: 'ET' }] }), ['Beta']);
  eq(q({ filters: [{ prop: 'ok', op: 'checked' }] }), ['alpha']);
  eq(q({ filters: [{ prop: 'pr', op: 'eq', val: 'x1' }] }), ['alpha']);
  eq(q({ filters: [{ prop: 'due', op: 'eq', val: '2026-12-05' }, { prop: 'pts', op: 'lt', val: 2 }] }), ['Beta']);
  eq(q({ sorts: [{ prop: 'title', dir: 'asc' }] }), ['alpha', 'Beta', 'Gamma']);
  eq(q({ sorts: [{ prop: 'pts', dir: 'desc' }] }), ['alpha', 'Gamma', 'Beta']);
  eq(q({ sorts: [{ prop: 'due', dir: 'asc' }, { prop: 'title', dir: 'desc' }] }), ['alpha', 'Gamma', 'Beta']);
  eq(q({ sorts: [{ prop: 'st', dir: 'asc' }] }), ['Gamma', 'alpha', 'Beta']);
  eq(B.visible({ props: ['pts'] }, m.props).map((p) => p.id), ['title', 'pts']);
  eq(B.visible({}, m.props).length, 7);
});

test('board groups by select and moves rows between groups', () => {
  let st = sample();
  const m = B.model(st), p = m.props.find((x) => x.id === 'st');
  const gs = B.groups(m.rows, p);
  eq(gs.map((g) => [g.id, titles(g.rows)]), [['', ['Beta']], ['o1', ['Gamma']], ['o2', ['alpha']]]);
  const ops = B.moveOps(m.rows, gs[2].rows, 'r1', p, 'o2', 0, keys);
  st = apply(st, ops);
  const after = B.groups(B.model(st).rows, p);
  eq(after.map((g) => [g.id, titles(g.rows)]), [['', ['Beta']], ['o1', []], ['o2', ['Gamma', 'alpha']]]);
  st = apply(st, B.moveOps(B.model(st).rows, after[2].rows, 'r1', p, '', null, keys));
  assert.equal(st.rows.r1.st, undefined);
  eq(B.moveOps(B.model(st).rows, after[0].rows, 'r3', p, '', 0, keys), []);
});

test('moves rekey when keys tie', () => {
  let st = sample();
  st.rows.r2.at = st.rows.r1.at;
  const m = B.model(st), p = m.props.find((x) => x.id === 'st');
  const group = [m.rows[0], m.rows[1]];
  const ops = B.moveOps(m.rows, group, 'r3', p, 'o1', 1, keys);
  st = apply(st, ops);
  eq(titles(B.model(st).rows), ['Gamma', 'Beta', 'alpha']);
  assert.equal(st.rows.r3.st, 'o1');
});

test('inline edits parse by type and skip no-ops', () => {
  const st = sample(), m = B.model(st), p = (id) => m.props.find((x) => x.id === id), r1 = m.rows[0];
  eq(B.editOp(r1, p('pts'), '4,5').ops, [{ op: 'patch', coll: 'rows', id: 'r1', fields: { pts: 4.5 } }]);
  eq(B.editOp(r1, p('pts'), '').ops[0].fields, { pts: null });
  assert.equal(B.editOp(r1, p('pts'), 'nhiều').ok, false);
  eq(B.editOp(r1, p('due'), '7/1/2027').ops[0].fields, { due: '2027-01-07' });
  assert.equal(B.editOp(r1, p('due'), '2027-13-40').ok, false);
  eq(B.editOp(r1, B.TITLE, 'Gamma').ops, []);
  eq(B.editOp(r1, B.TITLE, 'Mới').ops[0].fields, { title: 'Mới' });
  eq(B.toggleOp(r1, p('ok')).fields, { ok: 1 });
  eq(B.toggleOp(r1, p('st'), 'o1').fields, { st: null });
  const added = B.addOptionOps(p('st'), 'Đang làm', 'o3');
  assert.equal(added.id, 'o3');
  assert.equal(added.ops[0].fields.options.length, 3);
  assert.equal(B.addOptionOps(p('st'), 'mới', 'o4').id, 'o1');
});

test('new rows append, month grid and body ops', () => {
  let st = sample();
  st = apply(st, B.newRowOps(B.model(st).rows, 'r4', { title: 'Cuối' }, keys));
  eq(titles(B.model(st).rows).at(-1), 'Cuối');
  const m = B.model(st), due = m.props.find((x) => x.id === 'due');
  const grid = B.monthGrid(2026, 12, m.rows, due);
  const day = grid.flat().find((d) => d.date === '2026-12-05');
  eq(titles(day.rows), ['Gamma', 'Beta']);
  assert.equal(grid[0][0].date, '2026-11-30');
  eq(B.bodyOps([{ op: 'set', coll: 'blocks', id: 'b', data: { at: 'a0', type: 'paragraph' } }, { op: 'patch', coll: 'blocks', id: 'c', fields: { runs: [] } }], 'r1'),
    [{ op: 'set', coll: 'body', id: 'b', data: { at: 'a0', type: 'paragraph', row: 'r1' } }, { op: 'patch', coll: 'body', id: 'c', fields: { runs: [] } }]);
  eq(B.targets(m.props), [TARGET]);
  assert.equal(B.pageId('https://x.test/a/' + TARGET), TARGET);
});

test('a click on the row panel survives the repaint its own blur causes', async () => {
  const files = ['live@1.js', 'sheet-engine@1.js', 'doc-edit@1.js', 'db-edit@1.js', 'db-body@1.js', 'db-ui@1.js', 'db@1.js'].map(read);
  const e = boot(files, 'db', { fetch: async () => ({ ok: true, status: 200, json: async () => ({ seq: 2 }) }) });
  e.window.parent = { postMessage() {} };
  const st = sample(), snapshot = Object.entries(st).flatMap(([coll, m]) => Object.entries(m).map(([id, data]) => ({ coll, id, seq: 1, data })));
  e.streams[0].emit('hello', { seq: 1, me: { id: 1, name: 'An', canEdit: true, client: 'c' }, snapshot, liveToken: 'lt' });
  await e.tick(300);
  const byClass = (cls) => { const out = []; walk(e.root, (n) => { if (n.classList?.contains(cls)) out.push(n); }); return out; };
  byClass('db-open')[0].fire('click', { stopPropagation() {} });
  const panel = byClass('db-panel')[0], close = byClass('db-ibtn')[0], title = byClass('db-ptitle')[0];
  panel.fire('pointerdown', { target: { closest: () => close } });
  title.value = 'Tên mới';
  title.fire('change');
  e.streams[0].emit('batch', { seq: 2, from: { client: 'other' }, ops: [{ op: 'patch', coll: 'rows', id: 'r1', fields: { title: 'Tên mới' }, seq: 2 }] });
  await e.tick(300);
  assert.equal(byClass('db-ibtn')[0], close);
});

test('the "+ Dòng mới" button under the table sends a row with a title and an order key only', async () => {
  const files = ['live@1.js', 'sheet-engine@1.js', 'doc-edit@1.js', 'db-edit@1.js', 'db-body@1.js', 'db-ui@1.js', 'db@1.js'].map(read);
  const e = boot(files, 'db', { fetch: async () => ({ ok: true, status: 200, json: async () => ({ seq: 2 }) }) });
  e.window.parent = { postMessage() {} };
  const st = sample(), snapshot = Object.entries(st).flatMap(([coll, m]) => Object.entries(m).map(([id, data]) => ({ coll, id, seq: 1, data })));
  e.streams[0].emit('hello', { seq: 1, me: { id: 1, name: 'An', canEdit: true, client: 'c' }, snapshot, liveToken: 'lt' });
  await e.tick(300);
  const adds = [];
  walk(e.root, (n) => { if (n.className === 'db-add') adds.push(n); });
  adds[0].fire('click', { isTrusted: true });
  await e.tick(500);
  const ops = e.posts.filter((p) => p.url.endsWith('/_live/ops')).flatMap((p) => JSON.parse(p.init.body).ops);
  assert.deepEqual(ops.map((o) => [o.op, o.coll, Object.keys(o.data).sort()]), [['set', 'rows', ['at', 'title']]]);
});

test('a callout in a row body shows its tone in words', async () => {
  const { docPage } = await import('./testdata/docpage.mjs');
  const p = docPage({ missing: ['doc-shared@1.js', 'page-embed@1.js'] });
  for (const f of ['db-edit@1.js', 'db-body@1.js']) p.run(f);
  const host = p.doc.createElement('div'), blocks = [{ id: 'a', at: 'a0', type: 'quote', tone: 'warning', runs: [{ t: 'Coi chừng' }] }, { id: 'b', at: 'a1', type: 'quote', runs: [{ t: 'Trích' }] }];
  p.root.append(host);
  p.window.DbBody.mount(host, { blocks: () => blocks, row: 'r1', send() {}, canEdit: () => true }).render();
  assert.deepEqual(host.querySelectorAll('.db-tone').map((n) => n.textContent), ['Cảnh báo']);
  assert.equal(host.querySelector('.db-btext').textContent, 'Coi chừng');
});

test('a link to a row or a comment that comes before the data opens the row once the data is there', async () => {
  const files = ['live@1.js', 'sheet-engine@1.js', 'doc-edit@1.js', 'db-edit@1.js', 'db-body@1.js', 'db-ui@1.js', 'db@1.js'].map(read);
  for (const [message, title] of [[{ k: 'open-card', id: 'r2' }, 'alpha'], [{ k: 'open-thread', id: 'k2' }, 'Beta'], [{ k: 'open-thread', id: 'nope' }, null]]) {
    const e = boot(files, 'db', { fetch: async () => ({ ok: true, status: 200, json: async () => ({ seq: 2 }) }) });
    const parent = { postMessage() {} };
    e.window.parent = parent;
    const st = { ...sample(), comments: { k1: { row: 'r3', text: 'một', by: 1, name: 'An', ts: 1 }, k2: { parent: 'k1', text: 'hai', by: 1, name: 'An', ts: 2 } } };
    const snapshot = Object.entries(st).flatMap(([coll, m]) => Object.entries(m).map(([id, data]) => ({ coll, id, seq: 1, data })));
    const hello = () => e.streams.at(-1).emit('hello', { seq: 1, me: { id: 1, name: 'An', canEdit: true, client: 'c' }, snapshot, liveToken: 'lt' });
    const shown = () => { let v = null; walk(e.root, (n) => { if (n.classList?.contains('db-ptitle')) v = n.value; }); return v; };
    e.emit('message', { source: parent, data: message });
    assert.equal(shown(), null);
    hello();
    await e.tick(300);
    assert.equal(shown(), title);
  }
});

test('numbers are typed, shown and typed again the Vietnamese way', () => {
  const p = { id: 'n', type: 'number' };
  for (const [typed, want] of [['1.500', 1500], ['1.500.000', 1500000], ['1.234,5', 1234.5], ['1,5', 1.5], ['1.5', 1.5], ['0.500', 0.5], ['-2.000', -2000], ['1 500', 1500], ['12', 12]]) {
    eq(B.parseInput(p, typed), { ok: true, v: want }, typed);
  }
  assert.equal(B.parseInput(p, 'abc').ok, false);
  for (const n of [1.125, 1500, -0.25, 1e-7, 1234567.891]) {
    eq(B.editOp({ id: 'r', n }, p, B.numberText(n)), { ok: true, ops: [] }, `opening and leaving ${n} changes nothing`);
  }
  assert.equal(B.cell(p, { n: 1.125 }, {}).text, '1,125');
});

test('a filter on a choice, a person or a relation takes the id as picked, and a name typed before', () => {
  const st = sample();
  st.props.who = { at: 'zz', name: 'Ai', type: 'person' };
  st.rows.r1.who = [3];
  const m = B.model(st), c = ctxOf(st);
  const q = (prop, op, val) => titles(B.query(m.rows, { filters: [{ prop, op, val }] }, m.props, c));
  eq(q('st', 'contains', 'o1'), ['Gamma']);
  eq(q('st', 'eq', 'o1'), ['Gamma']);
  eq(q('st', 'contains', 'mớ'), ['Gamma']);
  eq(q('st', 'contains', ''), ['Gamma', 'alpha', 'Beta']);
  for (const val of [3, '3', 'An', 'an']) {
    eq(q('who', 'contains', val), ['Gamma'], String(val));
    eq(q('who', 'eq', val), ['Gamma'], String(val));
    eq(q('who', 'neq', val), ['alpha', 'Beta'], String(val));
  }
  eq(q('pr', 'contains', 'x1'), ['alpha']);
  eq(q('pr', 'eq', 'Web'), ['alpha']);
  eq(q('pts', 'contains', '3'), ['Gamma']);
});

test('search in the table reads every column as it is shown', () => {
  const st = sample(), m = B.model(st), c = ctxOf(st);
  const find = (q, view = {}) => titles(B.search(m.rows, q, view, m.props, c));
  eq(find('xong'), ['alpha']);
  eq(find('05/12/2026'), ['Gamma', 'Beta']);
  eq(find('web'), ['alpha']);
  eq(find('BETA'), ['Beta']);
  eq(find('xong', { props: ['title', 'pts'] }), []);
  eq(find(''), ['Gamma', 'alpha', 'Beta']);
  eq(titles(B.search(m.rows, 'quyền', {}, m.props, ctxOf(st, false))), []);
});

test('what an import left out is said after it', () => {
  eq(L.importNotes({}), '');
  const said = L.importNotes({ max_rows: 2000, max_cols: 100, max_sheets: 5, unread: 3, long: 2 });
  for (const part of ['2000 dòng đầu', '100 cột đầu', '5 trang tính đầu', '3 ô']) assert.ok(said.includes(part), said);
});

test('a rollup column is filtered by its total, and never when the linked database is closed', () => {
  const st = sample(); st.props.sum.rollup.fn = 'max';
  const m = B.model(st), q = (op, val, ok) => titles(B.query(m.rows, { filters: [{ prop: 'sum', op, val }] }, m.props, ctxOf(st, ok)));
  eq(q('gt', 9), ['alpha']);
  eq(q('gt', 10), []);
  eq(q('lt', 11), ['alpha']);
  eq(q('eq', 10), ['alpha']);
  eq(q('empty'), ['Gamma', 'Beta']);
  eq(q('notempty'), ['alpha']);
  eq(q('gt', 1, false), []);
  eq(q('lt', 1, false), []);
  eq(q('notempty', undefined, false), []);
  eq(q('neq', 1, false), []);
  st.props.sum.rollup.fn = 'count';
  const wait = { ...ctxOf(st), refs: new Map() };
  eq(titles(B.query(m.rows, { filters: [{ prop: 'sum', op: 'lt', val: 5 }] }, B.model(st).props, wait)), []);
});
