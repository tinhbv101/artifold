import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';

const SRC = readFileSync(new URL('./files/docs@1.js', import.meta.url), 'utf8');

function load() {
  // readyState 'loading' with a no-op listener keeps init() from touching the stub DOM.
  const window = {};
  const ctx = { window, document: { readyState: 'loading', addEventListener() {} } };
  vm.createContext(ctx);
  vm.runInContext(SRC, ctx);
  return window.__docs;
}

test('slug strips Vietnamese diacritics and makes ids unique', () => {
  const { _slug } = load();
  const used = new Set(['ket-qua']);
  assert.equal(_slug('Tổng quan', used), 'tong-quan');
  assert.equal(_slug('Tổng  quan!', used), 'tong-quan-2');
  assert.equal(_slug('Đường đi', used), 'duong-di');
  assert.equal(_slug('Kết quả', used), 'ket-qua-2');
  assert.equal(_slug('???', used), 'muc');
});
