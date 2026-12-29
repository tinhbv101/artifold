import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { boot } from './testdata/fakedom.mjs';
import { walk } from './testdata/whiteboard.mjs';

const read = (f) => readFileSync(new URL('./files/' + f, import.meta.url), 'utf8');
const files = ['live@1.js', 'sheet-engine@1.js', 'sheet-extras@1.js', 'dashboard@1.js'].map(read);
const plain = (v) => JSON.parse(JSON.stringify(v));
const all = (node, pred) => { const out = []; walk(node, (n) => { if (pred(n)) out.push(n); }); return out; };
const text = (node) => all(node, () => true).map((n) => n.textContent).join(' ');
const SRC = '11111111-2222-3333-4444-555555555555';
const SNAP = [
  { coll: 'cards', id: 'a', seq: 1, data: { type: 'kpi', x: 0, y: 0, w: 4, h: 2, title: 'Doanh thu', source: { page: SRC, kind: 'sheet', range: 'B2:B9', agg: 'sum' } } },
  { coll: 'cards', id: 'b', seq: 1, data: { type: 'chart', x: 4, y: 0, w: 8, h: 4, title: 'Theo tháng', source: { page: SRC, kind: 'sheet', range: 'A1:C4', chart: 'bar' } } },
  { coll: 'cards', id: 'c', seq: 1, data: { type: 'text', x: 0, y: 4, w: 12, h: 2, body: [{ t: 'Xin ' }, { t: 'chào', b: 1 }, { t: ' đây', a: 'https://example.com' }] } },
  { coll: 'cards', id: 'd', seq: 1, data: { type: 'table', x: 0, y: 2, w: 4, h: 2, title: 'Kín', source: { page: SRC, kind: 'db' } } },
];
const DATA = {
  public: false,
  cards: {
    a: { value: 1234.5 },
    b: { labels: ['T1', 'T2'], series: [{ name: 'Bán', values: [1, 2] }] },
    d: { denied: true },
  },
};

function env(me, opts = {}) {
  const fetch = opts.fetch || (async (url) => (url.endsWith('/_live/computed') ? { ok: true, status: 200, json: async () => opts.data || DATA } : { ok: true, status: 200, json: async () => ({ seq: 2 }) }));
  const e = boot(files, 'dashboard', { fetch });
  e.streams[0].emit('hello', { seq: 1, me, snapshot: opts.snapshot || SNAP, liveToken: me.canEdit ? 'lt' : undefined });
  return e;
}
const editor = { id: 2, name: 'Biên tập', canEdit: true, client: 'c2' };
const owner = { ...editor, id: 1, owner: true, client: 'c1' };
const viewer = { id: 3, name: 'Xem', canEdit: false, client: 'c3' };
const gets = (e) => e.posts.filter((p) => p.url.endsWith('/_live/computed') && !p.init?.method);
const sent = (e) => e.posts.filter((p) => p.url.endsWith('/_live/ops')).flatMap((p) => JSON.parse(p.init.body).ops);

function asking(e, answer) {
  const asked = [];
  e.window.confirm = e.context.confirm = (q) => { asked.push(q); return answer; };
  return asked;
}

test('dashboard: clamp keeps cards on the 12-column grid', () => {
  const { Dashboard: D } = boot(files, 'none').window;
  assert.deepEqual(plain(D.clamp({ x: 10, y: -3, w: 5, h: 0 })), { x: 7, y: 0, w: 5, h: 1 });
  assert.deepEqual(plain(D.clamp({ x: -2, y: 2000, w: 30, h: 99 })), { x: 0, y: 999, w: 12, h: 24 });
  assert.deepEqual(plain(D.clamp({ x: 3.6, y: 1.2, w: 2.5, h: 2 })), { x: 4, y: 1, w: 3, h: 2 });
});

test('dashboard: moving or resizing pushes overlapped cards down, others stay', () => {
  const { Dashboard: D } = boot(files, 'none').window;
  const cards = [
    { id: 'a', x: 0, y: 0, w: 6, h: 2 },
    { id: 'b', x: 6, y: 0, w: 6, h: 2 },
    { id: 'c', x: 0, y: 2, w: 6, h: 3 },
    { id: 'd', x: 0, y: 5, w: 12, h: 1 },
  ];
  const moved = D.settle(cards, { id: 'a', x: 0, y: 1, w: 6, h: 2 });
  assert.deepEqual(plain(moved), { a: { x: 0, y: 1, w: 6, h: 2 }, c: { x: 0, y: 3, w: 6, h: 3 }, d: { x: 0, y: 6, w: 12, h: 1 } });
  const ops = D.layoutOps(cards, { id: 'b', x: 6, y: 0, w: 6, h: 3 });
  assert.deepEqual(plain(ops), [{ op: 'patch', coll: 'cards', id: 'b', fields: { h: 3 } }]);
  const wide = D.layoutOps(cards, { id: 'b', x: 3, y: 0, w: 9, h: 3 });
  assert.deepEqual(plain(wide), [
    { op: 'patch', coll: 'cards', id: 'b', fields: { x: 3, w: 9, h: 3 } },
    { op: 'patch', coll: 'cards', id: 'a', fields: { y: 3 } },
    { op: 'patch', coll: 'cards', id: 'c', fields: { y: 5 } },
    { op: 'patch', coll: 'cards', id: 'd', fields: { y: 8 } },
  ]);
  assert.deepEqual(plain(D.layoutOps(cards, { id: 'd', x: 0, y: 5, w: 12, h: 1 })), []);
});

test('dashboard: keys and pointer deltas map to grid steps', () => {
  const { Dashboard: D } = boot(files, 'none').window;
  const c = { x: 2, y: 3, w: 4, h: 2 };
  assert.deepEqual(plain(D.keyMove(c, 'ArrowRight', false)), { x: 3, y: 3, w: 4, h: 2 });
  assert.deepEqual(plain(D.keyMove(c, 'ArrowUp', false)), { x: 2, y: 2, w: 4, h: 2 });
  assert.deepEqual(plain(D.keyMove(c, 'ArrowLeft', true)), { x: 2, y: 3, w: 3, h: 2 });
  assert.deepEqual(plain(D.keyMove(c, 'ArrowDown', true)), { x: 2, y: 3, w: 4, h: 3 });
  assert.equal(D.keyMove({ x: 0, y: 0, w: 1, h: 1 }, 'ArrowLeft', true), null);
  assert.equal(D.keyMove(c, 'Enter', false), null);
  assert.deepEqual(plain(D.cellDelta(210, -100, 1200, 12)), { dx: 2, dy: -1 });
  assert.deepEqual(plain(D.dragged(c, 'move', { dx: 20, dy: 1 })), { x: 8, y: 4, w: 4, h: 2 });
  assert.deepEqual(plain(D.dragged(c, 'resize', { dx: -9, dy: 30 })), { x: 2, y: 3, w: 1, h: 24 });
});

test('dashboard: new cards go under the last one with type sizes', () => {
  const { Dashboard: D } = boot(files, 'none').window;
  const cards = [{ id: 'a', x: 0, y: 0, w: 6, h: 2 }, { id: 'b', x: 6, y: 1, w: 6, h: 4 }];
  assert.deepEqual(plain(D.addOps(cards, 'chart', 'n1')), [{ op: 'set', coll: 'cards', id: 'n1', data: { type: 'chart', x: 0, y: 5, w: 6, h: 4, title: 'Biểu đồ' } }]);
  assert.deepEqual(plain(D.addOps([], 'text', 'n2')), [{ op: 'set', coll: 'cards', id: 'n2', data: { type: 'text', x: 0, y: 0, w: 12, h: 2 } }]);
});

test('dashboard: the editor sends only changed fields and drops fields that no longer apply', () => {
  const { Dashboard: D } = boot(files, 'none').window;
  const before = { type: 'kpi', x: 0, y: 0, w: 4, h: 2, title: 'A', source: { page: SRC, kind: 'sheet', range: 'A1:A9', agg: 'sum' }, by: 3 };
  assert.deepEqual(plain(D.editOps('a', before, { ...before, title: 'B' })), [{ op: 'patch', coll: 'cards', id: 'a', fields: { title: 'B' } }]);
  assert.deepEqual(plain(D.editOps('a', before, { ...before })), []);
  const chart = D.cardFrom(before, { type: 'chart', title: 'A', kind: 'sheet', page: SRC, range: 'A1:C9', chart: 'line', agg: 'sum', series: 'b, C' });
  assert.deepEqual(plain(chart), { type: 'chart', x: 0, y: 0, w: 4, h: 2, title: 'A', source: { page: SRC, kind: 'sheet', range: 'A1:C9', chart: 'line', series: ['B', 'C'] } });
  const db = D.cardFrom(before, { type: 'kpi', title: '', kind: 'db', page: SRC, view: 'v1', agg: 'avg', col: 'p2' });
  assert.deepEqual(plain(db.source), { page: SRC, kind: 'db', view: 'v1', agg: 'avg', col: 'p2' });
  assert.equal(db.title, undefined);
  const text = D.cardFrom(before, { type: 'text', title: 'Ghi chú', md: 'a **b** [c](https://example.com)' });
  assert.deepEqual(plain(text), { type: 'text', x: 0, y: 0, w: 4, h: 2, title: 'Ghi chú', body: [{ t: 'a ' }, { t: 'b', b: 1 }, { t: ' ' }, { t: 'c', a: 'https://example.com' }] });
  assert.deepEqual(plain(D.editOps('a', before, text)), [{ op: 'patch', coll: 'cards', id: 'a', fields: { type: 'text', title: 'Ghi chú', source: null, body: plain(text.body) } }]);
  assert.equal(D.cardFrom(before, { type: 'kpi', kind: 'sheet', page: SRC, range: '' }).source, undefined);
});

test('dashboard: inline markdown round-trips and refuses script links', () => {
  const { Dashboard: D } = boot(files, 'none').window;
  const runs = D.parseInline('**Đậm** và *nghiêng*, `mã` [x](javascript:alert(1))');
  assert.deepEqual(plain(runs), [{ t: 'Đậm', b: 1 }, { t: ' và ' }, { t: 'nghiêng', i: 1 }, { t: ', ' }, { t: 'mã', c: 1 }, { t: ' [x](javascript:alert(1))' }]);
  assert.equal(D.toMd(runs), '**Đậm** và *nghiêng*, `mã` [x](javascript:alert(1))');
  assert.equal(D.toMd([{ t: 'c', a: 'https://example.com', b: 1 }]), '[**c**](https://example.com)');
});

test('dashboard: viewers see computed cards read-only, "Không có quyền" for sources they cannot view', async () => {
  const e = env(viewer);
  await e.tick(500);
  assert.equal(gets(e).length, 1);
  const body = text(e.root);
  assert.match(body, /Doanh thu/);
  assert.match(body, /1\.234,5/);
  assert.match(body, /Không có quyền/);
  assert.ok(all(e.root, (n) => n.tagName === 'STRONG' && n.textContent === 'chào').length);
  assert.equal(all(e.root, (n) => n.tagName === 'A' && n.attrs.href === 'https://example.com' && n.attrs.rel === 'noopener noreferrer').length, 1);
  assert.ok(all(e.root, (n) => n.tagName === 'RECT' && n.attrs.class === 'sx-bar').length >= 2, 'bar chart drawn as SVG');
  assert.equal(all(e.root, (n) => n.cls?.has('dbd-grip') || n.dataset?.k === 'edit' || n.dataset?.k === 'add').length, 0);
  const card = all(e.root, (n) => n.cls?.has('dbd-card'))[0];
  card.fire('keydown', { key: 'ArrowRight', preventDefault() {} });
  await e.tick(500);
  assert.equal(sent(e).length, 0);
});

test('dashboard: editors move cards with keys and pointer, one write per gesture', async () => {
  const e = env(editor);
  await e.tick(500);
  const cards = all(e.root, (n) => n.cls?.has('dbd-card'));
  const a = cards.find((n) => n.dataset.id === 'a');
  a.fire('keydown', { key: 'ArrowDown', shiftKey: true, preventDefault() {} });
  await e.tick(500);
  assert.deepEqual(plain(sent(e)), [
    { op: 'patch', coll: 'cards', id: 'a', fields: { h: 3 } },
    { op: 'patch', coll: 'cards', id: 'd', fields: { y: 3 } },
    { op: 'patch', coll: 'cards', id: 'c', fields: { y: 5 } },
  ]);
  const moved = all(e.root, (n) => n.cls?.has('dbd-card') && n.dataset.id === 'a')[0];
  const head = all(moved, (n) => n.cls?.has('dbd-head'))[0];
  head.fire('pointerdown', { button: 0, pointerId: 1, clientX: 10, clientY: 10, target: head, preventDefault() {} });
  head.fire('pointermove', { pointerId: 1, clientX: 80, clientY: 12 });
  head.fire('pointermove', { pointerId: 1, clientX: 145, clientY: 14 });
  head.fire('pointerup', { pointerId: 1, clientX: 145, clientY: 14 });
  await e.tick(500);
  const ops = sent(e).slice(3);
  assert.equal(ops.filter((o) => o.id === 'a').length, 1);
  assert.deepEqual(plain(ops[0]), { op: 'patch', coll: 'cards', id: 'a', fields: { x: 2 } });
});

test('dashboard: a source commit signal refetches, throttled by the server and debounced here', async () => {
  const e = env(viewer);
  await e.tick(500);
  e.streams[0].emit('computed', {});
  e.streams[0].emit('computed', {});
  await e.tick(500);
  assert.equal(gets(e).length, 2);
  e.streams[0].emit('batch', { seq: 2, ops: [{ op: 'patch', coll: 'cards', id: 'a', fields: { x: 1, title: 'Mới' } }] });
  await e.tick(500);
  assert.equal(gets(e).length, 2, 'a layout change does not recompute');
  e.streams[0].emit('batch', { seq: 3, ops: [{ op: 'patch', coll: 'cards', id: 'a', fields: { source: { page: SRC, kind: 'sheet', range: 'B2:B3', agg: 'max' } } }] });
  await e.tick(500);
  assert.equal(gets(e).length, 3);
});

test('dashboard: public viewers see titles only until the owner shows data, and only the owner has the switch', async () => {
  const pub = env({ id: 0, name: '', canEdit: false, client: 'p' }, { data: { public: false, hidden: true, cards: {} } });
  await pub.tick(500);
  assert.match(text(pub.root), /Doanh thu/);
  assert.match(text(pub.root), /Dữ liệu không công khai/);
  assert.doesNotMatch(text(pub.root), /1\.234/);
  const o = env(owner);
  asking(o, true);
  await o.tick(500);
  const sw = all(o.root, (n) => n.dataset?.k === 'public');
  assert.equal(sw.length, 1);
  sw[0].checked = true;
  sw[0].fire('change', { target: sw[0] });
  await o.tick(500);
  assert.deepEqual(plain(sent(o)), [{ op: 'set', coll: 'settings', id: 'main', data: { public: 1 } }]);
  const ed = env(editor);
  await ed.tick(500);
  assert.equal(all(ed.root, (n) => n.dataset?.k === 'public').length, 0);
});

test('dashboard: the card editor saves a source and a new card is added at the bottom', async () => {
  const e = env(editor);
  await e.tick(500);
  const add = all(e.root, (n) => n.dataset?.k === 'add' && n.dataset.type === 'kpi')[0];
  add.click();
  await e.tick(500);
  const [set] = sent(e);
  assert.equal(set.op, 'set');
  assert.deepEqual(plain({ ...set.data }), { type: 'kpi', x: 0, y: 6, w: 4, h: 2, title: 'Số liệu' });
  const edit = all(e.root, (n) => n.dataset?.k === 'edit' && n.dataset.id === 'a')[0];
  edit.click();
  const field = (k) => all(e.root, (n) => n.dataset?.f === k)[0];
  field('range').value = 'C2:C9';
  field('agg').value = 'max';
  all(e.root, (n) => n.dataset?.k === 'save')[0].click();
  await e.tick(500);
  assert.deepEqual(plain(sent(e).at(-1)), { op: 'patch', coll: 'cards', id: 'a', fields: { source: { page: SRC, kind: 'sheet', range: 'C2:C9', agg: 'max' } } });
});

const lost = { public: false, cards: { a: { denied: true, rebind: true, binder: 'Lan', title: 'Sổ quỹ' } } };
const open = (e, id) => all(e.root, (n) => n.dataset?.k === 'edit' && n.dataset.id === id)[0].click();
const press = (e, k) => all(e.root, (n) => n.dataset?.k === k)[0].click();
const input = (e, f) => all(e.root, (n) => n.dataset?.f === f)[0];
const shown = [...SNAP, { coll: 'settings', id: 'main', seq: 1, data: { public: 1 } }];

test('dashboard: saving a card leaves an untouched source out, also on a card whose chooser lost access', async () => {
  const odd = SNAP.map((r) => (r.id === 'a' ? { ...r, data: { ...r.data, source: { agg: 'sum', col: 'b', range: 'B2:B9', kind: 'sheet', page: SRC } } }
    : r.id === 'd' ? { ...r, data: { ...r.data, source: { view: 'v9', kind: 'db', page: SRC } } } : r));
  const e = env(owner, { data: { public: true, cards: { a: lost.cards.a, d: lost.cards.a } }, snapshot: [...odd, shown.at(-1)] });
  const asked = asking(e, true);
  await e.tick(500);
  assert.match(text(e.root), /Lan đã chọn nguồn này nhưng không còn xem được nó/);
  for (const id of ['a', 'd']) {
    open(e, id);
    input(e, 'title').value = 'Tên mới';
    press(e, 'save');
    await e.tick(500);
  }
  assert.deepEqual(plain(sent(e)), ['a', 'd'].map((id) => ({ op: 'patch', coll: 'cards', id, fields: { title: 'Tên mới' } })));
  assert.deepEqual(asked, []);
});

test('dashboard: a member takes over a source with its own button, cleared and set in one batch', async () => {
  const e = env(editor, { data: lost });
  const asked = asking(e, true);
  await e.tick(500);
  open(e, 'b');
  assert.equal(all(e.root, (n) => n.dataset?.k === 'rebind').length, 0);
  open(e, 'a');
  input(e, 'title').value = 'Chưa lưu';
  press(e, 'rebind');
  await e.tick(500);
  const batches = e.posts.filter((p) => p.url.endsWith('/_live/ops')).map((p) => JSON.parse(p.init.body).ops);
  assert.deepEqual(batches, [[
    { op: 'patch', coll: 'cards', id: 'a', fields: { source: null } },
    { op: 'set', coll: 'cards', id: 'a', data: SNAP[0].data },
  ]]);
  assert.deepEqual(asked, []);
  assert.equal(input(e, 'title').value, 'Chưa lưu');
});

test('dashboard: with public data on, connecting a source asks first and names its page', async () => {
  const e = env(editor, { data: { ...lost, public: true }, snapshot: shown });
  const asked = asking(e, false);
  await e.tick(500);
  open(e, 'a');
  press(e, 'rebind');
  input(e, 'range').value = 'C1:C9';
  press(e, 'save');
  await e.tick(500);
  assert.equal(asked.length, 2);
  for (const q of asked) assert.match(q, /liên kết công khai.*“Sổ quỹ”/);
  assert.deepEqual(sent(e), []);
  assert.equal(input(e, 'range').value, 'C1:C9');
  const yes = asking(e, true);
  press(e, 'save');
  await e.tick(500);
  assert.equal(yes.length, 1);
  assert.equal(sent(e)[0].fields.source.range, 'C1:C9');
});

test('dashboard: taking over a source names the databases linked from it', async () => {
  const cards = { d: { denied: true, rebind: true, binder: 'Lan', title: 'Dự án', linked: ['Nhân sự'] } };
  const e = env(editor, { data: { public: true, cards }, snapshot: shown });
  const asked = asking(e, false);
  await e.tick(500);
  open(e, 'd');
  press(e, 'rebind');
  assert.match(asked[0], /“Dự án”, “Nhân sự”/);
  assert.deepEqual(sent(e), []);
});

test('dashboard: turning public data on names the pages it opens; turning it off or having none does not ask', async () => {
  const data = { public: false, cards: { a: { value: 1, title: 'Sổ quỹ' }, b: { labels: [], series: [], title: 'Sổ quỹ' }, d: { denied: true } } };
  const flip = async (e, on) => { const box = all(e.root, (n) => n.dataset?.k === 'public')[0]; box.checked = on; box.fire('change', { target: box }); await e.tick(500); };
  const e = env(owner, { data });
  const asked = asking(e, false);
  await e.tick(500);
  await flip(e, true);
  assert.equal(asked.length, 1);
  assert.match(asked[0], /liên kết công khai.*: “Sổ quỹ”\./);
  assert.deepEqual(sent(e), []);
  asking(e, true);
  await flip(e, true);
  assert.deepEqual(plain(sent(e)[0].data), { public: 1 });
  const linked = env(owner, { data: { public: false, cards: { a: { value: 1, title: 'Sổ quỹ' }, b: { labels: [], series: [], title: 'Dự án', linked: ['Nhân sự', 'Sổ quỹ'] }, d: { denied: true } } } });
  const named = asking(linked, false);
  await linked.tick(500);
  await flip(linked, true);
  assert.match(named[0], /“Nhân sự”/);
  assert.equal(named[0].split('“Sổ quỹ”').length, 2);
  const none = env(owner, { snapshot: [SNAP[2]], data: { public: false, cards: {} } });
  const quiet = asking(none, false);
  await none.tick(500);
  await flip(none, true);
  assert.deepEqual([quiet.length, sent(none).length], [0, 1]);
});

test('dashboard: table dates read day first', async () => {
  const e = env(viewer, { data: { public: false, cards: { d: { head: ['Tên', 'Hạn'], rows: [['Việc', '2027-01-15']] } } } });
  await e.tick(500);
  assert.match(text(e.root), /15\/01\/2027/);
});

test('dashboard: public viewers with data on get the chart type and aggregate the server left in the card', async () => {
  const snapshot = [
    { coll: 'cards', id: 'p', seq: 1, data: { type: 'chart', x: 0, y: 0, w: 6, h: 4, title: 'Tỉ lệ', source: { chart: 'pie' } } },
    { coll: 'cards', id: 'k', seq: 1, data: { type: 'kpi', x: 6, y: 0, w: 3, h: 2, title: 'TB', source: { agg: 'avg' } } },
  ];
  const data = { public: true, cards: { p: { labels: ['A', 'B'], series: [{ name: 'S', values: [1, 3] }] }, k: { value: 2 } } };
  const e = env({ id: 0, name: '', canEdit: false, client: 'p' }, { snapshot, data });
  await e.tick(500);
  assert.ok(all(e.root, (n) => n.tagName === 'PATH' && n.attrs.class === 'sx-slice').length === 2, 'pie slices drawn');
  assert.equal(all(e.root, (n) => n.attrs?.class === 'sx-bar').length, 0);
  assert.match(text(e.root), /Trung bình/);
});

test('dashboard: the moved card keeps keyboard focus after the grid re-renders', async () => {
  const e = env(editor);
  await e.tick(500);
  const focused = [];
  e.root.constructor.prototype.focus = function () { focused.push(this); };
  const a = all(e.root, (n) => n.cls?.has('dbd-card') && n.dataset.id === 'a')[0];
  a.fire('keydown', { key: 'ArrowRight', preventDefault() {} });
  await e.tick(500);
  const now = all(e.root, (n) => n.cls?.has('dbd-card') && n.dataset.id === 'a')[0];
  assert.notEqual(now, a, 're-rendered');
  assert.equal(focused.at(-1), now);
  a.fire('keydown', { key: 'ArrowRight', preventDefault() {} });
  now.fire('keydown', { key: 'ArrowRight', preventDefault() {} });
  await e.tick(500);
  assert.equal(focused.at(-1)?.dataset.id, 'a');
});

test('dashboard: the card editor shows where the cells stand now and sends the pin that goes with them', async () => {
  const pin = (range) => ({ tab: 't1', r0: 'r1', r1: 'r8', c0: 'c2', c1: 'c2', cols: {}, page: SRC, range });
  const stored = { page: SRC, kind: 'sheet', range: 'B2:B9', agg: 'sum', at: pin('B2:B9') };
  const now = { page: SRC, kind: 'sheet', range: 'Thu!C5:C12', agg: 'sum', at: pin('Thu!C5:C12') };
  const other = '99999999-2222-3333-4444-555555555555';
  const snapshot = SNAP.map((r) => (r.id === 'a' ? { ...r, data: { ...r.data, source: stored } } : r));
  for (const [a, shown] of [[{ value: 1, meta: { now } }, now], [{ error: 'mất' }, stored]]) {
    for (const [name, value, want] of [
      ['title', 'Tên mới', undefined],
      ['agg', 'max', { ...shown, agg: 'max' }],
      ['range', 'C9', { ...shown, range: 'C9' }],
      ['page', other, { page: other, kind: 'sheet', range: shown.range, agg: 'sum' }],
    ]) {
      const e = env(editor, { snapshot, data: { ...DATA, cards: { ...DATA.cards, a } } });
      await e.tick(500);
      open(e, 'a');
      assert.equal(input(e, 'range').value, shown.range);
      input(e, name).value = value;
      press(e, 'save');
      await e.tick(500);
      const [op] = plain(sent(e));
      assert.deepEqual(op.fields.source, want, name);
    }
  }
});
