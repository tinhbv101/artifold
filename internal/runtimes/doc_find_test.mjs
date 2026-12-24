import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, writeFileSync } from 'node:fs';
import vm from 'node:vm';
import { DocServer } from './docserver.mjs';

const window = {}, ctx = { window, performance, setTimeout, document: { readyState: 'loading', addEventListener() {} } };
vm.createContext(ctx);
for (const f of ['live@1.js', 'sheet-engine@1.js', 'doc-edit@1.js', 'text-find@1.js', 'doc-find@1.js']) vm.runInContext(readFileSync(new URL('./files/' + f, import.meta.url), 'utf8'), ctx);
const D = window.DocEdit, L = window.Live, E = window.SheetEngine, T = window.TextFind, F = window.DocFind, keys = { keyBetween: E.keyBetween, rekey: E.rekey };
const plain = (v) => JSON.parse(JSON.stringify(v));
const eq = (a, b, ...m) => assert.deepEqual(plain(a), plain(b), ...m);
const run = (t) => (typeof t === 'string' ? (t ? [{ t }] : []) : t);
const page = (...list) => Object.fromEntries(list.map(([id, text, extra], i) => [id, { at: 'a' + String(i).padStart(4, '0'), type: 'paragraph', ...(extra?.rows ? {} : { runs: run(text) }), ...extra }]));
const texts = (st) => plain(D.ordered(st).map((b) => (b.rows ? b.rows.map((r) => r.map((c) => D.runsText(c)).join(',')).join(';') : D.runsText(b.runs)))).join('|');

function matches(blocks, query, o = {}) {
  const q = T.compile(query, o);
  return D.ordered({ blocks }).flatMap((b) => [...F.unitsOf(b)]).flatMap((unit) => [...T.find(unit.text, q)].map(([start, end]) => ({ unit, start, end })));
}

function room(blocks, ...names) {
  const server = new DocServer({ D, L }, blocks), people = {}, tape = [], late = [];
  for (const name of names) {
    let n = 0;
    const box = L.Outbox({ blocks: plain(blocks) }, 1, D.mergeField), failed = [], left = [];
    const send = (ops) => box.push(D.withBase(ops, box.view()));
    const p = people[name] = {
      box, failed, left, get text() { return texts(box.view()); }, get blocks() { return plain(box.view().blocks); }, id: () => name + ++n,
      act(ops) {
        const st = box.view(), based = D.withBase(ops, st);
        p.history.record(based, st);
        box.push(based);
      },
      type: (id, text) => p.act([{ op: 'patch', coll: 'blocks', id, fields: { runs: run(text) } }]),
      replace(found, to, o = {}) {
        const plan = F.plan(box.view().blocks, found, to, { q: T.compile(o.query ?? 'cũ'), cells: true, ...o });
        const change = F.change(plan.changes, { blocks: () => box.view().blocks, frame: () => box.frame, left: (n) => left.push(n) });
        p.history.add(change);
        send(plan.ops);
        return { ...plan, change };
      },
      sync(lose = () => false) {
        for (let ops = box.take(); ops; ops = box.take()) {
          const before = server.state.blocks, { reply, batch, changed } = server.apply(name, plain(ops)), lost = lose();
          tape.push({ was: before, ...plain({ who: name, ops, skipped: reply.skipped, seq: reply.seq, changed }) });
          if (lost) box.retry();
          else box.ack(reply.seq, reply.skipped, undefined, reply.repeated, reply.skipped_ops);
          for (const x of batch ? Object.values(people) : []) {
            if (x === p && (lost || late.length)) late.push(batch);
            else x.box.remote(batch.seq, batch.ops, batch.op_ids, batch.moves);
          }
        }
        for (const b of late.splice(0)) box.remote(b.seq, b.ops, b.op_ids, b.moves);
      },
    };
    p.history = D.createHistory({ state: () => box.view(), frame: () => box.frame, now: () => p.now ?? 0, failed: () => failed.push(1), apply: (ops) => send(ops) });
  }
  return { server, tape, ...people, get text() { return texts(server.state); } };
}

test('only the ops a move names are followed one by one', () => {
  const calls = [], merge = Object.assign((k, base, ours) => ours, { expand: (recs, o) => (calls.push(o.id), [o]) });
  const log = { moves: [{ op: 'split', coll: 'c', id: 'x', to: 'y', named: 'z', rest: ['w'] }] };
  const ids = ['a', 'x', 'b', 'y', 'z', 'w', 'c'], st = { c: Object.fromEntries(ids.map((id) => [id, { runs: 0 }])) };
  const r = L.applyOps(st, ids.map((id) => ({ op: 'patch', coll: 'c', id, fields: { runs: 1 }, base: { runs: 0 } })), merge, merge.expand, log);
  eq(calls, ['x', 'y', 'z', 'w']);
  assert.ok(ids.every((id) => r.state.c[id].runs === 1 && st.c[id].runs === 0));
});

test('replaced text takes the format of its first character and leaves the rest alone', () => {
  const blocks = page(['a', [{ t: 'giá ' }, { t: 'c', b: 1 }, { t: 'ũ', i: 1 }, { t: ' và ' }, { t: 'cũ', a: 'https://example.com/x' }, { t: '.', b: 1 }]], ['b', 'không có']);
  const { ops, left } = F.plan(blocks, matches(blocks, 'cũ'), 'mới', { q: T.compile('cũ') });
  eq(ops, [{ op: 'patch', coll: 'blocks', id: 'a', undo: 1, base: { runs: blocks.a.runs }, fields: { runs: [{ t: 'giá ' }, { t: 'mới', b: 1 }, { t: ' và ' }, { t: 'mới', a: 'https://example.com/x' }, { t: '.', b: 1 }] } }]);
  assert.equal(left.size, 0);
});

test('one operation per table, and only the chosen places change', () => {
  const blocks = page(['t', null, { type: 'table', rows: [[run('cũ'), run('x')], [run('y cũ cũ'), []]] }]);
  const found = matches(blocks, 'cũ');
  const { ops } = F.plan(blocks, [found[0], found[2]], 'mới', { q: T.compile('cũ'), cells: true });
  assert.equal(ops.length, 1);
  eq(ops[0].fields.rows, [[run('mới'), run('x')], [run('y cũ mới'), []]]);
  const no = F.plan(blocks, found, 'mới', { q: T.compile('cũ'), cells: false });
  eq([no.ops, [...no.left.values()]], [[], ['table', 'table', 'table']]);
});

test('suggestions strike the old text and add the new one, one suggestion a place', () => {
  const blocks = page(['a', [{ t: 'cũ', b: 1 }, { t: ' và cũ' }]]);
  let n = 0;
  const { ops } = F.plan(blocks, matches(blocks, 'cũ'), 'mới', { q: T.compile('cũ'), suggest: () => 's' + ++n });
  const { runs } = ops[0].fields;
  eq(D.runsText(D.baseRuns(runs)), 'cũ và cũ');
  eq(D.runsText(D.accept(runs)), 'mới và mới');
  assert.equal(D.accept(runs)[0].b, 1);
  assert.equal(new Set(runs.filter((r) => r.s).map((r) => r.s)).size, 2);
});

test('struck text is not found, and places in a pending suggestion are left out', () => {
  const blocks = page(['a', [{ t: 'cũ ' }, { t: 'cũ', s: 's1', k: '-' }, { t: 'cũ', s: 's1', k: '+' }, { t: ' c' }, { t: 'x', s: 's2', k: '-' }, { t: 'ũ' }]]);
  const found = matches(blocks, 'cũ');
  eq(found.map((m) => [m.start, m.end]), [[0, 2], [5, 7]]);
  eq(found.map((m) => F.pending(m.unit, m.start, m.end)), [false, true]);
});

test('a place that changed since the preview is left out, one that only moved is replaced', () => {
  const blocks = page(['a', 'cũ một cũ'], ['b', 'cũ'], ['c', 'cũ'], ['t', null, { type: 'table', rows: [[run('cũ')], [run('cũ')]] }]), found = matches(blocks, 'cũ');
  const now = page(['a', 'đầu cũ một cũng'], ['c', 'cũ'], ['t', null, { type: 'table', rows: [[run('cũ')]] }]);
  const { ops, left } = F.plan(now, found, 'mới', { q: T.compile('cũ', { word: true }), cells: true });
  assert.equal(texts(L.applyOps({ blocks: now }, ops, D.mergeField).state), 'đầu mới một cũng|mới|cũ');
  eq([...left.values()], ['changed', 'changed', 'changed', 'changed']);
});

test('a block that would pass the limits is left out whole', () => {
  const blocks = page(['a', 'cũ' + 'x'.repeat(19990)], ['b', 'cũ']);
  const { ops, left } = F.plan(blocks, matches(blocks, 'cũ'), 'y'.repeat(100), { q: T.compile('cũ') });
  eq([ops.map((o) => o.id), [...left.values()]], [['b'], ['long']]);
  const many = page(['a', 'cũ '.repeat(1100)]);
  let n = 0;
  assert.equal(F.plan(many, matches(many, 'cũ'), 'mới', { q: T.compile('cũ'), suggest: () => 's' + ++n }).left.size, 1100);
});

test('one undo takes back a replacement sent in several batches, and redo brings it again', () => {
  const list = Array.from({ length: 250 }, (_, i) => ['b' + i, `dòng ${i} cũ và cũ`]), blocks = page(...list);
  const r = room(blocks, 'an'), was = r.an.text;
  r.an.type('b0', 'dòng 0 cũ và cũ!');
  r.an.replace(matches(r.an.blocks, 'cũ'), 'mới');
  r.an.type('b0', 'dòng 0 mới và mới!?');
  r.an.sync();
  assert.ok(r.server.seq >= 3);
  assert.equal(r.text.match(/mới/g).length, 500);
  r.an.history.undo();
  r.an.history.undo();
  r.an.sync();
  assert.equal(r.text, was.replace('cũ và cũ', 'cũ và cũ!'));
  r.an.history.redo();
  r.an.sync();
  assert.equal(r.text.match(/mới/g).length, 500);
  r.an.history.undo();
  r.an.history.undo();
  assert.equal(r.an.text, was);
  eq(r.an.left, []);
});

test('undo keeps what others changed since, in the same words, beside them and across a split', () => {
  const r = room(page(['a', 'cũ một cũ hai cũ'], ['b', 'cũ ba'], ['c', 'x cũ y cũ'], ['d', 'cũ']), 'an', 'binh');
  r.an.replace(matches(r.an.blocks, 'cũ'), 'mới');
  r.an.sync();
  r.binh.type('a', 'mới một khác hai mới nữa');
  r.binh.act(D.split(D.ordered(r.binh.box.view()), 'c', 6, 'c2', keys).ops);
  r.binh.act([{ op: 'delete', coll: 'blocks', id: 'd' }]);
  r.binh.sync();
  r.an.history.undo();
  r.an.sync();
  assert.equal(r.text, 'cũ một khác hai cũ nữa|cũ ba|x cũ |y cũ');
  assert.equal(r.binh.text, r.text);
  eq(r.an.left, [2]);
  r.an.history.redo();
  r.an.sync();
  assert.equal(r.text, 'mới một khác hai mới nữa|mới ba|x mới |y mới');
});

test('undo in tables finds the cell again when rows were added, and suggestions someone accepted stay', () => {
  const r = room(page(['t', null, { type: 'table', rows: [[run('h')], [run('cũ')]] }], ['a', 'cũ rồi']), 'an', 'binh');
  const found = matches(r.an.blocks, 'cũ');
  r.an.replace(found.slice(0, 1), 'mới');
  r.an.sync();
  r.binh.act([{ op: 'patch', coll: 'blocks', id: 't', fields: { rows: [[run('h')], [run('thêm')], [run('mới')]] } }]);
  r.binh.sync();
  r.an.history.undo();
  r.an.sync();
  assert.equal(r.text, 'h;thêm;cũ|cũ rồi');
  r.an.replace(matches(r.an.blocks, 'cũ').slice(1), 'mới', { suggest: () => 's1' });
  r.an.sync();
  r.binh.act(D.settleOps(D.ordered(r.binh.box.view()), 's1', true));
  r.binh.sync();
  r.an.history.undo();
  r.an.sync();
  assert.equal(r.text, 'h;thêm;cũ|mới rồi');
  eq([r.an.left, r.an.failed], [[1], []]);
});

test('places the server refused are not part of the undo, and a deleted block is not brought back', () => {
  const r = room(page(['a', 'cũ'], ['b', 'cũ']), 'an', 'binh');
  r.binh.act([{ op: 'delete', coll: 'blocks', id: 'b' }]);
  const { change, ops, without } = r.an.replace(matches(r.an.blocks, 'cũ'), 'mới');
  r.binh.sync();
  r.an.sync();
  assert.equal(r.an.text, 'mới');
  eq(r.an.box.takeLost(), []);
  change.keep(without(new Set(ops.filter((o) => o.id === 'b'))));
  r.an.history.undo();
  eq([r.an.text, r.an.left], ['cũ', []]);
  const { change: none } = r.an.replace(matches(r.an.blocks, 'cũ'), 'mới');
  assert.equal(r.an.history.top, none);
  none.keep([]);
  r.an.history.drop(none);
  assert.notEqual(r.an.history.top, none);
});

test('replacing, undoing and redoing 5,000 blocks stays quick, also after blocks were split', () => {
  const blocks = page(...Array.from({ length: 5000 }, (_, i) => ['b' + i, `Đoạn ${i} có chữ cũ ở giữa một câu dài hơn một chút`]));
  for (const split of [false, true]) {
    const r = room(blocks, 'an');
    if (split) r.an.act(D.split(D.ordered(r.an.box.view()), 'b1', 4, 'n1', keys).ops);
    const found = matches(r.an.box.view().blocks, 'cũ'), took = {}, time = (name, f) => { const t = performance.now(); f(); took[name] = Math.round(performance.now() - t); };
    time('replace', () => r.an.replace(found, 'mới'));
    time('view', () => r.an.box.view());
    time('undo', () => r.an.history.undo());
    time('redo', () => r.an.history.redo());
    if (process.env.SHOW) console.log(split, took);
    assert.equal(r.an.text.match(/mới/g).length, 5000);
    assert.ok(Object.values(took).every((ms) => ms < 3000), JSON.stringify(took));
  }
});

for (const [text, query, gone] of [['xx----yy', '-', 'xxyy'], ['abab', 'ab', ''], ['    if', '  ', 'if'], ['a - - b', '- ', 'a b']]) {
  for (const where of ['a block', 'a table cell']) {
    test(`undo brings back every neighbouring match that was replaced by nothing: "${text}" in ${where}`, () => {
      const r = room(where === 'a block' ? page(['a', text]) : page(['a', null, { type: 'table', rows: [[run('h'), run(text)]] }]), 'an'), [was, now] = where === 'a block' ? [text, gone] : [`h,${text}`, `h,${gone}`];
      r.an.replace(matches(r.an.blocks, query), '', { query });
      for (const want of [now, was, now, was]) {
        r.an.sync();
        assert.equal(r.text, want);
        if (want === now) r.an.history.undo();
        else r.an.history.redo();
      }
      eq(r.an.left, []);
    });
  }
}

const HEAVY = {
  'a name of four words': ['Công ty ABC cũ', 'Tập đoàn XYZ mới', 140, (i) => `Công ty ABC cũ số${i} `],
  'a comma, deleted': [',', '', 260, (i) => `m${i}, `],
  'a short word': ['foo', 'bar', 500, (i) => `foo ${i} `],
  'a name of four words, 500 times': ['Công ty ABC cũ', 'Tập đoàn XYZ mới', 500, (i) => `Công ty ABC cũ ${i} `],
};
const heavy = ([query, to, n, piece]) => ({ query, to, text: Array.from({ length: n }, (_, i) => piece(i)).join('') });
const edited = (text, word, at) => (at === 'ends' ? `${word}a ${text}${word}b` : text.replace(/^([^]*?\D50,?) /, `$1 ${word}a ${word}b `));

for (const [name, spec] of Object.entries(HEAVY)) {
  for (const cell of [false, true]) {
    for (const at of ['ends', 'middle']) {
      test(`someone edits the ${at} of a block while many places are pending: ${name}${cell ? ', in a table' : ''}`, () => {
        const { query, to, text } = heavy(spec), shape = (t) => (cell ? { rows: [[run('h'), run(t)]] } : { runs: run(t) });
        const r = room({ a: { at: 'a0', type: cell ? 'table' : 'paragraph', ...shape(text) } }, 'an', 'binh'), all = (t) => (cell ? 'h,' : '') + t;
        const theirs = (word) => {
          const now = r.binh.text.slice(cell ? 2 : 0), next = edited(now, word, at);
          assert.notEqual(next, now);
          r.binh.act([{ op: 'patch', coll: 'blocks', id: 'a', fields: shape(next) }]);
          r.binh.sync();
          r.an.sync();
        };
        r.an.replace(matches(r.an.blocks, query), to, { query });
        theirs('một');
        const one = edited(text, 'một', at);
        assert.equal(r.text, all(one.replaceAll(query, to)));
        r.an.history.undo();
        theirs('hai');
        const two = edited(one, 'hai', at);
        assert.equal(r.text, all(two));
        r.an.history.redo();
        theirs('ba');
        assert.equal(r.text, all(edited(two, 'ba', at).replaceAll(query, to)));
        eq([r.an.text, r.an.left], [r.text, []]);
      });
    }
  }
}

for (const what of ['typed words', 'a change of the block type', 'a whole replacement']) {
  test(`when the server refuses ${what}, an undo of what was saved before stays`, () => {
    const r = room(page(['a', 'cũ']), 'an');
    r.an.type('a', 'cũ hai');
    r.an.sync();
    r.an.now = 60000;
    if (what === 'typed words') r.an.type('a', 'cũ hai ba');
    else if (what === 'a whole replacement') r.an.replace(matches(r.an.blocks, 'cũ'), 'mới');
    else r.an.act([{ op: 'patch', coll: 'blocks', id: 'a', fields: { type: 'heading', level: 1 } }]);
    r.an.box.take();
    r.an.history.undo();
    r.an.history.undo();
    assert.equal(r.an.text, 'cũ');
    r.an.box.refuse(['a']);
    assert.equal(r.an.text, 'cũ');
    r.an.sync();
    eq([r.text, r.an.blocks.a.type], ['cũ', 'paragraph']);
  });
}

test('when only a part of a block was refused, the rest stays counted and can be undone', () => {
  const { query, to, text } = heavy(HEAVY['a name of four words']), r = room(page(['a', text]), 'an'), was = r.an.blocks;
  const { ops, without } = F.plan(was, matches(was, query), to, { q: T.compile(query) });
  assert.ok(ops.length > 2);
  const kept = ops.filter((_, i) => i !== 1), left = [];
  let now = L.applyOps({ blocks: was }, kept, D.mergeField).state;
  const change = F.change(without(new Set([ops[1]])), { blocks: () => now.blocks, frame: () => null, left: (n) => left.push(n) });
  now = L.applyOps(now, change.turn().ops, D.mergeField).state;
  eq([texts(now), left], [text, []]);
});

test('a block of many formatted pieces is replaced and undone quickly', () => {
  const runs = Array.from({ length: 1400 }, (_, i) => ({ t: 'cũ ', ...(i % 2 ? { b: 1 } : {}) })), r = room(page(['a', runs]), 'an'), took = {};
  const time = (name, f) => { const t = performance.now(); f(); took[name] = Math.round(performance.now() - t); };
  const found = matches(r.an.blocks, 'cũ');
  time('replace', () => r.an.replace(found, 'mới'));
  time('undo', () => r.an.history.undo());
  if (process.env.SHOW) console.log(took);
  assert.equal(r.an.text, 'cũ '.repeat(1400));
  assert.ok(Object.values(took).every((ms) => ms < 1000), JSON.stringify(took));
});

function dice(seed) {
  const random = () => {
    seed = (seed + 0x6D2B79F5) | 0;
    let t = Math.imul(seed ^ (seed >>> 15), 1 | seed);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 0x100000000;
  };
  const R = (n) => Math.floor(random() * n);
  return { R, pick: (list) => list[R(list.length)] };
}
const FORMATS = [{}, {}, {}, { b: 1 }, { i: 1 }, { b: 1, c: 1 }, { a: 'https://example.com/x' }];
function formatted(text, { R, pick }) {
  const out = [];
  for (let at = 0, n; at < text.length; at += n) out.push({ t: text.slice(at, at + (n = 1 + R(12))), ...pick(FORMATS) });
  return plain(D.normalize(out));
}
const cellsOf = (b) => (b.rows ? b.rows.flat() : [b.runs]);
const recordOf = (i, texts, d) => ({ at: 'a' + i, ...(texts.length > 1 ? { type: 'table', rows: texts.map((t) => [formatted(t, d)]) } : { type: 'paragraph', runs: formatted(texts[0], d) }) });
const ALONE = [['-', ''], ['ab', ''], ['  ', ''], ['- ', ''], ['a', 'aa'], ['ab', 'xabyab'], ['-', '--'], ['b', 'ế'], ['a b', 'c'], ['ab', 'ab-ab '], ['a', '👍🏽'], ['A', 'a'], ['aa', 'a']];
const ALONE_ROUNDS = Number(process.env.FIND_ROUNDS || 1500), SHARED_ROUNDS = Number(process.env.FIND_ROUNDS || 400);

test('random documents, nobody else editing: replace, undo and redo give exactly the expected text and formats', () => {
  let lost = 0, places = 0;
  for (let round = 0; round < ALONE_ROUNDS; round++) {
    const d = dice(round * 31 + 5), { R, pick } = d, [query, to] = pick(ALONE), exact = R(2) === 0;
    const piece = () => pick(['a', 'b', 'ab', ' ', '-', '- ', '  ', 'A', 'x', 'tiếng', ', ', '7', query, query, query]);
    const texts = () => Array.from({ length: R(25) }, piece).join('');
    const blocks = Object.fromEntries(Array.from({ length: 1 + R(3) }, (_, i) => ['b' + i, recordOf(i, Array.from({ length: R(4) ? 1 : 2 }, texts), d)]));
    const r = room(blocks, 'an'), was = r.an.blocks, all = matches(was, query, { exact }), some = R(3) ? all : all.filter(() => R(2));
    const suggest = R(4) === 0 && !Object.values(blocks).some((b) => b.rows) ? () => 's' + ++places : null, lose = () => R(4) === 0 && (lost++, true);
    const want = Object.fromEntries(Object.entries(was).map(([id, b]) => [id, cellsOf(b).map((runs, i) => {
      const text = D.runsText(runs);
      let out = '', at = 0;
      for (const m of some.filter((x) => x.unit.id === id && (!b.rows || x.unit.cell[0] === i))) out += text.slice(at, m.start) + to, at = m.end;
      return out + text.slice(at);
    })]));
    r.an.replace(some, to, { query, suggest });
    places += some.length;
    const now = () => Object.fromEntries(Object.entries(r.an.blocks).map(([id, b]) => [id, cellsOf(b).map((runs) => D.runsText(suggest ? D.accept(runs) : runs))]));
    let replaced = null;
    const same = (step) => {
      const note = `round ${round}, "${query}" by "${to}", ${step}`;
      if (R(3)) r.an.sync(lose);
      if (step.startsWith('undo')) return eq(r.an.blocks, was, note);
      eq(now(), want, note);
      eq(r.an.blocks, replaced ??= r.an.blocks, note);
    };
    same('replace');
    for (const step of some.some((m) => m.unit.raw.slice(m.start, m.end) !== to) ? ['undo', 'redo', 'undo again', 'redo again'] : []) {
      if (step.startsWith('undo')) r.an.history.undo();
      else r.an.history.redo();
      same(step);
    }
    r.an.sync(lose);
    eq([r.server.state.blocks, r.an.left, r.an.failed], [r.an.blocks, [], []], `round ${round}`);
  }
  assert.ok(lost > ALONE_ROUNDS / 10 && places > ALONE_ROUNDS);
});

const pastTheLimit = (o, rec) => {
  const [base, ours, cur] = [o.base, o.fields, rec].map((x) => (x.rows ? x.rows.flat() : [x.runs]));
  return base.reduce((sum, b, i) => sum + D.mergeCost(b, ours[i]) + D.mergeCost(b, cur[i]), 0) >= 500000;
};
const TARGETS = [['cũ', 'mới'], ['Công ty cũ', 'Tập đoàn mới'], ['cũ', 'cũ mới'], ['cũ', 'rất cũ mà cũ'], ['Công ty cũ', 'cty'], ['cũ ', ''], ['Công ty cũ ', ''], ['cũ', '']];
test('random documents, someone else editing: no word is lost or doubled by replace, undo and redo', () => {
  let edits = 0, lost = 0, heavyRounds = 0, all = 0, told = 0;
  const overs = new Set();
  for (let round = 0; round < SHARED_ROUNDS; round++) {
    const d = dice(round * 17 + 3), { R, pick } = d, [query, to] = pick(TARGETS), big = round % 50 === 0, target = query.trim();
    let made = 0;
    const word = (lead) => lead + round + 'x' + ++made;
    const words = () => Array.from({ length: big ? 700 : 3 + R(30) }, () => (R(3) ? word('w') : target)).join(' ') + ' ';
    const r = room(Object.fromEntries(Array.from({ length: 1 + R(2) }, (_, i) => ['b' + i, recordOf(i, R(4) ? [words()] : [words(), words()], d)])), 'an', 'binh');
    heavyRounds += big;
    const lose = () => R(4) === 0 && (lost++, true), inText = () => r.text.match(/[wv]\d+x\d+/g) || [];
    let order = inText(), over = false;
    const theirs = () => {
      for (let n = R(3); n >= 0; n--) {
        const id = pick(Object.keys(r.binh.blocks)), b = r.binh.blocks[id], i = R(cellsOf(b).length), runs = D.normalize(cellsOf(b)[i]), text = D.runsText(runs);
        const spots = [...text.matchAll(/[wv]\d+x\d+/g)];
        if (!spots.length) continue;
        const at = pick(spots), own = word('v');
        let next;
        if (R(3)) next = D.concatRuns(D.sliceRuns(runs, 0, at.index), [{ t: own + ' ' }], D.sliceRuns(runs, at.index)), order.splice(order.indexOf(at[0]), 0, own);
        else next = D.concatRuns(D.sliceRuns(runs, 0, at.index), D.sliceRuns(runs, at.index + at[0].length + (text[at.index + at[0].length] === ' ' ? 1 : 0))), order = order.filter((w) => w !== at[0]);
        r.binh.act([{ op: 'patch', coll: 'blocks', id, fields: b.rows ? { rows: b.rows.map((row, k) => (k === i ? [next] : row)) } : { runs: next } }]);
        edits++;
      }
    };
    const count = (word) => r.text.split(/[^\p{L}\p{N}]+/u).filter((w) => w === word).length;
    const seen = Object.fromEntries([...new Set((target + ' ' + to).split(' ').filter(Boolean))].map((w) => [w, count(w)])), places = matches(r.an.blocks, query).length;
    const many = (text, w) => text.split(' ').filter((x) => x === w).length;
    const stuck = { undo: 0, redo: 0 };
    const check = (step) => {
      const back = step.startsWith('undo'), missing = r.an.left.splice(0).reduce((a, b) => a + b, 0);
      stuck[back ? 'undo' : 'redo'] += missing;
      told += missing;
      all += places;
      const note = `round ${round}, "${query}" by "${to}", ${step}: ${r.text.slice(0, 1500)}`;
      over ||= r.tape.splice(0).some((b) => b.ops.some((o) => pastTheLimit(o, b.was[o.id])));
      if (over) {
        const now = inText();
        eq([order.filter((w) => !now.includes(w)), now.filter((w, i) => now.indexOf(w) !== i)], [[], []], note);
        return void overs.add(round);
      }
      eq(inText(), order, note);
      for (const [w, n] of Object.entries(seen)) assert.equal(count(w), n + (back ? stuck.undo : places - stuck.redo) * (many(to, w) - many(query, w)), `${w} in ${note}`);
      eq([r.an.blocks, r.binh.blocks], [r.server.state.blocks, r.server.state.blocks], note);
    };
    for (const step of ['replace', 'undo', 'redo', 'undo again']) {
      if (step === 'replace') r.an.replace(matches(r.an.blocks, query), to, { query });
      else if (step.startsWith('undo')) r.an.history.undo();
      else r.an.history.redo();
      theirs();
      for (const p of R(2) ? [r.binh, r.an] : [r.an, r.binh]) p.sync(lose);
      check(step);
      if (over) break;
    }
  }
  if (process.env.SHOW) console.log({ edits, lost, heavyRounds, all, told, overs });
  assert.ok(overs.size <= heavyRounds);
  assert.ok(told < all / 1000, `${told} of ${all} places did not come back`);
  assert.ok(edits > SHARED_ROUNDS && lost > SHARED_ROUNDS / 10 && heavyRounds > 5);
});

const FIXTURE = new URL('./testdata/doc_find_rounds.json', import.meta.url);
function recorded(spec, n, steps) {
  const { query, to, text } = heavy([spec[0], spec[1], n, spec[3]]), start = { a: { at: 'a0', type: 'paragraph', runs: run(text) } }, r = room(start, 'c0', 'c1');
  const undo = () => r.c0.history.undo(), redo = () => r.c0.history.redo();
  [() => r.c0.replace(matches(r.c0.blocks, query), to, { query }), undo, redo, undo].slice(0, steps).forEach((act, i) => {
    act();
    r.c1.type('a', edited(r.c1.text, 'họ' + i, i % 2 ? 'middle' : 'ends'));
    r.c1.sync();
    r.c0.sync();
  });
  return { start, batches: r.tape.map(({ was, ...b }) => b), want: [0, 1, 2, 3].slice(0, steps).reduce((t, i) => edited(t, 'họ' + i, i % 2 ? 'middle' : 'ends'), text).replaceAll(query, steps % 2 ? to : query) };
}
if (process.env.FIND_RECORD) {
  const specs = Object.values(HEAVY), rounds = process.env.FIND_RECORD === 'fixture' ? [[specs[0], 140, 3], [specs[1], 300, 4], [specs[2], 500, 2], [specs[3], 300, 1]] : specs.flatMap((s) => [[s, 500, 4], [s, 900, 3]]);
  writeFileSync(process.env.FIND_RECORD === 'fixture' ? FIXTURE : process.env.FIND_RECORD, '[' + rounds.map((r) => JSON.stringify(recorded(...r))).join(',\n') + ']\n');
}

test('the recorded replacements, which the Go server replays too, end with every place replaced and every other edit kept', () => {
  for (const { start, batches, want } of JSON.parse(readFileSync(FIXTURE, 'utf8'))) {
    const server = new DocServer({ D, L }, start);
    batches.forEach((b, i) => {
      const { reply, changed } = server.apply(b.who, b.ops);
      eq([reply.seq, reply.skipped, changed], [b.seq, b.skipped, b.changed], `batch ${i}`);
    });
    assert.equal(texts(server.state), want);
  }
});
