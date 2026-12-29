import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';

const read = (f) => readFileSync(new URL('./files/' + f, import.meta.url), 'utf8');
const window = {};
const ctx = { window, URL, document: { readyState: 'loading', addEventListener() {} } };
vm.createContext(ctx);
for (const f of ['live@1.js', 'sheet-engine@1.js', 'tasks-edit@1.js']) vm.runInContext(read(f), ctx);
const T = window.TasksEdit, E = window.SheetEngine, L = window.Live;
const keys = { keyBetween: E.keyBetween, rekey: E.rekey };
const plain = (v) => JSON.parse(JSON.stringify(v));
const eq = (a, b, m) => assert.deepEqual(plain(a), plain(b), m);
const apply = (st, ops) => L.applyOps(st, ops).state;

function board(spec) {
  const st = { columns: {}, cards: {}, labels: { l1: { name: 'Gấp', color: 'pink' }, l2: { name: 'Thiết kế', color: 'blue' } } };
  const ck = E.rekey(Object.keys(spec).length);
  Object.entries(spec).forEach(([col, cards], i) => {
    st.columns[col] = { at: ck[i], title: col.toUpperCase() };
    const ks = E.rekey(cards.length);
    cards.forEach((c, j) => {
      const [id, extra] = Array.isArray(c) ? c : [c, {}];
      st.cards[id] = { column: col, at: ks[j], title: id, ...extra };
    });
  });
  return st;
}
const layout = (st) => T.ordered(st).map((c) => c.id + ':' + c.cards.map((k) => k.id).join(','));

test('ordered sorts columns and cards by key, orphans join the first column', () => {
  const st = board({ a: ['k1', 'k2'], b: ['k3'] });
  st.cards.k0 = { column: 'gone', at: st.cards.k1.at, title: 'mồ côi' };
  st.cards.k9 = { column: 'b', at: st.cards.k3.at, title: 'tie' };
  eq(layout(st), ['a:k0,k1,k2', 'b:k3,k9']);
});

test('drag reorders a card within its column', () => {
  let st = board({ a: ['k1', 'k2', 'k3'] });
  let ops = T.moveCardOps(T.ordered(st), 'k3', 'a', 0, keys);
  eq(ops.map((o) => o.op + ':' + o.id), ['patch:k3']);
  st = apply(st, ops);
  eq(layout(st), ['a:k3,k1,k2']);
  st = apply(st, T.moveCardOps(T.ordered(st), 'k3', 'a', 3, keys));
  eq(layout(st), ['a:k1,k2,k3']);
  st = apply(st, T.moveCardOps(T.ordered(st), 'k1', 'a', 2, keys));
  eq(layout(st), ['a:k2,k1,k3']);
  eq(T.moveCardOps(T.ordered(st), 'k1', 'a', 1, keys), []);
});

test('drag moves a card between columns and into an empty one', () => {
  let st = board({ a: ['k1', 'k2'], b: ['k3'], c: [] });
  let ops = T.moveCardOps(T.ordered(st), 'k1', 'b', 1, keys);
  assert.equal(ops[0].fields.column, 'b');
  st = apply(st, ops);
  eq(layout(st), ['a:k2', 'b:k3,k1', 'c:']);
  st = apply(st, T.moveCardOps(T.ordered(st), 'k2', 'c', 0, keys));
  eq(layout(st), ['a:', 'b:k3,k1', 'c:k2']);
});

test('keyboard moves step within and across columns', () => {
  let st = board({ a: ['k1', 'k2'], b: ['k3'] });
  st = apply(st, T.stepOps(T.ordered(st), 'k1', 'down', keys));
  eq(layout(st), ['a:k2,k1', 'b:k3']);
  st = apply(st, T.stepOps(T.ordered(st), 'k1', 'right', keys));
  eq(layout(st), ['a:k2', 'b:k3,k1']);
  st = apply(st, T.stepOps(T.ordered(st), 'k1', 'up', keys));
  eq(layout(st), ['a:k2', 'b:k1,k3']);
  eq(T.stepOps(T.ordered(st), 'k1', 'up', keys), []);
  eq(T.stepOps(T.ordered(st), 'k1', 'right', keys), []);
});

test('rekeys a column when keys run out', () => {
  const st = { columns: { a: { at: 'a0', title: 'A' } }, cards: { k1: { column: 'a', at: 'a0', title: '1' }, k2: { column: 'a', at: 'a0', title: '2' }, k3: { column: 'a', at: 'a1', title: '3' } } };
  const ops = T.moveCardOps(T.ordered(st), 'k3', 'a', 1, keys);
  assert.ok(ops.length > 1);
  const next = apply(st, ops);
  eq(layout(next), ['a:k1,k3,k2']);
  assert.ok(new Set(Object.values(next.cards).map((c) => c.at)).size === 3);
});

test('columns move and new items go last', () => {
  let st = board({ a: [], b: [], c: [] });
  st = apply(st, T.moveColumnOps(T.ordered(st), 'c', 0, keys));
  eq(layout(st).map((s) => s[0]), ['c', 'a', 'b']);
  st = apply(st, T.newColumnOps(T.ordered(st), 'd', 'Mới', keys));
  st = apply(st, T.newCardOps(T.ordered(st), 'a', 'n1', 'Thẻ', keys));
  st = apply(st, T.newCardOps(T.ordered(st), 'a', 'n2', 'Thẻ 2', keys));
  eq(layout(st), ['c:', 'a:n1,n2', 'b:', 'd:']);
  eq(st.cards.n1, { column: 'a', at: st.cards.n1.at, title: 'Thẻ' });
});

test('calendar places cards on their due day in a Monday-first month grid', () => {
  const cards = [{ id: 'k1', due: '2026-12-01' }, { id: 'k2', due: '2026-12-31' }, { id: 'k3', due: '2026-12-01' }, { id: 'k4' }, { id: 'k5', due: '2027-01-02' }];
  const weeks = T.monthGrid(2026, 12, cards);
  assert.equal(weeks.length, 5);
  assert.ok(weeks.every((w) => w.length === 7));
  eq(weeks[0].map((d) => d.date), ['2026-11-30', '2026-12-01', '2026-12-02', '2026-12-03', '2026-12-04', '2026-12-05', '2026-12-06']);
  assert.equal(weeks[0][0].inMonth, false);
  eq(weeks[0][1].cards.map((c) => c.id), ['k1', 'k3']);
  eq(weeks[4][3].cards.map((c) => c.id), ['k2']);
  eq(weeks[4][5].cards.map((c) => c.id), ['k5']);
  assert.equal(T.monthGrid(2027, 2, []).length, 4);
});

test('filters by assignee, label and due', () => {
  const today = '2026-12-19';
  const cards = [
    { id: 'a', assignees: [3], labels: ['l1'], due: '2026-12-18' },
    { id: 'b', assignees: [3, 4], due: '2026-12-19' },
    { id: 'c', labels: ['l2'], due: '2026-12-24' },
    { id: 'd', due: '2027-01-30' },
    { id: 'e' },
  ];
  const ids = (f) => T.filterCards(cards, f, today).map((c) => c.id).join('');
  assert.equal(ids({}), 'abcde');
  assert.equal(ids({ assignee: 3 }), 'ab');
  assert.equal(ids({ assignee: 'none' }), 'cde');
  assert.equal(ids({ label: 'l1' }), 'a');
  assert.equal(ids({ due: 'overdue' }), 'a');
  assert.equal(ids({ due: 'today' }), 'b');
  assert.equal(ids({ due: 'week' }), 'bc');
  assert.equal(ids({ due: 'none' }), 'e');
  assert.equal(ids({ assignee: 3, due: 'today' }), 'b');
  assert.equal(T.dueState('2026-12-18', today), 'overdue');
  assert.equal(T.dueState('2026-12-20', today), 'soon');
  assert.equal(T.dueState('2026-12-30', today), '');
});

test('inline Markdown round trips description runs', () => {
  const runs = T.parseInline('Xem **kỹ** *mục* `a*b` [đây](https://example.test/x) [xấu](javascript:x)');
  eq(runs, [{ t: 'Xem ' }, { t: 'kỹ', b: 1 }, { t: ' ' }, { t: 'mục', i: 1 }, { t: ' ' }, { t: 'a*b', c: 1 }, { t: ' ' }, { t: 'đây', a: 'https://example.test/x' }, { t: ' xấu' }]);
  assert.equal(T.inlineMd(runs), 'Xem **kỹ** *mục* `a*b` [đây](https://example.test/x) xấu');
  eq(T.parseInline(''), []);
  eq(T.parseInline('a \\*b\\*'), [{ t: 'a *b*' }]);
});

test('page ids come from links or bare ids', () => {
  const id = '0f8fad5b-d9cb-469f-a165-70867728950e';
  assert.equal(T.pageId('https://app.example.test/a/' + id + '#x'), id);
  assert.equal(T.pageId(id), id);
  assert.equal(T.pageId('xin chào'), null);
});

test('tasks: a column is done by its flag, or by default when titled Xong; the toggle writes the flag', () => {
  assert.equal(T.isDone({ title: 'Xong' }), true);
  assert.equal(T.isDone({ title: ' xong ' }), true);
  assert.equal(T.isDone({ title: 'Xong', done: 0 }), false);
  assert.equal(T.isDone({ title: 'Đã giao', done: 1 }), true);
  assert.equal(T.isDone({ title: 'Cần làm' }), false);
  eq(T.doneOps({ id: 'c1', title: 'Cần làm' }), [{ op: 'patch', coll: 'columns', id: 'c1', fields: { done: 1 } }]);
  eq(T.doneOps({ id: 'c2', title: 'Xong' }), [{ op: 'patch', coll: 'columns', id: 'c2', fields: { done: 0 } }]);
});

test('forgeLink accepts pull and merge request addresses and normalizes them', () => {
  eq(T.forgeLink(' https://GitHub.com/acme/app/pull/12/ '), { url: 'https://github.com/acme/app/pull/12', label: 'acme/app#12' });
  eq(T.forgeLink('https://git.example.test/grp/sub/svc/-/merge_requests/3'), { url: 'https://git.example.test/grp/sub/svc/-/merge_requests/3', label: 'grp/sub/svc!3' });
  for (const bad of ['http://github.com/a/b/pull/1', 'https://github.com/a/b/issues/1', 'javascript:alert(1)//pull/1', 'https://u@github.com/a/b/pull/1', '']) {
    assert.equal(T.forgeLink(bad), null, bad);
  }
});

test('forgeBadge summarizes state, CI and approvals', () => {
  eq(T.forgeBadge({ state: 'merged', ci: 'success', approvals: 2 }), { text: 'Đã gộp · CI ✓ · 2 duyệt', tone: 'merged' });
  eq(T.forgeBadge({ state: 'open', ci: 'failure', approvals: 0 }), { text: 'Đang mở · CI ✗', tone: 'fail' });
  eq(T.forgeBadge({ state: 'closed', ci: 'pending', approvals: 1 }), { text: 'Đã đóng · CI … · 1 duyệt', tone: 'closed' });
  eq(T.forgeBadge({ error: 'máy chủ trả về 404' }), { text: 'Không đọc được', tone: 'err' });
  eq(T.forgeBadge(undefined), { text: 'Chưa có trạng thái', tone: '' });
});

test('a card in a finished column is never overdue', () => {
  const today = '2026-12-19', cards = [{ id: 'a', due: '2026-12-01' }];
  assert.equal(T.dueState('2026-12-01', today, true), '');
  assert.equal(T.dueState('2026-12-19', today, true), '');
  assert.equal(T.filterCards(cards, { due: 'overdue' }, today, true).length, 0);
  assert.equal(T.filterCards(cards, {}, today, true).length, 1);
});
