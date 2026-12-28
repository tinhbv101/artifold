import { test } from 'node:test';
import assert from 'node:assert/strict';
import { docPage, EDITOR } from './testdata/docpage.mjs';
import { DocServer } from './docserver.mjs';

const DUE = '2090-01-04';
const line = (extra) => ({ type: 'check', runs: [{ t: 'Gọi' }], ...extra });

async function open(blocks, me = EDITOR, o = {}) {
  const p = docPage({ ...o, missing: ['doc-shared@1.js'], fetch: async (url, init) => ({ ok: true, status: 200, json: async () => (url.endsWith('/ops') ? server.apply('c1', JSON.parse(init.body).ops).reply : {}) }) });
  const at = Object.fromEntries(Object.entries(blocks).map(([id, b], i) => [id, { at: 'a' + i, ...b }]));
  const server = new DocServer({ D: p.window.DocEdit, L: p.window.Live }, at), parent = {};
  p.window.parent = parent;
  p.say = (data) => p.emit('message', { source: parent, data });
  p.hello(blocks, me, { merge: true });
  p.say({ k: 'people', list: [{ id: 1, name: 'An', token: '@an' }, { id: 2, name: 'Bình', token: '@binh' }] });
  await p.tick(50);
  p.chip = (id) => p.block(id).querySelector('.dc-task');
  p.dialog = () => p.root.querySelector('.dc-tkdlg');
  p.saved = () => server.state.blocks;
  p.note = () => p.dialog().querySelector('.dc-tkaway').textContent;
  return p;
}

test('a task of someone away on its day says so on the chip, not once it is ticked', async () => {
  const p = await open({ a: line({ who: 2, due: DUE }), b: line({ who: 2, due: DUE, checked: 1 }), c: line({ who: 1, due: DUE }), d: line({ who: 2 }) });
  const before = p.chip('a').textContent;
  p.say({ k: 'away', today: '2090-01-01', days: { 2: { [DUE]: 2 } } });
  await p.tick(5);
  assert.equal(p.chip('a').textContent, before + 'vắng');
  assert.match(p.chip('a').getAttribute('aria-label'), /Vắng buổi chiều ngày hạn/);
  for (const id of ['b', 'c', 'd']) assert.doesNotMatch(p.chip(id).textContent, /vắng/, id);
  p.say({ k: 'away', today: '2090-01-01', days: {} });
  await p.tick(5);
  assert.equal(p.chip('a').textContent, before);
});

test('the dialog follows the person and the day, and saves all the same', async () => {
  const p = await open({ a: line({}) });
  p.say({ k: 'away', today: '2090-01-01', days: { 2: { [DUE]: 3 } } });
  p.chip('a').click();
  const person = p.dialog().querySelector('.dc-tkperson'), day = p.dialog().querySelector('.dc-tkdate');
  assert.deepEqual(person.children.map((o) => o.textContent), ['Không giao cho ai', 'An', 'Bình']);
  assert.equal(p.note(), '');
  assert.equal(p.dialog().querySelector('.dc-tkaway').getAttribute('role'), 'status');
  person.value = '2';
  person.fire('change');
  assert.equal(p.note(), '');
  day.value = DUE;
  day.fire('input');
  assert.equal(p.note(), 'Vắng ngày hạn');
  person.value = '1';
  person.fire('change');
  assert.equal(p.note(), '');
  person.value = '2';
  p.dialog().querySelector('.dc-primary').click();
  await p.tick(400);
  assert.match(p.chip('a').textContent, /Bình/);
});

test('a reader is told nothing', async () => {
  const p = await open({ a: line({ who: 2, due: DUE }) }, { ...EDITOR, canEdit: false });
  p.say({ k: 'away', today: '2090-01-01', days: { 2: { [DUE]: 3 } } });
  await p.tick(5);
  assert.doesNotMatch(p.chip('a').textContent, /vắng/);
});

const without = (file, part) => (name, src) => {
  if (name !== file) return src;
  const old = src.replace(part, '');
  assert.notEqual(old, src);
  return old;
};
async function addsALine(o) {
  const p = await open({ a: { type: 'paragraph', runs: [{ t: 'Gọi' }] } }, EDITOR, o);
  p.errors = [];
  p.calm = async (ms) => { for (let i = 0; i < 5; i++) try { await p.tick(ms); } catch (err) { p.errors.push(err); } };
  p.batch([{ op: 'patch', coll: 'blocks', id: 'a', fields: { type: 'check', who: 2, due: DUE } }]);
  p.say({ k: 'away', today: '2090-01-01', days: { 2: { [DUE]: 3 } } });
  await p.calm(50);
  return p;
}

test('a page opened before the update keeps its chips and its text with the new task script', async () => {
  const p = await addsALine({ edit: without('doc@1.js', /away: \(who, due\) => .*? \|\| 0,/) });
  assert.ok(p.loads.includes('doc-task@1.js'));
  const tx = p.block('a').querySelector('.dc-text');
  tx.focus();
  tx.textContent = 'Gọi lại';
  tx.fire('input');
  await p.calm(500);
  assert.deepEqual(JSON.parse(JSON.stringify(p.saved().a.runs)), [{ t: 'Gọi lại' }], 'typed text is saved');
  assert.deepEqual(p.errors, []);
  assert.match(p.chip('a').textContent, /Bình/);
  assert.doesNotMatch(p.chip('a').textContent, /vắng/);
  p.chip('a').click();
  assert.equal(p.note(), '');
});
