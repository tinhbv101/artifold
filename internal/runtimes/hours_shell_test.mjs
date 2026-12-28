import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';

const SRC = readFileSync(new URL('../web/static/hours.js', import.meta.url), 'utf8');

function open({ trusted = true, edit = true, active = true } = {}) {
  const on = {}, asked = [], greeted = [], focused = [], s = { trusted, active };
  const listen = (k, f) => (on[k] ||= []).push(f);
  const win = { postMessage: (m) => greeted.push(m) };
  const frame = { contentWindow: win, addEventListener: (k, f) => listen('frame:' + k, f) };
  const field = { focus: () => focused.push('field') }, alert = { focus: () => focused.push('alert') };
  const body = { innerHTML: 'đang tải', error: false, querySelector: (q) => (q === '[role=alert]' ? (body.error ? alert : null) : field) };
  const dlg = { open: false, dataset: {}, showModal() { this.open = true; }, close() { this.open = false; }, addEventListener: (k, f) => listen('dlg:' + k, f) };
  const dataset = { hours: '/a/p1/hours/card', ...(edit ? { hoursEdit: '' } : {}) };
  const document = { querySelector: () => ({ dataset, querySelector: () => frame }), getElementById: (id) => ({ hours: dlg, 'hours-body': body })[id], addEventListener: listen };
  const window = { TPFrameTrusted: () => s.trusted, htmx: { ajax: (...a) => asked.push(a) }, addEventListener: listen };
  const navigator = { get userActivation() { return { isActive: s.active }; } };
  vm.runInNewContext(SRC, { window, document, navigator });
  const fire = (k, e) => (on[k] || []).forEach((f) => f(e));
  return { s, win, dlg, body, asked, greeted, focused, fire, say: (data, source = win) => fire('message', { source, data }),
    swap: (card, status = 200, type = 'text/html; charset=utf-8', target = body) => {
      const detail = { target, shouldSwap: status < 400, isError: status >= 400, requestConfig: { parameters: { card } }, xhr: { status, getResponseHeader: () => type } };
      fire('htmx:beforeSwap', { detail });
      return [detail.shouldSwap, detail.isError];
    } };
}

const plain = (v) => JSON.parse(JSON.stringify(v));

test('the frame hears that hours can be logged, at once and after every load, and only while it is trusted', () => {
  const p = open();
  p.fire('frame:load');
  assert.deepEqual(plain(p.greeted), [{ k: 'hours-ready', edit: true }, { k: 'hours-ready', edit: true }]);
  assert.deepEqual(plain(open({ edit: false }).greeted), [{ k: 'hours-ready', edit: false }]);
  assert.deepEqual(open({ trusted: false }).greeted, []);
});

test('a click on a card opens its dialog; anything else is ignored', () => {
  const p = open();
  for (const [data, source] of [[{ k: 'hours', id: 'k' }, {}], [{ k: 'hours', id: 'a/../b' }], [{ k: 'hours', id: 5 }], [{ k: 'hours', id: 'x'.repeat(41) }], [null], [{ k: 'remind', id: 'k' }]]) p.say(data, source);
  p.s.active = false;
  p.say({ k: 'hours', id: 'k' });
  p.s.active = true;
  p.s.trusted = false;
  p.say({ k: 'hours', id: 'k' });
  assert.equal(p.dlg.open, false);
  assert.deepEqual(p.asked, []);
  p.s.trusted = true;
  p.say({ k: 'hours', id: 'k-1' });
  assert.equal(p.dlg.open, true);
  assert.deepEqual(plain(p.asked), [['GET', '/a/p1/hours/card', { target: '#hours-body', swap: 'innerHTML', values: { card: 'k-1' } }]]);
});

test('the answer for the card before does not land in the dialog of the next one', () => {
  const p = open();
  p.say({ k: 'hours', id: 'one' });
  p.body.innerHTML = 'giờ của thẻ một';
  p.say({ k: 'hours', id: 'two' });
  assert.equal(p.body.innerHTML, 'đang tải');
  assert.deepEqual(p.swap('one'), [false, false]);
  assert.deepEqual(p.swap('two'), [true, false]);
});

test('a refused form is shown again with its reason; other errors stay toasts', () => {
  const p = open();
  p.say({ k: 'hours', id: 'k' });
  assert.deepEqual(p.swap('k', 400), [true, false]);
  assert.deepEqual(p.swap('k', 409), [true, false]);
  assert.deepEqual(p.swap('k', 400, 'text/plain; charset=utf-8'), [false, true]);
  assert.deepEqual(p.swap('k', 404), [false, true]);
  assert.deepEqual(p.swap('k', 400, 'text/html', {}), [false, true]);
  p.fire('htmx:afterSwap', { detail: { target: p.body } });
  p.body.error = true;
  p.fire('htmx:afterSwap', { detail: { target: p.body } });
  p.dlg.open = false;
  p.fire('htmx:afterSwap', { detail: { target: p.body } });
  assert.deepEqual(p.focused, ['field', 'alert']);
});
