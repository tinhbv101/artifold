import { test } from 'node:test';
import assert from 'node:assert/strict';
import vm from 'node:vm';
import { readFileSync } from 'node:fs';

const SRC = readFileSync(new URL('../web/static/semantic.js', import.meta.url), 'utf8');

function load() {
  const window = {};
  vm.runInContext(SRC, vm.createContext({ window, TextDecoder, JSON, Error, Promise }));
  return window.TPSemantic;
}

function fakeFetch(status, chunks) {
  const calls = [];
  const enc = new TextEncoder();
  const fn = async (url, init) => {
    calls.push({ url, init });
    let i = 0;
    return {
      ok: status === 200,
      text: async () => chunks.join(''),
      json: async () => JSON.parse(chunks.join('')),
      body: { getReader: () => ({ read: async () => (i < chunks.length ? { value: enc.encode(chunks[i++]), done: false } : { done: true }) }) },
    };
  };
  return { fn, calls };
}

const make = {
  text: (s) => ({ text: s }),
  link: (href, label) => ({ href, label }),
};

test('semantic.js: ask streams sources first, then text, with csrf and the fetch marker', async () => {
  const S = load();
  const f = fakeFetch(200, ['{"sources":[{"n":1,"page":"p1","title":"Mèo","url":"/a/p1"}]}\n{"t":"Mèo tên "}\n{"t":"Mướp', ' [1]."}\n', '{"done":true}\n']);
  const seen = [];
  let srcs = null;
  const text = await S.ask('Mèo tên gì?', { onSources: (s) => { srcs = s; }, onText: (t) => seen.push(t) }, { fetch: f.fn, token: 'tok' });
  assert.equal(text, 'Mèo tên Mướp [1].');
  assert.equal(srcs[0].url, '/a/p1');
  assert.equal(f.calls[0].url, '/semantic/ask');
  assert.equal(f.calls[0].init.method, 'POST');
  assert.equal(f.calls[0].init.headers['X-CSRF-Token'], 'tok');
  assert.equal(f.calls[0].init.headers['X-Requested-With'], 'fetch');
  assert.deepEqual(JSON.parse(f.calls[0].init.body), { q: 'Mèo tên gì?' });
  assert.deepEqual(seen, ['Mèo tên ', 'Mèo tên Mướp [1].']);
});

test('semantic.js: ask surfaces server and stream errors', async () => {
  const S = load();
  await assert.rejects(S.ask('x', {}, { fetch: fakeFetch(409, ['Bạn chưa bật Tìm theo ý nghĩa.']).fn }), /chưa bật/);
  await assert.rejects(S.ask('x', {}, { fetch: fakeFetch(200, ['{"sources":[]}\n{"error":"Hết hạn mức"}\n']).fn }), /Hết hạn mức/);
  await assert.rejects(S.ask('x', {}, { fetch: fakeFetch(200, ['{"sources":[]}\n{"t":"a"}\n']).fn }), /bị ngắt/);
});

test('semantic.js: search posts the query and returns pages', async () => {
  const S = load();
  const f = fakeFetch(200, ['{"pages":[{"title":"Mèo","url":"/a/p1","snippet":"Con mèo"}]}']);
  const pages = await S.search('mèo', { fetch: f.fn, token: 't' });
  assert.equal(pages[0].url, '/a/p1');
  assert.equal(f.calls[0].url, '/semantic/search');
  assert.equal(f.calls[0].init.headers['X-Requested-With'], 'fetch');
});

test('semantic.js: citations link only to listed app pages, everything else stays text', () => {
  const S = load();
  const srcs = [{ n: 1, url: '/a/p1', title: 'Mèo' }, { n: 2, url: 'javascript:alert(1)', title: 'x' }, { n: 3, url: '//evil.example.test/a/x', title: 'y' }];
  const nodes = S.answerNodes('Mèo [1] <img src=x onerror=alert(1)> [2][3][9] [1', srcs, make);
  const links = nodes.filter((n) => n.href);
  assert.deepEqual(JSON.parse(JSON.stringify(links)), [{ href: '/a/p1', label: '[1]' }]);
  assert.equal(nodes.map((n) => n.text ?? n.label).join(''), 'Mèo [1] <img src=x onerror=alert(1)> [2][3][9] [1');
  assert.equal(S.safeURL('/a/abc_DEF-1'), true);
  assert.equal(S.safeURL('/a/../admin'), false);
  assert.equal(S.safeURL('https://x.example.test/a/p'), false);
  assert.equal(S.safeURL('/a/p1#block=b:7'), true);
  assert.equal(S.safeURL('/a/p1#block=<x>'), false);
  assert.equal(S.safeURL('/a/p1#thread=x'), false);
});
