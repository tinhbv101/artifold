import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';

const read = (f) => readFileSync(new URL('./files/' + f, import.meta.url), 'utf8');
const window = { Whiteboard: { register() {} } };
const ctx = { window, document: { readyState: 'loading', addEventListener() {} } };
vm.createContext(ctx);
for (const f of ['design-comments@1.js', 'whiteboard-comments@1.js']) vm.runInContext(read(f), ctx);
const plain = (v) => JSON.parse(JSON.stringify(v));

for (const [name, C] of [['design', window.DesignComments], ['whiteboard', window.WhiteboardComments]]) {
  test(`${name}: reacting toggles only my own id and counts per emoji`, () => {
    const re = { '👍': [2], '🎉': [1, 2] };
    assert.deepEqual(plain(C.reactOps('c1', re, '👍', 1)), [{ op: 'patch', coll: 'comments', id: 'c1', fields: { re: { '👍': [2, 1], '🎉': [1, 2] } } }]);
    assert.deepEqual(plain(C.reactOps('c1', re, '🎉', 1)), [{ op: 'patch', coll: 'comments', id: 'c1', fields: { re: { '👍': [2], '🎉': [2] } } }]);
    assert.deepEqual(plain(C.reactOps('c1', { '👍': [1] }, '👍', 1)), [{ op: 'patch', coll: 'comments', id: 'c1', fields: { re: null } }]);
    assert.deepEqual(plain(C.reactionCounts(re, 1)), [{ emoji: '👍', count: 1, mine: false }, { emoji: '🎉', count: 2, mine: true }]);
    assert.deepEqual(plain(C.reactionCounts({ x: [1], '👍': 'bad' }, 1)), []);
    assert.equal(C.REACTIONS.length, 6);
  });
}
