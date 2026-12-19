import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { bootBoard, hello, walk, moduleSrc, plain, EDITOR, VIEWER, drag } from './testdata/whiteboard.mjs';

const EMBED = readFileSync(new URL('./files/page-embed@1.js', import.meta.url), 'utf8');
const PAGE = '0a1b2c3d-0000-4000-8000-00000000000a';
const OTHER = '0a1b2c3d-0000-4000-8000-00000000000b';
const HREF = 'https://app.example.test/a/' + PAGE;

function setup(opts = {}) {
  const env = bootBoard([EMBED, moduleSrc('links')], opts);
  const sent = [];
  const parent = { postMessage: (m) => sent.push(m) };
  env.window.parent = parent;
  const reply = (data) => env.emit('message', { source: parent, data });
  return { ...env, sent, reply };
}
function all(node, pred) {
  const out = [];
  walk(node, (n) => { if (pred(n)) out.push(n); });
  return out;
}
const nodeOf = (env, id) => env.board.nodes.get(id);
const results = [
  { id: PAGE, title: 'Kế hoạch', kind: 'doc', url: HREF },
  { id: OTHER, title: 'Số liệu', kind: 'sheet', url: 'https://app.example.test/a/' + OTHER },
];

test('links: an embed element loads the target in a read-only frame for members', async () => {
  const env = setup();
  hello(env, { e: { type: 'embed', x: 0, y: 0, w: 400, h: 300, page: PAGE } });
  await env.tick(10);
  const ask = env.sent.find((m) => m.k === 'embed-frame');
  assert.equal(ask?.page, PAGE);
  const [frame] = all(nodeOf(env, 'e'), (n) => n.tagName === 'IFRAME');
  assert.equal(frame?.getAttribute('name'), ask.name);
  assert.equal(frame.getAttribute('sandbox'), 'allow-scripts allow-popups');
  env.reply({ k: 'embed-frame', n: ask.n, ok: true });
  await env.tick(10);
  assert.equal(frame.hidden, false);
  assert.equal(frame.src, 'about:blank');
});

test('links: no access shows the placeholder; public viewers get only the title card', async () => {
  const env = setup();
  hello(env, { e: { type: 'embed', x: 0, y: 0, w: 400, h: 300, page: PAGE } });
  await env.tick(10);
  env.reply({ k: 'embed-frame', n: env.sent.find((m) => m.k === 'embed-frame').n, ok: false });
  await env.tick(10);
  assert.ok(all(nodeOf(env, 'e'), (n) => /Không có quyền xem/.test(n.textContent)).length);

  const pub = setup({ fetch: async () => ({ ok: true, status: 200, json: async () => ({ titles: { [PAGE]: 'Kế hoạch' } }) }) });
  hello(pub, { e: { type: 'embed', x: 0, y: 0, w: 400, h: 300, page: PAGE } }, VIEWER);
  await pub.tick(10);
  assert.equal(pub.sent.length, 0);
  assert.ok(all(nodeOf(pub, 'e'), (n) => n.textContent === 'Kế hoạch').length);
  assert.equal(all(nodeOf(pub, 'e'), (n) => n.tagName === 'IFRAME').length, 0);
});

test('links: an element with a page link shows an anchor; unsafe links show none', () => {
  const env = setup();
  hello(env, { a: { type: 'shape', x: 0, y: 0, link: HREF }, b: { type: 'shape', x: 300, y: 0, link: 'javascript:alert(1)' } });
  const [a] = all(nodeOf(env, 'a'), (n) => n.tagName === 'A');
  assert.equal(a?.href, HREF);
  assert.equal(a.target, '_blank');
  assert.match(a.rel, /noopener/);
  assert.ok(a.getAttribute('aria-label'));
  assert.equal(all(nodeOf(env, 'b'), (n) => n.tagName === 'A').length, 0);
});

test('links: "Liên kết trang" links the selected element to a picked page in one undo step', async () => {
  const env = setup();
  hello(env, { a: { type: 'shape', x: 0, y: 0 } });
  env.board.select(['a']);
  await env.tick(10);
  let btn = null;
  walk(env.root, (n) => { if (n.attrs?.['aria-label'] === 'Liên kết trang') btn = n; });
  assert.ok(btn, 'panel button');
  btn.fire('click');
  await env.tick(300);
  const ask = env.sent.find((m) => m.k === 'page-search');
  assert.ok(ask, 'searched');
  env.reply({ k: 'page-search', n: ask.n, pages: results });
  await env.tick(10);
  const PE = env.window.PageEmbed;
  assert.ok(PE.open, 'picker open');
  PE.open.key({ key: 'Enter', preventDefault() {} });
  assert.equal(env.board.state.elements.a.link, HREF);
  env.board.undo();
  assert.equal(env.board.state.elements.a.link, undefined);
});

test('links: the embed tool places an embed of the picked page', async () => {
  const env = setup();
  hello(env);
  env.board.setTool('embed');
  drag(env, [200, 200], [200, 200]);
  await env.tick(300);
  const ask = env.sent.find((m) => m.k === 'page-search');
  env.reply({ k: 'page-search', n: ask.n, pages: results });
  await env.tick(10);
  env.window.PageEmbed.open.key({ key: 'ArrowDown', preventDefault() {} });
  env.window.PageEmbed.open.key({ key: 'Enter', preventDefault() {} });
  const els = Object.values(plain(env.board.state.elements));
  assert.equal(els.length, 1);
  assert.equal(els[0].type, 'embed');
  assert.equal(els[0].page, OTHER);
  assert.ok(els[0].w >= 40 && els[0].h >= 40);
  assert.equal(env.board.tool, 'select');
});

test('links: a board loaded as an embed stays read-only for editors', () => {
  const env = setup({ hash: '#embed' });
  hello(env, { a: { type: 'shape', x: 0, y: 0 } });
  assert.equal(env.board.me.canEdit, false);
});
