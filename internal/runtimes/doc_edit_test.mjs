import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';

const read = (f) => readFileSync(new URL('./files/' + f, import.meta.url), 'utf8');
const window = {};
const ctx = { window, document: { readyState: 'loading', addEventListener() {} } };
vm.createContext(ctx);
for (const f of ['live@1.js', 'sheet-engine@1.js', 'doc-edit@1.js']) vm.runInContext(read(f), ctx);
const D = window.DocEdit, E = window.SheetEngine, L = window.Live;
const keys = { keyBetween: E.keyBetween, rekey: E.rekey };
const plain = (v) => (v === undefined ? v : JSON.parse(JSON.stringify(v)));
const eq = (a, b, m) => assert.deepEqual(plain(a), plain(b), m);

function docState(spec) {
  const st = { blocks: {} };
  const ks = E.rekey(spec.length);
  spec.forEach(([id, type, text, extra], k) => {
    st.blocks[id] = { at: ks[k], type, ...(text ? { runs: [{ t: text }] } : {}), ...(extra || {}) };
  });
  return st;
}
const apply = (st, ops) => L.applyOps(st, D.withBase(ops, st), D.mergeField).state;
const texts = (st) => D.ordered(st).map((b) => [b.type, D.runsText(b.runs)]);

test('markdown export matches the shared vectors', () => {
  const vs = JSON.parse(readFileSync(new URL('./testdata/doc_markdown.json', import.meta.url), 'utf8'));
  for (const v of vs) assert.equal(D.toMarkdown(v.blocks, v.people), v.markdown, v.name);
});

test('enter splits a block and keeps list type; empty list item turns to paragraph', () => {
  let st = docState([['a', 'paragraph', 'Xin chào'], ['b', 'bullet', 'mục']]);
  let r = D.split(D.ordered(st), 'a', 3, 'n1', keys);
  st = apply(st, r.ops);
  eq(texts(st), [['paragraph', 'Xin'], ['paragraph', ' chào'], ['bullet', 'mục']]);
  eq(r.focus, { id: 'n1', offset: 0 });
  r = D.split(D.ordered(st), 'b', 3, 'n2', keys);
  st = apply(st, r.ops);
  eq(texts(st).slice(2), [['bullet', 'mục'], ['bullet', '']]);
  r = D.split(D.ordered(st), 'n2', 0, 'n3', keys);
  st = apply(st, r.ops);
  eq(texts(st).slice(3), [['paragraph', '']]);
  r = D.split(D.ordered(docState([['h', 'heading', 'Tựa', { level: 2 }]])), 'h', 3, 'n4', keys);
  eq(r.ops[0].data.type, 'paragraph');
});

test('enter keeps order when keys tie', () => {
  const st = { blocks: { a: { at: 'a0', type: 'paragraph', runs: [{ t: 'ab' }] }, b: { at: 'a0', type: 'paragraph' } } };
  const r = D.split(D.ordered(st), 'a', 1, 'n', keys);
  const next = apply(st, r.ops);
  eq(D.ordered(next).map((x) => x.id), ['a', 'n', 'b']);
});

test('backspace at start merges, unwraps lists and removes a divider before', () => {
  let st = docState([['a', 'paragraph', 'một'], ['b', 'paragraph', 'hai'], ['c', 'check', 'ba', { checked: 1 }], ['d', 'divider'], ['e', 'paragraph', 'năm']]);
  st.blocks.b.runs = [{ t: 'h', b: 1 }, { t: 'ai' }];
  let r = D.merge(D.ordered(st), 'b');
  st = apply(st, r.ops);
  eq(r.focus, { id: 'a', offset: 3 });
  eq(st.blocks.a.runs, [{ t: 'một' }, { t: 'h', b: 1 }, { t: 'ai' }]);
  r = D.merge(D.ordered(st), 'c');
  st = apply(st, r.ops);
  eq([st.blocks.c.type, st.blocks.c.checked], ['paragraph', undefined]);
  r = D.merge(D.ordered(st), 'e');
  st = apply(st, r.ops);
  assert.equal(st.blocks.d, undefined);
  assert.equal(D.merge(D.ordered(st), 'a'), null);
});

test('marks toggle over a range and links accept only safe schemes', () => {
  let runs = [{ t: 'Xin chào bạn' }];
  runs = D.toggleMark(runs, 4, 8, 'b');
  eq(runs, [{ t: 'Xin ' }, { t: 'chào', b: 1 }, { t: ' bạn' }]);
  runs = D.toggleMark(runs, 0, 8, 'b');
  eq(runs, [{ t: 'Xin chào', b: 1 }, { t: ' bạn' }]);
  runs = D.toggleMark(runs, 0, 8, 'b');
  eq(runs, [{ t: 'Xin chào bạn' }]);
  runs = D.toggleMark(D.toggleMark(runs, 0, 3, 'i'), 0, 3, 'c');
  eq(runs, [{ t: 'Xin', i: 1, c: 1 }, { t: ' chào bạn' }]);
  eq(D.setLink(runs, 4, 8, 'javascript:alert(1)'), runs);
  eq(D.setLink([{ t: 'ab' }], 0, 2, 'https://example.test/x'), [{ t: 'ab', a: 'https://example.test/x' }]);
  eq(D.normalize([{ t: 'x', b: 2, a: 'data:x', html: '<b>' }, { t: '' }, 'bad']), [{ t: 'x' }]);
});

test('markdown shortcuts turn a paragraph into other blocks', () => {
  const cases = [['# Tựa', 'heading', 'Tựa'], ['## Hai', 'heading', 'Hai'], ['- mục', 'bullet', 'mục'], ['1. số', 'number', 'số'],
    ['> trích', 'quote', 'trích'], ['```go', 'code', 'go'], ['[] việc', 'check', 'việc'], ['xin', null, null]];
  for (const [text, type, rest] of cases) {
    const op = D.shortcut({ id: 'a', at: 'a0', type: 'paragraph', runs: [{ t: text }] });
    if (!type) { assert.equal(op, null, text); continue; }
    eq([op.op, op.fields.type, D.runsText(op.fields.runs)], ['patch', type, rest], text);
  }
  assert.equal(D.shortcut({ id: 'a', at: 'a0', type: 'bullet', runs: [{ t: '# x' }] }), null);
});

test('paste inserts plain text only, one block per line', () => {
  let st = docState([['a', 'paragraph', 'đầuđuôi'], ['z', 'paragraph', 'cuối']]);
  let n = 0;
  const r = D.pasteOps(D.ordered(st), 'a', 3, 3, '<b>một</b>\r\nhai\u0007\nba', () => 'p' + ++n, keys);
  st = apply(st, r.ops);
  eq(texts(st), [['paragraph', 'đầu<b>một</b>'], ['paragraph', 'hai'], ['paragraph', 'bađuôi'], ['paragraph', 'cuối']]);
  eq(r.focus, { id: D.ordered(st)[2].id, offset: 2 });
  for (const b of D.ordered(st)) for (const run of b.runs || []) eq(Object.keys(run), ['t']);
  const one = D.pasteOps(D.ordered(st), 'z', 0, 4, 'mới', () => 'q', keys);
  eq(apply(st, one.ops).blocks.z.runs, [{ t: 'mới' }]);
  const code = D.pasteOps(D.ordered(docState([['c', 'code', '']])), 'c', 0, 0, 'a\nb', () => 'x', keys);
  eq(code.ops[0].fields.runs, [{ t: 'a\nb' }]);
});

test('DOM reading keeps only allowed marks and drops scripts and unsafe links', () => {
  const t = (v) => ({ nodeType: 3, nodeValue: v });
  const el = (name, kids, attrs = {}) => ({ nodeType: 1, nodeName: name, childNodes: kids, getAttribute: (k) => (k in attrs ? attrs[k] : null) });
  const root = el('DIV', [t('a'), el('STRONG', [t('b'), el('EM', [t('c')])]), el('SCRIPT', [t('alert(1)')]),
    el('A', [t('x')], { href: 'javascript:alert(1)' }), el('A', [t('y')], { href: 'https://example.test' }), el('SPAN', [t('who')], { 'data-skip': '' }),
    el('IMG', [], { src: 'x', onerror: 'alert(1)' }), el('CODE', [t('k')])]);
  eq(D.domToRuns(root), [{ t: 'a' }, { t: 'b', b: 1 }, { t: 'c', b: 1, i: 1 }, { t: 'x' }, { t: 'y', a: 'https://example.test' }, { t: 'k', c: 1 }]);
});

function session(current) {
  const sent = [], timers = new Map();
  let dom = current, tid = 0;
  const s = D.createSession({
    read: () => dom, current: () => current, send: (ops) => sent.push(...ops), delay: 300,
    setTimeout: (fn) => (timers.set(++tid, fn), tid), clearTimeout: (id) => timers.delete(id),
  });
  return { s, sent, set: (r) => { dom = r; }, tick: () => { const fns = [...timers.values()]; timers.clear(); fns.forEach((f) => f()); } };
}

test('IME composition sends the final text once', () => {
  const t = session([{ t: 'Xin ' }]);
  t.s.compositionStart();
  t.set([{ t: 'Xin c' }]);
  assert.equal(t.s.input('a', true), false);
  t.set([{ t: 'Xin chà' }]);
  assert.equal(t.s.input('a', false), false);
  assert.equal(t.s.blocksKey({ key: 'Enter', isComposing: false }), false);
  t.set([{ t: 'Xin chào' }]);
  assert.equal(t.s.compositionEnd('a'), true);
  assert.equal(t.s.input('a', false), false);
  t.tick();
  eq(t.sent, [{ op: 'patch', coll: 'blocks', id: 'a', fields: { runs: [{ t: 'Xin chào' }] }, base: { runs: [{ t: 'Xin ' }] } }]);
  assert.equal(t.s.blocksKey({ key: 'Enter', keyCode: 229 }), false);
  assert.equal(t.s.blocksKey({ key: 'Enter', keyCode: 13 }), true);
});

test('typing is debounced into one patch and unchanged text sends nothing', () => {
  const t = session([{ t: 'a' }]);
  assert.equal(t.s.input('a'), false);
  t.set([{ t: 'ab' }]);
  t.s.input('a');
  t.set([{ t: 'abc' }]);
  t.s.input('a');
  t.s.flush();
  t.tick();
  eq(t.sent.map((o) => o.fields.runs), [[{ t: 'abc' }]]);
});

test('a remote update re-renders other blocks but not the one being edited', () => {
  const prev = docState([['a', 'paragraph', 'một'], ['b', 'paragraph', 'hai']]);
  const next = apply(prev, [{ op: 'patch', coll: 'blocks', id: 'a', fields: { runs: [{ t: 'MỘT' }] } },
    { op: 'patch', coll: 'blocks', id: 'b', fields: { runs: [{ t: 'HAI' }] } },
    { op: 'set', coll: 'blocks', id: 'c', data: { at: 'b0', type: 'divider' } }]);
  eq(D.changedIds(prev, next, 'a').sort(), ['b', 'c']);
  eq(D.changedIds(prev, prev, null), []);
});
