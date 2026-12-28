import { test } from 'node:test';
import assert from 'node:assert/strict';
import { docPage, EDITOR } from './testdata/docpage.mjs';
import { DocServer } from './docserver.mjs';

const PAGE = '0a1b2c3d-0000-4000-8000-00000000000a', URL_OF = 'https://app.example.test/a/' + PAGE;
const READER = { ...EDITOR, canEdit: false }, PUBLIC = { id: 0, name: '', canEdit: false, client: 'r1' };
const PEOPLE = [{ id: 1, name: 'An', token: '@an' }, { id: 2, name: 'Trần Bình', token: '@binh' }];
const json = (v) => JSON.parse(JSON.stringify(v));
const eq = (a, b, ...m) => assert.deepEqual(json(a), b, ...m);
const quote = (extra = {}, t = 'Dùng SQLite') => ({ type: 'quote', tone: 'decision', ...(t ? { runs: [{ t }] } : {}), ...extra });
const FULL = { who: 2, due: '2026-12-28', status: 'replaced', newer: '#b' };
const FIELDS = ['type', 'tone', 'who', 'due', 'status', 'newer'];
const held = (b) => Object.fromEntries(FIELDS.filter((k) => b?.[k] !== undefined).map((k) => [k, b[k]]));

async function open(blocks, me = EDITOR, people = PEOPLE, o = {}) {
  const now = docPage(), at = Object.fromEntries(Object.entries(blocks).map(([id, b], i) => [id, { at: 'a' + i, ...b }]));
  const server = new DocServer({ D: now.window.DocEdit, L: now.window.Live }, at);
  const take = (ops, by = 'c1') => {
    const { reply, batch } = server.apply(by, ops);
    if (batch) p.streams.at(-1).emit('batch', batch);
    return reply;
  };
  const p = docPage({ missing: ['doc-shared@1.js'], ...o, fetch: async (url, init) => ({ ok: true, status: 200, json: async () => (url.endsWith('/ops') ? take(JSON.parse(init.body).ops) : { origin: 'https://app.example.test', max: 20, shared: o.shared || {} }) }) });
  Object.assign(p.window, o.window);
  p.run('design-comments@1.js');
  p.asked = [];
  const downs = [], listen = p.doc.addEventListener;
  p.doc.addEventListener = (type, fn, ...rest) => { if (type === 'pointerdown') downs.push(fn); listen?.call(p.doc, type, fn, ...rest); };
  p.down = (target) => { for (const f of downs) f({ target }); };
  const parent = { postMessage: (m) => { if (m.k === 'decision-find') p.asked.push(json(m)); } };
  p.window.parent = parent;
  p.say = (data) => p.emit('message', { source: parent, data });
  p.answer = (items) => { for (const m of p.asked.splice(0)) p.say({ k: 'decision-find', n: m.n, items }); };
  p.hello(blocks, me, { merge: true });
  if (people) p.say({ k: 'people', list: people });
  await p.tick(200);
  p.take = (ops) => take(ops, 'c2');
  p.saved = () => server.state.blocks;
  p.facts = (id) => p.block(id).querySelector('.dc-dec');
  p.dialog = () => p.root.querySelector('.dc-tkdlg');
  p.sent = () => p.posted().filter((x) => x.coll === 'blocks');
  p.order = () => Object.values(p.saved()).sort((x, y) => (x.at < y.at ? -1 : 1));
  return p;
}
function caret(p, id, start, end = start) {
  const tx = p.block(id).querySelector('.dc-text'), at = { startContainer: tx, startOffset: start, endContainer: tx, endOffset: end };
  p.context.getSelection = () => ({ rangeCount: 1, getRangeAt: () => at, toString: () => '', focusNode: tx, focusOffset: end, removeAllRanges() {}, addRange() {}, setBaseAndExtent() {} });
  p.doc.createRange = () => ({ selectNodeContents() {}, setStart() {}, setEnd(_, o) { this.end = o; }, toString() { return 'x'.repeat(this.end); } });
  return tx;
}
async function key(p, id, offset, init) {
  const tx = caret(p, id, offset);
  tx.focus();
  tx.fire('keydown', init);
  await p.tick(1000);
}
const undo = (p, id) => key(p, id, 0, { key: 'z', ctrlKey: true });

test('a decision shows its status, day and person, to an editor as a button', async () => {
  const p = await open({ a: quote({ who: 2, due: '2026-12-28', status: 'proposed' }), b: quote(), c: { type: 'quote', tone: 'note', runs: [{ t: 'x' }], who: 2, status: 'decided' } });
  assert.match(p.block('a').querySelector('.dc-tone').textContent, /Quyết định/);
  assert.match(p.facts('a').textContent, /Đang đề xuất.*28\/12\/2026.*Trần Bình/);
  assert.match(p.facts('b').textContent, /Đã quyết định/, 'without a status it is decided');
  assert.equal(p.facts('c'), null, 'another callout only carries the fields');
  const chip = p.facts('a').querySelector('button');
  assert.match(chip.getAttribute('aria-label'), /Đang đề xuất.*Trần Bình/);
  assert.equal(chip.getAttribute('aria-haspopup'), 'dialog');
  eq(p.window.DocEdit.domToRuns(p.block('a').querySelector('.dc-text')), [{ t: 'Dùng SQLite' }], 'the facts are not text');
});

test('readers get no button, a lost person is not named, the public sees no person', async () => {
  let p = await open({ a: quote({ who: 2, due: '2026-12-28' }), b: quote({ who: 99 }) }, READER);
  assert.equal(p.facts('a').querySelector('button'), null);
  assert.match(p.facts('a').textContent, /28\/12\/2026.*Trần Bình/);
  assert.match(p.facts('b').textContent, /không còn/);
  assert.doesNotMatch(p.facts('b').textContent, /99/);
  p = await open({ a: quote({ due: '2026-12-28', status: 'replaced' }) }, PUBLIC, null);
  assert.match(p.facts('a').textContent, /Đã thay thế.*28\/12\/2026/);
  assert.equal(p.facts('a').querySelector('.dc-decwho'), null);
  p = await open({ a: quote({ who: 2 }) }, READER, null);
  assert.equal(p.facts('a').querySelector('.dc-decwho'), null, 'nothing about the person before the names are known, as in an exported file');
});

test('the dialog saves only what changed, as one change that undo brings back', async () => {
  const p = await open({ a: quote({ who: 2 }) });
  const field = (cls) => p.dialog().querySelector(cls), open2 = () => p.facts('a').querySelector('button').click();
  open2();
  assert.equal(p.dialog().getAttribute('role'), 'dialog');
  assert.equal(field('.dc-decwhosel').value, '2');
  assert.equal(field('.dc-decstatus').value, 'decided');
  field('.dc-decstatus').value = 'proposed';
  field('.dc-tkdate').value = '2026-12-28';
  field('.dc-primary').click();
  await p.tick(400);
  eq(p.sent().at(-1).fields, { due: '2026-12-28', status: 'proposed' });
  assert.equal(p.dialog(), null);
  const n = p.sent().length;
  open2();
  field('.dc-primary').click();
  await p.tick(400);
  assert.equal(p.sent().length, n, 'nothing changed, nothing sent');
  await undo(p, 'a');
  eq(held(p.saved().a), { type: 'quote', tone: 'decision', who: 2 });
  open2();
  p.dialog().fire('keydown', { key: 'Escape' });
  assert.equal(p.dialog(), null);
});

test('typing, moving and splitting keep the fields on the words', async () => {
  const p = await open({ z: { type: 'paragraph', runs: [{ t: 'z' }] }, a: quote(FULL), b: quote({}, 'Mới') });
  const tx = caret(p, 'a', 11);
  tx.focus();
  tx.textContent = 'Dùng SQLite nhé';
  tx.fire('input');
  await p.tick(500);
  eq(held(p.saved().a), { type: 'quote', tone: 'decision', ...FULL });
  await key(p, 'a', 0, { key: 'ArrowUp', altKey: true, shiftKey: true });
  assert.equal(p.order()[0].runs[0].t, 'Dùng SQLite nhé');
  eq(held(p.saved().a), { type: 'quote', tone: 'decision', ...FULL });
  await key(p, 'a', 5, { key: 'Enter' });
  eq(p.order().slice(0, 2).map((b) => [b.runs[0].t, held(b)]), [['Dùng ', { type: 'quote', tone: 'decision', ...FULL }], ['SQLite nhé', { type: 'paragraph' }]]);
});

test('Enter before the first word puts an empty line above; Backspace takes it away again', async () => {
  const p = await open({ a: quote(FULL), b: quote({}, 'Mới') });
  await key(p, 'a', 0, { key: 'Enter' });
  eq(p.order().map((b) => [b.type, b.runs?.[0]?.t ?? '', b.who ?? 0]), [['paragraph', '', 0], ['quote', 'Dùng SQLite', 2], ['quote', 'Mới', 0]]);
  await key(p, 'a', 0, { key: 'Backspace' });
  assert.equal(p.order().length, 2);
  eq(held(p.saved().a), { type: 'quote', tone: 'decision', ...FULL });
});

test('joining a line into a decision keeps it; turning it into a line says so, clears it, and undo brings all back', async () => {
  const p = await open({ a: quote(FULL), c: { type: 'paragraph', runs: [{ t: ' thật' }] }, b: quote({}, 'Mới') });
  await key(p, 'c', 0, { key: 'Backspace' });
  eq([p.saved().a.runs[0].t, held(p.saved().a)], ['Dùng SQLite thật', { type: 'quote', tone: 'decision', ...FULL }]);
  await key(p, 'a', 0, { key: 'Backspace' });
  eq(held(p.saved().a), { type: 'paragraph' });
  assert.match(p.root.querySelector('.dc-toast').textContent, /không còn là quyết định/i);
  await undo(p, 'a');
  eq(held(p.saved().a), { type: 'quote', tone: 'decision', ...FULL });
});

test('a task never becomes a decision of its assignee, nor a decision a task', () => {
  const { window } = docPage(), D = window.DocEdit, L = window.Live;
  const go = (b, op) => json(L.applyOps({ blocks: { a: b } }, [op], D.mergeField).state.blocks.a);
  const task = { at: 'a0', type: 'check', who: 2, due: '2026-12-28', runs: [{ t: 'x' }] };
  eq(held(go(task, D.retype({ id: 'a', ...task }, 'quote', { tone: 'decision' }))), { type: 'quote', tone: 'decision' });
  const dec = { at: 'a0', ...quote(FULL) };
  eq(held(go(dec, D.retype({ id: 'a', ...dec }, 'check'))), { type: 'check' });
  eq(held(go(dec, D.retype({ id: 'a', ...dec }, 'quote', { tone: 'note' }))), { type: 'quote', tone: 'note' });
  eq(held(go(dec, D.retype({ id: 'a', ...dec }, 'quote', { tone: 'decision' }))), { type: 'quote', tone: 'decision', ...FULL });
  eq(held(go(task, D.retype({ id: 'a', ...task }, 'paragraph'))), { type: 'paragraph', who: 2, due: '2026-12-28' });
});

test('what an old tab writes leaves the fields where they were', async () => {
  const p = await open({ a: quote(FULL), b: quote({}, 'Mới') });
  p.take([{ op: 'patch', coll: 'blocks', id: 'a', fields: { runs: [{ t: 'Dùng SQLite 3' }] }, base: { runs: [{ t: 'Dùng SQLite' }] } }]);
  p.take([{ op: 'patch', coll: 'blocks', id: 'a', fields: { at: 'a5' } }]);
  p.take([{ op: 'split', coll: 'blocks', id: 'a', to: 'n', data: { type: 'paragraph', at: 'a6' }, offset: 5, base: { runs: [{ t: 'Dùng SQLite 3' }] } }]);
  eq(held(p.saved().a), { type: 'quote', tone: 'decision', ...FULL });
  p.take([{ op: 'patch', coll: 'blocks', id: 'a', fields: { type: 'paragraph', tone: null } }]);
  await p.tick(20);
  assert.equal(p.facts('a'), null);
  p.take([{ op: 'patch', coll: 'blocks', id: 'a', fields: { type: 'quote', tone: 'decision' } }]);
  await p.tick(20);
  eq(held(p.saved().a), { type: 'quote', tone: 'decision', ...FULL }, 'an undo in the old tab has them all');
  assert.match(p.facts('a').textContent, /Đã thay thế/);
});

test('an edit of a deleted decision is saved as a decision', async () => {
  const p = await open({ a: quote(FULL), b: quote({}, 'Mới') });
  const tx = p.block('a').querySelector('.dc-text');
  tx.focus();
  tx.textContent = 'Dùng SQLite mãi';
  tx.fire('input');
  p.take([{ op: 'delete', coll: 'blocks', id: 'a' }]);
  await p.tick(500);
  eq(held(Object.values(p.saved()).find((b) => b.runs[0].t.trim() === 'mãi')), { type: 'quote', tone: 'decision', ...FULL });
});

test('copied and pasted whole, it keeps what still makes sense on that page', async () => {
  const p = await open({ a: quote(FULL), b: quote({}, 'Mới') }), C = p.window.DocDecision, empty = { id: 'e', type: 'paragraph', runs: [] };
  const clip = C.copied({ id: 'a', ...quote(FULL) }, { start: 0, end: 11 });
  assert.ok(clip);
  assert.equal(C.copied({ id: 'a', ...quote(FULL) }, { start: 0, end: 4 }), null, 'part of the words');
  assert.equal(C.copied({ id: 'a', ...quote(FULL), tone: 'note' }, { start: 0, end: 11 }), null);
  eq(C.pasted(clip, 'Dùng SQLite', empty, PEOPLE, true), { fields: { type: 'quote', tone: 'decision', runs: [{ t: 'Dùng SQLite' }], ...FULL }, lost: false });
  eq(C.pasted(clip, 'Dùng SQLite', empty, [PEOPLE[0]], false), { fields: { type: 'quote', tone: 'decision', runs: [{ t: 'Dùng SQLite' }], due: '2026-12-28', status: 'replaced' }, lost: true });
  const far = C.copied({ id: 'a', ...quote({ newer: PAGE + '#x' }) }, { start: 0, end: 11 });
  eq(C.pasted(far, 'Dùng SQLite', empty, PEOPLE, false).fields.newer, PAGE + '#x');
  assert.equal(C.pasted(clip, 'Dùng SQLite', { id: 'e', type: 'paragraph', runs: [{ t: 'x' }] }, PEOPLE, true), null, 'a line with words takes only the words');
  for (const bad of ['', '{', '[]', '{"t":"khác"}', 'null']) assert.equal(C.pasted(bad, 'Dùng SQLite', empty, PEOPLE), null, bad);
  eq(C.pasted('{"t":"Dùng SQLite","who":"an@example.com","status":"x","newer":"https://example.test","due":"mai"}', 'Dùng SQLite', empty, PEOPLE).fields, { type: 'quote', tone: 'decision', runs: [{ t: 'Dùng SQLite' }] });
});

test('cut takes the fields along with the words, and the clipboard holds them', async () => {
  const p = await open({ a: quote(FULL), b: quote({}, 'Mới') }), data = {};
  const tx = caret(p, 'a', 0, 11);
  tx.focus();
  tx.fire('cut', { clipboardData: { setData: (k, v) => { data[k] = v; } } });
  await p.tick(500);
  eq(held(p.saved().a), { type: 'quote', tone: 'decision' });
  assert.equal(data['text/plain'], 'Dùng SQLite');
});

test('a decision that replaced another on this page is a button that goes there; a loop or a missing one is nothing', async () => {
  const p = await open({ a: quote(FULL), b: quote({ status: 'replaced', newer: '#a' }, 'Mới'), c: quote({ status: 'replaced', newer: '#c' }), d: quote({ status: 'replaced', newer: '#zz' }), e: quote({ newer: '#b' }) });
  const go = p.facts('a').querySelector('.dc-declink');
  assert.match(go.textContent, /Mới/);
  go.click();
  assert.equal(p.block('b').scrolled, 1);
  for (const id of ['c', 'd', 'e']) assert.equal(p.facts(id).querySelector('.dc-declink'), null, id);
});

test('one on another page appears only when the app knows it for this reader', async () => {
  const far = { a: quote({ status: 'replaced', newer: PAGE + '#x' }) };
  const p = await open(far, READER);
  eq(p.asked.map(({ k, links }) => ({ k, links })), [{ k: 'decision-find', links: [{ page: PAGE, block: 'x' }] }]);
  assert.equal(p.facts('a').querySelector('.dc-declink'), null);
  assert.doesNotMatch(p.facts('a').textContent, /không|chưa/i, 'nothing is said about one that cannot be opened');
  p.answer([{ page_id: PAGE, page_title: 'Trang khác', block_id: 'x', text: 'Dùng hai máy', url: URL_OF + '#block=x' }]);
  await p.tick(20);
  const a = p.facts('a').querySelector('.dc-declink');
  assert.match(a.textContent, /Dùng hai máy/);
  eq([a.href, a.target], [URL_OF + '#block=x', '_blank']);
  const q = await open(far, READER);
  q.answer([]);
  await q.tick(20);
  assert.equal(q.facts('a').querySelector('.dc-declink'), null);
  const bad = await open(far, READER);
  bad.answer([{ page_id: PAGE, block_id: 'x', text: 'x', url: 'javascript:alert(1)' }]);
  await bad.tick(20);
  assert.equal(bad.facts('a').querySelector('.dc-declink'), null);
  const pub = await open(far, PUBLIC, null);
  eq(pub.asked, [], 'a visitor asks nothing');
});

test('the search for the newer one takes this page and the app, without accents, and survives an app that never answers', async () => {
  const p = await open({ a: quote({ status: 'replaced' }), b: quote({}, 'Đổi sang hai máy'), c: { type: 'quote', tone: 'note', runs: [{ t: 'doi' }] } });
  const S = p.window.DocDecision.search, all = [{ id: 'a', ...quote() }, { id: 'b', ...quote({}, 'Đổi sang hai máy') }];
  eq(S(all, 'a', 'DOI'), [{ newer: '#b', title: 'Đổi sang hai máy' }]);
  eq(S(all, 'a', ''), [{ newer: '#b', title: 'Đổi sang hai máy' }], 'never itself');
  p.run('page-embed@1.js');
  p.facts('a').querySelector('button').click();
  p.dialog().querySelector('.dc-decpick').click();
  await p.tick(300);
  assert.ok(p.asked.length);
  await p.tick(9000);
  assert.match(p.doc.body.querySelector('.pe-pick').textContent, /Đổi sang hai máy/);
  p.doc.body.querySelector('.pe-opt').fire('pointerdown');
  assert.ok(p.dialog(), 'the dialog waits while searching');
  p.dialog().querySelector('.dc-primary').click();
  await p.tick(400);
  eq(p.sent().at(-1).fields, { newer: '#b' });
});

test('a conflict between a draft and the page speaks of a decision', async () => {
  const p = await open({ a: quote() });
  p.run('doc-draft@1.js');
  const { styleText } = p.window.DocDraft;
  assert.equal(styleText({ who: '2', due: '2026-12-28', status: 'replaced', newer: PAGE + '#x' }, () => 'Trần Bình', 'quote'), 'Người quyết định: Trần Bình · Ngày: 2026-12-28 · Trạng thái: Đã thay thế · Quyết định thay thế: có');
  assert.equal(styleText({ status: '', newer: '', tone: 'decision' }, () => '', 'quote'), 'Khung: Quyết định · Trạng thái: Đã quyết định · Quyết định thay thế: không có');
  assert.equal(styleText({ who: '2' }, () => 'Trần Bình', 'check'), 'Người làm: Trần Bình');
});

test('a shared decision shows its facts read-only, and an old page without that part still paints it', async () => {
  const shared = { [PAGE + '#t']: { state: 'ok', title: 'Nguồn', url: URL_OF, blocks: [{ id: 't', ...quote({ who: 2, due: '2026-12-28' }) }] } };
  const p = await open({ e: { type: 'embed', page: PAGE, block: 't' } }, EDITOR, PEOPLE, { missing: [], shared });
  await p.tick(1500);
  assert.match(p.facts('e')?.textContent || '', /28\/12\/2026.*Trần Bình/);
  assert.equal(p.facts('e').querySelector('button'), null);
  const box = p.doc.createElement('div'), { h } = { h: (tag, cls, parent, text) => { const el = p.doc.createElement(tag); if (cls) el.className = cls; if (text != null) el.textContent = text; parent?.append(el); return el; } };
  const old = p.window.DocShared.create({ h, paintRuns: (el, runs) => { el.textContent = runs.map((r) => r.t).join(''); }, imgSrc: /^data:/, token: () => '', unsent: () => new Set(), mode: () => 'live' });
  old.block({ id: 't', ...quote(FULL) }, 0, box, PAGE);
  assert.match(box.textContent, /Dùng SQLite/);
});

test('slides show the status and the day, never the person, also of a shared block', async () => {
  const p = await open({ a: quote({ who: 2, due: '2026-12-28', status: 'proposed', newer: '#a' }) });
  for (const f of ['slides@1.js', 'doc-present@1.js']) p.run(f);
  const [{ b }] = p.window.DocPresent.compose([{ id: 'a', ...quote({ who: 2, due: '2026-12-28', status: 'proposed', newer: '#a' }) }]);
  eq([b.status, b.due, b.who ?? null, b.newer ?? null], ['proposed', '2026-12-28', null, null]);
  const { plain } = p.window.DocPresent;
  eq(plain({ type: 'quote', who: 2, newer: '#a', status: 'decided' }), { type: 'quote', status: 'decided' });
});

test('a page whose decision part does not load still shows the words, and nothing breaks', async () => {
  const p = await open({ a: quote(FULL) }, EDITOR, PEOPLE, { missing: ['doc-shared@1.js', 'doc-decision@1.js'] });
  assert.equal(p.facts('a'), null);
  assert.equal(p.block('a').querySelector('.dc-text').textContent, 'Dùng SQLite');
  assert.match(p.root.querySelector('.dc-toast').textContent, /quyết định/);
});

test('find and replace and a suggestion change the words and leave the fields', () => {
  const p = docPage();
  for (const f of ['text-find@1.js', 'doc-find@1.js']) p.run(f);
  const { DocEdit: D, Live: L, DocFind: F, TextFind: T } = p.window, blocks = { a: { at: 'a0', ...quote(FULL) } }, q = T.compile('SQLite', {});
  const found = [...F.unitsOf({ id: 'a', ...blocks.a })].flatMap((unit) => [...T.find(unit.text, q)].map(([start, end]) => ({ unit, start, end })));
  const go = (from, ops) => json(L.applyOps({ blocks: from }, ops, D.mergeField).state.blocks);
  const replaced = go(blocks, F.plan(blocks, found, 'một kho', { q }).ops).a;
  eq([D.runsText(replaced.runs), held(replaced)], ['Dùng một kho', { type: 'quote', tone: 'decision', ...FULL }]);
  const { runs } = D.suggestEdit(blocks.a.runs, 'Dùng SQLite mãi', { sid: 's1', u: 1, n: 'An', w: 1 });
  const suggested = go(blocks, [{ op: 'patch', coll: 'blocks', id: 'a', fields: { runs } }]).a;
  eq([D.runsText(D.baseRuns(suggested.runs)), held(suggested)], ['Dùng SQLite', { type: 'quote', tone: 'decision', ...FULL }]);
});

test('choosing the newer one with a pointer leaves the dialog open', async () => {
  const p = await open({ a: quote({ status: 'replaced' }), b: quote({}, 'Mới') });
  p.run('page-embed@1.js');
  p.facts('a').querySelector('button').click();
  p.dialog().querySelector('.dc-decpick').click();
  await p.tick(9000);
  const opt = p.doc.body.querySelector('.pe-opt');
  opt.fire('pointerdown');
  p.down(opt);
  assert.ok(p.dialog());
  assert.equal(p.dialog().querySelector('.dc-decnow').textContent, 'Mới');
  p.down(p.doc.body);
  assert.equal(p.dialog(), null);
});

const links = (n) => Object.fromEntries(Array.from({ length: n }, (_, i) => ['b' + i, quote({ status: 'replaced', newer: `${PAGE}#x${i}` }, 'Số ' + i)]));
const found = (m) => m.links.map(({ page, block }) => ({ page_id: page, block_id: block, text: 'Mới ' + block, url: URL_OF + '#block=' + block }));

test('many links are asked in bounded batches, one at a time, and drawn once for each answer', async () => {
  const p = await open(links(120), READER), sizes = [];
  for (let i = 0; i < 4; i++) {
    assert.ok(p.asked.length <= 1, 'one question at a time');
    if (!p.asked.length) break;
    const [m] = p.asked;
    sizes.push(m.links.length);
    p.answer(found(m));
    await p.tick(200);
  }
  eq(sizes, [50, 50, 20]);
  assert.match(p.facts('b119').textContent, /Mới x119/);
  p.take([{ op: 'patch', coll: 'blocks', id: 'b0', fields: { runs: [{ t: 'Sửa' }] }, base: { runs: [{ t: 'Số 0' }] } }]);
  await p.tick(200);
  eq(p.asked, [], 'nothing is asked twice');
});

test('only links near the screen are asked for', async () => {
  const watched = new Map();
  class IntersectionObserver {
    constructor(fn) { this.fn = fn; }
    observe(el) { watched.set(el, this); }
    unobserve(el) { watched.delete(el); }
    disconnect() {}
  }
  const p = await open(links(3), READER, PEOPLE, { window: { IntersectionObserver } });
  eq(p.asked, []);
  const show = (id, isIntersecting) => { const el = p.block(id); watched.get(el).fn([{ target: el, isIntersecting }]); };
  show('b1', true);
  show('b2', true);
  show('b2', false);
  await p.tick(200);
  eq(p.asked.map((m) => m.links), [[{ page: PAGE, block: 'x1' }]]);
});

test('a link that names this page is one inside it, and never to itself', async () => {
  const p = await open({ a: quote({ status: 'replaced', newer: PAGE + '#b' }), b: quote({ status: 'replaced', newer: PAGE + '#b' }, 'Mới') });
  p.answer(['b'].map((block_id) => ({ page_id: PAGE, block_id, text: 'Mới', url: URL_OF + '#block=b', here: true })));
  await p.tick(200);
  const go = p.facts('a').querySelector('.dc-declink');
  assert.equal(go.href || '', '');
  go.click();
  assert.equal(p.block('b').scrolled, 1);
  assert.equal(p.facts('b').querySelector('.dc-declink'), null);
});

test('a line that an old tab made of a decision gives nobody a task', () => {
  const { window } = docPage(), D = window.DocEdit;
  const op = D.retype({ id: 'a', type: 'paragraph', who: 2, due: '2026-12-28', status: 'decided' }, 'check');
  for (const k of ['who', 'due', 'status']) assert.equal(op.fields[k], null, k), assert.ok(k in op.fields, k);
  assert.ok(!('who' in D.retype({ id: 'a', type: 'paragraph', who: 2 }, 'check').fields));
});

test('a task that becomes a decision says that its person and day are gone', async () => {
  const p = await open({ a: { type: 'check', who: 2, runs: [{ t: 'x' }] } });
  const anchorNode = p.block('a').querySelector('.dc-text').firstChild, r = { startContainer: anchorNode, endContainer: anchorNode, startOffset: 0, endOffset: 0 };
  p.context.getSelection = () => ({ rangeCount: 1, anchorNode, getRangeAt: () => r, removeAllRanges() {}, addRange() {}, setBaseAndExtent() {} });
  p.emitDoc('selectionchange');
  p.root.querySelector('.dc-type').value = 'q-decision';
  p.root.querySelector('.dc-type').fire('change');
  await p.tick(400);
  eq(held(p.saved().a), { type: 'quote', tone: 'decision' });
  assert.match(p.root.querySelector('.dc-toast').textContent, /người làm/);
});
