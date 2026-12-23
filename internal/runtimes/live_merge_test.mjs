import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';

const read = (f) => readFileSync(new URL('./files/' + f, import.meta.url), 'utf8');
const clock = { now: 0, id: 0, timers: [] };
const later = (fn, ms = 0) => { clock.timers.push({ id: ++clock.id, at: clock.now + ms, fn }); return clock.id; };
const drop = (id) => { clock.timers = clock.timers.filter((t) => t.id !== id); };
let world = null, seed = 1;
const random = () => { seed = (seed * 48271) % 2147483647; return seed / 2147483647; };
const R = (n) => Math.floor(random() * n);

class EventSource {
  constructor(url) {
    this.h = {};
    world.connect(this, url);
  }
  addEventListener(name, fn) { this.h[name] = fn; }
  close() { this.closed = true; }
}
const window = {};
const ctx = {
  window, random, EventSource, AbortSignal: { timeout: () => undefined }, AbortController, Date: { now: () => clock.now },
  setTimeout: later, clearTimeout: drop, setInterval: () => 0, clearInterval() {}, addEventListener() {}, removeEventListener() {},
  document: { readyState: 'loading', addEventListener() {} },
  fetch: (url, init) => (init ? world.post(url, JSON.parse(init.body)) : Promise.resolve({ status: 200 })),
};
vm.createContext(ctx);
vm.runInContext('Math.random = random', ctx);
for (const f of ['live@1.js', 'sheet-engine@1.js', 'doc-edit@1.js']) vm.runInContext(read(f), ctx);
const L = window.Live, D = window.DocEdit;
const plain = (v) => JSON.parse(JSON.stringify(v));
const text = (state, id = 'a') => (state.blocks?.[id] ? D.runsText(state.blocks[id].runs) : null);

class World {
  constructor(chaos) {
    this.chaos = chaos;
    this.state = { blocks: { a: { type: 'paragraph', runs: [{ t: 'một đoạn chữ có sẵn' }] }, t: { type: 'table', rows: [[[], []], [[], []]] } } };
    this.seq = 1;
    this.merge = true;
    this.log = [];
    this.ids = new Map();
    this.streams = new Map();
  }
  connect(es, url) {
    const [, who] = /\/t\/(\w+)\//.exec(url), q = new URLSearchParams(url.split('?')[1] || '');
    this.streams.set(who, es);
    es.at = 0;
    later(() => {
      if (es.closed) return;
      const since = Number(q.get('since') || 0);
      const h = { seq: this.seq, me: { id: who, canEdit: true, client: who }, liveToken: who, merge: this.merge,
        applied: (q.get('sent') || '').split(',').filter((id) => this.ids.has(who + id)) };
      const recs = Object.entries(this.state.blocks).map(([id, data]) => ({ coll: 'blocks', id, data }));
      if (since) h.changes = [...recs, ...[...this.log.filter((b) => b.seq > since).flatMap((b) => b.ops)].filter((o) => o.op === 'delete' && !this.state.blocks[o.id]).map((o) => ({ coll: 'blocks', id: o.id, deleted: true }))];
      else h.snapshot = recs;
      es.open = this.seq;
      this.emit(es, 'hello', h, 1 + R(80));
    }, 1 + R(80));
  }
  emit(es, name, data, ms) {
    es.at = Math.max(es.at, clock.now + ms);
    const raw = JSON.stringify(data), at = es.at;
    later(() => { if (!es.closed) es.h[name]?.({ data: raw }); }, at - clock.now);
  }
  cut(who) {
    const es = this.streams.get(who);
    if (es && !es.closed) es.onerror?.();
  }
  apply(who, ops) {
    const fresh = [], repeated = {}, skipped = [], touched = new Set();
    for (const o of ops) {
      if (o.op_id && this.ids.has(who + o.op_id)) {
        repeated[o.op_id] = this.ids.get(who + o.op_id);
        continue;
      }
      const r = L.applyOps(this.state, [o], this.merge ? D.mergeField : null);
      if (r.skipped.length) {
        skipped.push(o.id);
        continue;
      }
      this.state = plain(r.state);
      touched.add(o.id);
      if (o.op_id) fresh.push(o.op_id);
    }
    if (touched.size) {
      this.seq++;
      for (const id of fresh) this.ids.set(who + id, this.seq);
      const b = { seq: this.seq, op_ids: fresh, ops: [...touched].map((id) => (this.state.blocks[id] ? { op: 'set', coll: 'blocks', id, data: this.state.blocks[id] } : { op: 'delete', coll: 'blocks', id })) };
      this.log.push(b);
      for (const es of this.streams.values()) if (es.open) this.emit(es, 'batch', b, 1 + R(this.chaos ? 300 : 20));
    }
    return { seq: this.seq, skipped, ...(Object.keys(repeated).length ? { repeated } : {}) };
  }
  post(url, body) {
    const who = /\/t\/(\w+)\//.exec(url)[1];
    if (url.endsWith('/presence')) return Promise.resolve({ ok: true, status: 204, json: async () => ({}) });
    const lose = this.chaos ? R(6) : 9;
    return new Promise((ok, no) => {
      later(() => {
        if (lose === 0) return later(() => no(new Error('request lost')), R(200));
        const reply = this.apply(who, body.ops);
        later(() => (lose === 1 ? no(new Error('reply lost')) : ok({ ok: true, status: 200, json: async () => reply })), 1 + R(this.chaos ? 300 : 20));
      }, 1 + R(this.chaos ? 200 : 20));
    });
  }
}

const settle = () => new Promise((r) => setImmediate(r));
async function run(ms, check = () => {}) {
  const end = clock.now + ms;
  for (;;) {
    await settle();
    clock.timers.sort((a, b) => a.at - b.at || a.id - b.id);
    if (!clock.timers.length || clock.timers[0].at > end) break;
    const t = clock.timers.shift();
    clock.now = Math.max(clock.now, t.at);
    t.fn();
    await settle();
    check();
  }
  clock.now = end;
}

function client(who, opts = {}) {
  const c = L.connect({ base: '/t/' + who, merge: D.mergeField, ...opts });
  return { who, c, tokens: [], caret: 0 };
}
const edit = (c, runs, id = 'a') => c.send([{ op: 'patch', coll: 'blocks', id, fields: { runs }, base: { runs: D.normalize(c.state.blocks[id].runs) } }]);
let nextToken = 0x4E00;
const token = () => String.fromCharCode(nextToken++, nextToken++, nextToken++);
const isToken = (ch) => ch >= '\u4E00' && ch <= '\u9FFF';

function type(p) {
  const runs = p.c.state.blocks?.a?.runs;
  if (!runs) return;
  const now = D.runsText(runs), last = p.tokens.at(-1), cut = R(4) === 0;
  let at = last && R(3) ? now.indexOf(last) + last.length : R(now.length + 1);
  while (at < now.length && isToken(now[at]) && isToken(now[at - 1]) && now.charCodeAt(at) === now.charCodeAt(at - 1) + 1 && (now.charCodeAt(at) - 0x4E00) % 3) at++;
  if (cut) {
    let to = at;
    while (to < now.length && !isToken(now[to]) && to - at < 4) to++;
    return void edit(p.c, D.concatRuns(D.sliceRuns(runs, 0, at), D.sliceRuns(runs, to)));
  }
  const t = token();
  p.tokens.push(t);
  edit(p.c, D.concatRuns(D.sliceRuns(runs, 0, at), [{ t, ...(R(3) ? {} : { b: 1 }) }], D.sliceRuns(runs, at)));
}
const times = (s, t) => s.split(t).length - 1;

for (const people of [2, 3]) {
  test(`${people} people typing in one paragraph always end with one text that holds every insertion`, async () => {
    for (let round = 0; round < 400; round++) {
      seed = 1000 * people + round;
      clock.timers = [];
      nextToken = 0x4E00;
      world = new World(true);
      const ps = Array.from({ length: people }, (_, i) => client('c' + i));
      await run(1000);
      const own = () => ps.forEach((p) => p.tokens.forEach((t) => {
        const s = text(p.c.state);
        assert.equal(times(s, t), 1, `round ${round}: ${p.who} sees its own ${t} ${times(s, t)} times in ${s}`);
      }));
      for (let step = 0; step < 25; step++) {
        type(ps[R(people)]);
        own();
        if (R(12) === 0) world.cut('c' + R(people));
        await run(R(250), own);
      }
      await run(120000, own);
      const end = text(world.state);
      for (const p of ps) {
        assert.equal(p.c.outbox.pending, 0, `round ${round}: ${p.who} still waits`);
        assert.deepEqual(plain(p.c.state.blocks), plain(world.state.blocks), `round ${round}`);
        for (const t of p.tokens) assert.equal(times(end, t), 1, `round ${round}: ${t} in ${end}`);
        p.c.close();
      }
    }
  });
}

test('edits an app stored and replays days later land once', async () => {
  for (let round = 0; round < 40; round++) {
    seed = 77 + round;
    clock.timers = [];
    nextToken = 0x4E00;
    world = new World(true);
    const p = client('c0'), q = client('c1');
    await run(1000);
    let stored = [];
    for (let step = 0; step < 6; step++) {
      type(p);
      type(q);
      stored = plain(p.c.outbox.unsentOps());
      await run(R(300));
    }
    const kept = p.tokens.filter((t) => JSON.stringify(stored).includes(t) || text(world.state).includes(t));
    p.c.close();
    await run(60000);
    const again = client('c0');
    await run(1000);
    if (stored.length) again.c.send(stored);
    type(again);
    await run(60000);
    const end = text(world.state);
    for (const t of [...kept, ...again.tokens, ...q.tokens]) assert.equal(times(end, t), 1, `round ${round}: ${t} in ${end}`);
    assert.deepEqual(plain(again.c.state.blocks), plain(world.state.blocks));
    again.c.close();
    q.c.close();
  }
});

test('two people fill cells and add rows of one table', async () => {
  for (let round = 0; round < 40; round++) {
    seed = 5 + round;
    clock.timers = [];
    nextToken = 0x4E00;
    world = new World(true);
    const ps = [client('c0'), client('c1')];
    await run(1000);
    for (let step = 0; step < 16; step++) {
      const p = ps[R(2)], base = plain(p.c.state.blocks.t.rows), rows = plain(base);
      if (R(5) === 0) rows.push(rows[0].map(() => []));
      else {
        const t = token(), i = R(rows.length), j = R(rows[0].length);
        p.tokens.push(t);
        rows[i][j] = D.concatRuns([{ t }], rows[i][j]);
      }
      p.c.send([{ op: 'patch', coll: 'blocks', id: 't', fields: { rows }, base: { rows: base } }]);
      await run(R(250));
    }
    await run(120000);
    const end = JSON.stringify(world.state.blocks.t.rows);
    for (const p of ps) {
      for (const t of p.tokens) assert.equal(times(end, t), 1, `round ${round}: ${t} in ${end}`);
      assert.deepEqual(plain(p.c.state.blocks), plain(world.state.blocks));
      p.c.close();
    }
  }
});

const box = (runs = [{ t: 'ab' }]) => L.Outbox({ blocks: { a: { runs } } }, 1, D.mergeField);
const typing = (from, to) => ({ op: 'patch', coll: 'blocks', id: 'a', fields: { runs: to ? [{ t: to }] : [] }, base: { runs: from ? [{ t: from }] : [] } });

test('typing folds into the queued op and keeps its id and first base', () => {
  const o = box();
  o.push([typing('ab', 'abc')]);
  const id = o.unsentOps()[0].op_id;
  assert.ok(id);
  o.push([typing('abc', 'abcd')]);
  assert.deepEqual(plain(o.unsentOps()), [{ ...typing('ab', 'abcd'), op_id: id, seen: 1 }]);
  o.push([typing('Xabcd', 'Xabcde')]);
  assert.equal(o.unsentOps().length, 2);
});

test('nothing folds into an op that was sent or came with its id', () => {
  const o = box();
  o.push([typing('ab', 'abc')]);
  const sent = plain(o.take());
  o.retry();
  o.push([typing('abc', 'abcd')]);
  assert.equal(o.unsentOps().length, 2);
  assert.deepEqual(plain(o.unsentOps()[0]), sent[0]);
  assert.deepEqual(plain(o.sent()), [sent[0].op_id]);
  const again = box();
  again.push([{ ...typing('ab', 'abc'), op_id: 'stored' }]);
  again.push([typing('abc', 'abcd')]);
  assert.deepEqual(plain(again.unsentOps().map((x) => x.fields.runs[0].t)), ['abc', 'abcd']);
  assert.equal(again.unsentOps()[0].op_id, 'stored');
});

test('a batch that arrives before the reply does not show the text twice', () => {
  const o = box();
  o.push([typing('ab', 'abc')]);
  const [op] = o.take();
  o.remote(2, [{ op: 'set', coll: 'blocks', id: 'a', data: { runs: [{ t: 'abc' }] } }], [op.op_id]);
  assert.equal(text(o.view()), 'abc');
  assert.equal(o.busy, true);
  o.ack(2);
  assert.equal(o.pending, 0);
  assert.equal(text(o.view()), 'abc');
});

test('a repeat is shown until the batch that applied it arrives', () => {
  const o = box();
  o.push([typing('ab', 'abc')]);
  const [op] = o.take();
  o.ack(9, [], undefined, { [op.op_id]: 3 });
  assert.equal(text(o.view()), 'abc');
  o.remote(3, [{ op: 'set', coll: 'blocks', id: 'a', data: { runs: [{ t: 'abc' }] } }]);
  assert.equal(text(o.view()), 'abc');
  assert.equal(o.pending, 0);
});

test('typing in a block that is gone is handed back whole, unless its author removed the block too', () => {
  const o = box();
  o.push([typing('ab', 'abc')]);
  o.take();
  o.push([typing('abc', 'abcd')]);
  o.remote(2, [{ op: 'delete', coll: 'blocks', id: 'a' }]);
  o.ack(2, ['a']);
  assert.deepEqual(plain(o.takeLost().map((x) => x.fields.runs[0].t)), ['abc', 'abcd']);
  assert.equal(o.unsentOps().length, 0);
  assert.equal(o.takeLost().length, 0);
  const p = box();
  p.push([typing('ab', 'abc')]);
  p.take();
  p.push([{ op: 'delete', coll: 'blocks', id: 'a', base: { runs: [{ t: 'abc' }] } }]);
  p.remote(2, [{ op: 'delete', coll: 'blocks', id: 'a' }]);
  p.ack(2, ['a']);
  assert.equal(p.takeLost().length, 0);
});

test('undoing typing takes back that typing only', () => {
  const before = { blocks: { a: { runs: [{ t: 'ab' }] } } }, op = typing('ab', 'abX');
  const [undo] = L.invert([op], before, D.mergeField);
  assert.deepEqual(plain(undo), typing('abX', 'ab'));
  const now = { blocks: { a: { runs: [{ t: 'Z abX!' }] } } };
  assert.equal(text(L.applyOps(now, [undo], D.mergeField).state), 'Z ab!');
});

test('without a merge an op with a base is a plain write and gets no id', () => {
  const o = L.Outbox({ blocks: { a: { runs: [{ t: 'x' }] } } });
  o.push([typing('ab', 'abc'), { op: 'set', coll: 'blocks', id: 'b', data: {} }]);
  assert.equal(o.unsentOps().some((x) => x.op_id), false);
  assert.equal(text(o.view()), 'abc');
});

test('a server that does not merge for this page gets plain writes', async () => {
  clock.timers = [];
  world = new World(false);
  world.merge = false;
  const posted = [], p = client('c0'), post = world.post;
  world.post = (url, body) => (posted.push(...(body.ops || [])), post.call(world, url, body));
  await run(1000);
  edit(p.c, [{ t: 'mới' }]);
  world.state.blocks.a.runs = [{ t: 'của người khác' }];
  assert.equal(text(p.c.state), 'mới');
  await run(20000);
  assert.deepEqual(posted.map((o) => o.op_id), [undefined]);
  assert.equal(text(p.c.state), 'mới');
  p.c.close();
});

test('of a repeat and a skipped op on one block only the skipped one is handed back', () => {
  const o = box();
  o.push([typing('ab', 'abc')]);
  const [first] = o.take();
  o.retry();
  o.push([typing('abc', 'abcd')]);
  const second = o.take()[1];
  o.remote(4, [{ op: 'delete', coll: 'blocks', id: 'a' }]);
  o.ack(4, ['a'], undefined, { [first.op_id]: 3 }, [second.op_id]);
  assert.deepEqual(plain(o.takeLost().map((x) => x.op_id)), [second.op_id]);
  assert.equal(o.pending, 0);
});

const two = () => L.Outbox({ blocks: { a: { at: 'a', type: 'paragraph', runs: [{ t: 'ab ' }] }, b: { at: 'b', type: 'paragraph', runs: [{ t: 'cd' }] } } }, 1, D.mergeField, D.mergeField.expand);
const lines = (o) => plain(D.ordered(o.view()).map((b) => D.runsText(b.runs)));

test('a join or a split shows at once and is taken back whole when it is refused', () => {
  const o = two();
  o.push([{ op: 'join', coll: 'blocks', id: 'b', to: 'a' }]);
  assert.deepEqual(lines(o), ['ab cd']);
  o.take();
  o.refuse(['b']);
  assert.deepEqual([lines(o), o.pending], [['ab ', 'cd'], 0]);
  o.push([{ op: 'split', coll: 'blocks', id: 'b', to: 'n', offset: 1, data: { at: 'c', type: 'paragraph' }, base: { runs: [{ t: 'cd' }] } }]);
  assert.deepEqual(lines(o), ['ab ', 'c', 'd']);
  o.take();
  o.push([{ ...typing('d', 'dd'), id: 'n' }]);
  o.refuse(['n']);
  assert.deepEqual([lines(o), o.pending], [['ab ', 'cd'], 0]);
});

test('typing never folds across a join, a split or a settled suggestion', () => {
  const step = { ...typing('ab ', 'ab x') }, next = typing('ab x', 'ab xy');
  for (const between of [{ op: 'join', coll: 'blocks', id: 'b', to: 'a' }, { op: 'split', coll: 'blocks', id: 'a', to: 'n', offset: 1, data: { at: 'aa', type: 'paragraph' }, base: { runs: [{ t: 'ab x' }] } },
    { ...typing('ab x', 'ab x'), settles: 's1' }]) {
    const o = two();
    o.push([step]);
    o.push([between]);
    o.push([next]);
    assert.equal(o.unsentOps().length, 3, between.op);
  }
});
