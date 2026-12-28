import { test } from 'node:test';
import assert from 'node:assert/strict';
import { docPage, El, EDITOR, VIEWER } from './testdata/docpage.mjs';

const json = (v) => JSON.parse(JSON.stringify(v));
const eq = (a, b, ...m) => assert.deepEqual(json(a), b, ...m);
const head = (level, t, more = {}) => ({ type: 'heading', level, runs: [{ t }], ...more });
const para = (...runs) => ({ type: 'paragraph', runs: runs.map((r) => (typeof r === 'string' ? { t: r } : r)) });
const rule = { type: 'divider' };
const listed = (blocks) => Object.entries(blocks).map(([id, b]) => ({ id, ...b }));

const lib = (() => {
  const p = docPage();
  p.run('slides@1.js');
  p.run('doc-present@1.js');
  return p.window.DocPresent;
})();
const slides = (blocks) => lib.compose(listed(blocks)).reduce((out, x) => { if (x.fresh && out.length) out.push([]); (out.at(-1) || (out.push([]), out.at(-1))).push(x.id); return out; }, []);

test('a new slide starts at headings of level 1 and 2 and at dividers, never an empty one', () => {
  eq(slides({ a: para('mở'), b: head(1, 'Một'), c: para('x'), d: head(3, 'nhỏ'), e: head(2, 'Hai'), f: rule, g: para('y') }), [['a'], ['b', 'c', 'd'], ['e'], ['g']]);
  eq(slides({ a: rule, b: rule, c: head(1, 'Một'), d: rule, e: head(2, 'Hai'), f: para(' '), g: rule, h: para('') }), [['c'], ['e']]);
  eq(slides({ a: para('x'), b: head(1, ''), c: para('y') }), [['a'], ['c']]);
  eq(slides({}), []);
});

test('a numbered item has the number it has in the document, blank ones count', () => {
  const item = (t) => ({ type: 'number', runs: t ? [{ t }] : [] });
  eq(lib.compose(listed({ a: item('một'), b: item(''), c: item('hai'), d: para('x'), e: item('ba') })).map((x) => x.num), [1, 3, 0, 1]);
});

test('what a slide is made of holds no person, no day and no suggestion', () => {
  const [x] = lib.compose(listed({ a: { type: 'check', who: 7, due: '2027-01-02', checked: 1, runs: [{ t: 'Gọi' }, { t: ' thêm', s: 's1', k: '+', u: 7 }, { t: ' cũ', s: 's1', k: '-', u: 7 }] } }));
  eq(x.b, { id: 'a', type: 'check', checked: 1, runs: [{ t: 'Gọi cũ' }] });
  eq(lib.compose(listed({ a: para({ t: 'mới', s: 's1', k: '+' }) })), []);
});

test('the place is a block, not a number', () => {
  const spans = [['a', 0, 0], ['b', 1, 3], ['c', 3, 3], ['d', 4, 4]];
  eq(lib.anchorAt(spans, 0), { id: 'a', part: 0 });
  eq(lib.anchorAt(spans, 1), { id: 'b', part: 0 });
  eq(lib.anchorAt(spans, 2), { id: 'b', part: 1 });
  eq(lib.anchorAt(spans, 3), { id: 'c', part: 0 }, 'a block that starts here says more than the end of a long one');
  const order = ['a', 'b', 'c', 'd'];
  assert.equal(lib.placeOf({ id: 'c', part: 0 }, order, [['x', 0, 0], ['a', 1, 1], ['b', 2, 2], ['c', 3, 3]]), 3);
  assert.equal(lib.placeOf({ id: 'b', part: 2 }, order, [['a', 0, 0], ['b', 1, 2], ['c', 2, 2]]), 2, 'a block that became shorter');
  assert.equal(lib.placeOf({ id: 'b', part: 0 }, order, [['a', 0, 0], ['d', 1, 1]]), 1, 'the next one that is left');
  assert.equal(lib.placeOf({ id: 'd', part: 0 }, order, [['a', 0, 0], ['b', 1, 1]]), 1, 'or the one before');
  assert.equal(lib.placeOf(null, [], []), 0);
});

async function open(blocks, me = EDITOR, { start = true, popup = null, coarse = false, extra, fetch } = {}) {
  const p = docPage({ missing: ['doc-code@1.js', 'page-embed@1.js'], media: (q) => coarse && q.includes('coarse'), ...(fetch ? { fetch } : {}) });
  p.context.MutationObserver = class { observe() {} disconnect() {} };
  p.tall = {};
  Object.defineProperties(El.prototype, { clientWidth: { configurable: true, get: () => 1920 }, clientHeight: { configurable: true, get: () => 1080 } });
  El.prototype.getClientRects = function () {
    const all = this.parentNode?.children || [];
    let col = -1;
    for (const el of all) {
      if (col < 0 || el.classList.contains('dp-new') || p.top?.includes(el.dataset.id)) col++;
      const last = col + (p.tall[el.dataset.id] || 0);
      if (el === this) return Array.from({ length: last - col + 1 }, (_, i) => ({ left: (col + i) * 1920, width: 1600, height: 40 }));
      col = last;
    }
    return [];
  };
  p.window.open = (url, name, look) => { p.opened = { url, name, look }; return popup; };
  p.context.scrollTo = () => {};
  p.doc.documentElement = {};
  p.window.DocDraft = { mount: (o) => { p.draft = o; return {}; } };
  p.hello(blocks, me, extra);
  await p.tick(50);
  p.btn = () => p.root.querySelectorAll('.dc-side button').find((b) => b.getAttribute('aria-label') === 'Trình chiếu');
  p.deck = () => p.root.querySelector('.dp');
  p.count = () => p.deck().querySelector('.dp-count').textContent;
  p.key = (key, more = {}) => {
    const e = { key, target: p.doc.activeElement, stopped: false, prevented: false, preventDefault() { this.prevented = true; }, stopPropagation() { this.stopped = true; }, ...more };
    p.emit('keydown', e);
    return e;
  };
  p.here = () => p.deck().querySelectorAll('.dp-block').filter((n) => !n.inert).map((n) => n.dataset.id);
  p.press = (label) => p.deck().querySelectorAll('button').find((b) => b.getAttribute('aria-label') === label).click();
  if (start) {
    p.btn().click();
    await p.tick(20);
    for (const l of p.head.querySelectorAll('link')) l.onload?.({});
    await p.tick(100);
  }
  return p;
}
const DECK = { a: head(1, 'Một'), b: para('chữ một'), c: head(2, 'Hai'), d: para('chữ hai'), e: head(1, 'Ba') };

test('nothing but a button is there until it is pressed', async () => {
  const p = await open(DECK, VIEWER, { start: false });
  assert.equal(p.btn().hidden, false);
  assert.ok(!p.loads.some((f) => /present|slides/.test(f)));
  assert.equal(p.deck(), null);
  const empty = await open({}, EDITOR, { start: false });
  assert.equal(empty.btn().hidden, true);
});

test('the keys, the buttons and the counter move through the slides, and no edit is sent', async () => {
  const p = await open(DECK);
  assert.equal(p.count(), '1 / 3');
  eq(p.here(), ['a', 'b']);
  for (const [key, want] of [['ArrowRight', '2 / 3'], [' ', '3 / 3'], ['ArrowRight', '3 / 3'], ['Home', '1 / 3'], ['End', '3 / 3'], ['ArrowLeft', '2 / 3'], ['ArrowDown', '3 / 3'], ['ArrowUp', '2 / 3']]) {
    const e = p.key(key);
    assert.equal(p.count(), want, key);
    assert.ok(e.prevented && e.stopped);
  }
  p.press('Slide trước');
  assert.equal(p.count(), '1 / 3');
  p.press('Slide sau');
  assert.equal(p.count(), '2 / 3');
  assert.match(p.deck().querySelector('.dp-say').textContent, /2 \/ 3.*Hai/);
  p.key('Escape');
  assert.equal(p.deck(), null);
  assert.equal(p.doc.activeElement, p.btn());
  assert.equal(p.key('ArrowRight').prevented, false);
  assert.equal(p.posted().length, 0);
});

test('Ctrl+F does not open the find bar behind the slides', async () => {
  const p = await open(DECK), e = p.key('f', { ctrlKey: true });
  assert.ok(e.stopped);
  assert.ok(!e.prevented);
  assert.equal(p.count(), '1 / 3');
});

test('live edits show and the speaker stays on the same content', async () => {
  const p = await open(DECK);
  p.key('ArrowRight');
  const kept = p.deck().querySelectorAll('.dp-block').find((n) => n.dataset.id === 'd'), said = p.deck().querySelector('.dp-say').textContent;
  p.batch([{ op: 'set', coll: 'blocks', id: 'n', data: { at: 'a00', ...head(1, 'Mới') } }]);
  await p.tick(100);
  assert.equal(p.count(), '3 / 4');
  eq(p.here(), ['c', 'd']);
  assert.equal(p.deck().querySelectorAll('.dp-block').find((n) => n.dataset.id === 'd'), kept, 'an unchanged block keeps its element');
  assert.equal(p.deck().querySelector('.dp-say').textContent, said, 'somebody else typing is not read out');
  p.batch([{ op: 'patch', coll: 'blocks', id: 'd', fields: { runs: [{ t: 'đổi rồi' }] } }]);
  await p.tick(100);
  assert.match(p.deck().textContent, /đổi rồi/);
  p.batch([{ op: 'delete', coll: 'blocks', id: 'a' }, { op: 'delete', coll: 'blocks', id: 'n' }]);
  await p.tick(100);
  eq(p.here(), ['c', 'd']);
  assert.equal(p.count(), '2 / 3');
  p.batch([{ op: 'delete', coll: 'blocks', id: 'c' }]);
  await p.tick(100);
  eq(p.here(), ['b', 'd'], 'without its heading the text joins the slide before');
  assert.equal(p.posted().length, 0);
});

test('a block over several slides is walked through and a change before it keeps the part', async () => {
  const p = await open(DECK);
  p.tall.b = 2;
  p.emit('resize', {});
  p.batch([{ op: 'patch', coll: 'blocks', id: 'b', fields: { runs: [{ t: 'rất dài' }] } }]);
  await p.tick(100);
  assert.equal(p.count(), '1 / 5');
  p.key('ArrowRight');
  p.key('ArrowRight');
  eq(p.here(), ['b']);
  p.batch([{ op: 'set', coll: 'blocks', id: 'n', data: { at: 'a00', ...head(1, 'Mới') } }]);
  await p.tick(100);
  assert.equal(p.count(), '4 / 6');
  eq(p.here(), ['b']);
});

const SECRET = {
  a: head(1, 'Một', { fold: 'closed' }), b: { type: 'check', who: 7, due: '2027-01-02', runs: [{ t: 'Gọi' }] },
  c: { type: 'paragraph', runs: [{ t: 'giữ' }, { t: 'THÊM', s: 's1', k: '+', u: 7, by: 'Bình' }] }, d: { type: 'table', rows: [[[{ t: 'Cột' }]], [[{ t: 'ô' }]]] }, e: head(2, 'Hai'),
};
test('no comment, suggestion, task name or editing control is on a slide or in the presenter window', async () => {
  const sent = [], popup = { closed: false, close() { this.closed = true; } };
  const p = docHas(await open(SECRET, EDITOR, { popup, extra: { snapshot: [...Object.entries(SECRET).map(([id, data], i) => ({ coll: 'blocks', id, data: { at: 'a' + i, ...data } })),
    { coll: 'comments', id: 'k1', data: { block: 'a', text: 'BÌNH LUẬN', by: 'Bình', uid: 7, at: 1 } }] } }));
  p.emit('message', { source: p.window.parent, data: { k: 'people', list: [{ id: 7, name: 'Bình', token: '@binh' }] } });
  await p.tick(100);
  let page = '';
  p.context.URL.createObjectURL = (b) => { page = b; return 'blob:x'; };
  p.press('Màn hình người nói');
  const key = /"key":"([^"]+)"/.exec(await page.text())[1];
  assert.doesNotMatch(await page.text(), /Gọi|giữ/, 'the window starts without content');
  p.emit('message', { source: {}, data: { k: 'present', key }, ports: [{ postMessage: () => assert.fail('a stranger got the slides') }] });
  p.emit('message', { source: popup, data: { k: 'present', key: 'sai' }, ports: [{ postMessage: () => assert.fail('no key, no slides') }] });
  const port = { postMessage: (m) => sent.push(m) };
  p.emit('message', { source: popup, data: { k: 'present', key }, ports: [port] });
  await p.tick(100);
  assert.equal(sent.at(-1).count, '1 / 2');
  for (const text of [p.deck().textContent, JSON.stringify(sent)]) {
    assert.match(text, /Gọi/);
    assert.doesNotMatch(text, /THÊM|Bình|BÌNH LUẬN|02\/01|contenteditable/);
  }
  assert.equal(p.deck().querySelectorAll('[contenteditable=true]').length, 0);
  port.onmessage({ data: 'next' });
  assert.equal(p.count(), '2 / 2');
  port.onmessage({ data: 'constructor' });
  port.onmessage({ data: { act: 'next' } });
  assert.equal(p.count(), '2 / 2');
  p.key('Escape');
  assert.equal(popup.closed, true);
  assert.equal(p.posted().length, 0);
});
function docHas(p) {
  Object.defineProperty(El.prototype, 'outerHTML', { configurable: true, get() { return `<${this.nodeName} ${Object.entries(this.attrs).map((a) => a.join('=')).join(' ')}>` + this.childNodes.map((n) => n.outerHTML ?? n.textContent).join(''); } });
  El.prototype.cloneNode = function () {
    const n = Object.assign(new El(this.nodeName), { ownerDocument: this.ownerDocument, attrs: { ...this.attrs }, dataset: { ...this.dataset } });
    n.className = this.className;
    n.append(...this.childNodes.map((c) => (c.cloneNode ? c.cloneNode() : c.textContent)));
    return n;
  };
  return p;
}

test('a window that is refused, or never answers, puts the next slide and the clock into the page', async () => {
  for (const popup of [null, { closed: false, close() { this.closed = true; } }]) {
    const p = docHas(await open(DECK, EDITOR, { popup }));
    p.press('Màn hình người nói');
    await p.tick(4000);
    const side = p.deck().querySelector('.dp-side');
    assert.ok(side);
    assert.match(side.querySelector('.dp-next').textContent, /Hai/);
    assert.match(side.querySelector('.dp-clock').textContent, /\d/);
    if (popup) assert.equal(popup.closed, true);
    p.press('Màn hình người nói');
    assert.equal(p.deck().querySelector('.dp-side'), null);
  }
  const phone = docHas(await open(DECK, EDITOR, { coarse: true }));
  phone.press('Màn hình người nói');
  assert.equal(phone.opened, undefined);
  assert.ok(phone.deck().querySelector('.dp-side'));
});

test('a private draft cannot be presented, and entering one ends the presentation', async () => {
  const p = await open(DECK, { ...EDITOR, canDraft: true });
  assert.ok(p.deck());
  p.draft.enter();
  p.hello({ a: head(1, 'BẢN NHÁP') });
  await p.tick(100);
  assert.equal(p.deck(), null);
  assert.equal(p.btn().hidden, true);
});

test('a tap on either side and a swipe move, a link and a mouse drag do not', async () => {
  const p = await open(DECK), stage = p.deck().querySelector('.dp-stage');
  const touch = (from, to, more = {}) => { stage.fire('pointerdown', { clientX: from, clientY: 10, isPrimary: true, button: 0, pointerType: 'touch', ...more }); stage.fire('pointerup', { clientX: to, clientY: 10, isPrimary: true, button: 0, pointerType: 'touch', ...more }); };
  touch(700, 700);
  assert.equal(p.count(), '2 / 3');
  touch(100, 100);
  assert.equal(p.count(), '1 / 3');
  touch(700, 500);
  assert.equal(p.count(), '2 / 3');
  touch(500, 700);
  assert.equal(p.count(), '1 / 3');
  touch(700, 500, { pointerType: 'mouse' });
  assert.equal(p.count(), '1 / 3');
  stage.fire('pointerdown', { clientX: 700, clientY: 10, isPrimary: true, button: 0 });
  stage.fire('pointercancel', {});
  stage.fire('pointerup', { clientX: 700, clientY: 10, isPrimary: true, button: 0 });
  assert.equal(p.count(), '1 / 3');
});

test('opening again asks again for shared blocks, so what a reader lost is gone', async () => {
  const page = '0a1b2c3d-0000-4000-8000-00000000000a';
  let shared = { [page + '#b1']: { state: 'ok', title: 'Nguồn', blocks: [{ id: 'b1', type: 'paragraph', runs: [{ t: 'BÍ MẬT' }] }] } };
  const fetch = async (url) => (String(url).endsWith('/computed') ? { ok: true, status: 200, json: async () => ({ origin: 'https://app.example.test', max: 20, shared }) } : new Promise(() => {}));
  const p = await open({ a: head(1, 'Một'), b: { type: 'embed', page, block: 'b1' } }, EDITOR, { fetch });
  await p.tick(300);
  assert.match(p.deck().textContent, /BÍ MẬT/);
  p.key('Escape');
  shared = {};
  p.btn().click();
  await p.tick(20);
  assert.doesNotMatch(p.deck().textContent, /BÍ MẬT/);
  await p.tick(300);
  assert.doesNotMatch(p.deck().textContent, /BÍ MẬT/);
  assert.match(p.deck().textContent, /Không hiển thị được/);
});

test('a document replaced as a whole keeps the number of the slide', async () => {
  const p = await open(DECK);
  p.key('ArrowRight');
  p.batch([...Object.keys(DECK).map((id) => ({ op: 'delete', coll: 'blocks', id })), ...['Bốn', 'Năm', 'Sáu'].map((t, i) => ({ op: 'set', coll: 'blocks', id: 'n' + i, data: { at: 'b' + i, ...head(1, t) } }))]);
  await p.tick(100);
  assert.equal(p.count(), '2 / 3');
  eq(p.here(), ['n1']);
});

test('the presenter window gets the look as text, once, and again when it changes', async () => {
  const sent = [], popup = { closed: false, close() {} }, links = [{ href: 'http://localhost/r/doc@1.css' }];
  const p = docHas(await open(DECK, EDITOR, { popup, fetch: async (url) => ({ ok: true, status: 200, text: async () => 'css of ' + url, json: async () => ({}) }) }));
  p.doc.querySelectorAll = (sel) => (sel.startsWith('link') ? links : []);
  let page = '';
  p.context.URL.createObjectURL = (b) => { page = b; return 'blob:x'; };
  p.press('Màn hình người nói');
  const key = /"key":"([^"]+)"/.exec(await page.text())[1];
  p.emit('message', { source: popup, data: { k: 'present', key }, ports: [{ postMessage: (m) => sent.push(m) }] });
  await p.tick(100);
  eq(sent.filter((m) => m.css).map((m) => m.css), ['css of http://localhost/r/doc@1.css']);
  p.key('ArrowRight');
  assert.equal(sent.at(-1).css, undefined);
  links[0] = { href: 'http://localhost/r/doc@1.css?theme=dark' };
  p.key('ArrowRight');
  await p.tick(100);
  assert.equal(sent.at(-1).css, 'css of http://localhost/r/doc@1.css?theme=dark');
});

test('an embedded document on a slide leaves out from its first paint what slides never show', async () => {
  const secret = { a: { type: 'paragraph', runs: [{ t: 'giữ' }, { t: 'THÊM', s: 's1', k: '+', u: 7, by: 'Bình' }] } };
  for (const [hash, plain] of [['#embed', false], ['#embed&slides', true], ['#embed&chart=c1&slides', true], ['#slides', false]]) {
    const p = docPage({ hash });
    p.context.location.hash = hash;
    p.hello(secret, VIEWER);
    assert.equal(p.root.classList.contains('dc-plain'), plain, hash);
    assert.equal(/THÊM/.test(p.root.textContent), !plain, hash);
  }
});

test('the app is told when a presentation starts and ends', async () => {
  const told = [], p = await open(DECK, VIEWER, { start: false });
  p.window.parent = { postMessage: (m) => told.push(m) };
  const said = () => json(told.filter((m) => m.k === 'presenting'));
  p.btn().click();
  await p.tick(20);
  for (const l of p.head.querySelectorAll('link')) l.onload?.({});
  await p.tick(100);
  eq(said(), [{ k: 'presenting', on: true }]);
  p.key('Escape');
  eq(said(), [{ k: 'presenting', on: true }, { k: 'presenting', on: false }]);
});

test('a move right after a deletion uses the slides as they are now, from the presenter window too', async () => {
  const sent = [], popup = { closed: false, close() {} };
  const p = docHas(await open(DECK, EDITOR, { popup }));
  let page = '';
  p.context.URL.createObjectURL = (b) => { page = b; return 'blob:x'; };
  p.batch([{ op: 'delete', coll: 'blocks', id: 'b' }]);
  p.key('ArrowRight');
  assert.equal(p.count(), '2 / 3');
  p.press('Màn hình người nói');
  const key = /"key":"([^"]+)"/.exec(await page.text())[1], port = { postMessage: (m) => sent.push(m) };
  p.batch([{ op: 'delete', coll: 'blocks', id: 'd' }]);
  p.emit('message', { source: popup, data: { k: 'present', key }, ports: [port] });
  p.batch([{ op: 'delete', coll: 'blocks', id: 'a' }]);
  port.onmessage({ data: 'last' });
  assert.equal(p.count(), '2 / 2');
  assert.equal(sent.at(-1).count, '2 / 2');
});

test('live edits reach a covered window, where no frame is drawn', async () => {
  const p = await open(DECK), draw = p.context.requestAnimationFrame;
  p.context.requestAnimationFrame = () => 1;
  p.batch([{ op: 'set', coll: 'blocks', id: 'n', data: { at: 'a00', ...head(1, 'Mới') } }]);
  p.doc.hidden = true;
  p.emitDoc('visibilitychange', {});
  await p.tick(50);
  assert.equal(p.count(), '1 / 4', 'an edit from just before');
  p.batch([{ op: 'delete', coll: 'blocks', id: 'n' }]);
  await p.tick(50);
  assert.equal(p.count(), '1 / 3');
  p.context.requestAnimationFrame = draw;
});

test('the slideshow is loaded ahead, before the address of its files ends', async () => {
  const asked = [], p = await open(DECK, VIEWER, { start: false, fetch: async (url) => { asked.push(String(url)); return { ok: true, status: 200, text: async () => 'css', json: async () => ({}) }; } });
  p.doc.querySelectorAll = (sel) => (sel.startsWith('link') ? p.head.querySelectorAll('link').filter((l) => l.rel === 'stylesheet') : []);
  await p.tick(9 * 60000);
  assert.ok(!p.loads.includes('doc-present@1.js'));
  await p.tick(2 * 60000);
  for (const l of p.head.querySelectorAll('link')) l.onload?.({});
  await p.tick(100);
  assert.ok(p.loads.includes('doc-present@1.js'));
  assert.ok(asked.some((u) => u.endsWith('doc-present@1.css')), 'the look for the presenter window too');
  assert.equal(p.deck(), null);
  p.btn().click();
  await p.tick(20);
  assert.equal(p.count(), '1 / 3');
});

test('a second try after a failed load adds no second stylesheet', async () => {
  const p = await open(DECK, VIEWER, { start: false }), before = p.head.insertBefore;
  p.head.insertBefore = function (n, ref) {
    if (!String(n.src).includes('doc-present@1.js')) return before.call(this, n, ref);
    p.context.setTimeout(() => n.onerror?.({}), 1);
    return n;
  };
  const styles = () => p.head.querySelectorAll('link').filter((l) => String(l.href).includes('doc-present')).length;
  p.btn().click();
  for (const l of p.head.querySelectorAll('link')) l.onload?.({});
  await p.tick(50);
  assert.equal(p.deck(), null);
  p.head.insertBefore = before;
  p.btn().click();
  await p.tick(50);
  assert.equal(styles(), 1);
  assert.ok(p.deck());
});

test('an embedded page has its room before it is loaded, and goes with the access', async () => {
  const page = '0a1b2c3d-0000-4000-8000-00000000000a';
  const p = await open({ a: head(1, 'Một'), b: head(1, 'Hai'), c: head(1, 'Ba'), d: { type: 'embed', page } });
  const mounts = [], room = () => p.deck().querySelectorAll('.dc-embed').at(-1);
  p.window.PageEmbed = { mount: (el, o) => mounts.push(o) };
  assert.ok(room().classList.contains('pe-box'));
  p.key('ArrowRight');
  eq(mounts, [{ page, chart: '', member: true, slides: true }]);
  p.hello({ a: head(1, 'Một'), b: head(1, 'Hai'), c: head(1, 'Ba'), d: { type: 'embed', page } }, VIEWER);
  await p.tick(50);
  assert.equal(mounts.filter((m) => m.member === false).length > 0, true);
});

test('printing waits for the embedded pages, but not for ever', async () => {
  const page = '0a1b2c3d-0000-4000-8000-00000000000a', p = await open({ a: head(1, 'Một'), b: head(1, 'Hai'), c: head(1, 'Ba'), d: { type: 'embed', page } });
  let printed = 0, loaded;
  p.window.print = () => printed++;
  p.window.PageEmbed = { mount: () => new Promise((ok) => { loaded = ok; }) };
  p.press('In các slide');
  await p.tick(100);
  assert.equal(printed, 0);
  loaded();
  await p.tick(100);
  assert.equal(printed, 1);
  p.batch([{ op: 'patch', coll: 'blocks', id: 'd', fields: { chart: 'c1' } }]);
  await p.tick(50);
  p.press('In các slide');
  await p.tick(4000);
  assert.equal(printed, 2);
});

test('the presenter window gets only the blocks its two slides need', async () => {
  const sent = [], popup = { closed: false, close() {} };
  const p = docHas(await open(Object.fromEntries(['a', 'b', 'c', 'd', 'e', 'f'].map((id) => [id, para('chữ ' + id)])), EDITOR, { popup }));
  p.top = ['c', 'e'];
  let page = '';
  p.context.URL.createObjectURL = (b) => { page = b; return 'blob:x'; };
  p.batch([{ op: 'patch', coll: 'blocks', id: 'a', fields: { runs: [{ t: 'chữ aa' }] } }]);
  await p.tick(50);
  p.press('Màn hình người nói');
  const key = /"key":"([^"]+)"/.exec(await page.text())[1];
  p.emit('message', { source: popup, data: { k: 'present', key }, ports: [{ postMessage: (m) => sent.push(m) }] });
  p.key('ArrowRight');
  const { now, next, count } = sent.filter((m) => m.count).at(-1);
  assert.equal(count, '2 / 3');
  assert.match(now, /chữ c.*chữ d/s);
  assert.doesNotMatch(now, /chữ aa|chữ b|chữ e/);
  assert.match(next, /chữ e.*chữ f/s);
  assert.doesNotMatch(next, /chữ c|chữ d/);
});

test('one missing stylesheet does not take the look from the presenter window', async () => {
  const sent = [], popup = { closed: false, close() {} }, links = ['doc@1.css', 'text-find@1.css'].map((f) => ({ href: 'http://localhost/r/' + f }));
  const p = docHas(await open(DECK, EDITOR, { popup, fetch: async (url) => ({ ok: !String(url).includes('find'), status: 403, text: async () => 'css of ' + url, json: async () => ({}) }) }));
  p.doc.querySelectorAll = (sel) => (sel.startsWith('link') ? links : []);
  let page = '';
  p.context.URL.createObjectURL = (b) => { page = b; return 'blob:x'; };
  p.press('Màn hình người nói');
  const key = /"key":"([^"]+)"/.exec(await page.text())[1];
  p.emit('message', { source: popup, data: { k: 'present', key }, ports: [{ postMessage: (m) => sent.push(m) }] });
  await p.tick(100);
  assert.match(sent.find((m) => m.css)?.css || '', /css of http:\/\/localhost\/r\/doc@1\.css/);
});

test('the text of a table is sized by its longest row', async () => {
  const cells = (n) => Array.from({ length: n }, () => [{ t: 'x' }]);
  const p = await open({ a: { type: 'table', rows: [cells(1), cells(12), cells(3)] } });
  assert.equal(p.deck().querySelector('.dc-grid').style.fontSize, '0.5em');
});

test('leaving the slides leaves full screen only when they entered it', async () => {
  for (const before of [false, true]) {
    const p = await open(DECK, EDITOR, { start: false });
    p.doc.fullscreenElement = before ? {} : null;
    p.doc.documentElement.requestFullscreen = async () => { p.doc.fullscreenElement = {}; };
    p.doc.exitFullscreen = async () => { p.doc.fullscreenElement = null; };
    p.btn().click();
    await p.tick(20);
    for (const l of p.head.querySelectorAll('link')) l.onload?.({});
    await p.tick(100);
    assert.ok(p.doc.fullscreenElement);
    p.key('Escape');
    assert.equal(Boolean(p.doc.fullscreenElement), before);
  }
});
