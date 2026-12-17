import { test } from 'node:test';
import assert from 'node:assert/strict';
import { bootBoard, walk, moduleSrc, plain } from './testdata/whiteboard.mjs';

const GRAB = 'window.Whiteboard.register((api) => { window.api = api; });';
const ME = (n) => ({ id: n, name: 'U' + n, color: '#3a6ea5', canEdit: true, client: 'c' + n });

function fakeServer(elements) {
  let seq = 1;
  const recs = new Map(), log = [], replies = [];
  for (const [id, data] of Object.entries(elements)) recs.set('elements/' + id, { coll: 'elements', id, data, seq });
  const reply = (status, body) => {
    replies.push(status);
    return { ok: status === 200, status, json: async () => body };
  };
  const WIRE = new Set(['op', 'coll', 'id', 'data', 'fields', 'if_seq']);
  let refuseNext = null;
  function post(body) {
    if (body.ops.some((o) => Object.keys(o).some((k) => !WIRE.has(k)))) return reply(400, { error: 'bad op' });
    if (refuseNext) {
      const id = refuseNext;
      refuseNext = null;
      return reply(409, { error: 'không hợp lệ', refused: [id] });
    }
    for (const o of body.ops) {
      const r = recs.get(o.coll + '/' + o.id);
      if (o.if_seq != null && r && r.seq > o.if_seq) return reply(409, { error: 'dữ liệu đã bị thay đổi', refused: [o.id], conflict: true });
    }
    const changed = new Set(), skipped = [];
    for (const o of body.ops) {
      const k = o.coll + '/' + o.id, r = recs.get(k);
      if (o.op !== 'set' && (!r || r.deleted)) {
        skipped.push(o.id);
        continue;
      }
      if (o.op === 'set') recs.set(k, { coll: o.coll, id: o.id, data: o.data });
      else if (o.op === 'delete') recs.set(k, { coll: o.coll, id: o.id, deleted: true });
      else {
        const data = { ...r.data };
        for (const [f, v] of Object.entries(o.fields)) {
          if (v === null) delete data[f];
          else data[f] = v;
        }
        recs.set(k, { ...r, data });
      }
      changed.add(k);
    }
    if (!changed.size) return reply(200, { seq, skipped });
    seq++;
    const ops = [...changed].map((k) => {
      const r = recs.get(k);
      r.seq = seq;
      return r.deleted ? { op: 'delete', coll: r.coll, id: r.id } : { op: 'set', coll: r.coll, id: r.id, data: plain(r.data) };
    });
    log.push({ seq, ops });
    return reply(200, { seq, skipped });
  }
  const clients = [];
  return {
    replies,
    refuse(id) { refuseNext = id; },
    get seq() { return seq; },
    elements: () => Object.fromEntries([...recs.values()].filter((r) => r.coll === 'elements' && !r.deleted).map((r) => [r.id, plain(r.data)])),
    join(me) {
      const env = bootBoard([moduleSrc('records'), GRAB], { fetch: async (url, init) => (url.endsWith('/ops') ? post(JSON.parse(init.body)) : { ok: true, status: 204, json: async () => ({}) }) });
      const snapshot = [...recs.values()].filter((r) => !r.deleted).map((r) => ({ coll: r.coll, id: r.id, data: plain(r.data) }));
      env.streams.at(-1).emit('hello', { seq, me, liveToken: 'tok', snapshot });
      env.api = env.window.api;
      env.api.setView({ x: 0, y: 0, z: 1 });
      env.cursor = log.length;
      clients.push(env);
      return env;
    },
    deliver() {
      for (const env of clients) {
        for (const b of log.slice(env.cursor)) env.streams.at(-1).emit('batch', { ...b, by: { id: 0, name: 'x' } });
        env.cursor = log.length;
      }
    },
  };
}

const sent = (env) => env.posts.filter((p) => p.url.endsWith('/ops')).length;
const dbl = (env, x, y) => env.root.fire('dblclick', { target: { closest: () => null }, clientX: x, clientY: y });
const key = (k) => ({ key: k, preventDefault() {}, stopPropagation() {} });
const els = (env) => plain(env.board.state.elements);
const rows = (el) => el.sections.flat().map((r) => r.text);
const toasted = (env) => {
  let shown = false;
  walk(env.root, (n) => { if (n.cls?.has('wb-toast') && !n.hidden) shown = true; });
  return shown;
};
const byLabel = (env, label) => {
  let found = null;
  walk(env.root, (n) => { if (!found && n.attrs?.['aria-label'] === label) found = n; });
  return found;
};

const ROW_Y = [150, 175, 200, 225];
function editRow(env, row, text) {
  dbl(env, 150, ROW_Y[row]);
  const input = env.find('wb-rec-input');
  input.value = text;
  input.fire('blur');
}
function insertBelow(env, row) {
  dbl(env, 150, ROW_Y[row]);
  env.find('wb-rec-input').fire('keydown', key('Enter'));
  env.find('wb-rec-input').fire('keydown', key('Escape'));
}
function deleteRow(env, row) {
  dbl(env, 150, ROW_Y[row]);
  const input = env.find('wb-rec-input');
  input.value = '';
  input.fire('keydown', key('Backspace'));
  env.find('wb-rec-input')?.fire('keydown', key('Escape'));
}

async function settle(server, ...envs) {
  for (let i = 0; i < 6; i++) {
    for (const env of envs) await env.tick(200);
    server.deliver();
  }
}

const REC = { type: 'record', x: 100, y: 100, w: 200, title: 'T', sections: [[{ text: 'a' }, { text: 'b' }, { text: 'c' }]] };
const SHAPE = { type: 'shape', x: 600, y: 100, w: 80, h: 40 };

function same(server, ...envs) {
  for (const env of envs) assert.deepEqual(els(env), server.elements());
}

test('records sync: two editors changing different rows both keep their change', async () => {
  const server = fakeServer({ r: REC });
  const A = server.join(ME(1)), B = server.join(ME(2));
  editRow(A, 0, 'A0');
  editRow(B, 1, 'B1');
  await A.tick(200);
  await B.tick(200);
  assert.deepEqual(server.replies, [200, 409]);
  assert.equal(sent(B), 1);
  await B.tick(1000);
  assert.equal(sent(B), 1, 'held until the competing batch arrives');
  await settle(server, A, B);
  assert.deepEqual(rows(server.elements().r), ['A0', 'B1', 'c']);
  same(server, A, B);
  assert.ok(!toasted(B));
});

test('records sync: a remote batch before the flush rebases the queued edit with no conflict', async () => {
  const server = fakeServer({ r: REC });
  const A = server.join(ME(1)), B = server.join(ME(2));
  editRow(A, 0, 'A0');
  editRow(B, 1, 'B1');
  await A.tick(200);
  server.deliver();
  assert.deepEqual(rows(els(B).r), ['A0', 'B1', 'c']);
  await settle(server, A, B);
  assert.deepEqual(server.replies, [200, 200]);
  assert.deepEqual(rows(server.elements().r), ['A0', 'B1', 'c']);
  same(server, A, B);
});

test('records sync: an insert above shifts the other edit and the row arrow, in either order', async () => {
  for (const first of ['A', 'B']) {
    const server = fakeServer({ r: REC, o: SHAPE, ar: { type: 'arrow', from: 'o', to: 'r', toRow: 2 } });
    const A = server.join(ME(1)), B = server.join(ME(2));
    insertBelow(A, 0);
    editRow(B, 2, 'C!');
    for (const env of first === 'A' ? [A, B] : [B, A]) await env.tick(200);
    await settle(server, A, B);
    assert.deepEqual(rows(server.elements().r), ['a', '', 'b', 'C!'], first);
    assert.equal(server.elements().ar.toRow, 3, first);
    same(server, A, B);
  }
});

test('records sync: concurrent inserts on both sides shift a row arrow twice', async () => {
  const server = fakeServer({ r: REC, o: SHAPE, ar: { type: 'arrow', from: 'r', to: 'o', fromRow: 2, fromSide: 'right' } });
  const A = server.join(ME(1)), B = server.join(ME(2));
  insertBelow(A, 0);
  insertBelow(B, 1);
  await A.tick(200);
  await B.tick(200);
  await settle(server, A, B);
  assert.deepEqual(rows(server.elements().r), ['a', '', 'b', '', 'c']);
  assert.equal(server.elements().ar.fromRow, 4);
  same(server, A, B);
});

test('records sync: both deleting rows, the same one or different ones', async () => {
  let server = fakeServer({ r: REC });
  let A = server.join(ME(1)), B = server.join(ME(2));
  deleteRow(A, 1);
  deleteRow(B, 1);
  await A.tick(200);
  await B.tick(200);
  await settle(server, A, B);
  assert.deepEqual(rows(server.elements().r), ['a', 'c']);
  same(server, A, B);

  server = fakeServer({ r: REC, o: SHAPE, toB: { type: 'arrow', from: 'o', to: 'r', toRow: 1 }, toC: { type: 'arrow', from: 'o', to: 'r', toRow: 2, toSide: 'left' } });
  A = server.join(ME(1));
  B = server.join(ME(2));
  deleteRow(A, 0);
  deleteRow(B, 2);
  await A.tick(200);
  await B.tick(200);
  await settle(server, A, B);
  assert.deepEqual(rows(server.elements().r), ['b']);
  assert.equal(server.elements().toB.toRow, 0);
  assert.deepEqual([server.elements().toC.toRow, server.elements().toC.toSide], [undefined, undefined]);
  same(server, A, B);
});

test('records sync: two quick edits from one editor send no conflict', async () => {
  const server = fakeServer({ r: REC });
  const A = server.join(ME(1));
  editRow(A, 0, 'x');
  await A.tick(200);
  editRow(A, 1, 'y');
  await A.tick(200);
  await settle(server, A);
  assert.deepEqual(server.replies, [200, 200]);
  assert.deepEqual(rows(server.elements().r), ['x', 'y', 'c']);
  same(server, A);
});

const POOL = { type: 'lanes', x: 0, y: 400, w: 600, h: 300, title: 'P', lanes: [{ title: 'Khách', size: 100 }, { title: 'Kho', size: 200 }] };

test('lanes sync: one adds a lane while the other removes one; both survive', async () => {
  for (const first of ['A', 'B']) {
    const server = fakeServer({ p: POOL });
    const A = server.join(ME(1)), B = server.join(ME(2));
    A.board.select(['p']);
    byLabel(A, 'Thêm làn').fire('click');
    B.board.select(['p']);
    byLabel(B, 'Bớt làn').fire('click');
    for (const env of first === 'A' ? [A, B] : [B, A]) await env.tick(200);
    await settle(server, A, B);
    const p = server.elements().p;
    assert.deepEqual(p.lanes.map((l) => l.title), ['Khách', 'Làn 3'], first);
    assert.equal(p.h, p.lanes.reduce((n, l) => n + l.size, 0), first);
    same(server, A, B);
  }
});

test('lanes sync: both add a lane and a lane title edit survives a concurrent add', async () => {
  const server = fakeServer({ p: POOL });
  const A = server.join(ME(1)), B = server.join(ME(2));
  A.board.select(['p']);
  byLabel(A, 'Thêm làn').fire('click');
  B.board.select(['p']);
  byLabel(B, 'Thêm làn').fire('click');
  dbl(B, 45, 450);
  const input = B.find('wb-rec-input');
  input.value = 'Khách hàng';
  input.fire('blur');
  await A.tick(200);
  await B.tick(200);
  await settle(server, A, B);
  assert.deepEqual(server.elements().p.lanes.map((l) => l.title), ['Khách hàng', 'Kho', 'Làn 3', 'Làn 3']);
  same(server, A, B);
});

test('records sync: a refused row insert drops its arrow shifts too', async () => {
  const server = fakeServer({ r: REC, o: SHAPE, ar: { type: 'arrow', from: 'o', to: 'r', toRow: 2 } });
  const A = server.join(ME(1));
  insertBelow(A, 0);
  server.refuse('r');
  await settle(server, A);
  assert.deepEqual(server.replies, [409]);
  assert.equal(server.elements().ar.toRow, 2);
  same(server, A);
});

test('Outbox: guarded patches rebase at take with if_seq, hold on conflict, give up after 5', () => {
  const { Outbox } = bootBoard().wb;
  const add = (k) => (el) => ({ list: [...(el?.list || []), k] });
  const g = (id, k) => ({ op: 'patch', coll: 'elements', id, fields: add(k)({ list: [] }), rebase: add(k), group: k });
  const ob = Outbox({ elements: { a: { list: [] } } }, 3);
  ob.push([g('a', 1)]);
  ob.push([g('a', 2)]);
  ob.remote(4, [{ op: 'set', coll: 'elements', id: 'a', data: { list: [0] } }]);
  assert.deepEqual(plain(ob.view().elements.a.list), [0, 1, 2]);
  let sent = plain(ob.take());
  assert.deepEqual(sent.map((o) => [o.fields.list, o.if_seq]), [[[0, 1], 4], [[0, 1, 2], 4]]);
  for (let i = 0; i < 5; i++) {
    assert.deepEqual(plain(ob.conflict('a')), ['a']);
    assert.equal(ob.take(), null, 'held until the stream brings a newer a');
    ob.remote(5 + i, [{ op: 'set', coll: 'elements', id: 'a', data: { list: [9 + i] } }]);
    sent = plain(ob.take());
    assert.deepEqual([sent[1].fields.list, sent[1].if_seq], [[9 + i, 1, 2], 5 + i]);
  }
  assert.equal(ob.conflict('a'), null);
});

test('Outbox: a batch cut never splits one edit group', () => {
  const { Outbox } = bootBoard().wb;
  const ob = Outbox({});
  const set = (id, group) => ({ op: 'set', coll: 'elements', id, data: { x: 1 }, group });
  ob.push([set('p', undefined), set('q', 'g'), set('r', 'g'), set('s', 'g')]);
  assert.deepEqual(plain(ob.take(2)).map((o) => o.id), ['p']);
  ob.ack(1, []);
  assert.deepEqual(plain(ob.take(2)).map((o) => o.id), ['q', 'r', 's']);
});
