import { test } from 'node:test';
import assert from 'node:assert/strict';
import { bootBoard, hello, drag, walk, moduleSrc, plain, VIEWER } from './testdata/whiteboard.mjs';

const capture = `window.Whiteboard.register((api) => { window.api = api; });`;

function boardWith(elements, me) {
  const env = bootBoard([moduleSrc('props'), capture]);
  hello(env, elements, me);
  env.api = env.window.api;
  env.api.setView({ x: 0, y: 0, z: 1 });
  return env;
}

const byLabel = (env, label) => {
  let found = null;
  walk(env.root, (n) => { if (!found && n.attrs?.['aria-label'] === label) found = n; });
  return found;
};

test('props: angle snapping and normalising', () => {
  const env = boardWith({});
  const P = env.window.__wbProps;
  assert.equal(P.angleAt(0, 0, 0, -10, false), 0);
  assert.equal(P.angleAt(0, 0, 10, 0, false), 90);
  assert.equal(P.angleAt(0, 0, -10, 0, false), -90);
  assert.equal(P.angleAt(0, 0, 0, 10, false), 180);
  assert.equal(P.angleAt(0, 0, 10, -9, true), 45);
  assert.equal(P.angleAt(0, 0, 10, -8, false), 51);
});

test('props: dash patterns scale with the stroke width', () => {
  const P = boardWith({}).window.__wbProps;
  assert.equal(P.dashFor('solid', 2), '');
  assert.equal(P.dashFor('dashed', 2), '8 6');
  assert.equal(P.dashFor('dotted', 4), '0 8');
  assert.equal(P.dashFor('bogus', 2), '');
});

test('props: the controls offered are the ones every selected element supports', () => {
  const P = boardWith({}).window.__wbProps;
  const keys = (...els) => [...P.common(els)].sort();
  assert.deepEqual(keys({ type: 'shape' }), ['align', 'bold', 'fill', 'kind', 'lineStyle', 'opacity', 'size', 'stroke', 'width'].sort());
  assert.deepEqual(keys({ type: 'arrow' }), ['heads', 'lineStyle', 'opacity', 'stroke', 'width'].sort());
  assert.deepEqual(keys({ type: 'line' }), ['heads', 'lineStyle', 'opacity', 'stroke', 'width'].sort());
  assert.deepEqual(keys({ type: 'shape' }, { type: 'text' }), ['align', 'bold', 'fill', 'opacity', 'size', 'stroke'].sort());
  assert.deepEqual(keys({ type: 'image' }), ['opacity']);
  assert.deepEqual(keys({ type: 'shape' }, { type: 'image' }), ['fill', 'opacity', 'stroke']);
  assert.deepEqual(keys({ type: 'image' }, { type: 'arrow' }), ['opacity', 'stroke']);
  assert.deepEqual(keys({ type: 'shape', locked: true }), []);
  assert.deepEqual(keys(), []);
});

test('props: decorator renders rotation, opacity, stroke width, line style and bold for viewers', () => {
  const env = boardWith({
    s: { type: 'shape', x: 0, y: 0, w: 100, h: 50, text: 'A', rotation: 30, opacity: 0.5, strokeWidth: 4, lineStyle: 'dotted', bold: true },
    t: { type: 'text', x: 0, y: 200, text: 'x', opacity: 7, rotation: 'x' },
    a: { type: 'arrow', from: [0, 0], to: [100, 0], dash: true },
    b: { type: 'arrow', from: [0, 0], to: [100, 50], dash: true, lineStyle: 'solid', strokeWidth: 8 },
    k: { type: 'stroke', x: 0, y: 0, points: [0, 0, 5, 5], rotation: 45 },
  }, VIEWER);
  const s = env.board.nodes.get('s');
  assert.equal(s.style.transform, 'rotate(30deg)');
  assert.equal(s.style.opacity, '0.5');
  assert.equal(s.style.fontWeight, '700');
  const shp = s.children[0].children[0];
  assert.equal(shp.style.strokeWidth, '4px');
  assert.equal(shp.style.strokeDasharray, '0 8');
  assert.equal(shp.style.strokeLinecap, 'round');
  const t = env.board.nodes.get('t');
  assert.equal(t.style.opacity, '1');
  assert.ok(!t.style.transform);
  assert.ok(!env.board.nodes.get('k').style.transform, 'strokes never rotate');
  const line = (id) => env.board.nodes.get(id).children[0].kids.find((c) => c.tagName === 'POLYLINE');
  assert.equal(line('a').attrs['stroke-dasharray'], '7 6');
  assert.equal(line('b').style.strokeDasharray, 'none');
  assert.equal(line('b').style.strokeWidth, '8px');
});

test('props: a rotated shape is hit in its own frame', () => {
  const env = boardWith({ s: { type: 'shape', kind: 'rect', x: 0, y: 40, w: 200, h: 20, rotation: 90 } });
  assert.equal(env.api.hitTest(100, 120), 's');
  assert.equal(env.api.hitTest(10, 50), null);
  assert.equal(env.api.hitTest(100, 50), 's');
});

test('props: the rotation knob rotates one element, snaps with Shift and undoes in one step', () => {
  const env = boardWith({ s: { type: 'shape', x: 0, y: 0, w: 100, h: 100 } });
  env.board.select(['s']);
  const knob = env.find('wb-rot');
  assert.ok(knob, 'knob');
  const target = { closest: (sel) => (sel.includes('.wb-handle') ? knob : null) };
  drag(env, [50, -28], [150, 30], { target });
  assert.equal(env.board.state.elements.s.rotation, 79);
  drag(env, [50, -28], [150, 30], { target, shiftKey: true });
  assert.equal(env.board.state.elements.s.rotation, 75);
  env.board.undo();
  assert.equal(env.board.state.elements.s.rotation, 79);
  env.board.undo();
  assert.equal(env.board.state.elements.s.rotation, undefined);
  const two = boardWith({ a: { type: 'shape', x: 0, y: 0 }, b: { type: 'shape', x: 300, y: 0 }, i: { type: 'arrow', from: 'a', to: 'b' } });
  two.board.select(['a', 'b']);
  assert.equal(two.find('wb-rot'), null);
  two.board.select(['i']);
  assert.equal(two.find('wb-rot'), null);
});

test('props: bar buttons patch every selected element as one undo step', () => {
  const env = boardWith({ a: { type: 'shape', x: 0, y: 0 }, b: { type: 'shape', x: 300, y: 0, kind: 'ellipse' } });
  env.board.select(['a', 'b']);
  const bar = env.find('wb-props');
  assert.equal(bar.hidden, false);
  byLabel(env, 'Chữ đậm').fire('click');
  byLabel(env, 'Nét đứt').fire('click');
  byLabel(env, 'Độ dày 8').fire('click');
  const els = plain(env.board.state.elements);
  for (const id of ['a', 'b']) {
    assert.equal(els[id].bold, true);
    assert.equal(els[id].lineStyle, 'dashed');
    assert.equal(els[id].strokeWidth, 8);
  }
  env.board.undo();
  assert.equal(env.board.state.elements.a.strokeWidth, undefined);
  assert.equal(env.board.state.elements.b.strokeWidth, undefined);
  assert.equal(env.board.state.elements.a.lineStyle, 'dashed');
  byLabel(env, 'Chữ đậm').fire('click');
  assert.equal(env.board.state.elements.a.bold, undefined);
});

test('props: one colour row opens at a time and closes after a pick', () => {
  const env = boardWith({ a: { type: 'shape', x: 0, y: 0 } });
  env.board.select(['a']);
  const rowOf = (label) => byLabel(env, label).parentNode;
  byLabel(env, 'Nền').fire('click');
  assert.equal(rowOf('Nền xanh dương').hidden, false);
  byLabel(env, 'Màu nét').fire('click');
  assert.equal(rowOf('Nền xanh dương').hidden, true);
  assert.equal(rowOf('Màu nét đỏ').hidden, false);
  byLabel(env, 'Màu nét đỏ').fire('click');
  assert.equal(rowOf('Màu nét đỏ').hidden, true);
});

test('props: a custom colour previewed without a change event is committed on blur', () => {
  const env = boardWith({ a: { type: 'shape', x: 0, y: 0 } });
  env.board.select(['a']);
  const custom = byLabel(env, 'Nền tuỳ chọn');
  custom.value = '#123456';
  custom.fire('input');
  custom.fire('blur');
  assert.equal(env.board.state.elements.a.color, '#123456');
  assert.equal(env.board.undoStack.length, 1);
  env.board.undo();
  assert.equal(env.board.state.elements.a.color, undefined);
});

test('props: colours, custom hex, font size, align, kind and opacity', () => {
  const env = boardWith({ a: { type: 'shape', x: 0, y: 0, hollow: true } });
  env.board.select(['a']);
  byLabel(env, 'Nền xanh dương').fire('click');
  assert.equal(env.board.state.elements.a.color, 'blue');
  assert.equal(env.board.state.elements.a.hollow, undefined);
  const custom = byLabel(env, 'Nền tuỳ chọn');
  custom.value = '#12AB34';
  custom.fire('input');
  custom.fire('change');
  assert.equal(env.board.state.elements.a.color, '#12AB34');
  custom.value = 'red';
  custom.fire('change');
  assert.equal(env.board.state.elements.a.color, '#12AB34');
  byLabel(env, 'Màu nét đất nung').fire('click');
  assert.equal(env.board.state.elements.a.stroke, 'terracotta');
  const size = byLabel(env, 'Cỡ chữ');
  size.value = 'title';
  size.fire('change');
  assert.equal(env.board.state.elements.a.size, 'title');
  byLabel(env, 'Chữ căn phải').fire('click');
  assert.equal(env.board.state.elements.a.textAlign, 'right');
  const kind = byLabel(env, 'Đổi hình');
  kind.value = 'star';
  kind.fire('change');
  assert.equal(env.board.state.elements.a.kind, 'star');
  const op = byLabel(env, 'Độ mờ');
  op.value = '40';
  op.fire('input');
  op.value = '30';
  op.fire('input');
  op.fire('change');
  assert.equal(env.board.state.elements.a.opacity, 0.3);
  env.board.undo();
  assert.equal(env.board.state.elements.a.opacity, undefined);
  op.value = '100';
  op.fire('input');
  op.fire('change');
  assert.equal(env.board.state.elements.a.opacity, undefined);
});

test('props: arrow heads write headStart/headEnd on arrows and lines; line style clears dash', () => {
  const env = boardWith({
    a: { type: 'arrow', from: [0, 0], to: [100, 0], dash: true },
    l: { type: 'line', x: 0, y: 100, points: [0, 0, 100, 0] },
  });
  env.board.select(['a', 'l']);
  byLabel(env, 'Đầu: chấm').fire('click');
  byLabel(env, 'Cuối: không').fire('click');
  byLabel(env, 'Nét liền').fire('click');
  const els = plain(env.board.state.elements);
  assert.equal(els.a.heads, undefined);
  assert.equal(els.a.headStart, 'dot');
  assert.equal(els.a.headEnd, 'none');
  assert.equal(els.a.dash, undefined);
  assert.equal(els.a.lineStyle, 'solid');
  assert.equal(els.l.headStart, 'dot');
  assert.equal(els.l.headEnd, 'none');
  env.board.select(['a']);
  assert.equal(byLabel(env, 'Đầu: chấm').attrs['aria-pressed'], 'true');
  byLabel(env, 'Cuối: chân gà không hoặc một').fire('click');
  assert.equal(plain(env.board.state.elements).a.headEnd, 'crow-zero-one');
});

test('props: the bar stays hidden for viewers and for other tools; Ctrl+B toggles bold', () => {
  const ro = boardWith({ a: { type: 'shape', x: 0, y: 0 } }, VIEWER);
  ro.board.select(['a']);
  assert.equal(ro.find('wb-props').hidden, true);
  assert.equal(ro.find('wb-rot'), null);
  let prevented = false;
  ro.emitDoc('keydown', { key: 'b', ctrlKey: true, target: null, preventDefault() { prevented = true; } });
  assert.equal(prevented, false);
  const env = boardWith({ a: { type: 'shape', x: 0, y: 0 }, i: { type: 'image', x: 0, y: 0, src: 'data:image/png;base64,AA' } });
  env.board.select(['a']);
  env.board.setTool('pen');
  assert.equal(env.find('wb-props').hidden, true);
  env.board.setTool('select');
  env.emitDoc('keydown', { key: 'b', metaKey: true, target: null, preventDefault() {} });
  assert.equal(env.board.state.elements.a.bold, true);
  env.board.select(['i']);
  assert.equal(env.find('wb-props').hidden, false);
  assert.equal(byLabel(env, 'Chữ đậm').parentNode.hidden, true);
});

test('props: the text editor follows bold', () => {
  const env = boardWith({ a: { type: 'shape', x: 0, y: 0, text: 'hi', bold: true } });
  env.board.startEdit('a');
  assert.equal(env.find('wb-editor').style.fontWeight, '700');
});
