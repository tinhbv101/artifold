import { test } from 'node:test';
import assert from 'node:assert/strict';
import { bootBoard, hello, walk, moduleSrc, plain } from './testdata/whiteboard.mjs';

const AREAS = ['shapes', 'lines', 'images', 'props', 'layout', 'nav', 'library', 'stencils', 'connectors', 'records', 'sequence', 'diagram-parse', 'mermaid'];
const GRAB = 'window.Whiteboard.register((api) => { window.api = api; });';
const PHONE = (q) => !/fine/.test(q);
const PRIMARY = ['Chọn', 'Hình', 'Chữ', 'Mũi tên', 'Bút', 'Thư viện', 'Hoàn tác', 'Thêm'];
const MORE = ['Ghi chú', 'Khung', 'Đường thẳng', 'Mũi tên tự do', 'Bút dạ quang', 'Tẩy', 'Ảnh', 'Tin nhắn', 'Dán Mermaid', 'Sắp xếp', 'Vẽ bằng AI', 'Làm lại',
  'Lưới', 'Bản đồ thu nhỏ', 'Bút laser', 'Xuất bảng'];

function board({ media, areas = AREAS, extra = [], elements = {} } = {}) {
  const env = bootBoard([...areas.map(moduleSrc), ...extra, GRAB], { media });
  hello(env, elements);
  env.api = env.window.api;
  env.api.setView({ x: 0, y: 0, z: 1 });
  return env;
}

const byLabel = (env, label) => {
  let found = null;
  walk(env.root, (n) => { if (!found && n.attrs?.['aria-label'] === label) found = n; });
  return found;
};
const byText = (n, text) => {
  let found = null;
  walk(n, (c) => { if (!found && c.tagName === 'BUTTON' && c.textContent === text) found = c; });
  return found;
};
const toolButtons = (env) => [...new Set(env.find('wb-tools').children)].filter((b) => b.tagName === 'BUTTON');
const sorted = (a) => [...a].sort();
const sheetItems = (env) => [...new Set([...env.find('wb-more-list').children].map((b) => b.attrs['aria-label']))];
const els = (env) => plain(env.board.state.elements || {});
const block = { b: { type: 'shape', kind: 'rect', x: 0, y: 0, w: 100, h: 60, color: 'blue' } };

test('mobile: phone toolbar keeps the primary tools and lists every other tool and nav control under Thêm', () => {
  const env = board({ media: PHONE });
  assert.ok(env.root.cls.has('wb-phone'));
  const btns = toolButtons(env);
  assert.deepEqual(sorted(btns.filter((b) => b.dataset.mobile === 'primary').map((b) => b.attrs['aria-label'])), sorted(PRIMARY));
  const more = byLabel(env, 'Thêm');
  assert.equal(more.hidden, false);
  more.click();
  const sheet = env.find('wb-more');
  assert.equal(sheet.hidden, false);
  assert.deepEqual(sorted(sheetItems(env)), sorted(MORE));
  const all = new Set([...PRIMARY, ...MORE]);
  for (const b of btns) assert.ok(all.has(b.attrs['aria-label']), b.attrs['aria-label']);
  [...env.find('wb-more-list').children].find((b) => b.attrs['aria-label'] === 'Tẩy').click();
  assert.equal(env.board.tool, 'eraser');
  assert.equal(sheet.hidden, true);
  assert.equal(more.attrs['aria-pressed'], 'true');
  env.board.setTool('pen');
  assert.equal(more.attrs['aria-pressed'], 'false');
});

test('mobile: a tool without a hint goes to Thêm, a replaced core tool keeps its slot, a primary hint is honoured', () => {
  const plugin = `window.Whiteboard.register((api) => {
    api.addTool({ id: 'x1', label: 'Một', glyph: '1', gesture: () => ({}) });
    api.addTool({ id: 'x2', label: 'Hai', glyph: '2', mobile: 'primary', gesture: () => ({}) });
    api.addTool({ id: 'text', label: 'Chữ mới', glyph: 'T', gesture: () => ({}) });
    api.addTool({ id: 'sticky', label: 'Ghi chú mới', glyph: 'G', mobile: 'primary', gesture: () => ({}) });
  });`;
  const env = board({ media: PHONE, areas: [], extra: [plugin] });
  const hint = (l) => byLabel(env, l).dataset.mobile;
  assert.deepEqual(['Một', 'Hai', 'Chữ mới', 'Ghi chú mới', 'Khung', 'Làm lại'].map(hint), ['more', 'primary', 'primary', 'primary', 'more', 'more']);
});

test('mobile: desktop shows no Thêm button and keeps every panel as before', () => {
  const env = board({ elements: block });
  assert.ok(!env.root.cls.has('wb-phone'));
  assert.equal(byLabel(env, 'Thêm').hidden, true);
  byLabel(env, 'Thư viện').click();
  env.api.select(['b']);
  assert.equal(env.find('wb-lib').hidden, false);
  assert.equal(env.find('wb-panels').hidden, false);
  assert.equal(env.find('wb-props').hidden, false);
});

test('mobile: phone opens one sheet at a time: library, Thêm, style sheet, colours, pen options', () => {
  const env = board({ media: PHONE, elements: block });
  const lib = env.find('wb-lib'), more = env.find('wb-more'), panels = env.find('wb-panels'), colors = env.find('wb-colors');
  const open = () => [['lib', lib], ['more', more], ['panels', panels], ['colors', colors]].filter(([, n]) => !n.hidden).map(([k]) => k);
  byLabel(env, 'Thư viện').click();
  assert.deepEqual(open(), ['lib']);
  byLabel(env, 'Thêm').click();
  assert.deepEqual(open(), ['more']);
  env.api.select(['b']);
  assert.deepEqual(open(), ['more']);
  const actions = env.find('wb-actions'), style = byText(actions, 'Kiểu');
  assert.equal(style.hidden, false);
  style.click();
  assert.deepEqual(open(), ['panels']);
  assert.equal(env.find('wb-props').hidden, false);
  byText(actions, 'Màu').click();
  assert.deepEqual(open(), ['colors']);
  byLabel(env, 'Thêm').click();
  assert.deepEqual(open(), ['more']);
  env.api.select([]);
  env.board.setTool('pen');
  assert.deepEqual(open(), ['panels']);
  assert.equal(env.find('wb-pen-opts').hidden, false);
  byLabel(env, 'Thư viện').click();
  assert.deepEqual(open(), ['lib']);
  byLabel(env, 'Đóng thư viện').click();
  env.board.setTool('pen');
  assert.deepEqual(open(), ['panels']);
  byLabel(env, 'Đóng bảng tuỳ chọn').click();
  assert.deepEqual(open(), []);
  env.board.setTool('select');
  assert.deepEqual(open(), []);
});

test('mobile: every sheet has a drag handle that closes it when pulled down', () => {
  const env = board({ media: PHONE });
  byLabel(env, 'Thư viện').click();
  const lib = env.find('wb-lib'), grip = [...lib.children].find((c) => c.cls.has('wb-sheet-grip'));
  assert.ok(grip);
  const base = { pointerId: 3, pointerType: 'touch', isPrimary: true, button: 0, preventDefault() {} };
  grip.fire('pointerdown', { ...base, clientX: 100, clientY: 300 });
  grip.fire('pointermove', { ...base, clientX: 100, clientY: 320 });
  grip.fire('pointerup', { ...base, clientX: 100, clientY: 320 });
  assert.equal(lib.hidden, false);
  grip.fire('pointerdown', { ...base, clientX: 100, clientY: 300 });
  grip.fire('pointermove', { ...base, clientX: 100, clientY: 380 });
  grip.fire('pointerup', { ...base, clientX: 100, clientY: 380 });
  assert.equal(lib.hidden, true);
  byLabel(env, 'Thêm').click();
  const hasGrip = (n) => { let found = false; walk(n, (c) => { found ||= Boolean(c.cls?.has('wb-sheet-grip')); }); return found; };
  assert.ok(hasGrip(env.find('wb-more')));
  assert.ok(hasGrip(env.find('wb-panels')));
});

function libItem(env, kind) {
  let found = null;
  walk(env.find('wb-lib'), (n) => { if (!found && n.cls?.has('wb-lib-item') && n.dataset.kind === kind) found = n; });
  return found;
}
const sheetRect = { left: 0, top: 300, right: 800, bottom: 600, width: 800, height: 300, x: 0, y: 300 };

test('mobile: tapping a library item on a phone places it in the middle of the board area above the sheet', () => {
  const env = board({ media: PHONE });
  byLabel(env, 'Thư viện').click();
  env.find('wb-lib').getBoundingClientRect = () => sheetRect;
  libItem(env, 'flow.process').click();
  const [[id, el]] = Object.entries(els(env));
  assert.deepEqual([el.x + el.w / 2, el.y + el.h / 2], [400, 150]);
  assert.deepEqual(plain(env.api.selection), [id]);
  env.board.undo();
  assert.deepEqual(els(env), {});
});

test('mobile: when the board area above the library sheet is too short, a tap closes the sheet and places at the view centre', () => {
  const env = board({ media: PHONE });
  byLabel(env, 'Thư viện').click();
  const lib = env.find('wb-lib');
  lib.getBoundingClientRect = () => ({ ...sheetRect, top: 100, y: 100 });
  libItem(env, 'flow.process').click();
  const [el] = Object.values(els(env));
  assert.deepEqual([el.x + el.w / 2, el.y + el.h / 2], [400, 300]);
  assert.equal(lib.hidden, true);
});

test('mobile: touch drag in the library scrolls inside the sheet, then drags out in any direction past 10 px', async () => {
  const env = board({ media: PHONE });
  byLabel(env, 'Thư viện').click();
  const lib = env.find('wb-lib'), list = env.find('wb-lib-list'), api = env.api;
  lib.getBoundingClientRect = () => sheetRect;
  list.scrollTop = 0;
  const item = libItem(env, 'flow.decision');
  const base = { pointerId: 5, pointerType: 'touch', isPrimary: true, button: 0, preventDefault() {} };
  const move = (x, y) => env.emitDoc('pointermove', { ...base, clientX: x, clientY: y, target: env.root });
  item.fire('pointerdown', { ...base, clientX: 100, clientY: 500 });
  move(100, 492);
  assert.equal(api.tmpLayer.children.length, 0);
  assert.equal(list.scrollTop, 0);
  move(100, 470);
  assert.equal(api.tmpLayer.children.length, 0);
  assert.equal(list.scrollTop, 30);
  move(100, 200);
  assert.equal(api.tmpLayer.children.length, 1);
  env.emitDoc('pointerup', { ...base, clientX: 100, clientY: 200, target: env.root });
  item.fire('click');
  const all = Object.values(els(env));
  assert.equal(all.length, 1);
  assert.deepEqual([all[0].x + all[0].w / 2, all[0].y + all[0].h / 2], [100, 200]);

  item.fire('pointerdown', { ...base, clientX: 100, clientY: 500 });
  await env.tick(600);
  const placed = Object.keys(els(env)).length;
  move(104, 497);
  assert.equal(api.tmpLayer.children.length, 1);
  assert.equal(list.scrollTop, 30);
  move(500, 520);
  env.emitDoc('pointerup', { ...base, clientX: 500, clientY: 520, target: env.root });
  assert.equal(Object.keys(els(env)).length, placed);
  assert.equal(api.tmpLayer.children.length, 0);
});

test('mobile: the comments list is reached from Thêm and opens as one of the sheets', () => {
  const env = board({ media: PHONE, extra: [moduleSrc('comments')] });
  const lib = env.find('wb-lib'), list = env.find('wb-cpanel');
  byLabel(env, 'Thêm').click();
  assert.ok(sheetItems(env).includes('Danh sách bình luận'));
  const row = [...env.find('wb-more-list').children].find((b) => b.attrs['aria-label'] === 'Danh sách bình luận');
  assert.equal(row.children[0].textContent, '☰');
  row.click();
  assert.equal(list.hidden, false);
  byLabel(env, 'Thư viện').click();
  assert.deepEqual([lib.hidden, list.hidden], [false, true]);
  byLabel(env, 'Danh sách bình luận').click();
  assert.deepEqual([lib.hidden, list.hidden], [true, false]);
});

test('mobile: a comment thread opens as a bottom sheet on phones, one sheet at a time', () => {
  const env = bootBoard([...AREAS.map(moduleSrc), moduleSrc('comments'), GRAB], { media: PHONE });
  env.streams.at(-1).emit('hello', { seq: 1, me: { id: 1, name: 'An', color: '#000', canEdit: true, client: 'c1' }, liveToken: 'tok',
    snapshot: [{ coll: 'comments', id: 't1', data: { x: 100, y: 80, text: 'Xem lại', by: 'Bình', uid: 2, at: 100 } }] });
  const lib = env.find('wb-lib'), pop = env.find('wb-cpop'), list = env.find('wb-cpanel');
  byLabel(env, 'Thư viện').click();
  assert.equal(lib.hidden, false);
  let pin = null;
  walk(env.root, (n) => { if (!pin && n.cls?.has('wb-cpin')) pin = n; });
  pin.click();
  assert.deepEqual([pop.hidden, lib.hidden], [false, true]);
  assert.ok(env.root.cls.has('wb-sheet-open'));
  assert.ok(!pop.style.left);
  byLabel(env, 'Danh sách bình luận').click();
  assert.deepEqual([list.hidden, pop.hidden], [false, true]);
  let card = null;
  walk(list, (n) => { if (!card && n.attrs?.['aria-label'] === 'Mở bình luận 1') card = n; });
  card.click();
  assert.deepEqual([pop.hidden, list.hidden], [false, true]);
  let shut = null;
  walk(pop, (n) => { if (!shut && n.attrs?.['aria-label'] === 'Đóng') shut = n; });
  shut.click();
  assert.equal(pop.hidden, true);
  assert.ok(!env.root.cls.has('wb-sheet-open'));
});
