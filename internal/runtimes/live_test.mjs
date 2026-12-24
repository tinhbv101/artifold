import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';

const SRC = readFileSync(new URL('./files/live@1.js', import.meta.url), 'utf8');
const SHEET = readFileSync(new URL('./files/sheet-engine@1.js', import.meta.url), 'utf8');

// A context with manual timers and fake network, so connection paths run deterministically.
function load() {
  const timers = [];
  let now = 1000, tid = 0;
  const net = { posts: [], gets: [], replies: [], probe: 200, streams: [], hold: null, listeners: {} };
  class EventSource {
    constructor(url) {
      this.url = url;
      this.h = {};
      this.closed = false;
      net.streams.push(this);
    }
    addEventListener(name, fn) { this.h[name] = fn; }
    close() { this.closed = true; }
    emit(name, data) { this.h[name]?.({ data: JSON.stringify(data) }); }
  }
  const window = {};
  const ctx = {
    window,
    EventSource,
    AbortController,
    AbortSignal: { timeout: () => undefined },
    Date: { now: () => now },
    Math,
    setTimeout: (fn, ms = 0) => { timers.push({ id: ++tid, at: now + ms, fn }); return tid; },
    clearTimeout: (id) => { const i = timers.findIndex((t) => t.id === id); if (i >= 0) timers.splice(i, 1); },
    setInterval: () => 0,
    clearInterval: () => {},
    addEventListener: (name, fn) => { net.listeners[name] = fn; },
    removeEventListener: (name, fn) => { if (net.listeners[name] === fn) delete net.listeners[name]; },
    fetch: async (url, init) => {
      if (!init?.method) {
        net.gets.push(url);
        return { status: net.probe };
      }
      const body = JSON.parse(init.body);
      net.posts.push({ url, body });
      if (url.endsWith('/presence')) return { ok: true, status: 204, json: async () => ({}) };
      if (net.hold) await new Promise((r) => net.hold.push(r));
      const r = net.replies.shift() || { status: 200, body: { seq: 100 + net.posts.length } };
      return { ok: r.status === 200, status: r.status, json: async () => r.body || {} };
    },
  };
  vm.createContext(ctx);
  ctx.document = { readyState: 'loading', addEventListener() {} };
  vm.runInContext(SRC, ctx);
  vm.runInContext(SHEET, ctx);
  // Runs due timers in time order, letting awaited fetches settle in between.
  async function tick(ms) {
    const end = now + ms;
    for (;;) {
      await new Promise((r) => setImmediate(r));
      timers.sort((a, b) => a.at - b.at);
      const t = timers[0];
      if (!t || t.at > end) break;
      timers.shift();
      now = Math.max(now, t.at);
      t.fn(); // not awaited: a held reply must not stall the clock
    }
    now = end;
    await new Promise((r) => setImmediate(r));
  }
  return { Live: window.Live, S: window.SheetEngine, net, tick };
}

const { Live } = load();
const plain = (v) => JSON.parse(JSON.stringify(v));
const set = (id, data, coll = 'elements') => ({ op: 'set', coll, id, data });
const patch = (id, fields, coll = 'elements') => ({ op: 'patch', coll, id, fields });
const del = (id) => ({ op: 'delete', coll: 'elements', id });
const els = (st) => plain(st.elements || {});

test('applyOps: set replaces, patch merges top-level fields', () => {
  let { state } = Live.applyOps({}, [set('a', { type: 'shape', x: 1, text: 'hi' }), set('board', { v: 1 }, 'meta')]);
  assert.deepEqual(plain(state.meta), { board: { v: 1 } });
  state = Live.applyOps(state, [patch('a', { x: 5 })]).state;
  state = Live.applyOps(state, [patch('a', { text: 'yo' })]).state;
  assert.deepEqual(els(state), { a: { type: 'shape', x: 5, text: 'yo' } });
  state = Live.applyOps(state, [set('a', { type: 'text', x: 0, y: 0 })]).state;
  assert.deepEqual(els(state), { a: { type: 'text', x: 0, y: 0 } });
});

test('applyOps: null in a patch removes the field', () => {
  let { state } = Live.applyOps({}, [set('a', { type: 'shape', x: 1 })]);
  state = Live.applyOps(state, [patch('a', { x: null, type: null })]).state;
  assert.deepEqual(els(state), { a: {} });
});

test('applyOps: patch or delete on a missing or deleted record is skipped', () => {
  let { state } = Live.applyOps({}, [set('a', { x: 1 })]);
  state = Live.applyOps(state, [del('a')]).state;
  let r = Live.applyOps(state, [patch('a', { x: 2 }), del('a'), patch('missing', { x: 1 })]);
  assert.deepEqual(plain(r.skipped), ['a', 'a', 'missing']);
  assert.deepEqual(els(r.state), {});
  r = Live.applyOps(r.state, [set('b', { y: 1 }), patch('a', { x: 2 })]);
  assert.deepEqual(plain(r.skipped), ['a']);
  assert.deepEqual(els(r.state), { b: { y: 1 } });
});

test('applyOps: same id twice in one batch applies in order', () => {
  let r = Live.applyOps({}, [set('a', { x: 1 }), patch('a', { y: 2 })]);
  assert.deepEqual(els(r.state), { a: { x: 1, y: 2 } });
  r = Live.applyOps(r.state, [patch('a', { x: 5 }), del('a')]);
  assert.deepEqual(els(r.state), {});
  r = Live.applyOps({ elements: { b: { x: 1 } } }, [del('b'), set('b', { z: 10 })]);
  assert.deepEqual(els(r.state), { b: { z: 10 } });
  assert.deepEqual(plain(r.skipped), []);
});

test('applyOps never mutates its input and keeps unknown colls and fields', () => {
  const before = { elements: { a: { type: 'note', odd: [1, 2] } }, other: { k: { v: 1 } } };
  const snap = JSON.stringify(before);
  const { state } = Live.applyOps(before, [patch('a', { x: 3 }), set('n', { type: 'sticker' })]);
  assert.equal(JSON.stringify(before), snap);
  assert.deepEqual(plain(state.other), { k: { v: 1 } });
  assert.deepEqual(els(state).a, { type: 'note', odd: [1, 2], x: 3 });
});

test('applyOps: id and field named __proto__ are ordinary keys', () => {
  let { state } = Live.applyOps({}, [set('__proto__', { x: 1 })]);
  assert.equal(Object.hasOwn(state.elements, '__proto__'), true);
  state = Live.applyOps(state, [{ op: 'patch', coll: 'elements', id: '__proto__', fields: JSON.parse('{"__proto__":{"a":1}}') }]).state;
  assert.equal(JSON.stringify(state.elements['__proto__']).includes('"__proto__":{"a":1}'), true);
  const r = Live.applyOps(state, [del('__proto__')]);
  assert.deepEqual(Object.keys(r.state.elements), []);
});

test('applyOps skips a patch whose fields is not an object', () => {
  const start = { elements: { a: { x: 1 } } };
  for (const fields of [null, [1], 'x', 3]) {
    const r = Live.applyOps(start, [{ op: 'patch', coll: 'elements', id: 'a', fields }]);
    assert.deepEqual(plain(r.skipped), ['a']);
    assert.deepEqual(els(r.state), { a: { x: 1 } });
  }
});

test('invert round-trips set, patch and delete, in order', () => {
  const before = Live.applyOps({}, [set('a', { type: 'shape', x: 1, y: 2, text: 'hi' }), set('b', { type: 'text', x: 0, y: 0 })]).state;
  const ops = [
    set('n', { type: 'shape', x: 5, y: 5 }), patch('n', { text: 'new' }),
    patch('a', { x: 10, color: 'blue', text: null }),
    del('b'),
    set('a', { type: 'text', x: 3, y: 3 }), patch('a', { y: 4 }),
    patch('gone', { x: 1 }),
  ];
  const after = Live.applyOps(before, ops).state;
  const back = Live.applyOps(after, Live.invert(ops, before)).state;
  assert.deepEqual(plain(back), plain(before));
  assert.deepEqual(plain(Live.invert([patch('a', { x: 10, color: 'blue' })], before)), [patch('a', { x: 1, color: null })]);
  assert.deepEqual(plain(Live.invert([patch('gone', { x: 1 })], before)), []);
});

test('Outbox coalesces queued patches to one id and folds them into a queued set', () => {
  const ob = Live.Outbox({ elements: { a: { x: 0 }, b: { x: 0 } } });
  ob.push([patch('a', { x: 1 }), patch('b', { x: 1 })]);
  ob.push([patch('a', { y: 2 })]);
  ob.push([patch('a', { x: 3 })]);
  assert.deepEqual(plain(ob.take()), [patch('a', { x: 3, y: 2 }), patch('b', { x: 1 })]);
  assert.equal(ob.take(), null, 'one batch in flight at a time');
  ob.push([patch('a', { x: 4 })]);
  ob.push([set('n', { x: 1, t: 'a' }), patch('n', { x: 2, t: null }), del('b'), patch('b', { x: 9 })]);
  ob.ack(5, []);
  assert.deepEqual(plain(ob.take()), [patch('a', { x: 4 }), set('n', { x: 2 }), del('b'), patch('b', { x: 9 })]);
});

test('Outbox never folds a guarded op (if_seq) nor folds a later op into one', () => {
  const ob = Live.Outbox({ html: { a: { html: '' } } });
  const guarded = (fields, at) => ({ ...patch('a', fields, 'html'), if_seq: at });
  ob.push([patch('a', { html: 'x' }, 'html')]);
  ob.push([guarded({ html: 'y' }, 0)]);
  ob.push([patch('a', { html: 'z' }, 'html')]);
  ob.push([{ ...set('a', { html: 's' }, 'html'), if_seq: 4 }]);
  ob.push([patch('a', { html: 'w' }, 'html')]);
  assert.deepEqual(plain(ob.take()), [
    patch('a', { html: 'x' }, 'html'), guarded({ html: 'y' }, 0), patch('a', { html: 'z' }, 'html'),
    { ...set('a', { html: 's' }, 'html'), if_seq: 4 }, patch('a', { html: 'w' }, 'html'),
  ]);
});

test('Outbox caps a batch at 100 ops', () => {
  const ob = Live.Outbox({});
  ob.push(Array.from({ length: 150 }, (_, i) => set('e' + i, { x: i })));
  assert.equal(ob.take().length, 100);
  ob.ack(1, []);
  assert.equal(ob.take().length, 50);
});

test('Outbox keeps each push in one batch when it fits', () => {
  const ob = Live.Outbox({});
  ob.push(Array.from({ length: 60 }, (_, i) => set('a' + i, { x: i })));
  ob.push(Array.from({ length: 60 }, (_, i) => set('b' + i, { x: i })));
  assert.equal(ob.take().length, 60);
  ob.ack(1, []);
  assert.equal(ob.take().length, 60);
});

test('Outbox never folds a cell ahead of the record it needs', () => {
  const ob = Live.Outbox({ rows: { r1: { tab: 't', at: 'a0' } } });
  ob.push([patch('r1', { c1: { in: 1 } }, 'rows')]);
  ob.push([set('cX', { tab: 't', at: 'a5' }, 'cols'), patch('r1', { cX: { in: 2 } }, 'rows')]);
  assert.deepEqual(plain(ob.take(1)), [patch('r1', { c1: { in: 1 } }, 'rows')]);
  ob.ack(1, []);
  assert.deepEqual(plain(ob.take()).map((o) => o.coll), ['cols', 'rows']);
});

test('Outbox view is server state plus pending ops; acks prune once the stream reaches them', () => {
  const ob = Live.Outbox({ elements: { a: { x: 0 } } });
  ob.push([patch('a', { x: 1 })]);
  ob.take();
  ob.remote(1, [set('a', { x: 7, y: 7 })]);
  assert.deepEqual(els(ob.view()), { a: { x: 1, y: 7 } });
  assert.deepEqual(plain(ob.ack(2, [])), []);
  assert.deepEqual(els(ob.view()), { a: { x: 1, y: 7 } });
  assert.deepEqual(plain(ob.remote(2, [set('a', { x: 1, y: 7 })])), ['a']);
  assert.equal(ob.pending, 0);
  ob.push([patch('a', { x: 2 })]);
  ob.take();
  ob.remote(3, [set('a', { x: 2, y: 7 })]);
  ob.ack(3, []);
  assert.equal(ob.pending, 0);
  assert.deepEqual(els(ob.view()), { a: { x: 2, y: 7 } });
});

test('Outbox rollback on 409 restores server state for refused ids only and resends the rest', () => {
  const ob = Live.Outbox({ elements: { a: { x: 0 }, b: { x: 0 }, c: { x: 0 } } });
  ob.push([patch('a', { x: 1 }), patch('b', { x: 1 })]);
  ob.take();
  ob.push([patch('c', { x: 1 })]);
  assert.deepEqual(plain(ob.refuse(['b'])), ['b']);
  assert.deepEqual(els(ob.view()), { a: { x: 1 }, b: { x: 0 }, c: { x: 1 } });
  assert.deepEqual(plain(ob.take()), [patch('a', { x: 1 }), patch('c', { x: 1 })]);
});

test('Outbox: a refusal without ids drops the whole batch; retry keeps it', () => {
  const ob = Live.Outbox({ elements: { a: { x: 0 } } });
  ob.push([patch('a', { x: 1 }), set('n', { x: 1 })]);
  ob.take();
  ob.retry();
  assert.deepEqual(els(ob.view()), { a: { x: 1 }, n: { x: 1 } });
  assert.equal(ob.take().length, 2);
  assert.deepEqual(plain(ob.refuse(null)).sort(), ['a', 'n']);
  assert.deepEqual(els(ob.view()), { a: { x: 0 } });
  assert.equal(ob.take(), null);
  assert.equal(ob.pending, 0);
});

test('Outbox: skipped ids in a 200 reply are dropped from pending; reset keeps pending', () => {
  const ob = Live.Outbox({ elements: { a: { x: 0 } } });
  ob.push([patch('a', { x: 1 })]);
  ob.take();
  assert.deepEqual(plain(ob.ack(4, ['a'])), ['a']);
  ob.push([set('n', { x: 1 })]);
  ob.reset({ elements: { z: { x: 0 } } }, 9);
  assert.deepEqual(els(ob.view()), { z: { x: 0 }, n: { x: 1 } });
  assert.equal(ob.seq, 9);
});

test('Outbox refuse keeps queued edits to an existing refused record; only the batch rolls back', () => {
  const ob = Live.Outbox({ rows: { r1: { tab: 't', at: 'a0', a: { in: 1 } } } });
  ob.push([patch('r1', { a: { in: 2 } }, 'rows')]);
  ob.take();
  ob.push([patch('r1', { b: { in: 3 } }, 'rows')]);
  assert.deepEqual(plain(ob.refuse(['r1'])), ['r1']);
  assert.deepEqual(plain(ob.view().rows.r1), { tab: 't', at: 'a0', a: { in: 1 }, b: { in: 3 } });
  assert.deepEqual(plain(ob.take()), [patch('r1', { b: { in: 3 } }, 'rows')]);
});

test('Outbox refuse also drops queued undo patches that build on the refused text, not an unrelated undo', () => {
  const merge = (k, base, ours, cur) => (JSON.stringify(base) === JSON.stringify(cur) ? ours : cur);
  const patch = (base, to) => ({ op: 'patch', coll: 'rows', id: 'r1', undo: 1, fields: { a: to }, base: { a: base } });
  const chain = Live.Outbox({ rows: { r1: { a: '0' } } }, 1, merge);
  chain.push([patch('0', '1')]);
  chain.take();
  chain.push([patch('1', '2')]);
  chain.push([patch('2', '3')]);
  chain.refuse(['r1']);
  assert.equal(chain.pending, 0);
  const other = Live.Outbox({ rows: { r1: { a: '0' } } }, 1, merge);
  other.push([patch('0', '1')]);
  other.take();
  other.push([patch('0', 'x')]);
  other.refuse(['r1']);
  assert.deepEqual(plain(other.unsentOps().map((o) => o.fields)), [{ a: 'x' }]);
});

test('Outbox refuse keeps the undo steps after the one that takes the refused edit back, and those of other fields', () => {
  const merge = (k, base, ours, cur) => (JSON.stringify(base) === JSON.stringify(cur) ? ours : cur);
  const patch = (fields, base, more) => ({ op: 'patch', coll: 'blocks', id: 'b', fields, ...(base ? { base } : {}), ...more }), undo = { undo: 1 };
  const typed = Live.Outbox({ blocks: { b: { runs: 'one two' } } }, 1, merge);
  typed.push([patch({ runs: 'one two three' }, { runs: 'one two' })]);
  typed.take();
  typed.push([patch({ runs: 'one two' }, { runs: 'one two three' }, undo)]);
  typed.push([patch({ runs: 'one' }, { runs: 'one two' }, undo)]);
  typed.refuse(['b']);
  assert.equal(typed.view().blocks.b.runs, 'one');
  assert.equal(typed.pending, 1);
  const retyped = Live.Outbox({ blocks: { b: { type: 'paragraph', runs: 'one two' } } }, 1, merge);
  retyped.push([patch({ type: 'heading' })]);
  retyped.take();
  retyped.push([patch({ type: 'paragraph' }, null, undo)]);
  retyped.push([patch({ runs: 'one' }, { runs: 'one two' }, undo)]);
  retyped.refuse(['b']);
  assert.deepEqual(plain(retyped.view().blocks.b), { type: 'paragraph', runs: 'one' });
});

test('Outbox refuse drops queued ops for a refused new record', () => {
  const ob = Live.Outbox({ rows: {} });
  ob.push([set('r5', { tab: 't', at: 'a0' }, 'rows')]);
  ob.take();
  ob.push([patch('r5', { c1: { in: 1 } }, 'rows')]);
  assert.deepEqual(plain(ob.refuse(['r5'])), ['r5']);
  assert.equal(ob.take(), null);
  assert.equal(ob.pending, 0);
});

test('Outbox refuse of a new tab refuses its cols and rows, queued too, and strips cells in its cols', () => {
  const ob = Live.Outbox({ tabs: { t1: { name: 'A' } }, rows: { r0: { tab: 't1', at: 'a0' } } });
  ob.push([set('t9', { name: 'A' }, 'tabs'), set('c1', { tab: 't9', at: 'a0' }, 'cols'), set('r1', { tab: 't9', at: 'a0', c1: { in: 1 } }, 'rows')]);
  ob.take();
  ob.push([patch('r1', { c1: { in: 2 } }, 'rows'), patch('r0', { c1: { in: 3 }, k: { in: 4 } }, 'rows'), set('c2', { tab: 't9', at: 'a1' }, 'cols')]);
  assert.deepEqual(plain(ob.refuse(['t9'])).sort(), ['c1', 'c2', 'r0', 'r1', 't9']);
  assert.deepEqual(plain(ob.view()), { tabs: { t1: { name: 'A' } }, rows: { r0: { tab: 't1', at: 'a0', k: { in: 4 } } } });
  assert.deepEqual(plain(ob.take()), [patch('r0', { k: { in: 4 } }, 'rows')]);
});

test('Outbox refuse removes a refused new id from array fields, dropping the field when it matches the server', () => {
  const ob = Live.Outbox({ meta: { sheet: { tabs: ['t'] } }, rows: { r1: { tab: 't', at: 'a0', l: { in: ['t'] } } } });
  ob.push([set('t9', { name: 'B' }, 'tabs')]);
  ob.take();
  ob.push([patch('sheet', { tabs: ['t', 't9'] }, 'meta'), patch('x', { order: ['t9', 'u'], n: 1 }, 'meta')]);
  assert.deepEqual(plain(ob.refuse(['t9'])).sort(), ['sheet', 't9', 'x']);
  assert.deepEqual(plain(ob.take()), [patch('x', { order: ['u'], n: 1 }, 'meta')]);
});

test('Outbox reports a stripped merged op as refused only to the pushes that wrote the removed fields', () => {
  const ob = Live.Outbox({ rows: { r1: { tab: 't', at: 'a0' } } }), hits = [];
  const gC = ob.push([set('c201', { tab: 't', at: 'z' }, 'cols')]);
  const gA = ob.push([patch('r1', { c5: { in: 7 } }, 'rows')]);
  const gB = ob.push([patch('r1', { c201: { in: 8 } }, 'rows')]);
  ob.take();
  ob.refuse(['c201'], (own, id) => hits.push([[...own], id]));
  assert.deepEqual(plain(hits), [[[gC], 'c201'], [[gB], 'r1']]);
  assert.ok(!hits.some(([own]) => own.includes(gA)));
  assert.deepEqual(plain(ob.take()), [patch('r1', { c5: { in: 7 } }, 'rows')]);
});

test('Outbox refuse of a new col (413) strips its cells from the resent row patch', () => {
  const ob = Live.Outbox({ rows: { r1: { tab: 't', at: 'a0' } } });
  ob.push([set('c201', { tab: 't', at: 'z' }, 'cols'), patch('r1', { c201: { in: 5 } }, 'rows'), patch('r2', { c201: { in: 6 }, c3: { in: 1 } }, 'rows')]);
  ob.take();
  assert.deepEqual(plain(ob.refuse(['c201'])).sort(), ['c201', 'r1', 'r2']);
  assert.deepEqual(plain(ob.take()), [patch('r2', { c3: { in: 1 } }, 'rows')]);
});

test('Outbox dropAll discards queued and in-flight ops, keeps acked ones', () => {
  const ob = Live.Outbox({ elements: { a: { x: 0 } } });
  ob.push([patch('a', { x: 1 })]);
  ob.take();
  ob.ack(5, []);
  ob.push([patch('a', { y: 1 })]);
  ob.take();
  ob.push([set('n', { x: 1 })]);
  assert.deepEqual(plain(ob.dropAll()).sort(), ['a', 'n']);
  assert.equal(ob.busy, false);
  assert.deepEqual(els(ob.view()), { a: { x: 1 } });
});

test('Outbox ack keeps a skipped id that a set in the same batch applied', () => {
  const ob = Live.Outbox({ elements: {} });
  ob.push([patch('x', { y: 1 }), set('x', { x: 1 }), patch('z', { x: 1 })]);
  ob.take();
  ob.ack(3, ['x', 'z']);
  assert.deepEqual(els(ob.view()), { x: { x: 1 } });
  assert.equal(ob.pending, 2);
});

test('netSkipped: an id a set in the same batch applied is not skipped', () => {
  const ops = [patch('x', { y: 1 }), set('x', { x: 1 }), patch('z', { x: 1 }), patch('z', { y: 1 })];
  assert.deepEqual(plain(Live.netSkipped(ops, ['x', 'z', 'z'])), ['z']);
  assert.deepEqual(plain(Live.netSkipped(ops, [])), []);
});

// ---- connection ----
const HELLO = { seq: 3, me: { id: 1, name: 'An', canEdit: true, client: 'c1' }, liveToken: 'tok', snapshot: [{ coll: 'rows', id: 'r1', data: { tab: 't', at: 'a0' } }] };

function connected(opts = {}) {
  const env = load();
  const ev = { hello: 0, batches: [], settled: [], gone: [], status: [], notices: [], presence: [] };
  const c = env.Live.connect({
    base: '/t/pub',
    onHello: () => ev.hello++,
    onBatch: (ops, st, ids) => ev.batches.push(ids),
    onSettle: (ids) => ev.settled.push(ids),
    onGone: (ids) => ev.gone.push(ids),
    onStatus: (s) => ev.status.push(s),
    onNotice: (m) => ev.notices.push(m),
    onPresence: (p) => ev.presence.push(p),
    ...opts,
  });
  return { ...env, c, ev, stream: () => env.net.streams.at(-1) };
}

test('connect: hello loads the snapshot; send posts paced batches of at most 100 and resolves', async () => {
  const { c, ev, net, tick, stream } = connected();
  assert.equal(stream().url, '/t/pub/_live/stream');
  stream().emit('hello', HELLO);
  assert.equal(ev.hello, 1);
  assert.deepEqual(plain(c.state.rows), { r1: { tab: 't', at: 'a0' } });
  const p = c.send(Array.from({ length: 150 }, (_, i) => set('r' + (i + 10), { tab: 't', at: 'b' + i }, 'rows')));
  assert.equal(Object.keys(c.state.rows).length, 151, 'optimistic');
  await tick(0);
  const ops = net.posts.filter((x) => x.url.endsWith('/ops'));
  assert.equal(ops.length, 1);
  assert.equal(ops[0].url, '/t/tok/_live/ops');
  assert.equal(ops[0].body.ops.length, 100);
  await tick(50);
  assert.equal(net.posts.filter((x) => x.url.endsWith('/ops')).length, 1, 'paced: 100 ms between batches');
  await tick(60);
  assert.equal(net.posts.filter((x) => x.url.endsWith('/ops')).at(-1).body.ops.length, 50);
  assert.deepEqual(plain(await p), { ok: true, refused: [], skipped: [] });
});

test('connect: a 409 rolls back only the refused ids and reports them', async () => {
  const { c, ev, net, tick, stream } = connected();
  stream().emit('hello', HELLO);
  net.replies.push({ status: 409, body: { refused: ['r1'], error: 'Dòng quá lớn (giới hạn 200 KB)' } });
  const p = c.send([patch('r1', { c1: { in: 1 } }, 'rows'), set('r2', { tab: 't', at: 'a1' }, 'rows')]);
  await tick(500);
  const res = plain(await p);
  assert.equal(res.ok, false);
  assert.deepEqual(res.refused, ['r1']);
  assert.match(res.error, /200 KB/);
  assert.deepEqual(plain(c.state.rows.r1), { tab: 't', at: 'a0' });
  assert.ok(c.state.rows.r2);
  assert.deepEqual(plain(ev.settled[0]), [{ coll: 'rows', id: 'r1' }]);
  assert.match(ev.notices[0], /Không lưu được/);
});

test('connect: a send resolves once its own ops are acked, not after later edits to the same row', async () => {
  const { c, net, tick, stream } = connected();
  stream().emit('hello', HELLO);
  net.hold = [];
  const p1 = c.send([patch('r1', { a: { in: 1 } }, 'rows')]);
  await tick(0);
  let done1 = null;
  p1.then((r) => { done1 = r; });
  const p2 = c.send([patch('r1', { b: { in: 2 } }, 'rows')]);
  net.hold.splice(0).forEach((r) => r());
  net.hold = null;
  await tick(0);
  assert.deepEqual(plain(done1), { ok: true, refused: [], skipped: [] }, 'settled while r1 is still queued');
  net.replies.push({ status: 409, body: { refused: ['r1'] } });
  await tick(200);
  const r2 = plain(await p2);
  assert.equal(r2.ok, false);
  assert.deepEqual(r2.refused, ['r1']);
});

test('connect: a refused row keeps a queued edit to another cell of it', async () => {
  const { c, net, tick, stream } = connected();
  stream().emit('hello', HELLO);
  net.hold = [];
  const p1 = c.send([patch('r1', { a: { in: 2 } }, 'rows')]);
  await tick(0);
  const p2 = c.send([patch('r1', { b: { in: 3 } }, 'rows')]);
  net.replies.push({ status: 409, body: { refused: ['r1'] } });
  net.hold.splice(0).forEach((r) => r());
  net.hold = null;
  await tick(200);
  assert.equal((await p1).ok, false);
  assert.deepEqual(plain(await p2), { ok: true, refused: [], skipped: [] });
  assert.deepEqual(net.posts.filter((x) => x.url.endsWith('/ops')).at(-1).body.ops, [patch('r1', { b: { in: 3 } }, 'rows')]);
});

test('connect: a 413 drops the new col and its cells, and resends the other edits once', async () => {
  const { c, net, tick, stream } = connected();
  stream().emit('hello', HELLO);
  net.replies.push({ status: 413, body: { error: 'quá lớn' } });
  const p = c.send([set('c201', { tab: 't', at: 'z' }, 'cols'), patch('r1', { c201: { in: 5 }, c3: { in: 1 } }, 'rows')]);
  await tick(300);
  const res = plain(await p);
  assert.equal(res.ok, false);
  assert.deepEqual(res.refused.sort(), ['c201', 'r1']);
  const sent = net.posts.filter((x) => x.url.endsWith('/ops'));
  assert.equal(sent.length, 2);
  assert.deepEqual(sent[1].body.ops, [patch('r1', { c3: { in: 1 } }, 'rows')]);
  assert.deepEqual(plain(c.state.rows.r1), { tab: 't', at: 'a0', c3: { in: 1 } });
});

test('connect: close() settles pending sends and removes the unload guard', async () => {
  const { c, net, tick, stream } = connected();
  stream().emit('hello', HELLO);
  assert.equal(typeof net.listeners.beforeunload, 'function');
  net.hold = [];
  const p = c.send([patch('r1', { a: { in: 1 } }, 'rows')]);
  await tick(0);
  c.close();
  assert.deepEqual(plain(await p), { ok: false, refused: [], skipped: [], closed: true });
  assert.equal(net.listeners.beforeunload, undefined);
  assert.equal((await c.send([patch('r1', { a: { in: 2 } }, 'rows')])).ok, false);
});

test('connect: a 403 reconnects once for a fresh hello, a second 403 revokes', async () => {
  const { c, ev, net, tick, stream } = connected();
  stream().emit('hello', HELLO);
  net.replies.push({ status: 403 }, { status: 403 });
  const p = c.send([patch('r1', { c1: { in: 1 } }, 'rows')]);
  await tick(0);
  assert.equal(net.streams.length, 2, 'reconnected');
  assert.equal(stream().url, '/t/tok/_live/stream?since=3');
  assert.equal(c.outbox.pending, 1, 'edit kept for the retry');
  stream().emit('hello', { ...HELLO, snapshot: undefined, changes: [] });
  await tick(0);
  assert.equal(c.me.canEdit, false);
  assert.deepEqual(plain(ev.gone), [[{ coll: 'rows', id: 'r1' }]]);
  assert.equal((await p).ok, false);
  assert.equal(c.outbox.pending, 0);
});

test('connect: a view-only hello drops unsent edits and fires onGone', async () => {
  const { c, ev, stream } = connected();
  stream().emit('hello', HELLO);
  const p = c.send([patch('r1', { c1: { in: 1 } }, 'rows')]);
  stream().emit('hello', { ...HELLO, me: { ...HELLO.me, canEdit: false } });
  assert.deepEqual(plain(ev.gone), [[{ coll: 'rows', id: 'r1' }]]);
  assert.equal((await p).ok, false);
  assert.equal(c.outbox.pending, 0);
  assert.equal((await c.send([patch('r1', { x: 1 }, 'rows')])).ok, false);
});

test('connect: a member who may only suggest can still send ops', async () => {
  const { c, ev, stream } = connected();
  stream().emit('hello', { ...HELLO, me: { ...HELLO.me, canEdit: false, canSuggest: true } });
  c.send([patch('r1', { x: 1 }, 'rows')]);
  assert.equal(c.outbox.pending, 1);
  assert.deepEqual(plain(ev.gone), []);
});

test('connect: retries a broken stream; after 5 failures a 401/403/404 probe revokes', async () => {
  const { c, ev, net, tick, stream } = connected();
  stream().emit('hello', HELLO);
  net.probe = 403;
  for (let i = 0; i < 4; i++) {
    stream().onerror();
    await tick(40000);
  }
  assert.equal(net.gets.length, 0, 'no probe before the 5th failure');
  assert.equal(net.streams.length, 5);
  stream().onerror();
  await tick(0);
  assert.deepEqual(net.gets, ['/t/tok/_live/stream?since=3']);
  assert.equal(c.me.canEdit, false);
  assert.match(ev.status.at(-1), /Mất quyền truy cập/);
});

test('connect: a probe that fails (offline) keeps retrying', async () => {
  const { c, net, tick, stream } = connected();
  stream().emit('hello', HELLO);
  net.probe = 200;
  for (let i = 0; i < 6; i++) {
    stream().onerror();
    await tick(40000);
  }
  assert.equal(c.me.canEdit, true);
  assert.equal(net.streams.length, 7);
});

test('connect: presence is sent only after hello, paced, with the client id', async () => {
  const { c, net, tick, stream } = connected();
  c.presence({ selection: ['r1'] });
  await tick(500);
  assert.equal(net.posts.length, 0);
  stream().emit('hello', HELLO);
  await tick(0);
  c.presence({ selection: ['r2'] });
  c.presence({ selection: ['r3'] });
  await tick(200);
  const pres = net.posts.filter((x) => x.url.endsWith('/presence')).map((x) => x.body);
  assert.deepEqual(plain(pres), [{ selection: ['r1'], client: 'c1' }, { selection: ['r3'], client: 'c1' }]);
});

test('connect: stream batches update state and skip own presence', () => {
  const { c, ev, stream } = connected();
  stream().emit('hello', HELLO);
  stream().emit('batch', { seq: 4, ops: [patch('r1', { c1: { in: 5 } }, 'rows')] });
  stream().emit('batch', { seq: 4, ops: [patch('r1', { c1: { in: 6 } }, 'rows')] });
  assert.deepEqual(plain(c.state.rows.r1.c1), { in: 5 });
  assert.deepEqual(plain(ev.batches), [[{ coll: 'rows', id: 'r1' }]]);
  stream().emit('presence', { client: 'c1' });
  stream().emit('presence', { client: 'c2', by: { name: 'B' } });
  assert.deepEqual(plain(ev.presence), [{ client: 'c2', by: { name: 'B' } }]);
});

// The sheet keeps a Recalc in step from the {coll, id} refs the callbacks report.
function sheetSession() {
  const env = connected({
    onBatch: (ops, st, refs) => sync(refs),
    onSettle: (refs) => sync(refs),
  });
  const { c, S } = env;
  let rc = null;
  const now = new Date('2026-12-09T17:30:00Z');
  const check = (label) => assert.deepEqual(plain([...rc.values].sort()), plain([...S.evalAll(c.state, now)].sort()), label);
  function sync(refs) {
    if (!rc) return;
    rc.update(c.state, refs.map((r) => ({ op: 'set', coll: r.coll, id: r.id, data: c.state[r.coll]?.[r.id] })));
    check('after sync');
  }
  const snapshot = [
    { coll: 'meta', id: 'sheet', data: { v: 1, title: 't', tabs: ['t1'] } },
    { coll: 'tabs', id: 't1', data: { name: 'S' } },
    { coll: 'cols', id: 'c1', data: { tab: 't1', at: 'a0' } },
    { coll: 'cols', id: 'c2', data: { tab: 't1', at: 'a1' } },
    { coll: 'rows', id: 'r1', data: { tab: 't1', at: 'a0', c1: { in: 1 }, c2: { in: '=SUM({r:r1,c:c1}:{r:r9,c:c1})*2' } } },
    { coll: 'rows', id: 'r9', data: { tab: 't1', at: 'a1' } },
  ];
  env.stream().emit('hello', { ...HELLO, seq: 3, snapshot });
  rc = new S.Recalc(c.state, now);
  const edit = (ops) => {
    const p = c.send(ops);
    rc.update(c.state, ops);
    check('after send');
    return p;
  };
  return { ...env, rc, edit, check };
}

test('sheet + live: a refused cell patch and a refused new row keep Recalc equal to a full recompute', async () => {
  const { c, net, tick, edit, rc } = sheetSession();
  net.replies.push({ status: 409, body: { refused: ['r1'] } });
  const p1 = edit([patch('r1', { c1: { in: 50 } }, 'rows')]);
  await tick(500);
  assert.equal((await p1).ok, false);
  assert.equal(rc.values.get('t1 r1 c2').v, 2);
  net.replies.push({ status: 409, body: { refused: ['r5'] } });
  const p2 = edit([set('r5', { tab: 't1', at: 'a0V', c1: { in: 7 } }, 'rows')]);
  assert.equal(rc.values.get('t1 r1 c2').v, 16);
  await tick(500);
  assert.equal((await p2).ok, false);
  assert.equal(c.state.rows.r5, undefined);
  assert.equal(rc.values.get('t1 r1 c2').v, 2);
});

test('sheet + live: a confirmation that reveals another editor\'s newer value updates Recalc', async () => {
  const { c, net, tick, edit, rc, stream } = sheetSession();
  net.hold = [];
  const p = edit([patch('r1', { c1: { in: 5 } }, 'rows')]);
  await tick(0);
  // Own echo at seq 9, then someone else's set of the row at 10, both before the POST reply.
  stream().emit('batch', { seq: 9, ops: [patch('r1', { c1: { in: 5 } }, 'rows')] });
  stream().emit('batch', { seq: 10, ops: [set('r1', { tab: 't1', at: 'a0', c1: { in: 7 }, c2: { in: '=SUM({r:r1,c:c1}:{r:r9,c:c1})*2' } }, 'rows')] });
  assert.equal(rc.values.get('t1 r1 c2').v, 10, 'own pending edit still shown');
  net.hold.splice(0).forEach((r) => r());
  net.hold = null;
  net.replies.push({ status: 200, body: { seq: 9 } });
  await tick(0);
  assert.equal((await p).ok, true);
  assert.equal(c.state.rows.r1.c1.in, 7);
  assert.equal(rc.values.get('t1 r1 c2').v, 14);
});

test('connect: a send with a guarded op (if_seq) resolves with the seq of the batch that applied it; plain sends do not', async () => {
  const { c, net, tick, stream } = connected();
  stream().emit('hello', HELLO);
  net.replies.push({ status: 200, body: { seq: 41 } });
  const p = c.send([{ ...patch('r1', { a: 1 }, 'rows'), if_seq: 3 }]);
  await tick(0);
  assert.deepEqual(plain(await p), { ok: true, refused: [], skipped: [], seq: 41 });
  await tick(200);
  net.replies.push({ status: 200, body: { seq: 42 } });
  const q = c.send([patch('r1', { b: 1 }, 'rows')]);
  await tick(200);
  assert.deepEqual(plain(await q), { ok: true, refused: [], skipped: [] });
});

test('connect: a final hello renders the snapshot, closes the stream and never reconnects or posts', async () => {
  const { c, ev, net, tick, stream } = connected();
  // Editor rights and a live token, so presence or a flush would post if the hello did not stop.
  const FINAL = { ...HELLO, final: true };
  stream().emit('hello', FINAL);
  assert.equal(ev.hello, 1);
  assert.deepEqual(plain(c.state.rows), { r1: { tab: 't', at: 'a0' } });
  assert.equal(stream().closed, true, 'stream closed');
  c.presence({ selection: ['r1'] });
  // The server closes the stream after the hello: no lost-connection status, no retry.
  stream().onerror();
  await tick(120000);
  assert.equal(net.streams.length, 1);
  assert.equal(net.posts.length + net.gets.length, 0);
  assert.equal(ev.status.some((s) => /Mất/.test(s)), false);
  assert.equal(ev.status.at(-1), '');
});

test('connect: a normal hello keeps the stream open and reconnects after an error', async () => {
  const { net, tick, stream } = connected();
  stream().emit('hello', HELLO);
  assert.equal(stream().closed, false);
  stream().onerror();
  await tick(40000);
  assert.equal(net.streams.length, 2);
});

test('connect: a final hello closes the stream even when the UI hello throws', async () => {
  const { net, tick, stream } = connected({ onHello: () => { throw new Error('ui'); } });
  assert.throws(() => stream().emit('hello', { ...HELLO, final: true }), /ui/);
  assert.equal(stream().closed, true);
  stream().onerror();
  await tick(120000);
  assert.equal(net.streams.length, 1);
});

test('connect: readOnly keeps an editor read-only, as embedded pages are', async () => {
  const { c, stream } = connected({ readOnly: true });
  stream().emit('hello', HELLO);
  assert.equal(c.me.canEdit, false);
  assert.equal((await c.send([set('r9', { tab: 't', at: 'z' }, 'rows')])).ok, false);
});

test('connect: Live.connections lists open connections; outbox.unsentOps holds queued and in-flight ops until acked', async () => {
  const { Live, c, net, tick, stream } = connected();
  assert.equal(Live.connections.length, 1);
  assert.equal(Live.connections[0], c);
  stream().emit('hello', HELLO);
  net.hold = [];
  c.send([set('r9', { tab: 't', at: 'z' }, 'rows')]);
  await tick(200);
  c.send([patch('r1', { at: 'a1' }, 'rows')]);
  assert.deepEqual(plain(c.outbox.unsentOps()), [set('r9', { tab: 't', at: 'z' }, 'rows'), patch('r1', { at: 'a1' }, 'rows')]);
  const held = net.hold;
  net.hold = null;
  held.forEach((r) => r());
  await tick(500);
  assert.deepEqual(plain(c.outbox.unsentOps()), []);
  c.close();
  assert.equal(Live.connections.length, 0);
});

test('connect: a draft connection streams and saves through _live/draft and sends no presence', async () => {
  const { c, net, tick, stream } = connected({ draft: true });
  assert.equal(stream().url, '/t/pub/_live/draft/stream');
  stream().emit('hello', HELLO);
  c.presence({ selection: ['r1'] });
  c.send([set('r9', { tab: 't', at: 'b' }, 'rows')]);
  await tick(20000);
  assert.deepEqual(net.posts.map((x) => x.url), ['/t/tok/_live/draft/ops']);
  const r = await c.request('draft/publish', { picks: {} });
  assert.equal(r.status, 200);
  assert.equal(net.posts.at(-1).url, '/t/tok/_live/draft/publish');
});

test('connect: a draft ack settles its edits without a stream echo', async () => {
  const { c, net, tick, stream } = connected({ draft: true });
  stream().emit('hello', HELLO);
  c.send([set('r9', { tab: 't', at: 'b' }, 'rows')]);
  await tick(500);
  assert.equal(c.outbox.pending, 0);
  assert.ok(c.state.rows.r9);
  let prevented = false;
  net.listeners.beforeunload({ preventDefault: () => { prevented = true; } });
  assert.equal(prevented, false);
});

test('connect: a given live token opens the stream with it', () => {
  const { stream } = connected({ draft: true, liveToken: 'kept' });
  assert.equal(stream().url, '/t/kept/_live/draft/stream');
});

test('connect: a server with newer page code asks for a reload and forces nothing', async () => {
  const { c, ev, tick, stream } = connected();
  stream().emit('hello', { ...HELLO, build: 'a' });
  assert.equal(ev.status.at(-1), '');
  stream().onerror();
  await tick(5000);
  stream().emit('hello', { ...HELLO, build: 'a' });
  assert.equal(ev.status.at(-1), '');
  stream().onerror();
  await tick(5000);
  stream().emit('hello', { ...HELLO, build: 'b' });
  assert.equal(ev.status.at(-1), 'Có bản mới, tải lại trang');
  assert.equal(c.live, true);
  stream().onerror();
  await tick(5000);
  stream().emit('hello', { ...HELLO, build: 'b', me: { ...HELLO.me, canEdit: false } });
  assert.equal(ev.status.at(-1), '', 'a reader has nothing to lose');
});

test('connect: text the server could not follow is named; a delete that came second is not', async () => {
  const { c, ev, net, tick, stream } = connected();
  stream().emit('hello', HELLO);
  net.replies.push({ status: 200, body: { seq: 4, unfollowed: ['x.1.y'] } });
  c.send([patch('r1', { c1: 1 }, 'rows')]);
  await tick(500);
  assert.match(ev.notices.pop(), /có thể nằm sai chỗ/);
  net.replies.push({ status: 200, body: { seq: 4, skipped: ['r1'] } });
  c.send([{ op: 'delete', coll: 'rows', id: 'r1', base: { runs: [] } }]);
  await tick(500);
  assert.deepEqual(ev.notices, []);
  net.replies.push({ status: 200, body: { seq: 4, skipped: ['r1'] } });
  c.send([{ op: 'delete', coll: 'rows', id: 'r1' }]);
  await tick(500);
  assert.match(ev.notices.pop(), /Một số thay đổi/);
});
