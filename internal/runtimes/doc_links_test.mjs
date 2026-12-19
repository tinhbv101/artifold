import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';

const read = (f) => readFileSync(new URL('./files/' + f, import.meta.url), 'utf8');
const window = {};
const ctx = { window, document: { readyState: 'loading', addEventListener() {} } };
vm.createContext(ctx);
for (const f of ['live@1.js', 'sheet-engine@1.js', 'doc-edit@1.js']) vm.runInContext(read(f), ctx);
const D = window.DocEdit;
const plain = (v) => JSON.parse(JSON.stringify(v));
const PAGE = '0a1b2c3d-0000-4000-8000-00000000000a';
const HREF = 'https://app.example.test/a/' + PAGE;

test('[[ before the caret opens a page query', () => {
  assert.deepEqual(plain(D.linkQuery('Xem [[Kế h', 10)), { start: 4, q: 'Kế h' });
  assert.deepEqual(plain(D.linkQuery('[[', 2)), { start: 0, q: '' });
  assert.deepEqual(plain(D.linkQuery('a [[b]] c', 9)), null);
  assert.deepEqual(plain(D.linkQuery('a [[b\nc', 7)), null);
  assert.deepEqual(plain(D.linkQuery('a [b', 4)), null);
  assert.deepEqual(plain(D.linkQuery('[[' + 'x'.repeat(81), 83)), null);
  assert.deepEqual(plain(D.linkQuery('[[abc', 3)), { start: 0, q: 'a' });
});

test('picking a page replaces the [[query with a linked title', () => {
  const runs = [{ t: 'Xem ' }, { t: '[[Kế', b: 1 }, { t: ' nhé' }];
  const r = D.pageLink(runs, 4, 8, 'Kế hoạch', HREF);
  assert.deepEqual(plain(r.runs), [{ t: 'Xem ' }, { t: 'Kế hoạch', a: HREF }, { t: '  nhé' }]);
  assert.equal(r.caret, 4 + 'Kế hoạch'.length + 1);
  assert.deepEqual(plain(D.pageLink([{ t: '[[x' }], 0, 3, 'T', 'javascript:x').runs), [{ t: 'T ' }]);
});

test('embed blocks export as a page link in Markdown', () => {
  assert.equal(D.toMarkdown([{ type: 'embed', page: PAGE }]), '[Trang nhúng](/a/' + PAGE + ')\n');
});
