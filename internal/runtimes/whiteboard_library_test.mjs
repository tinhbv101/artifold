import { test } from 'node:test';
import assert from 'node:assert/strict';
import { bootBoard, hello, walk, moduleSrc, plain, VIEWER } from './testdata/whiteboard.mjs';

const FLOW = ['terminator', 'process', 'decision', 'data', 'document', 'multi-document', 'predefined', 'manual-input', 'preparation', 'delay', 'connector', 'offpage', 'database', 'stored-data'].map((k) => 'flow.' + k);
const BPMN = ['event-start', 'event-intermediate', 'event-end', 'task', 'subprocess', 'gateway-exclusive', 'gateway-parallel', 'gateway-inclusive', 'data-object', 'data-store'].map((k) => 'bpmn.' + k);
const ORG = ['org.card', 'mind.topic-central', 'mind.topic'];
const ALL = [...FLOW, ...BPMN, ...ORG];
const grabApi = 'window.Whiteboard.register((api) => { window.api = api; });';
const key = (k, extra = {}) => ({ key: k, target: null, preventDefault() {}, ...extra });

function boardWith(elements, me, extra = []) {
  const env = bootBoard([moduleSrc('library'), ...extra, grabApi]);
  hello(env, elements, me);
  const api = env.window.api;
  api.setView({ x: 0, y: 0, z: 1 });
  return { env, api };
}

function byLabel(env, label) {
  let found = null;
  walk(env.root, (n) => { if (!found && n.attrs?.['aria-label'] === label) found = n; });
  return found;
}

function items(env) {
  const out = [];
  walk(env.find('wb-lib'), (n) => { if (n.cls?.has('wb-lib-item') && !n.hidden) out.push(n); });
  return out;
}

const shape = (kind, extra = {}) => ({ type: 'shape', kind, x: 0, y: 0, w: 100, h: 100, color: 'blue', text: 'Nhãn', ...extra });
const els = (env) => plain(env.board.state.elements || {});

test('library: every stencil kind draws its own outline with fill and stroke, for viewers too', () => {
  for (const me of [undefined, VIEWER]) {
    const { env } = boardWith(Object.fromEntries(ALL.map((k) => [k, shape(k)])), me);
    for (const k of ALL) {
      const n = env.board.nodes.get(k), svg = n.children[0], outline = svg.children[0];
      assert.equal(svg.tagName, 'SVG', k);
      assert.ok(outline.style.fill && outline.style.fill !== 'none', k);
      assert.ok(outline.style.stroke, k);
    }
    const marks = (k) => env.board.nodes.get(k).children[0].children.length;
    for (const k of ['flow.multi-document', 'flow.predefined', 'bpmn.event-intermediate', 'bpmn.subprocess', 'bpmn.gateway-exclusive', 'bpmn.gateway-parallel', 'bpmn.gateway-inclusive', 'bpmn.data-object']) assert.ok(marks(k) > 1, k);
    assert.notEqual(env.board.nodes.get('flow.decision').children[0].children[0].tagName, 'RECT');
  }
});

test('library: non-rectangular stencils hit inside their outline only', () => {
  const at = (kind, x, y) => {
    const { api } = boardWith({ s: shape(kind) });
    return api.hitTest(x, y);
  };
  for (const k of ALL) assert.equal(at(k, 50, 55), 's', k);
  for (const k of ['flow.decision', 'bpmn.gateway-exclusive', 'bpmn.gateway-parallel', 'bpmn.gateway-inclusive', 'flow.connector', 'bpmn.event-start', 'bpmn.event-end', 'mind.topic-central', 'flow.terminator', 'mind.topic']) {
    assert.equal(at(k, 3, 3), null, k);
  }
  assert.equal(at('flow.data', 2, 2), null);
  assert.equal(at('flow.manual-input', 3, 5), null);
  assert.equal(at('flow.offpage', 3, 97), null);
  assert.equal(at('flow.delay', 97, 3), null);
  assert.equal(at('flow.delay', 3, 3), 's');
  assert.equal(at('flow.preparation', 2, 50), 's');
  assert.equal(at('flow.preparation', 2, 2), null);
  assert.equal(at('flow.database', 2, 2), null);
  assert.equal(at('flow.process', 2, 2), 's');
});

test('library: event and gateway labels sit under the symbol; org card names its first line', () => {
  const { env } = boardWith({ g: shape('bpmn.gateway-exclusive'), c: shape('org.card', { text: 'An\nGiám đốc' }) });
  assert.ok(env.board.nodes.get('g').cls.has('wb-lib-below'));
  assert.ok(env.board.nodes.get('c').cls.has('wb-org-card'));
});

test('library: geometry never throws on odd sizes', () => {
  const all = {};
  for (const k of ALL) for (const [w, h] of [[0, 0], [1, 1], [-5, 'x'], [3000, 2]]) all[`${k}${w}${h}`] = shape(k, { w, h });
  const { env, api } = boardWith(all);
  assert.equal(env.board.nodes.size, Object.keys(all).length);
  for (const k of ALL) assert.equal(env.board.nodes.get(`${k}00`).cls.has('wb-unknown'), false, k);
  api.hitTest(0, 0);
  api.hitTest(1, 1);
});

test('library: the Thư viện button opens a panel grouped by category with a preview per item', () => {
  const { env } = boardWith({});
  const btn = byLabel(env, 'Thư viện'), panel = env.find('wb-lib');
  assert.ok(btn);
  assert.equal(panel.hidden, true);
  btn.fire('click');
  assert.equal(panel.hidden, false);
  assert.equal(env.board.tool, 'select');
  const heads = [];
  walk(panel, (n) => { if (n.cls?.has('wb-lib-cat') && !n.hidden) heads.push(n.textContent); });
  assert.deepEqual(heads, ['Lưu đồ', 'BPMN', 'Tổ chức & mind map']);
  const list = items(env);
  assert.deepEqual(list.map((b) => b.dataset.kind), ALL);
  assert.ok(list.every((b) => b.type === 'button' && b.attrs['aria-label']));
  assert.ok(list.every((b) => b.kids.some((c) => c.cls?.has('wb-lib-thumb'))));
  btn.fire('click');
  assert.equal(panel.hidden, true);
  btn.fire('click');
  env.emitDoc('keydown', key('Escape'));
  assert.equal(panel.hidden, true);
});

test('library: search matches Vietnamese without accents and English names', () => {
  const { env } = boardWith({});
  byLabel(env, 'Thư viện').fire('click');
  const search = byLabel(env, 'Tìm hình');
  const kinds = (q) => {
    search.value = q;
    search.fire('input');
    return items(env).map((b) => b.dataset.kind);
  };
  assert.deepEqual(kinds('quyet dinh'), ['flow.decision']);
  assert.deepEqual(kinds('Quyết'), ['flow.decision']);
  assert.deepEqual(kinds('decision'), ['flow.decision']);
  assert.ok(kinds('gateway').every((k) => k.startsWith('bpmn.gateway')));
  assert.equal(kinds('gateway').length, 3);
  assert.deepEqual(kinds('topic'), ['mind.topic-central', 'mind.topic']);
  assert.deepEqual(kinds('chu de nhanh'), ['mind.topic']);
  assert.deepEqual(kinds('zzz'), []);
  assert.equal(env.find('wb-lib-empty').hidden, false);
  assert.equal(kinds('').length, ALL.length);
});

test('library: a click places the stencil at the view centre, selected, as one undo step', () => {
  const { env, api } = boardWith({});
  byLabel(env, 'Thư viện').fire('click');
  const item = items(env).find((b) => b.dataset.kind === 'flow.decision');
  item.fire('click');
  const all = els(env), [id] = Object.keys(all);
  assert.equal(all[id].type, 'shape');
  assert.equal(all[id].kind, 'flow.decision');
  const c = api.toBoard(400, 300);
  assert.equal(all[id].x, Math.round(c.x - all[id].w / 2));
  assert.equal(all[id].y, Math.round(c.y - all[id].h / 2));
  assert.deepEqual(plain(api.selection), [id]);
  env.board.undo();
  assert.deepEqual(els(env), {});
});

test('library: dragging an item onto the board drops it at the pointer with a preview', () => {
  const { env, api } = boardWith({});
  api.setView({ x: 10, y: 20, z: 2 });
  byLabel(env, 'Thư viện').fire('click');
  const item = items(env).find((b) => b.dataset.kind === 'bpmn.task');
  const base = { pointerId: 1, pointerType: 'mouse', isPrimary: true, button: 0, preventDefault() {} };
  item.fire('pointerdown', { ...base, clientX: 20, clientY: 100 });
  env.emitDoc('pointermove', { ...base, clientX: 300, clientY: 220, target: env.root });
  assert.equal(api.tmpLayer.children.length, 1);
  env.emitDoc('pointerup', { ...base, clientX: 310, clientY: 220, target: env.root });
  assert.equal(api.tmpLayer.children.length, 0);
  const [el] = Object.values(els(env)), p = api.toBoard(310, 220);
  assert.equal(el.kind, 'bpmn.task');
  assert.deepEqual([el.x, el.y], [Math.round(p.x - el.w / 2), Math.round(p.y - el.h / 2)]);
  item.fire('click');
  assert.equal(Object.keys(els(env)).length, 1);
  item.fire('pointerdown', { ...base, clientX: 20, clientY: 100 });
  env.emitDoc('pointermove', { ...base, clientX: 300, clientY: 220, target: env.root });
  env.emitDoc('pointercancel', { ...base });
  assert.equal(api.tmpLayer.children.length, 0);
  env.emitDoc('pointerup', { ...base, clientX: 310, clientY: 220, target: env.root });
  assert.equal(Object.keys(els(env)).length, 1);
});

test('library: other modules add categories and items through api.library.add', () => {
  const stencils = `window.Whiteboard.register((api) => {
    api.library.add('Kiến trúc & mạng', [{ name: 'Máy chủ', en: 'server', el: { type: 'shape', kind: 'arch.server', w: 80, h: 90 } }]);
    api.library.add('UML', [{ name: 'Tác nhân', en: 'actor', el: { type: 'shape', kind: 'uml.actor', w: 60, h: 90 } }, { name: 'bad' }]);
    api.library.add('Lưu đồ', [{ name: 'Ghi chú', en: 'note', el: { type: 'shape', kind: 'flow.note' } }]);
  });`;
  const { env } = boardWith({}, undefined, [stencils]);
  byLabel(env, 'Thư viện').fire('click');
  const heads = [];
  walk(env.find('wb-lib'), (n) => { if (n.cls?.has('wb-lib-cat') && !n.hidden) heads.push(n.textContent); });
  assert.deepEqual(heads, ['Lưu đồ', 'UML', 'BPMN', 'Kiến trúc & mạng', 'Tổ chức & mind map']);
  const kinds = items(env).map((b) => b.dataset.kind);
  assert.deepEqual(kinds.slice(0, 16), [...FLOW, 'flow.note', 'uml.actor']);
  assert.ok(kinds.includes('arch.server'));
  const search = byLabel(env, 'Tìm hình');
  search.value = 'may chu';
  search.fire('input');
  assert.deepEqual(items(env).map((b) => b.dataset.kind), ['arch.server']);
  items(env)[0].fire('click');
  const [el] = Object.values(els(env));
  assert.deepEqual([el.kind, el.w, el.h], ['arch.server', 80, 90]);
});

test('library: modules that load first queue their items on api.libraryQueue and later pushes still land', () => {
  const early = `window.Whiteboard.register((api) => {
    (api.libraryQueue ||= []).push(['UML', [{ name: 'Tác nhân', en: 'actor', el: { type: 'shape', kind: 'uml.actor', w: 60, h: 90 } }]]);
  });`;
  const late = `window.Whiteboard.register((api) => {
    api.libraryQueue.push(['Kiến trúc & mạng', [{ name: 'Máy chủ', en: 'server', el: { type: 'shape', kind: 'arch.server' } }]]);
  });`;
  const env = bootBoard([early, moduleSrc('library'), late, grabApi]);
  hello(env, {});
  byLabel(env, 'Thư viện').fire('click');
  const kinds = items(env).map((b) => b.dataset.kind);
  assert.ok(kinds.includes('uml.actor'));
  assert.ok(kinds.includes('arch.server'));
  assert.equal(kinds.indexOf('uml.actor'), FLOW.length);
  assert.equal(env.window.api.libraryQueue.length, 0);
});

test('library: the real stencils module lands in the UML and Kiến trúc & mạng headings in either load order', () => {
  for (const order of [[moduleSrc('library'), moduleSrc('stencils')], [moduleSrc('stencils'), moduleSrc('library')]]) {
    const env = bootBoard([...order, grabApi]);
    hello(env, {});
    byLabel(env, 'Thư viện').fire('click');
    const heads = [];
    walk(env.find('wb-lib'), (n) => { if (n.cls?.has('wb-lib-cat') && !n.hidden) heads.push(n.textContent); });
    assert.deepEqual(heads, ['Lưu đồ', 'UML', 'BPMN', 'Kiến trúc & mạng', 'Tổ chức & mind map']);
    const list = items(env);
    assert.ok(list.some((b) => b.dataset.kind.startsWith('uml.')));
    const arch = list.find((b) => b.dataset.kind.startsWith('arch.'));
    arch.fire('click');
    const [id] = Object.keys(els(env));
    assert.equal(env.board.nodes.get(id).cls.has('wb-unknown'), false);
  }
});

test('library: viewers never get the panel or the helpers', () => {
  const { env } = boardWith({ m: shape('mind.topic-central') }, VIEWER);
  env.board.setTool('library');
  assert.equal(env.find('wb-lib').hidden, true);
  env.board.select(['m']);
  env.emitDoc('keydown', key('Tab'));
  assert.deepEqual(Object.keys(els(env)), ['m']);
});

test('library: Tab on a mind-map topic adds a connected child to the right, stacked, in text edit, one undo step each', () => {
  const { env, api } = boardWith({ m: shape('mind.topic-central', { x: 0, y: 0, w: 200, h: 100 }) });
  api.select(['m']);
  let consumed = false;
  env.emitDoc('keydown', key('Tab', { preventDefault() { consumed = true; } }));
  assert.ok(consumed);
  let all = els(env);
  const c1 = Object.keys(all).find((id) => all[id].type === 'shape' && id !== 'm');
  const a1 = Object.keys(all).find((id) => all[id].type === 'arrow');
  assert.equal(all[c1].kind, 'mind.topic');
  assert.ok(all[c1].x >= 200 + 20);
  assert.equal(all[c1].y + all[c1].h / 2, 50);
  assert.deepEqual([all[a1].from, all[a1].to], ['m', c1]);
  assert.equal(api.editing, c1);
  assert.deepEqual(plain(api.selection), [c1]);
  api.finishEdit();
  api.select(['m']);
  env.emitDoc('keydown', key('Tab'));
  all = els(env);
  const c2 = api.editing;
  assert.equal(all[c2].x, all[c1].x);
  assert.ok(all[c2].y >= all[c1].y + all[c1].h);
  api.finishEdit();
  env.board.undo();
  assert.equal(els(env)[c2], undefined);
  assert.ok(els(env)[c1]);
  env.board.undo();
  assert.deepEqual(Object.keys(els(env)), ['m']);
});

test('library: Enter on a mind-map child adds a sibling under the same parent', () => {
  const { env, api } = boardWith({
    m: shape('mind.topic-central', { x: 0, y: 0, w: 200, h: 100 }),
    c: shape('mind.topic', { x: 260, y: 30, w: 140, h: 40 }),
    a: { type: 'arrow', from: 'm', to: 'c' },
  });
  api.select(['c']);
  env.emitDoc('keydown', key('Enter'));
  const all = els(env), s = api.editing;
  assert.ok(s && s !== 'c');
  assert.equal(all[s].x, 260);
  assert.ok(all[s].y >= 70);
  assert.ok(Object.values(all).some((e) => e.type === 'arrow' && e.from === 'm' && e.to === s));
});

test('library: Tab on an org card adds a card below, spread to the right; Enter adds a sibling', () => {
  const { env, api } = boardWith({ o: shape('org.card', { x: 0, y: 0, w: 180, h: 70 }) });
  api.select(['o']);
  env.emitDoc('keydown', key('Tab'));
  let all = els(env);
  const k1 = api.editing;
  assert.equal(all[k1].kind, 'org.card');
  assert.ok(all[k1].y >= 70 + 20);
  assert.equal(all[k1].x + all[k1].w / 2, 90);
  assert.ok(Object.values(all).some((e) => e.type === 'arrow' && e.from === 'o' && e.to === k1));
  api.finishEdit();
  api.select([k1]);
  env.emitDoc('keydown', key('Enter'));
  all = els(env);
  const k2 = api.editing;
  assert.equal(all[k2].y, all[k1].y);
  assert.ok(all[k2].x >= all[k1].x + all[k1].w);
  assert.ok(Object.values(all).some((e) => e.type === 'arrow' && e.from === 'o' && e.to === k2));
});

test('library: Tab and Enter leave other shapes, modifiers and toolbar focus alone', () => {
  const { env, api } = boardWith({ r: shape('rect'), m: shape('mind.topic') });
  api.select(['r']);
  env.emitDoc('keydown', key('Tab'));
  api.select(['m']);
  env.emitDoc('keydown', key('Tab', { shiftKey: true }));
  env.emitDoc('keydown', key('Enter', { target: { closest: (s) => (s.includes('.wb-ui') ? {} : null) } }));
  assert.deepEqual(Object.keys(els(env)).sort(), ['m', 'r']);
});

test('library: pools, frames and sections land at the back of the z-order', () => {
  const { env, api } = boardWith({ a: { type: 'shape', x: 0, y: 0, w: 80, h: 40 } });
  api.library.add('BPMN', [{ name: 'Pool thử', el: { type: 'lanes', w: 300, h: 200 } }, { name: 'Khung thử', el: { type: 'frame', w: 300, h: 200 } }]);
  byLabel(env, 'Thư viện').fire('click');
  for (const kind of ['lanes', 'frame']) {
    items(env).find((b) => b.dataset.kind === kind).fire('click');
    const order = env.wb.zOrder(env.board.state);
    assert.equal(env.board.state.elements[order[0]].type, kind);
    byLabel(env, 'Thư viện').fire('click');
  }
  items(env).find((b) => b.dataset.kind === 'flow.process').fire('click');
  const order = env.wb.zOrder(env.board.state);
  assert.equal(env.board.state.elements[order.at(-1)].kind, 'flow.process');
});

test('library: labels under BPMN symbols count in the visual extent, not in the box', () => {
  const { api } = boardWith({ e: { type: 'shape', kind: 'bpmn.event-start', x: 0, y: 0, w: 48, h: 48, text: 'Bắt đầu\nđơn hàng' }, n: { type: 'shape', kind: 'bpmn.event-start', x: 0, y: 0, w: 48, h: 48 } });
  assert.equal(api.box('e').h, 48);
  const x = api.extent('e');
  assert.ok(x.h >= 48 + 40, JSON.stringify(x));
  assert.ok(x.x <= 0 && x.x + x.w >= 48);
  assert.deepEqual(plain(api.extent('n')), plain(api.box('n')));
});

test('library: kinds named like Object members draw and leave Tab alone', () => {
  const { env, api } = boardWith({ c: { type: 'shape', kind: 'constructor', x: 0, y: 0, w: 80, h: 40 }, t: { type: 'shape', kind: 'toString', x: 200, y: 0, w: 80, h: 40 } });
  assert.ok(env.board.nodes.get('c') && env.board.nodes.get('t'));
  api.select(['c']);
  env.emitDoc('keydown', { key: 'Tab', target: null, preventDefault() {} });
  assert.equal(Object.keys(els(env)).length, 2);
});

test('library: the BPMN label extent counts wrapped lines and turns with the symbol', () => {
  const long = 'Kiểm tra thông tin đơn hàng và xác nhận thanh toán của khách';
  const { api } = boardWith({
    w: { type: 'shape', kind: 'bpmn.event-start', x: 0, y: 0, w: 48, h: 48, text: long },
    r: { type: 'shape', kind: 'bpmn.event-start', x: 0, y: 0, w: 48, h: 48, text: 'Bắt đầu', rotation: 180 },
  });
  const wrapped = api.extent('w');
  assert.ok(wrapped.w <= 200 + 1e-6, JSON.stringify(wrapped));
  assert.ok(wrapped.h >= 48 + 4 + 3 * 20, JSON.stringify(wrapped));
  const turned = api.extent('r');
  assert.ok(turned.y < -20 && turned.y + turned.h <= 48 + 1e-6, JSON.stringify(turned));
});

const TEAM_FULL = [
  { id: 'p', data: { type: 'shape', kind: 'flow.process', x: 0, y: 0, w: 100, h: 60, groups: ['g'], text: 'Xử lý' } },
  { id: 'q', data: { type: 'shape', x: 200, y: 20, w: 100, h: 60, groups: ['g'] } },
  { id: 'r', data: { type: 'arrow', from: 'p', to: 'q', points: [[150, 30]] } },
];
const TEAM_ITEM = {
  id: 7, name: 'Cặp xử lý', author_id: 2, author: 'Bình', can_delete: false,
  preview: TEAM_FULL.map(({ id, data }) => ({ id, data: { ...data, text: undefined, groups: undefined } })),
};

function teamBoard(elements, { items = [TEAM_ITEM], full = { 7: TEAM_FULL }, me, extra, onPost } = {}) {
  const fetch = async (url, init) => {
    if (url.endsWith('/_live/library') && !init?.method) return { ok: true, status: 200, json: async () => ({ items }) };
    const item = /\/_live\/library\/item\?id=(\d+)$/.exec(url);
    if (item) return full[item[1]] ? { ok: true, status: 200, json: async () => ({ id: +item[1], name: 'x', elements: full[item[1]] }) } : { ok: false, status: 404, json: async () => ({ error: 'không tìm thấy mục trong thư viện' }) };
    if (!url.includes('/_live/library')) return { ok: true, status: 200, json: async () => ({ seq: 1e9 }) };
    const body = onPost ? onPost(url, JSON.parse(init.body)) : { id: 99 };
    return { ok: true, status: 200, json: async () => body };
  };
  const env = bootBoard([moduleSrc('library'), grabApi], { fetch });
  hello(env, elements, me, extra);
  const api = env.window.api;
  api.setView({ x: 0, y: 0, z: 1 });
  return { env, api };
}

const heads = (env) => {
  const out = [];
  walk(env.find('wb-lib'), (n) => { if (n.cls?.has('wb-lib-cat') && !n.hidden) out.push(n.textContent); });
  return out;
};
const libCalls = (env) => env.posts.filter((p) => String(p.url).includes('/_live/library'));

test('library: team items load from the server under Của nhóm when the panel opens', async () => {
  const { env } = teamBoard({});
  assert.equal(libCalls(env).length, 0);
  byLabel(env, 'Thư viện').fire('click');
  await env.tick(10);
  assert.equal(libCalls(env)[0].url, '/t/tok/_live/library');
  assert.equal(heads(env)[0], 'Của nhóm');
  const it = items(env)[0];
  assert.equal(it.attrs['aria-label'], 'Cặp xử lý');
  assert.ok(it.kids.some((c) => c.cls?.has('wb-lib-thumb')));
  assert.equal(byLabel(env, 'Xoá "Cặp xử lý" khỏi thư viện nhóm'), null);
  const search = byLabel(env, 'Tìm hình');
  search.value = 'cap xu ly';
  search.fire('input');
  assert.deepEqual(items(env).map((b) => b.attrs['aria-label']), ['Cặp xử lý']);
});

test('library: a team item inserts as a fresh copy with re-pointed arrows, selected, one undo step', async () => {
  const { env, api } = teamBoard({ p: shape('flow.process') });
  byLabel(env, 'Thư viện').fire('click');
  await env.tick(10);
  assert.equal(libCalls(env).filter((c) => c.url.includes('/item')).length, 0);
  items(env)[0].fire('click');
  await env.tick(10);
  assert.equal(libCalls(env).filter((c) => c.url.includes('/item')).length, 1);
  const all = els(env), fresh = Object.keys(all).filter((id) => id !== 'p');
  assert.equal(fresh.length, 3);
  const arrow = all[fresh.find((id) => all[id].type === 'arrow')];
  const [a, b] = ['flow.process', undefined].map((k) => fresh.find((id) => all[id].type === 'shape' && all[id].kind === k));
  assert.deepEqual([arrow.from, arrow.to], [a, b]);
  assert.notEqual(a, 'p');
  const c = api.toBoard(400, 300), x0 = Math.round(c.x - 150), y0 = Math.round(c.y - 40);
  assert.deepEqual([all[a].x, all[a].y, all[b].x, all[b].y], [x0, y0, x0 + 200, y0 + 20]);
  assert.deepEqual(arrow.points, [[x0 + 150, y0 + 30]]);
  assert.equal(all[a].groups[0], all[b].groups[0]);
  assert.notEqual(all[a].groups[0], 'g');
  assert.deepEqual(plain(api.selection).sort(), fresh.sort());
  env.board.undo();
  assert.deepEqual(Object.keys(els(env)), ['p']);
});

test('library: saving the selection posts a normalised payload under a name from the dialog', async () => {
  const posted = [];
  const { env, api } = teamBoard({
    a: shape('flow.process', { x: 100, y: 50, w: 100, h: 60 }),
    b: shape('flow.process', { x: 300, y: 80, w: 100, h: 60 }),
    z: shape('flow.process', { x: 900, y: 900, w: 100, h: 60 }),
    c: { type: 'arrow', from: 'a', to: 'b', points: [[250, 90]] },
    d: { type: 'arrow', from: 'a', to: 'z' },
  }, { items: [], onPost: (url, body) => { posted.push({ url, body }); return { id: 5 }; } });
  byLabel(env, 'Thư viện').fire('click');
  const save = byLabel(env, 'Lưu vào thư viện nhóm');
  assert.equal(save.disabled, true);
  api.select(['a', 'b', 'c', 'd']);
  assert.equal(save.disabled, false);
  assert.equal(env.find('wb-lib-dialog').hidden, true);
  save.fire('click');
  assert.equal(env.find('wb-lib-dialog').hidden, false);
  const name = byLabel(env, 'Tên mục');
  name.value = '  Hai bước  ';
  byLabel(env, 'Lưu mục').fire('click');
  await env.tick(10);
  assert.equal(posted.length, 1);
  assert.equal(posted[0].url, '/t/tok/_live/library');
  const { name: n, elements } = posted[0].body;
  assert.equal(n, 'Hai bước');
  const byId = Object.fromEntries(elements.map((e) => [e.id, e.data]));
  assert.deepEqual(Object.keys(byId).sort(), ['a', 'b', 'c']);
  assert.deepEqual([byId.a.x, byId.a.y, byId.b.x, byId.b.y], [0, 0, 200, 30]);
  assert.deepEqual([byId.c.from, byId.c.to, byId.c.points], ['a', 'b', [[150, 40]]]);
  assert.equal(env.find('wb-lib-dialog').hidden, true);
  assert.equal(libCalls(env).filter((p) => !p.init?.method).length, 2);
});

test('library: own team items can be deleted', async () => {
  const posted = [];
  const { env } = teamBoard({}, { items: [{ ...TEAM_ITEM, can_delete: true }], onPost: (url, body) => { posted.push({ url, body }); return {}; } });
  byLabel(env, 'Thư viện').fire('click');
  await env.tick(10);
  byLabel(env, 'Xoá "Cặp xử lý" khỏi thư viện nhóm').fire('click');
  await env.tick(10);
  assert.deepEqual(posted, [{ url: '/t/tok/_live/library/delete', body: { id: 7 } }]);
  assert.equal(items(env).length, ALL.length);
});

test('library: public viewers without a live token never ask for the team library', async () => {
  const { env } = teamBoard({}, { extra: { liveToken: undefined } });
  byLabel(env, 'Thư viện').fire('click');
  await env.tick(10);
  assert.equal(libCalls(env).length, 0);
  assert.notEqual(heads(env)[0], 'Của nhóm');
});

test('library: the team list is cached for a minute, items are fetched once and only on insert', async () => {
  const { env } = teamBoard({});
  const lib = byLabel(env, 'Thư viện'), lists = () => libCalls(env).filter((c) => c.url.endsWith('/_live/library')).length;
  lib.fire('click');
  await env.tick(10);
  lib.fire('click');
  lib.fire('click');
  await env.tick(10);
  assert.equal(lists(), 1);
  items(env)[0].fire('pointerdown', { button: 0, pointerId: 1, clientX: 0, clientY: 0 });
  items(env)[0].fire('click');
  await env.tick(10);
  items(env)[0].fire('click');
  await env.tick(10);
  assert.equal(libCalls(env).filter((c) => c.url.includes('/item')).length, 1);
  assert.equal(Object.keys(els(env)).length, 6);
  lib.fire('click');
  await env.tick(61000);
  lib.fire('click');
  await env.tick(10);
  assert.equal(lists(), 2);
});

test('library: a missing team item toasts and inserts nothing', async () => {
  const { env } = teamBoard({}, { full: {} });
  byLabel(env, 'Thư viện').fire('click');
  await env.tick(10);
  items(env)[0].fire('click');
  await env.tick(10);
  assert.deepEqual(Object.keys(els(env)), []);
  assert.match(env.find('wb-toast').textContent, /không tìm thấy/);
});

test('library: inserting a team item re-points every id reference and keeps rows and containment', async () => {
  const full = [
    { id: 'box', data: { type: 'container', x: 0, y: 0, w: 400, h: 300, text: 'Nhóm' } },
    { id: 'rec', data: { type: 'record', x: 20, y: 40, w: 160, title: 'Bảng', sections: [[{ text: 'id' }, { text: 'ten' }]] } },
    { id: 'life', data: { type: 'lifeline', x: 240, y: 40, w: 120, h: 200, text: 'A' } },
    { id: 'fr', data: { type: 'frame', x: 220, y: 100, w: 160, h: 80, text: 'alt' } },
    { id: 'pool', data: { type: 'lanes', x: 0, y: 320, w: 400, h: 160, lanes: [{ title: 'L1', size: 80 }, { title: 'L2', size: 80 }] } },
    { id: 'a1', data: { type: 'arrow', from: 'rec', to: 'life', fromRow: 1, fromSide: 'right', groups: ['g1'] } },
    { id: 'a2', data: { type: 'arrow', from: 'life', to: 'pool', toRow: 1, groups: ['g1'] } },
  ];
  const { env } = teamBoard({}, { items: [{ ...TEAM_ITEM, preview: full }], full: { 7: full } });
  byLabel(env, 'Thư viện').fire('click');
  await env.tick(10);
  items(env)[0].fire('click');
  await env.tick(10);
  const all = els(env), olds = new Set(['box', 'rec', 'life', 'fr', 'pool', 'a1', 'a2', 'g1']);
  assert.equal(Object.keys(all).length, 7);
  const refs = [];
  JSON.stringify(all, (k, v) => { if (typeof v === 'string') refs.push(v); return v; });
  assert.deepEqual(refs.filter((v) => olds.has(v)), []);
  const byType = (t) => Object.entries(all).find(([, e]) => e.type === t);
  const [recId, rec] = byType('record'), [lifeId, life] = byType('lifeline'), [poolId, pool] = byType('lanes'), [, box] = byType('container'), [, fr] = byType('frame');
  const arrows = Object.values(all).filter((e) => e.type === 'arrow');
  const a1 = arrows.find((e) => e.from === recId), a2 = arrows.find((e) => e.to === poolId);
  assert.deepEqual([a1.to, a1.fromRow, a1.fromSide, a2.from, a2.toRow], [lifeId, 1, 'right', lifeId, 1]);
  assert.equal(a1.groups[0], a2.groups[0]);
  const dx = rec.x - 20, dy = rec.y - 40;
  assert.deepEqual([box.x, box.y, life.x - dx, fr.x - dx, fr.y - dy, pool.y - dy], [dx, dy, 240, 220, 100, 320]);
  assert.deepEqual(plain(rec.sections), [[{ text: 'id' }, { text: 'ten' }]]);
});

test('library: a stripped server preview of every element type renders without errors or extra requests', async () => {
  const preview = [
    { id: 's', data: { type: 'stroke', x: 0, y: 0 } },
    { id: 'l', data: { type: 'line', x: 0, y: 0 } },
    { id: 'i', data: { type: 'image', x: 0, y: 0, w: 40, h: 40 } },
    { id: 'p', data: { type: 'lanes', x: 0, y: 50, w: 200, h: 100 } },
    { id: 'r', data: { type: 'record', x: 220, y: 0, w: 160 } },
    { id: 'f', data: { type: 'frame', x: 0, y: 200, w: 100, h: 60 } },
    { id: 'v', data: { type: 'lifeline', x: 120, y: 200, w: 120, h: 200 } },
    { id: 't', data: { type: 'text', x: 0, y: 300 } },
    { id: 'a', data: { type: 'arrow', from: 'r', to: 'p', toRow: 0 } },
  ];
  const { env } = teamBoard({}, { items: [{ ...TEAM_ITEM, preview }], full: {} });
  byLabel(env, 'Thư viện').fire('click');
  await env.tick(10);
  assert.equal(items(env)[0].attrs['aria-label'], 'Cặp xử lý');
  const calls = env.posts.filter((c) => !/\/_live\/(library|presence)/.test(String(c.url)));
  assert.deepEqual(calls, []);
});

test('library: wheel over a panel scrolls the panel, not the board', () => {
  const env = bootBoard();
  hello(env, {});
  const v = env.board.view;
  const x0 = v.x, y0 = v.y;
  let prevented = 0;
  const wheel = (inUi) => env.root.fire('wheel', {
    deltaX: 0, deltaY: 40, deltaMode: 0, clientX: 10, clientY: 10,
    target: { closest: (sel) => (inUi && sel.includes('.wb-ui') ? {} : null) },
    preventDefault() { prevented++; },
  });
  wheel(true);
  assert.equal(prevented, 0);
  assert.deepEqual([v.x, v.y], [x0, y0]);
  wheel(false);
  assert.equal(prevented, 1);
  assert.notEqual(v.y, y0);
});
