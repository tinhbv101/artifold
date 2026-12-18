import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';
import { boot } from './testdata/fakedom.mjs';

const read = (f) => readFileSync(new URL('./files/' + f, import.meta.url), 'utf8');
const files = ['live@1.js', 'design-edit@1.js', 'design-comments@1.js', 'design-text@1.js', 'design@1.js'];

function load() {
  const window = {};
  const ctx = { window, TextEncoder, document: { readyState: 'loading', addEventListener() {} } };
  vm.createContext(ctx);
  for (const f of files) vm.runInContext(read(f), ctx);
  return window;
}
const { DesignCore: D, DesignText: X } = load();
const plain = (v) => JSON.parse(JSON.stringify(v));

const comps = {
  btn: { name: 'Nút', html: '<button class="b" data-slot="label">Mua</button>', css: '.b{color:red}' },
  card: { name: 'Thẻ', html: '<div class="c"><h3 data-slot="title">Tiêu đề</h3><div><p data-slot="body">Nội dung</p></div></div>', css: '' },
};

test('expand: an instance is filled from its master, its CSS goes into head once, the rest stays as stored', () => {
  const html = '<!DOCTYPE html><html><head><title>A</title></head><body><h1>Xin chào</h1>' +
    '<div data-component="btn"></div><p>giữa</p><div data-component="btn" data-overrides=\'{"label":"Đặt <ngay> & đi"}\'></div></body></html>';
  const out = D.expand(html, comps);
  assert.equal(out, '<!DOCTYPE html><html><head><title>A</title><style>.b{color:red}</style></head><body><h1>Xin chào</h1>' +
    '<div data-component="btn"><button class="b" data-slot="label">Mua</button></div><p>giữa</p>' +
    '<div data-component="btn" data-overrides=\'{"label":"Đặt <ngay> & đi"}\'><button class="b" data-slot="label">Đặt &lt;ngay&gt; &amp; đi</button></div></body></html>');
});

test('expand: HTML without instances comes back unchanged', () => {
  const html = '<p data-slot="x">a</p>';
  assert.equal(D.expand(html, comps), html);
  assert.equal(D.expand('', comps), '');
});

test('expand: overrides written by a DOM serialiser (&quot;) are read; a line break becomes <br>; slots deep in the master', () => {
  const html = '<div data-component="card" data-overrides="{&quot;title&quot;:&quot;Gói &#39;Vàng&#39;&quot;,&quot;body&quot;:&quot;a\u2028b&quot;}"></div>';
  assert.equal(D.expand(html, comps),
    '<div data-component="card" data-overrides="{&quot;title&quot;:&quot;Gói &#39;Vàng&#39;&quot;,&quot;body&quot;:&quot;a\u2028b&quot;}">' +
    '<div class="c"><h3 data-slot="title">Gói &#39;Vàng&#39;</h3><div><p data-slot="body">a<br>b</p></div></div></div>');
});

test('expand: stored content inside an instance is replaced, nested divs included; a missing master keeps it', () => {
  const html = '<div data-component="btn"><div><div>cũ</div></div></div><div>sau</div><div data-component="gone"><i>giữ</i></div>';
  assert.equal(D.expand(html, comps),
    '<style>.b{color:red}</style><div data-component="btn"><button class="b" data-slot="label">Mua</button></div><div>sau</div><div data-component="gone"><i>giữ</i></div>');
});

test('expand: CSS goes before <body> without a head, and a </style> in CSS cannot close the tag', () => {
  const c = { k: { name: 'K', html: '<b>k</b>', css: 'b{}</style><script>x</script>' } };
  assert.equal(D.expand('<!doctype html><body><div data-component="k"></div></body>', c),
    '<!doctype html><style>b{}<\\/style><script>x</script></style><body><div data-component="k"><b>k</b></div></body>');
  assert.equal(D.expand('<!doctype html><html lang="vi"><div data-component="k"></div>', c).indexOf('<html lang="vi"><style>'), 15);
});

test('expand: a data-component inside a script or comment is not an instance; bad override JSON is ignored', () => {
  const html = '<script>var s = \'<div data-component="btn"></div>\'</script><!-- <div data-component="btn"></div> -->' +
    '<div data-component="btn" data-overrides="{nope"></div>';
  const out = D.expand(html, comps);
  assert.ok(out.includes('<script>var s = \'<div data-component="btn"></div>\'</script><!-- <div data-component="btn"></div> -->'));
  assert.ok(out.endsWith('<div data-component="btn" data-overrides="{nope"><button class="b" data-slot="label">Mua</button></div>'));
});

test('standalone: no data-component markers, no scripts beyond the artboard’s own, CSS and data-URL images kept', () => {
  const img = '<img src="data:image/png;base64,iVBORw0KGgo=" alt="logo">';
  const html = '<!DOCTYPE html><html><head><style>h1{margin:0}</style></head><body>' + img +
    '<div class="row" data-component="btn" data-overrides=\'{"label":"Gửi"}\'></div><div data-component="card"></div><script>console.info(1)</script></body></html>';
  const out = D.standalone(html, comps);
  assert.ok(!/data-component|data-overrides/.test(out), out);
  assert.equal(out.match(/<script/g).length, 1);
  assert.ok(out.includes(img));
  assert.ok(out.includes('<style>.b{color:red}</style></head>'));
  assert.ok(out.includes('<div class="row"><button class="b" data-slot="label">Gửi</button></div>'));
  assert.ok(out.includes('<h3 data-slot="title">Tiêu đề</h3>'));
});

test('detach: the nth top-level instance becomes plain HTML with its CSS; other instances stay linked', () => {
  const html = '<head></head><body><div data-component="btn"></div><div data-component="btn" data-overrides=\'{"label":"Hai"}\'></div></body>';
  const out = D.detach(html, 1, comps);
  assert.equal(out, '<head><style>.b{color:red}</style></head><body><div data-component="btn"></div><div><button class="b" data-slot="label">Hai</button></div></body>');
  assert.equal(D.detach(out, 0, comps).match(/<style>/g).length, 1, 'the same CSS is not added twice');
  assert.equal(D.detach(html, 5, comps), null);
});

test('overrideEdit: a slot edit sets that instance’s override; a changed override refuses; others untouched', () => {
  const html = '<div data-component="btn"></div><p>x</p><div class="k" data-component="card" data-overrides=\'{"title":"Cũ"}\'></div>';
  const out = D.overrideEdit(html, 1, 'body', 'Nội dung', 'Mới "x" & <y>');
  assert.equal(out, '<div data-component="btn"></div><p>x</p><div class="k" data-component="card" data-overrides="{&quot;title&quot;:&quot;Cũ&quot;,&quot;body&quot;:&quot;Mới \\&quot;x\\&quot; &amp; <y>&quot;}"></div>');
  assert.equal(D.expand(out, comps).includes('<p data-slot="body">Mới &quot;x&quot; &amp; &lt;y&gt;</p>'), true);
  assert.equal(D.overrideEdit(html, 1, 'title', 'Khác', 'z'), null);
  assert.equal(D.overrideEdit(html, 2, 'title', 'Cũ', 'z'), null);
  assert.ok(D.overrideEdit(html, 0, 'label', 'Mua', 'Bán').startsWith('<div data-component="btn" data-overrides="{&quot;label&quot;:&quot;Bán&quot;}"></div>'));
});

test('fromArtboard: body content becomes the master and its style blocks the CSS', () => {
  const m = D.fromArtboard('<!DOCTYPE html><html><head><style>.a{x:1}</style><title>t</title></head><body class="z">\n<div class="a">A</div><style>.b{y:2}</style>\n</body></html>');
  assert.deepEqual(plain(m), { html: '<div class="a">A</div>', css: '.a{x:1}\n.b{y:2}' });
  assert.deepEqual(plain(D.fromArtboard('<p>chỉ đoạn</p>')), { html: '<p>chỉ đoạn</p>', css: '' });
});

test('extract: the element at the path becomes the master and an empty instance takes its place; inside an instance refused', () => {
  const made = [];
  const el = (attrs = {}) => ({ outerHTML: '<section class="s"><h2>Hi</h2></section>', attrs, closest: (s) => (s === '[data-component]' && attrs.inst ? {} : null),
    replaceWith(n) { made.push(['replace', n]); } });
  const target = el();
  const doc = { body: { children: [{}, { children: [target] }] }, doctype: { name: 'html' }, documentElement: { get outerHTML() { return '<html>after</html>'; } },
    createElement: (t) => ({ t, a: {}, setAttribute(k, v) { this.a[k] = v; } }) };
  const r = D.extract('x', [1, 0], 'k9', () => doc);
  assert.deepEqual(plain(r), { html: '<!DOCTYPE html><html>after</html>', fragment: '<section class="s"><h2>Hi</h2></section>' });
  assert.deepEqual(plain(made), [['replace', { t: 'div', a: { 'data-component': 'k9' } }]]);
  const inside = { ...doc, body: { children: [el({ inst: true })] } };
  assert.equal(D.extract('x', [0], 'k9', () => inside), null);
  assert.equal(D.extract('x', [7], 'k9', () => doc), null);
  assert.equal(D.extract('x', [], 'k9', () => doc), null);
});

test('readMessage and route: pick and slot edits are checked and only come from the overlay in text mode', () => {
  const m = (o) => plain(D.readMessage({ t: 'tok', ...o }, 'tok'));
  assert.deepEqual(m({ k: 'pick', path: [1, 2], inst: -1 }), { k: 'pick', path: [1, 2], inst: -1 });
  assert.deepEqual(m({ k: 'pick', path: [0], inst: 3 }), { k: 'pick', path: [0], inst: 3 });
  assert.equal(m({ k: 'pick', path: [0], inst: 1.5 }), null);
  assert.equal(m({ k: 'pick', path: [-1], inst: -1 }), null);
  assert.equal(m({ k: 'pick', path: [0] }), null);
  assert.deepEqual(m({ k: 'edit', path: [0, 0], old: 'a', text: 'b', inst: 2, slot: 'title' }), { k: 'edit', path: [0, 0], old: 'a', text: 'b', inst: 2, slot: 'title' });
  assert.equal(m({ k: 'edit', path: [0], old: 'a', text: 'b', inst: 2 }), null);
  assert.equal(m({ k: 'edit', path: [0], old: 'a', text: 'b', inst: -1, slot: 'x' }), null);
  assert.equal(m({ k: 'edit', path: [0], old: 'a', text: 'b', inst: 0, slot: 'x'.repeat(101) }), null);
  const win = (n) => ({ n }), over = { el: { contentWindow: win('o') }, tok: 'O' }, cf = { el: { contentWindow: win('c') }, tok: 'C' };
  const ev = (source, t) => ({ source, data: { t, k: 'pick', path: [0], inst: -1 } });
  assert.equal(D.route(ev(over.el.contentWindow, 'O'), over, [cf], false, false), null);
  assert.equal(D.route(ev(cf.el.contentWindow, 'C'), over, [cf], false, true), null);
  assert.equal(D.route(ev(over.el.contentWindow, 'O'), over, [cf], false, true).m.k, 'pick');
});

test('writer: a slot edit is written as an override of its instance and undone the same way', async () => {
  const sent = [];
  const w = X.writer({
    later: (fn) => (fn(), 0), cancel() {}, html: () => '',
    send: async (ops) => (sent.push(ops), { ok: true, refused: [], skipped: [], seq: 5 + sent.length }),
    onSent() {}, onRefused: (id, text, why) => assert.fail(why),
  });
  const base = '<div data-component="btn"></div>';
  w.hello([{ coll: 'html', id: 'a', seq: 4, data: { html: base } }]);
  w.framed('a', base);
  w.edit('a', { path: [0, 0], old: 'Mua', text: 'Bán', inst: 0, slot: 'label' });
  await new Promise((ok) => setImmediate(ok));
  const set = '<div data-component="btn" data-overrides="{&quot;label&quot;:&quot;Bán&quot;}"></div>';
  assert.deepEqual(plain(sent[0]), [{ op: 'patch', coll: 'html', id: 'a', fields: { html: set }, if_seq: 4 }]);
  assert.equal(w.undo(), true);
  await new Promise((ok) => setImmediate(ok));
  assert.equal(sent[1][0].fields.html, '<div data-component="btn" data-overrides="{&quot;label&quot;:&quot;Mua&quot;}"></div>');
});

const snap = (btnHtml) => [
  { coll: 'meta', id: 'design', data: { v: 1, order: ['a', 'b'] } },
  { coll: 'artboards', id: 'a', data: { name: 'A', kind: 'web', x: 0, y: 0, w: 1440, h: 900 } },
  { coll: 'artboards', id: 'b', data: { name: 'B', kind: 'web', x: 1520, y: 0, w: 1440, h: 900 } },
  { coll: 'html', id: 'a', data: { html: '<div data-component="btn"></div>' } },
  { coll: 'html', id: 'b', data: { html: '<p>không có instance</p>' } },
  { coll: 'components', id: 'btn', data: { name: 'Nút', html: btnHtml, css: '' } },
];
const meR = { id: 0, name: '', canEdit: false, client: 'r1' };

test('design: editing a master re-renders every frame showing an instance, and only those', async () => {
  const t = boot(files.map(read), 'design');
  t.streams[0].emit('hello', { seq: 1, me: meR, snapshot: snap('<b>Một</b>') });
  await t.tick(1000);
  const { frames } = t.window.__design;
  const a1 = frames.get('a'), b1 = frames.get('b');
  assert.ok(a1 && b1, 'both boards framed');
  assert.ok(a1.view.includes('<b>Một</b>'));
  t.streams[0].emit('batch', { seq: 2, ops: [{ op: 'patch', coll: 'components', id: 'btn', fields: { html: '<b>Hai</b>' } }] });
  assert.notEqual(frames.get('a'), a1, 'instance frame rebuilt');
  assert.ok(frames.get('a').view.includes('<div data-component="btn"><b>Hai</b></div>'));
  assert.equal(frames.get('a').html, '<div data-component="btn"></div>', 'the stored HTML stays the write base');
  assert.equal(frames.get('b'), b1, 'a board without instances keeps its frame');
});

test('design: the server export layout renders instances too', () => {
  const t = boot(files.map(read), 'design', { hash: '#only=a' });
  t.streams[0].emit('hello', { seq: 1, final: true, me: meR, snapshot: snap('<b>Xuất</b>') });
  assert.ok(t.window.__design.xframes.get('a').f.view.includes('<b>Xuất</b>'));
});

const meE = { id: 1, name: 'An', canEdit: true, client: 'e1' };
const walk = (n, fn) => { fn(n); for (const k of n.kids || []) walk(k, fn); };
const button = (t, text) => { let b = null; walk(t.root, (n) => { if (!b && n.tagName === 'BUTTON' && n.textContent === text) b = n; }); return b; };
function editor(btnHtml = '<b data-slot="t">Một</b>') {
  const t = boot(files.map(read), 'design', { media: () => true });
  t.streams[0].emit('hello', { seq: 1, me: meE, snapshot: snap(btnHtml) });
  const sent = [];
  t.window.__design.live.send = async (ops) => (sent.push(plain(ops)), { ok: true, refused: [], skipped: [], seq: 9 });
  return { t, sent, D: t.window.__design };
}

test('design: in text mode an Alt+clicked block inside an instance can be detached into plain HTML', async () => {
  const { t, sent, D: x } = editor();
  x.openMode('focus', 'a');
  button(t, 'Sửa chữ').fire('click');
  const unBtn = button(t, 'Tách khỏi component'), mkBtn = button(t, 'Tạo component');
  assert.equal(unBtn.hidden, false);
  assert.equal(unBtn.disabled, true);
  const f = x.overFrame;
  f.el.contentWindow = {};
  t.emit('message', { source: f.el.contentWindow, data: { t: f.tok, k: 'pick', path: [0, 0], inst: 0 } });
  assert.equal(unBtn.disabled, false);
  assert.equal(mkBtn.disabled, true, 'a block inside an instance cannot become a component');
  unBtn.fire('click');
  await t.tick(10);
  assert.deepEqual(sent, [[{ op: 'patch', coll: 'html', id: 'a', fields: { html: '<div><b data-slot="t">Một</b></div>' } }]]);
});

test('design: a pick outside text mode or from another frame is ignored', () => {
  const { t, D: x } = editor();
  x.openMode('focus', 'a');
  const f = x.overFrame;
  f.el.contentWindow = {};
  t.emit('message', { source: f.el.contentWindow, data: { t: f.tok, k: 'pick', path: [0], inst: 0 } });
  button(t, 'Sửa chữ').fire('click');
  assert.equal(button(t, 'Tách khỏi component').disabled, true);
});

test('design: the panel inserts an instance into the open artboard and saves a master edit', async () => {
  const { t, sent, D: x } = editor();
  x.openMode('focus', 'b');
  button(t, 'Thành phần').fire('click');
  button(t, 'Chèn').fire('click');
  await t.tick(10);
  assert.deepEqual(sent.shift(), [{ op: 'patch', coll: 'html', id: 'b', fields: { html: '<p>không có instance</p><div data-component="btn"></div>' } }]);
  button(t, 'Sửa').fire('click');
  let inputs = [];
  walk(t.find('dz-kpanel'), (n) => { if (n.cls?.has('dz-cinput')) inputs.push(n); });
  inputs[0].value = '  Nút mới ';
  inputs[1].value = '<i data-slot="t">Hai</i>';
  button(t, 'Lưu').fire('click');
  await t.tick(10);
  assert.deepEqual(sent.shift(), [{ op: 'patch', coll: 'components', id: 'btn', fields: { name: 'Nút mới', html: '<i data-slot="t">Hai</i>', css: '' } }]);
});

test('design: "Tạo component" in the artboard menu stores the artboard as a master', async () => {
  const { t, sent, D: x } = editor();
  t.streams[0].emit('batch', { seq: 2, ops: [{ op: 'set', coll: 'html', id: 'b', data: { html: '<html><head><style>p{color:red}</style></head><body><p>Thẻ</p></body></html>' } }] });
  x.openMenu('b', 0, 0);
  t.find('dz-menu').kids.find((n) => n.textContent === 'Tạo component').fire('click');
  await t.tick(10);
  assert.equal(sent.length, 1);
  assert.equal(sent[0][0].coll, 'components');
  assert.deepEqual(sent[0][0].data, { name: 'B', html: '<p>Thẻ</p>', css: 'p{color:red}' });
});

test('standalone: instances inside masters are flattened too, and a master cycle still ends with no markers', () => {
  const nested = { ...comps, row: { name: 'Hàng', html: '<section><div data-component="btn"></div></section>', css: '.r{}' } };
  const out = D.standalone('<div data-component="row"></div>', nested);
  assert.ok(!/data-component|data-overrides/.test(out), out);
  assert.ok(out.includes('<section><div><button class="b" data-slot="label">Mua</button></div></section>'));
  assert.ok(out.includes('.b{color:red}') && out.includes('.r{}'));
  const loop = { x: { name: 'X', html: '<div data-component="y"></div>' }, y: { name: 'Y', html: '<i data-component="x">z</i>' } };
  assert.ok(!/data-component/.test(D.standalone('<div data-component="x"></div>', loop)));
});

test('design: "Tạo component" from an artboard that holds an instance stores a flat master', async () => {
  const { t, sent, D: x } = editor();
  x.openMenu('a', 0, 0);
  t.find('dz-menu').kids.find((n) => n.textContent === 'Tạo component').fire('click');
  await t.tick(10);
  assert.deepEqual(sent[0][0].data, { name: 'A', html: '<div><b data-slot="t">Một</b></div>', css: '' });
});

test('expand: an instance inside a master renders from its own master on the canvas, markers kept, cycles end', () => {
  const nested = { ...comps, row: { name: 'Hàng', html: '<section><div data-component="btn"></div></section>', css: '.r{}' } };
  const out = D.expand('<div data-component="row"></div>', nested);
  assert.ok(out.includes('<section><div data-component="btn"><button class="b" data-slot="label">Mua</button></div></section>'), out);
  assert.equal(out.match(/<style>/g).length, 2);
  assert.ok(out.lastIndexOf('<style>') < out.indexOf('<div'));
  assert.ok(out.includes('.b{color:red}') && out.includes('.r{}'));
  const loop = { x: { name: 'X', html: '<div data-component="y"></div>' }, y: { name: 'Y', html: '<i data-component="x">z</i>' } };
  assert.equal(typeof D.expand('<div data-component="x"></div>', loop), 'string');
});

test('design: the panel deletes a component', async () => {
  const { t, sent } = editor();
  button(t, 'Thành phần').fire('click');
  let del = null;
  walk(t.find('dz-kpanel'), (n) => { if (!del && n.tagName === 'BUTTON' && /^Xoá /.test(n.attrs?.['aria-label'] || '')) del = n; });
  assert.ok(del, 'no delete button');
  del.fire('click');
  await t.tick(10);
  assert.deepEqual(sent.shift(), [{ op: 'delete', coll: 'components', id: 'btn' }]);
});
