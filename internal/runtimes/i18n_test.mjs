import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { boot } from './testdata/fakedom.mjs';
import { walk } from './testdata/whiteboard.mjs';

const read = (f) => readFileSync(new URL('./files/' + f, import.meta.url), 'utf8');
const catalog = readFileSync(new URL('../i18n/runtime.en.json', import.meta.url), 'utf8');
const files = ['live@1.js', 'sheet-engine@1.js', 'form-edit@1.js', 'form@1.js'].map(read);
const text = (node) => { const out = []; walk(node, (n) => out.push(n.textContent)); return out.join(' '); };
const SNAP = [
  { coll: 'settings', id: 'form', seq: 1, data: { title: 'Survey', public: 1 } },
  { coll: 'fields', id: 'f1', seq: 1, data: { at: 'a0', type: 'text', label: 'Name' } },
];

function formText(prelude) {
  const e = boot([...prelude, ...files], 'form', {});
  e.window.parent = { postMessage() {} };
  e.streams[0].emit('hello', { seq: 1, me: { id: 1, name: 'Owner', canEdit: true, owner: true, client: 'c1' }, snapshot: SNAP, liveToken: 'lt' });
  return text(e.root);
}

test('i18n: a runtime shows English when the shell installs the English catalog', () => {
  const en = formText([`globalThis.TP_I18N = ${catalog};`]);
  assert.match(en, /Close the form/);
  assert.doesNotMatch(en, /Đóng biểu mẫu/);
});

test('i18n: without a catalog the runtime stays Vietnamese', () => {
  assert.match(formText([]), /Đóng biểu mẫu/);
});
