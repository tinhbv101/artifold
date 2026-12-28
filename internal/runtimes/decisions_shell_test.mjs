import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const src = readFileSync(new URL('./app_frame_test.mjs', import.meta.url), 'utf8');
const harness = src.slice(0, src.indexOf("\ntest('")).replaceAll('import.meta.url', JSON.stringify(import.meta.url));
const { open } = await import('data:text/javascript,' + encodeURIComponent(harness + '\nexport { open };'));

const PAGE = '0a1b2c3d-0000-4000-8000-00000000000a', FIND = '/decisions/find?except=ID';
const said = (a) => JSON.parse(JSON.stringify(a.posted.filter((m) => m.k === 'decision-find')));
const answering = (a, r) => { a.context.fetch = async (u) => { a.fetched.push(u); if (!r) throw new Error('offline'); return { status: r.ok ? 200 : 404, ...r }; }; };
const ITEMS = { ok: true, json: async () => ({ items: [{ block_id: 'x' }], more: false }) };

test('an editor searches decisions through the app, a reader only follows a link', async () => {
  const a = open({ live: '', decisions: FIND, pageSearch: '' });
  answering(a, ITEMS);
  a.say({ k: 'decision-find', n: 1000000001, q: 'đổi & máy' });
  await a.tick();
  assert.equal(a.fetched.at(-1), FIND + '&q=' + encodeURIComponent('đổi & máy'));
  assert.deepEqual(said(a), [{ k: 'decision-find', n: 1000000001, items: [{ block_id: 'x' }] }]);
  const b = open({ live: '', decisions: FIND });
  answering(b, ITEMS);
  b.say({ k: 'decision-find', n: 1, q: 'x' });
  await b.tick();
  assert.deepEqual([b.fetched, said(b)], [[], [{ k: 'decision-find', n: 1, items: [] }]]);
  answering(b, { ok: true, json: async () => ({ items: [{ page_id: 'ID', block_id: 'y' }, { page_id: PAGE, block_id: 'b:1' }] }) });
  b.say({ k: 'decision-find', n: 2, links: [{ page: PAGE, block: 'b:1' }, { page: 'ID', block: 'y' }] });
  await b.tick();
  assert.deepEqual(b.fetched, ['/decisions/find?link=' + PAGE + '%23b%3A1&link=ID%23y']);
  assert.deepEqual(said(b)[1].items, [{ page_id: 'ID', block_id: 'y', here: true }, { page_id: PAGE, block_id: 'b:1', here: false }]);
  b.say({ k: 'decision-find', n: 3, links: [{ page: 1 }, null, 'x'] });
  b.say({ k: 'decision-find', n: 4, links: Array.from({ length: 80 }, (_, i) => ({ page: PAGE, block: 'b' + i })) });
  await b.tick();
  assert.deepEqual([b.fetched.length, b.fetched.at(-1).split('link=').length - 1], [2, 50]);
});

test('no access, a failure and a page without decisions give nothing', async () => {
  for (const r of [{ ok: false, json: async () => ({}) }, null]) {
    const a = open({ live: '', decisions: FIND, pageSearch: '' });
    answering(a, r);
    a.say({ k: 'decision-find', n: 1, q: 'x' });
    await a.tick();
    assert.deepEqual(said(a), [{ k: 'decision-find', n: 1, items: [] }]);
  }
  const none = open({ live: '', pageSearch: '' });
  answering(none, ITEMS);
  none.say({ k: 'decision-find', n: 1, q: 'x' });
  await none.tick();
  assert.deepEqual([none.fetched, said(none)], [[], []]);
});

test('a frame that navigated itself away is not answered', async () => {
  const a = open({ live: '', decisions: FIND, pageSearch: '' });
  answering(a, ITEMS);
  a.load();
  a.say({ k: 'decision-find', n: 1, q: 'x' });
  await a.tick();
  assert.deepEqual([a.fetched, said(a)], [[], []]);
});
