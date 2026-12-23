import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';
import { DocServer } from './docserver.mjs';

const window = {}, ctx = { window, document: { readyState: 'loading', addEventListener() {} } };
vm.createContext(ctx);
for (const f of ['live@1.js', 'sheet-engine@1.js', 'doc-edit@1.js']) vm.runInContext(readFileSync(new URL('./files/' + f, import.meta.url), 'utf8'), ctx);
const D = window.DocEdit, L = window.Live, E = window.SheetEngine, keys = { keyBetween: E.keyBetween, rekey: E.rekey };
const plain = (v) => JSON.parse(JSON.stringify(v));
const run = (t) => (t ? [{ t }] : []);
const page = (...list) => Object.fromEntries(list.map(([id, text], i) => [id, { at: 'a' + (i + 1), type: 'paragraph', runs: run(text) }]));
const texts = (st) => plain(D.ordered(st).map((b) => D.runsText(b.runs))).join('|');

function room(blocks, ...names) {
  const server = new DocServer({ D, L }, blocks), people = {};
  const tell = (batch, except) => {
    for (const p of Object.values(people)) if (batch && p !== except) p.hear(batch);
  };
  for (const name of names) {
    let n = 0, clock = 0, focus = null;
    const box = L.Outbox({ blocks: plain(blocks) }, 1, D.mergeField), failed = [], waiting = [];
    const p = people[name] = {
      box, failed, get text() { return texts(box.view()); }, get focus() { return plain(focus); }, held: false, caret: null,
      hear(batch) {
        if (p.held) return void waiting.push(batch);
        const was = box.view().blocks;
        box.remote(batch.seq, batch.ops, batch.op_ids, batch.moves);
        if (p.caret) p.caret = plain(D.carried(was, box.view().blocks, batch.moves, p.caret.id, p.caret.offset));
      },
      release() {
        p.held = false;
        waiting.splice(0).forEach((b) => p.hear(b));
      },
      act(ops) {
        const st = box.view(), based = D.withBase(ops, st);
        h.record(based, st);
        box.push(based);
      },
      name, id: () => name + ++n,
      type: (id, text) => p.act([{ op: 'patch', coll: 'blocks', id, fields: { runs: run(text) } }]),
      split: (id, at) => p.act(D.split(D.ordered(box.view()), id, at, name + ++n, keys).ops),
      join: (id) => p.act(D.merge(D.ordered(box.view()), id).ops),
      undo: () => h.undo(), redo: () => h.redo(),
      sync() {
        const ops = box.take();
        if (!ops) return null;
        const { reply, batch } = server.apply(name, plain(ops));
        box.ack(reply.seq, reply.skipped, undefined, reply.repeated, reply.skipped_ops);
        tell(batch);
        return reply;
      },
    };
    const h = D.createHistory({ state: () => box.view(), frame: () => box.frame, now: () => (clock += 5000), failed: () => failed.push(1),
      apply: (ops, f) => { focus = f; box.push(ops); } });
  }
  return { server, ...people, get text() { return texts(server.state); } };
}

test('a caret stays with its word through several splits and joins', () => {
  const at = (blocks, focus, offset, steps) => {
    const r = room(blocks, 'a', 'b');
    r.a.caret = { id: focus, offset };
    r.a.held = true;
    for (const f of steps) f(r.b), r.b.sync();
    r.a.release();
    const { id, offset: n } = r.a.caret, t = D.runsText(r.a.box.view().blocks[id].runs);
    return t.slice(0, n) + '^' + t.slice(n);
  };
  const three = () => page(['x', 'một hai ba bốn']);
  assert.equal(at(three(), 'x', 9, [(b) => b.split('x', 4), (b) => b.split('b1', 4)]), 'b^a bốn');
  assert.equal(at(three(), 'x', 9, [(b) => b.split('x', 8), (b) => b.split('x', 4)]), 'b^a bốn');
  assert.equal(at(three(), 'x', 5, [(b) => b.split('x', 8), (b) => b.split('x', 4)]), 'h^ai ');
  const list = () => page(['x', 'giá 1 '], ['y', 'giá 2 '], ['z', 'giá 3 ']);
  const joinBoth = (b) => (b.join('y'), b.join('z')), typed = page(['x', 'giá 1 '], ['y', 'giá 2 m '], ['z', 'giá 3 ']);
  assert.equal(at(list(), 'y', 4, [joinBoth]), 'giá 1 giá ^2 giá 3 ');
  assert.equal(at(typed, 'y', 7, [joinBoth]), 'giá 1 giá 2 m^ giá 3 ');
  assert.equal(at(list(), 'y', 4, [(b) => (joinBoth(b), b.split('x', 6))]), 'giá ^2 giá 3 ');
  assert.equal(at(list(), 'z', 2, [(b) => b.join('y'), (b) => b.join('z')]), 'giá 1 giá 2 gi^á 3 ');
  assert.equal(at(list(), 'z', 2, [(b) => b.join('z'), (b) => b.join('y')]), 'giá 1 giá 2 gi^á 3 ');
  assert.equal(at(list(), 'y', 2, [(b) => b.join('y'), (b) => b.split('x', 6)]), 'gi^á 2 ');
  assert.equal(at(list(), 'y', 0, [(b) => b.join('y'), (b) => b.split('x', 6)]), 'giá 1 ^');
  assert.equal(at(list(), 'y', 6, [(b) => b.join('z'), (b) => b.split('y', 6)]), 'giá 2 ^');
  assert.equal(at(page(['x', 'một'], ['y', '']), 'y', 0, [(b) => b.join('y')]), 'một^');
  assert.equal(at(list(), 'y', 2, [(b) => (b.type('x', 'Bảng giá 1 '), b.join('y'))]), 'Bảng giá 1 gi^á 2 ');
});

test('a caret held back during composition follows a join and then a split told in two batches', () => {
  const r = room(page(['x', 'một '], ['y', 'hai ba']), 'a', 'b');
  let held = null;
  const told = [], hear = () => {
    const batch = told.shift(), was = r.a.box.view().blocks;
    held = D.heldBack(held, 'y', { seq: r.a.box.seq, was }, batch.ops, batch.moves);
    r.a.box.remote(batch.seq, batch.ops, batch.op_ids, batch.moves);
  };
  r.a.hear = (batch) => told.push(batch);
  r.b.join('y');
  r.b.sync();
  hear();
  assert.equal(r.a.box.view().blocks.y, undefined);
  r.b.split('x', 4);
  r.b.sync();
  hear();
  assert.deepEqual(plain([held.seq, held.moves.map((m) => m.op)]), [1, ['join', 'split']]);
  assert.deepEqual(plain(D.carried(held.was, r.a.box.view().blocks, held.moves, 'y', 5)), { id: 'b1', offset: 5 });
  assert.equal(D.heldBack(null, 'x', { seq: 1, was: held.was }, [{ op: 'set', coll: 'blocks', id: 'z' }], []), null);
});

test('a caret in a block deleted for good has nowhere to go', () => {
  const was = page(['x', 'một'], ['y', 'hai']);
  assert.equal(D.carried(was, page(['x', 'một']), [], 'y', 1), null);
});

test('words typed before a remote split was seen show at once in the block that holds their place', () => {
  const r = room(page(['x', 'một hai ba']), 'a', 'b');
  r.b.split('x', 4);
  r.a.held = true;
  r.b.sync();
  r.a.type('x', 'một hai ba bốn');
  r.a.release();
  assert.equal(r.a.text, 'một |hai ba bốn');
  r.a.sync();
  assert.deepEqual([r.a.text, r.b.text, r.text], Array(3).fill('một |hai ba bốn'));
});

test('undo follows a confirmed split and a confirmed join', () => {
  const r = room(page(['x', 'one '], ['y', 'sửa'], ['z', 'OLD two']), 'a', 'b');
  r.a.type('y', 'sửa rồi');
  r.a.sync();
  r.a.type('z', 'NEW two');
  r.a.sync();
  r.b.split('z', 4);
  r.b.sync();
  r.a.undo();
  assert.equal(r.a.text, 'one |sửa rồi|OLD |two');
  assert.deepEqual(r.a.focus, { id: 'z', offset: 3 });
  r.a.sync();
  assert.equal(r.text, 'one |sửa rồi|OLD |two');
  r.a.redo();
  r.a.sync();
  assert.equal(r.text, 'one |sửa rồi|NEW |two');
  r.b.join('z');
  r.b.sync();
  r.a.undo();
  r.a.sync();
  assert.equal(r.text, 'one |sửa rồiOLD |two');
  r.a.redo();
  r.a.sync();
  assert.equal(r.text, 'one |sửa rồiNEW |two');
  assert.deepEqual(r.a.failed, []);
});

test('undo of the part a split took away changes that part', () => {
  const r = room(page(['x', 'one OLD two']), 'a', 'b');
  r.a.type('x', 'one NEW two');
  r.a.sync();
  r.b.split('x', 4);
  r.b.sync();
  r.a.undo();
  assert.equal(r.a.text, 'one |OLD two');
  assert.equal(r.a.focus.id, 'b1');
  r.a.sync();
  assert.equal(r.text, 'one |OLD two');
});

test('a step that cannot be undone says so and leaves the older one for the next time', () => {
  const r = room(page(['x', 'một'], ['y', 'hai']), 'a', 'b');
  r.a.type('x', 'một A');
  r.a.sync();
  r.a.type('y', 'hai A');
  r.a.sync();
  r.b.act([{ op: 'delete', coll: 'blocks', id: 'y' }]);
  r.b.sync();
  assert.equal(r.a.undo(), false);
  assert.deepEqual([r.a.text, r.a.failed.length, r.a.box.pending], ['một A', 1, 0]);
  assert.equal(r.a.undo(), true);
  assert.equal(r.a.text, 'một');
  assert.equal(r.a.undo(), false);
  assert.equal(r.a.failed.length, 1);
});

test('undo of an edit follows the tab’s own later split when someone else changed what came of it', () => {
  const r = room(page(['x', 'một hai CŨ']), 'a', 'b');
  r.a.type('x', 'một hai MỚI');
  r.a.sync();
  r.a.split('x', 4);
  r.a.sync();
  r.b.split('a1', 4);
  r.b.sync();
  assert.equal(r.text, 'một |hai |MỚI');
  r.a.undo();
  r.a.sync();
  assert.equal(r.text, 'một hai |MỚI');
  r.a.undo();
  r.a.sync();
  assert.equal(r.text, 'một hai |CŨ');
});

test('both delete the same words and both undo: nothing is lost, doubled or refused', () => {
  const r = room(page(['x', 'một hai ba'], ['y', 'họp lúc ba']), 'a', 'b');
  r.a.held = r.b.held = true;
  for (const p of [r.a, r.b]) p.act([{ op: 'delete', coll: 'blocks', id: 'y' }]);
  r.a.sync();
  r.b.sync();
  r.a.release();
  r.b.release();
  assert.equal(r.text, 'một hai ba');
  for (const p of [r.a, r.b]) assert.equal(p.undo(), true), p.sync();
  assert.equal(r.text, 'một hai ba|họp lúc ba');
  assert.deepEqual([r.a.box.takeLost().length, r.b.box.takeLost().length, r.a.failed.length + r.b.failed.length], [0, 0, 0]);
});

test('an undone delete comes back whole beside a line like it', () => {
  const r = room(page(['x', 'họp lúc ba']), 'a', 'b');
  r.a.act([{ op: 'delete', coll: 'blocks', id: 'x' }]);
  r.b.type('x', 'họp lúc ba họp lúc tư');
  r.b.sync();
  r.a.sync();
  assert.equal(r.text.trim(), 'họp lúc tư');
  r.a.undo();
  r.a.sync();
  for (const w of ['ba', 'tư']) assert.ok(r.text.split(/\s+/).includes(w), r.text);
});

test('lines pasted into a block deleted meanwhile come back in their order', () => {
  for (const lines of ['A\nD', 'A\nB\nC\nD']) {
    const r = room(page(['x', 'một'], ['y', 'cuối']), 'a', 'b');
    let n = 0;
    r.a.act(D.pasteOps(D.ordered(r.a.box.view()), 'x', 3, 3, lines, () => 'n' + ++n, keys).ops);
    const known = r.a.box.view().blocks;
    r.b.act([{ op: 'delete', coll: 'blocks', id: 'x' }]);
    r.b.sync();
    r.a.sync();
    let last = null;
    for (const [id, ops] of D.lostBlocks(r.a.box.takeLost(), (k) => known[k]?.at)) {
      const bs = D.ordered(r.a.box.view());
      r.a.act(D.placeOps(bs, D.backAt(bs, known[id].at, last), { type: 'paragraph', ...D.typedText(ops) }, last = id + 'new', keys));
    }
    r.a.sync();
    assert.equal(r.text, 'mộtA|' + lines.split('\n').slice(1).join('|') + '|cuối');
  }
});

test('words typed and undone before the block turned out to be deleted do not come back', () => {
  const r = room(page(['x', 'một'], ['y', 'hai']), 'a', 'b');
  r.a.held = true;
  r.b.act([{ op: 'delete', coll: 'blocks', id: 'x' }]);
  r.b.sync();
  r.a.type('x', 'một rồi');
  r.a.undo();
  r.a.sync();
  const back = () => plain(D.lostBlocks(r.a.box.takeLost(), () => 'a1').map(([, ops]) => D.typedText(ops)));
  assert.deepEqual(back(), [null]);
  r.a.type('x', 'một mới');
  r.a.sync();
  assert.equal(D.runsText(back()[0].runs).trim(), 'mới');
});

test('a paste, a bold and a move right after a remote split act on the block that holds the caret', () => {
  const after = (act) => {
    const r = room(page(['x', 'một hai ba'], ['y', 'cuối']), 'a', 'b');
    r.a.caret = { id: 'x', offset: 15 };
    r.a.held = true;
    r.b.split('x', 4);
    r.b.sync();
    r.a.type('x', 'một hai ba cuốc');
    r.a.release();
    const { id, offset } = r.a.caret, bs = D.ordered(r.a.box.view());
    r.a.act(act(bs, id, offset));
    r.a.sync();
    assert.equal(r.a.text, r.text);
    return r;
  };
  let n = 0;
  assert.equal(after((bs, id, at) => D.pasteOps(bs, id, at, at, ' A\nB', () => 'n' + ++n, keys).ops).text, 'một |hai ba cuốc A|B|cuối');
  const bold = after((bs, id, at) => [{ op: 'patch', coll: 'blocks', id, fields: { runs: D.toggleMark(bs.find((b) => b.id === id).runs, at - 4, at, 'b') } }]);
  assert.deepEqual(plain(bold.server.state.blocks.b1.runs), [{ t: 'hai ba ' }, { t: 'cuốc', b: 1 }]);
  assert.equal(after((bs, id) => D.moveOps(bs.filter((b) => b.id !== id), 2, id, keys)).text, 'một |cuối|hai ba cuốc');
});

const shape = (blocks) => plain(D.ordered({ blocks }).map(({ at, runs, ...b }) => ({ ...b, runs: D.normalize(runs) })));
function solo(...list) {
  const r = room(page(...list), 'a', 'b'), step = (f) => (f(), r.a.sync());
  return { ...r, step, get text() { return r.text; }, paste: (id, at, text) => r.a.act(D.pasteOps(D.ordered(r.a.box.view()), id, at, at, text, r.a.id, keys).ops) };
}

test('one person’s undo and redo give back exactly what was there, borders included', () => {
  let r = solo(['x', 'one'], ['y', 'two three']);
  r.step(() => r.a.type('x', 'one W1'));
  r.step(() => r.a.join('y'));
  r.step(() => r.a.undo());
  assert.equal(r.text, 'one W1|two three');
  r.step(() => r.a.undo());
  assert.equal(r.text, 'one|two three');
  r = solo(['x', 'Mở đầu. Kết thúc.']);
  r.step(() => r.paste('x', 8, 'Dòng một.\nDòng hai.'));
  const pasted = r.text;
  r.step(() => r.a.undo());
  assert.equal(r.text, 'Mở đầu. Kết thúc.');
  r.step(() => r.a.redo());
  assert.equal(r.text, pasted);
  r = solo(['x', 'one two']);
  r.step(() => r.a.split('x', 4));
  r.step(() => r.a.type('a1', 'NEW two'));
  for (const f of ['undo', 'undo', 'redo', 'redo']) r.step(() => r.a[f]());
  assert.equal(r.text, 'one |NEW two');
});

test('redo works on what the undo really changed when someone else had split the text', () => {
  let r = solo(['x', 'one two '], ['y', 'three four']);
  r.step(() => r.a.join('y'));
  r.b.split('x', 4);
  r.b.sync();
  r.step(() => r.a.undo());
  assert.equal(r.text, 'one |two |three four');
  r.step(() => r.a.redo());
  assert.equal(r.text, 'one |two three four');
  r = solo(['x', 'one two']);
  r.step(() => r.paste('x', 4, 'P1 \nP2 q2 \nP3 '));
  r.b.split(D.ordered(r.b.box.view())[1].id, 3);
  r.b.sync();
  assert.equal(r.text, 'one P1 |P2 |q2 |P3 two');
  r.step(() => r.a.undo());
  assert.equal(r.text, 'one two');
  r.step(() => r.a.redo());
  assert.equal(r.text, 'one P1 |P2 |q2 |P3 two');
});

test('undo of a split goes back to the block before it when someone else had split the text further on', () => {
  const split = (p) => p.split('x', 4), paste = (p) => p.act(D.pasteOps(D.ordered(p.box.view()), 'x', 4, 4, 'P1 \nP2 ', p.id, keys).ops);
  for (const [act, undo] of [[split, (b) => b.undo()], [paste, (b) => b.undo()], [split, (b) => b.join('b1')]]) {
    for (const confirmed of [true, false]) {
      const r = room(page(['x', 'one two three']), 'a', 'b');
      r.b.held = true;
      r.a.split('x', 8);
      r.a.sync();
      act(r.b);
      if (confirmed) r.b.sync(), r.b.release();
      undo(r.b);
      r.b.sync();
      r.b.release();
      r.b.sync();
      assert.equal(r.text, 'one two |three');
      assert.equal(r.b.text, r.text);
    }
  }
});

test('an edit made right after the own split follows the join of someone else to its own word', () => {
  const r = room(page(['x', 'hai hai']), 'a', 'b');
  r.a.split('x', 4);
  r.a.held = true;
  r.a.sync();
  r.b.join('a1');
  r.b.sync();
  r.a.type('a1', 'ba');
  r.a.sync();
  assert.equal(r.text, 'hai ba');
});

test('an edit follows its text into the part that is left when the block itself is deleted', () => {
  const setup = () => {
    const r = room(page(['x', 'one two three']), 'a', 'b');
    r.cut = () => {
      r.b.split('x', 4);
      r.b.act([{ op: 'delete', coll: 'blocks', id: 'x' }]);
      r.b.sync();
    };
    return r;
  };
  const r = setup();
  r.a.type('x', 'one two FOUR');
  r.a.sync();
  r.cut();
  assert.equal(r.a.undo(), true);
  r.a.sync();
  assert.equal(r.server.state.blocks.b1.runs[0].t, 'two three');
  for (const [text, want] of [['one two three four', 'two three four'], ['one two', 'two']]) {
    const q = setup();
    q.a.held = true;
    q.cut();
    q.a.type('x', text);
    q.a.sync();
    assert.equal(D.runsText(q.server.state.blocks.b1.runs).trim(), want);
    assert.equal(Object.keys(q.server.state.blocks).length, 1);
  }
});

test('undo of Enter on an empty new line puts the caret in the block that stays', () => {
  const r = solo(['x', 'một']);
  r.step(() => r.a.split('x', 3));
  r.step(() => r.a.undo());
  assert.deepEqual([r.text, r.a.focus.id, r.a.focus.offset], ['một', 'x', 3]);
});

function roundTrips(seed, total, other) {
  const R = (n) => ((seed = (seed * 48271) % 2147483647) >> 4) % n, pick = (l) => l[R(l.length)], W = () => 'w' + R(999) + pick(['', '.', ',']);
  const bad = [];
  for (let round = 0; round < total; round++) {
    const mine = ['p0', 'p1', 'p2', 'p3'].map((id) => [id, Array.from({ length: 1 + R(5) }, W).join(' ') + (R(2) ? ' ' : '')]);
    const r = room(page(...mine, ['q0', 'other text here '], ['q1', 'and more of it']), 'a', 'b'), kinds = [];
    const own = (p, q) => D.ordered(p.box.view()).filter((b) => (b.id[0] === 'q' || b.id[0] === 'b') === q), texts0 = (q) => shape(Object.fromEntries(own(r.a, q).map((b) => [b.id, b])));
    const act = (p, q, mix) => {
      const all = D.ordered(p.box.view()), bs = own(p, q), b = pick(bs), i = all.indexOf(b), n = D.lengthOf(b.runs), at = R(n + 1), end = Math.min(n, at + R(6)), what = pick(mix);
      const put = (id, runs) => p.act([{ op: 'patch', coll: 'blocks', id, fields: { runs } }]);
      if (what === 'type') put(b.id, D.concatRuns(D.sliceRuns(b.runs, 0, at), [{ t: pick([' ', '']) + W() + pick([' ', '']) }], D.sliceRuns(b.runs, at)));
      else if (what === 'erase' && end > at) put(b.id, D.concatRuns(D.sliceRuns(b.runs, 0, at), D.sliceRuns(b.runs, end)));
      else if (what === 'bold' && end > at) put(b.id, D.toggleMark(b.runs, at, end, 'b'));
      else if (what === 'enter') p.split(b.id, at);
      else if (what === 'join' && bs.indexOf(b) > 0) p.join(b.id);
      else if (what === 'paste') p.act(D.pasteOps(all, b.id, at, end, Array.from({ length: 2 + R(3) }, () => (R(5) ? W() + ' ' + W() : '')).join('\n'), p.id, keys).ops);
      else if (what === 'move' && bs.length > 1) p.act(D.moveOps(all.filter((x) => x !== b), R(bs.length - 1), b.id, keys));
      else if (what === 'drop' && bs.length > 1) p.act([{ op: 'delete', coll: 'blocks', id: b.id }]);
      else return;
      kinds.push(p === r.a ? what : p.name + what);
    };
    const step = (f, lazy) => {
      f();
      if (!lazy) r.a.sync();
      if (other && !R(3)) act(r.b, true, ['type', 'erase', 'enter', 'join']), r.b.sync();
    };
    const first = texts0(false);
    for (let i = 0; i < 8; i++) step(() => act(r.a, false, ['type', 'type', 'erase', 'bold', 'enter', 'join', 'paste', 'move', 'drop']), !R(4));
    const last = texts0(false);
    let n = 0;
    while (n < 20 && r.a.undo()) n++, step(() => {}, !R(4));
    const back = texts0(false);
    for (let i = 0; i < n; i++) r.a.redo(), step(() => {}, !R(4));
    r.a.sync();
    const again = texts0(false), told = r.a.failed.length;
    if (JSON.stringify([back, again]) !== JSON.stringify([first, last]) || r.a.text !== r.text || told > 1) bad.push({ round, kinds: kinds.join(), told, first, back, last, again });
  }
  return bad;
}
for (const other of [false, true]) {
  test(`undo all gives the first document and redo all the last${other ? ' while someone else edits other blocks' : ''}`, () => {
    const bad = roundTrips(other ? 5 : 3, Number(process.env.UNDO_ROUNDS || 150), other);
    assert.equal(bad.length, 0, bad.length + ' rounds: ' + JSON.stringify(bad[0]));
  });
}

function typing(seed, rounds) {
  const R = (n) => ((seed = (seed * 48271) % 2147483647) >> 4) % n, pick = (l) => l[R(l.length)];
  const word = () => Array.from({ length: 7 }, (_, i) => pick(i % 2 ? [...'aeiou'] : [...'bdghklmnprstv'])).join('');
  const out = { typed: 0, broken: [], strayed: 0 };
  for (let round = 0; round < rounds; round++) {
    const start = Array.from({ length: 3 }, () => Array.from({ length: 8 }, word)), old = new Set(start.flat());
    const r = room(page(...start.map((ws, i) => ['p' + i, ws.join(' ') + ' '])), 'a', 'b', 'c'), inbox = { a: [], b: [], c: [] };
    const mine = [];
    let dom = null, left = '', cur = '';
    const view = () => r.a.box.view().blocks, spots = (t) => [...t.matchAll(/[a-z]+/g)].filter((m) => old.has(m[0]));
    const flush = () => {
      if (dom && !D.sameRuns(dom.runs, view()[dom.id]?.runs)) r.a.act([{ op: 'patch', coll: 'blocks', id: dom.id, fields: { runs: dom.runs } }]);
    };
    const hear = (name, batch) => {
      const box = r[name].box;
      if (name !== 'a') return void box.remote(batch.seq, batch.ops, batch.op_ids, batch.moves);
      flush();
      const was = view();
      box.remote(batch.seq, batch.ops, batch.op_ids, batch.moves);
      const at = dom && D.carried(was, view(), batch.moves, dom.id, dom.at);
      if (dom && !at) [dom, left, cur] = [null, '', ''], out.strayed++;
      else if (dom) dom = { id: at.id, at: at.offset, runs: view()[at.id].runs };
    };
    const send = (name) => {
      const ops = r[name].box.take();
      if (!ops) return;
      const { reply, batch } = r.server.apply(name, plain(ops));
      r[name].box.ack(reply.seq, reply.skipped, undefined, reply.repeated, reply.skipped_ops);
      if (batch) for (const box of Object.values(inbox)) box.push(batch);
    };
    const key = () => {
      if (!left) {
        if (cur) mine.push(cur), cur = '';
        if (!dom || !R(4)) {
          flush();
          const bs = D.ordered(r.a.box.view()).map((b) => [b, spots(D.runsText(b.runs))]).filter(([, ws]) => ws.length);
          if (!bs.length) return;
          const [b, ws] = pick(bs), w = pick(ws);
          dom = { id: b.id, at: w.index + w[0].length, runs: view()[b.id].runs };
        }
        cur = word();
        left = ' ' + cur;
        return;
      }
      const t = D.runsText(dom.runs);
      dom = { id: dom.id, at: dom.at + 1, runs: run(t.slice(0, dom.at) + left[0] + t.slice(dom.at)) };
      left = left.slice(1);
    };
    const other = (p) => {
      const bs = D.ordered(p.box.view()), b = pick(bs), ws = spots(D.runsText(b.runs)), w = ws.length ? pick(ws) : null, t = D.runsText(b.runs), i = bs.indexOf(b);
      if (!w) return;
      const end = w.index + w[0].length;
      if (!R(3)) {
        const k = 2 + R(5), next = w[0].slice(0, k) + pick([...(k % 2 ? 'aeiou' : 'bdghklmnprstv')].filter((x) => x !== w[0][k])) + (R(3) ? w[0].slice(k + 1) : '');
        old.add(next);
        p.type(b.id, t.slice(0, w.index) + next + t.slice(end));
      } else if (R(2) && t.slice(end).trim() && t.slice(0, w.index).trim()) p.split(b.id, w.index);
      else if (i > 0 && D.runsText(bs[i - 1].runs).endsWith(' ')) p.join(b.id);
    };
    for (let tick = 0; tick < 400 || left || cur; tick++) {
      key();
      if (!R(4)) flush();
      if (tick < 380 && !R(12)) other(pick([r.b, r.c]));
      for (const n of ['a', 'b', 'c']) {
        if (!R(3)) send(n);
        if (inbox[n].length && !R(3)) hear(n, inbox[n].shift());
      }
      if (tick >= 400 && !left) mine.push(cur), cur = '';
    }
    flush();
    for (let i = 0; i < 9; i++) for (const n of ['a', 'b', 'c']) {
      send(n);
      while (inbox[n].length) hear(n, inbox[n].shift());
    }
    const all = r.text.split(/[^a-z]+/);
    out.typed += mine.length;
    for (const w of mine) if (all.filter((x) => x === w).length !== 1) out.broken.push([round, w, r.text]);
  }
  return out;
}

test('words typed letter by letter stay whole while others correct, split and join around the caret', (t) => {
  const { typed, broken, strayed } = typing(7, Number(process.env.TYPE_ROUNDS || 30));
  t.diagnostic(`${typed} words typed, ${broken.length} broken, caret lost ${strayed} times`);
  assert.deepEqual([broken.slice(0, 2), strayed], [[], 0]);
});
