import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';

const src = fs.readFileSync(new URL('../web/static/app.js', import.meta.url), 'utf8');

function open(dataset, { active = true } = {}) {
  const doc = {}, win = {}, comps = {}, posted = [], fetched = [], visited = [], store = new Map();
  const el = () => new Proxy(function () {}, { get: (_, k) => (k === Symbol.toPrimitive ? () => '' : k === 'forEach' ? () => {} : k === 'contains' ? () => false : el()), apply: () => el(), set: () => true });
  const frame = { tagName: 'IFRAME', hasAttribute: () => true, addEventListener() {}, getAttribute: () => 'http://c/t/V1/index.html', src: 'http://c/t/V1/index.html', contentWindow: { postMessage: (m) => posted.push(m) } };
  const document = { documentElement: { dataset: {}, classList: { toggle() {}, contains: () => false, add() {}, remove() {} }, style: { setProperty() {} } }, visibilityState: 'visible',
    addEventListener: (k, f) => (doc[k] ||= []).push(f), querySelector: () => null, querySelectorAll: () => [], getElementById: () => null, createElement: () => el(), body: el(), cookie: '' };
  const localStorage = { getItem: (k) => store.get(k) ?? null, setItem: (k, v) => store.set(k, v), removeItem: (k) => store.delete(k) };
  const ctx = { document, localStorage, matchMedia: () => ({ matches: false, addEventListener() {} }), location: { hash: '', origin: 'http://a', assign: (u) => visited.push(u) },
    fetch: async (u) => { fetched.push(u); return { ok: true, status: 200, json: async () => ({ url: 'http://c/t/NEW/index.html', shell: true, version: 7, people: [] }), blob: async () => ({}), headers: { get: () => '' } }; },
    Alpine: { data: (n, f) => { comps[n] = f; }, store() {} }, CustomEvent: class {}, URL, URLSearchParams, FormData, setTimeout, clearTimeout, setInterval() {}, clearInterval() {}, WeakMap, Date, console, navigator: { userActivation: { isActive: active } }, history: {} };
  ctx.window = { addEventListener: (k, f) => (win[k] ||= []).push(f), dispatchEvent() {}, location: ctx.location };
  ctx.globalThis = ctx;
  vm.runInNewContext(src, ctx);
  for (const f of doc['alpine:init'] || []) f();
  const c = comps.frame();
  c.$root = { addEventListener() {}, dataset: { endpoint: '/a/ID/frame-url', refreshMs: '1000', ...dataset }, classList: { toggle() {}, remove() {}, contains: () => false }, querySelector: () => null };
  c.$refs = { frame };
  c.init();
  const load = () => { for (const f of doc.load || []) f({ target: frame }); };
  load();
  const fire = (k, e) => { for (const f of doc[k] || []) f(e); };
  return { c, fire, posted, fetched, visited, store, load, tick: () => new Promise((r) => setTimeout(r, 20)),
    say: (data) => { for (const f of win.message || []) f({ source: frame.contentWindow, data }); } };
}

test('a form token is asked for the version the frame was loaded with, without the claim', async () => {
  const a = open({ form: '', frameVersion: '1' });
  a.say({ k: 'form-token', n: 1 });
  await a.tick();
  assert.deepEqual(a.fetched, ['/a/ID/frame-url?v=1']);
  assert.equal(a.posted.at(-1).k, 'form-token');
  await a.c.reload();
  assert.equal(a.fetched.at(-1), '/a/ID/frame-url?own=1');
  a.load();
  a.say({ k: 'form-token', n: 2 });
  await a.tick();
  assert.equal(a.fetched.at(-1), '/a/ID/frame-url?v=7');
});

test('an old version and a public page ask for their form token too', async () => {
  const old = open({ form: '', endpoint: '/a/ID/frame-url?v=3', frameVersion: '3' });
  old.say({ k: 'form-token', n: 1 });
  const pub = open({ form: '', endpoint: '/p/TOK/frame-url' });
  pub.say({ k: 'form-token', n: 1 });
  await pub.tick();
  assert.deepEqual([...old.fetched, ...pub.fetched], ['/a/ID/frame-url?v=3', '/p/TOK/frame-url']);
});

const PAGE = '0a1b2c3d-0000-4000-8000-00000000000a';

test('a frame opens another page only after a click', () => {
  const quiet = open({ live: '', people: '/a/ID/people' }, { active: false });
  quiet.say({ k: 'open-page', id: PAGE });
  assert.deepEqual(quiet.visited, []);
  const clicked = open({ live: '', people: '/a/ID/people' });
  clicked.say({ k: 'open-page', id: PAGE });
  assert.deepEqual(clicked.visited, ['/a/' + PAGE]);
});

test('a frame that navigated itself away gets no page change and no export', async () => {
  const a = open({ live: '', people: '/a/ID/people', exportPng: '/a/ID/export.png' });
  await a.tick();
  a.load();
  const before = a.fetched.length;
  a.say({ k: 'open-page', id: PAGE });
  a.say({ k: 'export-png', artboard: 'a1' });
  await a.tick();
  assert.deepEqual(a.visited, []);
  assert.equal(a.fetched.length, before);
});

test('an export needs a click', async () => {
  const a = open({ exportPng: '/a/ID/export.png' }, { active: false });
  a.say({ k: 'export-png', artboard: 'a1' });
  await a.tick();
  assert.deepEqual(a.fetched, []);
});

test('a frame keeps one set of database views, not storage under any number it names', () => {
  const a = open({ live: '', people: '/a/ID/people' });
  for (let who = 5; who < 50; who++) a.say({ k: 'db-views', n: who, who, set: '{}' });
  assert.deepEqual([...a.store.keys()].filter((k) => k.startsWith('db-views:')), ['db-views:/a/ID/frame-url:5']);
});

test('forms and dashboards, which have no people list, still open pages and search them', async () => {
  const a = open({ live: '', pageSearch: '' });
  a.say({ k: 'open-page', id: PAGE });
  a.say({ k: 'page-search', n: 4, q: 'so' });
  await a.tick();
  assert.deepEqual(a.visited, ['/a/' + PAGE]);
  assert.deepEqual([a.posted.at(-1).k, a.posted.at(-1).n], ['page-search', 4]);
  assert.ok(!a.posted.some((m) => m.k === 'people'));
});

test('a refresh of the page list asks for the part, search and number of cards on screen', () => {
  const a = open({});
  const rows = (url, cards) => ({ id: 'rows', querySelector: (s) => (s === '[data-list-url]' && url
    ? { dataset: { listUrl: url }, querySelectorAll: (q) => (q === '.card-item' ? Array(cards) : []) } : null) });
  const ask = (target) => {
    const detail = { path: '/?tab=mine', parameters: {} };
    a.fire('htmx:configRequest', { target, detail });
    return detail;
  };
  assert.deepEqual(ask(rows('/?after=1.5.x&q=quy', 120)), { path: '/?after=1.5.x&q=quy', parameters: { shown: 120 } });
  assert.deepEqual(ask(rows('', 0)), { path: '/?tab=mine', parameters: {} });
  assert.deepEqual(ask({ ...rows('/?q=quy', 60), id: 'search' }), { path: '/?tab=mine', parameters: {} });
});
