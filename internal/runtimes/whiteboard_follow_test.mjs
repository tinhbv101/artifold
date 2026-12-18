import { test } from 'node:test';
import assert from 'node:assert/strict';
import { bootBoard, hello, walk, moduleSrc, EDITOR, VIEWER } from './testdata/whiteboard.mjs';

const LEAD = { client: 'c2', by: { id: 2, name: 'Bình', color: '#4f7f3a' } };
const all = (node, pred) => { const out = []; walk(node, (n) => { if (pred(n)) out.push(n); }); return out; };
const avatar = (env, client) => all(env.root, (n) => n.cls?.has('wb-avatar') && n.dataset.client === client)[0];
const presence = (env, p) => env.streams.at(-1).emit('presence', p);
const sent = (env) => env.posts.filter((p) => p.url.endsWith('/presence')).map((p) => JSON.parse(p.init.body));
const esc = (env) => env.emitDoc('keydown', { key: 'Escape', target: null, preventDefault() {} });

function board(me = EDITOR) {
  const env = bootBoard([moduleSrc('follow')]);
  hello(env, {}, me);
  Object.assign(env.board.view, { x: 0, y: 0, z: 1 });
  return env;
}

async function following(env) {
  presence(env, { ...LEAD, cursor: null, selection: [], view: { x: 500, y: 300, z: 2 } });
  avatar(env, 'c2').fire('click', {});
  await env.tick(50);
}

test('follow: clicking an avatar centres my view on the leader\'s view and keeps following it', async () => {
  const env = board();
  presence(env, { ...LEAD, cursor: null, selection: [], view: { x: 500, y: 300, z: 2 } });
  const av = avatar(env, 'c2');
  assert.ok(av, 'peer avatar carries its client');
  assert.equal(av.attrs.role, 'button');
  assert.equal(av.attrs['aria-label'], 'Theo dõi Bình');
  av.fire('click', {});
  await env.tick(50);
  assert.deepEqual([env.board.view.x, env.board.view.y, env.board.view.z], [400 - 1000, 300 - 600, 2]);
  presence(env, { ...LEAD, cursor: null, selection: [], view: { x: 100, y: 50, z: 1 } });
  await env.tick(50);
  assert.deepEqual([env.board.view.x, env.board.view.y, env.board.view.z], [300, 250, 1]);
  assert.equal(env.find('wb-follow-bar').hidden, false);
  await env.tick(1000);
  assert.equal(sent(env).at(-1).view.follow, 'c2');
});

test('follow: the leader\'s zoom is clamped to the board range before centring', async () => {
  const env = board();
  presence(env, { ...LEAD, cursor: null, selection: [], view: { x: 0, y: 0, z: 0.02 } });
  avatar(env, 'c2').fire('click', {});
  await env.tick(50);
  assert.deepEqual([env.board.view.x, env.board.view.y, env.board.view.z], [400, 300, 0.1]);
  presence(env, { ...LEAD, cursor: null, selection: [], view: { x: 10, y: 0, z: 0.02 } });
  await env.tick(50);
  assert.equal(env.board.view.x, 399, 'still following');
});

test('follow: my own pan stops following', async () => {
  const env = board();
  await following(env);
  env.root.fire('wheel', { deltaX: 40, deltaY: 0, preventDefault() {}, target: null });
  await env.tick(50);
  presence(env, { ...LEAD, cursor: null, selection: [], view: { x: 0, y: 0, z: 1 } });
  await env.tick(50);
  assert.equal(env.board.view.x, -600 - 40);
  assert.equal(env.find('wb-follow-bar').hidden, true);
});

test('follow: Escape stops following, and the leader leaving stops it too', async () => {
  const env = board();
  await following(env);
  esc(env);
  presence(env, { ...LEAD, cursor: null, selection: [], view: { x: 0, y: 0, z: 1 } });
  await env.tick(50);
  assert.equal(env.board.view.x, -600);
  await following(env);
  presence(env, { client: 'c2', gone: true });
  assert.equal(env.find('wb-follow-bar').hidden, true);
});

test('follow: the leader sees "đang được theo dõi" while someone follows them', async () => {
  const env = board();
  const pill = () => env.find('wb-followed');
  assert.equal(pill().hidden, true);
  presence(env, { client: 'c3', by: { id: 3, name: 'Chi' }, cursor: null, selection: [], view: { x: 0, y: 0, z: 1, follow: 'c1' } });
  assert.equal(pill().hidden, false);
  assert.match(pill().textContent, /đang được theo dõi/i);
  presence(env, { client: 'c3', by: { id: 3, name: 'Chi' }, cursor: null, selection: [], view: { x: 0, y: 0, z: 1 } });
  assert.equal(pill().hidden, true);
});

test('follow: a read-only viewer sends only its view and can follow', async () => {
  const env = board(VIEWER);
  Object.assign(env.board.view, { x: -100, y: 0, z: 1 });
  env.root.fire('wheel', { deltaX: 0, deltaY: 20, preventDefault() {}, target: null });
  await env.tick(1500);
  const body = sent(env).at(-1);
  assert.deepEqual(Object.keys(body).sort(), ['client', 'view']);
  assert.deepEqual(body.view, { x: 500, y: 320, z: 1 });
  await following(env);
  assert.equal(env.board.view.z, 2);
});

test('follow: a final render shows no follow UI', () => {
  const env = bootBoard([moduleSrc('follow')]);
  hello(env, {}, VIEWER, { final: true });
  assert.equal(env.find('wb-follow-bar').hidden, true);
  assert.equal(env.find('wb-followed').hidden, true);
});
