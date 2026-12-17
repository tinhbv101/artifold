import { test } from 'node:test';
import assert from 'node:assert/strict';
import { bootBoard, hello, drag, walk, moduleSrc, plain } from './testdata/whiteboard.mjs';

const AREAS = ['shapes', 'lines', 'images', 'props', 'layout', 'nav'];
const GRAB = 'window.Whiteboard.register((api) => { window.api = api; });';

function board(elements = {}) {
  const env = bootBoard([...AREAS.map(moduleSrc), GRAB]);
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
const tagged = (n, tag) => { const out = []; walk(n, (c) => { if (String(c.tagName).toUpperCase() === tag) out.push(c); }); return out; };
const els = (env) => plain(env.board.state.elements);

test('integration: one shape tool button, labelled Hình, draws the picked kind', () => {
  const env = board();
  assert.equal(byLabel(env, 'Khối'), null);
  const btn = byLabel(env, 'Hình');
  btn.fire('click');
  env.find('wb-shape-pick').kids.find((c) => c.dataset.kind === 'hexagon').fire('click');
  drag(env, [100, 100], [220, 180]);
  const [el] = Object.values(els(env));
  assert.equal(el.kind, 'hexagon');
  for (const label of ['Ghi chú', 'Chữ', 'Khung']) assert.ok(byLabel(env, label), label);
});

test('integration: arrows and lines read headStart/headEnd, old heads still render, heads never dash', () => {
  const env = board({
    old: { type: 'arrow', from: [0, 0], to: [100, 0], heads: ['circle', 'arrow'] },
    a: { type: 'arrow', from: [0, 50], to: [100, 50], lineStyle: 'dashed', strokeWidth: 4 },
    l: { type: 'line', x: 0, y: 100, points: [0, 0, 100, 0], headStart: 'dot', headEnd: 'arrow', lineStyle: 'dashed' },
  });
  const old = env.board.nodes.get('old');
  assert.equal(tagged(old, 'CIRCLE').length, 1);
  assert.equal(tagged(old, 'POLYGON').length, 1);
  env.board.select(['a', 'l']);
  byLabel(env, 'Đầu: chấm').fire('click');
  assert.equal(els(env).a.headStart, 'dot');
  assert.equal(els(env).a.headEnd, 'arrow');
  for (const id of ['a', 'l']) {
    const n = env.board.nodes.get(id);
    assert.equal(tagged(n, 'CIRCLE').length, 1, id);
    assert.equal(tagged(n, 'POLYGON').length, 1, id);
    for (const h of [...tagged(n, 'CIRCLE'), ...tagged(n, 'POLYGON')]) assert.ok(!h.style.strokeDasharray && !h.attrs['stroke-dasharray'], id);
    assert.ok(tagged(n, 'POLYLINE')[0].style.strokeDasharray, id);
  }
});

test('integration: a mixed selection offers colour and applies it only to elements that take it', () => {
  const env = board({
    s: { type: 'shape', x: 0, y: 0, w: 100, h: 100 },
    i: { type: 'image', x: 200, y: 0, w: 100, h: 100, src: 'data:image/png;base64,AA==' },
  });
  env.board.select(['s', 'i']);
  const swatch = byLabel(env, 'Nền xanh dương');
  assert.equal(swatch.parentNode.parentNode.hidden, false);
  swatch.fire('click');
  assert.equal(els(env).s.color, 'blue');
  assert.equal(els(env).i.color, undefined);
});

test('integration: highlighter keeps its look unless an explicit opacity is set', () => {
  const env = board({
    h: { type: 'stroke', x: 0, y: 0, points: [0, 0, 50, 0], highlight: true, width: 16 },
    o: { type: 'stroke', x: 0, y: 40, points: [0, 0, 50, 0], highlight: true, width: 16, opacity: 0.8 },
  });
  assert.equal(env.board.nodes.get('h').style.opacity, '0.35');
  assert.equal(env.board.nodes.get('o').style.opacity, '0.8');
  env.board.select(['h']);
  const range = byLabel(env, 'Độ mờ');
  assert.equal(range.value, '35');
  range.value = '100';
  range.fire('change');
  assert.equal(els(env).h.opacity, 1);
  assert.equal(env.board.nodes.get('h').style.opacity, '1');
});

test('integration: the grid snaps shapes and free lines, never pens, highlighters or the eraser', () => {
  const env = board();
  byLabel(env, 'Lưới').fire('click');
  env.board.setTool('block');
  drag(env, [301, 205], [419, 290]);
  const shape = Object.values(els(env))[0];
  assert.deepEqual([shape.x, shape.y, shape.w, shape.h], [312, 216, 96, 72]);
  env.board.setTool('line');
  drag(env, [11, 13], [100, 13]);
  const line = Object.values(els(env)).find((e) => e.type === 'line');
  assert.deepEqual([line.x, line.y, ...line.points], [0, 24, 0, 0, 96, 0]);
  env.board.setTool('pen');
  drag(env, [11, 413], [100, 433]);
  const pen = Object.values(els(env)).find((e) => e.type === 'stroke');
  assert.deepEqual([pen.x, pen.y], [11, 413]);
});

test('integration: aligning a section carries the elements inside it', () => {
  const env = board({
    sec: { type: 'container', x: 100, y: 100, w: 200, h: 200 },
    in: { type: 'shape', x: 150, y: 150, w: 50, h: 50 },
    b: { type: 'shape', x: 0, y: 400, w: 50, h: 50 },
  });
  env.board.select(['sec', 'b']);
  byLabel(env, 'Căn trái').fire('click');
  assert.equal(els(env).sec.x, 0);
  assert.equal(els(env).in.x, 50);
  env.board.undo();
  assert.equal(els(env).in.x, 150);
});

test('integration: free arrows align with the rest; attached arrows are left to follow their ends', () => {
  const env = board({
    f: { type: 'arrow', from: [100, 0], to: [200, 0] },
    s: { type: 'shape', x: 0, y: 100, w: 50, h: 50 },
    t: { type: 'shape', x: 300, y: 100, w: 50, h: 50 },
    at: { type: 'arrow', from: 's', to: 't' },
  });
  env.board.select(['f', 's', 'at']);
  byLabel(env, 'Căn trái').fire('click');
  assert.deepEqual([els(env).f.from, els(env).f.to], [[0, 0], [100, 0]]);
  assert.equal(els(env).at.from, 's');
});

test('integration: arrow heads grow with the stroke width', () => {
  const env = board({ a: { type: 'arrow', from: [0, 0], to: [200, 0], strokeWidth: 8 }, b: { type: 'arrow', from: [0, 50], to: [200, 50] } });
  const tip = (id) => tagged(env.board.nodes.get(id), 'POLYGON')[0].attrs.points.split(' ').map((p) => p.split(',').map(Number));
  assert.equal(200 - tip('a')[1][0], 32);
  assert.equal(200 - tip('b')[1][0], 11);
});
