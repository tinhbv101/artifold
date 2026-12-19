import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { boot } from './testdata/fakedom.mjs';

const read = (f) => readFileSync(new URL('./files/' + f, import.meta.url), 'utf8');
const files = ['live@1.js', 'design-edit@1.js', 'design-comments@1.js', 'design-text@1.js', 'design@1.js'].map(read);
const walk = (n, fn) => { fn(n); for (const k of n.children || n.kids || []) walk(k, fn); };
const all = (root, pred) => { const out = []; walk(root, (n) => { if (pred(n)) out.push(n); }); return out; };
const buttons = (t, text) => all(t.root, (n) => n.tagName === 'BUTTON' && n.textContent === text);
const textOf = (n) => { let s = ''; walk(n, (k) => { s += ' ' + ((k.children || k.kids || []).length ? '' : k.textContent); }); return s; };
const guestPosts = (t) => t.posts.filter((p) => p.url.endsWith('/_live/guest-comments') && p.init?.method === 'POST').map((p) => JSON.parse(p.init.body));

const AB = { coll: 'artboards', id: 'a', seq: 1, data: { name: 'Trang chủ', kind: 'web', x: 0, y: 0, w: 1440, h: 900 } };
const HT = { coll: 'html', id: 'a', seq: 2, data: { html: '<h1>Hi</h1>' } };
const G1 = { board: 'a', x: 0.5, y: 0.5, text: 'Khách hỏi', by: 'An', uid: 0, at: 100, guest: 1 };
const M1 = { board: 'a', x: 0.2, y: 0.2, text: 'Nội bộ', by: 'Bình', uid: 2, at: 50 };
const PUB = { id: 0, name: '', canEdit: false, client: 'r1' };
const ED = { id: 1, name: 'An', canEdit: true, client: 'e1' };

function guestDesign(list) {
  const fetch = async (url, init) => (url.endsWith('/_live/guest-comments') && !init?.method
    ? { ok: true, status: 200, json: async () => ({ comments: Object.entries(list).map(([id, data]) => ({ id, data })) }) }
    : { ok: true, status: 201, json: async () => ({ id: 'gnew' }) });
  const t = boot(files, 'design', { fetch });
  Object.defineProperty(Object.getPrototypeOf(t.root), 'isConnected', { configurable: true, get() { return this.tagName === 'TEXTAREA'; } });
  t.streams[0].emit('hello', { seq: 2, me: PUB, snapshot: [AB, HT] });
  return t;
}

test('design guest comments: public viewers list guest threads and reply under a name', async () => {
  const t = guestDesign({ g1: G1 });
  await t.tick(10);
  assert.equal(t.find('dz-cgrp').hidden, false);
  buttons(t, 'Bình luận · 1')[0].fire('click', {});
  const panel = t.find('dz-cpanel');
  assert.equal(panel.hidden, false);
  assert.match(textOf(panel), /An · Khách/);
  assert.equal(buttons(t, 'Xong').length, 0);
  t.find('dz-cname').value = 'Chi';
  buttons(t, 'Trả lời')[0].fire('click', {});
  const ta = all(t.find('dz-clist'), (n) => n.tagName === 'TEXTAREA')[0];
  ta.value = 'Cùng câu hỏi';
  buttons(t, 'Trả lời').at(-1).fire('click', {});
  await t.tick(10);
  assert.deepEqual(guestPosts(t), [{ name: 'Chi', text: 'Cùng câu hỏi', parent: 'g1' }]);
});

test('design guest comments: members see Khách and editors delete but never edit a guest comment', async () => {
  const t = boot(files, 'design');
  t.streams[0].emit('hello', { seq: 3, me: ED, liveToken: 'tok', snapshot: [AB, HT,
    { coll: 'comments', id: 'g1', seq: 3, data: G1 }, { coll: 'comments', id: 'm1', seq: 3, data: M1 }] });
  buttons(t, 'Bình luận · 2')[0].fire('click', {});
  const panel = t.find('dz-cpanel');
  assert.match(textOf(panel), /An · Khách/);
  assert.equal(buttons(t, 'Sửa').length, 0);
  assert.equal(buttons(t, 'Xoá').length, 1);
  assert.equal(t.posts.some((p) => p.url.endsWith('/guest-comments')), false);
});

test('design AI replies: editors may delete an AI reply but not edit it', () => {
  const t = boot(files, 'design');
  const AI = { board: 'a', parent: 'm1', text: 'Trả lời của AI', by: 'AI (Bình)', uid: 0, at: 60 };
  t.streams[0].emit('hello', { seq: 3, me: ED, liveToken: 'tok', snapshot: [AB, HT,
    { coll: 'comments', id: 'm1', seq: 3, data: M1 }, { coll: 'comments', id: 'ai1', seq: 3, data: AI }] });
  buttons(t, 'Bình luận · 1')[0].fire('click', {});
  assert.match(textOf(t.find('dz-cpanel')), /AI \(Bình\)/);
  assert.equal(buttons(t, 'Sửa').length, 0);
  assert.equal(buttons(t, 'Xoá').length, 1);
});
