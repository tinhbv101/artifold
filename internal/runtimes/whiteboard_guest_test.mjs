import { test } from 'node:test';
import assert from 'node:assert/strict';
import { bootBoard, walk, moduleSrc, EDITOR, VIEWER } from './testdata/whiteboard.mjs';

const all = (node, pred) => { const out = []; walk(node, (n) => { if (pred(n)) out.push(n); }); return out; };
const byCls = (env, cls) => all(env.root, (n) => n.cls?.has(cls));
const byLabel = (env, label) => all(env.root, (n) => n.tagName === 'BUTTON' && n.attrs?.['aria-label'] === label);
const click = (n) => n.fire('click', { preventDefault() {}, stopPropagation() {} });
const pinFor = (env, id) => byCls(env, 'wb-cpin').find((p) => p.dataset.id === id);
const textOf = (n) => { let s = ''; walk(n, (k) => { s += ' ' + (k.kids?.length ? '' : k.textContent); }); return s; };
const guestPosts = (env) => env.posts.filter((p) => p.url.endsWith('/_live/guest-comments') && p.init?.method === 'POST').map((p) => JSON.parse(p.init.body));

const G1 = { x: 100, y: 80, text: 'Khách hỏi', by: 'An', uid: 0, at: 100, guest: 1 };
const M1 = { x: 300, y: 80, text: 'Nội bộ', by: 'Bình', uid: 2, at: 50 };

function guestBoard(list) {
  const fetch = async (url, init) => (url.endsWith('/_live/guest-comments') && !init?.method
    ? { ok: true, status: 200, json: async () => ({ comments: Object.entries(list).map(([id, data]) => ({ id, data })) }) }
    : { ok: true, status: 201, json: async () => ({ id: 'gnew' }) });
  const env = bootBoard([moduleSrc('comments')], { fetch });
  env.streams.at(-1).emit('hello', { seq: 1, me: VIEWER, snapshot: [] });
  return env;
}

test('guest comments: a public viewer sees guest threads and replies under a display name', async () => {
  const env = guestBoard({ g1: G1 });
  await env.tick(10);
  assert.ok(pinFor(env, 'g1'), 'guest thread pinned');
  assert.equal(byCls(env, 'wb-cbtn')[0].hidden, false);
  click(pinFor(env, 'g1'));
  const pop = byCls(env, 'wb-cpop')[0];
  assert.match(textOf(pop), /An · Khách/);
  assert.equal(byLabel(env, 'Xong').length, 0, 'guests cannot resolve');
  assert.equal(byLabel(env, 'Xoá').length, 0, 'guests cannot delete');
  byCls(env, 'wb-cname')[0].value = 'Chi';
  byCls(env, 'wb-cinput')[0].value = 'Tôi cũng thắc mắc';
  click(byLabel(env, 'Trả lời')[0]);
  await env.tick(10);
  assert.deepEqual(guestPosts(env), [{ name: 'Chi', text: 'Tôi cũng thắc mắc', parent: 'g1' }]);
});

test('guest comments: a guest starts a thread at the view centre; no name refuses to send', async () => {
  const env = guestBoard({});
  await env.tick(10);
  Object.assign(env.board.view, { x: 0, y: 0, z: 1 });
  click(byLabel(env, 'Bình luận mới')[0]);
  byCls(env, 'wb-cinput')[0].value = 'Góp ý';
  click(byLabel(env, 'Gửi')[0]);
  await env.tick(10);
  assert.equal(guestPosts(env).length, 0, 'name is required');
  byCls(env, 'wb-cname')[0].value = 'An';
  click(byLabel(env, 'Gửi')[0]);
  await env.tick(10);
  const [body] = guestPosts(env);
  assert.equal(body.name, 'An');
  assert.equal(body.text, 'Góp ý');
  assert.ok(Number.isFinite(body.x) && Number.isFinite(body.y));
});

test('guest comments: off when the link does not take guest comments', async () => {
  const env = bootBoard([moduleSrc('comments')], { fetch: async () => ({ ok: false, status: 403, json: async () => ({}) }) });
  env.streams.at(-1).emit('hello', { seq: 1, me: VIEWER, snapshot: [] });
  await env.tick(10);
  assert.equal(byCls(env, 'wb-cbtn')[0].hidden, true);
  assert.equal(byLabel(env, 'Bình luận mới').length === 0 || byLabel(env, 'Bình luận mới')[0].hidden, true);
});

test('guest comments: members see the Khách mark and editors may delete a guest comment but not edit it', async () => {
  const env = bootBoard([moduleSrc('comments')]);
  env.streams.at(-1).emit('hello', { seq: 1, me: EDITOR, liveToken: 'tok',
    snapshot: [{ coll: 'comments', id: 'g1', data: G1 }, { coll: 'comments', id: 'm1', data: M1 }] });
  click(pinFor(env, 'g1'));
  assert.match(textOf(byCls(env, 'wb-cpop')[0]), /An · Khách/);
  assert.equal(byLabel(env, 'Sửa').length, 0);
  click(byLabel(env, 'Xoá')[0]);
  click(byLabel(env, 'Xoá thật?')[0]);
  await env.tick(200);
  const ops = env.posts.filter((p) => p.url.endsWith('/ops')).flatMap((p) => JSON.parse(p.init.body).ops);
  assert.deepEqual(ops, [{ op: 'patch', coll: 'comments', id: 'g1', fields: { gone: 1 } }]);
  assert.equal(env.posts.some((p) => p.url.endsWith('/guest-comments')), false, 'members never call the guest route');
});

test('AI replies: editors may delete an AI reply but not edit it', async () => {
  const env = bootBoard([moduleSrc('comments')]);
  const AI = { parent: 'm1', text: 'Trả lời của AI', by: 'AI (Bình)', uid: 0, at: 60 };
  env.streams.at(-1).emit('hello', { seq: 1, me: EDITOR, liveToken: 'tok',
    snapshot: [{ coll: 'comments', id: 'm1', data: { ...M1, uid: 99 } }, { coll: 'comments', id: 'ai1', data: AI }] });
  click(pinFor(env, 'm1'));
  assert.match(textOf(byCls(env, 'wb-cpop')[0]), /AI \(Bình\)/);
  assert.equal(byLabel(env, 'Sửa').length, 0);
  assert.equal(byLabel(env, 'Xoá').length, 1);
  click(byLabel(env, 'Xoá')[0]);
  click(byLabel(env, 'Xoá thật?')[0]);
  await env.tick(200);
  const ops = env.posts.filter((p) => p.url.endsWith('/ops')).flatMap((p) => JSON.parse(p.init.body).ops);
  assert.deepEqual(ops, [{ op: 'patch', coll: 'comments', id: 'ai1', fields: { gone: 1 } }]);
});
