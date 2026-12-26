import { test } from 'node:test';
import assert from 'node:assert/strict';
import { docPage, EDITOR } from './testdata/docpage.mjs';
import { DocServer } from './docserver.mjs';

const READER = { ...EDITOR, id: 2, name: 'Bình', canEdit: false };
const json = (v) => JSON.parse(JSON.stringify(v));
const eq = (a, b, ...m) => assert.deepEqual(json(a), b, ...m);
const POLL = { q: 'Ăn trưa ở đâu?', choices: [{ id: 'c1', t: 'Phở' }, { id: 'c2', t: 'Bún' }] };
const poll = (extra = {}) => ({ type: 'quote', runs: [{ t: 'Ăn trưa ở đâu?\n- Phở\n- Bún' }], poll: { ...POLL, ...extra } });
const RESULT = (extra = {}) => ({ open: true, can: true, anon: false, mine: [], ...extra });

async function open(blocks, results = {}, me = EDITOR, o = {}) {
  const now = docPage(), server = new DocServer({ D: now.window.DocEdit, L: now.window.Live }, Object.fromEntries(Object.entries(blocks).map(([id, b], i) => [id, { at: 'a' + i, ...b }])));
  const reads = [], acts = [], asked = [], state = { polls: results, held: false, fits: true, fail: null, status: 200, defs: {}, ...o.state };
  const full = () => Object.fromEntries(Object.entries(state.polls).map(([id, r]) => [id, { poll: state.defs[id] || server.state.blocks[id]?.poll, ...r }]));
  const reply = (status, body) => ({ ok: status < 300, status, json: async () => body });
  const p = docPage({ missing: ['doc-shared@1.js'], ...o, fetch: async (url, init) => {
    if (url.endsWith('/ops')) {
      const { reply: r, batch } = server.apply('c1', JSON.parse(init.body).ops);
      if (batch) p.streams.at(-1).emit('batch', batch);
      return reply(200, r);
    }
    if (!url.includes('/_live/polls')) return reply(200, { origin: 'https://app.example.test', shared: json(state.shared || {}) });
    if (init?.method !== 'POST') {
      reads.push(url);
      await state.hold;
      return reply(state.status, { now: 1000, help: 'https://app.example.test/help/doc-blocks', polls: full() });
    }
    const body = JSON.parse(init.body);
    acts.push(body);
    await state.holdVote;
    if (state.fail) return reply(409, { error: state.fail });
    if (body.act !== 'vote') return reply(200, body.act === 'held' ? { held: state.held, fits: state.fits, round: 'r1' } : { held: false, fits: true });
    state.polls = { ...state.polls, [body.block]: RESULT({ mine: body.choices, ...(body.choices.length ? { result: { voters: 1, counts: Object.fromEntries(body.choices.map((c) => [c, 1])) } } : {}) }) };
    return reply(200, full()[body.block]);
  } });
  p.context.confirm = p.window.confirm = (t) => { asked.push(t); return state.yes !== false; };
  p.hello(blocks, me, { merge: true });
  await p.tick(3000);
  Object.assign(p, { reads, acts, asked, state, saved: () => server.state.blocks });
  p.poll = (id) => p.block(id).querySelector('.dc-pollbox');
  p.inputs = (id) => p.poll(id).querySelectorAll('input');
  p.btn = (within, text) => within.querySelectorAll('button').find((b) => b.textContent === text || b.getAttribute('aria-label') === text);
  p.dialog = () => p.root.querySelector('.dc-polldlg');
  p.pick = (id, ...on) => { for (const i of p.inputs(id)) i.checked = on.includes(i.value); p.inputs(id)[0].fire('change'); };
  p.sent = () => p.posted().filter((x) => x.coll === 'blocks').map(({ op, id, fields, data }) => ({ op, id, ...(fields ? { fields } : {}), ...(data ? { data } : {}) }));
  return p;
}

const PAGE = '0a1b2c3d-0000-4000-8000-00000000000a', REF = PAGE + '#a';
const embedded = (state = {}) => open({ x: { type: 'embed', page: PAGE, block: 'a' } }, { a: RESULT() }, READER, { missing: [], state: { defs: { a: { ...POLL, multi: 1 } },
  shared: { [REF]: { state: 'ok', title: 'Nguồn', url: `https://app.example.test/a/${PAGE}#block=a`, blocks: [{ id: 'a', ...poll({ multi: 1 }) }] } }, ...state } });
let open1 = null;
const gate = () => new Promise((ok) => { open1 = ok; });
const ticks = (p, id) => p.inputs(id).filter((i) => i.checked).map((i) => i.value);
const tick = (p, id, choice) => {
  const input = p.inputs(id).find((i) => i.value === choice);
  if (input.disabled) return;
  input.checked = !input.checked;
  input.fire('change');
};

test('a poll is one block: Enter, Backspace, retype and AI leave its record whole', () => {
  const p = docPage(), D = p.window.DocEdit;
  const state = { blocks: { a: { at: 'a0', ...poll() }, b: { at: 'a1', type: 'paragraph', runs: [{ t: 'x' }] } } };
  const bs = D.ordered(state);
  assert.equal(bs[0].type, 'poll');
  assert.equal(state.blocks.a.type, 'quote', 'the record keeps its real type');
  assert.equal(D.isText('poll'), false);
  assert.equal(D.merge(bs, 'b'), null, 'Backspace after a poll does not delete it');
  assert.match(D.toMarkdown(bs), /^> \[!POLL\]\n> Ăn trưa ở đâu\?\n> - Phở\n> - Bún\n/);
});

test('one answer uses radios, several use checkboxes, with the question as the name of the group', async () => {
  const p = await open({ a: poll(), b: poll({ multi: 1, anon: 1, show: 'closed' }) }, { a: RESULT(), b: RESULT({ anon: true }) }, READER);
  eq(p.inputs('a').map((i) => i.type), ['radio', 'radio']);
  eq(p.inputs('b').map((i) => i.type), ['checkbox', 'checkbox']);
  const box = p.poll('a'), name = box.getAttribute('aria-labelledby');
  assert.equal(box.querySelector('.dc-pollq').id, name);
  assert.equal(box.querySelector('.dc-pollopts').getAttribute('role'), 'radiogroup');
  assert.notEqual(p.inputs('a')[0].name, p.inputs('b')[0].name);
  assert.match(box.textContent, /hiện tên người chọn/);
  assert.match(p.poll('b').textContent, /ẩn danh.*sau khi đóng/);
  const hint = p.poll('b').querySelector('.dc-pollhint');
  assert.match(hint.textContent, /số phiếu đổi/);
  assert.match(hint.textContent, /máy chủ có lưu/);
  assert.doesNotMatch(hint.textContent, /ít người/);
  assert.equal(hint.querySelector('a').href, 'https://app.example.test/help/doc-blocks');
  assert.equal(p.poll('a').querySelector('.dc-pollhint').hidden, true);
  assert.equal(p.btn(box, 'Sửa bình chọn').hidden, true, 'a reader cannot edit');
  assert.equal(p.reads.length, 1, 'one read for all polls of the page');
});

test('no numbers appear until the server sends them; then each choice has its number in words', async () => {
  const p = await open({ a: poll() }, { a: RESULT() }, READER);
  assert.doesNotMatch(p.poll('a').textContent, /\d+ phiếu|%|người đã bỏ/);
  assert.ok(p.poll('a').querySelectorAll('.dc-pollbar').every((b) => b.hidden));
  p.pick('a', 'c2');
  p.btn(p.poll('a'), 'Bỏ phiếu').click();
  await p.tick(50);
  eq(p.acts, [{ act: 'vote', block: 'a', choices: ['c2'], poll: POLL, source: '' }]);
  assert.match(p.poll('a').textContent, /Bún1 phiếu · 100%/);
  assert.match(p.poll('a').textContent, /Phở0 phiếu · 0%/);
  assert.match(p.poll('a').textContent, /Bạn đã bỏ phiếu · 1 người đã bỏ phiếu/);
  p.btn(p.poll('a'), 'Rút phiếu').click();
  await p.tick(50);
  eq(p.acts.at(-1).choices, []);
  assert.doesNotMatch(p.poll('a').textContent, /\d+ phiếu/);
  assert.equal(p.sent().length, 0, 'votes are no operations of the document');
});

test('names show as text and the rest as a number', async () => {
  const result = { voters: 4, counts: { c1: 3, c2: 1 }, names: { c1: ['An', '<b>Bình</b>'], c2: ['Chi'] } };
  const p = await open({ a: poll() }, { a: RESULT({ mine: ['c1'], result }) }, READER);
  const names = p.poll('a').querySelectorAll('.dc-pollnames').map((n) => n.textContent);
  eq(names, ['An, <b>Bình</b> và 1 người khác', 'Chi']);
  assert.match(p.poll('a').textContent, /3 phiếu · 75%/);
});

test('a refused vote says why and keeps what was picked; a closed poll takes none', async () => {
  let p = await open({ a: poll() }, { a: RESULT() }, READER, { state: { fail: 'bình chọn đã đóng' } });
  p.pick('a', 'c1');
  p.btn(p.poll('a'), 'Bỏ phiếu').click();
  await p.tick(20);
  assert.match(p.root.querySelector('.dc-toast').textContent, /bình chọn đã đóng/);
  assert.equal(p.inputs('a')[0].checked, true);
  p = await open({ a: poll({ close: 900 }) }, { a: RESULT({ open: false, can: false }) }, READER);
  assert.ok(p.inputs('a').every((i) => i.disabled));
  assert.equal(p.btn(p.poll('a'), 'Bỏ phiếu').hidden, true);
  assert.match(p.poll('a').textContent, /đã đóng/);
});

test('many signals make one read, and a poll closing by itself is read again', async () => {
  const p = await open({ a: poll({ close: 1005 }) }, { a: RESULT() }, READER), n = p.reads.length;
  for (let i = 0; i < 20; i++) p.streams.at(-1).emit('polls', {});
  await p.tick(1600);
  assert.equal(p.reads.length, n + 1);
  p.state.polls = { a: RESULT({ open: false, can: false }) };
  await p.tick(8000);
  assert.match(p.poll('a').textContent, /đã đóng/);
});

test('the author makes a poll from the toolbar; nothing is written before Lưu', async () => {
  const p = await open({ a: { type: 'paragraph', runs: [{ t: 'Chào' }] } });
  p.btn(p.root, 'Chèn bình chọn').click();
  await p.tick(20);
  const d = p.dialog(), field = (l) => d.querySelectorAll('input,select').find((n) => n.getAttribute('aria-label') === l);
  p.btn(d, 'Lưu').click();
  assert.match(d.querySelector('.dc-pollerr').textContent, /câu hỏi/);
  field('Câu hỏi').value = ' Ăn  gì? ';
  field('Lựa chọn 1').value = 'Phở';
  p.btn(d, 'Lưu').click();
  assert.match(d.querySelector('.dc-pollerr').textContent, /ít nhất 2/);
  field('Lựa chọn 2').value = 'phở';
  p.btn(d, 'Lưu').click();
  assert.match(d.querySelector('.dc-pollerr').textContent, /khác nhau/);
  assert.equal(p.sent().length, 0);
  field('Lựa chọn 2').value = 'Bún';
  field('Ẩn danh: không hiện ai chọn gì').checked = true;
  p.btn(d, 'Lưu').click();
  await p.tick(1000);
  assert.equal(p.dialog(), null);
  const made = p.sent().find((o) => o.data?.poll).data;
  assert.equal(made.type, 'quote');
  eq([made.poll.q, made.poll.choices.map((c) => c.t), made.poll.anon], ['Ăn gì?', ['Phở', 'Bún'], 1]);
  assert.equal(new Set(made.poll.choices.map((c) => c.id)).size, 2);
});

async function askType(p) {
  const tx = p.block('a').querySelector('.dc-text'), at = { startContainer: tx, startOffset: 0, endContainer: tx, endOffset: 0 };
  p.context.getSelection = () => ({ rangeCount: 1, getRangeAt: () => at, toString: () => '', anchorNode: tx, focusNode: tx, focusOffset: 0, removeAllRanges() {}, addRange() {}, setBaseAndExtent() {} });
  tx.focus();
  p.emitDoc('selectionchange');
  const sel = p.root.querySelectorAll('select').find((s) => s.getAttribute('aria-label') === 'Loại khối');
  sel.value = 'poll';
  sel.fire('change');
  await p.tick(20);
}

test('choosing Bình chọn as the type of a line asks first and starts from its words', async () => {
  const p = await open({ a: { type: 'paragraph', runs: [{ t: 'Ăn gì?' }] } });
  await askType(p);
  const inputs = p.dialog().querySelectorAll('input');
  assert.equal(inputs[0].value, 'Ăn gì?');
  inputs[1].value = 'Phở';
  inputs[2].value = 'Bún';
  p.btn(p.dialog(), 'Lưu').click();
  await p.tick(1000);
  const { type, poll: made } = p.saved().a;
  eq([type, made.q, made.choices.map((c) => c.t)], ['quote', 'Ăn gì?', ['Phở', 'Bún']]);
  assert.ok(p.poll('a'));
});

async function edit(p, change) {
  p.btn(p.poll('a'), 'Sửa bình chọn').click();
  await p.tick(20);
  change(p.dialog());
  p.btn(p.dialog(), 'Lưu').click();
  await p.tick(1000);
}

test('the server says whether a change fits the votes; if not, one request clears and saves', async () => {
  const p = await open({ a: poll() }, { a: RESULT() }, EDITOR, { state: { held: true } });
  await edit(p, (d) => { d.querySelectorAll('input')[1].value = 'Phở bò'; });
  eq(p.saved().a.poll.choices, [{ id: 'c1', t: 'Phở bò' }, { id: 'c2', t: 'Bún' }]);
  eq([p.asked.length, p.acts.map((a) => a.act), p.acts[0].next.choices[0].t], [0, ['held'], 'Phở bò']);
  const saw = json(p.saved().a.poll), n = p.sent().length;
  const add = (d) => { p.btn(d, '+ Thêm lựa chọn').click(); d.querySelectorAll('input')[3].value = 'Cơm'; };
  Object.assign(p.state, { fits: false, yes: false });
  await edit(p, add);
  eq(p.acts.map((a) => a.act), ['held', 'held']);
  p.state.yes = true;
  await edit(p, add);
  const clear = p.acts.at(-1);
  eq([clear.act, clear.round, clear.poll, clear.next.choices.length], ['clear', 'r1', saw, 3]);
  assert.equal(p.sent().length, n, 'the server writes the poll with the clearing');
  assert.equal(p.saved().a.poll.choices.length, 2);
});

test('a block that once held a poll with votes asks before it becomes another poll', async () => {
  for (const yes of [false, true]) {
    const p = await open({ a: { type: 'paragraph', runs: [{ t: 'Ăn gì?' }] } }, {}, EDITOR, { state: { held: true, fits: false, yes } });
    await askType(p);
    const inputs = p.dialog().querySelectorAll('input');
    inputs[1].value = 'Phở';
    inputs[2].value = 'Bún';
    p.btn(p.dialog(), 'Lưu').click();
    await p.tick(1000);
    eq([p.asked.length, p.acts.map((a) => a.act), Boolean(p.saved().a.poll)], [1, yes ? ['held', 'clear'] : ['held'], yes]);
    if (yes) eq([p.acts[1].round, 'next' in p.acts[1]], ['r1', false]);
  }
});

test('cleared votes are told with the day and nothing else', async () => {
  const p = await open({ a: poll() }, { a: RESULT({ cleared: Date.UTC(2026, 11, 24, 5) / 1000 }) }, READER);
  assert.match(p.poll('a').querySelector('.dc-pollmeta').textContent, /Phiếu đã được xoá ngày 24\/12\/2026$/);
});

test('Đóng ngay uses the clock of the server; the panel says what votes allow', async () => {
  const p = await open({ a: poll() }, { a: RESULT() });
  await edit(p, (d) => {
    assert.match(d.textContent, /không mở lại được/);
    p.btn(d, 'Đóng ngay').click();
  });
  const { close } = p.saved().a.poll;
  assert.ok(close > 990 && close <= 1010, String(close));
});

test('clearing names the poll the dialog was opened on, not a newer one from a colleague', async () => {
  const p = await open({ a: poll() }, { a: RESULT() }, EDITOR, { state: { held: true, fits: false } });
  await edit(p, (d) => {
    p.batch([{ op: 'patch', coll: 'blocks', id: 'a', fields: { poll: { ...POLL, q: 'Câu khác?' } } }]);
    p.btn(d, '+ Thêm lựa chọn').click();
    d.querySelectorAll('input')[3].value = 'Cơm';
  });
  eq([p.acts.at(-1).act, p.acts.at(-1).poll], ['clear', POLL]);
});

test('an answer from before the save was stored does not leave the old words on the screen', async () => {
  const p = await open({ a: poll() }, { a: RESULT() });
  p.state.defs.a = POLL;
  await edit(p, (d) => { d.querySelectorAll('input')[1].value = 'Phở bò'; });
  await p.tick(200);
  p.state.defs = {};
  await p.tick(3000);
  assert.match(p.poll('a').textContent, /Phở bò/);
  const n = p.reads.length;
  await p.tick(5000);
  assert.equal(p.reads.length, n, 'no more reads once both agree');
});

test('a poll that changed is shown again, the pick is dropped and the person is told', async () => {
  const p = await open({ a: poll({ anon: 1 }) }, { a: RESULT({ anon: true }) }, READER);
  p.pick('a', 'c1');
  p.state.defs.a = { ...POLL, choices: [{ id: 'c1', t: 'Bún' }, { id: 'c2', t: 'Phở' }] };
  p.state.polls = { a: RESULT({ edited: true }) };
  p.state.fail = 'bình chọn vừa thay đổi; hãy xem lại rồi chọn lại';
  p.btn(p.poll('a'), 'Bỏ phiếu').click();
  await p.tick(200);
  assert.equal(p.acts[0].poll.anon, 1);
  assert.match(p.root.querySelector('.dc-toast').textContent, /không còn ẩn danh/);
  assert.match(p.poll('a').textContent, /hiện tên người chọn.*Đã sửa sau khi có phiếu/);
  assert.match(p.poll('a').querySelectorAll('.dc-pollopt')[0].textContent, /^Bún/);
  assert.ok(p.inputs('a').every((i) => !i.checked && !i.disabled));
  p.state.fail = null;
  p.pick('a', 'c2');
  p.btn(p.poll('a'), 'Bỏ phiếu').click();
  await p.tick(20);
  eq(p.acts.at(-1).poll, p.state.defs.a);
});

test('a new definition from the document keeps the ticks whose choices are still there', async () => {
  const p = await open({ a: poll() }, { a: RESULT() }, READER);
  p.pick('a', 'c1');
  p.batch([{ op: 'patch', coll: 'blocks', id: 'a', fields: { poll: { ...POLL, public: 1, show: 'now' } } }]);
  p.state.defs.a = { ...POLL, public: 1, show: 'now' };
  await p.tick(200);
  eq(ticks(p, 'a'), ['c1']);
  assert.match(p.root.querySelector('.dc-toast').textContent, /vừa thay đổi/);
  assert.match(p.poll('a').textContent, /người xem công khai cũng thấy/);
  p.btn(p.poll('a'), 'Bỏ phiếu').click();
  await p.tick(20);
  eq(p.acts.at(-1).poll, p.state.defs.a, 'the vote names the poll now on the screen');
});

test('ticks are dropped with the reason when an anonymous poll becomes a named one, and stay the other way round', async () => {
  for (const [id, was, now, left] of [['a', 1, 0, []], ['x', 1, 0, []], ['a', 0, 1, ['c1']]]) {
    const def = (anon) => ({ ...POLL, ...(anon ? { anon: 1 } : {}) });
    const p = id === 'a' ? await open({ a: poll(def(was)) }, { a: RESULT() }, READER) : await embedded({ defs: { a: def(was) },
      shared: { [REF]: { state: 'ok', title: 'Nguồn', url: `https://app.example.test/a/${PAGE}#block=a`, blocks: [{ id: 'a', ...poll(def(was)) }] } } });
    tick(p, id, 'c1');
    eq(ticks(p, id), ['c1']);
    p.state.defs.a = def(now);
    if (id === 'x') p.state.shared[REF].blocks[0].poll = def(now), p.streams.at(-1).emit('computed', {});
    else p.batch([{ op: 'patch', coll: 'blocks', id: 'a', fields: { poll: def(now) } }]);
    await p.tick(300);
    eq(ticks(p, id), left);
    assert.match(p.root.querySelector('.dc-toast').textContent, left.length ? /xem lại trước khi bỏ phiếu/ : /không còn ẩn danh/);
    assert.equal(p.btn(p.poll(id), 'Bỏ phiếu').disabled, !left.length);
  }
});

test('ticks are dropped when the question changes, so nothing is sent for a question not yet read', async () => {
  const p = await open({ a: poll() }, { a: RESULT() }, READER);
  tick(p, 'a', 'c1');
  p.state.defs.a = { ...POLL, q: 'Quán nào nên đóng cửa?' };
  p.batch([{ op: 'patch', coll: 'blocks', id: 'a', fields: { poll: p.state.defs.a } }]);
  await p.tick(300);
  eq(ticks(p, 'a'), []);
  assert.match(p.root.querySelector('.dc-toast').textContent, /xem lại rồi chọn lại/);
  assert.equal(p.btn(p.poll('a'), 'Bỏ phiếu').disabled, true);
});

test('a poll shown twice on a page has the same ticks in both places', async () => {
  const p = await open({ x: { type: 'embed', page: PAGE, block: 'a' }, y: { type: 'embed', page: PAGE, block: 'a' } }, { a: RESULT() }, READER, { missing: [], state: { defs: { a: POLL },
    shared: { [REF]: { state: 'ok', title: 'Nguồn', url: `https://app.example.test/a/${PAGE}#block=a`, blocks: [{ id: 'a', ...poll() }] } } } });
  p.pick('x', 'c1');
  p.pick('y', 'c2');
  eq([ticks(p, 'x'), ticks(p, 'y')], [['c2'], ['c2']]);
  p.btn(p.poll('x'), 'Bỏ phiếu').click();
  await p.tick(20);
  eq(p.acts.at(-1).choices, ['c2']);
});

test('an early tick on a poll of one answer replaces the vote even when the poll turns out to take several', async () => {
  const p = await open({ a: poll() }, { a: RESULT({ mine: ['c1'] }) }, READER, { state: { hold: gate(), defs: { a: { ...POLL, multi: 1 } } } });
  tick(p, 'a', 'c2');
  open1();
  await p.tick(20);
  eq(ticks(p, 'a'), ['c2']);
});

test('ticks made before the results arrive are kept, at the source and in another page', async () => {
  for (const [id, start] of [['a', () => open({ a: poll({ multi: 1 }) }, { a: RESULT() }, READER, { state: { hold: gate() } })], ['x', () => embedded({ hold: gate() })]]) {
    const p = await start();
    assert.ok(p.inputs(id).every((i) => !i.disabled), 'a choice can be ticked while the results load');
    tick(p, id, 'c1');
    assert.equal(p.btn(p.poll(id), 'Bỏ phiếu').hidden, true, 'no vote before the server said it takes one');
    open1();
    await p.tick(20);
    tick(p, id, 'c2');
    p.btn(p.poll(id), 'Bỏ phiếu').click();
    await p.tick(20);
    eq(p.acts.at(-1).choices, ['c1', 'c2']);
  }
});

test('ticks made before the results arrive are added to the vote already there', async () => {
  const p = await open({ a: poll({ multi: 1 }) }, { a: RESULT({ mine: ['c1'] }) }, READER, { state: { hold: gate() } });
  tick(p, 'a', 'c2');
  open1();
  await p.tick(20);
  eq(ticks(p, 'a'), ['c1', 'c2']);
  tick(p, 'a', 'c1');
  eq(ticks(p, 'a'), ['c2']);
});

test('a tick made while a vote is on its way stays for the next one', async () => {
  const p = await open({ a: poll({ multi: 1 }) }, { a: RESULT() }, READER);
  p.state.holdVote = gate();
  tick(p, 'a', 'c1');
  p.btn(p.poll('a'), 'Bỏ phiếu').click();
  await p.tick(20);
  tick(p, 'a', 'c2');
  open1();
  await p.tick(20);
  eq(p.acts.at(-1).choices, ['c1']);
  eq(ticks(p, 'a'), ['c1', 'c2']);
  p.btn(p.poll('a'), 'Đổi phiếu').click();
  await p.tick(20);
  eq(p.acts.at(-1).choices, ['c1', 'c2']);
});

test('a poll that turns out to be closed shows no tick made before the answer', async () => {
  const p = await open({ a: poll() }, { a: RESULT({ open: false, can: false }) }, READER, { state: { hold: gate() } });
  tick(p, 'a', 'c1');
  open1();
  await p.tick(20);
  eq(ticks(p, 'a'), []);
  assert.ok(p.inputs('a').every((i) => i.disabled));
});

test('ticks and focus stay through every redraw of a poll in another page', async () => {
  const p = await embedded();
  p.inputs('x')[0].focus();
  tick(p, 'x', 'c1');
  const same = (why) => { eq(ticks(p, 'x'), ['c1'], why); assert.equal(p.doc.activeElement, p.inputs('x')[0], why); assert.equal(p.inputs('x')[0].disabled, false, why); };
  p.state.shared[REF].title = 'Tên mới';
  p.streams.at(-1).emit('computed', {});
  await p.tick(300);
  assert.match(p.block('x').textContent, /Tên mới/);
  same('the shared block came again');
  p.batch([{ op: 'patch', coll: 'blocks', id: 'x', fields: { at: 'a9' } }]);
  await p.tick(300);
  same('the block that holds it was drawn again');
  p.state.polls = { a: RESULT({ result: { voters: 1, counts: { c2: 1 } } }) };
  p.streams.at(-1).emit('polls', {});
  await p.tick(2000);
  assert.match(p.poll('x').textContent, /Bún1 phiếu/);
  same('results came in');
  const more = { ...POLL, multi: 1, choices: [{ id: 'c1', t: 'Phở' }, { id: 'c3', t: 'Cơm' }] };
  p.state.defs.a = more;
  p.state.shared[REF].blocks[0].poll = more;
  p.streams.at(-1).emit('computed', {});
  await p.tick(300);
  assert.match(p.poll('x').textContent, /Cơm/);
  same('the choices changed around it');
});

test('focus on the vote button comes back once the button is there again', async () => {
  for (const id of ['a', 'x']) {
    const p = id === 'x' ? await embedded() : await open({ a: poll({ multi: 1 }) }, { a: RESULT() }, READER);
    tick(p, id, 'c1');
    p.btn(p.poll(id), 'Bỏ phiếu').focus();
    const next = { ...POLL, multi: 1, public: 1 };
    p.state.defs.a = next;
    if (id === 'x') p.state.shared[REF].blocks[0].poll = next, p.streams.at(-1).emit('computed', {});
    else p.batch([{ op: 'patch', coll: 'blocks', id: 'a', fields: { poll: next } }]);
    await p.tick(300);
    assert.equal(p.doc.activeElement, p.btn(p.poll(id), 'Bỏ phiếu'), id);
  }
});

test('without votes the choices change without a question', async () => {
  const p = await open({ a: poll() }, { a: RESULT() });
  await edit(p, (d) => { p.btn(d, '+ Thêm lựa chọn').click(); d.querySelectorAll('input')[3].value = 'Cơm'; });
  assert.equal(p.asked.length, 0);
  assert.equal(p.saved().a.poll.choices.length, 3);
});

test('a poll gone from the reader shows its question without numbers; old and public pages cannot vote', async () => {
  const result = { voters: 1, counts: { c1: 1 } };
  const p = await open({ a: poll() }, { a: RESULT({ mine: ['c1'], result }) }, READER, { state: { status: 403 } });
  assert.match(p.poll('a').textContent, /Ăn trưa ở đâu\?.*Phở.*Bún/);
  assert.doesNotMatch(p.poll('a').textContent, /\d+ phiếu/);
  assert.ok(p.inputs('a').every((i) => i.disabled));
});

test('without the script the question and the choices are still there', async () => {
  const p = await open({ a: poll() }, {}, READER, { missing: ['doc-shared@1.js', 'doc-poll@1.js'] });
  assert.match(p.poll('a').textContent, /Ăn trưa ở đâu\?.*Phở.*Bún/);
});

test('a closing time goes to the field and back in the zone of the reader', () => {
  const p = docPage();
  p.run('doc-poll@1.js');
  assert.equal(new Date(p.window.DocPoll.localInput(1798650000)).getTime(), 1798650000000);
});

test('Ctrl+Z works from the choices of a poll', async () => {
  const p = await open({ a: poll() }, { a: RESULT() });
  await edit(p, (d) => { d.querySelectorAll('input')[0].value = 'Ăn tối?'; });
  p.inputs('a')[0].fire('keydown', { key: 'z', ctrlKey: true });
  await p.tick(1000);
  assert.equal(p.saved().a.poll.q, POLL.q);
});

test('using a poll sends no operation about its text', async () => {
  const p = await open({ a: poll(), b: { type: 'paragraph', runs: [{ t: 'x' }] } }, { a: RESULT() });
  const input = p.inputs('a')[0];
  input.focus();
  p.pick('a', 'c1');
  p.btn(p.poll('a'), 'Bỏ phiếu').click();
  await p.tick(50);
  input.fire('input');
  p.inputs('a')[1].fire('input');
  p.block('b').querySelector('.dc-text').focus();
  input.fire('focusout');
  await p.tick(2000);
  eq(p.sent(), []);
});
