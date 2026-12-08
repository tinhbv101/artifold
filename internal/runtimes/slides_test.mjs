import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';

const SRC = readFileSync(new URL('./files/slides@1.js', import.meta.url), 'utf8');

function load() {
  // readyState 'loading' with a no-op listener keeps init() from touching the stub DOM.
  const window = {};
  const ctx = { window, document: { readyState: 'loading', addEventListener() {} } };
  vm.createContext(ctx);
  vm.runInContext(SRC, ctx);
  return window.__slides;
}

test('slideFromHash reads #n and clamps to 1..count', () => {
  const { _slideFromHash: f } = load();
  assert.equal(f('#3', 5), 3);
  assert.equal(f('#99', 5), 5);
  assert.equal(f('#0', 5), 1);
  assert.equal(f('', 5), 1);
  assert.equal(f('#intro', 5), 1);
  assert.equal(f('#-2', 5), 1);
  assert.equal(f('#2.5', 5), 1);
});

test('actionForKey maps navigation keys and ignores modifiers', () => {
  const { _actionForKey: f } = load();
  const k = (key, mods = {}) => f({ key, ...mods });
  assert.equal(k('ArrowRight'), 'next');
  assert.equal(k('PageDown'), 'next');
  assert.equal(k(' '), 'next');
  assert.equal(k(' ', { shiftKey: true }), 'prev');
  assert.equal(k('ArrowLeft'), 'prev');
  assert.equal(k('PageUp'), 'prev');
  assert.equal(k('Home'), 'first');
  assert.equal(k('End'), 'last');
  assert.equal(k('f'), 'fullscreen');
  assert.equal(k('F'), 'fullscreen');
  assert.equal(k('f', { metaKey: true }), null);
  assert.equal(k('ArrowRight', { ctrlKey: true }), null);
  assert.equal(k('x'), null);
});

test('swipeStep needs 50px of mostly horizontal travel', () => {
  const { _swipeStep: f } = load();
  assert.equal(f(-60, 10), 1);
  assert.equal(f(60, 10), -1);
  assert.equal(f(-49, 0), 0);
  assert.equal(f(-60, 80), 0);
});

test('keyBlocked: fields take all keys, links and buttons only Space/Enter', () => {
  const { _keyBlocked: f } = load();
  // Stub element whose closest() matches when the selector lists its tag.
  const el = (tag, ce) => ({ closest: (sel) => sel.split(',').some((s) => s === tag || (ce && s.startsWith('[contenteditable]'))) ? {} : null });
  assert.equal(f('ArrowRight', el('input')), true);
  assert.equal(f('f', el('textarea')), true);
  assert.equal(f('ArrowRight', el('div', true)), true);
  assert.equal(f(' ', el('button')), true);
  assert.equal(f('Enter', el('a')), true);
  assert.equal(f('ArrowRight', el('a')), false);
  assert.equal(f('End', el('button')), false);
  assert.equal(f('f', el('summary')), false);
  assert.equal(f(' ', el('div')), false);
  assert.equal(f(' ', null), false);
});
