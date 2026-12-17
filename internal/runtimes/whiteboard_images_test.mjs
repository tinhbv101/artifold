import { test } from 'node:test';
import assert from 'node:assert/strict';
import { bootBoard, hello, walk, moduleSrc, plain, VIEWER } from './testdata/whiteboard.mjs';

const BUDGET = 200 * 1024 - 2048;
const url = (mime, n) => {
  const head = `data:${mime};base64,`;
  return head + 'A'.repeat(Math.max(0, n - head.length));
};
const perPixel = (k) => (w, h, mime, q = 1) => url(mime, Math.round(w * h * q * k));

function setup({ me, encode = perPixel(0.1), sizes = {} } = {}) {
  const env = bootBoard([moduleSrc('images')]);
  const W = env.window;
  W.FileReader = class {
    readAsDataURL(f) {
      Promise.resolve().then(() => {
        if (f.bad) return this.onerror?.();
        this.result = f.url;
        this.onload?.();
      });
    }
  };
  W.Image = class {
    set src(v) {
      this._src = v;
      Promise.resolve().then(() => {
        const d = sizes[v];
        if (!d) return this.onerror?.();
        [this.naturalWidth, this.naturalHeight] = d;
        this.onload?.();
      });
    }
    get src() { return this._src; }
  };
  const calls = [];
  const proto = Object.getPrototypeOf(env.root);
  proto.getContext = () => ({ fillRect() {}, drawImage() {} });
  proto.toDataURL = function (mime = 'image/png', q) {
    calls.push([this.width, this.height, mime, q]);
    return encode(this.width, this.height, mime, q);
  };
  hello(env, {}, me);
  return { env, calls, api: env.window.__wb.board };
}

function file(type, w, h, n, sizes) {
  const u = url(type === 'image/gif' ? 'image/gif' : type, n);
  sizes[u] = [w, h];
  return { type, name: 'a', url: u, size: n };
}

function paste(env, items) {
  let prevented = false;
  env.emitDoc('paste', { target: null, clipboardData: { items }, preventDefault() { prevented = true; } });
  return prevented;
}
const item = (f) => ({ kind: 'file', type: f.type, getAsFile: () => f });

const images = (env) => Object.values(plain(env.board.state.elements || {}));
const settle = () => new Promise((r) => setImmediate(r));

test('images: pasting a large png downscales to 1600 then re-encodes as webp under the budget', async () => {
  const sizes = {};
  const { env, calls } = setup({ sizes, encode: perPixel(0.06) });
  const f = file('image/png', 3000, 2000, 900000, sizes);
  assert.equal(paste(env, [item(f)]), true);
  await settle(env);
  const [el] = images(env);
  assert.equal(el.type, 'image');
  assert.equal(el.w, 480);
  assert.equal(el.h, 320);
  assert.match(el.src, /^data:image\/webp;/);
  assert.ok(el.src.length <= BUDGET);
  assert.deepEqual(plain(calls), [[1600, 1067, 'image/webp', 0.85]]);
  const c = env.wb.toBoard(env.board.view, 400, 300);
  assert.equal(el.x, Math.round(c.x - 240));
  assert.equal(el.y, Math.round(c.y - 160));
  const [id] = Object.keys(env.board.state.elements);
  assert.deepEqual([...env.board.selected], [id]);
  env.board.undo();
  assert.deepEqual(images(env), []);
  env.board.redo();
  await env.tick(200);
  assert.ok(env.posts.some((p) => p.url.endsWith('/ops') && p.init.body.includes('data:image/webp')), 'sent');
});

test('images: keeps trying smaller sizes and lower qualities until it fits', async () => {
  const sizes = {};
  const { env, calls } = setup({ sizes, encode: perPixel(0.5) });
  paste(env, [item(file('image/jpeg', 4000, 4000, 900000, sizes))]);
  await settle(env);
  const [el] = images(env);
  assert.ok(el, 'added');
  assert.ok(el.src.length <= BUDGET);
  assert.equal(calls.length, 15);
  assert.deepEqual(plain(calls.at(-1)), [800, 800, 'image/webp', 0.55]);
  assert.ok(calls.every((c) => c[2] === 'image/webp'), 'no png for opaque jpeg');
});

test('images: an image that never fits toasts and adds nothing', async () => {
  const sizes = {};
  const { env } = setup({ sizes, encode: (w, h, mime) => url(mime, BUDGET + 1) });
  paste(env, [item(file('image/png', 800, 600, 900000, sizes))]);
  await settle(env);
  assert.deepEqual(images(env), []);
  const t = env.find('wb-toast');
  assert.equal(t.hidden, false);
  assert.match(t.textContent, /200 KB/);
});

test('images: budget boundary decides whether an svg is kept or rasterized', async () => {
  const sizes = {};
  const { env, calls } = setup({ sizes });
  const keep = file('image/svg+xml', 300, 200, BUDGET, sizes);
  paste(env, [item(keep)]);
  await settle(env);
  assert.equal(images(env)[0].src, keep.url);
  assert.equal(calls.length, 0);
  const over = file('image/svg+xml', 300, 200, BUDGET + 1, sizes);
  paste(env, [item(over)]);
  await settle(env);
  const srcs = images(env).map((e) => e.src);
  assert.equal(srcs.length, 2);
  assert.ok(calls.length > 0);
  assert.ok(srcs.every((s) => s.length <= BUDGET));
});

test('images: small png or webp within budget is kept as is; gif is always re-encoded', async () => {
  const sizes = {};
  const { env, calls } = setup({ sizes });
  const png = file('image/png', 200, 100, 5000, sizes);
  paste(env, [item(png)]);
  await settle(env);
  assert.equal(images(env)[0].src, png.url);
  assert.equal(calls.length, 0);
  paste(env, [item(file('image/gif', 200, 100, 5000, sizes))]);
  await settle(env);
  const gif = images(env).find((e) => e.src !== png.url);
  assert.match(gif.src, /^data:image\/png;/);
  assert.equal(gif.w, 200);
  assert.equal(gif.h, 100);
});

test('images: without webp support the encoder falls back to jpeg', async () => {
  const sizes = {};
  const { env, calls } = setup({ sizes, encode: (w, h, mime, q = 1) => mime === 'image/webp' ? url('image/png', w * h) : url(mime, Math.round(w * h * q * 0.06)) });
  paste(env, [item(file('image/jpeg', 3000, 2000, 900000, sizes))]);
  await settle(env);
  const [el] = images(env);
  assert.match(el.src, /^data:image\/jpeg;/);
  assert.ok(calls.some((c) => c[2] === 'image/jpeg'));
});

test('images: a 1600 px wide but tiny file is kept, a 2000 px one is downscaled', async () => {
  const sizes = {};
  const { env } = setup({ sizes });
  const ok = file('image/jpeg', 1600, 100, 1000, sizes);
  paste(env, [item(ok)]);
  await settle(env);
  assert.equal(images(env)[0].src, ok.url);
  const big = file('image/jpeg', 2000, 100, 1001, sizes);
  paste(env, [item(big)]);
  await settle(env);
  assert.ok(images(env).every((e) => e.src !== big.url));
  assert.equal(images(env).length, 2);
});

test('images: tall images keep their aspect ratio within 480 px', async () => {
  const sizes = {};
  const { env } = setup({ sizes });
  paste(env, [item(file('image/png', 500, 1000, 1000, sizes))]);
  await settle(env);
  const [el] = images(env);
  assert.equal(el.h, 480);
  assert.equal(el.w, 240);
});

test('images: pasting text, or pasting while editing or as a viewer, takes nothing', async () => {
  const sizes = {};
  const { env } = setup({ sizes });
  assert.equal(paste(env, [{ kind: 'string', type: 'text/plain', getAsFile: () => null }]), false);
  const f = file('image/png', 10, 10, 100, sizes);
  let prevented = false;
  env.emitDoc('paste', { target: { closest: () => ({}) }, clipboardData: { items: [item(f)] }, preventDefault() { prevented = true; } });
  assert.equal(prevented, false);
  await settle(env);
  assert.deepEqual(images(env), []);
  const v = setup({ sizes, me: VIEWER });
  assert.equal(paste(v.env, [item(f)]), false);
  await settle(v.env);
  assert.deepEqual(images(v.env), []);
});

test('images: files over 25 MB are refused before reading', async () => {
  const sizes = {};
  const { env } = setup({ sizes });
  const huge = { ...file('image/png', 100, 100, 10, sizes), size: 25 * 1024 * 1024 + 1, bad: true };
  paste(env, [item(huge)]);
  await settle(env);
  assert.deepEqual(images(env), []);
  assert.match(env.find('wb-toast').textContent, /25 MB/);
});

test('images: unsupported or unreadable files toast and add nothing', async () => {
  const sizes = {};
  const { env } = setup({ sizes });
  paste(env, [item({ type: 'image/bmp', url: 'data:image/bmp;base64,AA' })]);
  await settle(env);
  assert.deepEqual(images(env), []);
  assert.equal(env.find('wb-toast').hidden, false);
  paste(env, [item({ type: 'image/png', url: 'data:image/png;base64,AA' })]);
  await settle(env);
  assert.deepEqual(images(env), []);
});

test('images: dropping a file places it centred on the pointer; viewers keep the default', async () => {
  const sizes = {};
  const { env } = setup({ sizes });
  const f = file('image/png', 200, 100, 1000, sizes);
  let over = false;
  const dt = { types: ['Files'], files: [f], dropEffect: 'none' };
  env.root.fire('dragover', { dataTransfer: dt, preventDefault() { over = true; } });
  assert.equal(over, true);
  let dropped = false;
  env.root.fire('drop', { clientX: 300, clientY: 200, dataTransfer: dt, preventDefault() { dropped = true; } });
  assert.equal(dropped, true);
  await settle(env);
  const [el] = images(env);
  const p = env.wb.toBoard(env.board.view, 300, 200);
  assert.equal(el.x, Math.round(p.x - 100));
  assert.equal(el.y, Math.round(p.y - 50));
  assert.equal(el.w, 200);

  const v = setup({ sizes, me: VIEWER });
  let vo = false;
  v.env.root.fire('dragover', { dataTransfer: dt, preventDefault() { vo = true; } });
  assert.equal(vo, false);
  v.env.root.fire('drop', { clientX: 1, clientY: 1, dataTransfer: dt, preventDefault() {} });
  await settle(v.env);
  assert.deepEqual(images(v.env), []);
});

test('images: the Ảnh button opens a file picker and places picks at the view centre', async () => {
  const sizes = {};
  const { env } = setup({ sizes });
  let btn = null, input = null;
  walk(env.find('wb-tools'), (n) => { if (n.attrs?.['aria-label'] === 'Ảnh') btn = n; });
  walk(env.root, (n) => { if (n.tagName === 'INPUT' && n.type === 'file') input = n; });
  assert.ok(btn, 'button');
  assert.ok(input, 'input');
  let opened = 0;
  input.click = () => { opened++; };
  btn.fire('click');
  assert.equal(opened, 1);
  assert.equal(env.board.tool, 'select');
  input.files = [file('image/png', 100, 60, 1000, sizes)];
  input.value = 'x';
  input.fire('change');
  assert.equal(input.value, '');
  await settle(env);
  const [el] = images(env);
  assert.ok(el, 'added');
  assert.equal(el.w, 100);
  assert.equal(el.h, 60);
  const c = env.wb.toBoard(env.board.view, 400, 300);
  assert.equal(el.x, Math.round(c.x - 50));
  assert.equal(el.y, Math.round(c.y - 30));
});

test('images: several files are offset and selected; more than four per action are refused with a toast', async () => {
  const sizes = {};
  const { env } = setup({ sizes });
  const fs = [1, 2, 3, 4, 5].map((i) => file('image/png', 100, 100, 1000 + i, sizes));
  paste(env, fs.slice(0, 2).map(item));
  await settle(env);
  await settle(env);
  const [a, b] = images(env);
  assert.equal(b.x - a.x, 24);
  assert.equal(b.y - a.y, 24);
  assert.equal(env.board.selected.size, 2);
  paste(env, fs.map(item));
  await settle(env);
  assert.equal(images(env).length, 2);
  assert.match(env.find('wb-toast').textContent, /4 ảnh/);
});
