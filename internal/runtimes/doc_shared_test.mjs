import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { boot } from './testdata/fakedom.mjs';
import { walk } from './testdata/whiteboard.mjs';

const SRC = readFileSync(new URL('./files/doc-shared@1.js', import.meta.url), 'utf8');
const PAGE = '0a1b2c3d-0000-4000-8000-00000000000a', OTHER = '0a1b2c3d-0000-4000-8000-00000000000b';
const REF = PAGE + '#b3', APP = 'https://app.example.test', URL_B3 = `${APP}/a/${PAGE}#block=b3`;
const all = (node, pred) => { const out = []; walk(node, (n) => { if (pred(n)) out.push(n); }); return out; };
const text = (node) => all(node, () => true).map((n) => n.textContent).join(' ');
const ok = (blocks, extra) => ({ state: 'ok', title: 'Bảng giá', url: URL_B3, blocks, ...extra });

function env(answer, o = {}) {
  let reply = answer;
  const st = { mode: 'live', unsent: new Set() };
  const e = boot([SRC], 'x', { fetch: async () => (reply instanceof Error ? Promise.reject(reply) : typeof reply === 'number' ? { ok: false, status: reply } : { ok: true, status: 200, json: async () => ({ origin: APP, max: 20, shared: reply }) }) });
  const El = e.root.constructor;
  const h = (tag, cls, parent, t) => { const n = new El(tag); if (cls) n.className = cls; if (t != null) n.textContent = t; parent?.append(n); return n; };
  const ui = e.window.DocShared.create({ h, paintRuns: (el, runs) => { el.textContent = (runs || []).map((r) => r.t).join(''); }, imgSrc: /^data:image\//,
    mode: () => st.mode, token: () => 'tok', unsent: () => st.unsent, ...o });
  const mount = (b = {}) => { const box = new El('div'); ui.mount(box, { id: 'x1', page: PAGE, block: 'b3', ...b }); return box; };
  return { ...e, ui, st, mount, answer: (r) => { reply = r; } };
}

test('a shared section shows read only, with a link to its source', async () => {
  const e = env({ [REF]: ok([{ id: 'b3', type: 'heading', level: 2, runs: [{ t: 'Giá' }] }, { id: 'b4', type: 'check', checked: 1, runs: [{ t: 'Xong' }] },
    { id: 'b5', type: 'table', rows: [[[{ t: 'A' }]], [[{ t: 'B' }]]] }, { id: 'b6', type: 'number', runs: [{ t: 'một' }] }, { id: 'b7', type: 'number', runs: [{ t: 'hai' }] }]) });
  const box = e.mount();
  assert.match(text(box), /Đang tải/);
  await e.tick(500);
  assert.equal(e.posts[0].url, '/t/tok/_live/computed');
  assert.match(text(box), /Giá[^]*Xong[^]*A[^]*B[^]*1\.[^]*2\./);
  const [head] = all(box, (n) => n.attrs?.role === 'heading');
  assert.equal(head.attrs['aria-level'], '2');
  const [link] = all(box, (n) => n.tagName === 'A');
  assert.deepEqual([link.href, link.rel, link.textContent], [URL_B3, 'noopener noreferrer', 'Nguồn: Bảng giá']);
  assert.equal(all(box, (n) => n.tagName === 'INPUT')[0].disabled, true);
  for (const n of all(box, () => true)) {
    assert.equal(n.contentEditable, undefined);
    assert.ok(!n.id && !n.dataset?.id && !['dc-block', 'dc-text', 'dc-cell'].some((c) => n.classList?.contains(c)), 'nothing the editor mistakes for a block of this page');
  }
});

test('a block nobody may see, a deleted one, a cut one and the limit each say so', async () => {
  const k = (b) => PAGE + '#' + b;
  const e = env({ [k('gone')]: { state: 'deleted', title: 'Bảng giá', url: URL_B3 }, [k('more')]: { state: 'limit' }, [k('long')]: ok([], { cut: true }) });
  const boxes = Object.fromEntries(['hidden', 'gone', 'more', 'long'].map((block) => [block, e.mount({ block })]));
  await e.tick(500);
  assert.match(text(boxes.hidden), /Không hiển thị được khối dùng chung này\./);
  assert.equal(all(boxes.hidden, (n) => n.tagName === 'A').length, 0);
  assert.ok(!text(boxes.hidden).includes(PAGE));
  assert.match(text(boxes.gone), /Khối nguồn đã bị xoá\.[^]*Nguồn: Bảng giá/);
  assert.match(text(boxes.more), /tối đa 20 khối/);
  assert.match(text(boxes.long), /quá dài/);
  assert.equal(e.posts.length, 1, 'one request for the whole page');
});

test('losing access clears what was shown, a failing server does not', async () => {
  const e = env({ [REF]: ok([{ type: 'paragraph', runs: [{ t: 'BÍ MẬT' }] }]) });
  const box = e.mount();
  await e.tick(500);
  e.answer(500);
  e.ui.refetch();
  await e.tick(500);
  assert.match(text(box), /BÍ MẬT/);
  e.answer({});
  await e.tick(5000);
  assert.doesNotMatch(text(box), /BÍ MẬT|Bảng giá/, 'retried, and access is gone');
  e.answer({ [REF]: ok([{ type: 'paragraph', runs: [{ t: 'BÍ MẬT' }] }]) });
  e.ui.refetch();
  await e.tick(500);
  assert.match(text(box), /BÍ MẬT/);
  e.answer(403);
  e.ui.refetch();
  await e.tick(500);
  assert.doesNotMatch(text(box), /BÍ MẬT/);
  e.answer({ [REF]: ok([{ type: 'paragraph', runs: [{ t: 'BÍ MẬT' }] }]) });
  e.ui.refetch();
  await e.tick(500);
  e.ui.clear();
  assert.doesNotMatch(text(box), /BÍ MẬT/, 'the page itself is gone');
  e.ui.refetch();
  await e.tick(500);
  assert.match(text(box), /BÍ MẬT/, 'only the right to edit was gone');
});

test('the page asks again every 5 minutes while it is visible, so access that ran out shows', async () => {
  const e = env({ [REF]: ok([{ type: 'paragraph', runs: [{ t: 'BÍ MẬT' }] }]) });
  await e.tick(300000);
  assert.equal(e.posts.length, 0, 'a page without shared blocks never asks');
  const box = e.mount();
  await e.tick(500);
  assert.equal(e.posts.length, 1);
  e.answer({});
  e.context.document.hidden = true;
  await e.tick(300000);
  assert.equal(e.posts.length, 1, 'a hidden tab waits');
  e.context.document.hidden = false;
  await e.tick(300000);
  assert.equal(e.posts.length, 2);
  assert.doesNotMatch(text(box), /BÍ MẬT/);
  e.answer({ [REF]: ok([{ type: 'paragraph', runs: [{ t: 'BÍ MẬT' }] }]) });
  await e.tick(300000);
  assert.match(text(box), /BÍ MẬT/, 'access given later shows');
});

test('a refused or failing request is tried again by itself, at most a minute later', async () => {
  for (const bad of [429, 500, new Error('offline')]) {
    const e = env({ [REF]: ok([{ type: 'paragraph', runs: [{ t: 'BÍ MẬT' }] }]) });
    const box = e.mount();
    await e.tick(500);
    e.answer(bad);
    e.ui.refetch();
    await e.tick(200000);
    const tried = e.posts.length;
    assert.ok(tried > 5 && tried < 12, `${tried} tries`);
    e.answer({});
    await e.tick(60000);
    assert.doesNotMatch(text(box), /BÍ MẬT/);
  }
});

test('a public reader, who gets no page or block id, still sees that it cannot be shown', async () => {
  const e = env({});
  e.st.mode = 'none';
  assert.match(text(e.mount({ page: '', block: '' })), /Không hiển thị được khối dùng chung này\./);
});

test('a late answer never puts back what a newer one took away', async () => {
  const waits = [], e = env({}, {});
  e.context.fetch = () => new Promise((r) => waits.push((shared) => r({ ok: true, status: 200, json: async () => ({ origin: APP, max: 20, shared }) })));
  const box = e.mount();
  await e.tick(500);
  e.ui.refetch();
  await e.tick(500);
  assert.equal(waits.length, 2);
  waits[1]({});
  await e.tick(10);
  waits[0]({ [REF]: ok([{ type: 'paragraph', runs: [{ t: 'BÍ MẬT' }] }]) });
  await e.tick(10);
  assert.doesNotMatch(text(box), /BÍ MẬT/);
});

test('viewers outside the app and drafts never ask for the source', async () => {
  const e = env({ [REF]: ok([]) });
  e.st.mode = 'none';
  const pub = e.mount();
  e.st.mode = 'draft';
  const draft = e.mount();
  e.ui.refetch();
  await e.tick(500);
  assert.equal(e.posts.length, 0);
  assert.match(text(pub), /Không hiển thị được/);
  assert.match(text(draft), /sau khi bạn xuất bản/);
});

test('a block just inserted waits until the server has it', async () => {
  const e = env({});
  e.st.unsent = new Set(['x1']);
  const box = e.mount();
  await e.tick(500);
  assert.match(text(box), /Đang tải/);
  e.st.unsent = new Set();
  e.answer({ [REF]: ok([{ type: 'paragraph', runs: [{ t: 'đây' }] }]) });
  e.ui.settle();
  await e.tick(500);
  assert.match(text(box), /đây/);
});

test('a shared or embedded page inside a shared block is a link and is not opened', async () => {
  const e = env({ [REF]: ok([{ type: 'embed', page: OTHER, block: 'q1' }, { type: 'embed', page: OTHER }, { type: 'embed', page: 'javascript:alert(1)' }, { type: 'image', src: 'https://evil.example.test/x.png', alt: 'ảnh' }]) });
  const box = e.mount();
  await e.tick(500);
  assert.deepEqual(all(box, (n) => n.tagName === 'A').map((a) => a.href).slice(0, -1), [`${APP}/a/${OTHER}#block=q1`, `${APP}/a/${OTHER}`]);
  assert.equal(all(box, (n) => n.tagName === 'IFRAME').length, 0);
  assert.equal(all(box, (n) => n.tagName === 'IMG')[0].src, undefined);
});

test('the picker lists the headings and blocks of the chosen document', async () => {
  const e = env({});
  const rec = (id, at, d) => ({ coll: 'blocks', id, data: { at, ...d } });
  e.context.fetch = async (url) => { e.posts.push({ url }); return { ok: true, status: 200, json: async () => ({ title: 'x', records: [rec('b2', 'a2', { type: 'paragraph', runs: [{ t: 'Đoạn' }] }), rec('b1', 'a1', { type: 'heading', level: 2, runs: [{ t: 'Giá' }] }),
    rec('b3', 'a3', { type: 'toc' }), rec('b4', 'a4', { type: 'divider' }), rec('b5', 'a5', { type: 'paragraph', runs: [] })] }) }; };
  const list = await e.ui.choices(PAGE, (r) => (r || []).map((x) => x.t).join(''));
  assert.equal(e.posts[0].url, `/t/tok/_live/refs?page=${PAGE}`);
  assert.deepEqual(JSON.parse(JSON.stringify(list('').map((x) => [x.id, x.title]))), [['', 'Cả trang'], ['b1', 'Mục: Giá'], ['b2', 'Đoạn']]);
  assert.deepEqual(JSON.parse(JSON.stringify(list('gIÁ').map((x) => x.id))), ['b1']);
});

test('Markdown of a shared block is a link to its source, never its text', () => {
  const read = (f) => readFileSync(new URL('./files/' + f, import.meta.url), 'utf8');
  const { window } = boot([read('sheet-engine@1.js'), read('doc-edit@1.js')], 'x');
  assert.equal(window.DocEdit.toMarkdown([{ id: 'x', type: 'embed', page: PAGE, block: 'b3' }]).trim(), `[Khối dùng chung](/a/${PAGE}#block=b3)`);
  assert.equal(window.DocEdit.toMarkdown([{ id: 'x', type: 'embed', page: '', block: '' }]).trim(), 'Không hiển thị được khối dùng chung này.');
  assert.equal(window.DocEdit.toMarkdown([{ id: 'x', type: 'embed', page: PAGE }]).trim(), `[Trang nhúng](/a/${PAGE})`);
});
