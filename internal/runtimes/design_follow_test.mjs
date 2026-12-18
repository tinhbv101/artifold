import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { boot } from './testdata/fakedom.mjs';

const read = (f) => readFileSync(new URL('./files/' + f, import.meta.url), 'utf8');
const files = () => ['live@1.js', 'design-edit@1.js', 'design-comments@1.js', 'design-text@1.js', 'design@1.js'].map(read);
const EDITOR = { id: 1, name: 'An', color: '#3a6ea5', canEdit: true, client: 'c1' };
const READER = { id: 3, name: 'Chi', color: '#7051a6', canEdit: false, client: 'r3' };
const snap = [
  { coll: 'meta', id: 'design', data: { v: 1, order: ['s1', 'w'] } },
  { coll: 'artboards', id: 's1', data: { name: 'Một', kind: 'slide', x: 0, y: 0, w: 1920, h: 1080 } },
  { coll: 'artboards', id: 'w', data: { name: 'Web', kind: 'web', x: 0, y: 2000, w: 1440, h: 900 } },
];
const walk = (n, fn) => { fn(n); for (const c of n.kids || []) walk(c, fn); };
const avatar = (t, client) => { let a = null; walk(t.root, (n) => { if (n.cls?.has('dz-avatar') && n.dataset.client === client) a = n; }); return a; };
const lead = (view) => ({ client: 'c2', by: { id: 2, name: 'Bình', color: '#4f7f3a' }, selection: [], view });

function design(me = EDITOR) {
  const t = boot(files(), 'design');
  t.streams[0].emit('hello', { seq: 1, me, liveToken: 'tok', snapshot: snap });
  return t;
}
const presence = (t, p) => t.streams[0].emit('presence', p);
const D = (t) => t.window.__design;

test('design follow: clicking an avatar centres on the leader and opens the artboard they have open', async () => {
  const t = design();
  presence(t, lead({ x: 100, y: 50, z: 0.5 }));
  const a = avatar(t, 'c2');
  assert.ok(a, 'peer avatar carries its client');
  assert.equal(a.attrs['aria-label'], 'Theo dõi Bình');
  a.fire('click', {});
  assert.deepEqual([D(t).view.x, D(t).view.y, D(t).view.z], [350, 275, 0.5]);
  assert.equal(t.find('dz-follow-bar').hidden, false);
  presence(t, lead({ x: 0, y: 0, z: 1, artboard: 's1' }));
  assert.equal(D(t).mode?.k, 'focus');
  assert.equal(D(t).mode?.id, 's1');
  presence(t, lead({ x: 0, y: 0, z: 1 }));
  assert.equal(D(t).mode, null);
  await t.tick(1000);
  const sent = t.posts.filter((p) => p.url.endsWith('/presence')).map((p) => JSON.parse(p.init.body));
  assert.equal(sent.at(-1).view.follow, 'c2');
});

test('design follow: wheel or Escape stops following', () => {
  const t = design();
  presence(t, lead({ x: 0, y: 0, z: 1 }));
  avatar(t, 'c2').fire('click', {});
  t.find('dz-canvas').fire('wheel', { deltaX: 30, deltaY: 0, deltaMode: 0, preventDefault() {} });
  presence(t, lead({ x: 500, y: 500, z: 1 }));
  assert.equal(D(t).view.x, 400 - 30);
  assert.equal(t.find('dz-follow-bar').hidden, true);
  avatar(t, 'c2').fire('click', {});
  assert.equal(D(t).view.x, -100);
  t.emitDoc('keydown', { key: 'Escape', target: { closest: () => null }, preventDefault() {} });
  presence(t, lead({ x: 0, y: 0, z: 1 }));
  assert.equal(D(t).view.x, -100);
});

test('design follow: the leader sees "đang được theo dõi"; a viewer sends only its view', async () => {
  const t = design();
  presence(t, { client: 'c3', by: { id: 3, name: 'Chi' }, selection: [], view: { x: 0, y: 0, z: 1, follow: 'c1' } });
  assert.equal(t.find('dz-followed').hidden, false);
  assert.match(t.find('dz-followed').textContent, /đang được theo dõi/i);
  presence(t, { client: 'c3', gone: true });
  assert.equal(t.find('dz-followed').hidden, true);
  const r = design(READER);
  D(r).zoomAt(400, 300, 1.25);
  await r.tick(2000);
  const body = r.posts.filter((p) => p.url.endsWith('/presence')).map((p) => JSON.parse(p.init.body)).at(-1);
  assert.deepEqual(Object.keys(body).sort(), ['client', 'view']);
  assert.equal(typeof body.view.z, 'number');
});

test('design follow: leaving or switching the focus view by hand stops following', () => {
  const t = design();
  presence(t, lead({ x: 0, y: 0, z: 1, artboard: 's1' }));
  avatar(t, 'c2').fire('click', {});
  assert.equal(D(t).mode?.id, 's1');
  D(t).closeMode();
  presence(t, lead({ x: 0, y: 0, z: 1, artboard: 's1' }));
  assert.equal(D(t).mode, null);
  assert.equal(t.find('dz-follow-bar').hidden, true);
  avatar(t, 'c2').fire('click', {});
  D(t).openMode('focus', 'w');
  presence(t, lead({ x: 0, y: 0, z: 1, artboard: 's1' }));
  assert.equal(D(t).mode?.id, 'w');
});
