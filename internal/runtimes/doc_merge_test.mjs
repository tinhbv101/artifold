import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';

const read = (f) => readFileSync(new URL(f, import.meta.url), 'utf8');
const window = {}, ctx = { window, document: { readyState: 'loading', addEventListener() {} } };
vm.createContext(ctx);
for (const f of ['live@1.js', 'sheet-engine@1.js', 'doc-edit@1.js']) vm.runInContext(read('./files/' + f), ctx);
const D = window.DocEdit;
const plain = (v) => JSON.parse(JSON.stringify(v));
const eq = (a, b, m) => assert.deepEqual(plain(a), plain(b), m);

for (const file of ['doc_merge.json', 'doc_merge_random.json']) {
  test(`merge matches the shared cases of ${file}`, () => {
    for (const c of JSON.parse(read('./testdata/' + file))) eq(D.mergeField(c.field, c.base, c.ours, c.cur), c.want, c.name);
  });
}

test('an offset stays next to the same character when text moves around it', () => {
  const at = (from, to, off, after) => D.movedOffset([{ t: from }], [{ t: to }], off, after);
  assert.equal(at('một hai', 'XX một hai', 3), 6);
  assert.equal(at('một hai', 'một hai ba', 3), 3);
  assert.equal(at('he', 'heWo', 2), 4);
  assert.equal(at('abc', 'abXc', 2), 2);
  assert.equal(at('abc', 'abXc', 2, true), 3);
  assert.equal(at('một hai ba', 'một ba', 6), 4);
  assert.equal(at('a😀b', '🎉a😀b', 3), 5);
  assert.equal(at('ôi thôi', 'ôi thôi thôi', 7), 7);
  assert.equal(at('', 'abc', 0), 0);
  assert.equal(at('abc', '', 2), 0);
});

test('a caret beside a word that someone corrects stays beside it', () => {
  const at = (from, to, off, after) => D.movedOffset([{ t: from }], [{ t: to }], off, after);
  assert.equal(at('Tôi xoá', 'Tôi xóa', 7), 7);
  assert.equal(at('Tôi xoá', 'Tôi xóa', 4), 4);
  assert.equal(at('Tôi xoá đi', 'Tôi vừa xóa đi', 7), 11);
  assert.equal(at('xin ch', 'xin chào', 6), 8);
  assert.equal(at('một hai ba', 'một HAI ba', 4, true), 4);
  assert.equal(at('một hai ba', 'một HAI ba', 7), 7);
  assert.equal(at('giá 1.500', 'giá 1.750', 9), 9);
  assert.equal(at('một hai', 'một', 7), 3);
});

test('a caret between words never ends up inside one', () => {
  let seed = 7;
  const R = (n) => (seed = (seed * 48271) % 2147483647) % n, words = ['xoá', 'xóa', 'a', 'ab', 'aba', '1.5', '15', 'giá'];
  const text = () => Array.from({ length: R(6) }, () => words[R(words.length)]).join(R(3) ? ' ' : ', ');
  const letter = (c) => c !== undefined && /[\p{L}\d]/u.test(c), inside = (t, i) => (letter(t[i - 1]) && letter(t[i])) || /\d[.]\d/.test(t.slice(i - 1, i + 2)) || /\d[.]\d/.test(t.slice(i - 2, i + 1));
  for (let n = 0; n < 4000; n++) {
    const from = text(), to = text();
    for (let i = 0; i <= from.length; i++) if (!inside(from, i)) for (const after of [false, true]) {
      const j = D.movedOffset([{ t: from }], [{ t: to }], i, after);
      assert.ok(!inside(to, j), JSON.stringify([from, to, i, j, after]));
    }
  }
});
