import { test } from 'node:test';
import assert from 'node:assert/strict';
import { docPage, EDITOR, VIEWER } from './testdata/docpage.mjs';

const json = (v) => JSON.parse(JSON.stringify(v));
const eq = (a, b, ...m) => assert.deepEqual(json(a), b, ...m);
const term = (id, t, also = [], more = {}) => ({ id, term: t, also, meaning: 'Nghĩa ' + t, ...more });
const lib = (() => { const p = docPage(); p.run('text-marks@1.js'); p.run('doc-glossary@1.js'); return p.window.DocGlossary; })();
const found = (terms, text, allowed) => lib.match(lib.build(terms), text, allowed).map((m) => [m.term.id, text.slice(m.start, m.end)]);

test('whole words only, with Vietnamese letters, signs and hyphens', () => {
  const terms = [term(1, 'đơn'), term(2, 'C++'), term(3, 'CI/CD'), term(4, 'e-mail'), term(5, '.NET'), term(6, 'ISO 9001'), term(7, 'C#')];
  eq(found(terms, 'hoá đơn, đơng, ađơn; đơn_x'), [[1, 'đơn']]);
  eq(found(terms, 'viết C++, CI/CD và e-mail bằng .NET (C#) theo ISO 9001.'), [[2, 'C++'], [3, 'CI/CD'], [4, 'e-mail'], [5, '.NET'], [7, 'C#'], [6, 'ISO 9001']]);
  eq(found(terms, 'C+++ C++11 ASP.NET ISO 90012 xCI/CD C##'), []);
  eq(found([term(1, 'C1')], 'C1++ C1# C1'), [[1, 'C1']], 'a language name with signs is another word');
});

test('accents matter, letter case does not unless the term is all capitals', () => {
  eq(found([term(1, 'má')], 'mà ma mạ'), []);
  eq(found([term(1, 'Hoà đơn')], 'HOÀ ĐƠN'), [[1, 'HOÀ ĐƠN']]);
  eq(found([term(1, 'IT')], 'it It'), []);
  eq(found([term(1, 'IT')], 'phòng IT'), [[1, 'IT']]);
  eq(found([term(1, 'it'), term(2, 'IT')], 'IT it'), [[2, 'IT'], [1, 'it']]);
});

test('letters and marks typed apart are the same text, at the right place', () => {
  const apart = 'Tiếng Việt'.normalize('NFD'), text = `à`.normalize('NFD') + ` ${apart}, rồi`;
  eq(found([term(1, 'tiếng Việt')], text), [[1, apart]]);
  eq(found([term(1, apart)], 'nói tiếng Việt'), [[1, 'tiếng Việt']]);
  eq(found([term(1, 'việt')], 'tiếng Vie\u0323\u0302t\u0301'), [], 'a mark after the last letter makes another word');
  eq(found([term(1, 'hai từ')], 'hai\u00a0từ'), [[1, 'hai\u00a0từ']]);
  eq(found([term(1, 'xong')], 'İİ xong'), [[1, 'xong']]);
});

test('the longest term wins, nothing overlaps, and only the first place of a term is kept', () => {
  const terms = [term(1, 'đơn'), term(2, 'đơn hàng', ['ĐH']), term(3, 'hàng tồn kho'), term(4, 'tồn')];
  eq(found(terms, 'đơn hàng, đơn, đơn hàng, ĐH'), [[2, 'đơn hàng'], [1, 'đơn']]);
  eq(found(terms, 'đơn hàng tồn kho'), [[1, 'đơn'], [3, 'hàng tồn kho']]);
  eq(found(terms, 'ĐH rồi đơn hàng'), [[2, 'ĐH']]);
});

test('a run of spaces counts as one, at the right place', () => {
  eq(found([term(1, 'hoá đơn'), term(2, 'xong')], 'gửi  hoá \u00a0 đơn   xong'), [[1, 'hoá \u00a0 đơn'], [2, 'xong']]);
  eq(found([term(1, 'hoá đơn')], 'à  hoá  đơn'.normalize('NFD')), [[1, 'hoá  đơn'.normalize('NFD')]]);
});

test('a number inside a date or a longer number is not the term', () => {
  const terms = [term(1, '24/7'), term(2, 'v1'), term(3, '247')];
  eq(found(terms, '24/7/2026 1/24/7 v1.5 1.247 247,5'), []);
  eq(found(terms, 'trực 24/7, bản v1. Phòng 247.'), [[1, '24/7'], [2, 'v1'], [3, '247']]);
});

test('a term of the workspace comes before the same words of the team', () => {
  eq(found([term(7, 'kpi', [], { place: 'Kho' }), term(1, 'KPI')], 'KPI'), [[7, 'KPI']]);
});

test('a place that is not allowed does not hide the next one', () => {
  eq(found([term(1, 'KPI')], 'KPI, KPI', (start) => start > 0), [[1, 'KPI']]);
  eq(lib.match(lib.build([term(1, 'KPI')]), 'KPI, KPI', (start) => start > 0)[0].start, 5);
});

test('1,000 terms with four spellings over 2,000 blocks', () => {
  const words = 'hệ thống khách hàng đơn vị kế hoạch báo cáo doanh thu chi phí nhân sự quy trình dự án phòng ban mục tiêu kho sản phẩm'.split(' ');
  const pick = (i) => words[i % words.length], terms = Array.from({ length: 1000 }, (_, i) => term(i, `${pick(i)} ${pick(i * 7 + 3)} ${i}`, [`${pick(i)} ${pick(i * 3)} ${pick(i * 5)} ${i}`, `T${i}`, `mã-${i}`]));
  const blocks = Array.from({ length: 2000 }, (_, b) => Array.from({ length: 60 }, (_, w) => (w % 12 ? pick(b * w + w) : `T${(b * 13 + w) % 1000}`)).join(' '));
  const t0 = performance.now(), index = lib.build(terms), t1 = performance.now();
  let n = 0;
  for (const text of blocks) n += lib.match(index, text).length;
  const t2 = performance.now();
  console.log(`glossary: index ${(t1 - t0).toFixed(1)} ms, 2,000 blocks ${(t2 - t1).toFixed(1)} ms, one block ${((t2 - t1) / 2000).toFixed(3)} ms, ${n} places`);
  assert.ok(n > 5000);
  assert.ok(t2 - t0 < 3000);
});

const TERMS = [term(1, 'KPI', ['chỉ số chính'], { page: { id: '11111111-1111-4111-8111-111111111111', title: 'Bảng <b>KPI</b>' } }), term(2, 'OKR', [], { place: 'Kho', meaning: '<img src=x onerror=alert(1)>\nDòng hai' })];

async function open(blocks, me = EDITOR, { mark = true, on = true, terms = TERMS, Watch, missing = [] } = {}) {
  missing.push('doc-shared@1.js', 'page-embed@1.js', 'doc-code@1.js');
  const p = docPage({ missing }), sent = [], parent = { postMessage: (m) => sent.push(m) };
  class Highlight extends Set {}
  let watch = null;
  Object.assign(p.context, { MutationObserver: class { constructor(fn) { watch = fn; } observe() {} } });
  if (Watch) p.context.IntersectionObserver = p.window.IntersectionObserver = Watch;
  if (mark) Object.assign(p.context, { Highlight, StaticRange: class { constructor(r) { Object.assign(this, r); } } }), p.context.CSS.highlights = new Map();
  p.window.parent = parent;
  p.say = (data) => p.emit('message', { source: parent, data });
  p.hello(blocks, me);
  await p.tick(50);
  p.say({ k: 'glossary', on, terms });
  await p.tick(50);
  p.sent = sent;
  p.changed = async (el, removedNodes = []) => { watch([{ target: el, addedNodes: [], removedNodes }]); await p.tick(50); };
  p.marked = () => [...(p.context.CSS.highlights?.get('dc-term') || [])].map((r) => r.startContainer.nodeValue.slice(r.startOffset, r.endOffset));
  p.tx = (id) => p.block(id).querySelector('.dc-text');
  p.book = () => p.root.querySelectorAll('.dc-side button').find((b) => /Thuật ngữ/.test(b.getAttribute('aria-label')));
  p.list = () => p.root.querySelector('.dc-gllist');
  return p;
}
const para = (...runs) => ({ type: 'paragraph', runs: runs.map((r) => (typeof r === 'string' ? { t: r } : r)) });

test('marks lie beside the text: not in code, links or headings, once in each block', async () => {
  const blocks = {
    a: para('KPI và KPI'), b: { type: 'heading', level: 1, runs: [{ t: 'KPI' }] }, c: { type: 'code', runs: [{ t: 'KPI' }] },
    d: para({ t: 'KPI', a: 'https://example.test' }, ' rồi ', { t: 'OKR', c: 1 }, ' rồi OKR'), e: { type: 'table', rows: [[[{ t: 'KPI' }], [{ t: 'kpi, OKR' }]], [[{ t: 'KPI' }], [{ t: 'chỉ số chính' }]]] },
    f: para({ t: 'KPI', s: 's1', k: '-', u: 1 }, ' chỉ số chính'),
  };
  const p = await open(blocks), D = p.window.DocEdit;
  eq(p.marked().sort(), ['KPI', 'KPI', 'OKR', 'OKR', 'chỉ số chính'].sort());
  eq(D.domToRuns(p.tx('a')), [{ t: 'KPI và KPI' }]);
  assert.equal(p.tx('a').childNodes.length, 1);
  assert.equal(p.posted().length, 0);
});

test('a changed block is matched again and the others are left alone', async () => {
  const p = await open({ a: para('KPI'), b: para('OKR') }), reads = [], read = p.window.TextMarks.read;
  p.window.TextMarks.read = (el) => { reads.push(el); return read(el); };
  p.tx('a').replaceChildren('không còn');
  await p.changed(p.tx('a'));
  eq(p.marked(), ['OKR']);
  assert.deepEqual([...new Set(reads)], [p.tx('a')]);
});

test('without the highlight mechanism nothing is marked and the list still works', async () => {
  const p = await open({ a: para('KPI') }, EDITOR, { mark: false });
  eq(p.marked(), []);
  p.book().click();
  assert.match(p.list().textContent, /KPI/);
});

test('the list explains the terms of the page as plain text and opens the page through the shell', async () => {
  const p = await open({ a: para('KPI, OKR') }, { ...EDITOR, canEdit: false });
  p.book().click();
  const list = p.list();
  assert.equal(list.getAttribute('role'), 'dialog');
  assert.match(list.textContent, /<img src=x onerror=alert\(1\)>/);
  assert.match(list.textContent, /Kho/);
  assert.equal(list.querySelector('img'), null);
  assert.equal(list.querySelector('b'), null);
  list.querySelectorAll('button').find((b) => /Bảng/.test(b.textContent)).click();
  eq(p.sent.at(-1), { k: 'open-page', n: 0, id: TERMS[0].page.id });
  list.fire('keydown', { key: 'Escape' });
  assert.equal(p.list(), null);
  assert.equal(p.doc.activeElement, p.book());
  p.book().click();
  p.list().querySelectorAll('button').find((b) => /Thêm/.test(b.textContent)).click();
  eq(p.sent.at(-1), { k: 'glossary-add', n: 0, term: '' });
});

test('a reader who switched it off, and one who got nothing, has no button and no marks', async () => {
  const off = await open({ a: para('KPI') }, EDITOR, { on: false, terms: [] });
  assert.equal(off.book(), undefined);
  assert.ok(!off.loads.includes('doc-glossary@1.js'));
  const p = await open({ a: para('KPI') });
  p.say({ k: 'glossary', on: false, terms: [] });
  await p.tick(50);
  eq(p.marked(), []);
  assert.equal(p.book().hidden, true);
});

test('a message that does not come from the page around it, or is not a list, changes nothing', async () => {
  const p = await open({ a: para('KPI') }, VIEWER, { on: true, terms: null });
  assert.equal(p.book(), undefined);
  p.emit('message', { source: {}, data: { k: 'glossary', on: true, terms: TERMS } });
  await p.tick(50);
  assert.equal(p.book(), undefined);
});

test('a click on a term explains it, and Escape in the page around closes it until the next click', async () => {
  const p = await open({ a: para('KPI') }), tx = p.tx('a'), card = p.root.querySelector('.dc-glcard'), at = { target: tx, clientX: 5, clientY: 5 };
  p.context.document.createRange = () => ({ setStart() {}, setEnd() {}, getClientRects: () => [{ left: 0, right: 10, top: 0, bottom: 10 }] });
  p.root.querySelector('.dc-page').fire('click', at);
  p.root.querySelectorAll('div').filter((d) => d.contains(tx)).forEach((d) => d.fire('click', at));
  assert.equal(card.hidden, false);
  assert.match(card.textContent, /Nghĩa KPI/);
  assert.equal(card.querySelector('b'), null);
  p.say({ k: 'glossary-close' });
  assert.equal(card.hidden, true);
});

test('only blocks near the screen carry marks, and the list still knows the rest', async () => {
  let seen = null;
  const watched = new Set();
  const p = await open({ a: para('KPI'), b: para('OKR') }, EDITOR, { Watch: class { constructor(fn) { seen = fn; } observe(el) { watched.add(el); } unobserve() {} } });
  assert.deepEqual([...watched], [p.tx('a'), p.tx('b')]);
  eq(p.marked(), []);
  seen([{ target: p.tx('a'), isIntersecting: true }]);
  eq(p.marked(), ['KPI']);
  seen([{ target: p.tx('a'), isIntersecting: false }, { target: p.tx('b'), isIntersecting: true }]);
  eq(p.marked(), ['OKR']);
  p.book().click();
  assert.match(p.list().textContent, /Nghĩa KPI/);
});

test('a removed row lets the next place in the table carry the mark', async () => {
  const p = await open({ a: { type: 'table', rows: [[[{ t: 'KPI' }]], [[{ t: 'chỉ số chính' }]]] } }), row = p.block('a').querySelector('tr'), body = row.parentNode;
  eq(p.marked(), ['KPI']);
  row.remove();
  await p.changed(body, [row]);
  eq(p.marked(), ['chỉ số chính']);
});

test('terms sent again after a script failed to load are shown, and the same terms do not start over', async () => {
  const missing = ['text-marks@1.js'], p = await open({ a: para('KPI') }, EDITOR, { missing });
  assert.equal(p.book(), undefined);
  missing.splice(missing.indexOf('text-marks@1.js'), 1);
  p.say({ k: 'glossary', on: true, terms: TERMS });
  await p.tick(50);
  eq(p.marked(), ['KPI']);
  const read = p.window.TextMarks.read;
  let reads = 0;
  p.window.TextMarks.read = (el) => { reads++; return read(el); };
  p.say({ k: 'glossary', on: true, terms: json(TERMS) });
  await p.tick(50);
  assert.equal(reads, 0);
  p.say({ k: 'glossary', on: true, terms: [] });
  await p.tick(50);
  eq(p.marked(), []);
});
