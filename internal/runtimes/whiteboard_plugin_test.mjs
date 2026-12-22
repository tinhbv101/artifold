import { test } from 'node:test';
import assert from 'node:assert/strict';
import { bootBoard, hello, drag, walk, moduleSrc, plain, EDITOR, VIEWER, CORE_PARTS, BOOT, coreSrc } from './testdata/whiteboard.mjs';
import { boot } from './testdata/fakedom.mjs';

const AREAS = ['shapes', 'lines', 'images', 'props', 'layout', 'nav', 'library', 'stencils', 'connectors', 'records', 'sequence', 'diagram-parse', 'mermaid', 'export', 'comments', 'follow', 'retro', 'links', 'present', 'keys'];
const SELF = 'http://localhost/t/tok/_rt/whiteboard@1.js';

function plugin(fn) {
  return `window.Whiteboard.register(${fn.toString()});`;
}

test('plugin: every module stub boots with the core', () => {
  const env = bootBoard(AREAS.map(moduleSrc));
  hello(env, { a: { type: 'shape', x: 0, y: 0 } });
  assert.ok(env.board.nodes.get('a'));
});

test('plugin: a registered tool gets a toolbar button and its gesture creates an undoable element', async () => {
  const env = bootBoard([plugin((api) => {
    window.api = api;
    api.addTool({
      id: 'dot', label: 'Chấm', glyph: '•', key: 'd',
      gesture(p0) {
        return {
          move(p) { api.tmp(api.drawEl({ type: 'shape', x: p.x, y: p.y })); },
          end(moved, p) {
            api.tmp();
            const before = api.state, { id, ops } = api.create({ type: 'shape', kind: 'ellipse', x: Math.round(p0.x), y: Math.round(p0.y), w: Math.round(p.x - p0.x), h: 10 });
            api.commit(before, ops);
            api.setTool('select');
            api.select([id]);
          },
          cancel() { api.tmp(); },
        };
      },
    });
  })]);
  hello(env);
  const api = env.window.api;
  let btn = null;
  walk(env.find('wb-tools'), (n) => { if (n.attrs?.['aria-label'] === 'Chấm') btn = n; });
  assert.ok(btn, 'button');
  btn.fire('click');
  assert.equal(env.board.tool, 'dot');
  assert.equal(btn.attrs['aria-pressed'], 'true');
  drag(env, [100, 100], [160, 100]);
  const els = plain(env.board.state.elements), [id] = Object.keys(els);
  const p0 = api.toBoard(100, 100);
  assert.deepEqual(els[id], { type: 'shape', kind: 'ellipse', x: Math.round(p0.x), y: Math.round(p0.y), w: Math.round(60 / api.view.z), h: 10 });
  assert.deepEqual(plain(api.selection), [id]);
  assert.equal(env.board.tool, 'select');
  await env.tick(200);
  assert.ok(env.posts.some((p) => p.url.endsWith('/ops') && p.init.body.includes(id)), 'sent');
  env.board.undo();
  assert.deepEqual(plain(env.board.state.elements || {}), {});
  env.emitDoc('keydown', { key: 'd', target: null, preventDefault() {} });
  assert.equal(env.board.tool, 'dot');
});

test('plugin: a tool registered under a core id replaces its gesture', () => {
  const env = bootBoard([plugin((api) => {
    window.calls = 0;
    api.addTool({ id: 'pen', label: 'Bút mới', glyph: '✎', gesture: () => ({ end() { window.calls++; } }) });
  })]);
  hello(env);
  env.board.setTool('pen');
  drag(env, [10, 10], [50, 50]);
  assert.equal(env.window.calls, 1);
  assert.deepEqual(plain(env.board.state.elements || {}), {});
});

test('plugin: a renderer draws, boxes and hit-tests a new type; decorators see every node', () => {
  const env = bootBoard([plugin((api) => {
    window.api = api;
    api.addRenderer('blob', {
      draw(n, el) { n.classList.add('wb-blob'); n.dataset.r = String(el.r); },
      box: (el) => ({ x: el.x - el.r, y: el.y - el.r, w: 2 * el.r, h: 2 * el.r }),
      hit: (el, x, y) => Math.hypot(x - el.x, y - el.y) <= el.r,
      line: true,
      color: 'stroke',
    });
    api.addDecorator((n, el) => { if (api.isObj(el) && el.op) n.style.opacity = String(el.op); });
  })]);
  hello(env, { b: { type: 'blob', x: 100, y: 100, r: 10, op: 0.5 }, s: { type: 'shape', x: 300, y: 0, w: 10, h: 10, op: 0.3 } });
  const api = env.window.api, nb = env.board.nodes.get('b');
  assert.ok(nb.cls.has('wb-blob'));
  assert.equal(nb.dataset.r, '10');
  assert.equal(nb.style.opacity, '0.5');
  assert.equal(env.board.nodes.get('s').style.opacity, '0.3');
  assert.deepEqual(plain(api.box('b')), { x: 90, y: 90, w: 20, h: 20 });
  assert.equal(api.hitTest(105, 105), 'b');
  assert.equal(api.hitTest(91, 91), null);
  assert.deepEqual(plain(env.wb.boxOf({ type: 'blob', x: 0, y: 0, r: 1 })), { x: -1, y: -1, w: 2, h: 2 });
});

test('plugin: a renderer registered after the first render redraws the board', () => {
  const env = bootBoard();
  hello(env, { b: { type: 'blob', x: 0, y: 0 } });
  assert.ok(env.board.nodes.get('b').cls.has('wb-unknown'));
  env.window.Whiteboard.register((api) => api.addRenderer('blob', { draw(n) { n.classList.add('wb-blob'); } }));
  assert.ok(env.board.nodes.get('b').cls.has('wb-blob'));
});

test('plugin: a shape kind draws through its geometry and its hit test', () => {
  const env = bootBoard([plugin((api) => {
    window.api = api;
    api.addShape('tri', {
      draw: (svg, w, h) => api.s('polygon', { points: `${w / 2},0 ${w},${h} 0,${h}` }, svg),
      hit: (x, y, w, h) => y >= h - (h * Math.min(x, w - x)) / (w / 2) * 1,
      inset: true,
    });
  })]);
  hello(env, { t: { type: 'shape', kind: 'tri', x: 0, y: 0, w: 100, h: 100, text: 'A' } });
  const n = env.board.nodes.get('t'), svg = n.children[0];
  assert.equal(svg.children[0].tagName, 'POLYGON');
  assert.ok(n.children[1].cls.has('wb-inset'));
  assert.equal(env.window.api.hitTest(50, 90), 't');
  assert.equal(env.window.api.hitTest(2, 5), null);
});

test('plugin: a panel shows for editors when its update returns true', () => {
  const src = plugin((api) => {
    const node = api.h('div', 'wb-test-panel');
    window.seen = [];
    api.addPanel(node, (ids, tool) => {
      window.seen.push([ids, tool]);
      return ids.length === 1 && api.elements[ids[0]]?.type === 'shape';
    });
  });
  const env = bootBoard([src]);
  hello(env, { a: { type: 'shape', x: 0, y: 0 }, t: { type: 'text', x: 0, y: 200, text: 'x' } });
  const panel = env.find('wb-test-panel');
  assert.equal(panel.hidden, true);
  env.board.select(['a']);
  assert.equal(panel.hidden, false);
  assert.equal(env.find('wb-panels').hidden, false);
  env.board.select(['t']);
  assert.equal(panel.hidden, true);
  assert.equal(env.find('wb-panels').hidden, true);
  assert.deepEqual(plain(env.window.seen.at(-1)), [['t'], 'select']);
  const ro = bootBoard([src]);
  hello(ro, { a: { type: 'shape', x: 0, y: 0 } }, VIEWER);
  ro.board.select(['a']);
  assert.equal(ro.find('wb-test-panel').hidden, true);
});

test('plugin: events, move hooks, handles, keys and presence extras', async () => {
  const env = bootBoard([plugin((api) => {
    window.api = api;
    window.log = [];
    api.on('select', (ids) => window.log.push('select:' + ids.join()));
    api.on('moveend', (e) => window.log.push('moveend:' + e.moved));
    api.on('editor', ({ id, ta }) => { ta.style.fontWeight = '700'; window.log.push('editor:' + id); });
    api.onMove(({ dx, dy, boxes }) => ({ dx: Math.round(dx / 50) * 50, dy: boxes.size ? 0 : dy }));
    api.addHandles((ids, add) => { if (ids.length === 1) add(0, 0, () => ({ end() { window.log.push('handle'); } }), 'wb-test-knob'); });
    api.addKey((e) => e.key === 'q' && (window.log.push('q'), true));
  })]);
  hello(env, { a: { type: 'shape', x: 0, y: 0, w: 100, h: 100 } });
  const api = env.window.api;
  api.setView({ x: 0, y: 0, z: 1 });
  drag(env, [50, 50], [90, 80]);
  assert.deepEqual(plain(env.board.state.elements.a), { type: 'shape', x: 50, y: 0, w: 100, h: 100 });
  assert.deepEqual(plain(env.window.log), ['select:a', 'moveend:true']);
  const knob = env.find('wb-test-knob');
  assert.ok(knob);
  drag(env, [0, 0], [0, 0], { target: { closest: (sel) => (sel.includes('.wb-handle') ? knob : null) } });
  assert.equal(env.window.log.at(-1), 'handle');
  env.board.startEdit('a');
  assert.equal(env.window.log.at(-1), 'editor:a');
  assert.equal(env.find('wb-editor').style.fontWeight, '700');
  env.board.finishEdit();
  let prevented = false;
  env.emitDoc('keydown', { key: 'q', target: null, preventDefault() { prevented = true; } });
  assert.equal(prevented, true);
  api.setPresence({ laser: [{ x: 1, y: 2 }] });
  await env.tick(500);
  const pres = env.posts.filter((p) => p.url.endsWith('/presence')).map((p) => JSON.parse(p.init.body));
  assert.deepEqual(pres.at(-1).laser, [{ x: 1, y: 2 }]);
  assert.equal(pres.at(-1).client, EDITOR.client);
});

test('loader: modules and their CSS load from the core\'s own URL; a missing file does not block the board', async () => {
  const env = bootBoard([], { currentScript: SELF });
  assert.deepEqual(env.script.next.map((t) => t.src), CORE_PARTS.map((p) => `http://localhost/t/tok/_rt/whiteboard-core-${p}@1.js`));
  assert.ok(env.script.next.every((t) => t.tagName === 'SCRIPT' && t.async === false));
  const tags = [...env.head.children];
  assert.deepEqual(tags.filter((t) => t.tagName === 'SCRIPT').map((t) => t.src), AREAS.map((a) => `http://localhost/t/tok/_rt/whiteboard-${a}@1.js`));
  assert.deepEqual(tags.filter((t) => t.tagName === 'LINK').map((t) => t.href), AREAS.map((a) => `http://localhost/t/tok/_rt/whiteboard-${a}@1.css`));
  assert.ok(tags.filter((t) => t.tagName === 'SCRIPT').every((t) => t.async === false));
  hello(env, { a: { type: 'shape', x: 0, y: 0 } });
  assert.equal(env.board.nodes.size, 0, 'held until modules settle');
  tags.forEach((t, i) => (i === 1 ? t.onerror() : t.onload()));
  assert.ok(env.board.nodes.get('a'));
});

test('loader: a module that never answers is waited for at most two seconds', async () => {
  const env = bootBoard([], { currentScript: SELF });
  hello(env, { a: { type: 'shape', x: 0, y: 0 } });
  await env.tick(1900);
  assert.equal(env.board.nodes.size, 0);
  await env.tick(200);
  assert.ok(env.board.nodes.get('a'));
});

test('loader: a final hello held for modules closes the stream at once and never reconnects', async () => {
  const env = bootBoard([], { currentScript: SELF });
  hello(env, { a: { type: 'shape', x: 0, y: 0 } }, VIEWER, { final: true });
  assert.equal(env.streams[0].closed, true);
  env.streams[0].onerror();
  env.head.kids.forEach((t) => t.onload());
  assert.ok(env.board.nodes.get('a'));
  await env.tick(120000);
  assert.equal(env.streams.length, 1);
});

test('loader: a register call made before the core parts have run is queued and gets the api', () => {
  const env = boot([BOOT, plugin((api) => { window.early = api; }), ...CORE_PARTS.map(coreSrc)], 'board');
  assert.equal(typeof env.window.early?.addTool, 'function');
});

test('loader: modules register before the held snapshot renders', () => {
  const env = bootBoard([], { currentScript: SELF });
  hello(env, { b: { type: 'blob', x: 0, y: 0 } });
  env.window.Whiteboard.register((api) => api.addRenderer('blob', { draw(n) { n.classList.add('wb-blob'); } }));
  env.head.kids.forEach((t) => t.onload());
  assert.ok(env.board.nodes.get('b').cls.has('wb-blob'));
});

test('render: a throwing renderer, shape or decorator never aborts the render', () => {
  const env = bootBoard([`window.Whiteboard.register((api) => {
    api.addRenderer('bad', { draw() { throw new Error('x'); } });
    api.addShape('boom', { draw() { throw new Error('y'); } });
    api.addDecorator((n, el) => { if (el && el.crash) throw new Error('z'); });
    api.addDecorator((n) => { n.dataset.seen = '1'; });
  });`]);
  hello(env, {
    a: { type: 'bad', x: 0, y: 0 },
    b: { type: 'shape', kind: 'boom', x: 0, y: 100 },
    c: { type: 'shape', x: 0, y: 200, crash: true },
    d: { type: 'shape', x: 0, y: 300 },
  });
  for (const id of ['a', 'b']) assert.ok(env.board.nodes.get(id).cls.has('wb-unknown'), id);
  assert.equal(env.board.nodes.get('c').dataset.seen, '1');
  assert.equal(env.board.nodes.get('d').dataset.seen, '1');
});

test('events: a module registered after the hello still gets it', () => {
  const env = bootBoard([]);
  hello(env, {}, VIEWER, { final: true });
  env.window.Whiteboard.register((api) => { api.on('hello', (h) => { env.window.got = h; }); });
  assert.equal(env.window.got?.final, true);
  assert.equal(env.window.got?.me.client, VIEWER.client);
});

test('view: a board that starts without a size fits once it gets one', () => {
  const env = bootBoard([]);
  const real = env.root.getBoundingClientRect;
  env.root.getBoundingClientRect = () => ({ left: 0, top: 0, right: 0, bottom: 0, width: 0, height: 0, x: 0, y: 0 });
  hello(env, { a: { type: 'shape', x: 0, y: 0, w: 200, h: 100 } });
  env.root.getBoundingClientRect = real;
  env.emit('resize', {});
  assert.equal(env.board.view.z, 1);
  assert.equal(env.board.view.x, 300);
});

test('plugin: a throwing render listener does not stop later listeners', () => {
  const env = bootBoard([
    plugin((api) => { api.on('render', () => { throw new Error('boom'); }); }),
    plugin((api) => { api.on('render', () => { window.seen = (window.seen || 0) + 1; }); }),
  ]);
  hello(env, { a: { type: 'shape', x: 0, y: 0 } });
  assert.ok(env.window.seen > 0);
});

test('plugin: a throwing handle hook is reported and the other hooks still place their handles', () => {
  const mod = `window.Whiteboard.register((api) => {
    api.addHandles(() => { throw new Error('bad'); });
    api.addHandles((ids, add) => { if (ids.length) add(0, 0, () => ({}), 'wb-good-knob'); });
  });`;
  const env = bootBoard([mod]);
  hello(env, { a: { type: 'shape', x: 0, y: 0, w: 50, h: 50 } });
  env.board.select(['a']);
  assert.ok(env.find('wb-good-knob'));
});
