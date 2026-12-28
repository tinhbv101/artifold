import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { boot } from './testdata/fakedom.mjs';

const read = (f) => readFileSync(new URL('./files/' + f, import.meta.url), 'utf8');
const SRCS = ['unsent@1.js', 'live@1.js', 'design-comments@1.js', 'sheet-engine@1.js', 'tasks-edit@1.js', 'tasks@1.js'].map(read);
const walk = (n) => [n, ...[...(n.children || [])].flatMap(walk)];
const ME = { id: 1, name: 'An', canEdit: true, client: 'c1' };

function page(card, me = ME, done = 0, srcs = SRCS) {
  const e = boot(srcs, 'tasks', {}), parent = { postMessage() {} };
  e.context.Date = Date;
  e.window.parent = parent;
  e.streams[0].emit('hello', { seq: 1, me, liveToken: 'tok', snapshot: [{ coll: 'columns', id: 'c', data: { title: 'Cột', at: 'a0', done } }, { coll: 'cards', id: 'k', data: { column: 'c', title: 'Việc', at: 'a0', ...card } }] });
  const say = (data) => e.emit('message', { source: parent, data });
  say({ k: 'people', list: [{ id: 1, name: 'An', token: '@an' }, { id: 2, name: 'Bình', token: '@binh' }] });
  e.window.TasksUI.openCard('k');
  const rows = () => walk(e.root).filter((n) => String(n.className).split(' ').includes('tk-check') && walk(n).some((x) => x.dataset?.f?.startsWith('as:')));
  return { ...e, say, rows, texts: () => rows().map((r) => walk(r).filter((n) => String(n.className).includes('tk-away')).map((n) => n.textContent).join()), T: e.window.TasksEdit };
}

test('someone is away on the due day, or on every working day until then', () => {
  const { T } = page({}), today = '2026-12-31';
  const week = { '2027-01-04': 3, '2027-01-05': 3, '2027-01-06': 3, '2027-01-07': 3, '2027-01-08': 3 };
  for (const [name, days, start, due, want] of [
    ['the whole due day', { '2027-01-04': 3 }, '', '2027-01-04', 'whole'],
    ['the morning', { '2027-01-04': 1 }, '2027-01-04', '2027-01-04', 'morning'],
    ['the afternoon', { '2027-01-04': 2 }, '', '2027-01-04', 'afternoon'],
    ['another day', { '2027-01-05': 3 }, '', '2027-01-04', ''],
    ['the week before a Sunday', week, '2027-01-04', '2027-01-10', 'all'],
    ['all but half a day', { ...week, '2027-01-06': 1 }, '2027-01-04', '2027-01-10', ''],
    ['started long ago, away from today', { '2026-12-31': 3, '2027-01-01': 3 }, '2026-11-01', '2027-01-02', 'all'],
    ['no start', week, '', '2027-01-10', ''],
    ['a weekend at work', { '2027-01-08': 3 }, '2027-01-09', '2027-01-10', ''],
    ['overdue', { '2026-12-30': 3 }, '', '2026-12-30', ''],
    ['no due day', week, '2027-01-04', '', ''],
    ['nothing known', undefined, '2027-01-04', '2027-01-04', ''],
    ['years ahead', week, '2027-01-04', '9999-12-31', ''],
  ]) assert.equal(T.awayOn(days, start, due, today), want, name);
});

test('the picker says it next to the person, still lets you choose them, and follows the message', async () => {
  const p = page({ due: '2090-01-04' });
  assert.deepEqual(p.texts(), ['', ''], 'an old shell says nothing');
  p.say({ k: 'away', today: '2090-01-02', days: { 2: { '2090-01-04': 1 } } });
  assert.deepEqual(p.texts(), ['', 'Vắng buổi sáng ngày hạn']);
  const box = walk(p.rows()[1]).find((n) => n.dataset?.f === 'as:2');
  assert.ok(!box.disabled);
  box.checked = true;
  box.fire('change', { target: box });
  await p.tick(300);
  const ops = p.posts.filter((x) => x.url.endsWith('/ops')).flatMap((x) => JSON.parse(x.init.body).ops);
  assert.deepEqual(ops.map((o) => o.fields), [{ assignees: [2] }]);
  p.say({ k: 'away', today: '2090-01-02', days: {} });
  assert.deepEqual(p.texts(), ['', '']);
  p.say({ k: 'away', days: 'x' });
  assert.deepEqual(p.texts(), ['', '']);
});

test('a finished card says nothing', () => {
  const p = page({ due: '2090-01-04' }, ME, 1);
  p.say({ k: 'away', today: '2090-01-02', days: { 2: { '2090-01-04': 3 } } });
  assert.deepEqual(p.texts(), ['', '']);
});

test('the note follows the day while the date still has the focus', () => {
  const p = page({ due: '2090-01-04' });
  p.say({ k: 'away', today: '2090-01-02', days: { 2: { '2090-01-05': 3 } } });
  assert.deepEqual(p.texts(), ['', '']);
  const due = walk(p.root).find((n) => n.attrs?.['aria-label'] === 'Hạn chót');
  walk(p.root).find((n) => String(n.className).split(' ').includes('tk-panel')).contains = (n) => n === due;
  p.context.document.activeElement = due;
  for (const [day, want] of [['2090-01-05', 'Vắng ngày hạn'], ['2090-01-06', '']]) {
    due.value = day;
    due.fire('change', { target: due });
    assert.deepEqual(p.texts(), ['', want], day);
  }
  assert.ok(walk(p.root).includes(due), 'the field is not replaced under the hand');
});

test('the board works next to a helper from before the update', () => {
  const old = SRCS.map((s) => s.replace(/^    awayOn,\n/m, ''));
  assert.notDeepEqual(old, SRCS);
  const p = page({ due: '2090-01-04' }, ME, 0, old);
  p.say({ k: 'away', today: '2090-01-02', days: { 2: { '2090-01-04': 3 } } });
  assert.deepEqual(p.texts(), ['', '']);
});
