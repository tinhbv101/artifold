import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';

const window = {};
const ctx = { window, document: { readyState: 'loading', addEventListener() {} } };
vm.createContext(ctx);
vm.runInContext(readFileSync(new URL('./files/doc-draft@1.js', import.meta.url), 'utf8'), ctx);
const DD = window.DocDraft;
const plain = (v) => JSON.parse(JSON.stringify(v));

test('picks turn the dialog choices into publish picks; unchosen conflicts stay out', () => {
  const got = DD.picks([
    { id: 'b1', pick: 'ours' },
    { id: 'b2', pick: 'theirs' },
    { id: 'b3', pick: 'text', text: 'gộp' },
    { id: 'b4', pick: '' },
  ]);
  assert.deepEqual(plain(got), { b1: { pick: 'ours' }, b2: { pick: 'theirs' }, b3: { text: 'gộp' } });
});

test('choices name each side by conflict kind', () => {
  assert.deepEqual(plain(DD.choices({ kind: 'edit', type: 'paragraph' }).map((c) => c[0])), ['ours', 'theirs', 'text']);
  assert.deepEqual(plain(DD.choices({ kind: 'deleted_in_draft', type: 'paragraph' }).map((c) => c[1])), ['Xoá khối', 'Giữ bản người khác vừa sửa', 'Sửa tay']);
  assert.deepEqual(plain(DD.choices({ kind: 'deleted_in_doc', type: 'table' }).map((c) => c[0])), ['ours', 'theirs']);
});

test('the publish notice counts blocks whose pending suggestions were dropped', () => {
  assert.equal(DD.notice([]), 'Đã xuất bản bản nháp');
  assert.equal(DD.notice(['a', 'b']), 'Đã xuất bản bản nháp · đã bỏ đề xuất đang chờ trên 2 khối bạn sửa');
});

test('a side of a conflict names the style that differs, so equal texts can be told apart', () => {
  assert.equal(DD.styleText({ tone: 'tip' }), 'Khung: Mẹo');
  assert.equal(DD.styleText({ tone: '' }), 'Trích dẫn');
  assert.equal(DD.styleText({ lang: 'go', fold: 'closed' }), 'Ngôn ngữ: go · Thu gọn được, lúc đầu đóng');
  assert.equal(DD.styleText({ lang: '', fold: '' }), 'Ngôn ngữ: Chữ thường · Không thu gọn');
  assert.equal(DD.styleText(undefined), '');
});
