import { test } from 'node:test';
import assert from 'node:assert/strict';
import { bootBoard, drag, walk, moduleSrc, EDITOR, VIEWER } from './testdata/whiteboard.mjs';

const all = (node, pred) => { const out = []; walk(node, (n) => { if (pred(n)) out.push(n); }); return out; };
const byLabel = (env, label) => all(env.root, (n) => n.tagName === 'BUTTON' && n.attrs?.['aria-label'] === label)[0];
const click = (n) => n.fire('click', { preventDefault() {}, stopPropagation() {} });
const opsSent = (env) => env.posts.filter((p) => p.url.endsWith('/ops')).flatMap((p) => JSON.parse(p.init.body).ops);
const badge = (env, id) => all(env.root, (n) => n.cls?.has('wb-retro-badge') && n.dataset.id === id)[0];
const READER = { id: 3, name: 'Chi', color: '#7051a6', canEdit: false, client: 'r3' };
const sticky = (x, y, extra = {}) => ({ type: 'shape', kind: 'rounded', color: 'yellow', x, y, w: 100, h: 100, text: 'Ý', ...extra });

function board({ elements = {}, retro, votes = {}, me = EDITOR } = {}) {
  const env = bootBoard([moduleSrc('retro')]);
  const snapshot = [
    ...Object.entries(elements).map(([id, data]) => ({ coll: 'elements', id, data })),
    ...(retro ? [{ coll: 'retro', id: 'board', data: retro }] : []),
    ...Object.entries(votes).map(([id, data]) => ({ coll: 'votes', id, data })),
  ];
  env.streams.at(-1).emit('hello', { seq: 1, me, liveToken: 'tok', snapshot });
  Object.assign(env.board.view, { x: 0, y: 0, z: 1 });
  return env;
}
const OPEN = { round: 'r1', votes: 3, open: 1 };
const TWO = { e1: sticky(0, 0), e2: sticky(200, 0) };

test('retro: an editor starts a vote round with N votes per person', async () => {
  const env = board({ elements: TWO });
  click(byLabel(env, 'Retro'));
  const n = all(env.root, (k) => k.cls?.has('wb-retro-n'))[0];
  n.value = '5';
  click(byLabel(env, 'Bắt đầu bỏ phiếu'));
  assert.equal(env.board.tool, 'vote');
  assert.equal(byLabel(env, 'Bỏ phiếu').hidden, false);
  await env.tick(200);
  const [op] = opsSent(env);
  assert.equal(op.coll, 'retro');
  assert.equal(op.id, 'board');
  assert.equal(op.data.votes, 5);
  assert.equal(op.data.open, 1);
  assert.match(op.data.round, /^r/);
});

test('retro: the vote tool adds my votes up to N, shift-click takes one back, and only my own count shows before reveal', async () => {
  const env = board({ elements: TWO, retro: OPEN, votes: { u2: { round: 'r1', items: { e1: 2 }, uid: 2 } } });
  env.board.setTool('vote');
  for (let i = 0; i < 4; i++) drag(env, [50, 50], [50, 50]);
  assert.equal(badge(env, 'e1').textContent, '3');
  assert.ok(badge(env, 'e1').cls.has('wb-retro-mine'));
  drag(env, [50, 50], [50, 50], { shiftKey: true });
  assert.equal(badge(env, 'e1').textContent, '2');
  assert.equal(badge(env, 'e2'), undefined);
  await env.tick(200);
  const last = opsSent(env).at(-1);
  assert.deepEqual([last.op, last.coll, last.id], ['set', 'votes', 'u1']);
  assert.deepEqual(last.data, { round: 'r1', items: { e1: 2 } });
});

test('retro: after reveal the badges show everyone\'s totals, never names', () => {
  const env = board({
    elements: TWO,
    retro: { round: 'r1', votes: 3, revealed: 1 },
    votes: { u1: { round: 'r1', items: { e1: 1 }, uid: 1 }, u2: { round: 'r1', items: { e1: 2, e2: 1 }, uid: 2 }, u3: { round: 'r0', items: { e2: 3 }, uid: 3 } },
  });
  assert.equal(badge(env, 'e1').textContent, '3');
  assert.equal(badge(env, 'e2').textContent, '1');
  assert.equal(badge(env, 'e1').attrs['aria-label'], '3 phiếu');
  assert.ok(!badge(env, 'e1').cls.has('wb-retro-mine'));
});

test('retro: the shared timer counts down from the stamped end and pauses at the stored time left', async () => {
  const env = board({ retro: { dur: 300000, run: 1, ends: 1000 + 120000, left: 300000 } });
  const pill = () => env.find('wb-retro-timer');
  assert.equal(pill().hidden, false);
  assert.match(pill().textContent, /02:00/);
  await env.tick(1000);
  assert.match(pill().textContent, /01:59/);
  env.streams.at(-1).emit('batch', { seq: 2, ops: [{ op: 'set', coll: 'retro', id: 'board', data: { dur: 300000, left: 30000 } }] });
  assert.match(pill().textContent, /00:30/);
  await env.tick(3000);
  assert.match(pill().textContent, /00:30/);
});

test('retro: start, pause and reset send the timer fields; the server stamps ends', async () => {
  const env = board({ retro: { dur: 300000, left: 300000 } });
  click(byLabel(env, 'Retro'));
  click(byLabel(env, 'Bắt đầu hẹn giờ'));
  await env.tick(200);
  assert.deepEqual(opsSent(env).at(-1).fields, { dur: 300000, left: 300000, run: 1 });
  env.streams.at(-1).emit('batch', { seq: 2, ops: [{ op: 'set', coll: 'retro', id: 'board', data: { dur: 300000, left: 300000, run: 1, ends: 1200 + 300000 } }] });
  await env.tick(10000);
  click(byLabel(env, 'Tạm dừng hẹn giờ'));
  await env.tick(200);
  const pause = opsSent(env).at(-1).fields;
  assert.equal(pause.run, null);
  assert.ok(pause.left <= 290000 && pause.left >= 289000, String(pause.left));
  click(byLabel(env, 'Đặt lại hẹn giờ'));
  await env.tick(200);
  assert.deepEqual(opsSent(env).at(-1).fields, { run: null, left: 300000 });
});

test('retro: someone else\'s hidden sticky is blurred and read-only for me; my own is not', () => {
  const env = board({ elements: { a: sticky(0, 0, { hidden: 2 }), b: sticky(200, 0, { hidden: 1 }), c: sticky(400, 0) } });
  const node = (id) => env.board.nodes.get(id);
  assert.ok(node('a').cls.has('wb-retro-blur'));
  assert.ok(!node('b').cls.has('wb-retro-blur'));
  assert.ok(node('b').cls.has('wb-retro-mine'));
  assert.ok(!node('c').cls.has('wb-retro-blur'));
  env.board.startEdit('a');
  const ta = all(env.root, (n) => n.cls?.has('wb-editor'))[0];
  assert.equal(ta.readOnly, true);
  const viewer = board({ elements: { a: sticky(0, 0, { hidden: 2 }) }, me: VIEWER });
  assert.ok(viewer.board.nodes.get('a').cls.has('wb-retro-blur'));
});

test('retro: stickies made while "Viết ẩn" is on carry hidden; with it off they do not', async () => {
  const env = board({ retro: { hide: 1 } });
  env.board.setTool('sticky');
  drag(env, [300, 300], [300, 300]);
  const [id] = Object.keys(env.board.state.elements);
  const el = env.board.state.elements[id];
  assert.equal(el.hidden, 1);
  assert.equal(el.color, 'yellow');
  assert.deepEqual([el.x, el.y, el.w, el.h], [220, 220, 160, 160]);
  assert.equal(env.board.editing, id);
  const off = board();
  off.board.setTool('sticky');
  drag(off, [300, 300], [300, 300]);
  assert.equal(Object.values(off.board.state.elements)[0].hidden, undefined);
});

test('retro: "Hiện ghi chú ẩn" reveals every hidden sticky at once', async () => {
  const env = board({ elements: { a: sticky(0, 0, { hidden: 2 }), b: sticky(200, 0, { hidden: 1 }), c: sticky(400, 0) }, retro: { hide: 1 } });
  click(byLabel(env, 'Retro'));
  click(byLabel(env, 'Hiện ghi chú ẩn'));
  assert.ok(!env.board.nodes.get('a').cls.has('wb-retro-blur'));
  await env.tick(200);
  const ops = opsSent(env).filter((o) => o.coll === 'elements');
  assert.deepEqual(ops.map((o) => [o.id, o.fields]).sort(), [['a', { hidden: null }], ['b', { hidden: null }]]);
});

test('retro: "Gom nhóm" puts the selected stickies in a grid inside a new section, as one undo step', () => {
  const env = board({ elements: { a: sticky(500, 300), b: sticky(0, 0), c: sticky(900, 40) } });
  env.board.select(['a', 'b', 'c']);
  click(byLabel(env, 'Gom nhóm'));
  const els = env.board.state.elements, sec = Object.entries(els).find(([, e]) => e.type === 'container');
  assert.ok(sec, 'section created');
  const [sid, s] = sec;
  for (const id of ['a', 'b', 'c']) {
    const e = els[id];
    assert.ok(e.x >= s.x && e.y >= s.y && e.x + e.w <= s.x + s.w && e.y + e.h <= s.y + s.h, id);
  }
  assert.deepEqual([els.b.x, els.b.y], [s.x + 24, s.y + 24]);
  assert.equal(els.c.y, els.b.y);
  assert.ok(els.a.y > els.b.y);
  assert.deepEqual([...env.board.selected], [sid]);
  env.board.undo();
  assert.equal(Object.values(env.board.state.elements).some((e) => e.type === 'container'), false);
  assert.deepEqual([env.board.state.elements.a.x, env.board.state.elements.a.y], [500, 300]);
});

test('retro: viewers see the timer and results but no retro button or vote tool', () => {
  const env = board({ elements: TWO, retro: { round: 'r1', votes: 3, revealed: 1, dur: 60000, left: 60000 }, votes: { u2: { round: 'r1', items: { e1: 2 }, uid: 2 } }, me: READER });
  assert.equal(byLabel(env, 'Retro').hidden, true);
  assert.equal(env.find('wb-retro-timer').hidden, false);
  assert.equal(badge(env, 'e1').textContent, '2');
  assert.equal(byLabel(env, 'Bỏ phiếu').hidden, true);
});

test('retro: the timer counts against the server clock from hello and batches, not the local one', async () => {
  const env = bootBoard([moduleSrc('retro')]);
  const ahead = 600000;
  env.streams.at(-1).emit('hello', { seq: 1, me: EDITOR, liveToken: 'tok', now: 1000 + ahead,
    snapshot: [{ coll: 'retro', id: 'board', data: { dur: 300000, run: 1, ends: 1000 + ahead + 120000, left: 300000 } }] });
  const pill = () => env.find('wb-retro-timer');
  assert.match(pill().textContent, /02:00/);
  env.streams.at(-1).emit('batch', { seq: 2, now: 1000 + ahead + 30000, ops: [{ op: 'patch', coll: 'retro', id: 'board', fields: { hide: 1 } }] });
  assert.match(pill().textContent, /01:30/);
});
