import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';

const SRC = readFileSync(new URL('./files/live@1.js', import.meta.url), 'utf8');
const BOARD = readFileSync(new URL('./files/whiteboard@1.js', import.meta.url), 'utf8');

function frame(inFrame, src = SRC) {
  const listeners = {}, sent = [];
  const ctx = { window: {}, Math, addEventListener: (n, fn) => { (listeners[n] ||= []).push(fn); } };
  ctx.self = ctx;
  ctx.document = { currentScript: null, querySelector: () => null };
  ctx.parent = inFrame ? { postMessage: (m, o) => sent.push([m, o]) } : ctx;
  vm.createContext(ctx);
  vm.runInContext(src, ctx);
  const key = (init) => {
    const e = { key: 'k', metaKey: false, ctrlKey: false, altKey: false, shiftKey: false, defaultPrevented: false, prevented: false, ...init };
    e.preventDefault = () => { e.prevented = true; };
    for (const fn of listeners.keydown || []) fn(e);
    return e;
  };
  return { key, sent };
}

test('live: ⌘K / Ctrl+K inside a page frame asks the app to open the quick switcher', () => {
  const f = frame(true);
  const e = f.key({ metaKey: true });
  assert.equal(e.prevented, true);
  assert.deepEqual(JSON.parse(JSON.stringify(f.sent)), [[{ k: 'quick-open' }, '*']]);
  f.key({ ctrlKey: true, key: 'K' });
  assert.equal(f.sent.length, 2);
});

test('live: other keys, modified ⌘K and keys the page already handled are not forwarded', () => {
  const f = frame(true);
  f.key({ metaKey: true, key: 'j' });
  f.key({ key: 'k' });
  f.key({ metaKey: true, shiftKey: true });
  f.key({ ctrlKey: true, altKey: true });
  f.key({ metaKey: true, defaultPrevented: true });
  assert.equal(f.sent.length, 0);
});

test('live: a top-level page does not forward ⌘K', () => {
  const f = frame(false);
  const e = f.key({ metaKey: true });
  assert.equal(e.prevented, false);
});

test('whiteboard: ⌘K inside a board frame is forwarded too', () => {
  const f = frame(true, BOARD);
  f.key({ ctrlKey: true });
  assert.equal(f.sent.length, 1);
});
