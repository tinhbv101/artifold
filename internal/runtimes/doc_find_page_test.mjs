import { test } from 'node:test';
import assert from 'node:assert/strict';
import { docPage, EDITOR, VIEWER } from './testdata/docpage.mjs';

const text = (t, extra) => ({ type: 'paragraph', runs: t ? [{ t }] : [], ...extra });
const key = (k, target, more = {}) => {
  const e = { key: k, target, stopped: 0, preventDefault() { this.defaultPrevented = true; }, stopPropagation() { this.stopped++; }, ...more };
  return e;
};
async function open(blocks, me = EDITOR, opts = {}) {
  const e = docPage(opts);
  e.hello(blocks, me);
  const q = (s) => e.root.querySelector(s), all = (s) => e.root.querySelectorAll(s);
  const ctrlF = () => { const ev = key('f', null, { ctrlKey: true }); e.emitDoc('keydown', ev); return ev; };
  const press = (el, k, more) => { const got = {}; el.fire('keydown', key(k, el, { preventDefault() { got.defaultPrevented = true; }, ...more })); return got; };
  const type = async (el, value) => { el.value = value; el.fire('input', {}); await e.tick(300); };
  const by = (label) => all('button').find((b) => b.textContent === label || b.getAttribute('aria-label') === label);
  return Object.assign(e, { q, all, ctrlF, press, type, by, count: () => q('.tf-count').textContent, shown: () => all('.dc-text').map((x) => x.textContent) });
}
async function found(blocks, query, me, opts) {
  const p = await open(blocks, me, opts);
  p.ctrlF();
  await p.tick(50);
  await p.type(p.q('.tf-q'), query);
  return p;
}
const reply = (over = {}) => ({ fetch: async (url, init) => (/ops$/.test(url) && init?.body ? { ok: true, status: 200, json: async () => ({ seq: 50, skipped: [], ...over }) } : new Promise(() => {})) });

test('Ctrl+F loads the search once, a second one is left to the browser, Escape gives the place back', async () => {
  const p = await open({ a: text('một hai') });
  assert.ok(!p.loads.includes('text-find@1.js'));
  p.q('.dc-text').focus();
  assert.ok(p.ctrlF().defaultPrevented);
  await p.tick(50);
  assert.deepEqual(p.loads.filter((f) => /find|marks/.test(f)), ['text-marks@1.js', 'text-find@1.js', 'doc-find@1.js']);
  assert.equal(p.doc.activeElement, p.q('.tf-q'));
  assert.ok(!p.ctrlF().defaultPrevented);
  p.q('.dc-text').focus();
  assert.ok(p.ctrlF().defaultPrevented);
  await p.tick(5);
  assert.equal(p.doc.activeElement, p.q('.tf-q'));
  assert.ok(p.press(p.q('.tf-q'), 'Escape').defaultPrevented);
  assert.ok(p.q('.tf').hidden);
  assert.equal(p.doc.activeElement, p.q('.dc-text'));
});

test('without its files the search says so and the browser finds instead', async () => {
  const p = await open({ a: text('một') }, EDITOR, { missing: ['text-find@1.js'] });
  p.ctrlF();
  await p.tick(50);
  assert.match(p.q('.dc-toast').textContent, /Không tải được phần tìm kiếm/);
  assert.ok(!p.ctrlF().defaultPrevented);
});

test('the search is fetched before the page address runs out', async () => {
  const p = await open({ a: text('một') });
  await p.tick(9 * 60000);
  assert.ok(!p.loads.includes('doc-find@1.js'));
  await p.tick(2 * 60000);
  assert.ok(p.loads.includes('doc-find@1.js'));
  assert.equal(p.q('.tf').hidden, true);
});

test('Enter and Shift+Enter walk through every kind of block, closed sections open', async () => {
  const p = await found({ a: text('Mã số'), h: { type: 'heading', level: 1, fold: 'closed', runs: [{ t: 'Mục mã' }] }, b: text('ma trận'),
    t: { type: 'table', rows: [[[{ t: 'x' }], [{ t: 'mã' }]]] }, m: { type: 'code', lang: 'mermaid', runs: [{ t: 'A-->ma' }] } }, 'ma');
  assert.equal(p.count(), '1 trong 5 chỗ');
  assert.equal(p.q('.tf-count').getAttribute('role'), 'status');
  assert.ok(!p.shownIds().includes('b'));
  const q = p.q('.tf-q');
  p.press(q, 'Enter');
  p.press(q, 'Enter');
  assert.ok(p.shownIds().includes('b'));
  assert.equal(p.count(), '3 trong 5 chỗ');
  p.press(q, 'Enter', { shiftKey: true });
  p.press(q, 'Enter', { shiftKey: true });
  p.press(q, 'Enter', { shiftKey: true });
  assert.equal(p.count(), '5 trong 5 chỗ');
  await p.tick(20);
  assert.equal(p.all('.tf-has').length, 5);
  assert.equal(p.all('.tf-now').length, 1);
  p.press(q, 'Escape');
  assert.equal(p.all('.tf-has').length, 0);
});

test('nothing jumps while Vietnamese is composed in the box', async () => {
  const p = await open({ a: text('mã') });
  p.ctrlF();
  await p.tick(50);
  const q = p.q('.tf-q');
  q.fire('compositionstart');
  q.value = 'ma';
  q.fire('input', { isComposing: true });
  p.press(q, 'Enter', { isComposing: true });
  await p.tick(500);
  assert.equal(p.count(), '');
  q.value = 'mã';
  q.fire('compositionend');
  await p.tick(300);
  assert.equal(p.count(), '1 trong 1 chỗ');
});

test('a reader finds, and has nothing to replace with', async () => {
  const p = await found({ a: text('một hai một') }, 'một', VIEWER);
  assert.equal(p.count(), '1 trong 2 chỗ');
  assert.ok(p.q('.tf-swap').hidden);
  assert.ok(p.by('Tìm trong trang (Ctrl+F)'));
  await p.type(p.q('.tf-q'), 'ba');
  assert.equal(p.count(), 'Không tìm thấy');
});

async function replacing(blocks, query, to, me, opts = reply()) {
  const p = await found(blocks, query, me, opts);
  p.q('.tf-swap').click();
  await p.tick(20);
  p.q('.tf-to').value = to;
  return p;
}

test('the list shows each place with its surroundings and leaves out the unticked ones; one undo', async () => {
  const p = await replacing({ a: text('giá cũ và cũ'), b: text('ba cũ'), c: text('cu') }, 'cũ', 'mới');
  assert.equal(p.count(), '1 trong 3 chỗ');
  assert.deepEqual(p.all('.tf-hit').map((x) => x.textContent), ['giá cũ và cũ', 'giá cũ và cũ', 'ba cũ']);
  const box = p.q('.tf-list').querySelectorAll('input')[1];
  box.checked = false;
  box.fire('change');
  assert.equal(p.q('.tf-all').textContent, 'Thay tất cả (2)');
  p.q('.tf-all').focus();
  p.q('.tf-all').click();
  await p.tick(500);
  assert.ok(p.q('.tf').contains(p.doc.activeElement));
  assert.deepEqual(p.shown(), ['giá mới và cũ', 'ba mới', 'cu']);
  assert.match(p.q('.tf-said').textContent, /Đã thay 2 chỗ\./);
  assert.equal(p.count(), '1 trong 1 chỗ');
  assert.equal(p.q('.tf-list').querySelectorAll('input')[0].checked, false, 'a place left out stays left out');
  const ops = p.posted();
  assert.equal(ops.length, 2);
  assert.ok(ops.every((o) => o.base && o.undo === 1));
  p.by('Hoàn tác').click();
  await p.tick(500);
  assert.deepEqual(p.shown(), ['giá cũ và cũ', 'ba cũ', 'cu']);
  assert.ok(p.by('Hoàn tác').hidden);
});

test('replacing one place goes on to the next one', async () => {
  const p = await replacing({ a: text('cũ cũ'), b: text('cũ') }, 'cũ', 'cũ mới');
  const to = p.q('.tf-to');
  p.press(to, 'Enter');
  await p.tick(500);
  assert.deepEqual(p.shown(), ['cũ mới cũ', 'cũ']);
  assert.equal(p.count(), '2 trong 3 chỗ');
  p.press(to, 'Enter');
  await p.tick(500);
  assert.deepEqual(p.shown(), ['cũ mới cũ mới', 'cũ']);
});

test('the preview stands still when others type, and places they changed are counted', async () => {
  const p = await replacing({ a: text('cũ'), b: text('cũ'), c: text('xa') }, 'cũ', 'mới');
  p.batch([{ op: 'set', coll: 'blocks', id: 'c', data: { at: 'a2', ...text('xa xôi') } }]);
  await p.tick(300);
  assert.ok(p.q('.tf-old').hidden);
  p.batch([{ op: 'set', coll: 'blocks', id: 'b', data: { at: 'a1', ...text('khác') } }]);
  await p.tick(300);
  assert.ok(!p.q('.tf-old').hidden);
  assert.equal(p.all('.tf-item').length, 2);
  p.q('.tf-all').click();
  await p.tick(500);
  assert.deepEqual(p.shown(), ['mới', 'khác', 'xa xôi']);
  assert.match(p.q('.tf-said').textContent, /Đã thay 1 chỗ\. 1 chỗ đã đổi từ lúc xem trước/);
});

test('when the server refuses a part, the person is told how many', async () => {
  let n = 0;
  const fetch = async (url, init) => {
    if (!/ops$/.test(url) || !init?.body) return new Promise(() => {});
    return n++ ? { ok: true, status: 200, json: async () => ({ seq: 2, skipped: [] }) } : { ok: false, status: 409, json: async () => ({ error: 'không được', refused: ['b'] }) };
  };
  const p = await replacing({ a: text('cũ'), b: text('cũ cũ') }, 'cũ', 'mới', EDITOR, { fetch });
  p.q('.tf-all').click();
  await p.tick(1500);
  assert.deepEqual(p.shown(), ['mới', 'cũ cũ']);
  assert.match(p.q('.tf-said').textContent, /Đã thay 1 chỗ\. 2 chỗ không lưu được\./);
  p.by('Hoàn tác').click();
  await p.tick(500);
  assert.deepEqual(p.shown(), ['cũ', 'cũ cũ']);
});

test('a person who may only suggest leaves suggestions, tables are left out', async () => {
  const p = await replacing({ a: text('cũ rồi'), t: { type: 'table', rows: [[[{ t: 'cũ' }]]] } }, 'cũ', 'mới', { ...VIEWER, id: 5, name: 'Bình', canSuggest: true });
  assert.match(p.q('.tf-note').textContent, /1 chỗ nằm trong bảng/);
  p.q('.tf-all').click();
  await p.tick(500);
  const [op, ...rest] = p.posted();
  assert.equal(rest.length, 0);
  assert.deepEqual(op.fields.runs.map(({ t, k }) => [t, k]), [['cũ', '-'], ['mới', '+'], [' rồi', undefined]]);
});

const boxes = (p) => p.q('.tf-list').querySelectorAll('input');
const untick = (p, i) => { boxes(p)[i].checked = false; boxes(p)[i].fire('change'); };

test('walking through the list keeps the places that were left out', async () => {
  const p = await replacing({ a: text('cũ cũ cũ') }, 'cũ', 'mới');
  untick(p, 1);
  p.press(p.q('.tf-q'), 'Enter');
  await p.tick(50);
  p.by('Chỗ sau (Enter)').click();
  await p.tick(50);
  assert.equal(p.q('.tf-all').textContent, 'Thay tất cả (2)');
  p.q('.tf-all').click();
  await p.tick(500);
  assert.deepEqual(p.shown(), ['mới cũ mới']);
});

test('nothing is replaced from the list of an earlier query', async () => {
  const p = await replacing({ a: text('cũ mã Cũ') }, 'cũ', 'mới');
  p.q('.tf-q').value = 'mã';
  p.q('.tf-q').fire('input', {});
  p.q('.tf-all').click();
  await p.tick(500);
  assert.deepEqual([p.shown(), p.count()], [['cũ mã Cũ'], '1 trong 1 chỗ']);
  const early = await found({ a: text('ma mã') }, 'ma', EDITOR, reply());
  early.q('.tf-swap').click();
  early.q('.tf-to').value = 'x';
  early.press(early.q('.tf-to'), 'Enter');
  early.q('.tf-all').click();
  await early.tick(500);
  assert.deepEqual(early.shown(), ['ma mã']);
  early.q('.tf-all').click();
  await early.tick(500);
  assert.deepEqual(early.shown(), ['x mã']);
});

test('a change by someone else while typing a query does not keep the old list', async () => {
  const p = await replacing({ a: text('cũ mã'), b: text('b') }, 'cũ', 'mới');
  p.q('.tf-q').value = 'mã';
  p.q('.tf-q').fire('input', {});
  p.batch([{ op: 'set', coll: 'blocks', id: 'b', data: { at: 'a1', ...text('b2') } }]);
  await p.tick(600);
  assert.deepEqual(p.all('.tf-hit').map((x) => x.querySelector('mark').textContent), ['mã']);
  assert.ok(p.q('.tf-old').hidden);
});

test('undo ticks the same places as before and keeps the focus in the panel', async () => {
  const p = await replacing({ a: text('cũ và cũ và cũ') }, 'cũ', 'mới hơn');
  untick(p, 1);
  p.q('.tf-all').click();
  await p.tick(500);
  assert.deepEqual(p.shown(), ['mới hơn và cũ và mới hơn']);
  const undo = p.by('Hoàn tác');
  undo.focus();
  undo.click();
  await p.tick(500);
  assert.deepEqual([p.shown(), boxes(p).map((x) => x.checked)], [['cũ và cũ và cũ'], [true, false, true]]);
  assert.equal(p.doc.activeElement, p.q('.tf'));
});

test('undo says how many places stayed, and does not claim success when none came back', async () => {
  let seq = 0;
  const fetch = async (url, init) => (/ops$/.test(url) && init?.body ? { ok: true, status: 200, json: async () => ({ seq: seq += 100, skipped: [] }) } : new Promise(() => {}));
  const p = await replacing({ a: text('cũ'), b: text('cũ') }, 'cũ', 'mới', EDITOR, { fetch });
  const later = (seq, ...ts) => p.streams.at(-1).emit('batch', { seq, op_ids: [], moves: [], ops: ts.map((t, i) => ({ op: 'set', coll: 'blocks', id: 'ab'[i], data: { at: 'a' + i, ...text(t) } })) });
  p.q('.tf-all').click();
  await p.tick(500);
  later(150, 'khác', 'mới');
  await p.tick(300);
  p.by('Hoàn tác').click();
  await p.tick(500);
  assert.deepEqual(p.shown(), ['khác', 'cũ']);
  assert.equal(p.q('.tf-said').textContent.replace('Hoàn tác', ''), 'Đã hoàn tác. 1 chỗ không quay lại được vì đã bị người khác sửa.');
  p.q('.tf-all').click();
  await p.tick(500);
  later(350, 'khác', 'khác');
  await p.tick(300);
  p.by('Hoàn tác').click();
  await p.tick(500);
  assert.equal(p.q('.tf-said').textContent.replace('Hoàn tác', ''), '1 chỗ không quay lại được vì đã bị người khác sửa.');
});

test('when the server refuses only some of the patches of one block, the count and the undo follow what landed', async () => {
  let n = 0;
  const fetch = async (url, init) => {
    if (!/ops$/.test(url) || !init?.body) return new Promise(() => {});
    if (n++ === 1) return { ok: false, status: 409, json: async () => ({ error: 'không được', refused: ['a'] }) };
    return { ok: true, status: 200, json: async () => ({ seq: 50 + n, skipped: [] }) };
  };
  const p = await replacing({ a: text('cũ '.repeat(6000)) }, 'cũ', 'mỡ', EDITOR, { fetch });
  p.q('.tf-all').click();
  await p.tick(5000);
  const saved = p.shown()[0].match(/mỡ/g).length;
  assert.ok(saved > 0 && saved < 6000);
  assert.equal(p.shown()[0], 'mỡ '.repeat(saved) + 'cũ '.repeat(6000 - saved));
  assert.ok(p.q('.tf-said').textContent.startsWith(`Đã thay ${saved} chỗ. ${6000 - saved} chỗ không lưu được.`), p.q('.tf-said').textContent);
  p.by('Hoàn tác').click();
  await p.tick(5000);
  assert.equal(p.shown()[0], 'cũ '.repeat(6000));
});
