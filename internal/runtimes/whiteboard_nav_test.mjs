import { test } from 'node:test';
import assert from 'node:assert/strict';
import { bootBoard, hello, walk, moduleSrc, plain, VIEWER } from './testdata/whiteboard.mjs';

const GRAB = 'window.Whiteboard.register((api) => { window.api = api; });';
const NARROW = 'matchMedia = (q) => ({ matches: /max-width/.test(q), addEventListener() {} });';

function board(elements = {}, me, pre = []) {
  const env = bootBoard([...pre, moduleSrc('nav'), GRAB]);
  hello(env, elements, me);
  env.window.api.setView({ x: 0, y: 0, z: 1 });
  return env;
}

const all = (node, cls) => { const out = []; walk(node, (n) => { if (n.cls?.has(cls) || n.attrs?.class === cls) out.push(n); }); return out; };
const button = (env, label) => { let b = null; walk(env.root, (n) => { if (n.attrs?.['aria-label'] === label) b = n; }); return b; };
const key = (env, k, extra = {}) => env.emitDoc('keydown', { key: k, target: null, preventDefault() {}, ...extra });
const ptr = (x, y, extra = {}) => ({ pointerId: 1, pointerType: 'mouse', isPrimary: true, button: 0, clientX: x, clientY: y, preventDefault() {}, ...extra });
const presencePosts = (env) => env.posts.filter((p) => p.url.endsWith('/presence')).map((p) => JSON.parse(p.init.body));
const near = (a, b) => assert.ok(Math.abs(a - b) < 1e-6, `${a} != ${b}`);

const ELS = {
  a: { type: 'shape', kind: 'rect', x: 0, y: 0, w: 100, h: 50 },
  b: { type: 'shape', kind: 'rect', x: 400, y: 300, w: 100, h: 100 },
};

test('nav: minimap boxes rebuild once per frame and not while the minimap is hidden', async () => {
  const env = board(ELS);
  await env.tick(50);
  const mini = env.find('wb-minimap'), count = () => all(mini, 'wb-mini-el').length;
  let seq = 1;
  const add = (id, x) => env.streams.at(-1).emit('batch', { seq: ++seq, ops: [{ op: 'set', coll: 'elements', id, data: { type: 'shape', x, y: 0, w: 10, h: 10 } }] });
  add('c', 900);
  assert.equal(count(), 2);
  await env.tick(50);
  assert.equal(count(), 3);
  key(env, 'm');
  assert.equal(mini.hidden, true);
  add('d', 950);
  await env.tick(50);
  assert.equal(count(), 3);
  key(env, 'm');
  assert.equal(count(), 4);
});

test('nav: Shift+1 fits the board like the fit button', async () => {
  const env = board(ELS);
  const api = env.window.api;
  api.setView({ x: 900, y: 900, z: 3 });
  key(env, '!', { code: 'Digit1', shiftKey: true });
  const fitted = api.view;
  api.setView({ x: 900, y: 900, z: 3 });
  api.fit();
  assert.deepEqual(fitted, api.view);
  assert.notEqual(fitted.z, 3);
  api.setView({ x: 900, y: 900, z: 3 });
  key(env, '!', { code: 'Digit1', shiftKey: true, ctrlKey: true });
  assert.equal(api.view.z, 3);
});

test('nav: the minimap draws element boxes and the viewport in board px', async () => {
  const env = board(ELS);
  await env.tick(50);
  const mini = env.find('wb-minimap');
  assert.equal(mini.hidden, false);
  const rects = all(mini, 'wb-mini-el').map((r) => [r.attrs.x, r.attrs.y, r.attrs.width, r.attrs.height]);
  assert.deepEqual(rects, [[0, 0, 100, 50], [400, 300, 100, 100]]);
  const [ox, oy, vw, vh] = mini.children[0].attrs.viewBox.split(' ').map(Number);
  const s = Math.min(200 / 880, 140 / 680);
  near(ox, 400 - 100 / s);
  near(oy, 300 - 70 / s);
  near(vw, 200 / s);
  near(vh, 140 / s);
  env.window.api.setView({ x: -100, y: -50, z: 2 });
  await env.tick(50);
  const [vp] = all(mini, 'wb-mini-view');
  assert.deepEqual([vp.attrs.x, vp.attrs.y, vp.attrs.width, vp.attrs.height], [50, 25, 400, 300]);
});

test('nav: clicking and dragging on the minimap pans the board with a frozen frame', async () => {
  const env = board(ELS, VIEWER);
  await env.tick(50);
  const svg = env.find('wb-minimap').children[0];
  const s = Math.min(200 / 880, 140 / 680), ox = 400 - 100 / s;
  svg.fire('pointerdown', ptr(0, 70));
  near(env.window.api.view.x, 400 - ox);
  near(env.window.api.view.y, 0);
  await env.tick(50);
  svg.fire('pointermove', ptr(200, 70));
  near(env.window.api.view.x, 400 - (ox + 200 / s));
  svg.fire('pointerup', ptr(200, 70));
  assert.equal(env.window.api.view.z, 1);
});

test('nav: the minimap toggles with m and the button, and starts hidden on narrow screens', async () => {
  const env = board(ELS);
  const mini = env.find('wb-minimap');
  key(env, 'm');
  assert.equal(mini.hidden, true);
  button(env, 'Bản đồ thu nhỏ').fire('click');
  assert.equal(mini.hidden, false);
  key(env, 'm', { metaKey: true });
  assert.equal(mini.hidden, false);
  const narrow = board(ELS, undefined, [NARROW]);
  assert.equal(narrow.find('wb-minimap').hidden, true);
});

test('nav: an empty board gives a minimap without throwing', async () => {
  const env = board({ x: { type: 'shape', x: 'bad' }, y: null });
  await env.tick(50);
  assert.ok(env.find('wb-minimap'));
});

function laserDrag(env, moves, step = 16) {
  const pad = env.find('wb-laser-pad');
  pad.fire('pointerdown', ptr(10, 10));
  return (async () => {
    for (let i = 1; i <= moves; i++) {
      pad.fire('pointermove', ptr(10 + i * 5.3, 10 + i * 0.7));
      await env.tick(step);
    }
    pad.fire('pointerup', ptr(10 + moves * 5.3, 10));
    await env.tick(300);
  })();
}

test('nav: laser sends at most 64 integer points within the presence rate and clears on release', async () => {
  const env = board();
  key(env, 'k');
  assert.equal(env.find('wb-laser-pad').hidden, false);
  const before = presencePosts(env).length;
  await laserDrag(env, 200);
  const sent = presencePosts(env).slice(before);
  const lasers = sent.filter((p) => p.laser);
  assert.ok(lasers.length >= 10, `only ${lasers.length} laser posts`);
  assert.ok(lasers.length <= Math.ceil((200 * 16) / 1000) * 10, `${lasers.length} posts`);
  for (const p of lasers) {
    assert.ok(p.laser.length >= 1 && p.laser.length <= 64);
    for (const q of p.laser) assert.ok(Number.isInteger(q.x) && Number.isInteger(q.y));
  }
  assert.equal(Math.max(...lasers.map((p) => p.laser.length)), 64);
  assert.equal(sent.at(-1).laser, undefined);
  key(env, 'Escape');
  assert.equal(env.find('wb-laser-pad').hidden, true);
});

test('nav: own laser trail shows while held and fades about 1 s after release', async () => {
  const env = board();
  button(env, 'Bút laser').fire('click');
  const pad = env.find('wb-laser-pad');
  pad.fire('pointerdown', ptr(10, 10));
  pad.fire('pointermove', ptr(50, 20));
  assert.equal(all(env.root, 'wb-laser-trail').length, 1);
  assert.equal(all(env.root, 'wb-laser-trail')[0].children[0].children[0].attrs.points, '10,10 50,20');
  pad.fire('pointerup', ptr(50, 20));
  assert.equal(all(env.root, 'wb-laser-fade').length, 1);
  await env.tick(1100);
  assert.equal(all(env.root, 'wb-laser-trail').length, 0);
});

test('nav: signed-in viewers post only the laser field; public viewers post nothing', async () => {
  const env = board({}, VIEWER);
  key(env, 'k');
  await laserDrag(env, 20);
  const posts = presencePosts(env);
  assert.ok(posts.length > 0);
  for (const p of posts) assert.deepEqual(Object.keys(p).sort(), ['client', 'laser']);
  await env.tick(6000);
  assert.equal(presencePosts(env).length, posts.length);

  const pub = bootBoard([moduleSrc('nav'), GRAB]);
  pub.streams.at(-1).emit('hello', { seq: 1, me: VIEWER, snapshot: [] });
  key(pub, 'k');
  await laserDrag(pub, 20);
  assert.equal(presencePosts(pub).length, 0);
});

test('nav: peers laser trails render in their colour, fade on release and on silence', async () => {
  const env = board();
  const stream = env.streams.at(-1);
  stream.emit('presence', { client: 'c2', by: { name: 'Bình', color: '#aa3300' }, laser: [{ x: 1, y: 2 }, { x: 3.5, y: 4 }] });
  const [trail] = all(env.root, 'wb-laser-trail');
  assert.equal(trail.children[0].children[0].attrs.points, '1,2 3.5,4');
  const name = all(env.root, 'wb-laser-name')[0];
  assert.equal(name.textContent, 'Bình');
  assert.equal(name.style.background, '#aa3300');
  stream.emit('presence', { client: 'c2', by: { name: 'Bình', color: '#aa3300' } });
  assert.equal(all(env.root, 'wb-laser-fade').length, 1);
  await env.tick(1100);
  assert.equal(all(env.root, 'wb-laser-trail').length, 0);

  stream.emit('presence', { client: 'c3', by: { name: 'C', color: 'red;x' }, laser: Array.from({ length: 100 }, (_, i) => ({ x: i, y: 0 })) });
  const pts = all(env.root, 'wb-laser-trail')[0].children[0].children[0].attrs.points.split(' ');
  assert.equal(pts.length, 64);
  assert.equal(pts[0], '36,0');
  assert.notEqual(all(env.root, 'wb-laser-name')[0].style.background, 'red;x');
  await env.tick(2700);
  assert.equal(all(env.root, 'wb-laser-trail').length, 0);

  for (const laser of ['x', [{ x: 'a', y: 1 }], [null], {}]) stream.emit('presence', { client: 'c4', laser });
  assert.equal(all(env.root, 'wb-laser-trail').length, 0);
  stream.emit('presence', { client: 'c5', laser: [{ x: 1, y: 1 }] });
  stream.emit('presence', { client: 'c5', gone: true });
  assert.equal(all(env.root, 'wb-laser-trail').length, 0);
});

const STUBS = `
window.XMLSerializer = class { serializeToString(n) { return '<n id="' + n.dataset.id + '"/>'; } };
window.Image = class { set src(v) { this._src = v; window.loaded = v; Promise.resolve().then(() => (window.imageFails ? this.onerror?.() : this.onload?.())); } };
const proto = Object.getPrototypeOf(document.body);
proto.getContext = function () { const c = this; return { fillRect() { c.filled = true; }, drawImage() { c.drawn = true; } }; };
proto.toBlob = function (cb, type, quality) { window.canvas = this; window.blobType = [type, quality]; cb(window.noBlob ? null : { size: 1, arrayBuffer: async () => new Uint8Array([0xff, 0xd8, 0xff, 0xd9]).buffer }); };
URL.createObjectURL = (b) => { window.made = b; return 'blob:x'; };
proto.click = function () { window.clicked = this; };
`;

async function exportBoard(elements, { select = [], title, page, fail, pre = '', as = 'Xuất ảnh PNG' } = {}) {
  const env = bootBoard([STUBS + pre, moduleSrc('nav'), moduleSrc('export'), GRAB]);
  hello(env, elements, undefined, page === undefined ? {} : { title: page });
  if (title !== undefined) env.streams.at(-1).emit('batch', { seq: 2, ops: [{ op: 'set', coll: 'meta', id: 'board', data: { title } }] });
  Object.assign(env.window, fail || {});
  env.window.api.select(select);
  button(env, as).fire('click');
  await env.tick(10);
  return env;
}

const svgOf = (env) => decodeURIComponent(env.window.loaded.replace('data:image/svg+xml;charset=utf-8,', ''));

test('nav: export renders the whole board at 2x with padding and the board title as file name', async () => {
  const env = await exportBoard(ELS, { title: 'Kế/hoạch: Q1' });
  const c = env.window.canvas;
  assert.equal(c.width, (500 + 48) * 2);
  assert.equal(c.height, (400 + 48) * 2);
  assert.ok(c.filled && c.drawn);
  const svg = svgOf(env);
  assert.match(svg, /viewBox="0 0 548 448"/);
  assert.match(svg, /translate\(24px,24px\)/);
  assert.match(svg, /<n id="a"\/><n id="b"\/>/);
  assert.equal(env.window.clicked.download, 'Kếhoạch Q1.png');
});

test('nav: export file name is the page title from hello, else the board title', async () => {
  const env = await exportBoard(ELS, { title: 'Bảng nháp', page: 'Kế hoạch: quý 1' });
  assert.equal(env.window.clicked.download, 'Kế hoạch quý 1.png');
  const blank = await exportBoard(ELS, { title: 'Bảng nháp', page: '  ' });
  assert.equal(blank.window.clicked.download, 'Bảng nháp.png');
});

test('nav: export uses only the selection, counts section titles, and clamps huge areas', async () => {
  const env = await exportBoard({ ...ELS, s: { type: 'container', x: 1000, y: 200, w: 200, h: 100 } }, { select: ['b', 's'] });
  const svg = svgOf(env);
  assert.doesNotMatch(svg, /id="a"/);
  assert.match(svg, /translate\(-376px,-148px\)/);
  assert.equal(env.window.canvas.width, (800 + 48) * 2);
  assert.equal(env.window.canvas.height, (400 - 172 + 48) * 2);
  assert.equal(env.window.clicked.download, 'Bảng trắng.png');

  const big = await exportBoard({ a: ELS.a, z: { type: 'shape', x: 20000, y: 20000, w: 10, h: 10 } });
  const { width, height } = big.window.canvas;
  assert.ok(width * height <= 16e6, `${width}x${height}`);
  assert.ok(width > 3900);
});

test('nav: export bounds cover rotated elements', async () => {
  const env = await exportBoard({ r: { type: 'shape', kind: 'rect', x: 0, y: 0, w: 100, h: 10, rotation: 90 } });
  assert.match(svgOf(env), /translate\(-21px,69px\)/);
  assert.equal(env.window.canvas.width, (10 + 48) * 2);
  assert.equal(env.window.canvas.height, (100 + 48) * 2);
});

test('nav: export bounds include a shape kind label drawn outside its box', async () => {
  const pre = "window.Whiteboard.register((api) => api.addShape('t.below', { draw: (svg) => api.s('rect', {}, svg), outer: (el, b) => ({ ...b, h: b.h + 30 }) }));";
  const env = await exportBoard({ e: { type: 'shape', kind: 't.below', x: 0, y: 0, w: 100, h: 50, text: 'x' } }, { pre });
  assert.equal(env.window.canvas.height, (80 + 48) * 2);
  assert.equal(env.window.api.extent('e').h, 80);
  assert.equal(env.window.api.box('e').h, 50);
});

test('nav: export bounds use a turned shape label extent as it is', async () => {
  const pre = "window.Whiteboard.register((api) => api.addShape('t.below', { draw: (svg) => api.s('rect', {}, svg), outer: (el, b) => ({ ...b, h: b.h + 30 }) }));";
  const env = await exportBoard({ e: { type: 'shape', kind: 't.below', x: 0, y: 0, w: 100, h: 50, text: 'x', rotation: 180 } }, { pre });
  assert.deepEqual(JSON.parse(JSON.stringify(env.window.api.extent('e'))), { x: 0, y: -30, w: 100, h: 80 });
  assert.equal(env.window.canvas.height, (80 + 48) * 2);
  assert.match(svgOf(env), /translate\(24px,54px\)/);
});

test('nav: export inlines stylesheets the sandboxed page cannot read by fetching them', async () => {
  const pre = `
document.styleSheets = [
  { href: null, get cssRules() { return [{ cssText: '.own{}' }]; } },
  { href: 'http://localhost/t/tok/_rt/whiteboard@1.css', get cssRules() { throw new Error('SecurityError'); } },
];
globalThis.fetch = async (url) => ({ ok: true, text: async () => '.wb-el{position:absolute} /* ' + url + ' */' });
`;
  const env = await exportBoard(ELS, { pre });
  const svg = svgOf(env);
  assert.match(svg, /\.own\{\}/);
  assert.match(svg, /\.wb-el\{position:absolute\}/);
  assert.match(svg, /_rt\/whiteboard@1\.css/);
});

test('nav: export failures and an empty board toast in Vietnamese', async () => {
  const empty = await exportBoard({});
  assert.equal(empty.window.loaded, undefined);
  assert.match(empty.find('wb-toast').textContent, /chưa có gì/);
  for (const fail of [{ noBlob: true }, { imageFails: true }]) {
    const env = await exportBoard(ELS, { fail });
    assert.equal(env.window.clicked, undefined);
    assert.match(env.find('wb-toast').textContent, /không xuất được/);
  }
});

test('nav: a final render hides the nav bar, minimap and laser', () => {
  const env = bootBoard([moduleSrc('nav')]);
  hello(env, ELS, VIEWER, { final: true });
  assert.equal(env.find('wb-nav').hidden, true);
  assert.equal(env.find('wb-minimap').hidden, true);
  assert.equal(env.find('wb-laser').hidden, true);
});

test('nav: a stylesheet that cannot be fetched is skipped, not fatal to export', async () => {
  const pre = `
document.styleSheets = [
  { href: null, get cssRules() { return [{ cssText: '.own{}' }]; } },
  { href: 'http://cdn.example/x.css', get cssRules() { throw new Error('SecurityError'); } },
];
globalThis.fetch = async () => { throw new TypeError('Failed to fetch'); };
`;
  const env = await exportBoard(ELS, { pre });
  assert.match(svgOf(env), /\.own\{\}/);
  assert.equal(env.find('wb-toast')?.textContent?.includes('không xuất được') ?? false, false);
});

test('nav: the export button opens a menu with PNG, SVG, PDF and Mermaid', () => {
  const env = board(ELS);
  const menu = env.find('wb-export-menu');
  assert.equal(menu.hidden, true);
  button(env, 'Xuất bảng').fire('click');
  assert.equal(menu.hidden, false);
  const labels = [];
  walk(menu, (n) => { if (n.tagName === 'BUTTON') labels.push(n.attrs['aria-label']); });
  assert.deepEqual(labels, ['Xuất ảnh PNG', 'Xuất SVG', 'Xuất PDF', 'Chép Mermaid']);
  key(env, 'Escape');
  assert.equal(menu.hidden, true);
});

test('nav: SVG export downloads the board SVG with a background and no scripts', async () => {
  const env = await exportBoard(ELS, { title: 'Kế hoạch', as: 'Xuất SVG' });
  const blob = env.window.made;
  assert.equal(blob.type, 'image/svg+xml');
  const svg = await blob.text();
  assert.match(svg, /^<svg xmlns="http:\/\/www.w3.org\/2000\/svg" width="548" height="448" viewBox="0 0 548 448">/);
  assert.match(svg, /<rect width="100%" height="100%" fill="/);
  assert.match(svg, /<n id="a"\/><n id="b"\/>/);
  assert.doesNotMatch(svg, /<script/i);
  assert.equal(env.window.clicked.download, 'Kế hoạch.svg');
  assert.equal(env.window.canvas, undefined);
});

test('nav: PDF export embeds a JPEG of the board on a page sized to it', async () => {
  const env = await exportBoard(ELS, { title: 'Kế hoạch', as: 'Xuất PDF' });
  assert.deepEqual(plain(env.window.blobType), ['image/jpeg', 0.92]);
  const blob = env.window.made;
  assert.equal(blob.type, 'application/pdf');
  const s = Buffer.from(await blob.arrayBuffer()).toString('latin1');
  assert.ok(s.startsWith('%PDF-1.4'));
  assert.match(s, /\/MediaBox \[0 0 411 336\]/);
  assert.match(s, /\/Width 1096 \/Height 896/);
  assert.equal(env.window.clicked.download, 'Kế hoạch.pdf');
  const failed = await exportBoard(ELS, { as: 'Xuất PDF', fail: { noBlob: true } });
  assert.match(failed.find('wb-toast').textContent, /không xuất được/);
});

test('nav: Mermaid export copies to the clipboard or shows the text in a dialog', async () => {
  const clip = "window.navigator = { clipboard: { writeText: async (t) => { window.copied = t; } } };";
  const env = await exportBoard(ELS, { as: 'Chép Mermaid', pre: clip });
  assert.match(env.window.copied, /^flowchart TD\n {2}n1\["/);
  assert.equal(env.find('wb-toast').textContent, 'Đã chép Mermaid');
  assert.equal(env.find('wb-export-dialog').hidden, true);

  const denied = await exportBoard(ELS, { as: 'Chép Mermaid', pre: "window.navigator = { clipboard: { writeText: async () => { throw new Error('denied'); } } };" });
  const dlg = denied.find('wb-export-dialog');
  assert.equal(dlg.hidden, false);
  let ta = null;
  walk(dlg, (n) => { if (n.tagName === 'TEXTAREA') ta = n; });
  assert.match(ta.value, /^flowchart TD\n/);
  button(denied, 'Đóng hộp Mermaid').fire('click');
  assert.equal(dlg.hidden, true);

  const none = await exportBoard(ELS, { as: 'Chép Mermaid' });
  assert.equal(none.find('wb-export-dialog').hidden, false);

  const empty = await exportBoard({ s: { type: 'stroke', points: [[0, 0], [5, 5]] } }, { as: 'Chép Mermaid', pre: clip });
  assert.equal(empty.window.copied, undefined);
  assert.match(empty.find('wb-toast').textContent, /Mermaid/);
});
