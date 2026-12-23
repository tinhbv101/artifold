import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';

const window = {}, ctx = { window, document: { readyState: 'loading', addEventListener() {} } };
vm.createContext(ctx);
for (const f of ['live@1.js', 'sheet-engine@1.js', 'doc-edit@1.js']) vm.runInContext(readFileSync(new URL('./files/' + f, import.meta.url), 'utf8'), ctx);
const D = window.DocEdit, L = window.Live, E = window.SheetEngine, keys = { keyBetween: E.keyBetween, rekey: E.rekey };
const plain = (v) => JSON.parse(JSON.stringify(v));
const run = (t) => (t ? [{ t }] : []);
const doc = (...list) => ({ blocks: Object.fromEntries(list.map(([id, text, extra], i) => [id, { at: 'a' + i, type: 'paragraph', runs: run(text), ...extra }])) });
const texts = (st) => plain(D.ordered(st).map((b) => (b.rows ? b.rows.map((r) => r.map((c) => D.runsText(c))) : D.runsText(b.runs))));
const patch = (id, text) => ({ op: 'patch', coll: 'blocks', id, fields: { runs: run(text) } });

function meet(start, mine, theirs) {
  const ops = [mine, theirs].map((f) => D.withBase(f(D.ordered(start)), start));
  return ops.map((first, i) => {
    let st = start, lost = [];
    for (const list of [first, ops[1 - i]]) {
      const r = L.applyOps(st, list, D.mergeField);
      st = r.state;
      lost.push(...list.filter((o) => r.skipped.includes(o.id)));
    }
    return { texts: texts(st), lost: plain(lost.length ? D.typedText(lost) : null) };
  });
}

test('typing while someone splits the block is kept where it was typed', () => {
  const split = (bs) => D.split(bs, 'a', 4, 'n', keys).ops;
  const start = doc(['a', 'Xin chào'], ['z', 'cuối']);
  for (const r of meet(start, split, () => [patch('a', 'Ồ Xin chào')])) assert.deepEqual(r.texts, ['Ồ Xin ', 'chào', 'cuối']);
  const [after, before] = meet(start, split, () => [patch('a', 'Xin chào bạn')]);
  assert.deepEqual(after.texts, ['Xin  bạn', 'chào', 'cuối']);
  assert.deepEqual(before.texts, ['Xin ', 'chào bạn', 'cuối']);
});

test('typing while someone joins the block to the one before is kept', () => {
  const join = (bs) => D.merge(bs, 'b').ops, start = doc(['a', 'một'], ['b', 'hai']);
  for (const r of meet(start, join, () => [patch('a', 'một!')])) assert.deepEqual(r.texts.map((t) => [...t].sort().join('')), ['!mộthai'].map((t) => [...t].sort().join('')));
  const [after, before] = meet(start, join, () => [patch('b', 'hai ba')]);
  assert.deepEqual(before.texts, ['mộthai ba']);
  assert.deepEqual(after.texts, ['mộthai']);
  assert.deepEqual(after.lost, { runs: [{ t: ' ba' }] });
});

test('typing while someone deletes the block is kept or handed back', () => {
  const [after, before] = meet(doc(['a', 'một'], ['b', 'hai']), () => [{ op: 'delete', coll: 'blocks', id: 'b' }], () => [patch('b', 'hai ba')]);
  assert.deepEqual(before.texts, ['một', ' ba']);
  assert.deepEqual([after.texts, after.lost], [['một'], { runs: [{ t: ' ba' }] }]);
  const gone = meet(doc(['a', 'một']), () => [{ op: 'delete', coll: 'blocks', id: 'a' }], () => [patch('a', 'mộ')]);
  for (const r of gone) assert.deepEqual([r.texts, r.lost], [[], null]);
});

test('changing the type or the place of a block never touches its text', () => {
  const start = doc(['a', '# Tựa'], ['b', 'hai', { type: 'check', checked: 1 }]);
  for (const r of meet(start, (bs) => [D.shortcut(bs[0])], () => [patch('a', '# Tựa đề')])) assert.deepEqual(r.texts, ['Tựa đề', 'hai']);
  for (const r of meet(start, (bs) => [D.retype(bs[1], 'quote')], () => [patch('b', 'hai ba')])) assert.deepEqual(r.texts, ['# Tựa', 'hai ba']);
  for (const r of meet(start, (bs) => D.moveOps([bs[0]], 0, 'b', keys), () => [patch('b', 'hai ba')])) assert.deepEqual(r.texts, ['hai ba', '# Tựa']);
  assert.deepEqual(plain(D.retype(D.ordered(start)[1], 'heading', { level: 2 }).fields), { type: 'heading', level: 2, checked: null });
});

test('a table deleted while a cell is typed hands back that cell only', () => {
  const start = doc(['t', '', { type: 'table', runs: undefined, rows: [[run('a'), run('b')], [run('c'), []]] }]);
  const rows = plain(start.blocks.t.rows);
  rows[1][1] = run('mới');
  const [after, before] = meet(start, () => [{ op: 'delete', coll: 'blocks', id: 't' }], () => [{ op: 'patch', coll: 'blocks', id: 't', fields: { rows } }]);
  assert.deepEqual(before.texts, [[['mới']]]);
  assert.deepEqual(after.lost, { rows: [[[{ t: 'mới' }]]] });
});

function editor(state) {
  let now = 0, focus = null;
  const o = { get state() { return state; }, get focus() { return plain(focus); }, wait: (ms) => { now += ms; } };
  const put = (ops) => { state = L.applyOps(state, ops, D.mergeField).state; };
  const h = D.createHistory({ state: () => state, now: () => now, apply: (ops, f) => { focus = f; put(ops); } });
  return Object.assign(o, { h, other: put, act(ops) {
    const based = D.withBase(ops, state);
    h.record(based, state);
    put(based);
  } });
}

test('undo takes back the own burst of typing and nobody else’s words', () => {
  const e = editor(doc(['a', 'gốc']));
  e.act([patch('a', 'gốc X')]);
  e.act([patch('a', 'gốc XY')]);
  e.wait(5000);
  e.act([patch('a', 'gốc XYZ')]);
  e.other(D.withBase([patch('a', 'Bình: gốc XYZ!')], e.state));
  assert.equal(e.h.undo(), true);
  assert.deepEqual(texts(e.state), ['Bình: gốc XY!']);
  assert.deepEqual(e.focus, { id: 'a', offset: 'Bình: gốc XY'.length });
  e.h.undo();
  assert.deepEqual(texts(e.state), ['Bình: gốc!']);
  assert.equal(e.h.undo(), false);
  e.h.redo();
  e.h.redo();
  assert.deepEqual(texts(e.state), ['Bình: gốc XYZ!']);
  assert.equal(e.h.redo(), false);
});

test('undo of a split, a join and a delete brings the blocks back', () => {
  const e = editor(doc(['a', 'một hai'], ['b', 'ba']));
  e.act(D.split(D.ordered(e.state), 'a', 4, 'n', keys).ops);
  e.other(D.withBase([patch('n', 'hai rưỡi')], e.state));
  e.h.undo();
  assert.deepEqual(texts(e.state), ['một hai rưỡi', 'ba']);
  e.act(D.merge(D.ordered(e.state), 'b').ops);
  e.h.undo();
  assert.deepEqual(texts(e.state), ['một hai rưỡi', 'ba']);
  const del = D.withBase([{ op: 'delete', coll: 'blocks', id: 'b' }], e.state);
  e.h.record(del, e.state);
  e.other(D.withBase([patch('b', 'ba bốn')], e.state));
  e.other(del);
  assert.deepEqual(texts(e.state), ['một hai rưỡi', ' bốn']);
  e.h.undo();
  assert.deepEqual(texts(e.state), ['một hai rưỡi', 'ba bốn']);
});

test('undo in a table points at the cell it changed', () => {
  const e = editor(doc(['t', '', { type: 'table', runs: undefined, rows: [[[], []], [[], []]] }]));
  const rows = plain(e.state.blocks.t.rows);
  rows[1][0] = run('x');
  e.act([{ op: 'patch', coll: 'blocks', id: 't', fields: { rows } }]);
  const mine = plain(e.state.blocks.t.rows);
  mine[0][1] = run('y');
  e.other(D.withBase([{ op: 'patch', coll: 'blocks', id: 't', fields: { rows: mine } }], e.state));
  e.h.undo();
  assert.deepEqual(texts(e.state), [[['', 'y'], ['', '']]]);
  assert.deepEqual(e.focus, { id: 't', cell: [1, 0], offset: 0 });
});

test('Vietnamese composed while another person types merges from what the composer saw', () => {
  let dom = run('Xin '), state = doc(['a', 'Xin ']), shown = run('Xin ');
  const sent = [];
  const s = D.createSession({ read: () => dom, current: () => shown, setTimeout: () => 1, clearTimeout() {},
    send: (ops) => { shown = ops[0].fields.runs; sent.push(...ops); state = L.applyOps(state, ops, D.mergeField).state; } });
  s.compositionStart();
  for (const t of ['Xin c', 'Xin cha', 'Xin chà']) {
    dom = run(t);
    assert.equal(s.input('a', true), false);
  }
  state = L.applyOps(state, D.withBase([patch('a', 'Bình ơi! Xin ')], state), D.mergeField).state;
  dom = run('Xin chào');
  assert.equal(s.compositionEnd('a'), true);
  s.flush('a');
  assert.equal(sent.length, 1);
  assert.deepEqual(texts(state), ['Bình ơi! Xin chào']);
  assert.equal(D.movedOffset(dom, state.blocks.a.runs, 8), 'Bình ơi! Xin chào'.length);
});

test('ops on other data, new blocks and ops that carry their base stay as they are', () => {
  const st = { ...doc(['a', 'x'], ['i', '', { type: 'image' }]), comments: { c: { text: 'x' } } };
  const ops = [{ op: 'patch', coll: 'comments', id: 'c', fields: { gone: 1 } }, { op: 'set', coll: 'blocks', id: 'n', data: {} }, { op: 'patch', coll: 'blocks', id: 'a', fields: { at: 'b' } },
    { op: 'delete', coll: 'blocks', id: 'i' }, { ...patch('a', 'y'), base: { runs: run('w') } }, patch('gone', 'y')];
  assert.deepEqual(plain(D.withBase(ops, st)), plain(ops));
});

test('a selection replaced by Enter is one step to undo, and words typed next to it stay', () => {
  const e = editor(doc(['a', 'một hai ba']));
  const cut = run('một ba'), bs = D.ordered(e.state).map((b) => ({ ...b, runs: cut }));
  e.act([{ op: 'patch', coll: 'blocks', id: 'a', fields: { runs: cut } }, ...D.split(bs, 'a', 4, 'n', keys).ops]);
  assert.deepEqual(texts(e.state), ['một ', 'ba']);
  e.other(D.withBase([patch('n', 'ba bốn')], e.state));
  e.h.undo();
  assert.deepEqual(texts(e.state), ['một hai ba bốn']);
});
