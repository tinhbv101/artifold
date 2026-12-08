import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';

const SRC = readFileSync(new URL('./files/dash@1.js', import.meta.url), 'utf8');
const CSV = '﻿a,b\r\n1,"x, ""y"""\r\n2,"l1\nl2"\n';

function load(sources, fetchImpl = async () => { throw new Error('no fetch'); }) {
  const window = { DASH_SOURCES: sources };
  const ctx = {
    window,
    document: {
      readyState: 'complete',
      querySelectorAll: () => [],
      getElementById: () => null,
      body: {},
      baseURI: 'https://c.test/t/tok/index.html',
    },
    location: { pathname: '/t/tok/index.html' },
    ResizeObserver: class { observe() {} },
    fetch: fetchImpl,
    console, setTimeout, clearTimeout, URL,
  };
  vm.createContext(ctx);
  vm.runInContext(SRC, ctx);
  return window.dash;
}

// Objects from the vm realm have a different prototype; compare as plain JSON.
const plain = (v) => JSON.parse(JSON.stringify(v));

test('parseCSV handles BOM, CRLF, quotes and embedded newlines', () => {
  const dash = load({});
  assert.deepEqual(plain(dash._parseCSV(CSV)), [{ a: '1', b: 'x, "y"' }, { a: '2', b: 'l1\nl2' }]);
});

test('toMcp reshapes dates and relations, drops nulls', () => {
  const dash = load({});
  const o = dash._toMcp({
    id: 'p', url: 'https://www.notion.so/T-abc',
    props: {
      D: { start: '2026-12-01', end: '2026-12-03' },
      R: ['12345678-1234-1234-1234-123456789abc'],
      N: null,
      S: '2026-12-05T08:00',
    },
  });
  assert.equal(o['date:D:start'], '2026-12-01');
  assert.equal(o['date:D:end'], '2026-12-03');
  assert.deepEqual(plain(o.R), ['https://www.notion.so/12345678123412341234123456789abc']);
  assert.ok(!('N' in o));
  assert.equal(o['date:S:start'], '2026-12-05T08:00');
});

async function settle(dash, id) {
  for (let i = 0; i < 50 && dash.data(id).status === 'loading'; i++) await new Promise((r) => setImmediate(r));
  return dash.data(id);
}

test('csv source is fetched relative to the page and parsed', async () => {
  let url;
  const dash = load({ t: { csv: 't.csv' } }, async (u) => {
    url = String(u);
    return { ok: true, status: 200, text: async () => CSV };
  });
  const d = await settle(dash, 't');
  assert.equal(url, 'https://c.test/t/tok/t.csv');
  assert.equal(d.status, 'ok');
  assert.equal(d.data.length, 2);
  assert.deepEqual(plain(d.columns), ['a', 'b']);
});

test('csv source fetch failure gives a Vietnamese error', async () => {
  const dash = load({ t: { csv: 't.csv' } }, async () => ({ ok: false, status: 404, text: async () => '' }));
  const d = await settle(dash, 't');
  assert.equal(d.status, 'error');
  assert.match(d.message, /Không đọc được/);
});

test('parseCSV keeps a stray quote inside an unquoted field', () => {
  const dash = load({});
  assert.deepEqual(plain(dash._parseCSV('a,b\n5" màn hình,x\n')), [{ a: '5" màn hình', b: 'x' }]);
});

test('csv network failure gives a Vietnamese error', async () => {
  const dash = load({ t: { csv: 't.csv' } }, async () => { throw new TypeError('Failed to fetch'); });
  const d = await settle(dash, 't');
  assert.equal(d.status, 'error');
  assert.equal(d.message, 'Không đọc được tệp t.csv: Failed to fetch');
});

test('notion network failure gives a Vietnamese error', async () => {
  const dash = load({ n: { notion: true } }, async () => { throw new TypeError('Failed to fetch'); });
  const d = await settle(dash, 'n');
  assert.equal(d.status, 'error');
  assert.equal(d.message, 'Không đọc được dữ liệu: Failed to fetch');
});

test('notion 403 keeps its own message unprefixed', async () => {
  const dash = load({ n: { notion: true } }, async () => ({ ok: false, status: 403 }));
  const d = await settle(dash, 'n');
  assert.equal(d.message, 'Dữ liệu sống chỉ mở được khi đăng nhập.');
});
