import { test } from 'node:test';
import assert from 'node:assert/strict';
import vm from 'node:vm';
import { readFileSync } from 'node:fs';

const SRC = readFileSync(new URL('../web/static/embeds.js', import.meta.url), 'utf8');
const PAGE = '0a1b2c3d-0000-4000-8000-00000000000a';
const TOKEN_URL = 'https://content.example.test/t/SECRET/index.html';

function shell({ trusted = true, url = TOKEN_URL, children = ['pe-0123456789abcdef'] } = {}) {
  const window = {};
  vm.runInContext(SRC, vm.createContext({ window, JSON, Promise, encodeURIComponent }));
  const posted = [], fetched = [], navigated = [];
  const frames = {};
  for (const name of children) frames[name] = { location: { replace: (u) => navigated.push({ name, u }) } };
  const contentWindow = { frames, postMessage: (m) => posted.push(JSON.parse(JSON.stringify(m))) };
  const frame = { contentWindow };
  const b = window.TPEmbeds.bridge(frame, {
    trusted: () => trusted,
    fetchURL: async (path) => { fetched.push(path); if (url === null) throw new Error('403'); return { url, title: 'Đích' }; },
  });
  const send = async (data, source = contentWindow) => { b.onMessage({ source, data }); await new Promise((r) => setTimeout(r, 0)); };
  return { send, posted, fetched, navigated };
}

test('embeds.js: the shell loads the named child frame itself; the page script never receives the URL', async () => {
  const s = shell();
  await s.send({ k: 'embed-frame', n: 1, page: PAGE, name: 'pe-0123456789abcdef', chart: 'c1:x2' });
  assert.deepEqual(s.fetched, ['/a/' + PAGE + '/frame-url?embed=1']);
  assert.deepEqual(s.navigated, [{ name: 'pe-0123456789abcdef', u: TOKEN_URL + '#embed&chart=c1%3Ax2' }]);
  assert.deepEqual(s.posted, [{ k: 'embed-frame', n: 1, ok: true }]);
  assert.doesNotMatch(JSON.stringify(s.posted), /SECRET|\/t\/|https?:/);
});

test('embeds.js: no access answers ok:false and navigates nothing', async () => {
  const s = shell({ url: null });
  await s.send({ k: 'embed-frame', n: 2, page: PAGE, name: 'pe-0123456789abcdef' });
  assert.deepEqual(s.navigated, []);
  assert.deepEqual(s.posted, [{ k: 'embed-frame', n: 2, ok: false }]);
});

test('embeds.js: untrusted frames, other windows and malformed requests get nothing', async () => {
  const u = shell({ trusted: false });
  await u.send({ k: 'embed-frame', n: 1, page: PAGE, name: 'pe-0123456789abcdef' });
  assert.equal(u.fetched.length + u.posted.length + u.navigated.length, 0);
  const s = shell();
  await s.send({ k: 'embed-frame', n: 1, page: PAGE, name: 'pe-0123456789abcdef' }, {});
  assert.equal(s.fetched.length + s.posted.length, 0, 'another window');
  for (const bad of [
    { page: '../x', name: 'pe-0123456789abcdef' },
    { page: PAGE, name: 'evil' },
    { page: PAGE, name: 'pe-0123456789abcdef', chart: 'a b' },
  ]) await s.send({ k: 'embed-frame', n: 3, ...bad });
  assert.equal(s.fetched.length, 0);
  assert.equal(s.navigated.length, 0);
  assert.ok(s.posted.every((m) => m.ok === false));
  await s.send({ k: 'embed-url', n: 4, page: PAGE });
  assert.equal(s.fetched.length, 0, 'the old URL request is gone');
});

test('embeds.js: a missing child frame answers ok:false', async () => {
  const s = shell({ children: [] });
  await s.send({ k: 'embed-frame', n: 5, page: PAGE, name: 'pe-0123456789abcdef' });
  assert.deepEqual(s.navigated, []);
  assert.deepEqual(s.posted, [{ k: 'embed-frame', n: 5, ok: false }]);
});

test('embeds.js: an embed on a slide starts plain, and only there the frame learns the title', async () => {
  const s = shell();
  await s.send({ k: 'embed-frame', n: 6, page: PAGE, name: 'pe-0123456789abcdef', chart: 'c1', slides: true });
  assert.deepEqual(s.navigated, [{ name: 'pe-0123456789abcdef', u: TOKEN_URL + '#embed&chart=c1&slides' }]);
  assert.deepEqual(s.posted, [{ k: 'embed-frame', n: 6, ok: true, slides: true, title: 'Đích' }]);
  const none = shell({ url: null });
  await none.send({ k: 'embed-frame', n: 7, page: PAGE, name: 'pe-0123456789abcdef', slides: true });
  assert.deepEqual(none.posted, [{ k: 'embed-frame', n: 7, ok: false }]);
});
