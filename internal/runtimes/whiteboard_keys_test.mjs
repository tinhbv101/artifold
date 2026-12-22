import { test } from 'node:test';
import assert from 'node:assert/strict';
import { bootBoard, hello, moduleSrc, plain, VIEWER } from './testdata/whiteboard.mjs';

const ELS = {
  b: { type: 'shape', kind: 'rect', x: 300, y: 0, w: 100, h: 50, text: 'Hai' },
  a: { type: 'shape', kind: 'rect', x: 0, y: 0, w: 100, h: 50, text: 'Một' },
  c: { type: 'shape', kind: 'rect', x: 0, y: 200, w: 100, h: 50 },
};

function start(me) {
  const env = bootBoard([moduleSrc('keys')]);
  hello(env, ELS, me);
  const press = (key, extra = {}, target = env.root) => {
    const e = { key, target, prevented: false, preventDefault() { this.prevented = true; }, stopPropagation() {}, ...extra };
    env.root.fire('keydown', e);
    return e;
  };
  return { ...env, press, picked: () => [...env.board.selected], say: () => env.find('wb-said').textContent };
}

test('keys: the board is one tab stop with a name and instructions', () => {
  const env = start();
  assert.equal(env.root.tabIndex, 0);
  assert.equal(env.root.getAttribute('role'), 'application');
  assert.ok(env.root.getAttribute('aria-label'));
  assert.ok(env.press('Tab').prevented === false);
});

test('keys: Enter picks the first block in reading order, dot and comma walk the rest', () => {
  const env = start();
  env.press('Enter');
  assert.deepEqual(env.picked(), ['a']);
  assert.match(env.say(), /Một/);
  env.press('.');
  assert.deepEqual(env.picked(), ['b']);
  env.press('.');
  env.press('.');
  assert.deepEqual(env.picked(), ['a']);
  env.press(',');
  assert.deepEqual(env.picked(), ['c']);
  env.press(',');
  env.press('<');
  assert.deepEqual(env.picked(), ['b', 'a']);
});

test('keys: arrows move the selection as one undo step, Shift goes further', () => {
  const env = start();
  env.press('Enter');
  env.press('ArrowRight');
  env.press('ArrowDown', { shiftKey: true });
  const at = () => { const { x, y } = plain(env.board.state.elements.a); return [x, y]; };
  assert.deepEqual(at(), [10, 50]);
  env.board.undo();
  assert.deepEqual(at(), [10, 0]);
});

test('keys: arrows pan when nothing is selected, for viewers too, who cannot move blocks', () => {
  const env = start(VIEWER);
  const x = env.board.view.x;
  env.press('ArrowRight');
  assert.notEqual(env.board.view.x, x);
  env.press('.');
  env.press('ArrowRight');
  assert.equal(env.board.state.elements.a.x, 0);
});

test('keys: Enter places the current tool in the middle and joins two picked blocks with the arrow tool', () => {
  const env = start();
  const count = () => Object.keys(env.board.state.elements).length;
  env.board.setTool('block');
  env.press('Enter');
  assert.equal(count(), 4);
  env.board.finishEdit();
  env.board.select(['a', 'b']);
  env.board.setTool('arrow');
  env.press('Enter');
  const arrow = Object.values(env.board.state.elements).find((e) => e.type === 'arrow');
  assert.deepEqual([arrow.from, arrow.to], ['a', 'b']);
});

test('keys: presses inside toolbars and editors are left alone', () => {
  const env = start();
  env.press('Enter', {}, { closest: () => ({}) });
  assert.deepEqual(env.picked(), []);
});
