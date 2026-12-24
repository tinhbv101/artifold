import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';

function load(extra = {}) {
  const window = {};
  vm.runInNewContext(readFileSync(new URL('./files/text-find@1.js', import.meta.url), 'utf8'), { window, ...extra });
  return window.TextFind;
}
const T = load();
const hits = (text, query, o = {}, F = T) => [...F.find(text, F.compile(query, o))].map(([a, b]) => text.slice(a, b));
const spans = (text, query, o = {}) => JSON.parse(JSON.stringify(T.find(text, T.compile(query, o))));
const NFD = (s) => s.normalize('NFD');

test('a plain letter never matches an accented one unless accents are ignored', () => {
  for (const text of ['ma mã má', NFD('ma mã má')]) {
    for (const query of ['ma', NFD('ma')]) {
      assert.deepEqual(hits(text, query), ['ma']);
      assert.equal(hits(text, query, { loose: true }).length, 3);
    }
    for (const query of ['mã', NFD('mã')]) {
      const [only, ...rest] = hits(text, query);
      assert.equal(only.normalize('NFC'), 'mã');
      assert.equal(rest.length, 0);
    }
  }
  assert.deepEqual(hits(NFD('mã'), 'm'), ['m']);
  assert.deepEqual(hits(NFD('mã'), 'a'), []);
});

test('đ is its own letter, and d only when accents are ignored', () => {
  assert.deepEqual(hits('đi di Đi', 'di'), ['di']);
  assert.deepEqual(hits('đi di Đi', 'đi'), ['đi', 'Đi']);
  assert.deepEqual(hits('đi di Đi', 'di', { loose: true }), ['đi', 'di', 'Đi']);
  assert.deepEqual(hits('đi di Đi', 'Di', { loose: true, exact: true }), ['Đi']);
});

test('places point into the stored text, composed or not', () => {
  const text = NFD('Tiếng Việt') + ' và Tiếng Việt';
  const [a, b] = spans(text, 'tiếng việt');
  assert.deepEqual(a, [0, NFD('Tiếng Việt').length]);
  assert.equal(text.slice(...b), 'Tiếng Việt');
  assert.deepEqual(hits('ơ' + '\u0323', 'ợ'), ['ơ\u0323'], 'half composed');
});

test('a match never cuts an emoji, a flag or a joined family', () => {
  assert.deepEqual(hits('👍🏽 👍', '👍'), ['👍']);
  assert.deepEqual(hits('👨‍👩‍👧 👨', '👨'), ['👨']);
  assert.deepEqual(spans('👨‍👩‍👧 xong', 'xong'), [[9, 13]]);
  assert.deepEqual(hits('🇻🇳🇳🇻', '🇳🇳'), []);
  assert.deepEqual(hits('❤️ ❤', '❤'), ['❤']);
});

test('letters whose lower case has another length do not move the places after them', () => {
  assert.deepEqual(spans('İİ ab', 'AB'), [[3, 5]]);
  assert.deepEqual(spans('ßẞ ab', 'ab'), [[3, 5]]);
  assert.deepEqual(hits('straße STRAßE', 'STRAßE'), ['straße', 'STRAßE']);
  assert.deepEqual(hits('İstanbul', 'istanbul', { loose: true }), ['İstanbul']);
  assert.deepEqual(hits('ΟΔΟΣ οδος οδοσ', 'οδος'), ['ΟΔΟΣ', 'οδος', 'οδοσ']);
});

test('match case, whole word, plain characters and hard spaces', () => {
  assert.deepEqual(hits('An an AN', 'an', { exact: true }), ['an']);
  assert.deepEqual(spans('an, lan an_ an2 (an)', 'an', { word: true }), [[0, 2], [17, 19]]);
  assert.deepEqual(hits('mã ma' + '\u0303', 'ma', { word: true }), []);
  assert.deepEqual(hits('C++ C+++ xC++', 'C++', { word: true }), ['C++', 'C++']);
  assert.deepEqual(hits('a.c abc', 'a.c'), ['a.c']);
  assert.deepEqual(hits('một\u00a0hai một hai', 'một hai'), ['một\u00a0hai', 'một hai']);
  assert.deepEqual(spans('aaaa', 'aa'), [[0, 2], [2, 4]]);
  assert.deepEqual(hits('abc', ''), []);
});

test('works where the browser cannot split text into characters by itself', () => {
  const F = load({ Intl: undefined });
  assert.deepEqual(hits(NFD('ma mã'), 'ma', {}, F), ['ma']);
  assert.deepEqual(hits('👨‍👩‍👧 👨', '👨', {}, F), ['👨']);
});

test('a place is carried over a change beside it, not over a change of itself', () => {
  const carry = (from, to, s, e) => JSON.parse(JSON.stringify(T.carry(from, to, [s, e])));
  assert.deepEqual(carry('một hai ba', 'một hai ba bốn', 4, 7), [4, 7]);
  assert.deepEqual(carry('một hai ba', 'xx một hai ba', 4, 7), [7, 10]);
  assert.equal(carry('một hai ba', 'một hại ba', 4, 7), null);
  assert.equal(carry('một hai ba', 'một ba', 4, 7), null);
  assert.deepEqual(carry('hai hai', 'hai hai hai', 0, 3), [0, 3]);
});

test('a long text is searched in time that grows with its length', () => {
  const time = (n) => {
    const text = 'ta'.repeat(n / 2) + NFD('ế'), t = performance.now();
    T.find(text, T.compile('taa', {}));
    return performance.now() - t;
  };
  time(20000);
  assert.ok(time(200000) < 2000);
});
