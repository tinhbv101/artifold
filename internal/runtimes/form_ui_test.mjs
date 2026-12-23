import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { boot } from './testdata/fakedom.mjs';
import { walk } from './testdata/whiteboard.mjs';

const read = (f) => readFileSync(new URL('./files/' + f, import.meta.url), 'utf8');
const files = ['live@1.js', 'sheet-engine@1.js', 'form-edit@1.js', 'form@1.js'].map(read);
const all = (node, pred) => { const out = []; walk(node, (n) => { if (pred(n)) out.push(n); }); return out; };
const text = (node) => all(node, () => true).map((n) => n.textContent).join(' ');
const SNAP = [
  { coll: 'settings', id: 'form', seq: 1, data: { title: 'Khảo sát', public: 1 } },
  { coll: 'fields', id: 'f1', seq: 1, data: { at: 'a0', type: 'text', label: 'Tên' } },
];

function formEnv(me, opts = {}) {
  const e = boot(files, 'form', opts);
  const sent = [];
  e.window.parent = { postMessage: (m) => sent.push(m) };
  e.streams[0].emit('hello', { seq: 1, me, snapshot: SNAP, ...(opts.hello || {}) });
  return { ...e, sent };
}

test('form: only the owner sees the public-answers and close switches', () => {
  const owner = formEnv({ id: 1, name: 'Chủ', canEdit: true, owner: true, client: 'c1' }, { hello: { liveToken: 'lt' } });
  assert.equal(all(owner.root, (n) => n.dataset?.k === 'set-public').length, 1);
  assert.match(text(owner.root), /Đóng biểu mẫu/);
  const editor = formEnv({ id: 2, name: 'Biên tập', canEdit: true, client: 'c2' }, { hello: { liveToken: 'lt' } });
  assert.equal(all(editor.root, (n) => n.dataset?.k === 'set-public').length, 0);
  assert.doesNotMatch(text(editor.root), /Đóng biểu mẫu|Mở lại biểu mẫu/);
});

test('form: an expired public token is renewed through the page and the answers are sent again, not lost', async () => {
  let calls = 0;
  const fetch = async (url) => {
    calls++;
    if (url === '/p/abc/_live/form-submit') return { ok: false, status: 403, json: async () => ({ error: 'liên kết đã hết hạn' }) };
    if (url === '/t/fresh/_live/form-submit') return { ok: true, status: 201, json: async () => ({ ok: true, confirm: 'Cảm ơn!' }) };
    return { ok: true, status: 200, json: async () => ({}) };
  };
  const e = formEnv({ id: 0, name: '', canEdit: false, client: 'p1' }, { fetch });
  const [input] = all(e.root, (n) => n.tagName === 'INPUT' && n.dataset?.k === 'f1');
  input.value = 'An';
  input.fire('input', { target: input });
  const [form] = all(e.root, (n) => n.tagName === 'FORM');
  form.fire('submit', { preventDefault() {} });
  await e.tick(10);
  const ask = e.sent.find((m) => m.k === 'form-token');
  assert.ok(ask, 'asked the page for a fresh token');
  e.emit('message', { source: e.window.parent, data: { k: 'form-token', n: ask.n, url: 'https://content.example.test/t/fresh/index.html' } });
  await e.tick(10);
  const body = JSON.parse(e.posts.find((p) => p.url === '/t/fresh/_live/form-submit').init.body);
  assert.deepEqual(body.answers, { f1: 'An' });
  assert.match(text(e.root), /Cảm ơn!/);
});

test('form: typed answers tell the page not to reload the frame until they are sent', async () => {
  const fetch = async () => ({ ok: true, status: 201, json: async () => ({ ok: true }) });
  const e = formEnv({ id: 0, name: '', canEdit: false, client: 'p1' }, { fetch });
  const [input] = all(e.root, (n) => n.tagName === 'INPUT' && n.dataset?.k === 'f1');
  input.value = 'An';
  input.fire('input', { target: input });
  assert.deepEqual(JSON.parse(JSON.stringify(e.sent.filter((m) => m.k === 'form-dirty').at(-1))), { k: 'form-dirty', on: true });
  const [form] = all(e.root, (n) => n.tagName === 'FORM');
  form.fire('submit', { preventDefault() {} });
  await e.tick(10);
  assert.deepEqual(JSON.parse(JSON.stringify(e.sent.filter((m) => m.k === 'form-dirty').at(-1))), { k: 'form-dirty', on: false });
});

test('form: with approval steps the owner cannot open public answers and the sender is told where to follow the request', async () => {
  const snapshot = [{ coll: 'settings', id: 'form', seq: 1, data: { title: 'Khảo sát' } }, SNAP[1], { coll: 'sys', id: 'form', seq: 1, data: { steps: 2 } }];
  const fetch = async () => ({ ok: true, status: 201, json: async () => ({ ok: true, confirm: 'Cảm ơn!', approval: 7 }) });
  const owner = formEnv({ id: 1, name: 'Chủ', canEdit: true, owner: true, client: 'c1' }, { hello: { liveToken: 'lt', snapshot } });
  const [box] = all(owner.root, (n) => n.dataset?.k === 'set-public');
  assert.equal(box.disabled, true);
  assert.match(text(owner.root), /tắt vì biểu mẫu có bước duyệt/);

  const e = formEnv({ id: 2, name: 'An', canEdit: false, client: 'c2' }, { fetch, hello: { liveToken: 'lt', snapshot } });
  assert.match(text(e.root), /sẽ được gửi đi duyệt/);
  const [input] = all(e.root, (n) => n.tagName === 'INPUT' && n.dataset?.k === 'f1');
  input.value = 'An';
  input.fire('input', { target: input });
  const [form] = all(e.root, (n) => n.tagName === 'FORM');
  form.fire('submit', { preventDefault() {} });
  await e.tick(10);
  assert.match(text(e.root), /Yêu cầu của tôi/);
});

test('form: without approval steps nothing about approval is shown', async () => {
  const fetch = async () => ({ ok: true, status: 201, json: async () => ({ ok: true, confirm: 'Cảm ơn!' }) });
  const e = formEnv({ id: 1, name: 'Chủ', canEdit: false, client: 'c1' }, { fetch, hello: { liveToken: 'lt' } });
  const [input] = all(e.root, (n) => n.tagName === 'INPUT' && n.dataset?.k === 'f1');
  input.value = 'An';
  input.fire('input', { target: input });
  all(e.root, (n) => n.tagName === 'FORM')[0].fire('submit', { preventDefault() {} });
  await e.tick(10);
  assert.match(text(e.root), /Cảm ơn!/);
  assert.doesNotMatch(text(e.root), /duyệt/);
});
