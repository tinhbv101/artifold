import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';

const read = (f) => readFileSync(new URL('./files/' + f, import.meta.url), 'utf8');
const window = {};
const ctx = { window, URL, document: { readyState: 'loading', addEventListener() {} } };
vm.createContext(ctx);
for (const f of ['live@1.js', 'sheet-engine@1.js', 'tasks-edit@1.js', 'doc-edit@1.js', 'db-edit@1.js', 'timeline@1.js']) vm.runInContext(read(f), ctx);
const TL = window.Timeline, T = window.TasksEdit, B = window.DbEdit, L = window.Live;
const plain = (v) => JSON.parse(JSON.stringify(v));
const eq = (a, b, m) => assert.deepEqual(plain(a), plain(b), m);

test('nextDate matches the server on the shared cases, month ends included', () => {
  const cases = JSON.parse(readFileSync(new URL('./testdata/recur_cases.json', import.meta.url), 'utf8'));
  for (const c of cases) {
    const r = { every: c.every, interval: c.interval };
    if (c.weekday) r.weekday = c.weekday;
    if (c.day) r.day = c.day;
    if (c.anchor) r.anchor = c.anchor;
    assert.equal(TL.nextDate(c.base, r), c.want, JSON.stringify(c));
  }
  assert.equal(TL.nextDate('2026-12-21', { every: 'yearly', interval: 1 }), '');
});

test('layout places bars from start to end at the zoom scale and leaves undated items out', () => {
  const items = [
    { id: 'a', title: 'A', start: '2026-12-01', end: '2026-12-03' },
    { id: 'b', title: 'B', start: '2026-12-05', end: '2026-12-05', milestone: true },
    { id: 'c', title: 'C' },
  ];
  const day = TL.layout(items, 'day', '2026-12-02');
  assert.equal(day.ppd, TL.ZOOMS.day);
  assert.equal(day.from, '2026-11-28');
  assert.ok(day.days >= 7 + 14);
  eq(day.bars.map((b) => [b.id, b.row, b.x, b.w]), [['a', 0, 3 * day.ppd, 3 * day.ppd], ['b', 1, 7 * day.ppd, day.ppd]]);
  assert.equal(day.bars[1].milestone, true);
  eq(day.unscheduled.map((i) => i.id), ['c']);
  assert.equal(day.today, 4 * day.ppd);
  const month = TL.layout(items, 'month', '2026-12-02');
  assert.equal(month.bars[0].w, 3 * TL.ZOOMS.month);
  const far = TL.layout(items, 'week', '2027-03-01');
  assert.ok(far.from <= '2026-11-28' && TL.dayNum(far.from) + far.days > TL.dayNum('2027-03-01'));
});

test('ticks label days, Mondays or month starts by zoom', () => {
  const l = TL.layout([{ id: 'a', start: '2026-12-01', end: '2026-12-31' }], 'week', '2026-12-01');
  const ticks = TL.ticks(l);
  assert.ok(ticks.length >= 5);
  for (const t of ticks) assert.equal(TL.isoWeekday(TL.dayNum(t.date)), 1);
  const months = TL.ticks(TL.layout([{ id: 'a', start: '2026-11-20', end: '2027-02-10' }], 'month', '2026-12-01'));
  eq(months.map((t) => t.label), ['12/2026', '1/2027', '2/2027']);
});

test('dragging moves both ends; edges resize without crossing; points stay points', () => {
  const bar = { start: '2026-12-01', end: '2026-12-03' };
  eq(TL.dragDates(bar, 'move', 2), { start: '2026-12-03', end: '2026-12-05' });
  eq(TL.dragDates(bar, 'end', -1), { start: '2026-12-01', end: '2026-12-02' });
  eq(TL.dragDates(bar, 'end', -5), { start: '2026-12-01', end: '2026-12-01' });
  eq(TL.dragDates(bar, 'start', 9), { start: '2026-12-03', end: '2026-12-03' });
  eq(TL.dragDates(bar, 'start', -2), { start: '2026-11-29', end: '2026-12-03' });
  eq(TL.dragDates({ start: '2026-12-05', end: '2026-12-05' }, 'move', -31), { start: '2026-11-04', end: '2026-11-04' });
  assert.equal(TL.deltaDays(TL.ZOOMS.week * 2.4, 'week'), 2);
  assert.equal(TL.deltaDays(-TL.ZOOMS.day * 0.6, 'day'), -1);
  assert.equal(TL.deltaDays(3, 'day'), 0);
});

test('critical path is the longest chain by duration and ignores cycles', () => {
  const items = [
    { id: 'a', start: '2026-12-01', end: '2026-12-03', deps: [] },
    { id: 'b', start: '2026-12-04', end: '2026-12-05', deps: ['a'] },
    { id: 'c', start: '2026-12-04', end: '2026-12-08', deps: ['a'] },
    { id: 'd', start: '2026-12-09', end: '2026-12-09', deps: ['b', 'c', 'gone'] },
    { id: 'x', start: '2026-12-01', end: '2026-12-20', deps: ['y'] },
    { id: 'y', start: '2026-12-01', end: '2026-12-20', deps: ['x'] },
    { id: 'u', deps: ['a'] },
  ];
  const cp = TL.criticalPath(items);
  eq([...cp.ids].sort(), ['a', 'c', 'd']);
  eq([...cp.edges].sort(), ['a>c', 'c>d']);
  eq([...TL.criticalPath([]).ids], []);
});

test('arrows run from the end of a prerequisite to the start of its dependant', () => {
  const l = TL.layout([
    { id: 'a', start: '2026-12-01', end: '2026-12-02' },
    { id: 'b', start: '2026-12-04', end: '2026-12-05', deps: ['a', 'nope'] },
  ], 'day', '2026-12-01');
  const links = TL.links(l, 32);
  assert.equal(links.length, 1);
  const a = l.bars[0], b = l.bars[1];
  assert.equal(links[0].key, 'a>b');
  assert.ok(links[0].d.startsWith(`M${a.x + a.w} 16`));
  assert.ok(links[0].d.endsWith(`H${b.x}`));
});

test('one undo step restores both dates of a task after a resize', () => {
  const before = { cards: { k1: { column: 'c', at: 'a0', title: 'A', due: '2026-12-03' } } };
  const fields = T.timelineFields(before.cards.k1, '2026-12-01', '2026-12-04');
  eq(fields, { start: '2026-12-01', due: '2026-12-04' });
  const ops = [{ op: 'patch', coll: 'cards', id: 'k1', fields }];
  const after = L.applyOps(before, ops).state;
  const undo = L.invert(ops, before);
  assert.equal(undo.length, 1);
  eq(L.applyOps(after, undo).state.cards.k1, before.cards.k1);
  eq(T.timelineFields(before.cards.k1, '2026-12-05', '2026-12-05'), { start: null, due: '2026-12-05' });
  eq(T.timelineFields({ start: '2026-12-01' }, '2026-12-02', '2026-12-02'), { start: '2026-12-02', due: null });
});

test('task items carry dates, milestones and dependencies; deleting a card drops it from others', () => {
  const st = {
    columns: { c: { at: 'a0', title: 'Cần làm' } },
    cards: {
      k1: { column: 'c', at: 'a0', title: 'A', due: '2026-12-03', milestone: 1 },
      k2: { column: 'c', at: 'a1', title: 'B', start: '2026-12-04', due: '2026-12-06', deps: ['k1'] },
      k3: { column: 'c', at: 'a2', title: 'C', deps: ['k1', 'k2'] },
    },
  };
  eq(T.timelineItems(T.ordered(st)[0].cards), [
    { id: 'k1', title: 'A', start: '2026-12-03', end: '2026-12-03', milestone: true, deps: [] },
    { id: 'k2', title: 'B', start: '2026-12-04', end: '2026-12-06', milestone: false, deps: ['k1'] },
    { id: 'k3', title: 'C', start: '', end: '', milestone: false, deps: ['k1', 'k2'] },
  ]);
  eq(T.deleteCardOps(st, 'k1'), [
    { op: 'delete', coll: 'cards', id: 'k1' },
    { op: 'patch', coll: 'cards', id: 'k2', fields: { deps: null } },
    { op: 'patch', coll: 'cards', id: 'k3', fields: { deps: ['k2'] } },
  ]);
});

test('database rows become timeline items from the view dates and a self relation', () => {
  const self = '0f8fad5b-d9cb-469f-a165-70867728950e';
  const props = [
    { id: 's', name: 'Bắt đầu', type: 'date' },
    { id: 'e', name: 'Kết thúc', type: 'date' },
    { id: 'dep', name: 'Chờ', type: 'relation', target: self },
    { id: 'other', name: 'Khác', type: 'relation', target: 'aaaaaaaa-d9cb-469f-a165-70867728950e' },
  ];
  const rows = [{ id: 'r1', title: 'A', s: '2026-12-01', e: '2026-12-03' }, { id: 'r2', title: '', s: '2026-12-04', dep: ['r1'] }];
  const v = { type: 'timeline', date: 's', end: 'e' };
  eq(B.timelineProps(v, props, self), { start: 's', end: 'e', deps: 'dep' });
  eq(B.timelineItems(rows, v, props, self), [
    { id: 'r1', title: 'A', start: '2026-12-01', end: '2026-12-03', milestone: false, deps: [] },
    { id: 'r2', title: 'Không tên', start: '2026-12-04', end: '2026-12-04', milestone: false, deps: ['r1'] },
  ]);
  eq(B.timelineOps(rows[1], v, props, self, '2026-12-05', '2026-12-07'), [{ op: 'patch', coll: 'rows', id: 'r2', fields: { s: '2026-12-05', e: '2026-12-07' } }]);
  const point = { type: 'timeline', date: 's' };
  eq(B.timelineProps(point, props.slice(0, 1), self), { start: 's', end: '', deps: '' });
  eq(B.timelineOps(rows[0], point, props.slice(0, 1), self, '2026-12-02', '2026-12-02'), [{ op: 'patch', coll: 'rows', id: 'r1', fields: { s: '2026-12-02' } }]);
  assert.ok(B.VIEW_TYPES.some(([t]) => t === 'timeline'));
});

test('the component drags, resizes and keys a bar as one write each, undoes it, and stays still for viewers', async () => {
  const { boot } = await import('./testdata/fakedom.mjs');
  const dom = boot([read('live@1.js'), read('timeline@1.js')], 'tl');
  const W = dom.window;
  let state = { cards: { k1: { start: '2026-12-01', due: '2026-12-03' }, k2: { due: '2026-12-08', milestone: 1 } } };
  const sent = [], opened = [];
  let editable = true;
  const ctl = W.Timeline.mount(dom.root, {
    canEdit: () => editable, today: () => '2026-12-02', state: () => state, open: (id) => opened.push(id),
    items: () => Object.entries(state.cards).map(([id, c]) => ({ id, title: id, start: c.start || c.due, end: c.due, milestone: c.milestone === 1, deps: [] })),
    opsFor: (id, d) => [{ op: 'patch', coll: 'cards', id, fields: { start: d.start, due: d.end } }],
    send: (ops) => { sent.push(ops); state = W.Live.applyOps(state, ops).state; ctl.render(); return Promise.resolve({ ok: true }); },
  });
  ctl.render();
  const bars = () => {
    const out = [];
    const walk = (n) => { if (n.dataset?.bar) out.push(n); (n.kids || []).forEach(walk); };
    walk(dom.root);
    return out;
  };
  const bar = (id) => bars().find((b) => b.dataset.bar === id);
  const fields = (i) => JSON.stringify(sent[i][0].fields);
  const ev = (o) => ({ button: 0, preventDefault() {}, stopPropagation() {}, ...o });
  assert.ok(bar('k1').attrs['aria-label'].includes('01/12/2026 → 03/12/2026'));
  assert.ok(bar('k2').cls.has('tl-mile'));
  const ppd = W.Timeline.ZOOMS.week;
  bar('k1').fire('pointerdown', ev({ clientX: 100, pointerId: 1 }));
  dom.emit('pointermove', { clientX: 100 + ppd, pointerId: 1 });
  dom.emit('pointermove', { clientX: 100 + 2 * ppd, pointerId: 1 });
  dom.emit('pointerup', { clientX: 100 + 2 * ppd, pointerId: 1 });
  await dom.tick(0);
  assert.equal(sent.length, 1);
  assert.equal(fields(0), JSON.stringify({ start: '2026-12-03', due: '2026-12-05' }));
  bar('k1').kids.find((n) => n.cls.has('tl-grip-end')).fire('pointerdown', ev({ clientX: 0, pointerId: 2 }));
  dom.emit('pointermove', { clientX: 3 * ppd, pointerId: 2 });
  dom.emit('pointerup', { clientX: 3 * ppd, pointerId: 2 });
  await dom.tick(0);
  assert.equal(fields(1), JSON.stringify({ start: '2026-12-03', due: '2026-12-08' }));
  bar('k1').fire('keydown', ev({ key: 'ArrowLeft', shiftKey: true }));
  await dom.tick(0);
  assert.equal(fields(2), JSON.stringify({ start: '2026-12-03', due: '2026-12-07' }));
  const tl = dom.root.kids[0];
  tl.fire('keydown', ev({ key: 'z', ctrlKey: true }));
  await dom.tick(0);
  assert.equal(sent.length, 4);
  assert.equal(JSON.stringify(state.cards.k1), JSON.stringify({ start: '2026-12-03', due: '2026-12-08' }));
  bar('k2').fire('pointerdown', ev({ clientX: 5, pointerId: 3 }));
  dom.emit('pointerup', { clientX: 5, pointerId: 3 });
  assert.equal(sent.length, 4);
  assert.deepEqual(opened, ['k2']);
  editable = false;
  ctl.render();
  for (const b of bars()) {
    assert.equal(b._on?.pointerdown, undefined);
    assert.ok(!b.kids.some((n) => n.cls.has('tl-grip')));
  }
  bar('k1').fire('keydown', ev({ key: 'ArrowRight' }));
  tl.fire('keydown', ev({ key: 'z', ctrlKey: true }));
  assert.equal(sent.length, 4);
  bar('k1').fire('click', {});
  assert.deepEqual(opened, ['k2', 'k1']);
});

test('a database reads its own rows for a self relation, rows added later included, and takes its page id from hello', async () => {
  const { boot } = await import('./testdata/fakedom.mjs');
  const self = '0f8fad5b-d9cb-469f-a165-70867728950e';
  const files = ['live@1.js', 'sheet-engine@1.js', 'doc-edit@1.js', 'db-edit@1.js', 'db-body@1.js', 'db-ui@1.js', 'db@1.js'].map(read);
  const e = boot(files, 'db');
  e.window.parent = { postMessage() {} };
  e.streams[0].emit('hello', {
    seq: 1, page: self, liveToken: 'lt', me: { id: 1, name: 'A', canEdit: true, client: 'c1' }, snapshot: [
      { coll: 'props', id: 'dep', seq: 1, data: { at: 'a0', name: 'Chờ', type: 'relation', target: self } },
      { coll: 'rows', id: 'r1', seq: 1, data: { at: 'a0', title: 'Một' } },
    ],
  });
  const app = e.window.DbApp.app;
  assert.equal(app.selfPage, self);
  assert.equal(app.refs.get(self)?.rows.get('r1')?.title, 'Một');
  app.send([{ op: 'set', coll: 'rows', id: 'r2', data: { at: 'a1', title: 'Hai', dep: ['r1'] } }]);
  assert.equal(app.refs.get(self)?.rows.get('r2')?.title, 'Hai');
  assert.equal(e.posts.filter((p) => String(p.url).includes('_live/refs')).length, 0);
});

test('the card panel drops deleted dependencies when adding one and saves a repeat rule', async () => {
  const { boot } = await import('./testdata/fakedom.mjs');
  const e = boot([read('timeline@1.js'), read('tasks-timeline@1.js')], 'x');
  const patches = [];
  const all = [];
  const walk = (n) => { all.push(n); (n.kids || []).forEach(walk); };
  const host = e.root;
  e.window.TasksTimeline.fields({
    c: { id: 'k1', title: 'A', due: '2026-01-31', deps: ['gone', 'k2'], recur: { every: 'monthly', interval: 1 } }, ro: false, today: '2026-01-01',
    cards: [{ id: 'k1', title: 'A' }, { id: 'k2', title: 'B' }, { id: 'k3', title: 'C' }],
    field: () => host, patch: (f) => patches.push(JSON.stringify(f)), open() {},
  });
  walk(host);
  const by = (k) => all.find((n) => n.dataset?.f === k);
  by('tl:dep').value = 'k3';
  by('tl:dep').fire('change');
  by('tl:every').value = 'weekly';
  by('tl:n').value = '2';
  by('tl:wd').value = '5';
  by('tl:every').fire('change');
  assert.deepEqual(patches, [JSON.stringify({ deps: ['k2', 'k3'] }), JSON.stringify({ recur: { every: 'weekly', interval: 2, weekday: 5 } })]);
  assert.ok(all.some((n) => String(n.textContent).startsWith('Lần tới: 28/02/2026')));
});

test('the day scale reads Day in English and Ngày in Vietnamese, apart from the Date property', () => {
  const names = (catalog) => {
    const win = {}, c = { window: win, URL, TP_I18N: catalog, document: { readyState: 'loading', addEventListener() {} } };
    vm.createContext(c);
    for (const f of ['live@1.js', 'timeline@1.js']) vm.runInContext(read(f), c);
    return plain(win.Timeline.ZOOM_NAMES);
  };
  const en = JSON.parse(readFileSync(new URL('../i18n/runtime.en.json', import.meta.url), 'utf8'));
  assert.deepEqual(names(en), [['day', 'Day'], ['week', 'Week'], ['month', 'Month']]);
  assert.deepEqual(names(undefined), [['day', 'Ngày'], ['week', 'Tuần'], ['month', 'Tháng']]);
  assert.equal(en['Ngày'], 'Date');
});
