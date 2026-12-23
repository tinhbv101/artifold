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
const plain = (v) => (v === undefined ? v : JSON.parse(JSON.stringify(v)));
const eq = (a, b, m) => assert.deepEqual(plain(a), plain(b), m);
const me = { uid: 7, sid: 'n1' };

test('normalize keeps suggestion fields and never merges different suggestions', () => {
  const runs = D.normalize([{ t: 'a' }, { t: 'b', s: 's1', k: '+', u: 7, n: 'An', w: 5 }, { t: 'c', s: 's1', k: '+' }, { t: 'd', s: 's2', k: '+' }, { t: 'e', s: 'bad id', k: '+' }]);
  eq(runs, [{ t: 'a' }, { t: 'bc', s: 's1', k: '+', u: 7, n: 'An', w: 5 }, { t: 'd', s: 's2', k: '+' }, { t: 'e' }]);
});

test('typing in suggestion mode adds an insertion run and keeps the base text', () => {
  const r = D.suggestEdit([{ t: 'Xin chào' }], 'Xin bạn chào', me);
  eq(r.runs, [{ t: 'Xin ' }, { t: 'bạn ', s: 'n1', k: '+' }, { t: 'chào' }]);
  eq(r.caret, 8);
  eq(D.runsText(D.baseRuns(r.runs)), 'Xin chào');
});

test('deleting marks text as deleted instead of removing it; caret moves before it', () => {
  const r = D.suggestEdit([{ t: 'Xin chào' }], 'Xin chà', { ...me, forward: false });
  eq(r.runs, [{ t: 'Xin chà' }, { t: 'o', s: 'n1', k: '-' }]);
  eq(r.caret, 7);
  const again = D.suggestEdit(r.runs, 'Xin cho', { ...me, sid: 'n2' });
  eq(again.runs, [{ t: 'Xin ch' }, { t: 'ào', s: 'n1', k: '-' }]);
  eq(again.caret, 6);
  const fwd = D.suggestEdit([{ t: 'abc' }], 'ac', { ...me, forward: true });
  eq(fwd.caret, 2);
});

test('deleting inside my own insertion removes it; others\' suggestions stay', () => {
  const runs = [{ t: 'a' }, { t: 'xy', s: 's1', k: '+', u: 7 }, { t: 'zz', s: 's9', k: '+', u: 8 }];
  eq(D.suggestEdit(runs, 'axzz', me).runs, [{ t: 'a' }, { t: 'x', s: 's1', k: '+', u: 7 }, { t: 'zz', s: 's9', k: '+', u: 8 }]);
  eq(D.suggestEdit(runs, 'axyz', me).runs, runs);
});

test('typing over a selection suggests a replacement', () => {
  const r = D.suggestEdit([{ t: 'một hai ba' }], 'một 2 ba', me);
  eq(r.runs, [{ t: 'một ' }, { t: 'hai', s: 'n1', k: '-' }, { t: '2', s: 'n1', k: '+' }, { t: ' ba' }]);
  eq(r.caret, 8);
});

test('accept and reject one or all suggestions', () => {
  const runs = [{ t: 'Xin ' }, { t: 'chào', s: 's1', k: '-', u: 7 }, { t: ' bạn' }, { t: ' nhé', s: 's2', k: '+', u: 8 }];
  eq(D.runsText(D.accept(runs, 's1')), 'Xin  bạn nhé');
  eq(D.runsText(D.reject(runs, 's2')), 'Xin chào bạn');
  eq(D.runsText(D.accept(runs)), 'Xin  bạn nhé');
  eq(D.runsText(D.reject(runs)), 'Xin chào bạn');
  eq(D.reject(runs, 's1').filter((r) => r.s).length, 1);
});

test('settle builds ops for every block holding the suggestion; suggestions are listed in order', () => {
  const st = { blocks: {
    a: { at: 'a0', type: 'paragraph', runs: [{ t: 'x' }, { t: 'y', s: 's1', k: '+', u: 7, n: 'An', w: 5 }] },
    b: { at: 'a1', type: 'heading', level: 1, runs: [{ t: 'z', s: 's2', k: '-', u: 8, n: 'Bình', w: 6 }] },
    c: { at: 'a2', type: 'paragraph', runs: [{ t: 'plain' }] },
  } };
  const blocks = D.ordered(st);
  eq(D.suggestions(blocks).map((s) => [s.id, s.block, s.kind, s.inserted, s.deleted, s.by]),
    [['s1', 'a', 'insert', 'y', '', 'An'], ['s2', 'b', 'delete', '', 'z', 'Bình']]);
  eq(D.settleOps(blocks, 's2', true), [{ op: 'patch', coll: 'blocks', id: 'b', fields: { runs: [] }, base: { runs: st.blocks.b.runs }, settles: 's2' }]);
  eq(D.settleOps(blocks, null, true).map((o) => o.id), ['a', 'b']);
  eq(D.settleOps(blocks, null, false)[0].fields.runs, [{ t: 'x' }]);
});

test('markdown and toc items use accepted text only', () => {
  const blocks = [
    { id: 't', type: 'toc' },
    { id: 'h1', type: 'heading', level: 1, runs: [{ t: 'Mở' }, { t: ' đầu', s: 's1', k: '+' }] },
    { id: 'p', type: 'paragraph', runs: [{ t: 'chữ' }] },
    { id: 'h2', type: 'heading', level: 2, runs: [{ t: 'Hai', s: 's2', k: '-' }] },
  ];
  eq(D.toMarkdown(blocks), '[TOC]\n\n# Mở\n\nchữ\n\n## Hai\n');
  eq(D.tocItems(blocks), [{ id: 'h1', level: 1, text: 'Mở' }, { id: 'h2', level: 2, text: 'Hai' }]);
});

function fakeSession(dom, runs) {
  const sent = [], painted = [], timers = [];
  const s = D.createSession({
    read: () => [{ t: dom.text }],
    current: () => runs,
    send: (ops) => sent.push(...ops),
    suggest: () => ({ uid: 7, sid: 'x' + (painted.length + 1) }),
    repaint: (id, r, caret) => { dom.text = D.runsText(r); painted.push({ id, runs: r, caret }); },
    setTimeout: (f) => timers.push(f), clearTimeout() {},
  });
  return { s, sent, painted, timers };
}

test('suggestion mode waits for IME composition, then suggests the composed text', () => {
  const dom = { text: 'Xin chào' };
  const { s, sent, painted } = fakeSession(dom, [{ t: 'Xin chào' }]);
  s.compositionStart();
  dom.text = 'Xin chàoo';
  assert.equal(s.input('b1', true), false);
  dom.text = 'Xin chào bạn';
  assert.equal(s.input('b1', false), false);
  assert.equal(painted.length, 0);
  assert.equal(s.compositionEnd('b1'), true);
  eq(painted[0].runs, [{ t: 'Xin chào' }, { t: ' bạn', s: 'x1', k: '+' }]);
  eq(painted[0].caret, 12);
  s.flush();
  eq(sent, [{ op: 'patch', coll: 'blocks', id: 'b1', fields: { runs: painted[0].runs }, base: { runs: [{ t: 'Xin chào' }] } }]);
});

test('suggestion mode keeps struck text when it is deleted again and repaints it', () => {
  const runs = [{ t: 'ab' }, { t: 'c', s: 's1', k: '-', u: 7 }];
  const dom = { text: 'ab' };
  const { s, painted } = fakeSession(dom, runs);
  assert.equal(s.input('b1', false, false), false);
  eq(painted[0].runs, runs);
  eq(painted[0].caret, 2);
  assert.equal(dom.text, 'abc');
});

test('runView describes how a suggestion run is shown', () => {
  eq(D.runView({ t: 'x' }), null);
  const v = D.runView({ t: 'x', s: 's1', k: '+', n: 'An', w: 1766000000 });
  assert.equal(v.tag, 'ins');
  assert.match(v.label, /^An đề xuất thêm/);
  assert.equal(D.runView({ t: 'x', s: 's1', k: '-' }).tag, 'del');
});

test('DOM reading keeps suggestion marks so normal typing does not drop them', () => {
  const t = (v) => ({ nodeType: 3, nodeValue: v });
  const el = (name, kids, attrs = {}) => ({ nodeType: 1, nodeName: name, childNodes: kids, getAttribute: (k) => (k in attrs ? attrs[k] : null) });
  const root = el('DIV', [t('a'), el('INS', [t('b')], { 'data-s': 's1', 'data-k': '+' }), el('DEL', [el('STRONG', [t('c')])], { 'data-s': 's2', 'data-k': '-' }), el('INS', [t('d')])]);
  eq(D.domToRuns(root), [{ t: 'a' }, { t: 'b', s: 's1', k: '+' }, { t: 'c', b: 1, s: 's2', k: '-' }, { t: 'd' }]);
});
