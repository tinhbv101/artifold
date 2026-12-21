import { test } from 'node:test';
import assert from 'node:assert/strict';
import { bootBoard, walk, moduleSrc, EDITOR } from './testdata/whiteboard.mjs';

const all = (node, pred) => { const out = []; walk(node, (n) => { if (pred(n)) out.push(n); }); return out; };
const byLabel = (env, label) => all(env.root, (n) => n.tagName === 'BUTTON' && n.attrs?.['aria-label'] === label)[0];
const click = (n) => n.fire('click', { preventDefault() {}, stopPropagation() {} });
const key = (env, k) => env.emitDoc('keydown', { key: k, target: null, preventDefault() {} });
const opsSent = (env) => env.posts.filter((p) => p.url.endsWith('/ops')).flatMap((p) => JSON.parse(p.init.body).ops);
const sentViews = (env) => env.posts.filter((p) => p.url.endsWith('/presence')).map((p) => JSON.parse(p.init.body).view).filter(Boolean);
const presence = (env, p) => env.streams.at(-1).emit('presence', p);
const READER = { id: 3, name: 'Chi', color: '#7051a6', canEdit: false, client: 'r3' };
const LEAD = { client: 'c2', by: { id: 2, name: 'Bình', color: '#4f7f3a' }, cursor: null, selection: [] };
const sticky = (x, y, text) => ({ type: 'shape', kind: 'rounded', color: 'yellow', x, y, w: 100, h: 100, text });

const FRAMES = {
  s1: { type: 'container', text: 'Mở đầu', x: 0, y: 0, w: 400, h: 300 },
  s2: { type: 'container', text: 'Vấn đề', x: 1000, y: 0, w: 800, h: 600 },
  f3: { type: 'frame', text: 'Kết', x: 0, y: 2000, w: 400, h: 300 },
  n: sticky(5000, 5000, 'không phải khung'),
};

function board({ elements = FRAMES, meta, me = EDITOR, media, modules = ['follow', 'present'] } = {}) {
  const env = bootBoard(modules.map(moduleSrc), { media });
  const snapshot = [
    ...Object.entries(elements).map(([id, data]) => ({ coll: 'elements', id, data })),
    ...(meta ? [{ coll: 'meta', id: 'board', data: meta }] : []),
  ];
  env.streams.at(-1).emit('hello', { seq: 1, me, liveToken: 'tok', snapshot });
  Object.assign(env.board.view, { x: 0, y: 0, z: 1 });
  return env;
}
const rows = (env) => all(env.find('wb-present-list'), (n) => n.tagName === 'LI').map((li) => li.dataset.id);
const centre = (env, el) => {
  const v = env.board.view;
  return [(el.x + el.w / 2) * v.z + v.x, (el.y + el.h / 2) * v.z + v.y];
};

test('present: the panel lists frames in the saved order, then the rest top to bottom', () => {
  const env = board({ meta: { v: 1, order: [], present: ['s2', 'gone', 'n'] } });
  click(byLabel(env, 'Trình bày bảng'));
  assert.deepEqual(rows(env), ['s2', 's1', 'f3']);
});

test('present: an editor reorders frames and the order is saved in the board meta', async () => {
  const env = board({ meta: { v: 1, order: ['s1', 's2', 'f3', 'n'] } });
  click(byLabel(env, 'Trình bày bảng'));
  click(byLabel(env, 'Chuyển Vấn đề lên'));
  assert.deepEqual(rows(env), ['s2', 's1', 'f3']);
  await env.tick(300);
  const op = opsSent(env).find((o) => o.coll === 'meta');
  assert.deepEqual(op.fields.present, ['s2', 's1', 'f3']);
  assert.equal(op.fields.order, undefined);
});

test('present: viewers cannot reorder but can present', () => {
  const env = board({ me: READER });
  click(byLabel(env, 'Trình bày bảng'));
  assert.equal(byLabel(env, 'Chuyển Vấn đề lên'), undefined);
  click(byLabel(env, 'Bắt đầu trình bày'));
  assert.ok(env.root.cls.has('wb-presenting'));
});

test('present: stepping moves the camera smoothly to fit each frame; arrows step, Escape ends', async () => {
  const env = board();
  click(byLabel(env, 'Trình bày bảng'));
  click(byLabel(env, 'Bắt đầu trình bày'));
  assert.ok(env.root.cls.has('wb-presenting'));
  await env.tick(1000);
  const [cx, cy] = centre(env, FRAMES.s1);
  assert.ok(Math.abs(cx - 400) < 20 && Math.abs(cy - 300) < 20, `s1 centred: ${cx},${cy}`);
  const z1 = env.board.view.z;
  assert.ok(z1 > 1 && z1 <= 2, `zoomed to fit: ${z1}`);
  assert.match(env.find('wb-present-pos').textContent, /^1\/3 · Mở đầu$/);

  key(env, 'ArrowRight');
  await env.tick(100);
  const mid = env.board.view;
  const [mx] = centre(env, FRAMES.s2);
  assert.ok(Math.abs(mx - 400) > 20, 'still travelling after 100 ms');
  assert.ok(mid.z !== z1 || mid.x !== 0, 'camera moved');
  await env.tick(1000);
  const [sx, sy] = centre(env, FRAMES.s2);
  assert.ok(Math.abs(sx - 400) < 20 && Math.abs(sy - 300) < 20, `s2 centred: ${sx},${sy}`);
  assert.match(env.find('wb-present-pos').textContent, /^2\/3/);

  key(env, 'ArrowLeft');
  await env.tick(1000);
  assert.match(env.find('wb-present-pos').textContent, /^1\/3/);
  key(env, 'ArrowLeft');
  assert.match(env.find('wb-present-pos').textContent, /^1\/3/, 'stays on the first frame');

  key(env, 'Escape');
  assert.equal(env.root.cls.has('wb-presenting'), false);
  assert.equal(env.find('wb-present-bar').hidden, true);
});

test('present: with reduced motion the camera jumps to the frame at once', async () => {
  const env = board({ media: (q) => q.includes('prefers-reduced-motion') });
  click(byLabel(env, 'Trình bày bảng'));
  click(byLabel(env, 'Bắt đầu trình bày'));
  key(env, 'ArrowRight');
  await env.tick(0);
  const [sx, sy] = centre(env, FRAMES.s2);
  assert.ok(Math.abs(sx - 400) < 20 && Math.abs(sy - 300) < 20, `s2 centred at once: ${sx},${sy}`);
});

test('present: the presenter announces the current frame in their view presence', async () => {
  const env = board();
  click(byLabel(env, 'Trình bày bảng'));
  click(byLabel(env, 'Bắt đầu trình bày'));
  await env.tick(1500);
  assert.equal(sentViews(env).at(-1).artboard, 's1');
  key(env, 'ArrowRight');
  await env.tick(1500);
  assert.equal(sentViews(env).at(-1).artboard, 's2');
  key(env, 'Escape');
  await env.tick(1500);
  assert.equal(sentViews(env).at(-1).artboard, undefined);
});

test('present: viewers follow a presenter automatically, can opt out and rejoin', async () => {
  const env = board({ me: READER });
  presence(env, { ...LEAD, view: { x: 200, y: 150, z: 2, artboard: 's1' } });
  await env.tick(50);
  assert.deepEqual([env.board.view.x, env.board.view.y, env.board.view.z], [0, 0, 2]);
  assert.equal(env.find('wb-follow-bar').hidden, false);

  key(env, 'Escape');
  presence(env, { ...LEAD, view: { x: 1400, y: 300, z: 1, artboard: 's2' } });
  await env.tick(50);
  assert.deepEqual([env.board.view.x, env.board.view.y], [0, 0], 'opted out stays put');
  const join = env.find('wb-present-join');
  assert.equal(join.hidden, false);
  assert.match(all(join, () => true).map((n) => n.textContent || '').join('|'), /Bình đang trình bày/);

  click(byLabel(env, 'Theo dõi người trình bày'));
  await env.tick(50);
  assert.deepEqual([env.board.view.x, env.board.view.y, env.board.view.z], [400 - 1400, 300 - 300, 1]);
  assert.equal(join.hidden, true);

  presence(env, { ...LEAD, view: { x: 0, y: 0, z: 1 } });
  await env.tick(50);
  assert.equal(env.find('wb-follow-bar').hidden, true, 'presentation over: following stops');
  presence(env, { ...LEAD, view: { x: 200, y: 150, z: 2, artboard: 's1' } });
  await env.tick(50);
  assert.equal(env.find('wb-follow-bar').hidden, false, 'a new presentation is followed again');
});

test('present: the UI hides itself on a final render', () => {
  const env = bootBoard([moduleSrc('follow'), moduleSrc('present')]);
  env.streams.at(-1).emit('hello', { seq: 1, me: EDITOR, final: true, snapshot: [] });
  assert.equal(byLabel(env, 'Trình bày bảng').hidden, true);
});

function aiBoard(reply) {
  const env = board({ elements: { a: sticky(0, 0, 'Chậm'), b: sticky(200, 0, 'Lỗi đăng nhập'), c: sticky(400, 0, 'Tải lâu'), d: sticky(600, 0, 'Quên mật khẩu') } });
  const asks = [];
  env.window.AIBridge = {
    on: true,
    onChange(fn) { fn(true); return () => {}; },
    ask(task, input) { asks.push({ task, input }); return typeof reply === 'function' ? reply() : Promise.resolve(reply); },
    stripFence: (t) => String(t).replace(/^```[a-z]*\n?|```$/g, '').trim(),
  };
  return { env, asks };
}
const flush = async (env) => { await env.tick(0); await env.tick(0); };

test('AI clustering: sends the selected stickies, previews the groups and applies them as one undo step', async () => {
  const { env, asks } = aiBoard('```json\n{"groups":[{"title":"Hiệu năng","items":[1,3]},{"title":"Đăng nhập","items":[2,4,2,9]}]}\n```');
  env.board.select(['a', 'b', 'c', 'd']);
  const btn = byLabel(env, 'Gom nhóm bằng AI');
  assert.ok(btn, 'panel button');
  click(btn);
  await flush(env);
  assert.equal(asks.length, 1);
  assert.equal(asks[0].task, 'cluster');
  assert.equal(asks[0].input, '1. Chậm\n2. Lỗi đăng nhập\n3. Tải lâu\n4. Quên mật khẩu');
  const preview = env.find('wb-cluster-preview');
  assert.equal(preview.hidden, false);
  const text = all(preview, () => true).map((n) => n.textContent || '').join('|');
  assert.match(text, /Hiệu năng/);
  assert.match(text, /Quên mật khẩu/);
  assert.equal(Object.values(env.board.state.elements).some((e) => e.type === 'container'), false, 'nothing applied before confirm');

  click(byLabel(env, 'Áp dụng nhóm AI'));
  const els = env.board.state.elements;
  const secs = Object.entries(els).filter(([, e]) => e.type === 'container');
  assert.deepEqual(secs.map(([, s]) => s.text).sort(), ['Hiệu năng', 'Đăng nhập']);
  const inside = (id, s) => els[id].x >= s.x && els[id].y >= s.y && els[id].x + els[id].w <= s.x + s.w && els[id].y + els[id].h <= s.y + s.h;
  const perf = secs.find(([, s]) => s.text === 'Hiệu năng')[1], login = secs.find(([, s]) => s.text === 'Đăng nhập')[1];
  assert.ok(inside('a', perf) && inside('c', perf));
  assert.ok(inside('b', login) && inside('d', login));
  assert.ok(perf.x + perf.w <= login.x || login.x + login.w <= perf.x, 'sections do not overlap');
  assert.equal(preview.hidden, true);

  env.board.undo();
  const back = env.board.state.elements;
  assert.equal(Object.values(back).some((e) => e.type === 'container'), false);
  assert.deepEqual([back.a.x, back.b.x, back.c.x, back.d.x], [0, 200, 400, 600]);
});

test('AI clustering: a reply that is not valid groups is refused without changes', async () => {
  for (const reply of ['Xin lỗi, tôi không làm được', '{"groups":[{"title":"X","items":[7]}]}', '{"groups":"no"}']) {
    const { env } = aiBoard(reply);
    env.board.select(['a', 'b']);
    click(byLabel(env, 'Gom nhóm bằng AI'));
    await flush(env);
    assert.equal(env.find('wb-cluster-preview').hidden, true, reply);
    assert.equal(Object.values(env.board.state.elements).some((e) => e.type === 'container'), false, reply);
  }
});

test('AI clustering: cancelling the preview changes nothing; no bridge means no button', async () => {
  const { env } = aiBoard('{"groups":[{"title":"A","items":[1,2]}]}');
  env.board.select(['a', 'b']);
  click(byLabel(env, 'Gom nhóm bằng AI'));
  await flush(env);
  click(byLabel(env, 'Huỷ nhóm AI'));
  assert.equal(env.find('wb-cluster-preview').hidden, true);
  assert.equal(Object.values(env.board.state.elements).some((e) => e.type === 'container'), false);

  const plain = board({ elements: { a: sticky(0, 0, 'x'), b: sticky(200, 0, 'y') } });
  plain.board.select(['a', 'b']);
  assert.equal(plain.find('wb-cluster-sel').hidden, true);
});
