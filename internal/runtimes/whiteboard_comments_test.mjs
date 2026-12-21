import { test } from 'node:test';
import assert from 'node:assert/strict';
import { bootBoard, drag, walk, moduleSrc, EDITOR, VIEWER } from './testdata/whiteboard.mjs';

const ANOTHER = { id: 2, name: 'Bình', color: '#4f7f3a', canEdit: true, client: 'c2' };
const READER = { id: 3, name: 'Chi', color: '#7051a6', canEdit: false, client: 'r3' };

function board(comments = {}, elements = {}, me = EDITOR, extra = {}) {
  const env = bootBoard([moduleSrc('comments')]);
  const snapshot = [
    ...Object.entries(elements).map(([id, data]) => ({ coll: 'elements', id, data })),
    ...Object.entries(comments).map(([id, data]) => ({ coll: 'comments', id, data })),
  ];
  env.streams.at(-1).emit('hello', { seq: 1, me, liveToken: 'tok', snapshot, ...extra });
  return env;
}
const all = (node, pred) => { const out = []; walk(node, (n) => { if (pred(n)) out.push(n); }); return out; };
const byCls = (env, cls) => all(env.root, (n) => n.cls?.has(cls));
const byLabel = (env, label) => all(env.root, (n) => n.tagName === 'BUTTON' && n.attrs?.['aria-label'] === label);
const click = (n) => n.fire('click', { preventDefault() {}, stopPropagation() {} });
const opsSent = (env) => env.posts.filter((p) => p.url.endsWith('/ops')).flatMap((p) => JSON.parse(p.init.body).ops);
const pinFor = (env, id) => byCls(env, 'wb-cpin').find((p) => p.dataset.id === id);
const textOf = (n) => { let s = ''; walk(n, (k) => { s += ' ' + (k.kids?.length ? '' : k.textContent); }); return s; };
const view0 = (env) => Object.assign(env.board.view, { x: 0, y: 0, z: 1 });

const T1 = { x: 100, y: 80, text: 'Xem lại màu', by: 'Bình', uid: 2, at: 100 };
const R1 = { parent: 't1', text: 'Đồng ý', by: 'An', uid: 1, at: 200 };

test('comments: the tool pins a new thread at a board point; the server stamps the author', async () => {
  const env = board();
  view0(env);
  env.board.setTool('comment');
  drag(env, [120, 90], [120, 90]);
  const ta = byCls(env, 'wb-cinput')[0];
  assert.ok(ta, 'compose box');
  ta.value = 'Chỗ này cần sửa';
  click(byLabel(env, 'Gửi')[0]);
  await env.tick(200);
  const [op] = opsSent(env);
  assert.equal(op.op, 'set');
  assert.equal(op.coll, 'comments');
  assert.deepEqual(op.data, { x: 120, y: 90, text: 'Chỗ này cần sửa' });
  assert.equal(env.board.tool, 'select');
});

test('comments: pinning on an element stores fractions of its box and the pin follows the element', async () => {
  const env = board({}, { e1: { type: 'shape', kind: 'rect', x: 100, y: 100, w: 200, h: 100 } });
  view0(env);
  env.board.setTool('comment');
  drag(env, [150, 125], [150, 125]);
  byCls(env, 'wb-cinput')[0].value = 'Hình này';
  click(byLabel(env, 'Gửi')[0]);
  const [id] = Object.keys(env.board.state.comments);
  assert.equal(pinFor(env, id).style.left, '150px');
  env.streams.at(-1).emit('batch', { seq: 3, ops: [{ op: 'patch', coll: 'elements', id: 'e1', fields: { x: 300 } }] });
  assert.equal(pinFor(env, id).style.left, '350px');
  assert.equal(pinFor(env, id).style.top, '125px');
  await env.tick(200);
  assert.deepEqual(opsSent(env)[0].data, { el: 'e1', x: 0.25, y: 0.25, text: 'Hình này' });
});

test('comments: reply, resolve and own-only edit and delete', async () => {
  const env = board({ t1: T1, r1: R1 });
  click(pinFor(env, 't1'));
  const pop = byCls(env, 'wb-cpop')[0];
  assert.equal(pop.hidden, false);
  assert.match(textOf(pop), /Xem lại màu/);
  assert.match(textOf(pop), /Đồng ý/);
  assert.equal(byLabel(env, 'Sửa').length, 1, 'only the own reply is editable');
  byCls(env, 'wb-cinput')[0].value = 'Đã sửa xong';
  click(byLabel(env, 'Trả lời')[0]);
  click(byLabel(env, 'Xong')[0]);
  click(byLabel(env, 'Xoá')[0]);
  click(byLabel(env, 'Xoá thật?')[0]);
  await env.tick(200);
  const ops = opsSent(env);
  assert.deepEqual(ops[0].data, { parent: 't1', text: 'Đã sửa xong' });
  assert.deepEqual(ops[1], { op: 'patch', coll: 'comments', id: 't1', fields: { resolved: 1 } });
  assert.deepEqual(ops[2], { op: 'patch', coll: 'comments', id: 'r1', fields: { gone: 1 } });
});

test('comments: resolved threads leave the board and show under the resolved filter', () => {
  const env = board({ t1: T1, t2: { ...T1, x: 300, text: 'Cũ', resolved: 1 } });
  assert.ok(pinFor(env, 't1'));
  assert.equal(pinFor(env, 't2'), undefined);
  click(byCls(env, 'wb-cbtn')[0]);
  const panel = byCls(env, 'wb-cpanel')[0], filter = byCls(env, 'wb-cfilter')[0];
  assert.equal(panel.hidden, false);
  assert.equal(byCls(env, 'wb-ccard').length, 1);
  filter.value = 'done';
  filter.fire('change', {});
  const cards = byCls(env, 'wb-ccard');
  assert.equal(cards.length, 1);
  assert.match(textOf(cards[0]), /Cũ/);
});

test('comments: hidden from public viewers and final renders; read-only members see pins without a reply box', () => {
  const pub = board({ t1: T1 }, {}, VIEWER);
  assert.equal(byCls(pub, 'wb-cpin').length, 0);
  assert.equal(byCls(pub, 'wb-cbtn')[0].hidden, true);
  const fin = board({ t1: T1 }, {}, READER, { final: true });
  assert.equal(byCls(fin, 'wb-cpin').length, 0);
  assert.equal(byCls(fin, 'wb-cbtn')[0].hidden, true);
  const reader = board({ t1: T1 }, {}, READER);
  click(pinFor(reader, 't1'));
  assert.equal(byCls(reader, 'wb-cpop')[0].hidden, false);
  assert.equal(byCls(reader, 'wb-cinput').length, 0);
  assert.equal(byLabel(reader, 'Xong').length, 0);
});

test('comments: the view page opens a thread from #thread= and supplies people for @mentions', () => {
  const env = board({ t1: T1 }, {}, ANOTHER);
  env.window.parent = {};
  env.emit('message', { source: env.window.parent, data: { k: 'people', list: [{ name: 'An Nguyễn', token: '@an' }] } });
  env.emit('message', { source: env.window.parent, data: { k: 'open-thread', id: 't1' } });
  const pop = byCls(env, 'wb-cpop')[0];
  assert.equal(pop.hidden, false);
  assert.match(textOf(pop), /Xem lại màu/);
  const ta = byCls(env, 'wb-cinput')[0];
  ta.value = 'hỏi @a';
  ta.selectionStart = ta.selectionEnd = ta.value.length;
  ta.fire('input', {});
  const pick = byCls(env, 'wb-mpick')[0];
  assert.equal(pick.hidden, false);
  assert.match(textOf(pick), /@an/);
  const { mentionParts } = env.window.WhiteboardComments;
  assert.equal(JSON.stringify(mentionParts('xin @an nhé', [{ token: '@an' }]).map((p) => Boolean(p.m))), '[false,true,false]');
});

test('comments: reactions show counts and toggle my own emoji', async () => {
  const env = board({ t1: { ...T1, re: { '👍': [2] } } });
  click(pinFor(env, 't1'));
  const chip = byLabel(env, '👍 1 người')[0];
  assert.equal(chip.attrs['aria-pressed'], 'false');
  click(chip);
  click(byLabel(env, 'Thả 🎉')[0]);
  await env.tick(200);
  const ops = opsSent(env);
  assert.deepEqual(ops, [{ op: 'patch', coll: 'comments', id: 't1', fields: { re: { '👍': [2, 1], '🎉': [1] } } }]);
});
