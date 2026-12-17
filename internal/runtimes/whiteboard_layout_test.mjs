import { test } from 'node:test';
import assert from 'node:assert/strict';
import { bootBoard, hello, drag, walk, moduleSrc, plain, VIEWER } from './testdata/whiteboard.mjs';

const GRAB = 'window.Whiteboard.register((api) => { window.api = api; });';

function board(elements, me) {
  const env = bootBoard([moduleSrc('layout'), GRAB]);
  hello(env, elements, me);
  env.window.api.setView({ x: 0, y: 0, z: 1 });
  return env;
}

function button(env, label) {
  let found = null;
  walk(env.root, (n) => { if (n.attrs?.['aria-label'] === label) found = n; });
  assert.ok(found, label);
  return found;
}

const click = (env, label) => button(env, label).fire('click', {});
const els = (env) => plain(env.board.state.elements);
const key = (env, key, mods = {}) => {
  let prevented = false;
  env.emitDoc('keydown', { key, code: mods.code || '', target: null, preventDefault() { prevented = true; }, ...mods });
  return prevented;
};

const THREE = {
  a: { type: 'shape', x: 10, y: 0, w: 100, h: 50 },
  b: { type: 'shape', x: 200, y: 100, w: 50, h: 30 },
  c: { type: 'shape', x: 500, y: 40, w: 20, h: 20 },
};

test('layout: align left, centre and right move every element by x only, as one undo step', () => {
  const env = board(THREE);
  env.board.select(['a', 'b', 'c']);
  click(env, 'Căn trái');
  assert.deepEqual([els(env).a.x, els(env).b.x, els(env).c.x], [10, 10, 10]);
  assert.deepEqual([els(env).a.y, els(env).b.y, els(env).c.y], [0, 100, 40]);
  env.board.undo();
  assert.deepEqual([els(env).a.x, els(env).b.x, els(env).c.x], [10, 200, 500]);
  click(env, 'Căn phải');
  assert.deepEqual([els(env).a.x, els(env).b.x, els(env).c.x], [420, 470, 500]);
  env.board.undo();
  click(env, 'Căn giữa ngang');
  assert.deepEqual([els(env).a.x, els(env).b.x, els(env).c.x], [215, 240, 255]);
});

test('layout: align top, middle and bottom', () => {
  const env = board(THREE);
  env.board.select(['a', 'b', 'c']);
  click(env, 'Căn trên');
  assert.deepEqual([els(env).a.y, els(env).b.y, els(env).c.y], [0, 0, 0]);
  env.board.undo();
  click(env, 'Căn dưới');
  assert.deepEqual([els(env).a.y, els(env).b.y, els(env).c.y], [80, 100, 110]);
  env.board.undo();
  click(env, 'Căn giữa dọc');
  assert.deepEqual([els(env).a.y, els(env).b.y, els(env).c.y], [40, 50, 55]);
});

test('layout: distribute leaves equal gaps between the outer elements', () => {
  const env = board({
    a: { type: 'shape', x: 0, y: 0, w: 10, h: 10 },
    b: { type: 'shape', x: 50, y: 200, w: 30, h: 40 },
    c: { type: 'shape', x: 200, y: 100, w: 20, h: 20 },
  });
  env.board.select(['c', 'a', 'b']);
  click(env, 'Giãn đều ngang');
  assert.deepEqual([els(env).a.x, els(env).b.x, els(env).c.x], [0, 90, 200]);
  env.board.undo();
  click(env, 'Giãn đều dọc');
  assert.deepEqual([els(env).a.y, els(env).c.y, els(env).b.y], [0, 95, 200]);
  assert.equal(env.board.undoStack.length, 1);
});

test('layout: buttons enable by selection size; free lines move by x,y; arrows and locked elements stay', () => {
  const env = board({
    a: { type: 'shape', x: 100, y: 0, w: 10, h: 10 },
    l: { type: 'stroke', x: 300, y: 0, points: [0, 0, 20, 20], width: 3 },
    k: { type: 'shape', x: 50, y: 0, w: 10, h: 10, locked: true },
    r: { type: 'arrow', from: 'a', to: 'k' },
  });
  env.board.select(['a']);
  assert.equal(button(env, 'Căn trái').disabled, true);
  env.board.select(['a', 'l']);
  assert.equal(button(env, 'Căn trái').disabled, false);
  assert.equal(button(env, 'Giãn đều ngang').disabled, true);
  const lx = env.window.api.box('l').x;
  click(env, 'Căn trái');
  assert.equal(els(env).a.x, 100);
  assert.equal(env.window.api.box('l').x, 100);
  assert.equal(els(env).l.x, 300 - (lx - 100));
  env.board.select(['a', 'k', 'r']);
  click(env, 'Căn trái');
  assert.equal(els(env).k.x, 50);
  assert.equal(els(env).a.x, 50);
  assert.deepEqual(els(env).r, { type: 'arrow', from: 'a', to: 'k' });
});

test('layout: group, ungroup and lock through buttons and shortcuts; a group aligns as one unit', () => {
  const env = board(THREE);
  env.board.select(['a', 'b']);
  assert.equal(key(env, 'g', { ctrlKey: true }), true);
  const g = els(env).a.groups;
  assert.equal(g.length, 1);
  assert.deepEqual(els(env).b.groups, g);
  assert.equal(env.board.undoStack.length, 1);
  env.board.select([]);
  drag(env, [500, 200], [500, 200]);
  drag(env, [20, 10], [20, 10]);
  assert.deepEqual([...env.board.selected].sort(), ['a', 'b']);
  env.board.select(['a', 'b', 'c']);
  click(env, 'Căn phải');
  assert.deepEqual([els(env).a.x, els(env).b.x, els(env).c.x], [280, 470, 500]);
  env.board.select(['a', 'b']);
  key(env, 'G', { metaKey: true, shiftKey: true });
  assert.equal(els(env).a.groups, undefined);
  assert.equal(els(env).b.groups, undefined);
  click(env, 'Nhóm');
  assert.ok(els(env).a.groups);
  click(env, 'Bỏ nhóm');
  assert.equal(els(env).a.groups, undefined);
  key(env, 'L', { ctrlKey: true, shiftKey: true });
  assert.equal(els(env).a.locked, true);
  assert.equal(button(env, 'Mở khoá').attrs['aria-pressed'], 'true');
  click(env, 'Mở khoá');
  assert.equal(els(env).a.locked, undefined);
});

test('layout: alt shortcuts align the selection', () => {
  const env = board(THREE);
  env.board.select(['a', 'b', 'c']);
  assert.equal(key(env, 'å', { altKey: true, code: 'KeyA' }), true);
  assert.deepEqual([els(env).a.x, els(env).b.x, els(env).c.x], [10, 10, 10]);
});

test('layout: dragging snaps to another element\'s edge and shows a guide; Alt turns it off', () => {
  const two = { a: { type: 'shape', x: 0, y: 0, w: 100, h: 100 }, b: { type: 'shape', x: 300, y: 7, w: 100, h: 100 } };
  const env = board(two);
  env.root.fire('pointerdown', { pointerId: 1, pointerType: 'mouse', button: 0, target: { closest: () => null }, clientX: 350, clientY: 50, preventDefault() {} });
  env.root.fire('pointermove', { pointerId: 1, pointerType: 'mouse', button: 0, target: { closest: () => null }, clientX: 153, clientY: 46, preventDefault() {} });
  const guides = env.find('wb-guides');
  assert.equal(guides.children.length, 2);
  env.root.fire('pointerup', { pointerId: 1, pointerType: 'mouse', button: 0, type: 'pointerup', target: { closest: () => null }, clientX: 153, clientY: 46, preventDefault() {} });
  assert.deepEqual([els(env).b.x, els(env).b.y], [100, 0]);
  assert.equal(guides.children.length, 0);
  const alt = board(two);
  drag(alt, [350, 50], [153, 46], { altKey: true });
  assert.deepEqual([els(alt).b.x, els(alt).b.y], [103, 3]);
});

test('layout: snapping matches centres and ignores far elements', () => {
  const env = board({ a: { type: 'shape', x: 0, y: 0, w: 100, h: 100 }, b: { type: 'shape', x: 300, y: 300, w: 40, h: 40 } });
  drag(env, [320, 320], [52, 320]);
  assert.equal(els(env).b.x, 30);
  assert.equal(els(env).b.y, 300);
});

test('layout: the grid toggles with its button and the quote key, snaps moves and drawn shapes', async () => {
  const env = board({ a: { type: 'shape', x: 5, y: 5, w: 50, h: 50 } });
  const grid = env.find('wb-grid');
  assert.equal(grid.hidden, true);
  assert.equal(key(env, "'"), true);
  assert.equal(grid.hidden, false);
  assert.equal(button(env, 'Lưới').attrs['aria-pressed'], 'true');
  assert.equal(grid.style.backgroundSize, '24px 24px');
  env.window.api.setView({ x: 7, y: 3, z: 2 });
  await env.tick(20);
  drag(env, [7 + 2 * 20, 3 + 2 * 20], [7 + 2 * 60, 3 + 2 * 33]);
  assert.deepEqual([els(env).a.x, els(env).a.y], [48, 24]);
  env.window.api.setView({ x: 0, y: 0, z: 1 });
  env.board.setTool('block');
  drag(env, [301, 205], [419, 290]);
  const made = Object.values(els(env)).find((e) => e !== els(env).a && e.kind === 'rounded');
  assert.deepEqual([made.x, made.y, made.w, made.h], [312, 216, 96, 72]);
  click(env, 'Lưới');
  assert.equal(grid.hidden, true);
  drag(env, [70, 50], [81, 60]);
  assert.deepEqual([els(env).a.x, els(env).a.y], [59, 34]);
});

test('layout: viewers see the grid toggle but no panel and no editing shortcuts; final renders hide it', () => {
  const env = board({ a: { type: 'shape', x: 0, y: 0 }, b: { type: 'shape', x: 300, y: 0 } }, VIEWER);
  env.board.select(['a', 'b']);
  assert.equal(env.find('wb-layout-panel').hidden, true);
  assert.equal(key(env, 'g', { ctrlKey: true }), false);
  assert.equal(els(env).a.groups, undefined);
  assert.equal(env.find('wb-gridbar').hidden, false);
  const fin = bootBoard([moduleSrc('layout')]);
  hello(fin, {}, VIEWER, { final: true });
  assert.equal(fin.find('wb-gridbar').hidden, true);
});
