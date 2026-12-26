import { test } from 'node:test';
import assert from 'node:assert/strict';
import vm from 'node:vm';
import { readFileSync } from 'node:fs';

const read = (name) => readFileSync(new URL(`../web/static/${name}`, import.meta.url), 'utf8');
const ORIGIN = 'https://app.example.test', ID = '01234567-89ab-cdef-0123-456789abcdef', OTHER = '11234567-89ab-cdef-0123-456789abcdef';
const pathOf = (key) => { const u = new URL(typeof key === 'string' ? key : key.url, ORIGIN); return u.pathname + u.search; };

function storage({ room = Infinity } = {}) {
  const named = new Map();
  const make = () => {
    const held = new Map();
    const used = () => [...held].reduce((n, [k, r]) => n + (k.startsWith('/offline/a/') ? r.bytes : 0), 0);
    return {
      held,
      match: async (key, { ignoreSearch } = {}) => {
        const want = pathOf(key), hit = [...held].find(([k]) => (ignoreSearch ? k.split('?')[0] === want.split('?')[0] : k === want));
        return hit && hit[1].clone();
      },
      put: async (key, res) => {
        const bytes = (await res.clone().arrayBuffer()).byteLength;
        if (pathOf(key).startsWith('/offline/a/') && used() + bytes > room) throw Object.assign(new Error('full'), { name: 'QuotaExceededError' });
        held.set(pathOf(key), Object.assign(res, { bytes }));
      },
      delete: async (key) => held.delete(pathOf(key)),
      keys: async () => [...held.keys()].map((k) => ({ url: ORIGIN + k })),
      addAll: async (reqs) => reqs.forEach((r) => held.set(pathOf(r), Object.assign(new Response('asset'), { bytes: 5 }))),
    };
  };
  return {
    named,
    open: async (name) => { if (!named.has(name)) named.set(name, make()); return named.get(name); },
    has: async (name) => named.has(name),
    match: async (key, { cacheName, ...options }) => named.get(cacheName)?.match(key, options),
    delete: async (name) => named.delete(name),
    keys: async () => [...named.keys()],
  };
}

const request = (path, { method = 'GET', mode = 'navigate', range } = {}) =>
  ({ url: new URL(path, ORIGIN).href, method, mode, headers: new Headers(range ? { Range: range } : {}) });

function worker({ caches = storage(), user = 'an', net = async () => new Response('live') } = {}) {
  const on = {}, opened = [];
  class Req { constructor(url, init) { this.url = new URL(url, ORIGIN).href; Object.assign(this, init); } }
  const self = { location: { origin: ORIGIN, search: `?u=${user}` }, addEventListener: (type, fn) => { on[type] = fn; }, skipWaiting: async () => {},
    clients: { claim: async () => {}, openWindow: async (url) => opened.push(url) } };
  const box = vm.createContext({ self, caches, fetch: net, URL, URLSearchParams, Request: Req, Response, Promise, console, AbortSignal,
    setTimeout: (fn, ms) => setTimeout(fn, ms / 100) });
  vm.runInContext(`var VERSION = "v2";\n${read('sw.js')}`, box);
  const fire = async (type, event = {}) => {
    const late = [];
    let answer;
    on[type]({ waitUntil: (p) => late.push(p), respondWith: (p) => { answer = p; }, ...event });
    const res = await answer;
    await Promise.all(late);
    return res;
  };
  return { caches, opened, fire, route: (path, options) => box.route(request(path, options), ORIGIN), go: (path, options) => fire('fetch', { request: request(path, options) }) };
}

test('sw.js answers only page openings and its own files', () => {
  const { route } = worker();
  for (const [path, options, want] of [
    ['/', {}, 'page'], ['/?tab=team', {}, 'page'], [`/a/${ID}`, {}, 'page'], [`/a/${ID}#comments`, {}, 'page'],
    ['/static/app.css?v=v1', { mode: 'no-cors' }, 'asset'], ['/static/app.js?v=v2', { mode: 'no-cors' }, 'asset'],
    ['/logout', { method: 'POST' }, 'clear'],
    [`/a/${ID}?v=3`, {}, ''], [`/a/${ID}/export.pdf`, {}, ''], [`/a/${ID}/attachments/4/download`, {}, ''], [`/a/${ID}`, { mode: 'cors' }, ''],
    [`/a/${ID}/rename`, { method: 'POST' }, ''], ['/pages', { method: 'POST' }, ''], ['/', { method: 'POST' }, ''], [`/a/${ID}`, { method: 'HEAD' }, ''],
    [`/a/${ID}`, { range: 'bytes=0-9' }, ''], ['/static/app.js', { mode: 'no-cors', range: 'bytes=0-9' }, ''],
    ['/p/some-token', {}, ''], ['/s/handbook/', {}, ''], ['/digest/unsubscribe/some-token', {}, ''], ['/login', {}, ''], ['/auth/callback?code=x', {}, ''],
    ['/glossary', {}, ''], [`/a/${ID}/glossary`, { mode: 'cors' }, ''], ['/keys', {}, ''], ['/admin/status', {}, ''], ['/approvals', {}, ''], ['/activity', {}, ''], ['/api/v1/pages', { mode: 'cors' }, ''],
    ['/offline/pages', { mode: 'cors' }, ''], ['/static/logo.svg', { mode: 'no-cors' }, ''], ['/sw', { mode: 'same-origin' }, ''],
    [`https://content.example.test/a/${ID}`, {}, ''], ['https://content.example.test/', {}, ''],
  ]) assert.equal(route(path, options), want, `${options.method ?? 'GET'} ${path}`);
});

test('sw.js goes to the network first and uses a copy only when there is none', async () => {
  const caches = storage();
  const copies = await caches.open('artifold-copies-an');
  await copies.put(`/offline/a/${ID}`, new Response('the copy', { headers: { 'Content-Security-Policy': "default-src 'none'" } }));
  await copies.put('/offline', new Response('the list'));
  let net = async () => new Response('live');
  const w = worker({ caches, net: (r) => net(r) });
  assert.equal(await (await w.go(`/a/${ID}`)).text(), 'live');
  net = async () => new Response('broken', { status: 502 });
  assert.equal((await w.go(`/a/${ID}`)).status, 502);
  net = async () => { throw new TypeError('offline'); };
  const copy = await w.go(`/a/${ID}`);
  assert.equal(copy.headers.get('Content-Security-Policy'), "default-src 'none'");
  assert.equal(await copy.text(), 'the copy');
  assert.equal(await (await w.go(`/a/${OTHER}`)).text(), 'the list');
  assert.equal(await (await w.go('/')).text(), 'the list');
  assert.deepEqual([...copies.held.keys()], [`/offline/a/${ID}`, '/offline'], 'the worker stores no page');
});

test('sw.js drops a copy when the server says the page is gone, and all of them at sign-out', async () => {
  for (const status of [403, 404]) {
    const caches = storage(), copies = await caches.open('artifold-copies-an');
    await copies.put(`/offline/a/${ID}`, new Response('x'));
    await copies.put(`/offline/a/${OTHER}`, new Response('y'));
    const w = worker({ caches, net: async () => new Response('no', { status }) });
    assert.equal((await w.go(`/a/${ID}`)).status, status);
    assert.deepEqual([...copies.held.keys()], [`/offline/a/${OTHER}`]);
    assert.equal(await w.go('/logout', { method: 'POST' }), undefined, 'the browser sends it');
    assert.deepEqual(await caches.keys(), []);
  }
});

test('sw.js answers nothing when there is no network and nothing is kept', async () => {
  const w = worker({ net: async () => { throw new TypeError('offline'); } });
  assert.equal((await w.go('/')).type, 'error');
});

test('sw.js replaces the files of an older version and falls back to its own', async () => {
  const caches = storage();
  await caches.open('artifold-static-v1');
  await caches.open('artifold-copies-an');
  await caches.open('something-else');
  const asked = [];
  let down = false;
  const w = worker({ caches, net: async (r) => { asked.push(pathOf(r)); if (down) throw new TypeError('offline'); return new Response('fresh'); } });
  await w.fire('install');
  await w.fire('activate');
  assert.deepEqual((await caches.keys()).sort(), ['artifold-copies-an', 'artifold-static-v2', 'something-else']);
  assert.equal(await (await w.go('/static/app.css?v=v2', { mode: 'no-cors' })).text(), 'asset');
  assert.deepEqual(asked, []);
  assert.equal(await (await w.go('/static/app.css?v=v3', { mode: 'no-cors' })).text(), 'fresh');
  down = true;
  assert.equal(await (await w.go('/static/app.css?v=v1', { mode: 'no-cors' })).text(), 'asset');
});

test('sw.js installs when the browser refuses storage', async () => {
  const no = async () => { throw new Error('refused'); };
  const w = worker({ caches: { open: no, keys: no, delete: no, has: no, match: no } });
  await w.fire('install');
  await w.fire('activate');
  assert.equal(await (await w.go('/static/app.js?v=v2', { mode: 'no-cors' })).text(), 'live');
});

const never = () => new Promise(() => {});
const soon = (work) => Promise.race([work, new Promise((_, no) => setTimeout(no, 2000, new Error('still waiting')))]);
const stuck = { open: never, keys: never, delete: never, has: never, match: never };

test('sw.js answers every request and event when storage never answers', async () => {
  const w = worker({ caches: stuck, net: async () => new Response('live') });
  await soon(w.fire('install'));
  await soon(w.fire('activate'));
  assert.equal(await (await soon(w.go('/static/app.js?v=v2', { mode: 'no-cors' }))).text(), 'live');
  assert.equal(await (await soon(w.go('/'))).text(), 'live');
  assert.equal(await soon(w.go('/logout', { method: 'POST' })), undefined);
  const gone = worker({ caches: stuck, net: async () => new Response('no', { status: 404 }) });
  assert.equal((await soon(gone.go(`/a/${ID}`))).status, 404);
  const cut = worker({ caches: stuck, net: async () => { throw new TypeError('offline'); } });
  assert.equal((await soon(cut.go(`/a/${ID}`))).type, 'error');
  assert.equal((await soon(cut.go('/static/app.js', { mode: 'no-cors' }))).type, 'error');
});

test('sw.js: a slow delete does not hold the activation, a slow download is given up', async () => {
  const caches = storage();
  await caches.open('artifold-static-v1');
  caches.delete = never;
  await soon(worker({ caches }).fire('activate'));
  const slow = storage(), open = slow.open, asked = [];
  slow.open = async (name) => Object.assign(await open(name), { addAll: (reqs) => { asked.push(...reqs); return never(); } });
  await soon(worker({ caches: slow }).fire('install'));
  assert.equal(asked.length, 3);
  for (const r of asked) assert.ok(r.signal instanceof AbortSignal, r.url);
});

test('sw.js: a replaced worker does not bring its cache back', async () => {
  const caches = storage(), w = worker({ caches });
  assert.equal(await (await w.go('/static/app.js?v=v3', { mode: 'no-cors' })).text(), 'live');
  const gone = worker({ caches, net: async () => new Response('no', { status: 404 }) });
  await gone.go(`/a/${ID}`);
  assert.deepEqual(await caches.keys(), []);
});

test('sw.js answers offline only from the copies of its own person', async () => {
  const caches = storage(), an = await caches.open('artifold-copies-an');
  await an.put(`/offline/a/${ID}`, new Response('secret'));
  await an.put('/offline', new Response('the list'));
  const net = async () => { throw new TypeError('offline'); };
  for (const user of ['binh', '']) assert.equal((await worker({ caches, user, net }).go(`/a/${ID}`)).type, 'error');
  assert.equal(await (await worker({ caches, net }).go(`/a/${ID}`)).text(), 'secret');
});

test('sw.js opens only addresses of the app from a notification', async () => {
  const w = worker();
  for (const url of [`/a/${ID}#comments`, 'https://evil.example/', '//evil.example/x']) {
    await w.fire('notificationclick', { notification: { close() {}, data: { url } } });
  }
  assert.deepEqual(w.opened, [`${ORIGIN}/a/${ID}#comments`]);
});

function app({ data = { user: 'an' }, caches = storage(), store = {}, answers = {}, permission = 'granted', asks = 'granted' } = {}) {
  const on = {}, dom = {}, fetched = [], shown = [], timers = [], closed = [], registered = [], unregistered = [];
  const registration = { showNotification: async (title, options) => shown.push({ title, ...options }), getNotifications: async () => [{ close: () => closed.push(1) }],
    unregister: async () => unregistered.push(1) };
  const Notification = { permission, requestPermission: async () => (Notification.permission = asks) };
  const nodes = {};
  const node = (name) => (nodes[name] ??= { hidden: true, checked: false, textContent: '', on: {}, addEventListener(t, fn) { this.on[t] = fn; } });
  const localStorage = { getItem: (k) => store[k] ?? null, setItem: (k, v) => { store[k] = String(v); }, removeItem: (k) => { delete store[k]; } };
  const window = { addEventListener: (t, fn) => { on[t] = fn; }, caches, Notification };
  const box = vm.createContext({
    window, caches, localStorage, Notification, URL, Promise, Response, console,
    navigator: { serviceWorker: { register: async (...a) => { registered.push(a); return registration; }, getRegistrations: async () => [registration], getRegistration: async () => registration },
      locks: { request: async (name, options, fn) => (fn ?? options)({}) } },
    document: { currentScript: { dataset: data }, hidden: false, addEventListener: (t, fn) => { dom[t] = fn; },
      querySelectorAll: (s) => [node(s)], querySelector: (s) => (s === '[data-offline-list]' ? null : node(s)) },
    setInterval: (fn, ms) => timers.push([fn, ms]),
    fetch: async (url, init) => {
      fetched.push({ url, ...init });
      const a = answers[url.split('?')[0]];
      if (a === undefined) throw new TypeError('offline');
      return typeof a === 'function' ? a(url) : typeof a === 'number' ? new Response('', { status: a }) : a instanceof Response ? a.clone() : new Response(JSON.stringify(a));
    },
  });
  vm.runInContext(read('offline.js'), box);
  return { on, dom, fetched, shown, timers, closed, registered, unregistered, nodes, node, store, caches, answers, Notification, tools: window.TPOffline };
}

const page = (id, used, rev = 'r1') => ({ id, title: `Page ${used}`, rev, used });
const ids = Array.from({ length: 4 }, (_, i) => `${i}1234567-89ab-cdef-0123-456789abcdef`);
const serve = (pages, extra = {}) => ({ '/offline/pages': { user: 'an', pages }, '/offline': new Response('the list'),
  ...Object.fromEntries(pages.map((p) => [`/offline/a/${p.id}`, () => new Response('x'.repeat(100))])), ...extra });
const kept = (a) => [...(a.caches.named.get('artifold-copies-an')?.held.keys() ?? [])].filter((k) => k.startsWith('/offline/a/')).map((k) => k.slice(11));

test('offline.js keeps the listed pages, asks again only for changed ones and drops the rest', async () => {
  const a = app({ answers: serve([page(ids[0], 9), page(ids[1], 8), page(ids[2], 7)]) });
  await a.tools.sync();
  assert.deepEqual(kept(a), ids.slice(0, 3));
  for (const f of a.fetched) assert.deepEqual([f.headers['X-Requested-With'], f.redirect, f.cache], ['fetch', 'error', 'no-store'], f.url);
  a.fetched.length = 0;
  Object.assign(a.answers, serve([page(ids[0], 9), page(ids[1], 8, 'r2')]));
  await a.tools.sync();
  assert.deepEqual(a.fetched.map((f) => f.url), ['/offline/pages', '/offline', `/offline/a/${ids[1]}?tz=${encodeURIComponent(Intl.DateTimeFormat().resolvedOptions().timeZone)}`]);
  assert.deepEqual(kept(a), ids.slice(0, 2));
  a.answers[`/offline/a/${ids[1]}`] = 404;
  a.answers['/offline/pages'] = { user: 'an', pages: [page(ids[0], 9), page(ids[1], 8, 'r3')] };
  await a.tools.sync();
  assert.deepEqual(kept(a), [ids[0]]);
});

test('offline.js never keeps an error and keeps the older copy when the server fails', async () => {
  const a = app({ answers: serve([page(ids[0], 9), page(ids[1], 8)]) });
  await a.tools.sync();
  a.answers['/offline/pages'] = { user: 'an', pages: [page(ids[0], 9, 'r2'), page(ids[1], 8), page(ids[2], 7)] };
  a.answers[`/offline/a/${ids[0]}`] = 500;
  a.answers[`/offline/a/${ids[2]}`] = 500;
  await a.tools.sync();
  assert.deepEqual(kept(a), ids.slice(0, 2));
  a.answers['/offline/pages'] = 500;
  await a.tools.sync();
  assert.deepEqual(kept(a), ids.slice(0, 2));
});

test('offline.js stays under its limit and drops the least recently used first', async () => {
  const a = app({ answers: serve(ids.map((id, i) => page(id, 9 - i))) });
  await a.tools.sync(250);
  assert.deepEqual(kept(a), ids.slice(0, 2));
  a.fetched.length = 0;
  await a.tools.sync(250);
  assert.deepEqual(a.fetched.map((f) => f.url), ['/offline/pages', '/offline'], 'what does not fit is not fetched again');
});

test('offline.js makes room when the browser is full, and gives up quietly', async () => {
  const caches = storage({ room: 250 });
  const a = app({ caches, answers: serve([page(ids[1], 8), page(ids[2], 7)]) });
  await a.tools.sync();
  assert.deepEqual(kept(a), [ids[1], ids[2]]);
  Object.assign(a.answers, serve([page(ids[0], 9), page(ids[1], 8), page(ids[2], 7)]));
  await a.tools.sync();
  assert.deepEqual(kept(a).sort(), [ids[0], ids[1]]);
  const refused = app({ caches: { keys: async () => { throw new Error('refused'); }, open: async () => { throw new Error('refused'); } }, answers: serve([]) });
  await refused.on.load();
});

test('offline.js clears the copies when the session is over, another person is signed in or the setting is off', async () => {
  const full = async (more) => {
    const a = app({ answers: serve([page(ids[0], 9)]), ...more });
    await a.tools.sync();
    assert.deepEqual(kept(a), [ids[0]]);
    return a;
  };
  const ended = await full();
  ended.answers['/offline/pages'] = 401;
  await ended.tools.sync();
  assert.deepEqual(await ended.caches.keys(), []);
  assert.equal(ended.closed.length > 0, true);

  const midway = await full();
  midway.answers['/offline/pages'] = { user: 'an', pages: [page(ids[0], 9, 'r2')] };
  midway.answers[`/offline/a/${ids[0]}`] = 401;
  await midway.tools.sync();
  assert.deepEqual(await midway.caches.keys(), []);

  const swapped = await full();
  swapped.answers['/offline/pages'] = { user: 'binh', pages: [] };
  await swapped.tools.sync();
  assert.deepEqual(await swapped.caches.keys(), []);

  const binh = app({ data: { user: 'binh' }, caches: (await full()).caches, answers: { ...serve([]), '/offline/pages': { user: 'binh', pages: [] } } });
  await binh.tools.sync();
  assert.deepEqual(await binh.caches.keys(), ['artifold-copies-binh']);

  const off = await full();
  off.store.offline = 'off';
  await off.tools.sync();
  assert.deepEqual(await off.caches.keys(), []);
});

test('offline.js clears when the server no longer offers copies', async () => {
  for (const path of ['/offline/pages', '/activity/new']) {
    const a = app({ store: { notify: 'an' }, answers: serve([page(ids[0], 9)]) });
    await a.tools.sync();
    a.answers[path] = 404;
    await (path === '/activity/new' ? a.tools.poll() : a.tools.sync());
    assert.deepEqual(await a.caches.keys(), [], path);
  }
});

test('offline.js removes the copies of others at start, without the server and before asking it', async () => {
  const caches = storage(), seen = [];
  await caches.open('artifold-copies-binh');
  await caches.open('artifold-copies-an');
  const a = app({ caches, answers: { '/offline/pages': async () => { seen.push(await caches.keys()); return new Response('', { status: 500 }); } } });
  await a.on.load();
  assert.deepEqual(seen, [['artifold-copies-an']]);
  assert.equal(a.registered[0][0], '/sw?u=an');
});

test('offline.js starts the worker even when storage never answers', async () => {
  const a = app({ caches: stuck });
  a.on.load();
  await new Promise((ok) => setTimeout(ok, 20));
  assert.equal(a.registered.length, 1);
});

test('offline.js: a copy that arrives after sign-out goes nowhere', async () => {
  let release, asked;
  const waiting = new Promise((ok) => { asked = ok; });
  const a = app({ answers: serve([page(ids[0], 9)], { [`/offline/a/${ids[0]}`]: () => new Promise((ok) => { release = () => ok(new Response('late')); asked(); }) }) });
  const running = a.tools.sync();
  await waiting;
  await a.tools.clear();
  release();
  await running;
  assert.deepEqual(await a.caches.keys(), []);
});

test('offline.js on the sign-in page and for guests only clears', async () => {
  const caches = storage();
  await caches.open('artifold-copies-an');
  await caches.open('artifold-static-v1');
  const a = app({ data: { clear: '' }, caches });
  await a.on.load();
  assert.deepEqual(await caches.keys(), ['artifold-static-v1']);
  assert.deepEqual([a.fetched.length, a.registered.length], [0, 0]);
});

test('offline.js switched off by the server removes the worker and everything it kept', async () => {
  const caches = storage();
  for (const n of ['artifold-copies-an', 'artifold-static-v1', 'something-else']) await caches.open(n);
  const a = app({ data: { off: '' }, caches });
  await a.on.load();
  assert.deepEqual(await caches.keys(), ['something-else']);
  assert.deepEqual([a.unregistered.length, a.registered.length], [1, 0]);
});

test('offline.js: clearing by hand keeps old pages away until they are opened again', async () => {
  const a = app({ answers: serve([page(ids[0], 9), page(ids[1], 8)]) });
  a.dom.DOMContentLoaded();
  await a.tools.sync();
  await a.node('[data-offline-clear]').on.click();
  assert.deepEqual(kept(a), []);
  await a.tools.sync();
  assert.deepEqual(kept(a), []);
  a.answers['/offline/pages'] = { user: 'an', pages: [page(ids[1], 12), page(ids[0], 9)] };
  await a.tools.sync();
  assert.deepEqual(kept(a), [ids[1]]);
});

test('offline.js asks for notifications only when the button is pressed', async () => {
  const a = app({ permission: 'default', answers: { ...serve([]), '/activity/new': { user: 'an', last: 5, items: [] } } });
  a.dom.DOMContentLoaded();
  await a.on.load();
  assert.equal(a.Notification.permission, 'default');
  assert.equal(a.fetched.some((f) => f.url.startsWith('/activity/new')), false);
  await a.node('[data-notify]').on.click();
  assert.equal(a.Notification.permission, 'granted');
  assert.equal(a.store.notify, 'an');
  await a.node('[data-notify]').on.click();
  assert.equal(a.store.notify, undefined);
});

test('offline.js shows each new note once, for the person who asked, and stops at sign-out', async () => {
  const note = { id: 7, title: 'Plan', body: 'Binh mentioned you', url: `/a/${ID}#comments` };
  const a = app({ store: { notify: 'an' }, answers: { ...serve([]), '/activity/new': (url) => new Response(JSON.stringify({ user: 'an', last: 7, items: url.endsWith('after=5') ? [note] : [] })) } });
  a.store['notify-last'] = 'an 5';
  await a.tools.poll();
  await a.tools.poll();
  assert.equal(a.shown.length, 1);
  assert.deepEqual([a.shown[0].title, a.shown[0].body, a.shown[0].tag, a.shown[0].data.url], [note.title, note.body, 'note-7', note.url]);
  a.answers['/activity/new'] = { user: 'binh', last: 9, items: [note] };
  await a.tools.poll();
  assert.equal(a.shown.length, 1);
  a.answers['/activity/new'] = 401;
  await a.tools.poll();
  assert.deepEqual(await a.caches.keys(), []);
  const other = app({ data: { user: 'binh' }, store: { notify: 'an' } });
  await other.tools.poll();
  assert.equal(other.fetched.length, 0);
});

test('offline.js: the install hint can be dismissed for good', async () => {
  const offer = () => ({ preventDefault() { this.held = true; }, prompt: async () => {}, userChoice: Promise.resolve({ outcome: 'dismissed' }) });
  const a = app(), e = offer();
  a.dom.DOMContentLoaded();
  a.on.beforeinstallprompt(e);
  assert.equal(e.held, true);
  assert.equal(a.node('[data-install-hint]').hidden, false);
  a.node('[data-install-dismiss]').on.click();
  assert.equal(a.node('[data-install-hint]').hidden, true);
  const again = app({ store: a.store });
  again.dom.DOMContentLoaded();
  again.on.beforeinstallprompt(offer());
  assert.equal(again.node('[data-install-hint]').hidden, true);
  assert.equal(again.node('[data-install]').hidden, false);
});
