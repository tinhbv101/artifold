import { test } from 'node:test';
import assert from 'node:assert/strict';
import vm from 'node:vm';
import { readFileSync } from 'node:fs';

const SRC = readFileSync(new URL('../web/static/tour.js', import.meta.url), 'utf8');

function el(props = {}) {
  const on = {};
  return {
    hidden: false, textContent: '', dataset: {}, ...props,
    addEventListener: (type, fn) => { on[type] = fn; },
    fire: (type, e = {}) => on[type]?.({ preventDefault() {}, stopPropagation() {}, ...e }),
    focus() { this.doc.activeElement = this; },
  };
}

function page({ steps = 3, ok = true } = {}) {
  const doc = { activeElement: null };
  const mk = (p) => Object.assign(el(p), { doc });
  const items = Array.from({ length: steps }, (_, i) => mk({ textContent: `  Bước ${i + 1}\n  nội dung ` }));
  const parts = {
    '[data-tour-form]': mk({ action: '/tours/list/done' }), '[data-tour-status]': mk(), '[data-tour-count]': mk(),
    '[data-tour-back]': mk({ hidden: true }), '[data-tour-next]': mk({ hidden: true }), '[data-tour-skip]': mk(), '[data-tour-done]': mk({ hidden: true }),
  };
  const title = mk({ tabIndex: 0 });
  const root = Object.assign(mk(), {
    removed: false,
    querySelector: (s) => parts[s],
    querySelectorAll: () => items,
    contains: (x) => Object.values(parts).includes(x),
    remove() { this.removed = true; },
  });
  Object.assign(doc, { querySelector: (s) => (s === 'h1' ? title : root) });
  const sent = [], toasts = [];
  vm.runInContext(SRC, vm.createContext({
    document: doc, FormData: class { constructor(f) { this.f = f; } }, URLSearchParams: class { constructor(f) { this.f = f; } },
    fetch: async (url, init) => { sent.push({ url, method: init.method }); return { ok, text: async () => 'lỗi' }; },
    window: { dispatchEvent: (e) => toasts.push(e.detail) }, CustomEvent: class { constructor(t, o) { this.detail = o.detail; } },
  }));
  return { doc, root, items, title, sent, toasts, p: (n) => parts[`[data-tour-${n}]`] };
}
const settle = () => new Promise((r) => setTimeout(r, 0));

test('tour.js: one step at a time, announced, without taking focus on load', () => {
  const s = page();
  assert.deepEqual(s.items.map((x) => x.hidden), [false, true, true]);
  assert.equal(s.p('status').textContent, '1/3 Bước 1 nội dung');
  assert.equal(s.doc.activeElement, null);
  assert.equal(s.p('back').hidden, true);
  assert.equal(s.p('next').hidden, false);
  assert.equal(s.p('done').hidden, true);
});

test('tour.js: next and back keep focus on a visible button', () => {
  const s = page();
  s.p('next').focus();
  s.p('next').fire('click');
  assert.deepEqual(s.items.map((x) => x.hidden), [true, false, true]);
  assert.equal(s.doc.activeElement, s.p('next'));
  s.p('next').fire('click');
  assert.equal(s.p('next').hidden, true);
  assert.equal(s.p('skip').hidden, true);
  assert.equal(s.p('done').hidden, false);
  assert.equal(s.doc.activeElement, s.p('done'));
  s.p('back').fire('click');
  s.p('back').focus();
  s.p('back').fire('click');
  assert.equal(s.p('back').hidden, true);
  assert.equal(s.doc.activeElement, s.p('next'));
});

test('tour.js: Escape or submit saves the state, then closes and moves focus to the page title', async () => {
  for (const close of [(s) => s.root.fire('keydown', { key: 'Escape' }), (s) => s.p('form').fire('submit')]) {
    const s = page();
    s.p('next').focus();
    close(s);
    await settle();
    assert.deepEqual(s.sent, [{ url: '/tours/list/done', method: 'POST' }]);
    assert.equal(s.root.removed, true);
    assert.equal(s.doc.activeElement, s.title);
  }
});

test('tour.js: a failed save keeps the tour and shows why', async () => {
  const s = page({ ok: false });
  s.p('form').fire('submit');
  await settle();
  assert.equal(s.root.removed, false);
  assert.deepEqual(s.toasts, ['lỗi']);
});
