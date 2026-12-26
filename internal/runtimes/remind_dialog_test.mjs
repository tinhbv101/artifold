import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';

const src = fs.readFileSync(new URL('../web/static/app.js', import.meta.url), 'utf8');

function page() {
  const on = {}, pending = [], reloads = [], toasts = [];
  const node = () => ({ hidden: true, textContent: '', disabled: false, focus() {} });
  const alert = node(), save = node(), title = node(), field = () => ({ value: '' });
  const f = { ref: field(), at: field(), note: field(), local: field(), when: { value: 'hour' } };
  let action = '';
  const form = { elements: f, reset() {}, dispatchEvent() {}, matches: (s) => s === '[data-remind-form]', closest: () => dlg, querySelectorAll: () => [], querySelector: node,
    getAttribute: () => action, setAttribute: (_, v) => { action = v; } };
  const dlg = { open: false, dataset: { add: 'add', edit: 'edit' }, showModal() { this.open = true; }, close() { this.open = false; },
    querySelector: (s) => ({ '[data-remind-form]': form, '#remind-title': title, '[data-remind-error]': alert, '[data-remind-save]': save })[s] };
  const document = { documentElement: { dataset: {}, lang: 'vi', classList: { toggle() {} } }, addEventListener: (k, h) => (on[k] ||= []).push(h), querySelector: () => null, querySelectorAll: () => [],
    getElementById: (id) => (id === 'remind' ? dlg : null), cookie: '' };
  const location = { hash: '', reload: () => reloads.push(1) };
  const window = { addEventListener() {}, location, dispatchEvent: (e) => toasts.push(e) };
  const ctx = { document, window, location, matchMedia: () => ({ matches: false, addEventListener() {} }), localStorage: { getItem: () => null, setItem() {} }, navigator: {},
    fetch: (url) => new Promise((done) => pending.push({ url, answer: (ok, text = '') => done({ ok, status: ok ? 204 : 400, headers: { get: () => null }, text: async () => text }) })),
    CustomEvent: class { constructor(k, o) { Object.assign(this, { k }, o); } }, Event: class {}, FormData: class { *[Symbol.iterator]() {} }, URLSearchParams, URL, Date, Intl, TypeError, setTimeout, clearTimeout, setInterval() {}, console };
  ctx.globalThis = ctx;
  vm.runInNewContext(src, ctx);
  const target = (hit, dataset) => ({ id: '', dataset, closest: (s) => (s === hit ? { dataset, closest: () => null } : null) });
  return { dlg, alert, save, f, pending, reloads, toasts, action: () => action,
    open: (remind, at) => on.click.forEach((h) => h({ target: target('[data-remind]', { remind, at }) })),
    cancel: () => dlg.close(),
    submit: () => on.submit.forEach((h) => h({ target: form, preventDefault() {} })),
    settle: () => new Promise((r) => setTimeout(r, 10)) };
}

for (const [name, url, ok] of [['saved', '/a/1/reminders', true], ['changed', '/reminders/4', true], ['refused', '/a/1/reminders', false]]) {
  test(`a late answer (${name}) of a cancelled save leaves the dialog of the next target alone`, async () => {
    const p = page();
    p.open(url, '2030-01-01T09:00:00Z');
    p.submit();
    assert.equal(p.pending.length, 1);
    p.cancel();
    p.open('/a/2/reminders');
    assert.equal(p.save.disabled, false);
    p.f.at.value = 'mine';
    p.pending[0].answer(ok, 'lỗi cũ');
    await p.settle();
    assert.equal(p.dlg.open, true);
    assert.equal(p.alert.hidden, true);
    assert.equal(p.f.at.value, 'mine');
    assert.deepEqual(p.reloads, []);
    assert.equal(p.action(), '/a/2/reminders');
  });
}

test('a save still running for the second target stays locked when the first answer arrives', async () => {
  const p = page();
  p.open('/a/1/reminders');
  p.submit();
  p.open('/a/2/reminders');
  p.submit();
  p.pending[0].answer(true);
  await p.settle();
  assert.deepEqual([p.save.disabled, p.dlg.open], [true, true]);
  p.pending[1].answer(true);
  await p.settle();
  assert.deepEqual([p.save.disabled, p.dlg.open], [false, false]);
});

test('an answer in time closes the dialog, or says what is wrong', async () => {
  const p = page();
  p.open('/reminders/4', '2030-01-01T09:00:00Z');
  p.submit();
  p.pending[0].answer(false, 'giờ sai');
  await p.settle();
  assert.deepEqual([p.dlg.open, p.alert.hidden, p.alert.textContent, p.f.at.value], [true, false, 'giờ sai', '']);
  p.submit();
  p.pending[1].answer(true);
  await p.settle();
  assert.deepEqual([p.dlg.open, p.reloads.length], [false, 1]);
});
