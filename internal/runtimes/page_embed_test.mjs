import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { boot } from './testdata/fakedom.mjs';
import { walk } from './testdata/whiteboard.mjs';

const SRC = readFileSync(new URL('./files/page-embed@1.js', import.meta.url), 'utf8');
const PAGE = '0a1b2c3d-0000-4000-8000-00000000000a';
const OTHER = '0a1b2c3d-0000-4000-8000-00000000000b';

function env(opts = {}) {
  const e = boot([SRC], 'x', opts);
  const sent = [];
  const parent = { postMessage: (m) => sent.push(m) };
  e.window.parent = parent;
  const reply = (data, source = parent) => e.emit('message', { source, data });
  return { ...e, PE: e.window.PageEmbed, sent, parent, reply };
}

function all(node, pred) {
  const out = [];
  walk(node, (n) => { if (pred(n)) out.push(n); });
  return out;
}
const text = (node) => all(node, () => true).map((n) => n.textContent).join(' ');

test('member embed asks the app shell to load a named sandboxed frame and never sees its URL', async () => {
  const e = env();
  const host = new (e.root.constructor)('div');
  e.PE.mount(host, { page: PAGE, member: true });
  const [frame] = all(host, (n) => n.tagName === 'IFRAME');
  assert.ok(frame, 'frame placed before asking');
  assert.equal(frame.getAttribute('sandbox'), 'allow-scripts allow-popups');
  assert.ok(frame.getAttribute('title'));
  assert.match(frame.getAttribute('name'), /^pe-[0-9a-z]{16}$/);
  assert.equal(frame.src, 'about:blank');
  assert.equal(e.sent.length, 1);
  assert.deepEqual(Object.keys(e.sent[0]).sort(), ['k', 'n', 'name', 'page']);
  assert.equal(e.sent[0].k, 'embed-frame');
  assert.equal(e.sent[0].page, PAGE);
  assert.equal(e.sent[0].name, frame.getAttribute('name'));
  e.reply({ k: 'embed-frame', n: e.sent[0].n, ok: true, url: 'https://content.example.test/t/tok/index.html' }, {});
  await e.tick(0);
  assert.equal(frame.hidden, true, 'reply from another window is ignored');
  e.reply({ k: 'embed-frame', n: e.sent[0].n, ok: true, url: 'https://content.example.test/t/tok/index.html' });
  await e.tick(0);
  assert.equal(frame.hidden, false);
  assert.equal(frame.src, 'about:blank', 'the frame never navigates itself, even if a reply carries a URL');
  assert.doesNotMatch(text(host), /Không có quyền xem/);
});

test('chart embeds pass the chart id to the app shell', () => {
  const e = env();
  const host = new (e.root.constructor)('div');
  e.PE.mount(host, { page: PAGE, chart: 'c1:x2', member: true });
  assert.equal(e.sent[0].chart, 'c1:x2');
  const bad = new (e.root.constructor)('div');
  e.PE.mount(bad, { page: PAGE, chart: 'bad chart/..', member: true });
  assert.equal(e.sent.length, 1, 'a malformed chart id never reaches the bridge');
  assert.match(text(bad), /Không có quyền xem/);
});

test('no access or a deleted page shows the placeholder', async () => {
  const e = env();
  const host = new (e.root.constructor)('div');
  e.PE.mount(host, { page: PAGE, member: true });
  e.reply({ k: 'embed-frame', n: e.sent[0].n, ok: false });
  await e.tick(0);
  assert.equal(all(host, (n) => n.tagName === 'IFRAME').length, 0);
  assert.match(text(host), /Không có quyền xem/);
});

test('an invalid page id never reaches the bridge', () => {
  const e = env();
  const host = new (e.root.constructor)('div');
  e.PE.mount(host, { page: '../x', member: true });
  assert.equal(e.sent.length, 0);
  assert.match(text(host), /Không có quyền xem/);
});

test('public links and thumbnails show only a title card for public targets', async () => {
  const e = env({ fetch: async () => ({ ok: true, status: 200, json: async () => ({ titles: { [PAGE]: 'Kế hoạch công khai' } }) }) });
  const pub = new (e.root.constructor)('div'), hidden = new (e.root.constructor)('div');
  e.PE.mount(pub, { page: PAGE, member: false });
  e.PE.mount(hidden, { page: OTHER, member: false });
  await e.tick(10);
  assert.equal(e.sent.length, 0, 'no bridge outside the app');
  assert.equal(e.posts.filter((p) => p.url.endsWith('/_live/embeds')).length, 1, 'one fetch per page');
  assert.equal(e.posts[0].url, '/p/abc/_live/embeds');
  assert.match(text(pub), /Kế hoạch công khai/);
  assert.equal(all(pub, (n) => n.tagName === 'IFRAME').length, 0);
  assert.equal(text(hidden).trim(), '');
  assert.equal(hidden.hidden, true);
});

test('page search goes through the bridge and keeps only well-formed pages', async () => {
  const e = env();
  const got = e.PE.search('Kế');
  assert.deepEqual({ k: e.sent[0].k, q: e.sent[0].q }, { k: 'page-search', q: 'Kế' });
  e.reply({ k: 'page-search', n: e.sent[0].n, pages: [
    { id: PAGE, title: 'Kế hoạch', kind: 'doc', url: 'https://app.example.test/a/' + PAGE },
    { id: 'bad', title: 'x', url: 'https://app.example.test/a/bad' },
    { id: OTHER, title: 'Lừa', url: 'javascript:alert(1)' },
  ] });
  const items = await got;
  assert.deepEqual(JSON.parse(JSON.stringify(items)), [{ id: PAGE, title: 'Kế hoạch', kind: 'doc', url: 'https://app.example.test/a/' + PAGE }]);
});

test('the picker lists results and picks with the keyboard', async () => {
  const e = env();
  let picked = null;
  const p = e.PE.picker({ x: 10, y: 20, onPick: (it) => { picked = it; } });
  p.query('Kế');
  await e.tick(300);
  const req = e.sent.find((m) => m.k === 'page-search');
  assert.ok(req, 'searched');
  e.reply({ k: 'page-search', n: req.n, pages: [
    { id: PAGE, title: 'Kế hoạch', kind: 'doc', url: 'https://app.example.test/a/' + PAGE },
    { id: OTHER, title: 'Kế toán', kind: 'sheet', url: 'https://app.example.test/a/' + OTHER },
  ] });
  await e.tick(10);
  const opts = all(p.el, (n) => n.attrs?.role === 'option');
  assert.equal(opts.length, 2);
  assert.match(text(p.el), /Kế toán/);
  assert.equal(p.key({ key: 'ArrowDown', preventDefault() {} }), true);
  assert.equal(p.key({ key: 'Enter', preventDefault() {} }), true);
  assert.equal(picked.id, OTHER);
  assert.equal(p.el.hidden, true);
});

test('the picker lists other choices, names the active one and stays inside a phone screen', async () => {
  const e = env();
  Object.assign(e.context, { innerWidth: 360, innerHeight: 640 });
  let picked = null;
  const p = e.PE.picker({ x: 300, y: 600, input: true, label: 'Chọn khối', placeholder: 'Tìm khối…', search: async (q) => [{ id: '', title: 'Cả trang' }, { id: 'b1', title: 'Mục: ' + q }], onPick: (it) => { picked = it; } });
  await e.tick(300);
  assert.equal(e.sent.length, 0, 'the app is not asked');
  const [input] = all(p.el, (n) => n.tagName === 'INPUT');
  assert.equal(input.placeholder, 'Tìm khối…');
  assert.ok(parseFloat(p.el.style.left) + 280 <= 360 && parseFloat(p.el.style.top) < 600, `${p.el.style.left} ${p.el.style.top}`);
  const active = () => all(p.el, (n) => n.id && n.id === input.attrs['aria-activedescendant'])[0]?.textContent;
  assert.equal(active(), 'Cả trang');
  p.key({ key: 'ArrowDown', preventDefault() {} });
  assert.equal(active(), 'Mục: ');
  p.key({ key: 'Enter', preventDefault() {} });
  assert.equal(picked.id, 'b1');
});

test('an embed on a slide stays hidden until the app says it is plain, and has a line for paper until it is loaded', async () => {
  const e = env(), host = new (e.root.constructor)('div');
  let done = false;
  e.PE.mount(host, { page: PAGE, member: true, slides: true }).then(() => { done = true; });
  const [frame] = all(host, (n) => n.tagName === 'IFRAME');
  assert.equal(e.sent[0].slides, true);
  assert.equal(host.dataset.paper, '');
  e.reply({ k: 'embed-frame', n: e.sent[0].n, ok: true, slides: true, title: 'Kế hoạch' });
  await e.tick(0);
  assert.equal(frame.hidden, false);
  assert.equal(host.dataset.paper, 'Trang nhúng: Kế hoạch');
  assert.equal(done, false);
  frame.fire('load');
  await e.tick(0);
  assert.equal(host.dataset.paper, undefined);
  assert.equal(done, true);

  const old = new (e.root.constructor)('div');
  e.PE.mount(old, { page: PAGE, member: true, slides: true });
  e.reply({ k: 'embed-frame', n: e.sent[1].n, ok: true });
  await e.tick(0);
  assert.equal(all(old, (n) => n.tagName === 'IFRAME').length, 0, 'an app that does not know slides shows no frame');
});
