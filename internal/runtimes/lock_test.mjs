import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { boot } from './testdata/fakedom.mjs';
import { CORE } from './testdata/whiteboard.mjs';
import { docPage, EDITOR } from './testdata/docpage.mjs';

const read = (f) => readFileSync(new URL('./files/' + f, import.meta.url), 'utf8');
const LIVE = [read('unsent@1.js'), read('live@1.js')];
const ME = { id: 1, name: 'An', canEdit: true, client: 'c1' }, LOCKED = { ...ME, canEdit: false, locked: true };
const refusal = (locked) => ({ ok: false, status: 409, json: async () => ({ error: 'trang đã chốt', refused: ['n1'], locked }) });

function watch(e) {
  const gave = [], real = e.window.Unsent.collect;
  e.window.Unsent.give = (lost) => { const r = real(lost); gave.push(r.text); return r.text !== ''; };
  return gave;
}

function connected(opts = {}, env = {}) {
  const e = boot(LIVE, 'x', env), gave = watch(e), ev = { gone: 0, notices: [], locking: 0 };
  const c = e.window.Live.connect({ base: '/t/p', onGone: () => ev.gone++, onNotice: (m) => ev.notices.push(m), onLocking: () => { ev.locking++; opts.locking?.(); } });
  const hello = (me, more = {}) => e.streams.at(-1).emit('hello', { seq: 3, me, liveToken: 'tok', snapshot: [{ coll: 'cards', id: 'k', data: { title: 'cũ' } }], ...more });
  hello(ME);
  return { ...e, c, gave, ev, hello };
}
const card = (title) => ({ op: 'patch', coll: 'cards', id: 'k', fields: { title } });
const note = (text) => ({ op: 'set', coll: 'comments', id: 'n', data: { block: 'b', text } });

test('lock: a tab that learns of the lock from its stream gives unsent words back and is read-only', async () => {
  const p = connected(), sent = p.c.send([card('mới')]);
  p.hello(LOCKED);
  assert.deepEqual(p.gave, ['mới']);
  assert.equal(p.c.me.canEdit, false);
  assert.equal(p.c.state.cards.k.title, 'cũ');
  assert.equal(p.ev.gone, 1);
  assert.deepEqual(p.ev.notices, []);
  assert.equal((await sent).ok, false);
  assert.match((await p.c.send([card('nữa')])).error, /đã chốt/);
  p.hello(LOCKED);
  assert.equal(p.gave.length, 1, 'a reconnect of a locked page says nothing');
});

test('lock: a refused write gives its words back, makes the tab read-only and asks for a fresh hello', async () => {
  const p = connected({}, { fetch: async () => refusal(true) });
  p.c.send([card('mới')]);
  await p.tick(200);
  assert.deepEqual(p.gave, ['mới']);
  assert.equal(p.c.me.canEdit, false);
  assert.equal(p.c.outbox.pending, 0);
  assert.equal(p.streams.length, 2);
  p.hello(LOCKED);
  assert.equal(p.gave.length, 1);
  p.hello(ME);
  p.c.send([card('sau khi mở chốt')]);
  assert.equal(p.c.outbox.pending, 1, 'unlocking makes it editable again');
});

test('lock: another refusal of the server is not a lock', async () => {
  const p = connected({}, { fetch: async () => refusal(undefined) });
  p.c.send([card('mới')]);
  await p.tick(200);
  assert.deepEqual(p.gave, []);
  assert.equal(p.c.me.canEdit, true);
});

test('lock: words still held by an editor are asked for while the tab may still write', () => {
  let c;
  const p = connected({ locking: () => c.send([card('đang gõ')]) });
  c = p.c;
  p.hello(LOCKED);
  assert.equal(p.ev.locking, 1);
  assert.deepEqual(p.gave, ['đang gõ']);
});

test('lock: an edit the server took before the lock is not given back', () => {
  const p = connected(), op = { ...card('kịp lưu'), op_id: 'o1' };
  p.c.send([op]);
  p.hello(LOCKED, { applied: ['o1'], snapshot: [{ coll: 'cards', id: 'k', data: { title: 'kịp lưu' } }] });
  assert.deepEqual(p.gave.filter(Boolean), []);
});

test('lock: comments go on where viewers write them, and come back as text where they do not', async () => {
  const p = connected();
  p.c.send([card('mới'), note('còn gửi')]);
  p.hello({ ...LOCKED, canComment: true });
  assert.deepEqual(p.gave, ['mới']);
  await p.tick(200);
  const posts = p.posts.filter((x) => x.url.endsWith('/ops')).map((x) => JSON.parse(x.init.body).ops.map((o) => o.coll));
  assert.deepEqual(posts, [['comments']]);
  p.c.send([note('nữa')]);
  assert.equal(p.c.outbox.pending > 0, true);
  assert.equal((await p.c.send([card('x')])).ok, false);

  const q = connected();
  q.c.send([note('mất')]);
  q.hello(LOCKED);
  assert.deepEqual(q.gave, ['mất']);
});

test('lock: losing access altogether still ends a tab that could only comment', async () => {
  const p = connected({}, { fetch: async () => ({ ok: false, status: 403, json: async () => ({}) }) });
  p.hello({ ...LOCKED, canComment: true });
  p.c.send([note('a')]);
  await p.tick(200);
  p.hello({ ...LOCKED, canComment: true });
  await p.tick(200);
  assert.equal(p.c.outbox.pending, 0);
  assert.equal((await p.c.send([note('b')])).ok, false);
});

test('lock: without the words module the tab says that changes were not saved', () => {
  const e = boot([read('live@1.js')], 'x', {}), notices = [];
  const c = e.window.Live.connect({ base: '/t/p', onNotice: (m) => notices.push(m) });
  const hello = (me) => e.streams[0].emit('hello', { seq: 3, me, liveToken: 'tok', snapshot: [] });
  hello(ME);
  c.send([note('a')]);
  hello(LOCKED);
  assert.match(notices.join(), /đã chốt.*chưa được lưu/);
});

function board(env = {}) {
  const e = boot([read('unsent@1.js'), CORE], 'board', env), gave = watch(e);
  const hello = (me) => e.streams.at(-1).emit('hello', { seq: 1, me, liveToken: 'tok', snapshot: [{ coll: 'meta', id: 'board', data: {} }, { coll: 'elements', id: 'n1', data: { type: 'note', x: 0, y: 0, w: 100, h: 100, text: 'cũ' } }] });
  let api;
  e.window.Whiteboard.register((a) => { api = a; });
  hello(ME);
  return { ...e, gave, hello, get api() { return api; } };
}
const edit = (b) => b.api.edit([{ op: 'patch', coll: 'elements', id: 'n1', fields: { text: 'ý mới' } }]);

test('lock: a whiteboard gives unsent words back when its stream or a refused write tells of the lock', async () => {
  const a = board();
  edit(a);
  a.hello(LOCKED);
  assert.deepEqual(a.gave, ['ý mới']);
  assert.equal(a.api.elements.n1.text, 'cũ');
  a.hello(ME);
  assert.equal(a.api.canEdit(), true);

  const b = board({ fetch: async (url) => (url.endsWith('/ops') ? refusal(true) : { ok: true, status: 200, json: async () => ({}) }) });
  edit(b);
  await b.tick(300);
  assert.deepEqual(b.gave, ['ý mới']);
  assert.equal(b.api.canEdit(), false);
  assert.equal(b.streams.length, 2);
});

test('lock: a form whose page or answer sheet is locked says it is closed for now', () => {
  const e = boot([...LIVE, read('sheet-engine@1.js'), read('form-edit@1.js'), read('form@1.js')], 'form', {});
  const snapshot = [{ coll: 'settings', id: 'form', data: { title: 'Khảo sát' } }, { coll: 'fields', id: 'f1', data: { at: 'a0', type: 'text', label: 'Họ tên' } }];
  const hello = (paused) => e.streams[0].emit('hello', { seq: 1, me: { id: 0, name: '', canEdit: false, client: 'p' }, snapshot, paused });
  hello(true);
  assert.match(e.find('fm-paused').textContent, /tạm đóng/);
  assert.equal(e.find('fm-submit')?.disabled ?? true, true);
  hello(undefined);
  assert.equal(e.find('fm-paused'), null);
});

test('lock: words typed a moment before the lock come back from a document, once', async () => {
  const p = docPage({ missing: ['doc-shared@1.js', 'page-embed@1.js'] });
  p.run('unsent@1.js');
  const gave = watch(p);
  p.hello({ a: { type: 'paragraph', runs: [{ t: 'cũ' }] } });
  await p.tick(500);
  const tx = p.block('a').querySelector('.dc-text');
  tx.focus();
  tx.childNodes[0].nodeValue = 'cũ và mới';
  tx.fire('input');
  p.hello({ a: { type: 'paragraph', runs: [{ t: 'cũ' }] } }, { ...EDITOR, canEdit: false, locked: true, canComment: true });
  await p.tick(500);
  assert.deepEqual(gave, ['cũ và mới']);
  assert.equal(p.block('a').querySelector('.dc-text').textContent, 'cũ');
  assert.equal(p.block('a').querySelector('.dc-text').contentEditable, 'false');
  assert.equal(p.posted().length, 0);
  p.block('a').querySelector('.dc-cbtn').click();
  const box = p.root.querySelector('.dc-ta');
  box.value = 'vẫn góp ý được';
  p.root.querySelector('.dc-send').fire('click');
  await p.tick(500);
  assert.deepEqual(p.posted().map((o) => [o.coll, o.data.text]), [['comments', 'vẫn góp ý được']]);
  p.hello({ a: { type: 'paragraph', runs: [{ t: 'cũ' }] } });
  await p.tick(500);
  assert.equal(p.block('a').querySelector('.dc-text').contentEditable, 'true');
});

test('lock: an owner who tries a paused form sees why it does not send', () => {
  const e = boot([...LIVE, read('sheet-engine@1.js'), read('form-edit@1.js'), read('form@1.js')], 'form', {});
  e.streams[0].emit('hello', { seq: 1, me: { ...ME, owner: true }, liveToken: 'tok', paused: true,
    snapshot: [{ coll: 'fields', id: 'f1', data: { at: 'a0', type: 'text', label: 'Họ tên' } }] });
  e.find('fm-tabs').children[1].click();
  assert.match(e.find('fm-paused').textContent, /tạm đóng/);
});

test('lock: a whiteboard gives back what is typed outside an element, such as a comment', () => {
  const b = board();
  b.context.document.activeElement = { tagName: 'TEXTAREA', value: 'góp ý dở' };
  b.hello(LOCKED);
  b.hello(LOCKED);
  assert.deepEqual(b.gave, ['góp ý dở']);
});

test('lock: words still typed inside an artboard are committed first and stay in the box to copy', async () => {
  const e = boot([...LIVE, read('design-edit@1.js'), read('design-comments@1.js'), read('design-text@1.js'), read('design@1.js')], 'design', { media: (q) => q.includes('fine') });
  const snapshot = [{ coll: 'artboards', id: 'a', seq: 1, data: { name: 'A', kind: 'web', x: 0, y: 0, w: 400, h: 300 } }, { coll: 'html', id: 'a', seq: 1, data: { html: '<p>cũ</p>' } }];
  const hello = (me) => e.streams[0].emit('hello', { seq: 1, me, liveToken: 'tok', snapshot }), D = e.window.__design, asked = [];
  hello(ME);
  D.openMode('focus', 'a');
  const all = (n) => [n, ...[...(n.children || [])].flatMap(all)], button = all(e.root).find((n) => n.tagName === 'BUTTON' && n.textContent === 'Sửa chữ');
  button.click();
  assert.equal(D.text.on, true);
  const frame = D.overFrame, win = frame.el.contentWindow = { postMessage: (m) => asked.push(m.k) };
  hello(LOCKED);
  assert.deepEqual(asked, ['commit']);
  assert.equal(D.overFrame, frame, 'the frame stays until it has answered');
  e.window.DesignCore.applyTextEdit = () => '<p>đang gõ</p>';
  e.emit('message', { source: win, data: { t: frame.tok, k: 'edit', path: [0], old: 'cũ', text: 'đang gõ' } });
  await e.tick(2000);
  const box = e.find('dz-tbox');
  assert.equal(box.hidden, false);
  assert.equal([...box.children].find((n) => n.tagName === 'TEXTAREA').value, 'đang gõ');
  assert.equal(D.text.on, false);
  assert.notEqual(D.overFrame, frame);
});

const SAY = { ...LOCKED, canComment: true };
const walk = (n) => [n, ...[...(n.children || [])].flatMap(walk)];
const shown = (root, f) => walk(root).filter((n) => { for (let p = n; p; p = p.parentNode) if (p.hidden) return false; return f(n); });
const byText = (root, text) => shown(root, (n) => n.tagName === 'BUTTON' && n.textContent === text);
const labelled = (root, label) => shown(root, (n) => n.attrs?.['aria-label'] === label);
const sentOps = (p) => p.posts.filter((x) => x.url.endsWith('/ops')).flatMap((x) => JSON.parse(x.init.body).ops);
const press = (n) => n.fire('click', { preventDefault() {}, stopPropagation() {}, target: n });

test('lock: a reworded comment is not sent from a locked page but given back', async () => {
  const p = connected(), reword = { op: 'patch', coll: 'comments', id: 'k', fields: { text: 'ý khác' } };
  p.c.send([reword, note('mới')]);
  p.hello(SAY);
  assert.deepEqual(p.gave, ['ý khác']);
  assert.equal((await p.c.send([reword])).ok, false);
  await p.tick(200);
  assert.deepEqual(sentOps(p).map((o) => o.op), ['set']);
});

function pinned(comments = {}, me = SAY, env) {
  const e = boot([read('unsent@1.js'), CORE, read('whiteboard-comments@1.js')], 'board', env), gave = watch(e);
  const els = { n1: { type: 'shape', kind: 'rect', x: 100, y: 100, w: 200, h: 100, text: 'cũ' } };
  const hello = (m) => e.streams.at(-1).emit('hello', { seq: 1, me: m, liveToken: 'tok', snapshot: [{ coll: 'meta', id: 'board', data: {} }, ...Object.entries(els).map(([id, data]) => ({ coll: 'elements', id, data })),
    ...Object.entries(comments).map(([id, data]) => ({ coll: 'comments', id, data }))] });
  hello(me);
  return { ...e, gave, hello, board: e.window.__wb.board };
}
const THREAD = { x: 5, y: 5, text: 'Xem lại', by: 'An', uid: 1, at: 100 };

test('lock: on a locked whiteboard editors pin, answer, close, delete and react, and nothing else', async () => {
  const b = pinned({ t1: THREAD });
  press(shown(b.root, (n) => n.cls.has('wb-cbtn'))[0]);
  press(byText(b.root, 'Bình luận mới')[0]);
  assert.equal(b.board.tool, 'comment');
  Object.assign(b.board.view, { x: 0, y: 0, z: 1 });
  const at = { pointerId: 1, pointerType: 'mouse', isPrimary: true, button: 0, target: { closest: () => null }, preventDefault() {}, clientX: 150, clientY: 125 };
  for (const type of ['pointerdown', 'pointerup']) b.root.fire(type, { ...at, type });
  const ta = b.find('wb-cinput');
  ta.value = 'chỗ này';
  press(byText(b.root, 'Gửi')[0]);
  press(shown(b.root, (n) => n.dataset?.id === 't1' && n.cls.has('wb-cpin'))[0]);
  assert.equal(byText(b.root, 'Sửa').length, 0, 'a sent comment is not reworded');
  ta.value = 'đồng ý';
  press(byText(b.root, 'Trả lời')[0]);
  press(byText(b.root, 'Xong')[0]);
  press(byText(b.root, 'Xoá')[0]);
  press(byText(b.root, 'Xoá thật?')[0]);
  await b.tick(500);
  const ops = sentOps(b);
  assert.deepEqual(new Set(ops.map((o) => o.coll)), new Set(['comments']));
  assert.deepEqual(ops.filter((o) => o.op === 'set').map((o) => o.data), [{ el: 'n1', x: 0.25, y: 0.25, text: 'chỗ này' }, { parent: 't1', text: 'đồng ý' }]);
  assert.deepEqual(ops.filter((o) => o.op === 'patch').map((o) => Object.keys(o.fields)).flat(), ['resolved', 'gone']);
  const sent = sentOps(b).length;
  b.window.Whiteboard.register((api) => {
    api.edit([{ op: 'patch', coll: 'elements', id: 'n1', fields: { text: 'x' } }]);
    api.edit([{ op: 'set', coll: 'votes', id: 'v', data: { n: 1 } }, { op: 'patch', coll: 'comments', id: 't1', fields: { resolved: null } }]);
    assert.equal(api.canEdit(), false);
  });
  await b.tick(500);
  assert.equal(sentOps(b).length, sent);
});

test('lock: a comment waiting to be sent from a whiteboard outlives the lock and a reconnect', async () => {
  const b = pinned({ t1: THREAD }, ME);
  b.window.Whiteboard.register((api) => api.edit([{ op: 'patch', coll: 'elements', id: 'n1', fields: { text: 'ý mới' } }, { op: 'set', coll: 'comments', id: 'k1', data: { parent: 't1', text: 'còn gửi' } }]));
  b.hello(SAY);
  b.hello(SAY);
  assert.deepEqual(b.gave, ['ý mới']);
  await b.tick(300);
  assert.deepEqual(sentOps(b).map((o) => o.coll), ['comments']);
});

test('lock: a refused whiteboard batch loses its content and sends its comments again', async () => {
  let tries = 0;
  const b = pinned({ t1: THREAD }, ME, { fetch: async (url) => (url.endsWith('/ops') && !tries++ ? refusal(true) : { ok: true, status: 200, json: async () => ({ seq: 2 }) }) });
  b.window.Whiteboard.register((api) => api.edit([{ op: 'patch', coll: 'elements', id: 'n1', fields: { text: 'ý mới' } }, { op: 'set', coll: 'comments', id: 'k1', data: { parent: 't1', text: 'còn gửi' } }]));
  await b.tick(300);
  b.hello(SAY);
  await b.tick(300);
  assert.deepEqual(b.gave, ['ý mới']);
  assert.deepEqual(sentOps(b).map((o) => o.coll), ['elements', 'comments', 'comments']);
});

test('lock: a comment being written on a whiteboard stays in its box', () => {
  const b = pinned({ t1: THREAD }, ME);
  press(shown(b.root, (n) => n.dataset?.id === 't1' && n.cls.has('wb-cpin'))[0]);
  const ta = b.find('wb-cinput');
  ta.value = 'đang viết';
  b.context.document.activeElement = ta;
  b.hello(SAY);
  assert.deepEqual(b.gave, []);
  assert.equal(b.find('wb-cinput').value, 'đang viết');
  assert.equal(byText(b.root, 'Trả lời').length, 1);
});

test('lock: losing access ends the comments of a locked whiteboard, and an embedded one has none', async () => {
  const b = pinned({ t1: THREAD }, SAY, { fetch: async () => ({ ok: false, status: 403, json: async () => ({}) }) });
  const say = () => b.window.Whiteboard.register((api) => api.edit([{ op: 'patch', coll: 'comments', id: 't1', fields: { resolved: 1 } }]));
  say();
  await b.tick(300);
  b.hello(SAY);
  await b.tick(300);
  const n = sentOps(b).length;
  say();
  await b.tick(300);
  assert.equal(sentOps(b).length, n);
  const embedded = pinned({ t1: THREAD }, SAY, { hash: '#embed' });
  embedded.window.Whiteboard.register((api) => api.edit([{ op: 'patch', coll: 'comments', id: 't1', fields: { resolved: 1 } }]));
  await embedded.tick(300);
  assert.equal(sentOps(embedded).length, 0);
});

test('lock: on a locked design editors go on commenting and the artboards stay as they are', async () => {
  const e = boot([...LIVE, read('design-edit@1.js'), read('design-comments@1.js'), read('design-text@1.js'), read('design@1.js')], 'design', { media: (q) => q.includes('fine') });
  const snapshot = [{ coll: 'artboards', id: 'a', seq: 1, data: { name: 'A', kind: 'web', x: 0, y: 0, w: 400, h: 300 } }, { coll: 'html', id: 'a', seq: 1, data: { html: '<p>cũ</p>' } },
    { coll: 'comments', id: 't1', seq: 1, data: { board: 'a', x: 0.5, y: 0.5, text: 'Xem lại', by: 'An', uid: 1, at: 100 } }];
  const hello = (me) => e.streams[0].emit('hello', { seq: 1, me, liveToken: 'tok', snapshot });
  hello(ME);
  press(byText(e.root, 'Bình luận · 1')[0]);
  hello(SAY);
  assert.equal(byText(e.root, 'Sửa').length, 0);
  const live = Object.getPrototypeOf(e.root);
  Object.defineProperty(live, 'isConnected', { configurable: true, get() { return this.tagName === 'TEXTAREA'; } });
  press(byText(e.root, 'Trả lời')[0]);
  const box = shown(e.root, (n) => n.tagName === 'TEXTAREA')[0];
  box.value = 'đồng ý';
  press(byText(e.root, 'Trả lời').at(-1));
  press(byText(e.root, 'Xong')[0]);
  press(byText(e.root, 'Xoá')[0]);
  press(byText(e.root, 'Xoá thật?')[0]);
  await e.tick(500);
  assert.deepEqual(sentOps(e).map((o) => [o.coll, Object.keys(o.fields || o.data).join()]), [['comments', 'board,parent,text'], ['comments', 'resolved,gone']]);
  assert.equal((await e.window.__design.live.send([{ op: 'patch', coll: 'artboards', id: 'a', fields: { name: 'B' } }])).ok, false);
  hello({ ...LOCKED });
  assert.equal(byText(e.root, 'Trả lời').length, 0, 'someone who may not comment is not offered it');
});

function panelPage(kind) {
  const srcs = { tasks: ['design-comments@1.js', 'sheet-engine@1.js', 'tasks-edit@1.js', 'tasks@1.js'], db: ['sheet-engine@1.js', 'doc-edit@1.js', 'db-edit@1.js', 'db-body@1.js', 'db-ui@1.js', 'db@1.js'] }[kind];
  const e = boot([...LIVE, ...srcs.map(read)], kind, {}), gave = watch(e);
  e.window.parent = { postMessage() {} };
  const snapshot = {
    tasks: [{ coll: 'columns', id: 'c', data: { title: 'Cần làm', at: 'a0' } }, { coll: 'cards', id: 'r', data: { column: 'c', title: 'Việc', at: 'a0' } }, { coll: 'comments', id: 't1', data: { card: 'r', text: 'Xem lại', by: 'An', uid: 1, at: 100 } }],
    db: [{ coll: 'rows', id: 'r', data: { title: 'Dòng', at: 'a0' } }, { coll: 'comments', id: 't1', data: { row: 'r', text: 'Xem lại', by: 'An', uid: 1, at: 100 } }],
  }[kind];
  const hello = (me) => e.streams[0].emit('hello', { seq: 1, me, liveToken: 'tok', snapshot });
  hello(ME);
  kind === 'tasks' ? e.window.TasksUI.openCard('r') : e.window.DbApp.ui.open('r');
  return { ...e, gave, hello, boxes: () => shown(e.root, (n) => n.tagName === 'TEXTAREA' && /Trả lời|Bình luận mới/.test(n.attrs['aria-label'] || '')) };
}

for (const kind of ['tasks', 'db']) {
  test(`lock: on a locked ${kind} page editors go on commenting, with the draft they had`, async () => {
    const p = panelPage(kind), box = p.boxes().at(-1);
    box.value = 'đang viết';
    box.fire('input', {});
    p.context.document.activeElement = box;
    p.root.contains = () => true;
    walk(p.root).forEach((n) => { n.contains = (x) => walk(n).includes(x); });
    p.hello(SAY);
    assert.deepEqual(p.gave, []);
    assert.equal(shown(p.root, (n) => n.tagName === 'INPUT' && /ptitle/.test(n.className)).length, 0, 'the title is read-only at once');
    const now = p.boxes().at(-1);
    assert.equal(now.value, 'đang viết');
    now.fire('keydown', { key: 'Enter', preventDefault() {} });
    await p.tick(300);
    assert.deepEqual(sentOps(p).map((o) => [o.coll, o.data.text]), [['comments', 'đang viết']]);
    assert.equal((await p.window[kind === 'tasks' ? 'TasksUI' : 'DbApp'].live.send([{ op: 'delete', coll: kind === 'tasks' ? 'cards' : 'rows', id: 'r' }])).ok, false);
    p.context.document.activeElement = null;
    p.hello(LOCKED);
    assert.equal(p.boxes().length, 0);
  });
}

test('lock: an editor closes any thread of a locked document, a reader only their own', () => {
  const p = docPage({ missing: ['doc-shared@1.js', 'page-embed@1.js'] });
  p.run('unsent@1.js');
  watch(p);
  const thread = { block: 'a', text: 'Xem lại', by: 'Bình', uid: 9, at: 100 }, say = { ...EDITOR, canEdit: false, locked: true, canComment: true };
  const offers = (me) => {
    p.hello({ a: { type: 'paragraph', runs: [{ t: 'cũ' }] } }, me);
    p.batch([{ op: 'set', coll: 'comments', id: 't1', data: thread }]);
    p.block('a').querySelector('.dc-cbtn').click();
    return [...p.root.querySelectorAll('.dc-link')].some((n) => n.textContent === 'Đã xong');
  };
  assert.equal(offers({ ...say, canDraft: true }), true);
  assert.equal(offers(say), false);
});

test('lock: every hello tells the page around the frame, a private draft does not', () => {
  const told = [], framed = (e) => Object.assign(e.context, { self: {}, parent: { postMessage: (m) => m.k === 'lock' && told.push(m.on) } });
  const e = boot(LIVE, 'x', {});
  framed(e);
  e.window.Live.connect({ base: '/t/p' });
  const say = (me) => e.streams.at(-1).emit('hello', { seq: 3, me, liveToken: 'tok', snapshot: [] });
  say(ME);
  say(LOCKED);
  e.window.Live.connect({ base: '/t/p', draft: true });
  say(LOCKED);
  assert.deepEqual(told, [false, true]);
  const b = boot([read('unsent@1.js'), CORE], 'board', {});
  framed(b);
  b.streams.at(-1).emit('hello', { seq: 1, me: LOCKED, liveToken: 'tok', snapshot: [] });
  assert.deepEqual(told, [false, true, true]);
});

const VIEWER = { ...ME, canEdit: false };
const denied = async (url) => (String(url).endsWith('/ops') ? { ok: false, status: 403, json: async () => ({}) } : { ok: true, status: 200, json: async () => ({}) });

test('rights: words that were not saved are given back when a tab may no longer edit', async () => {
  const p = connected(), sent = p.c.send([card('mới')]);
  p.hello(VIEWER);
  assert.deepEqual(p.gave, ['mới']);
  assert.deepEqual(p.ev.notices, []);
  assert.equal((await sent).ok, false);

  const q = connected({}, { fetch: denied });
  q.c.send([card('chữ cuối')]);
  await q.tick(200);
  q.hello(ME);
  await q.tick(200);
  assert.equal(q.c.me.canEdit, false);
  assert.deepEqual(q.gave, ['chữ cuối']);
});

test('rights: a whiteboard gives the words back too', async () => {
  const a = board();
  edit(a);
  a.hello(VIEWER);
  assert.deepEqual(a.gave, ['ý mới']);

  const b = board({ fetch: denied });
  edit(b);
  await b.tick(300);
  b.hello(ME);
  await b.tick(300);
  assert.equal(b.api.canEdit(), false);
  assert.deepEqual(b.gave, ['ý mới']);
});

test('rights: words still held by an editor are asked for before the tab turns read-only', async () => {
  for (const lose of [(p) => p.hello(VIEWER), async (p) => { p.c.send([card('trước')]); await p.tick(200); p.hello(ME); await p.tick(200); }]) {
    let c;
    const p = connected({ locking: () => c.send([card('đang gõ')]) }, { fetch: denied });
    c = p.c;
    await lose(p);
    assert.equal(c.me.canEdit, false);
    assert.equal(p.ev.locking, 1);
    assert.match(p.gave.join(), /đang gõ/);
  }
});
