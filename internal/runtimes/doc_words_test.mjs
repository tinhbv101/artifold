import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';
import { DocServer } from './docserver.mjs';

const read = (f) => readFileSync(new URL('./files/' + f, import.meta.url), 'utf8');
const clock = { now: 0, id: 0, timers: [] };
const later = (fn, ms = 0) => { clock.timers.push({ id: ++clock.id, at: clock.now + ms, fn }); return clock.id; };
const drop = (id) => { clock.timers = clock.timers.filter((t) => t.id !== id); };
let world = null, seed = 1;
const random = () => {
  seed = (seed + 0x6D2B79F5) | 0;
  let t = Math.imul(seed ^ (seed >>> 15), 1 | seed);
  t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
  return ((t ^ (t >>> 14)) >>> 0) / 0x100000000;
};
const R = (n) => Math.floor(random() * n);
const pick = (list) => list[R(list.length)];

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
  window, EventSource, AbortSignal: { timeout: () => undefined }, AbortController, Date: { now: () => clock.now },
  setTimeout: later, clearTimeout: drop, setInterval: () => 0, clearInterval() {}, addEventListener() {}, removeEventListener() {},
  document: { readyState: 'loading', addEventListener() {} },
  fetch: (url, init) => (init ? world.post(url, JSON.parse(init.body)) : Promise.resolve({ status: 200 })),
};
vm.createContext(ctx);
ctx.random = random;
vm.runInContext('Math.random = random', ctx);
for (const f of ['live@1.js', 'sheet-engine@1.js', 'doc-edit@1.js']) vm.runInContext(read(f), ctx);
const L = window.Live, D = window.DocEdit, E = window.SheetEngine, keys = { keyBetween: E.keyBetween, rekey: E.rekey };
const plain = (v) => JSON.parse(JSON.stringify(v));

class World extends DocServer {
  constructor(blocks) {
    super({ D, L }, blocks);
    this.log = [];
    this.streams = new Map();
    this.readers = new Set();
  }
  connect(es, url) {
    const who = /\/t\/(\w+)\//.exec(url)[1], q = new URLSearchParams(url.split('?')[1] || '');
    this.streams.set(who, es);
    es.at = 0;
    later(() => {
      if (es.closed) return;
      const since = Number(q.get('since') || 0), edit = !this.readers.has(who);
      const h = { seq: this.seq, me: { id: who, canEdit: edit, client: who }, liveToken: who, merge: true,
        applied: (q.get('sent') || '').split(',').filter((id) => this.ids.has(who + id)) };
      const recs = Object.entries(this.state.blocks).map(([id, data]) => ({ coll: 'blocks', id, data }));
      const gone = this.log.filter((b) => b.seq > since).flatMap((b) => b.ops).filter((o) => o.op === 'delete' && !this.state.blocks[o.id]);
      if (since) h.changes = [...recs, ...gone.map((o) => ({ coll: 'blocks', id: o.id, deleted: true }))];
      else h.snapshot = recs;
      if (since) h.moves = this.since(since);
      es.open = this.seq;
      this.emit(es, 'hello', h, 1 + R(80));
    }, 1 + R(80));
  }
  emit(es, name, data, ms) {
    es.at = Math.max(es.at, clock.now + ms);
    const raw = JSON.stringify(data);
    later(() => { if (!es.closed) es.h[name]?.({ data: raw }); }, es.at - clock.now);
  }
  cut(who) {
    const es = this.streams.get(who);
    if (es && !es.closed) es.onerror?.();
  }
  apply(who, ops) {
    const { reply, batch, changed } = super.apply(who, ops);
    if (batch) {
      this.log.push(batch);
      for (const es of this.streams.values()) if (es.open) this.emit(es, 'batch', batch, 1 + R(300));
    }
    this.tape?.push(plain({ who, ops, skipped: reply.skipped, unfollowed: reply.unfollowed, seq: this.seq, changed, moves: batch?.moves.length ? batch.moves : undefined }));
    return reply;
  }
  post(url, body) {
    const who = /\/t\/(\w+)\//.exec(url)[1];
    if (url.endsWith('/presence')) return Promise.resolve({ ok: true, status: 204, json: async () => ({}) });
    const lose = R(8);
    return new Promise((ok, no) => {
      later(() => {
        if (this.readers.has(who)) return ok({ ok: false, status: 403, json: async () => ({}) });
        if (lose === 0) return later(() => no(new Error('request lost')), R(200));
        const reply = this.apply(who, body.ops);
        later(() => (lose === 1 ? no(new Error('reply lost')) : ok({ ok: true, status: 200, json: async () => reply })), 1 + R(300));
      }, 1 + R(200));
    });
  }
}

const settle = () => new Promise((r) => setImmediate(r));
async function run(ms) {
  const end = clock.now + ms;
  for (;;) {
    await settle();
    clock.timers.sort((a, b) => a.at - b.at || a.id - b.id);
    if (!clock.timers.length || clock.timers[0].at > end) break;
    const t = clock.timers.shift();
    clock.now = Math.max(clock.now, t.at);
    t.fn();
  }
  clock.now = end;
}

const SPELL = 'bcdghklmnprstvx', VOWEL = 'aeiouy';
let made = 0;
function fresh() {
  let n = ++made * 7919 % 91125, w = '';
  for (let i = 0; i < 3; i++, n = Math.floor(n / 45)) w += SPELL[n % 45 % 15] + VOWEL[Math.floor(n % 45 / 15)] + (i ? '' : SPELL[made % 15]);
  return w;
}
function spots(runs) {
  const out = [];
  let at = 0, note = null;
  for (const r of D.normalize(runs)) {
    for (const m of r.t.matchAll(/[a-z]+/g)) {
      const last = out[out.length - 1], from = at + m.index, same = note === (r.s || '') + (r.k || '');
      if (m.index === 0 && same && last?.end === from) Object.assign(last, { end: from + m[0].length, word: last.word + m[0] });
      else out.push({ at: from, end: from + m[0].length, word: m[0] });
    }
    note = (r.s || '') + (r.k || '');
    at += r.t.length;
  }
  return out;
}
const MARK = 'cost';
const words = (runs) => spots(runs).map((x) => x.word).filter((w) => w !== MARK);
const viewWords = (st) => D.ordered(st).flatMap((b) => words(b.runs));
const show = (st) => D.ordered(st).map((b) => D.normalize(b.runs).map((r) => (r.s ? `[${r.k}${r.t}]` : r.t)).join('')).join(' | ');

class Person {
  constructor(who, book) {
    Object.assign(this, { who, book, typing: null, known: {}, notices: [], n: 0 });
    this.c = L.connect({ base: '/t/' + who, merge: D.mergeField, onLost: (ops) => this.lost(ops), onNotice: (m) => this.notices.push(m),
      onHello: (_, st) => this.see(st), onBatch: (_, st) => this.see(st), onSettle: (_, st) => this.see(st) });
    this.h = D.createHistory({ state: () => this.c.state, now: () => clock.now, frame: () => this.c.outbox.frame, apply: (ops) => this.c.send(ops) });
  }
  see(st) { for (const [id, b] of Object.entries(st.blocks || {})) this.known[id] = b; }
  id() { return this.who + 'n' + ++this.n; }
  lost(ops) {
    let last = null;
    for (const [id, list] of D.lostBlocks(ops, (k) => this.known[k]?.at)) {
      const typed = D.typedText(list), bs = D.ordered(this.c.state);
      if (typed) this.c.send(D.placeOps(bs, D.backAt(bs, this.known[id]?.at || '', last), { type: 'paragraph', ...typed }, last = this.id(), keys));
    }
    return true;
  }
  act(ops, kind) {
    if (!ops?.length) return;
    const st = this.c.state, based = D.withBase(ops, st), before = viewWords(st);
    if (kind !== 'settle') this.h.record(based, st);
    this.c.send(based);
    this.book.note(this, before, viewWords(this.c.state), false, kind === 'settle');
  }
  travel(redo) {
    const before = viewWords(this.c.state);
    if (redo) this.h.redo();
    else this.h.undo();
    this.book.note(this, before, viewWords(this.c.state), true);
  }
  patch(b, runs) { this.act([{ op: 'patch', coll: 'blocks', id: b.id, fields: { runs } }]); }
  put(b, at, end, text) {
    if (D.sliceRuns(b.runs, Math.max(0, at - 1), end + 1).some((x) => x.s)) return false;
    this.patch(b, D.concatRuns(D.sliceRuns(b.runs, 0, at), text ? [{ t: text }] : [], D.sliceRuns(b.runs, end)));
    return true;
  }
  step(mix) {
    const bs = D.ordered(this.c.state);
    if (this.typing) {
      const { part, rest, word } = this.typing;
      this.typing = null;
      for (const b of bs) {
        const s = spots(b.runs).find((x) => x.word === part);
        if (s && this.put(b, s.end, s.end, rest)) return void this.book.done(word);
      }
      return this.book.stopped(word);
    }
    const what = pick(mix), b = pick(bs);
    if (what === 'undo') return this.travel(false);
    if (what === 'redo') return this.travel(true);
    if (!b) return this.act(D.placeOps(bs, 0, { type: 'paragraph' }, this.id(), keys));
    const text = D.runsText(b.runs), ws = spots(b.runs), w = ws.length ? pick(ws) : null;
    if (what === 'mark') {
      const at = ws.flatMap((x, i) => (x.word === MARK && this.book.first.has(ws[i + 1]?.word) ? [i] : []));
      if (!at.length) return;
      const i = pick(at), word = fresh();
      if (this.put(b, ws[i].at, ws[i].end, word)) this.book.marked.set(word, ws[i + 1].word);
    } else if (what === 'type') {
      const word = fresh(), at = w ? (R(3) ? w.end : w.at) : text.length, lead = w && at === w.end ? ' ' : '', tail = w && at === w.at ? ' ' : '';
      const cutAt = R(2) && !tail ? 1 + R(word.length - 1) : word.length;
      if (cutAt < word.length) this.book.begin(word, word.slice(0, cutAt), this.who);
      if (!this.put(b, at, at, lead + word.slice(0, cutAt) + tail)) return this.book.stopped(word);
      if (cutAt < word.length) this.typing = { part: word.slice(0, cutAt), rest: word.slice(cutAt), word };
    } else if (what === 'retype' && w) this.put(b, w.at, w.end, w.word.slice(0, R(3)) + fresh() + w.word.slice(w.word.length - R(2)));
    else if (what === 'erase' && w) {
      const last = ws[Math.min(ws.length - 1, ws.indexOf(w) + R(3))];
      this.put(b, w.at, last.end + (text[last.end] === ' ' ? 1 : 0), '');
    } else if (what === 'split' && w) this.act(D.split(bs, b.id, R(2) ? w.at : w.end, this.id(), keys).ops);
    else if (what === 'join' && bs.indexOf(b) > 0 && !/[a-z]$/.test(D.runsText(bs[bs.indexOf(b) - 1].runs))) this.act(D.merge(bs, b.id)?.ops);
    else if (what === 'delete' && bs.length > 1) this.act([{ op: 'delete', coll: 'blocks', id: b.id }]);
    else if (what === 'suggest' && w && !D.sliceRuns(b.runs, w.at, w.end).some((r) => r.s)) {
      const s = this.id(), old = D.sliceRuns(b.runs, w.at, w.end).map((r) => ({ ...r, s, k: '-' }));
      this.patch(b, D.concatRuns(D.sliceRuns(b.runs, 0, w.at), old, [{ t: fresh(), s, k: '+' }], D.sliceRuns(b.runs, w.end)));
    } else if (what === 'settle') {
      const s = pick(D.suggestions(bs));
      if (!s) return;
      const ok = R(2) === 0;
      this.book.settle(this, s, ok);
      this.act(D.settleOps(bs, s.id, ok), 'settle');
    }
  }
}

class Book {
  constructor(start) {
    this.words = new Map();
    this.parts = new Map();
    this.settled = new Map();
    this.back = new Set();
    this.taken = new Set();
    this.marked = new Map();
    this.first = new Set(start);
    for (const w of start) this.words.set(w, { put: 1, cut: 0, back: 0 });
  }
  misplaced(st) {
    const all = D.ordered(st).flatMap((b) => spots(b.runs).map((x) => x.word));
    return [...this.marked].filter(([put, next]) => {
      const i = all.indexOf(put), j = all.indexOf(next);
      return i >= 0 && j >= 0 && (j < i || all.slice(i + 1, j).some((w) => this.first.has(w) || w === MARK));
    }).map(([put, next]) => put + ' before ' + next);
  }
  swapped(st) {
    const order = [...this.first], all = viewWords(st), at = all.filter((w) => all.indexOf(w) === all.lastIndexOf(w)).map((w) => order.indexOf(w)).filter((i) => i >= 0);
    return at.flatMap((n, i) => (i && n < at[i - 1] ? [order[n] + ' after ' + order[at[i - 1]]] : []));
  }
  entry(w) { return this.words.get(w) || this.words.set(w, { put: 0, cut: 0, back: 0 }).get(w); }
  begin(word, part, by) {
    Object.assign(this.entry(word), { open: true, by });
    this.parts.set(part, word);
  }
  done(word) { this.entry(word).open = false; }
  settle(p, s, ok) {
    const said = this.settled.get(s.id) || this.settled.set(s.id, { ok, by: new Set(), split: false, words: new Set(), sides: [s.inserted, s.deleted].map((t) => t.match(/[a-z]+/g) || []) }).get(s.id);
    if (said.ok !== ok) said.split = true;
    said.by.add(p.who);
    for (const w of (s.inserted + ' ' + s.deleted).match(/[a-z]+/g) || []) said.words.add(w);
  }
  stopped(word) { this.words.delete(word); }
  note(p, before, after, travel, settles) {
    const b = new Set(before), a = new Set(after);
    if (travel) for (const w of a) if (!b.has(w)) this.back.add(w);
    for (const w of a) if (!b.has(w) && !this.parts.has(w)) {
      const e = this.entry(w);
      e[travel ? 'back' : 'put']++;
      e.by ??= p.who;
    }
    if (!settles) for (const w of b) if (!a.has(w)) this.taken.add(w);
    for (const w of b) if (!a.has(w) && !this.parts.has(w)) (this.entry(w).cutBy ??= new Set()).add(p.who), this.entry(w).cut++;
  }
  check(st, dropped) {
    const count = new Map(), out = { words: 0, settled: 0, lost: [], doubled: [], returned: [], broken: [], strays: [], misplaced: this.misplaced(st), swapped: this.swapped(st) };
    const contested = new Set([...this.settled.values()].filter((x) => x.split).flatMap((x) => [...x.words]));
    for (const w of viewWords(st)) count.set(w, (count.get(w) || 0) + 1);
    const elsewhere = (id, w) => [...this.settled].some(([other, x]) => other !== id && x.words.has(w));
    for (const [id, { sides, split }] of this.settled) {
      if (!split || !sides[0].length || !sides[1].length) continue;
      if (sides.flat().some((w) => this.taken.has(w) || elsewhere(id, w) || this.back.has(w) || !this.words.has(w) || dropped.has(this.words.get(w).by))) continue;
      out.settled++;
      const [put, old] = sides.map((ws) => ws.filter((w) => count.has(w)).length);
      if (!put && !old) out.lost.push(sides.flat().join('/'));
      if (put && old) out.doubled.push(sides.flat().join('/'));
    }
    for (const [w, e] of this.words) {
      const n = count.get(w) || 0;
      count.delete(w);
      if (e.open) continue;
      out.words++;
      if (n > 1) out.doubled.push(w);
      if (contested.has(w)) continue;
      if (e.cut && !e.back && n && ![...e.cutBy].some((x) => dropped.has(x))) out.returned.push(w);
      if (!e.cut && !e.back && !n && !dropped.has(e.by)) out.lost.push(w);
    }
    for (const w of count.keys()) {
      const whole = this.words.get(this.parts.get(w));
      if (this.back.has(w)) continue;
      if (!this.parts.has(w)) out.broken.push(w);
      else if (whole && !whole.open && !whole.cut && !dropped.has(whole.by)) out.strays.push(w);
    }
    return out;
  }
}

const KINDS = ['lost', 'doubled', 'returned', 'broken', 'strays', 'misplaced', 'swapped'];
async function rounds(name, { people, rounds: total, steps, mix, revoke, marks, first = 0 }) {
  const sum = Object.fromEntries(['words', 'settled', ...KINDS].map((k) => [k, 0])), bad = [];
  for (let round = first; round < first + total; round++) {
    seed = 7000 * people + round * 13 + name.length;
    clock.timers = [];
    made = round * 97;
    const start = Array.from({ length: 3 }, () => Array.from({ length: 5 }, fresh));
    world = new World(Object.fromEntries(start.map((ws, i) => ['b' + i, { at: 'a' + i, type: 'paragraph', runs: [{ t: ws.map((w) => (marks ? MARK + ' ' : '') + w).join(' ') + ' ' }] }])));
    const book = new Book(start.flat()), ps = Array.from({ length: people }, (_, i) => new Person('c' + i, book)), trace = [], dropped = new Set();
    await run(1000);
    for (let i = 0; i < steps; i++) {
      const p = pick(ps);
      if (p.c.me.canEdit) p.step(mix);
      trace.push(`${p.who}: ${show(p.c.state)}`);
      if (R(15) === 0) world.cut('c' + R(people));
      if (revoke && i === steps - 3) {
        world.readers.add('c0');
        world.cut('c0');
      }
      await run(R(400));
    }
    for (const p of ps) if (p.typing && p.c.me.canEdit) p.step(mix);
    await run(200000);
    if (ps[0].notices.some((m) => /không còn quyền sửa/.test(m))) dropped.add('c0');
    const end = plain(world.state.blocks), out = book.check(world.state, dropped);
    for (const p of ps) {
      assert.equal(p.c.outbox.pending, 0, `${name} ${round}: ${p.who} still waits`);
      assert.deepEqual(plain(p.c.state.blocks), end, `${name} ${round}: ${p.who} ends with another text`);
      p.c.close();
    }
    for (const k of ['words', 'settled', ...KINDS]) sum[k] += out[k].length ?? out[k];
    if (KINDS.some((k) => out[k].length)) bad.push({ round, ...out, trace, end: show(world.state) });
  }
  return { sum, bad };
}

const EDITS = ['type', 'type', 'type', 'retype', 'retype', 'erase'];
const ALL = [...EDITS, ...EDITS, 'split', 'join', 'delete', 'undo', 'undo', 'redo', 'suggest', 'suggest', 'settle', 'settle'];
const PLANS = {
  'typing, retyping and deleting words': { mix: EDITS, allowed: 0 },
  'with undo': { mix: [...EDITS, 'undo', 'undo', 'redo'] },
  'with suggestions': { mix: [...EDITS, 'suggest', 'suggest', 'settle', 'settle'] },
  'with splits and joins': { mix: [...EDITS, 'split', 'join'] },
  'with splits, joins and undo': { mix: ['type', 'type', 'split', 'split', 'join', 'undo', 'undo', 'redo'] },
  'with deleted blocks': { mix: [...EDITS, 'delete'] },
  'with deleted blocks and undo': { mix: [...EDITS, 'delete', 'undo', 'redo'] },
  'with one word many times, splits and joins': { mix: ['mark', 'mark', 'mark', 'type', 'split', 'join'], marks: true },
  everything: { mix: ALL, revoke: true },
};
const ALLOWED = 0.001;
const rate = (sum) => KINDS.map((k) => `${k} ${(100 * sum[k] / sum.words).toFixed(3)}%`).join(', ');

test('the simulated server does what the server does: the shared recorded rounds', () => {
  for (const { start, batches } of JSON.parse(readFileSync(new URL('./testdata/doc_rounds.json', import.meta.url), 'utf8'))) {
    world = new World(start);
    batches.forEach((b, i) => {
      const before = world.state.blocks, r = world.apply(b.who, b.ops), now = world.state.blocks;
      assert.deepEqual([r.seq, r.skipped], [b.seq, b.skipped], `batch ${i}`);
      assert.deepEqual({ ...before, ...b.changed }, { ...Object.fromEntries(Object.keys(before).map((k) => [k, null])), ...now, ...Object.fromEntries(Object.entries(b.changed).filter(([, v]) => !v)) }, `batch ${i}`);
    });
  }
});

for (const [name, { allowed = ALLOWED, ...plan }] of Object.entries(PLANS)) {
  for (const people of [2, 3]) {
    test(`${name}, ${people} people: ${allowed ? 'at least 999 of 1000 words stay' : 'every word stays'} whole, once, until someone who saw it removes it`, async (t) => {
      const total = Number(process.env.WORD_ROUNDS || 60), { sum, bad } = await rounds(name, { people, rounds: total, steps: 25, ...plan });
      t.diagnostic(`${sum.words} words, ${sum.settled} suggestions accepted by one and rejected by another: ${rate(sum)}`);
      if (process.env.WORD_SHOW) for (const b of bad.slice(0, Number(process.env.WORD_SHOW))) console.log(JSON.stringify(b, null, 1));
      const wrong = KINDS.reduce((n, k) => n + sum[k], 0);
      assert.ok(wrong <= allowed * sum.words, `${wrong} of ${sum.words} words went wrong, in rounds ${bad.map((b) => b.round)}`);
    });
  }
}
