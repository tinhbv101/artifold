import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { boot } from './testdata/fakedom.mjs';
import { walk } from './testdata/whiteboard.mjs';

const read = (f) => readFileSync(new URL('./files/' + f, import.meta.url), 'utf8');
const files = ['live@1.js', 'sheet-engine@1.js', 'form-edit@1.js', 'form@1.js'].map(read);
const all = (node, pred) => { const out = []; walk(node, (n) => { if (pred(n)) out.push(n); }); return out; };
const byKey = (node, k) => all(node, (n) => n.dataset?.k === k)[0];
const seen = (node) => { if (node.hidden) return ''; return [node.textContent, ...(node.kids || []).map(seen)].join(' '); };
const member = { id: 3, name: 'An', canEdit: false, client: 'c1' };
const editor = { id: 2, name: 'Bình', canEdit: true, owner: true, client: 'c2' };
const guest = { id: 0, name: '', canEdit: false, client: 'p1' };
const FIELD = { a: { type: 'choice', options: ['Đỏ', 'Vàng'] } };

function env(me, sys, replies = {}, settings = {}) {
  const e = boot(files, 'form', { fetch: async (url) => {
    if (url.includes('form-submit') && replies.fails-- > 0) throw new Error('timeout');
    const [status, body] = (url.includes('form-result') ? replies.own?.shift() : replies.sent) || [200, {}];
    return { ok: status < 300, status, json: async () => body };
  } });
  e.window.parent = { postMessage() {} };
  e.context.confirm = () => true;
  e.streams[0].emit('hello', { seq: 1, me, liveToken: me.id ? 'tok' : undefined, snapshot: [
    { coll: 'settings', id: 'form', seq: 1, data: { title: 'T', public: 1, ...settings } }, { coll: 'sys', id: 'form', seq: 1, data: sys },
    ...Object.entries(FIELD).map(([id, d]) => ({ coll: 'fields', id, seq: 1, data: { at: 'a1', label: 'Câu ' + id, ...d } }))] });
  return e;
}
const asked = (e) => e.posts.filter((p) => p.url.includes('form-result'));
const form = (e) => all(e.root, (n) => n.tagName === 'FORM')[0];

test('quiz: a form that does not mark asks for no result, nor does a public visitor', async () => {
  for (const e of [env(member, {}), env(guest, { quiz: 1 })]) {
    await e.tick(10);
    assert.equal(asked(e).length, 0);
    assert.ok(form(e));
  }
});

test('quiz: the tries left are told before answering, and after the last one only the result is there', async () => {
  const e = env(member, { quiz: 1, tries: 2 }, { own: [[200, { on: true, passed: false, tries: 2, left: 1, status: 'failed', score: 1, max: 4 }]] });
  await e.tick(10);
  assert.equal(asked(e).length, 1);
  assert.match(asked(e)[0].url, /\/t\/tok\/_live\/form-result$/);
  assert.match(seen(e.root), /Bạn còn 1\/2 lượt/);
  assert.match(seen(e.root), /Không đạt/);
  assert.match(seen(e.root), /Điểm: 1\/4/);
  assert.ok(form(e));

  const right = [{ label: 'Câu a', yours: 'Vàng', right: ['Đỏ'], max: 1, got: 0 }, { label: 'Câu n', yours: '3', number: 3.14, tolerance: 0.01, max: 1, got: 0 }];
  const last = env(member, { quiz: 1, tries: 2 }, { own: [[200, { on: true, passed: false, tries: 2, left: 0, status: 'failed', score: 1, max: 4, right }]] });
  await last.tick(10);
  assert.equal(form(last), undefined);
  assert.match(seen(last.root), /Bạn đã dùng hết 2 lượt/);
  assert.match(seen(last.root), /Đáp án đúng: Đỏ/);
  assert.match(seen(last.root), /3,14 \(±0,01\)/);
});

test('quiz: the reply shows the result, and no other answer is offered without a try left', async () => {
  for (const [quiz, want, again] of [
    [{ on: true, passed: true, status: 'passed' }, /Đạt/, true],
    [{ on: true, passed: false, status: 'pending', tries: 1, left: 0 }, /Chờ chấm/, false],
  ]) {
    const e = env(member, { quiz: 1, tries: quiz.tries }, { own: [[200, { on: true, passed: false }]], sent: [201, { ok: true, confirm: 'Cảm ơn', quiz }] });
    await e.tick(10);
    form(e).fire('submit', { preventDefault() {} });
    await e.tick(10);
    assert.match(seen(e.root), want);
    assert.equal(Boolean(byKey(e.root, 'again')), again);
  }
});

test('quiz: a result that cannot be read leaves the form usable', async () => {
  const e = env(member, { quiz: 1 }, { own: [[500, { error: 'x' }]] });
  await e.tick(10);
  assert.ok(form(e));
  assert.match(seen(e.root), /được chấm điểm/);
});

test('quiz: a closed form still shows the result', async () => {
  const e = env(member, { quiz: 1 }, { own: [[200, { on: true, passed: true, status: 'passed' }]] }, { closed: 1 });
  await e.tick(10);
  assert.match(seen(e.root), /Biểu mẫu đã đóng/);
  assert.match(seen(e.root), /Đạt/);
});

test('quiz: renaming an option says what it was called, in an edit of its own', async () => {
  const e = env(editor, { quiz: 1 }, { own: [[200, { on: true, passed: false }]] });
  await e.tick(10);
  const el = byKey(e.root, 'a:opt0');
  el.value = 'Đỏ tươi';
  el.fire('change', { target: el });
  await e.tick(400);
  const ops = e.posts.filter((p) => p.url.endsWith('/ops')).flatMap((p) => JSON.parse(p.init.body).ops);
  assert.deepEqual(ops[0].fields, { options: ['Đỏ tươi', 'Vàng'], renamed: [['Đỏ', 'Đỏ tươi']] });
  assert.match(ops[0].op_id, /^[A-Za-z0-9_.~:@+-]{1,40}$/);
});

test('quiz: a limit on tries keeps the public switch off', () => {
  const e = env(editor, { quiz: 1, tries: 2 }, {}, { public: null });
  const box = byKey(e.root, 'set-public');
  assert.equal(box.disabled, true);
  assert.match(seen(e.root), /giới hạn số lượt/);
});

test('quiz: the form comes back when marking is switched off while no try was left', async () => {
  const e = env(member, { quiz: 1, tries: 1 }, { own: [[200, { on: true, passed: false, status: 'failed', tries: 1, left: 0 }]] });
  await e.tick(10);
  assert.equal(form(e), undefined);
  e.streams[0].emit('batch', { seq: 2, ops: [{ op: 'patch', coll: 'sys', id: 'form', fields: { quiz: null, tries: null } }] });
  await e.tick(10);
  assert.ok(form(e));
});

test('quiz: a retry after a lost reply names the same answer, and a changed or a next answer is a new one', async () => {
  for (const [me, status] of [[member, 200], [guest, 201]]) {
    const e = env(me, { quiz: 1 }, { fails: 2, own: [[200, { on: true, passed: false }]], sent: [status, { ok: true, confirm: 'Cảm ơn', quiz: { on: true, passed: true, status: 'passed' } }] });
    await e.tick(10);
    const send = async () => { form(e).fire('submit', { preventDefault() {} }); await e.tick(10); };
    const bodies = () => e.posts.filter((p) => p.url.includes('form-submit')).map((p) => JSON.parse(p.init.body));
    await send();
    assert.match(seen(e.root), /Không gửi được/);
    await send();
    const pick = all(e.root, (n) => n.tagName === 'INPUT' && n.type === 'radio')[0];
    pick.checked = true;
    pick.fire('change', { target: pick });
    await send();
    assert.match(seen(e.root), /Kết quả: Đạt/);
    byKey(e.root, 'again').click();
    await send();
    const ids = bodies().map((b) => b.id);
    assert.equal(ids.length, 4);
    for (const id of ids) assert.match(id, /^[A-Za-z0-9_-]{16,64}$/);
    assert.equal(ids[1], ids[0]);
    assert.notEqual(ids[2], ids[0]);
    assert.ok(!ids.slice(0, 3).includes(ids[3]));
    if (me === guest) assert.equal(new Set(bodies().map((b) => b.visit)).size, 1);
  }
});
