import { test } from 'node:test';
import assert from 'node:assert/strict';
import { bootBoard, hello, drag, walk, moduleSrc, plain, VIEWER } from './testdata/whiteboard.mjs';

const GRAB = 'window.Whiteboard.register((api) => { window.api = api; });';

function board(elements = {}, me) {
  const env = bootBoard([moduleSrc('records'), GRAB]);
  hello(env, elements, me);
  env.api = env.window.api;
  env.api.setView({ x: 0, y: 0, z: 1 });
  return env;
}

const els = (env) => plain(env.board.state.elements);
const texts = (n) => { const out = []; walk(n, (c) => { if (c.textContent) out.push(c.textContent); }); return out; };
const byLabel = (env, label) => {
  let found = null;
  walk(env.root, (n) => { if (!found && n.attrs?.['aria-label'] === label) found = n; });
  return found;
};
const dbl = (env, e) => env.root.fire('dblclick', { target: { closest: () => null }, ...e });
const key = (k, extra = {}) => ({ key: k, preventDefault() {}, stopPropagation() {}, ...extra });

const CLASS = {
  type: 'record', x: 100, y: 100, w: 200, title: 'User', stereotype: '«entity»',
  sections: [[{ text: 'id: int', key: 'pk' }, { text: 'team: int', key: 'fk' }], [{ text: 'save()' }]],
};

test('records: height grows with rows and the stereotype; row boxes stack under the header', () => {
  const env = board({ c: CLASS, plain: { type: 'record', x: 0, y: 0, title: 'A' } });
  assert.deepEqual(plain(env.api.box('c')), { x: 100, y: 100, w: 200, h: 50 + 3 * 26 + 2 * 8 });
  assert.deepEqual(plain(env.api.box('plain')), { x: 0, y: 0, w: 220, h: 34 });
  assert.deepEqual(plain(env.api.rowBox('c', 0)), { x: 100, y: 154, w: 200, h: 26 });
  assert.deepEqual(plain(env.api.rowBox('c', 2)), { x: 100, y: 214, w: 200, h: 26 });
  assert.equal(env.api.rowBox('c', 3), null);
  assert.equal(env.api.rowAt('c', 150, 220), 2);
  assert.equal(env.api.rowAt('c', 150, 110), -1);
  assert.equal(env.wb.hitTest(env.board.state, 150, 230), 'c');
});

test('records: render title, stereotype, rows and key badges for viewers too', () => {
  const env = board({ c: { ...CLASS, color: 'blue', sections: [[{ text: 'id', key: 'pkfk' }, 'bad', { text: 5 }]] } }, VIEWER);
  const t = texts(env.board.nodes.get('c'));
  for (const s of ['User', '«entity»', 'id', 'PK', 'FK']) assert.ok(t.includes(s), s);
  assert.ok(env.find('wb-rec-head').style.background);
});

test('records: odd stored values never throw', () => {
  const env = board({ a: { type: 'record', x: 0, y: 0, sections: 'x' }, b: { type: 'record', x: 0, y: 0, sections: [5, [null]] } });
  assert.ok(env.board.nodes.get('a'));
  assert.equal(env.api.box('b').h, 34 + 26 + 8);
});

test('records: double-click a row edits it; Enter commits and adds a row below in one undo step', () => {
  const env = board({ c: CLASS });
  dbl(env, { clientX: 150, clientY: 160 });
  const input = env.find('wb-rec-input');
  assert.equal(input.value, 'id: int');
  input.value = 'uid: int';
  input.fire('keydown', key('Enter'));
  assert.deepEqual(els(env).c.sections[0].map((r) => r.text), ['uid: int', '', 'team: int']);
  assert.equal(els(env).c.sections[0][0].key, 'pk');
  assert.equal(env.find('wb-rec-input').value, '');
  env.find('wb-rec-input').fire('blur');
  env.board.undo();
  assert.deepEqual(els(env).c.sections[0].map((r) => r.text), ['id: int', 'team: int']);
});

test('records: Backspace on an empty row removes it, Tab moves on, title edits', () => {
  const env = board({ c: { ...CLASS, sections: [[{ text: 'a' }, { text: '' }, { text: 'c' }]] } });
  dbl(env, { clientX: 150, clientY: 190 });
  let input = env.find('wb-rec-input');
  input.fire('keydown', key('Backspace'));
  assert.deepEqual(els(env).c.sections[0].map((r) => r.text), ['a', 'c']);
  input = env.find('wb-rec-input');
  assert.equal(input.value, 'a');
  input.fire('keydown', key('Tab'));
  input = env.find('wb-rec-input');
  assert.equal(input.value, 'c');
  input.fire('keydown', key('Escape'));
  assert.equal(env.find('wb-rec-input'), null);
  dbl(env, { clientX: 150, clientY: 110 });
  input = env.find('wb-rec-input');
  input.value = 'Account';
  input.fire('blur');
  assert.equal(els(env).c.title, 'Account');
  env.board.undo();
  assert.equal(els(env).c.title, 'User');
});

test('records: the key button cycles the edited row key', () => {
  const env = board({ c: CLASS });
  dbl(env, { clientX: 150, clientY: 220 });
  const btn = env.find('wb-rec-key');
  btn.fire('click');
  btn.fire('click');
  env.find('wb-rec-input').fire('blur');
  assert.equal(els(env).c.sections[1][0].key, 'fk');
});

test('records: viewers get no editor', () => {
  const env = board({ c: CLASS }, VIEWER);
  dbl(env, { clientX: 150, clientY: 160 });
  assert.equal(env.find('wb-rec-input'), null);
});

test('records: arrows attach to a row, leaving from the record side', () => {
  const env = board({
    c: CLASS,
    t: { type: 'shape', x: 500, y: 0, w: 100, h: 60 },
    a: { type: 'arrow', from: 'c', fromRow: 1, to: 't' },
  });
  const pts = env.wb.arrowPoints(env.board.state, els(env).a);
  assert.deepEqual(plain(pts[0]), [300, 193]);
});

const POOL = {
  type: 'lanes', x: 0, y: 0, w: 600, h: 300, title: 'Quy trình',
  lanes: [{ title: 'Khách', size: 100 }, { title: 'Kho', size: 200 }],
};

test('lanes: lane rects follow sizes scaled to the pool; only bands and edges grab the pool', () => {
  const env = board({ p: POOL, v: { ...POOL, x: 0, y: 400, orientation: 'vertical', lanes: [{ title: 'A' }, { title: 'B' }] } });
  assert.deepEqual(plain(env.api.rowBox('p', 1)), { x: 32, y: 100, w: 568, h: 200 });
  assert.deepEqual(plain(env.api.rowBox('v', 1)), { x: 300, y: 432, w: 300, h: 268 });
  const hit = (x, y) => env.wb.hitTest(env.board.state, x, y);
  assert.equal(hit(10, 150), 'p');
  assert.equal(hit(45, 150), 'p');
  assert.equal(hit(300, 150), null);
  assert.equal(hit(300, 410), 'v');
  assert.equal(hit(100, 450), 'v');
  assert.equal(hit(100, 550), null);
});

test('lanes: moving the pool carries what lies inside it', () => {
  const env = board({ p: POOL, in: { type: 'shape', x: 200, y: 150, w: 50, h: 50 }, out: { type: 'shape', x: 700, y: 0, w: 50, h: 50 } });
  env.board.select(['p']);
  drag(env, [10, 150], [60, 170]);
  assert.deepEqual([els(env).p.x, els(env).in.x, els(env).in.y, els(env).out.x], [50, 250, 170, 700]);
  const ops = env.api.moveOps(['p'], 10, 0);
  assert.deepEqual(plain(ops.map((o) => o.id).sort()), ['in', 'p']);
});

test('lanes: dragging a divider resizes the two lanes in one undo step', () => {
  const env = board({ p: POOL });
  env.board.select(['p']);
  const handle = env.find('wb-lane-div');
  assert.ok(handle);
  drag(env, [316, 100], [316, 150], { target: { closest: (s) => (s.includes('.wb-handle') ? handle : null) } });
  assert.deepEqual(els(env).p.lanes.map((l) => l.size), [150, 150]);
  env.board.undo();
  assert.deepEqual(els(env).p.lanes.map((l) => l.size), [100, 200]);
});

test('lanes: the panel adds and removes lanes, growing and shrinking the pool', () => {
  const env = board({ p: POOL });
  env.board.select(['p']);
  byLabel(env, 'Thêm làn').fire('click');
  assert.equal(els(env).p.lanes.length, 3);
  assert.equal(els(env).p.h, 450);
  byLabel(env, 'Bớt làn').fire('click');
  byLabel(env, 'Bớt làn').fire('click');
  assert.deepEqual([els(env).p.lanes.length, els(env).p.h], [1, 100]);
  env.board.undo();
  assert.equal(els(env).p.lanes.length, 2);
});

test('lanes: double-click a lane band edits its title', () => {
  const env = board({ p: POOL });
  dbl(env, { clientX: 45, clientY: 200 });
  const input = env.find('wb-rec-input');
  assert.equal(input.value, 'Kho');
  input.value = 'Kho hàng';
  input.fire('keydown', key('Enter'));
  assert.equal(els(env).p.lanes[1].title, 'Kho hàng');
  assert.equal(els(env).p.lanes[1].size, 200);
});

test('records: library entries register in either load order and place records and pools', () => {
  for (const order of [['library', 'records'], ['records', 'library']]) {
    const env = bootBoard([...order.map(moduleSrc), GRAB]);
    hello(env, {});
    byLabel(env, 'Thư viện').fire('click');
    for (const name of ['Lớp UML', 'Interface UML', 'Bảng ER', 'Pool ngang', 'Pool dọc']) assert.ok(byLabel(env, name), `${order}: ${name}`);
    byLabel(env, 'Bảng ER').fire('click');
    byLabel(env, 'Thư viện').fire('click');
    byLabel(env, 'Pool dọc').fire('click');
    const types = Object.values(els(env)).map((e) => e.type).sort();
    assert.deepEqual(types, ['lanes', 'record'], String(order));
  }
});

test('records: the right-edge handle changes only the width, in one undo step', () => {
  const env = board({ c: CLASS });
  env.board.select(['c']);
  const handle = env.find('wb-rec-w');
  assert.ok(handle);
  drag(env, [300, 172], [360, 100], { target: { closest: (s) => (s.includes('.wb-handle') ? handle : null) } });
  assert.deepEqual([els(env).c.x, els(env).c.y, els(env).c.w, els(env).c.h], [100, 100, 260, undefined]);
  env.board.undo();
  assert.equal(els(env).c.w, 200);
});

test('records: inserting or removing a row keeps row-attached arrows on the same row, in the same undo step', () => {
  const env = board({
    c: { ...CLASS, sections: [[{ text: 'a' }, { text: '' }, { text: 'c' }]] },
    o: { type: 'shape', x: 600, y: 100, w: 80, h: 40 },
    toA: { type: 'arrow', from: 'o', to: 'c', toRow: 0 },
    toB: { type: 'arrow', from: 'c', to: 'o', fromRow: 1, fromSide: 'right' },
    toC: { type: 'arrow', from: 'c', to: 'o', fromRow: 2 },
  });
  dbl(env, { clientX: 150, clientY: 190 });
  env.find('wb-rec-input').fire('keydown', key('Backspace'));
  assert.deepEqual([els(env).toA.toRow, els(env).toB.fromRow, els(env).toB.fromSide, els(env).toC.fromRow], [0, undefined, undefined, 1]);
  env.find('wb-rec-input').fire('keydown', key('Escape'));
  env.board.undo();
  assert.deepEqual([els(env).toB.fromRow, els(env).toB.fromSide, els(env).toC.fromRow], [1, 'right', 2]);
  dbl(env, { clientX: 150, clientY: 160 });
  env.find('wb-rec-input').fire('keydown', key('Enter'));
  assert.deepEqual([els(env).toA.toRow, els(env).toB.fromRow, els(env).toC.fromRow], [0, 2, 3]);
  env.find('wb-rec-input').fire('keydown', key('Escape'));
  dbl(env, { clientX: 150, clientY: 110 });
  env.find('wb-rec-input').fire('keydown', key('Enter'));
  assert.deepEqual([els(env).toA.toRow, els(env).toB.fromRow, els(env).toC.fromRow], [1, 3, 4]);
});

test('records: Enter adds no row past 200 and the pool adds no lane past 20', () => {
  const rows = Array.from({ length: 200 }, (_, i) => ({ text: 'r' + i }));
  const lanes = Array.from({ length: 20 }, (_, i) => ({ title: 'L' + i, size: 1 }));
  const env = board({ c: { type: 'record', x: 0, y: 0, w: 200, title: 'T', sections: [rows] }, p: { ...POOL, x: 0, y: 6000, lanes } });
  dbl(env, { clientX: 50, clientY: 50 });
  env.find('wb-rec-input').fire('keydown', key('Enter'));
  assert.equal(els(env).c.sections[0].length, 200);
  env.board.select(['p']);
  assert.equal(byLabel(env, 'Thêm làn').disabled, true);
  byLabel(env, 'Thêm làn').fire('click');
  assert.equal(els(env).p.lanes.length, 20);
});

test('lanes: removing the last lane clears arrow ends attached to it', () => {
  const env = board({ p: POOL, o: { type: 'shape', x: 900, y: 0, w: 80, h: 40 }, a: { type: 'arrow', from: 'o', to: 'p', toRow: 1 }, b: { type: 'arrow', from: 'o', to: 'p', toRow: 0 } });
  env.board.select(['p']);
  byLabel(env, 'Bớt làn').fire('click');
  assert.deepEqual([els(env).a.toRow, els(env).b.toRow], [undefined, 0]);
});

test('records: a row key named like an Object member draws no badge and does not throw', () => {
  const env = board({ c: { type: 'record', x: 0, y: 0, title: 'T', sections: [[{ text: 'a', key: 'constructor' }, { text: 'b', key: 'toString' }]] } });
  assert.ok(env.board.nodes.get('c'));
  assert.ok(!texts(env.board.nodes.get('c')).includes('PK'));
});

test('records: a real double-click on a handle over a record does not open the row editor', () => {
  const env = board({ c: CLASS });
  const knob = { closest: (sel) => (sel.includes('.wb-handle') ? { dataset: {} } : null) };
  const base = { pointerId: 1, pointerType: 'mouse', isPrimary: true, button: 0, clientX: 150, clientY: 160, preventDefault() {} };
  env.root.fire('pointerdown', { ...base, target: knob });
  env.root.fire('pointerup', { ...base, type: 'pointerup', target: knob });
  dbl(env, { clientX: 150, clientY: 160 });
  assert.equal(env.find('wb-rec-input'), null);
});
