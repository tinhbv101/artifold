import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';

const window = {};
const ctx = { window, document: { readyState: 'loading', addEventListener() {} } };
vm.createContext(ctx);
vm.runInContext(readFileSync(new URL('./files/attach-viewer@1.js', import.meta.url), 'utf8'), ctx);
const V = window.AttachViewer;
const plain = (v) => JSON.parse(JSON.stringify(v));
const close = (a, b) => {
  for (const k of Object.keys(b)) assert.ok(Math.abs(a[k] - b[k]) < 1e-9, `${k}: ${a[k]} != ${b[k]}`);
};

test('a drag becomes a rect in page fractions, whatever the zoom', () => {
  for (const zoom of [0.5, 1, 1.75, 3]) {
    const w = 600 * zoom, h = 800 * zoom;
    const r = V.normRect({ x: 60 * zoom, y: 80 * zoom }, { x: 180 * zoom, y: 240 * zoom }, w, h);
    close(r, { x: 0.1, y: 0.1, w: 0.2, h: 0.2 });
  }
});

test('dragging up and left gives the same rect as down and right', () => {
  const a = V.normRect({ x: 300, y: 400 }, { x: 150, y: 100 }, 600, 800);
  const b = V.normRect({ x: 150, y: 100 }, { x: 300, y: 400 }, 600, 800);
  assert.deepEqual(plain(a), plain(b));
  close(a, { x: 0.25, y: 0.125, w: 0.25, h: 0.375 });
});

test('a drag past the page edge is clamped to the page', () => {
  const r = V.normRect({ x: -50, y: 700 }, { x: 900, y: 1200 }, 600, 800);
  close(r, { x: 0, y: 0.875, w: 1, h: 0.125 });
  assert.ok(r.x + r.w <= 1 && r.y + r.h <= 1);
});

test('a rect maps back to pixels at another zoom and round-trips', () => {
  const r = V.normRect({ x: 33, y: 47 }, { x: 211, y: 391 }, 612, 792);
  for (const zoom of [0.75, 1, 2.5]) {
    const box = V.toBox(r, 612 * zoom, 792 * zoom);
    close(box, { left: 33 * zoom, top: 47 * zoom, width: 178 * zoom, height: 344 * zoom });
    close(V.normRect({ x: box.left, y: box.top }, { x: box.left + box.width, y: box.top + box.height }, 612 * zoom, 792 * zoom), r);
  }
});

test('a click without a drag is too small to pin', () => {
  assert.equal(V.tooSmall(V.normRect({ x: 10, y: 10 }, { x: 12, y: 13 }, 600, 800), 600, 800), true);
  assert.equal(V.tooSmall(V.normRect({ x: 10, y: 10 }, { x: 40, y: 40 }, 600, 800), 600, 800), false);
});

test('zoom steps stay within bounds', () => {
  assert.equal(V.stepZoom(1, 1), 1.25);
  assert.equal(V.stepZoom(1, -1), 0.8);
  assert.equal(V.stepZoom(4, 1), 4);
  assert.equal(V.stepZoom(0.25, -1), 0.25);
});

test('threads group replies under their root, oldest first', () => {
  const t = V.threads([
    { id: 3, parent: 1, body: 'b' },
    { id: 1, page: 2, body: 'root' },
    { id: 2, page: 1, body: 'other' },
    { id: 4, parent: 9, body: 'orphan' },
  ]);
  assert.deepEqual(plain(t.map((x) => [x.root.id, x.replies.map((r) => r.id)])), [[1, [3]], [2, []]]);
  assert.deepEqual(plain(V.threads([]).length), 0);
});

test('a region can be moved and resized with the arrow keys, inside the page', () => {
  const r = { x: 0.35, y: 0.35, w: 0.3, h: 0.3 };
  close(V.nudgeRect(r, 'ArrowRight', false), { x: 0.37, y: 0.35, w: 0.3, h: 0.3 });
  close(V.nudgeRect(r, 'ArrowUp', true), { x: 0.35, y: 0.35, w: 0.3, h: 0.28 });
  close(V.nudgeRect({ ...r, x: 0.7 }, 'ArrowRight', false), { x: 0.7, y: 0.35 });
  close(V.nudgeRect({ ...r, h: 0.04 }, 'ArrowUp', true), { h: 0.04 });
  assert.equal(V.nudgeRect(r, 'a', false), null);
});

test('the address says which page or comment to open first', () => {
  assert.deepEqual(plain(V.placeOf('#page=12')), { page: 12, comment: 0 });
  assert.deepEqual(plain(V.placeOf('#comment=7')), { page: 0, comment: 7 });
  for (const hash of ['', '#', '#page=', '#page=-1', '#page=1x', '#page=1&comment=2', '#comment=a', undefined]) {
    assert.deepEqual(plain(V.placeOf(hash)), { page: 0, comment: 0 }, String(hash));
  }
});
