import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';
import { docPage, EDITOR, VIEWER } from './testdata/docpage.mjs';

const src = (f) => readFileSync(new URL('./files/' + f, import.meta.url), 'utf8');
const window = {};
vm.runInNewContext(src('doc-edit@1.js'), { window });
const D = window.DocEdit;
const eq = (a, b, ...m) => assert.deepEqual(JSON.parse(JSON.stringify(a)), b, ...m);

test('changing the type of a block drops what the new type cannot use', () => {
  eq(D.retype({ id: 'a', type: 'quote', tone: 'tip' }, 'paragraph').fields, { type: 'paragraph', tone: null });
  eq(D.retype({ id: 'a', type: 'quote', tone: 'tip' }, 'quote', { tone: 'danger' }).fields, { type: 'quote', tone: 'danger' });
  eq(D.retype({ id: 'a', type: 'code', lang: 'go' }, 'quote').fields, { type: 'quote', lang: null });
  eq(D.retype({ id: 'a', type: 'heading', level: 1, fold: 'closed' }, 'heading', { level: 2 }).fields, { type: 'heading', level: 2 });
  eq(D.retype({ id: 'a', type: 'heading', level: 1, fold: 'closed' }, 'bullet').fields, { type: 'bullet', level: null, fold: null });
  eq(D.retype({ id: 'a', type: 'paragraph', fold: 'closed' }, 'heading', { level: 2 }).fields, { type: 'heading', level: 2, fold: null }, 'left behind by an old tab');
});

test('a folding heading holds everything up to the next heading of the same or a higher level', () => {
  const h = (id, level, fold) => ({ id, type: 'heading', level, ...(fold ? { fold } : {}) }), p = (id) => ({ id, type: 'paragraph' });
  const over = D.foldsOver([p('a'), h('h1', 1, 'closed'), p('b'), h('h2', 2, 'open'), p('c'), h('h3', 2), p('d'), h('h4', 1), p('e')]);
  eq(Object.fromEntries(over), { a: [], h1: [], b: ['h1'], h2: ['h1'], c: ['h1', 'h2'], h3: ['h1'], d: ['h1'], h4: [], e: [] });
});

test('markdown keeps a line that only looks like a folding mark as text', () => {
  const h = (extra, t) => D.toMarkdown([{ type: 'heading', level: 1, runs: [{ t }], ...extra }]);
  eq(h({}, 'A <!-- fold:open -->'), '# A \\<!-- fold:open -->\n');
  eq(h({ fold: 'open' }, 'một\nhai'), '# một hai <!-- fold:open -->\n');
});

const SVG = 'http://www.w3.org/2000/svg', MATHML = 'http://www.w3.org/1998/Math/MathML';
const every = (n) => [n, ...n.children.flatMap(every)];
const only = (page) => ({ ...page, need: (...files) => files.forEach((f) => page.run(f)) });
function diagramPage() {
  const p = only(docPage({ missing: ['doc-shared@1.js', 'page-embed@1.js'] }));
  Object.assign(p.window, { Whiteboard: { register() {} }, __wbCore: {} });
  p.need('whiteboard-core-model@1.js', 'whiteboard-core-geometry@1.js', 'whiteboard-diagram-parse@1.js', 'whiteboard-mermaid@1.js', 'doc-diagram@1.js');
  return p.window.DocDiagram;
}

test('a diagram is drawn as SVG nodes, with its words as text and as a label', () => {
  const { draw } = diagramPage();
  for (const [source, words] of [
    ['flowchart LR\nA[Một]-->|đi| B{Hai}\nsubgraph g [Nhóm]\nB-.->C((x))\nD[(Kho)]\nend', ['Một', 'đi', 'Hai', 'Nhóm', 'Kho']],
    ['sequenceDiagram\nactor A\nA->>+B: hỏi\nB-->>-A: đáp\nNote over A,B: ghi\nalt có\nA->>A: tự\nelse không\nA->>B: lại\nend', ['A', 'hỏi', 'đáp', 'ghi', 'tự']],
    ['erDiagram\nA ||--o{ B : has\nA {\nint id\n}', ['A', 'B', 'has', 'id: int']],
    ['classDiagram\nA <|-- B\nclass A{\n+int x\n}', ['A', 'B', '+int x']],
  ]) {
    const { node, error } = draw(source);
    assert.equal(error, undefined, source);
    const nodes = every(node), said = nodes.filter((n) => n.nodeName === 'text').map((n) => n.textContent);
    for (const w of words) assert.ok(said.includes(w), `${w} in ${said}`);
    for (const n of nodes) {
      assert.equal(n.namespaceURI, SVG);
      for (const [k, v] of Object.entries(n.attrs)) assert.doesNotMatch(k + '=' + v, /^on|href|style|NaN|undefined|Infinity/);
    }
    assert.equal(node.getAttribute('role'), 'img');
    assert.match(node.getAttribute('aria-label'), /A|Một/);
  }
});

test('markup inside a diagram stays text', () => {
  const { draw } = diagramPage(), evil = '<img src=x onerror=alert(1)>';
  const { node } = draw(`flowchart LR\nA["${evil}"]-->B`);
  assert.ok(node.textContent.includes('<img'));
  assert.ok(every(node).every((n) => ['svg', 'g', 'rect', 'text', 'polyline', 'polygon'].includes(n.nodeName)));
});

test('a diagram that cannot be drawn says why, and a huge one is refused quickly', () => {
  const { draw } = diagramPage();
  assert.match(draw('gì đó').error, /Mermaid/);
  assert.ok(draw('flowchart LR').error);
  assert.match(draw('x'.repeat(20001)).error, /20000/);
  assert.match(draw('flowchart LR\n' + Array.from({ length: 250 }, (_, i) => `n${i}`).join('\n')).error, /200/);
  const dense = 'flowchart LR\n' + Array.from({ length: 300 }, (_, i) => `n${i % 199}-->n${(i * 7 + 1) % 200}`).join('\n'), t = performance.now();
  draw(dense);
  assert.ok(performance.now() - t < 2000, `took ${performance.now() - t} ms`);
});

function mathPage() {
  const p = docPage({ missing: ['doc-shared@1.js', 'page-embed@1.js'] });
  p.run('katex@0.19.1.min.js');
  p.run('doc-math@1.js');
  return p.window.DocMath;
}

test('a formula becomes MathML nodes only', () => {
  const { draw } = mathPage();
  for (const [source, has] of [['\\frac{a}{b}', 'mfrac'], ['\\sqrt[3]{x}', 'mroot'], ['\\begin{aligned}a&=b\\\\c&=d\\end{aligned}', 'mtable'], ['\\sum_{i=1}^n x_i \\tag{1}', 'munderover']]) {
    const { node, error } = draw(source);
    assert.equal(error, undefined, source);
    assert.equal(node.nodeName, 'math');
    const all = every(node);
    assert.ok(all.some((n) => n.nodeName === has), source);
    assert.ok(all.every((n) => n.namespaceURI === MATHML && n.nodeName !== 'annotation'));
    assert.match(node.getAttribute('aria-label'), /Công thức: /);
  }
  const table = draw('\\begin{aligned}a&=b\\end{aligned}').node, cells = every(table).filter((n) => n.nodeName === 'mtd');
  eq(cells.map((c) => c.getAttribute('class')), ['dm-right', 'dm-left']);
});

test('Vietnamese words stay whole in a formula and in its error', () => {
  const { draw } = mathPage(), said = (s) => draw(s).node.textContent;
  for (const w of ['Diện tích đất', 'í ấ ệ đ Đ ữ', 'Tổng']) assert.ok(said(`\\text{${w}} = 1`).replace(/\u00a0/g, ' ').includes(w), w);
  assert.ok(said('\\text{Diện tích}'.normalize('NFD')).replace(/\u00a0/g, ' ').includes('Diện tích'));
  assert.equal(said('\\mathbb{R}\\mathcal{L}\\mathfrak{g}'), 'ℝℒ𝔤');
  assert.match(draw('\\đấ').error, /lỗi/);
  assert.doesNotMatch(draw('\\text{đất').error, /[\u{F0000}-\u{F1EFF}]/u);
});

test('a formula cannot make links, pictures, styles or scripts', () => {
  const { draw } = mathPage();
  for (const s of ['\\href{javascript:alert(1)}{x}', '\\url{https://example.test}', '\\htmlStyle{position:fixed}{x}', '\\htmlClass{dc-bar}{x}', '\\includegraphics{https://example.test/a.png}',
    '\\text{<img src=x onerror=alert(1)>}', '\\color{red}x', '\\color{url(x)}x', '\\htmlData{a=b}{x}']) {
    const { node, error } = draw(s);
    if (error) continue;
    for (const n of every(node)) {
      assert.match(n.nodeName, /^m[a-z]+$/);
      for (const [k, v] of Object.entries(n.attrs)) if (k !== 'aria-label') assert.doesNotMatch(`${k}=${v}`, /^(on|href|src|style|id)|javascript|url/i, s);
    }
  }
});

test('a wrong, empty, growing or huge formula says so and stays cheap', () => {
  const { draw } = mathPage(), t = performance.now();
  assert.match(draw('\\frac{a').error, /lỗi/);
  assert.match(draw('  ').error, /LaTeX/);
  assert.match(draw('x'.repeat(4001)).error, /4000/);
  for (const s of ['\\def\\a{\\a}\\a', '\\\\\\newcommand{\\a}{x}\\a', '\\tag{' + 'x'.repeat(1500) + '}' + '\\df@tag'.repeat(200)]) assert.match(draw(s).error, /\\def/);
  assert.equal(draw('a\\\\def').error, undefined, 'a line break before the letters def');
  for (const s of ['{'.repeat(3900), '\\sqrt{'.repeat(600) + 'x' + '}'.repeat(600), 'x^{'.repeat(900) + 'x' + '}'.repeat(900), '\\implies'.repeat(480), '\\boxed{\\dots}'.repeat(300)]) {
    const r = draw(s);
    assert.ok(r.error || r.node);
  }
  assert.ok(performance.now() - t < 3000, `took ${performance.now() - t} ms`);
});

function codePage(o = {}) {
  const p = docPage({ missing: ['doc-shared@1.js', 'page-embed@1.js'], ...o });
  class Highlight extends Set {}
  const highlights = new Map();
  p.context.CSS.highlights = highlights;
  Object.assign(p.context, { Highlight, StaticRange: class { constructor(r) { Object.assign(this, r); } } });
  return { ...p, highlights };
}
const LANG_SAMPLES = {
  javascript: ['const a = "x"; // hết', [['keyword', 'const'], ['string', '"x"'], ['comment', '// hết']]],
  typescript: ['let n: number = 0x1F', [['keyword', 'let'], ['keyword', 'number'], ['number', '0x1F']]],
  json: ['{"a": "b", "c": 1.5, "d": null}', [['name', '"a"'], ['string', '"b"'], ['name', '"c"'], ['number', '1.5'], ['name', '"d"'], ['keyword', 'null']]],
  html: ['<a href="x">it\'s</a><!-- c -->', [['keyword', '<a'], ['name', 'href'], ['string', '"x"'], ['keyword', '>'], ['keyword', '</a'], ['keyword', '>'], ['comment', '<!-- c -->']]],
  css: ['a{color:#fff;margin:1.5em}', [['name', 'color'], ['number', '#fff'], ['name', 'margin'], ['number', '1.5em']]],
  python: ['def f(x): # hàm\n  return """a\nb"""', [['keyword', 'def'], ['name', 'f'], ['comment', '# hàm'], ['keyword', 'return'], ['string', '"""a\nb"""']]],
  go: ['func Đọc() { return `a\nb` }', [['keyword', 'func'], ['name', 'Đọc'], ['keyword', 'return'], ['string', '`a\nb`']]],
  rust: ["fn f<'a>(c: char) { 'x' }", [['keyword', 'fn'], ['name', "'a"], ['string', "'x'"]]],
  sql: ["SELECT * FROM t WHERE a = 'it''s' -- c", [['keyword', 'SELECT'], ['keyword', 'FROM'], ['keyword', 'WHERE'], ['string', "'it''s'"], ['comment', '-- c']]],
  yaml: ['a-b: true # c\nn: 5', [['name', 'a-b'], ['keyword', 'true'], ['comment', '# c'], ['name', 'n'], ['number', '5']]],
  bash: ['echo $HOME "$x" # c', [['name', '$HOME'], ['string', '"$x"'], ['comment', '# c']]],
};

test('each language colours comments, strings, numbers, keywords and names', () => {
  const p = codePage();
  p.run('doc-code@1.js');
  const { tokens, LANGS, langOf } = p.window.DocCode;
  for (const [lang, [code, want]] of Object.entries(LANG_SAMPLES)) eq(tokens(code, lang).map(([k, a, b]) => [k, code.slice(a, b)]), want, lang);
  for (const [id] of LANGS) for (const code of ['', 'x', '"', "'", '/*', '`', '\\', '<!--']) assert.doesNotThrow(() => tokens(code, id), id);
  assert.equal(langOf('js'), 'javascript');
  eq(tokens('const a', 'constructor'), []);
});

test('no input makes a tokenizer slow', () => {
  const p = codePage();
  p.run('doc-code@1.js');
  const { tokens, LANGS } = p.window.DocCode;
  for (const [id] of LANGS) for (const bit of ['a', '"', "'", '\\', '/*', '`', '<', '"""', ' ', '$', '-', '#', '@', '1', 'a ', '"a" ', "'a", '{', 'a-', '#[', '\n#', '0x']) {
    const code = bit.repeat(Math.floor(20000 / bit.length)), t = performance.now();
    tokens(code, id);
    assert.ok(performance.now() - t < 400, `${id} with ${JSON.stringify(bit)} took ${performance.now() - t} ms`);
  }
});

test('marks sit on the plain text of a block, also across line breaks, and each block clears only its own', () => {
  const p = codePage();
  p.run('text-marks@1.js');
  const M = p.window.TextMarks, make = (...kids) => { const n = p.doc.createElement('pre'); n.append(...kids); p.root.append(n); return n; };
  const strong = p.doc.createElement('strong');
  strong.append('def');
  const a = make('abc', strong, p.doc.createElement('br'), 'ghi'), b = make('xyz');
  assert.equal(M.read(a).text, 'abcdef\nghi');
  assert.equal(M.read(a).text, D.runsText(p.window.DocEdit.domToRuns(a)));
  M.set(a, 'find', [[2, 5], [7, 10]]);
  M.set(b, 'find', [[0, 1]]);
  const seen = () => [...p.highlights.get('find')].map((r) => [r.startContainer.nodeValue, r.startOffset, r.endContainer.nodeValue, r.endOffset]);
  eq(seen(), [['abc', 2, 'def', 2], ['ghi', 0, 'ghi', 3], ['xyz', 0, 'xyz', 1]]);
  assert.equal(a.childNodes.length, 4, 'no node was added');
  M.set(a, 'find', [[0, 3]]);
  eq(seen(), [['xyz', 0, 'xyz', 1], ['abc', 0, 'abc', 3]]);
  b.remove();
  M.prune();
  eq(seen(), [['abc', 0, 'abc', 3]]);
  M.clear(a);
  eq(seen(), []);
});

const STUBS = { missing: ['doc-shared@1.js', 'page-embed@1.js'] };
const para = (t, extra) => ({ type: 'paragraph', runs: [{ t }], ...extra });
const select = (sel, v) => { sel.value = v; sel.fire('change'); };
const pick = (p, id) => {
  const anchorNode = p.block(id).querySelector('.dc-text').firstChild, r = { startContainer: anchorNode, endContainer: anchorNode, startOffset: 0, endOffset: 0 };
  p.context.getSelection = () => ({ rangeCount: 1, anchorNode, getRangeAt: () => r, removeAllRanges() {}, addRange() {}, setBaseAndExtent() {} });
  p.emitDoc('selectionchange');
};

test('a callout shows its tone in words and an icon, for editors and readers', () => {
  for (const me of [undefined, VIEWER]) {
    const p = docPage(STUBS);
    p.hello({ a: { type: 'quote', tone: 'warning', runs: [{ t: 'Coi chừng' }] }, b: { type: 'quote', runs: [{ t: 'Trích' }] } }, me);
    const el = p.block('a');
    assert.ok(el.cls.has('dc-callout') && el.cls.has('dc-tone-warning'));
    assert.equal(el.querySelector('.dc-tone').textContent, '!Cảnh báo');
    assert.equal(el.querySelector('.dc-toneicon').getAttribute('aria-hidden'), 'true');
    assert.equal(el.querySelector('.dc-text').textContent, 'Coi chừng', 'the label is outside the text');
    assert.match(el.querySelector('.dc-text').getAttribute('aria-label'), /Cảnh báo/);
    assert.equal(p.block('b').querySelector('.dc-tone'), null);
  }
});

test('the type list turns a paragraph into a callout and back', async () => {
  const p = docPage(STUBS);
  p.hello({ a: para('Chữ') });
  pick(p, 'a');
  const type = p.root.querySelector('.dc-type');
  select(type, 'q-danger');
  assert.ok(p.block('a').cls.has('dc-tone-danger'));
  pick(p, 'a');
  assert.equal(type.value, 'q-danger');
  select(type, 'paragraph');
  await p.tick(500);
  eq(p.window.DocUI.state.blocks.a, { at: 'a0', type: 'paragraph', runs: [{ t: 'Chữ' }] });
});

test('each library loads only on a page that has such a block', async () => {
  const load = async (blocks) => {
    const p = docPage(STUBS);
    p.hello(blocks, VIEWER);
    await p.tick(200);
    return p.loads.filter((f) => !STUBS.missing.includes(f));
  };
  eq(await load({ a: para('x') }), []);
  eq(await load({ a: { type: 'code', lang: 'go' } }), ['text-marks@1.js', 'doc-code@1.js']);
  eq(await load({ a: { type: 'code', lang: 'math', runs: [{ t: 'x' }] } }), ['text-marks@1.js', 'doc-code@1.js', 'katex@0.19.1.min.js', 'doc-math@1.js']);
  eq((await load({ a: { type: 'code', lang: 'mermaid', runs: [{ t: 'x' }] } })).slice(2), ['whiteboard-core-model@1.js', 'whiteboard-core-geometry@1.js', 'whiteboard-diagram-parse@1.js', 'whiteboard-mermaid@1.js', 'doc-diagram@1.js']);
});

test('a reader sees the drawing and can open its source; a mistake shows the message and the source', async () => {
  const p = codePage();
  p.hello({ a: { type: 'code', lang: 'mermaid', runs: [{ t: 'flowchart LR\nA-->B' }] }, b: { type: 'code', lang: 'math', runs: [{ t: '\\frac{a' }] } }, VIEWER);
  assert.ok(!p.block('a').cls.has('dc-nosource'), 'the source shows until the drawing is there');
  await p.tick(500);
  const a = p.block('a'), b = p.block('b'), src = a.querySelectorAll('button').find((n) => n.textContent === 'Mã nguồn');
  assert.ok(a.querySelector('svg') && a.cls.has('dc-nosource'));
  assert.equal(src.getAttribute('aria-expanded'), 'false');
  src.click();
  assert.ok(!a.cls.has('dc-nosource'));
  assert.equal(src.getAttribute('aria-expanded'), 'true');
  assert.ok(!b.cls.has('dc-nosource'));
  assert.match(b.querySelector('.dc-drawnote').textContent, /lỗi/);
  assert.equal(b.querySelector('.dc-text').textContent, '\\frac{a');
});

test('typing in a formula draws it again and leaves the text alone', async () => {
  const p = codePage();
  p.hello({ a: { type: 'code', lang: 'math', runs: [{ t: 'x' }] } });
  await p.tick(500);
  const a = p.block('a'), tx = a.querySelector('.dc-text');
  assert.ok(a.querySelector('math') && !a.cls.has('dc-nosource'), 'an editor keeps the source open');
  tx.focus();
  tx.childNodes[0].nodeValue = '\\sqrt{x}';
  tx.fire('input');
  await p.tick(1000);
  assert.equal(p.block('a'), a, 'the block being edited is not rebuilt');
  assert.ok(a.querySelector('msqrt'));
  assert.equal(tx.childNodes.length, 1);
  eq(p.window.DocUI.state.blocks.a.runs, [{ t: '\\sqrt{x}' }]);
});

test('choosing a language colours the code and keeps the list in focus', async () => {
  const p = codePage();
  p.hello({ a: { type: 'code', runs: [{ t: 'return 1' }] }, b: { type: 'code', lang: 'brainfuck', runs: [{ t: '+' }] } });
  await p.tick(200);
  const sel = p.block('a').querySelector('.dc-lang');
  sel.focus();
  select(sel, 'go');
  await p.tick(500);
  assert.equal(p.window.DocUI.state.blocks.a.lang, 'go');
  assert.equal(p.highlights.get('dc-keyword').size, 1);
  assert.ok(p.block('a').contains(p.doc.activeElement) && p.doc.activeElement.cls.has('dc-lang'));
  assert.equal(p.block('b').querySelector('.dc-lang').value, 'brainfuck', 'a language we do not know stays');
});

test('the copy button works where the clipboard is closed to the page', async () => {
  const asked = [], p = codePage({ navigator: { clipboard: { writeText: () => Promise.reject(new Error('no')) } }, execCommand: (c) => asked.push(c) });
  p.hello({ a: { type: 'code', lang: 'go', runs: [{ t: 'a' }] } }, VIEWER);
  await p.tick(200);
  const btn = p.block('a').querySelectorAll('button').find((n) => n.textContent === 'Chép');
  btn.click();
  await p.tick(10);
  eq(asked, ['copy']);
  assert.equal(btn.textContent, 'Đã chép');
  assert.equal(p.doc.body.childNodes.length, 0);
});

const folded = { h1: { type: 'heading', level: 1, fold: 'closed', runs: [{ t: 'Một' }] }, a: para('trong một'), h2: { type: 'heading', level: 2, fold: 'closed', runs: [{ t: 'Hai' }] }, b: para('trong hai'), h3: { type: 'heading', level: 1, runs: [{ t: 'Ba' }] }, c: para('sau') };

test('a folding section starts as saved and opens only for this reader', async () => {
  const p = docPage(STUBS);
  p.hello(folded, VIEWER);
  eq(p.shownIds(), ['h1', 'h3', 'c']);
  const btn = p.block('h1').querySelector('.dc-fold');
  assert.equal(btn.getAttribute('aria-expanded'), 'false');
  btn.click();
  eq(p.shownIds(), ['h1', 'a', 'h2', 'h3', 'c'], 'the section inside keeps its own state');
  assert.equal(p.block('h1').querySelector('.dc-fold').getAttribute('aria-expanded'), 'true');
  p.batch([{ op: 'patch', coll: 'blocks', id: 'c', fields: { runs: [{ t: 'mới' }] } }]);
  assert.equal(p.shownIds().length, 5, 'an edit by someone else does not close it');
  await p.tick(500);
  eq(p.posted(), []);
});

test('links, the browser search and the table of contents open what they need', () => {
  const open = (act, toc) => {
    const p = docPage(STUBS);
    p.hello({ ...folded, ...(toc ? { t: { type: 'toc' } } : {}) }, VIEWER);
    act(p);
    return p;
  };
  const parent = {}, msg = (p, d) => { p.window.parent = parent; p.emit('message', { source: parent, data: d }); };
  eq(open((p) => msg(p, { k: 'open-block', id: 'b' })).shownIds(), ['h1', 'a', 'h2', 'b', 'h3', 'c']);
  eq(open((p) => msg(p, { k: 'open-block', id: 'h1' })).shownIds(), ['h1', 'a', 'h2', 'h3', 'c'], 'a link to a folding heading opens it');
  eq(open((p) => p.block('a').fire('beforematch')).shownIds(), ['h1', 'a', 'h2', 'h3', 'c']);
  const p = open((q) => q.root.querySelectorAll('.dc-toc').at(-1).querySelectorAll('a')[1].click(), true);
  assert.ok(p.shownIds().includes('b') && p.block('h2').scrolled);
  const q = open((x) => x.window.DocUI.reveal('a'));
  assert.ok(q.shownIds().includes('a'));
});

test('the editor sets how a heading folds', async () => {
  const p = docPage(STUBS);
  p.hello({ h: { type: 'heading', level: 1, runs: [{ t: 'Mục' }] }, d: { type: 'divider' }, x: { type: 'heading', level: 1 }, p: para('sau') });
  const sel = p.root.querySelector('.dc-foldsel');
  pick(p, 'p');
  assert.equal(sel.hidden, true);
  pick(p, 'h');
  assert.equal(sel.hidden, false);
  select(sel, 'closed');
  assert.equal(p.window.DocUI.state.blocks.h.fold, 'closed');
  eq(p.shownIds(), ['h', 'x', 'p']);
  p.batch([{ op: 'delete', coll: 'blocks', id: 'x' }]);
  eq(p.shownIds(), ['h']);
});

test('Backspace after a closed section opens it instead of deleting what is hidden', () => {
  const p = docPage(STUBS);
  p.hello({ h: { type: 'heading', level: 1, fold: 'closed', runs: [{ t: 'Mục' }] }, d: { type: 'divider' }, p: para('sau') });
  p.block('p').querySelector('.dc-text').focus();
  p.batch([{ op: 'patch', coll: 'blocks', id: 'd', fields: { at: 'a11' } }]);
  p.block('h').querySelector('.dc-fold').click();
  p.block('h').querySelector('.dc-fold').click();
  eq(p.shownIds(), ['h', 'p'], 'the block with the caret never hides');
  pick(p, 'p');
  p.block('p').querySelector('.dc-text').fire('keydown', { key: 'Backspace' });
  eq(p.shownIds(), ['h', 'd', 'p']);
  assert.ok(p.window.DocUI.state.blocks.d);
});

test('a shared section shows callouts, code and formulas like the page itself, all sections open', async () => {
  const ref = '0a1b2c3d-0000-4000-8000-00000000000a', shared = { [ref + '#h']: { state: 'ok', title: 'Nguồn', url: 'https://app.example.test/a/' + ref, blocks: [
    { id: 'h', type: 'heading', level: 1, fold: 'closed', runs: [{ t: 'Mục' }] }, { id: 'q', type: 'quote', tone: 'tip', runs: [{ t: 'Mẹo hay' }] }, { id: 'm', type: 'code', lang: 'math', runs: [{ t: 'x^2' }] }] } };
  const p = codePage({ missing: [], fetch: async (url, init) => (init?.method === 'POST' ? new Promise(() => {}) : { ok: true, status: 200, json: async () => ({ origin: 'https://app.example.test', max: 20, shared }) }) });
  p.hello({ e: { type: 'embed', page: ref, block: 'h' } });
  await p.tick(3000);
  const box = p.block('e'), text = box.textContent;
  assert.match(text, /Mục/);
  assert.match(text, /Mẹo hay/);
  assert.equal(box.querySelector('.dc-tone').textContent, '★Mẹo');
  assert.ok(box.querySelector('msup'), 'the formula is drawn');
  assert.equal(box.querySelector('.dc-lang'), null, 'read only');
});

test('a page draws only so many nodes in all, and says so', async () => {
  const p = codePage(), big = '\\begin{matrix}' + 'a&b\\\\'.repeat(400) + '\\end{matrix}';
  p.hello(Object.fromEntries(Array.from({ length: 30 }, (_, i) => ['m' + i, { type: 'code', lang: 'math', runs: [{ t: big }] }])), VIEWER);
  await p.tick(3000);
  const drawn = p.root.querySelectorAll('math').length;
  assert.ok(drawn > 5 && drawn < 30, `${drawn} drawn`);
  assert.ok(every(p.root).filter((n) => n.namespaceURI === MATHML).length <= 40000);
  assert.match(p.root.textContent, /quá nhiều sơ đồ và công thức/);
  p.batch(Array.from({ length: 20 }, (_, i) => ({ op: 'delete', coll: 'blocks', id: 'm' + i })));
  p.batch([{ op: 'set', coll: 'blocks', id: 'z', data: { at: 'z0', type: 'code', lang: 'math', runs: [{ t: 'x^2' }] } }]);
  await p.tick(500);
  assert.ok(p.block('z').querySelector('msup'), 'room comes back when blocks go');
});

test('a heading that ends in a folding mark and a space stays plain text', () => {
  eq(D.toMarkdown([{ type: 'heading', level: 1, runs: [{ t: 'A <!-- fold:open --> ' }] }]), '# A \\<!-- fold:open --> \n');
});

test('colouring time grows with the size of the code, not with its square', () => {
  const p = codePage();
  p.run('doc-code@1.js');
  const { tokens, LANGS } = p.window.DocCode;
  const best = (id, bit, size) => Math.min(...[1, 2, 3].map(() => { const code = bit.repeat(size / bit.length), t = performance.now(); tokens(code, id); return performance.now() - t; }));
  for (const [id] of LANGS) for (const bit of ['a:', ':a', '-/', 'a-', 'a.', '/a', '--', '@a', '$a', '#a', "'a", '=a', 'a=', '&a', '.a']) {
    let small = best(id, bit, 4000), large = best(id, bit, 20000);
    for (let again = 0; again < 20 && large >= 3 && large >= small * 12; again++) {
      small = Math.min(small, best(id, bit, 4000));
      large = Math.min(large, best(id, bit, 20000));
    }
    assert.ok(large < 3 || large < small * 12, `${id} with ${bit}: ${small} ms for 4,000 characters, ${large} ms for 20,000`);
  }
});

const formula = (t) => ({ type: 'code', lang: 'math', runs: [{ t }] });
const TYPER = { ...EDITOR, canEdit: false, canSuggest: true };
test('the source of a drawn block never hides under the caret', async () => {
  const p = codePage();
  p.hello({ a: formula('\\frac{a') }, TYPER);
  await p.tick(500);
  const a = p.block('a'), tx = a.querySelector('.dc-text');
  tx.focus();
  tx.fire('compositionstart');
  tx.childNodes[0].nodeValue = '\\frac{a}{b}';
  tx.fire('input', { isComposing: true });
  await p.tick(1000);
  assert.ok(a.querySelector('mfrac'), 'drawn while composing');
  assert.ok(!a.cls.has('dc-nosource'));
});

test('a formula someone else repairs keeps its source while the caret is in it', async () => {
  const p = codePage();
  p.hello({ a: formula('\\frac{a') }, TYPER);
  await p.tick(500);
  p.block('a').querySelector('.dc-text').focus();
  p.batch([{ op: 'patch', coll: 'blocks', id: 'a', fields: { runs: [{ t: '\\frac{a}{b}' }] } }]);
  await p.tick(500);
  assert.ok(p.block('a').querySelector('mfrac'));
  assert.ok(!p.block('a').cls.has('dc-nosource'));
});

test('changing the language right after typing in a formula does not throw', async () => {
  const p = codePage();
  p.hello({ a: formula('x') });
  await p.tick(500);
  const tx = p.block('a').querySelector('.dc-text');
  tx.focus();
  tx.childNodes[0].nodeValue = 'xy';
  tx.fire('input');
  select(p.block('a').querySelector('.dc-lang'), 'go');
  await p.tick(1000);
  assert.equal(p.window.DocUI.state.blocks.a.lang, 'go');
  assert.equal(p.block('a').querySelector('math'), null);
});

test('a line break a formula drops is named, one inside aligned is not', () => {
  const { draw } = mathPage();
  assert.match(draw('a=1\\\\b=2').note, /aligned/);
  assert.equal(draw('\\begin{aligned}a&=1\\\\b&=2\\end{aligned}').note, '');
});

test('the AI menu shows the folded text it is about to replace', () => {
  const p = docPage(STUBS), asked = [];
  p.window.AIBridge = { on: true, ask: (mode, input) => { asked.push(input); return new Promise(() => {}); } };
  p.hello(folded);
  const at = (id) => p.block(id).querySelector('.dc-text').firstChild;
  p.context.getSelection = () => ({ rangeCount: 1, anchorNode: at('h1'), getRangeAt: () => ({ startContainer: at('h1'), endContainer: at('h3'), startOffset: 0, endOffset: 1 }), removeAllRanges() {}, addRange() {}, setBaseAndExtent() {} });
  p.root.querySelectorAll('.dc-ai-item')[2].click();
  assert.match(asked[0], /trong hai/);
  eq(p.shownIds(), ['h1', 'a', 'h2', 'b', 'h3', 'c']);
});

test('moving a closed heading opens its section first and moves nothing', () => {
  const p = docPage(STUBS);
  p.hello(folded);
  pick(p, 'h1');
  p.block('h1').querySelector('.dc-text').fire('keydown', { key: 'ArrowDown', altKey: true, shiftKey: true });
  eq(D.ordered(p.window.DocUI.state).map((b) => b.id), ['h1', 'a', 'h2', 'b', 'h3', 'c']);
  assert.ok(p.shownIds().includes('a'));
});

test('a picture of the page shows every section', () => {
  const p = docPage(STUBS);
  p.hello(folded, VIEWER, { final: true });
  eq(p.shownIds(), ['h1', 'a', 'h2', 'b', 'h3', 'c']);
});

test('each folding arrow is named after its heading', () => {
  const p = docPage(STUBS);
  p.hello(folded, VIEWER);
  const btn = p.block('h1').querySelector('.dc-fold'), ids = btn.getAttribute('aria-labelledby').split(' ');
  eq(ids.map((id) => every(p.block('h1')).find((n) => n.id === id)).map((n) => n.getAttribute('aria-label') && n === btn ? 'arrow' : n.textContent), ['arrow', 'Một']);
});
