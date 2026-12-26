import { test } from 'node:test';
import assert from 'node:assert/strict';
import { docPage, EDITOR } from './testdata/docpage.mjs';
import { DocServer } from './docserver.mjs';

const READER = { ...EDITOR, canEdit: false };
const PUBLIC = { id: 0, name: '', canEdit: false, client: 'r1' };
const PEOPLE = [{ id: 1, name: 'An', token: '@an' }, { id: 2, name: 'Trần Bình', token: '@binh' }];
const json = (v) => JSON.parse(JSON.stringify(v));
const eq = (a, b, ...m) => assert.deepEqual(json(a), b, ...m);
const iso = (days) => { const d = new Date(1000); d.setDate(d.getDate() + days); return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`; };

async function open(blocks, me = EDITOR, people = PEOPLE, o = {}) {
  const now = docPage(), at = Object.fromEntries(Object.entries(blocks).map(([id, b], i) => [id, { at: 'a' + i, ...b }]));
  const server = new DocServer({ D: now.window.DocEdit, L: now.window.Live }, at);
  const take = (ops, by = 'c1') => {
    const { reply, batch } = server.apply(by, ops);
    if (batch) p.streams.at(-1).emit('batch', batch);
    return reply;
  };
  const p = docPage({ missing: ['doc-shared@1.js'], ...o, fetch: async (url, init) => ({ ok: true, status: 200, json: async () => (url.endsWith('/ops') ? take(JSON.parse(init.body).ops) : { origin: 'https://app.example.test', max: 20, shared: o.shared || {} }) }) });
  p.run('design-comments@1.js');
  const parent = {};
  p.window.parent = parent;
  p.say = (data) => p.emit('message', { source: parent, data });
  p.hello(blocks, me, { merge: true });
  if (people) p.say({ k: 'people', list: people });
  await p.tick(50);
  p.take = (ops) => take(ops, 'c2');
  p.saved = () => server.state.blocks;
  p.chip = (id) => p.block(id).querySelector('.dc-task');
  p.dialog = () => p.root.querySelector('.dc-tkdlg');
  p.sent = () => p.posted().filter((x) => x.coll === 'blocks').map(({ op, id, fields, data }) => ({ op, id, ...(fields ? { fields } : {}), ...(data ? { data } : {}) }));
  return p;
}
const check = (extra = {}, t = 'Gọi') => ({ type: 'check', runs: [{ t }], ...extra });

test('a retype keeps the person and the day; a new line gets none; joining keeps those of the first', () => {
  const p = docPage(), D = p.window.DocEdit, keys = { keyBetween: p.window.SheetEngine.keyBetween, rekey: p.window.SheetEngine.rekey };
  const a = { id: 'a', at: 'a0', ...check({ who: 7, due: '2026-12-31' }) }, b = { id: 'b', at: 'a1', ...check({ who: 8, due: '2026-12-30' }, 'Viết') };
  const go = (blocks, ops) => json(p.window.Live.applyOps({ blocks: Object.fromEntries(blocks.map(({ id, ...d }) => [id, d])) }, ops, D.mergeField).state.blocks);
  let st = go([a], [D.retype(a, 'paragraph')]);
  eq(st.a, { at: 'a0', type: 'paragraph', runs: [{ t: 'Gọi' }], who: 7, due: '2026-12-31' });
  st = go([{ id: 'a', ...st.a }], [D.retype({ id: 'a', ...st.a }, 'check')]);
  eq([st.a.type, st.a.who, st.a.due], ['check', 7, '2026-12-31']);
  const ops = D.split([a, b], 'a', 1, 'n', keys).ops;
  eq(ops.at(-1).data.who ?? null, null);
  eq(Object.keys(ops.at(-1).data).sort(), ['at', 'type']);
  eq(D.merge([a, { ...b, type: 'paragraph' }], 'b').ops[0].to, 'a');
});

test('a chip shows the person and the day after the text, and says overdue in words', async () => {
  const p = await open({ a: check({ who: 2, due: iso(-1) }), b: check({ who: 1, due: iso(0), checked: 1 }), c: check({ due: iso(1) }), d: check(), e: { type: 'paragraph', who: 2, due: iso(-1) } });
  assert.match(p.chip('a').textContent, /TB.*Trần Bình.*Quá hạn/);
  assert.match(p.chip('a').getAttribute('aria-label'), /Trần Bình.*Quá hạn/i);
  assert.ok(p.chip('a').classList.contains('dc-late'));
  assert.doesNotMatch(p.chip('b').textContent, /Quá hạn/, 'a ticked line is not overdue');
  assert.match(p.chip('b').textContent, /Hôm nay/);
  assert.match(p.chip('c').textContent, /Ngày mai/);
  assert.equal(p.chip('c').querySelector('.dc-tkwho'), null);
  assert.ok(p.chip('d').classList.contains('dc-tkadd'), 'an empty line offers the button');
  assert.match(p.chip('d').getAttribute('aria-label'), /Giao việc/);
  assert.equal(p.chip('e'), null, 'another type only carries the fields');
  const body = p.block('a').querySelector('.dc-body').children;
  assert.ok(body.indexOf(p.chip('a')) > body.indexOf(p.block('a').querySelector('.dc-text')));
  eq(p.window.DocEdit.domToRuns(p.block('a').querySelector('.dc-text')), [{ t: 'Gọi' }], 'the chip is not text');
});

test('readers see the chip without a button; a person who lost the page is not named; the public sees the day', async () => {
  let p = await open({ a: check({ who: 2, due: '2026-12-31' }), b: check({ who: 99 }), c: check() }, READER);
  assert.equal(p.chip('a').nodeName, 'SPAN');
  assert.match(p.chip('a').textContent, /Trần Bình.*31\/12/);
  assert.match(p.chip('b').textContent, /không còn xem được/);
  assert.doesNotMatch(p.chip('b').textContent, /99/);
  assert.equal(p.chip('c'), null);
  p = await open({ a: check({ due: '2026-12-31' }) }, PUBLIC, null);
  assert.match(p.chip('a').textContent, /31\/12/);
  assert.equal(p.chip('a').querySelector('.dc-tkwho'), null);
});

test('the names arrive after the page, also on the line being edited', async () => {
  const p = await open({ a: check({ who: 2 }) }, EDITOR, null);
  assert.doesNotMatch(p.chip('a').textContent, /không còn/, 'not known yet is not lost');
  p.block('a').querySelector('.dc-text').focus();
  p.say({ k: 'people', list: PEOPLE });
  await p.tick(5);
  assert.match(p.chip('a').textContent, /Trần Bình/);
  p.take([{ op: 'patch', coll: 'blocks', id: 'a', fields: { who: 1, due: '2026-12-31' } }]);
  await p.tick(5);
  assert.match(p.chip('a').textContent, /An.*31\/12/, 'a change by someone else shows while typing');
});

test('the dialog gives, moves and takes a task away as one change that undo brings back', async () => {
  const p = await open({ a: check() });
  p.chip('a').click();
  const field = (cls) => p.dialog().querySelector(cls);
  assert.equal(p.dialog().getAttribute('role'), 'dialog');
  eq(field('.dc-tkperson').children.map((o) => o.textContent), ['Không giao cho ai', 'An', 'Trần Bình']);
  field('.dc-tkperson').value = '2';
  field('.dc-tkdate').value = '2026-12-31';
  field('.dc-primary').click();
  await p.tick(400);
  eq(p.sent().at(-1), { op: 'patch', id: 'a', fields: { who: 2, due: '2026-12-31' } });
  assert.equal(p.dialog(), null);
  assert.match(p.chip('a').textContent, /Trần Bình/);
  const n = p.sent().length;
  p.chip('a').click();
  assert.equal(field('.dc-tkperson').value, '2');
  field('.dc-primary').click();
  await p.tick(400);
  assert.equal(p.sent().length, n, 'nothing changed, nothing sent');
  p.chip('a').click();
  field('.dc-tkclear').click();
  await p.tick(400);
  eq(p.sent().at(-1).fields, { who: null, due: null });
  assert.ok(p.chip('a').classList.contains('dc-tkadd'));
  p.block('a').querySelector('.dc-text').focus();
  p.block('a').querySelector('.dc-text').fire('keydown', { key: 'z', ctrlKey: true });
  await p.tick(400);
  eq(p.sent().at(-1).fields, { who: 2, due: '2026-12-31' });
  p.chip('a').click();
  p.dialog().fire('keydown', { key: 'Escape' });
  assert.equal(p.dialog(), null);
});

test('a line whose person lost the page keeps them until someone chooses', async () => {
  const p = await open({ a: check({ who: 99 }) });
  p.chip('a').click();
  const sel = p.dialog().querySelector('.dc-tkperson');
  assert.equal(sel.value, '99');
  assert.match(sel.children.at(-1).textContent, /không còn xem được/);
  p.dialog().querySelector('.dc-tkdate').value = '2026-12-31';
  p.dialog().querySelector('.dc-primary').click();
  await p.tick(400);
  eq(p.sent().at(-1).fields, { due: '2026-12-31' });
});

test('typing @ in a check line offers giving the task beside writing the name', async () => {
  const p = await open({ a: check({}, 'Gọi @b'), b: { type: 'paragraph', runs: [{ t: '@b' }] } });
  const tx = p.block('a').querySelector('.dc-text');
  tx.focus();
  const T = p.window.DocTask;
  eq(T.choices('Gọi @b', 6, PEOPLE).items.map((x) => x.title), ['Giao việc cho Trần Bình', 'Chỉ ghi tên Trần Bình']);
  assert.equal(T.choices('Gọi a@b', 7, PEOPLE), null, 'an e-mail address');
  assert.equal(T.choices('Gọi @zz', 7, PEOPLE), null);
  eq(T.choose([{ t: 'Gọi @b nhé' }], { start: 4, end: 6 }, { who: 2, name: 'Trần Bình', give: true }), { fields: { runs: [{ t: 'Gọi  nhé' }], who: 2 }, caret: 4 });
  eq(T.choose([{ t: 'Gọi @b' }], { start: 4, end: 6 }, { who: 2, name: 'Trần Bình' }), { fields: { runs: [{ t: 'Gọi @Trần Bình ' }] }, caret: 15 });
});

test('a whole line cut and pasted on this page keeps its person; on another page one who cannot open it is dropped', async () => {
  const p = await open({ a: check({ who: 2, due: '2026-12-31', checked: 1 }) }), T = p.window.DocTask;
  const clip = T.copied({ id: 'a', ...check({ who: 2, due: '2026-12-31', checked: 1 }) }, { start: 0, end: 3 });
  assert.ok(clip);
  assert.equal(T.copied({ id: 'a', ...check({ who: 2 }) }, { start: 0, end: 2 }), null, 'part of the words');
  assert.equal(T.copied({ id: 'a', ...check() }, { start: 0, end: 3 }), null, 'no task on it');
  const empty = { id: 'b', type: 'paragraph', runs: [] };
  eq(T.pasted(clip, 'Gọi', empty, PEOPLE), { fields: { type: 'check', runs: [{ t: 'Gọi' }], checked: 1, who: 2, due: '2026-12-31' }, lost: false });
  eq(T.pasted(clip, 'Gọi', empty, [PEOPLE[0]]), { fields: { type: 'check', runs: [{ t: 'Gọi' }], checked: 1, due: '2026-12-31' }, lost: true });
  assert.equal(T.pasted(clip, 'Gọi', { id: 'b', ...check() }, PEOPLE), null, 'a line with words takes only the words');
  for (const bad of ['', '{', '{"t":"Gọi","who":"an@example.com"}', '{"t":"Gọi","who":-1,"due":"mai"}', '{"t":"Khác","who":2}', '[]']) assert.equal(T.pasted(bad, 'Gọi', empty, PEOPLE), null, bad);
});

test('an edit of a deleted task keeps the person on the line that saves it', async () => {
  const p = await open({ a: check({ who: 2, due: '2026-12-31' }), b: check() });
  const tx = p.block('a').querySelector('.dc-text');
  tx.focus();
  tx.textContent = 'Gọi lại';
  tx.fire('input');
  p.take([{ op: 'delete', coll: 'blocks', id: 'a' }]);
  await p.tick(500);
  const back = Object.values(p.saved()).find((b) => b.runs[0].t.trim() === 'lại');
  eq([back?.type, back?.who, back?.due], ['check', 2, '2026-12-31']);
});

test('a conflict between a draft and the page names people, not numbers', async () => {
  const p = await open({ a: check() });
  p.run('doc-draft@1.js');
  const { styleText } = p.window.DocDraft;
  assert.equal(styleText({ who: '2', due: '2026-12-31' }, () => 'Trần Bình'), 'Người làm: Trần Bình · Hạn: 2026-12-31');
  assert.equal(styleText({ who: '', due: '' }, () => ''), 'Người làm: không có · Hạn: không có');
});

function caret(p, id, offset) {
  const tx = p.block(id).querySelector('.dc-text'), at = { startContainer: tx, startOffset: offset, endContainer: tx, endOffset: offset };
  p.context.getSelection = () => ({ rangeCount: 1, getRangeAt: () => at, toString: () => '', focusNode: tx, focusOffset: offset, removeAllRanges() {}, addRange() {}, setBaseAndExtent() {} });
  p.doc.createRange = () => ({ selectNodeContents() {}, setStart() {}, setEnd(_, o) { this.end = o; }, toString() { return 'x'.repeat(this.end); } });
  return tx;
}
function write(p, id, text, event = 'input') {
  const tx = p.block(id).querySelector('.dc-text');
  tx.textContent = text;
  caret(p, id, text.length);
  tx.fire(event);
  return tx;
}

test('a task inside a shared block keeps its chip through every repaint, and gets its name', async () => {
  const page = '0a1b2c3d-0000-4000-8000-00000000000a';
  const shared = { [page + '#t']: { state: 'ok', title: 'Nguồn', url: 'https://app.example.test/a/' + page, blocks: [{ id: 't', ...check({ who: 2, due: '2026-12-31' }) }] } };
  const p = await open({ e: { type: 'embed', page, block: 't' } }, EDITOR, null, { missing: [], shared });
  const chip = () => p.block('e').querySelector('.dc-task')?.textContent;
  await p.tick(1000);
  assert.match(chip() || '', /31\/12/);
  p.say({ k: 'people', list: PEOPLE });
  await p.tick(1000);
  assert.match(chip() || '', /Trần Bình.*31\/12/);
  p.hello({ e: { type: 'embed', page, block: 't' } }, EDITOR, { merge: true });
  await p.tick(1000);
  assert.match(chip() || '', /Trần Bình.*31\/12/);
});

test('Enter on an old list never gives the task to someone who no longer fits', async () => {
  const p = await open({ a: check() }, EDITOR, PEOPLE, { missing: [] });
  await p.tick(300);
  p.block('a').querySelector('.dc-text').focus();
  write(p, 'a', 'Gọi @');
  await p.tick(200);
  const tx = write(p, 'a', 'Gọi @bi');
  tx.fire('keydown', { key: 'Enter' });
  await p.tick(1000);
  assert.equal(p.saved().a.who, undefined);
  assert.equal(p.block('a').querySelector('.dc-text').textContent, 'Gọi @bi');
  tx.fire('keydown', { key: 'Enter' });
  await p.tick(1000);
  assert.equal(p.saved().a.who, 2);
});

test('a name written with an input method opens the list, and its own Enter does not pick', async () => {
  const p = await open({ a: check() }, EDITOR, PEOPLE, { missing: [] });
  await p.tick(300);
  const tx = p.block('a').querySelector('.dc-text');
  tx.focus();
  tx.fire('compositionstart');
  write(p, 'a', 'Gọi @bì', 'compositionend');
  await p.tick(200);
  tx.fire('keydown', { key: 'Enter', isComposing: true });
  await p.tick(500);
  assert.equal(p.saved().a.who, undefined);
  tx.fire('keydown', { key: 'Enter' });
  await p.tick(1000);
  assert.equal(p.saved().a.who, 2);
});

test('Enter before the first word of a task leaves the person with the words', async () => {
  const p = await open({ a: check({ who: 2, due: '2026-12-31' }) });
  caret(p, 'a', 0).focus();
  p.block('a').querySelector('.dc-text').fire('keydown', { key: 'Enter' });
  await p.tick(1000);
  const saved = Object.values(p.saved()).sort((x, y) => (x.at < y.at ? -1 : 1));
  eq(saved.map((b) => [b.type, b.runs?.[0]?.t ?? '', b.who ?? 0]), [['check', '', 0], ['check', 'Gọi', 2]]);
});

test('a task pasted into a page without tasks keeps its day; its words arrive even when the script does not', async () => {
  const raw = encodeURIComponent(JSON.stringify({ t: 'Gọi', who: 2, due: '2026-12-31' }));
  const clipboardData = { getData: (type) => (type === 'text/html' ? `<meta charset="utf-8"><span data-doc-task="${raw}">Gọi</span>` : 'Gọi') };
  for (const missing of [['doc-shared@1.js'], ['doc-shared@1.js', 'doc-task@1.js']]) {
    const typed = [], p = await open({ a: { type: 'paragraph' } }, EDITOR, [PEOPLE[0]], { missing, execCommand: (_, __, text) => typed.push(text) });
    assert.equal(p.window.DocTask, undefined);
    p.block('a').querySelector('.dc-text').fire('paste', { clipboardData });
    await p.tick(1000);
    const { type, who, due } = p.saved().a;
    if (missing.length === 1) eq([type, who ?? null, due, typed], ['check', null, '2026-12-31', []]);
    else eq([type, typed], ['paragraph', ['Gọi']]);
  }
});

const lines = (p) => Object.values(p.saved()).sort((x, y) => (x.at < y.at ? -1 : 1)).map((b) => [b.type, b.runs?.[0]?.t ?? '', b.who ?? 0, b.due ?? '']);
const TASK = check({ who: 2, due: '2026-12-31' });
async function key(p, id, offset, k) {
  caret(p, id, offset).focus();
  p.block(id).querySelector('.dc-text').fire('keydown', { key: k });
  await p.tick(1000);
}

test('Enter and Backspace before the first word of a task leave it as it was', async () => {
  const p = await open({ a: TASK });
  await key(p, 'a', 0, 'Enter');
  assert.equal(lines(p).length, 2);
  await key(p, 'a', 0, 'Backspace');
  eq(lines(p), [['check', 'Gọi', 2, '2026-12-31']]);
});

test('Delete on an empty line above a task removes the empty line only', async () => {
  const p = await open({ e: { type: 'check' }, a: TASK });
  await key(p, 'e', 0, 'Delete');
  eq(lines(p), [['check', 'Gọi', 2, '2026-12-31']]);
  const q = await open({ e: { type: 'paragraph' }, a: check() });
  await key(q, 'e', 0, 'Delete');
  assert.equal(lines(q).length, 2, 'as before when no task follows');
});

test('a task turned into a paragraph under an empty check line comes back as a task', async () => {
  const p = await open({ e: { type: 'check' }, a: { ...TASK, type: 'paragraph' } });
  await key(p, 'a', 0, 'Backspace');
  eq(lines(p), [['check', 'Gọi', 2, '2026-12-31']]);
});

test('joining a task into a line with words says that its person and day went away', async () => {
  const p = await open({ e: check({}, 'Viết'), a: { ...TASK, type: 'paragraph' } });
  await key(p, 'a', 0, 'Backspace');
  assert.equal(lines(p).length, 1);
  assert.match(p.root.querySelector('.dc-toast').textContent, /người làm và hạn/);
  assert.equal(p.root.querySelector('.dc-toast').hidden, false);
});
