import { test } from 'node:test';
import assert from 'node:assert/strict';
import { bootBoard, hello, moduleSrc, plain, VIEWER } from './testdata/whiteboard.mjs';

const SRC = moduleSrc('stencils');
const UML = ['uml.actor', 'uml.usecase', 'uml.component', 'uml.package', 'uml.note', 'uml.interface', 'uml.node'];
const ARCH = ['server', 'database', 'queue', 'cache', 'loadbalancer', 'firewall', 'user', 'mobile', 'browser', 'cloud',
  'storage', 'api', 'container', 'function', 'monitor', 'internet'].map((k) => 'arch.' + k);
const ALL = [...UML, ...ARCH];
const UNDER = ['uml.actor', 'uml.interface', ...ARCH];

const expose = (name) => `window.Whiteboard.register((api) => { window.${name} = api; });`;

function sig(n) {
  return [n.tagName, JSON.stringify(n.attrs), [...n.kids].map(sig).join()].join('|');
}

function labelOf(n) {
  return [...n.children].find((c) => c.cls?.has('wb-label'));
}

function shapes(env, kinds, extra = {}) {
  const els = {};
  kinds.forEach((kind, i) => { els['e' + i] = { type: 'shape', kind, x: i * 200, y: 0, w: 100, h: 100, ...extra }; });
  return els;
}

test('stencils: every UML and architecture kind draws its own outline, not the rounded fallback', () => {
  const env = bootBoard([SRC]);
  hello(env, { ...shapes(env, ALL), fb: { type: 'shape', kind: 'zzz', x: 0, y: 500, w: 100, h: 100 } });
  const fallback = sig(env.board.nodes.get('fb').children[0]);
  ALL.forEach((kind, i) => {
    const n = env.board.nodes.get('e' + i), svg = n.children[0];
    assert.ok(!n.cls.has('wb-unknown'), kind);
    assert.equal(svg.tagName, 'SVG', kind);
    assert.notEqual(sig(svg), fallback, kind);
    let filled = false;
    const visit = (c) => { if (c.style.fill) filled = true; [...c.kids].forEach(visit); };
    visit(svg);
    assert.ok(filled, kind + ' has a filled body');
  });
});

test('stencils: kind names follow the namespaced format', () => {
  for (const k of ALL) assert.match(k, /^[a-z0-9.-]{1,40}$/);
});

test('stencils: icon-like kinds put the label in a band under the icon, for viewers too', () => {
  for (const me of [undefined, VIEWER]) {
    const env = bootBoard([SRC]);
    hello(env, { ...shapes(env, UNDER, { text: 'Máy chủ' }), u: { type: 'shape', kind: 'uml.usecase', x: 0, y: 500, w: 100, h: 60, text: 'Đăng nhập' } }, me);
    UNDER.forEach((kind, i) => {
      const n = env.board.nodes.get('e' + i), label = labelOf(n);
      assert.ok(n.cls.has('wb-stn-under'), kind);
      assert.ok(parseFloat(label.style.height) > 0, kind);
      assert.equal(label.style.color, 'var(--wb-ink)', kind);
    });
    const u = env.board.nodes.get('u');
    assert.ok(!u.cls.has('wb-stn-under'));
    assert.ok(labelOf(u).cls.has('wb-inset'));
  }
});

test('stencils: the icon shrinks to leave room for the label and fills the box without one', () => {
  const env = bootBoard([SRC]);
  hello(env, {
    a: { type: 'shape', kind: 'arch.server', x: 0, y: 0, w: 80, h: 80, text: 'API' },
    b: { type: 'shape', kind: 'arch.server', x: 200, y: 0, w: 80, h: 80 },
  });
  const scaleOf = (id) => Number(/scale\(([\d.]+)\)/.exec(env.board.nodes.get(id).children[0].children[0].attrs.transform)[1]);
  assert.equal(scaleOf('b'), 80 / 24);
  assert.ok(scaleOf('a') < scaleOf('b'));
});

test('stencils: icon line work takes the element stroke colour, ink by default', () => {
  const env = bootBoard([SRC]);
  hello(env, {
    a: { type: 'shape', kind: 'arch.database', x: 0, y: 0, w: 80, h: 80, stroke: '#3a6ea5', color: 'blue' },
    b: { type: 'shape', kind: 'arch.database', x: 200, y: 0, w: 80, h: 80 },
  });
  const lines = (id) => {
    const out = [];
    const visit = (n) => { if (n.attrs?.fill === 'none' && n.attrs.stroke) out.push(n.attrs.stroke); [...n.kids].forEach(visit); };
    visit(env.board.nodes.get(id).children[0]);
    return out;
  };
  assert.ok(lines('a').length && lines('a').every((c) => c === '#3a6ea5'));
  assert.deepEqual(lines('b'), ['var(--wb-ink)', '#2b2622']);
  const body = (id) => [...env.board.nodes.get(id).children[0].children[0].children].find((c) => c.style.fill);
  assert.equal(body('a').style.fill, '#cfe1f3');
});

test('stencils: use case hit-tests as an ellipse; icons grab anywhere in their box', () => {
  const env = bootBoard([SRC, expose('api')]);
  hello(env, {
    u: { type: 'shape', kind: 'uml.usecase', x: 0, y: 0, w: 200, h: 100 },
    s: { type: 'shape', kind: 'arch.server', x: 300, y: 0, w: 80, h: 100, text: 'A' },
  });
  const api = env.window.api;
  assert.equal(api.hitTest(100, 50), 'u');
  assert.equal(api.hitTest(4, 4), null);
  assert.equal(api.hitTest(302, 98), 's');
});

test('stencils: lollipop hit test covers the circle and stem but not the empty corners', () => {
  const env = bootBoard([SRC, expose('api')]);
  hello(env, { i: { type: 'shape', kind: 'uml.interface', x: 0, y: 0, w: 120, h: 60 } });
  const api = env.window.api;
  assert.equal(api.hitTest(90, 30), 'i');
  assert.equal(api.hitTest(10, 30), 'i');
  assert.equal(api.hitTest(10, 4), null);
  hello(env, { j: { type: 'shape', kind: 'uml.interface', x: 0, y: 0, w: 120, h: 86, text: 'IRepo' } });
  assert.equal(api.hitTest(60, 80), 'j');
  assert.equal(api.hitTest(90, 30), 'j');
  assert.equal(api.hitTest(10, 4), null);
});

function checkCatalogue(cats) {
  assert.deepEqual(cats.map(([name]) => name), ['UML', 'Kiến trúc & mạng']);
  for (const [, items] of cats) {
    for (const it of items) {
      assert.ok(it.name && it.en, it.el.kind);
      assert.equal(it.el.type, 'shape');
      assert.ok(it.el.w > 0 && it.el.h > 0, it.el.kind);
      assert.ok(it.el.text, it.el.kind);
    }
  }
  assert.deepEqual(cats.flatMap(([, items]) => items.map((it) => it.el.kind)), ALL);
}

test('stencils: catalogue goes straight to a library that loaded first', () => {
  const lib = `window.Whiteboard.register((api) => { window.got = []; api.library = { add: (name, items) => window.got.push([name, items]) }; });`;
  const env = bootBoard([lib, SRC, expose('api')]);
  hello(env);
  checkCatalogue(plain(env.window.got));
  assert.equal(env.window.api.libraryQueue, undefined);
});

test('stencils: catalogue waits in api.libraryQueue for a library that loads later', () => {
  const lib = `window.Whiteboard.register((api) => {
    window.got = [];
    api.library = { add: (name, items) => window.got.push([name, items]) };
    for (const [name, items] of (api.libraryQueue || []).splice(0)) api.library.add(name, items);
  });`;
  const env = bootBoard([SRC, lib, expose('api')]);
  hello(env);
  checkCatalogue(plain(env.window.got));
  assert.equal(env.window.api.libraryQueue.length, 0);
});

test('stencils: catalogue items render with their default size and text', () => {
  const lib = `window.Whiteboard.register((api) => { window.got = []; api.library = { add: (name, items) => window.got.push([name, items]) }; });`;
  const env = bootBoard([lib, SRC]);
  hello(env);
  const items = env.window.got.flatMap(([, list]) => list), els = {};
  assert.equal(items.length, ALL.length);
  items.forEach((it, i) => { els['i' + i] = { ...it.el, x: 0, y: 0 }; });
  hello(env, els);
  items.forEach((it, i) => assert.ok(!env.board.nodes.get('i' + i).cls.has('wb-unknown'), it.el.kind));
});

test('stencils: detail inside a pale icon stays dark while parts outside it follow the board ink', () => {
  const env = bootBoard([SRC]);
  hello(env, { a: { type: 'shape', kind: 'arch.loadbalancer', x: 0, y: 0, w: 80, h: 90, color: 'green' },
    b: { type: 'shape', kind: 'arch.server', x: 200, y: 0, w: 80, h: 90, hollow: true } });
  const group = (id) => [...env.board.nodes.get(id).children[0].children].find((c) => c.tagName === 'G');
  const [clip, under, body, over] = group('a').children;
  assert.equal(under.attrs.stroke, 'var(--wb-ink)');
  assert.ok(body.style.fill);
  assert.equal(over.attrs.stroke, '#2b2622');
  assert.equal(over.attrs['clip-path'], `url(#${clip.attrs.id})`);
  assert.equal([...group('b').children].at(-1).attrs.stroke, 'var(--wb-ink)');
});
