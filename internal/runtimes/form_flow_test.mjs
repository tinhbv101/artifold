import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { boot } from './testdata/fakedom.mjs';
import { walk } from './testdata/whiteboard.mjs';

const read = (f) => readFileSync(new URL('./files/' + f, import.meta.url), 'utf8');
const files = ['live@1.js', 'sheet-engine@1.js', 'form-edit@1.js', 'form@1.js'].map(read);
const plain = (v) => JSON.parse(JSON.stringify(v));
const all = (node, pred) => { const out = []; walk(node, (n) => { if (pred(n)) out.push(n); }); return out; };
const byKey = (node, k) => all(node, (n) => n.dataset?.k === k)[0];
const seen = (node) => { if (node.hidden) return ''; return [node.textContent, ...(node.kids || []).map(seen)].join(' '); };
const F = boot(files, 'form').window.FormEdit;
const ID = '0123456789abcdef0123456789abcdef';
const guest = { id: 0, name: '', canEdit: false, client: 'p1' };

class FakeFormData {
  constructor() { this.parts = []; }
  append(...a) { this.parts.push(a); }
}

function env(me, fields, opts = {}) {
  const e = boot(files, 'form', opts);
  e.window.parent = { postMessage() {} };
  e.context.FormData = FakeFormData;
  e.context.confirm = () => true;
  const ks = 'abcdefghij';
  const snapshot = [{ coll: 'settings', id: 'form', seq: 1, data: { title: 'T', public: 1, ...(opts.settings || {}) } },
    ...Object.entries(fields).map(([id, d], i) => ({ coll: 'fields', id, seq: 1, data: { at: 'a' + ks[i], label: id.toUpperCase(), ...d } }))];
  e.streams[0].emit('hello', { seq: 1, me, snapshot, ...(opts.hello || {}) });
  return e;
}
const type = (e, id, v) => { const el = byKey(e.root, id); el.value = v; el.fire('input', { target: el }); };
const submit = (e) => all(e.root, (n) => n.tagName === 'FORM')[0].fire('submit', { preventDefault() {} });

test('a page is a heading for whoever does not know pages', () => {
  assert.deepEqual(plain(F.typeOps({ id: 'q', type: 'choice', required: 1, options: ['A'], show: { if: [] } }, 'page'))[0].fields,
    { type: 'heading', options: null, required: null, page: 1, show: null });
  assert.deepEqual(plain(F.typeOps({ id: 'q', type: 'heading', page: 1 }, 'text'))[0].fields, { type: 'text', page: null });
  assert.deepEqual(plain(F.typeOps({ id: 'q', type: 'file', kinds: ['pdf'] }, 'text'))[0].fields, { type: 'text', kinds: null });
  assert.equal(F.kindOf({ type: 'heading', page: 1 }), 'page');
  assert.equal(F.kindOf({ type: 'heading' }), 'heading');
});

test('renaming an option renames it in the conditions that use it', () => {
  const show = { if: [{ q: 'a', op: 'is', v: 'Có' }, { q: 'b', op: 'is', v: 'Có' }] };
  const ops = F.renameOptionOps([{ id: 'a', type: 'choice' }, { id: 'c', show }, { id: 'd' }], 'a', 'Có', 'Đúng');
  assert.deepEqual(plain(ops), [{ op: 'patch', coll: 'fields', id: 'c', fields: { show: { if: [{ q: 'a', op: 'is', v: 'Đúng' }, { q: 'b', op: 'is', v: 'Có' }] } } }]);
});

test('a question appears once its condition holds, keeps its text while hidden and is not sent then', async () => {
  const e = env(guest, { a: { type: 'text' }, b: { type: 'text', required: 1, show: { if: [{ q: 'a', op: 'is', v: 'có' }] } } },
    { fetch: async () => ({ ok: true, status: 201, json: async () => ({ ok: true }) }) });
  assert.doesNotMatch(seen(e.root), /\bB\b/);
  type(e, 'a', 'Có');
  assert.match(seen(e.root), /\bB\b/);
  type(e, 'b', 'chữ đã gõ');
  type(e, 'a', 'không');
  assert.doesNotMatch(seen(e.root), /\bB\b/);
  type(e, 'a', 'có');
  assert.equal(byKey(e.root, 'b').value, 'chữ đã gõ');
  type(e, 'a', 'không');
  submit(e);
  await e.tick(10);
  assert.deepEqual(JSON.parse(e.posts.find((p) => p.url.endsWith('form-submit')).init.body).answers, { a: 'không' });
});

const PAGED = { a: { type: 'text', required: 1 }, p2: { type: 'heading', page: 1 }, b: { type: 'text', show: { if: [{ q: 'a', op: 'is', v: 'x' }] } },
  p3: { type: 'heading', page: 1 }, c: { type: 'text' } };

test('pages check themselves, skip what is hidden, and the browser goes back with the answers kept', () => {
  const e = env(guest, PAGED);
  const click = (k) => byKey(e.root, k).fire('click', {});
  assert.match(seen(e.root), /Trang 1 \/ 2/);
  click('next');
  assert.match(seen(e.root), /Câu này bắt buộc/);
  assert.match(seen(e.root), /Trang 1 \/ 2/);
  type(e, 'a', 'y');
  click('next');
  assert.match(seen(e.root), /Trang 2 \/ 2/);
  assert.match(seen(e.root), /P3/);
  type(e, 'c', 'nháp');
  e.emit('popstate', { state: null });
  assert.match(seen(e.root), /Trang 1 \/ 2/);
  assert.equal(byKey(e.root, 'a').value, 'y');
  type(e, 'a', 'x');
  assert.match(seen(e.root), /Trang 1 \/ 3/);
  submit(e);
  assert.match(seen(e.root), /P2/);
  click('next');
  assert.equal(byKey(e.root, 'c').value, 'nháp');
  click('back');
  assert.match(seen(e.root), /P2/);
});

test('sending from the last page returns to the first page with a mistake', async () => {
  const e = env(guest, { a: { type: 'text' }, p2: { type: 'heading', page: 1 }, c: { type: 'text' } },
    { fetch: async () => ({ ok: false, status: 400, json: async () => ({ error: 'x', fields: { a: 'Sai rồi' } }) }) });
  byKey(e.root, 'next').fire('click', {});
  submit(e);
  await e.tick(10);
  assert.match(seen(e.root), /Trang 1 \/ 2/);
  assert.match(seen(e.root), /Sai rồi/);
});

test('a printed or saved copy shows every page and question', () => {
  const e = env(guest, PAGED, { hello: { final: true } });
  for (const k of ['a', 'b', 'c']) assert.ok(byKey(e.root, k) && !byKey(e.root, k).parentNode.hidden, k);
});

test('files are sent as they are chosen, named by the server, and travel as ids', async () => {
  const fetch = async (url) => (url.includes('form-file?') ? { ok: true, status: 201, json: async () => ({ id: ID, name: 'cv.pdf', size: 3 }) }
    : { ok: true, status: 201, json: async () => ({ ok: true }) });
  const e = env(guest, { cv: { type: 'file', required: 1, kinds: ['pdf'] } }, { fetch, settings: { files: 1 } });
  const input = byKey(e.root, 'cv');
  assert.equal(input.accept, '.pdf');
  input.files = [{ name: 'cv.pdf', size: 3 }];
  input.fire('change', {});
  submit(e);
  assert.match(seen(e.root), /đợi tệp gửi xong/);
  assert.ok(!e.posts.some((p) => p.url.endsWith('form-submit')));
  await e.tick(10);
  const up = e.posts.find((p) => p.url.includes('form-file?field=cv'));
  assert.deepEqual(up.init.body.parts.map((p) => p[0]), ['visit', 'file']);
  submit(e);
  await e.tick(10);
  const body = JSON.parse(e.posts.find((p) => p.url.endsWith('form-submit')).init.body);
  assert.deepEqual(body.answers, { cv: [ID] });
  assert.match(body.visit, /^[A-Za-z0-9_-]{32,64}$/);
  assert.equal(body.visit, up.init.body.parts[0][1]);
});

test('several files go up one after the other, and a removed one does not hold up the rest', async () => {
  let now = 0, most = 0;
  const waiting = [];
  const fetch = (url, init) => {
    if (!url.includes('form-file?')) return Promise.resolve({ ok: true, status: 200, json: async () => ({ ok: true }) });
    if (init.signal.aborted) return Promise.reject(new Error('aborted'));
    most = Math.max(most, ++now);
    return new Promise((done) => waiting.push(() => { now--; done({ ok: true, status: 201, json: async () => ({ id: ID, name: 'x.pdf', size: 3 }) }); }));
  };
  const e = env(guest, { cv: { type: 'file' } }, { fetch, settings: { files: 1 } });
  const input = byKey(e.root, 'cv');
  input.files = ['a.pdf', 'b.pdf', 'c.pdf'].map((name) => ({ name, size: 3 }));
  input.fire('change', {});
  await e.tick(10);
  assert.equal(waiting.length, 1);
  all(e.root, (n) => n.dataset?.k?.startsWith('cv:rm') && !n.gone)[1].fire('click', {});
  waiting[0]();
  await e.tick(10);
  waiting[1]();
  await e.tick(10);
  assert.equal(most, 1);
  assert.equal(waiting.length, 2);
  assert.equal(seen(e.root).match(/Đã tải lên/g).length, 2);
});

test('a refused, too large or removed file is not sent', async () => {
  const fetch = async (url) => (url.includes('form-file?') ? { ok: false, status: 400, json: async () => ({ error: 'câu hỏi này không nhận loại tệp đó' }) }
    : { ok: true, status: 200, json: async () => ({ ok: true }) });
  const e = env(guest, { cv: { type: 'file' } }, { fetch, settings: { files: 1 } });
  const input = byKey(e.root, 'cv');
  input.files = [{ name: 'to.pdf', size: 11 << 20 }, { name: 'a.exe', size: 3 }];
  input.fire('change', {});
  await e.tick(10);
  assert.match(seen(e.root), /tối đa 10 MB/);
  assert.match(seen(e.root), /không nhận loại tệp đó/);
  assert.equal(e.posts.filter((p) => p.url.includes('form-file?')).length, 1);
  submit(e);
  await e.tick(10);
  assert.ok(!e.posts.some((p) => p.url.endsWith('form-submit')));
  for (let i = 0; i < 2; i++) all(e.root, (n) => n.dataset?.k?.startsWith('cv:rm') && !n.gone)[0].fire('click', {});
  submit(e);
  await e.tick(10);
  assert.deepEqual(JSON.parse(e.posts.find((p) => p.url.endsWith('form-submit')).init.body).answers, {});
});

test('visitors are not asked for files until the owner allows it', () => {
  const fields = { a: { type: 'text' }, cv: { type: 'file', required: 1 } };
  assert.doesNotMatch(seen(env(guest, fields).root), /\bCV\b/);
  assert.match(seen(env(guest, fields, { settings: { files: 1 } }).root), /\bCV\b/);
  const owner = { id: 1, name: 'Chủ', canEdit: true, owner: true, client: 'c1' };
  assert.ok(byKey(env(owner, fields, { hello: { liveToken: 'lt' } }).root, 'set-files'));
  assert.equal(byKey(env(owner, { a: { type: 'text' } }, { hello: { liveToken: 'lt' } }).root, 'set-files'), undefined);
});

test('the editor saves a condition only when it is complete', async () => {
  const owner = { id: 1, name: 'Chủ', canEdit: true, owner: true, client: 'c1' };
  const e = env(owner, { a: { type: 'text' }, b: { type: 'text' } }, { hello: { liveToken: 'lt' } });
  const saved = async () => {
    await e.tick(1000);
    const ops = e.posts.splice(0).filter((p) => p.url.endsWith('/_live/ops')).flatMap((p) => JSON.parse(p.init.body).ops);
    if (ops.length) e.streams[0].emit('batch', { seq: ++saved.seq, ops });
    return ops.map((o) => o.fields.show);
  };
  saved.seq = 1;
  assert.equal(byKey(e.root, 'a:cond-add'), undefined);
  byKey(e.root, 'b:cond-add').fire('click', {});
  assert.deepEqual(await saved(), []);
  assert.match(seen(e.root), /chưa có tác dụng/);
  const v = byKey(e.root, 'b:cond0:v');
  v.value = 'có';
  v.fire('change', {});
  assert.deepEqual(await saved(), [{ if: [{ q: 'a', op: 'is', v: 'có' }] }]);
  assert.doesNotMatch(seen(e.root), /chưa có tác dụng/);
  const op = byKey(e.root, 'b:cond0:op');
  op.value = 'set';
  op.fire('change', {});
  assert.deepEqual(await saved(), [{ if: [{ q: 'a', op: 'set' }] }]);
  assert.equal(byKey(e.root, 'b:cond0:v'), undefined);
  byKey(e.root, 'b:cond0:rm').fire('click', {});
  assert.deepEqual(await saved(), [null]);
  assert.equal(byKey(e.root, 'b:cond0:q'), undefined);
});
