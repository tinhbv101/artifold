import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { boot } from './testdata/fakedom.mjs';

const read = (f) => readFileSync(new URL('./files/' + f, import.meta.url), 'utf8');
const SRC = read('unsent@1.js');
const fresh = () => boot([SRC], 'x', {});
const { collect } = fresh().window.Unsent;
const set = (coll, id, data) => ({ op: 'set', coll, id, data });
const patch = (coll, id, fields) => ({ op: 'patch', coll, id, fields });

test('unsent: every live kind gives the words of its edits back', () => {
  const run = (...ts) => ts.map((t) => ({ t }));
  const sheet = {
    cols: { c1: { tab: 't', at: 'a0' }, c2: { tab: 't', at: 'a1' }, z: { tab: 'u', at: 'a0' } },
    rows: { r2: { tab: 't', at: 'a1' }, r1: { tab: 't', at: 'a0' } },
  };
  const db = { props: { p1: { name: 'Ghi chú', type: 'text' }, p2: { name: 'Trạng thái', type: 'select' } }, rows: { w: {} } };
  const cases = {
    doc: [[patch('blocks', 'b', { runs: run('Xin ', 'chào') })], {}, 'Xin chào'],
    'doc table': [[patch('blocks', 'b', { rows: [[run('a'), run('b', 'c')], [run('d'), []]] })], {}, 'a\tbc\nd\t'],
    sheet: [[patch('rows', 'r2', { c2: { in: '=A1+1', b: true }, c1: { in: 12 } })], sheet, 'B2: =A1+1\nA2: 12'],
    design: [[patch('html', 'h', { html: '<style>p{}</style><p>Giảm &amp; giá</p><p>50%</p>' })], {}, 'Giảm & giá\n50%'],
    tasks: [[patch('cards', 'c', { desc: run('Gọi ', 'khách'), checklist: [{ t: 'Một' }, { t: 'Hai', done: 1 }], column: 'col9' })], {}, 'Gọi khách\nMột\nHai'],
    db: [[patch('rows', 'w', { title: 'Dòng', p1: 'nhớ', p2: 'o1' })], db, 'Dòng\nGhi chú: nhớ'],
    form: [[set('fields', 'f', { type: 'choice', at: 'a0', label: 'Ăn gì?', options: ['Phở', 'Bún'] })], {}, 'Ăn gì?\nPhở\nBún'],
    dashboard: [[patch('cards', 'k', { title: 'Doanh thu', text: 'quý 1' })], {}, 'Doanh thu\nquý 1'],
    whiteboard: [[set('elements', 'n', { type: 'note', x: 1, y: 2, text: 'ý tưởng', fill: 'yellow' })], {}, 'ý tưởng'],
  };
  for (const [name, [ops, view, want]] of Object.entries(cases)) assert.equal(collect({ ops, view, kept: {} }).text, want, name);
});

test('unsent: only the last words of a field come back, and moves and deletes are counted', () => {
  const ops = [patch('elements', 'n', { text: 'a' }), patch('elements', 'n', { text: 'ab' }), patch('elements', 'n', { x: 5 }), { op: 'delete', coll: 'elements', id: 'm' }];
  const kept = { elements: { n: { text: '', x: 1 }, m: { x: 1 } } };
  assert.deepEqual({ ...collect({ ops, view: {}, kept }) }, { text: 'ab', other: 2 });
});

test('unsent: what the page has already is not called lost', () => {
  const kept = { blocks: { b: { runs: [{ t: 'đã lưu' }] } }, rows: { r: { c: { in: 'ô cũ' } } } };
  const ops = [patch('blocks', 'b', { runs: [{ t: 'đã lưu' }] }), { op: 'delete', coll: 'blocks', id: 'x' }];
  assert.deepEqual({ ...collect({ ops, view: {}, kept, typed: 'ô cũ' }) }, { text: '', other: 0 });
});

test('unsent: text still in the focused field comes back once', () => {
  assert.equal(collect({ ops: [], view: {}, kept: {}, typed: ' đang gõ ' }).text, 'đang gõ');
  assert.equal(collect({ ops: [patch('cards', 'c', { title: 'đang gõ dở' })], view: {}, kept: {}, typed: 'đang gõ' }).text, 'đang gõ dở');
  const kept = { blocks: { b: { rows: [[[{ t: 'ô ' }, { t: 'bảng' }]]] } }, cards: { c: { checklist: [{ t: 'mục' }] } }, fields: { f: { options: ['Phở'] } } };
  for (const typed of ['ô bảng', 'mục', 'Phở']) assert.equal(collect({ ops: [], view: {}, kept, typed }).text, '', `${typed} is saved already`);
  const { typing } = fresh().window.Unsent, at = (n) => typing({ activeElement: n });
  assert.equal(at({ tagName: 'TEXTAREA', value: 'a' }), 'a');
  assert.equal(at({ tagName: 'INPUT', type: 'text', value: 'b' }), 'b');
  assert.equal(at({ tagName: 'INPUT', type: 'search', value: 'b' }), '');
  assert.equal(at({ tagName: 'DIV', isContentEditable: true, innerText: 'c' }), 'c');
  assert.equal(at({ tagName: 'TEXTAREA', readOnly: true, value: 'a' }), '');
  assert.equal(at({ tagName: 'TEXTAREA', value: 'a', dataset: { kept: '1' } }), '', 'a comment being written stays where it is');
  assert.equal(at(null), '');
});

test('unsent: the dialog holds the text, copies it, and takes more text while open', async () => {
  const e = fresh(), shown = [], body = e.context.document.body;
  Object.getPrototypeOf(body).showModal = function () { shown.push(this); };
  let copied = '';
  e.context.navigator = { clipboard: { writeText: async (t) => { copied = t; } } };
  const give = (...ops) => e.window.Unsent.give({ ops, view: {}, kept: { elements: { m: {} } } });
  assert.equal(give({ op: 'delete', coll: 'elements', id: 'm' }), false, 'nothing to copy');
  assert.equal(give(patch('elements', 'n', { text: 'một' }), { op: 'delete', coll: 'elements', id: 'm' }), true);
  assert.equal(give(patch('elements', 'o', { text: 'hai' })), true);
  assert.equal(shown.length, 1);
  const kids = [...shown[0].children], area = kids.find((n) => n.tagName === 'TEXTAREA'), bar = kids.at(-1);
  assert.equal(area.value, 'một\n\nhai');
  assert.equal(area.readOnly, true);
  assert.match(kids.map((n) => n.textContent).join(' '), /1 thay đổi khác không có chữ/);
  [...bar.children].find((b) => b.textContent === 'Sao chép').fire('click');
  await e.tick(0);
  assert.equal(copied, 'một\n\nhai');
});
