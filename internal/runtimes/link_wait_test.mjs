import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';

const src = fs.readFileSync(new URL('../web/static/app.js', import.meta.url), 'utf8');
const HOUR = 3600000, DAY = 24 * HOUR;

function open({ wait, field, random = 0 } = {}) {
  const on = {}, timers = [], visited = [];
  let now = Date.UTC(2026, 11, 25), hidden = false;
  class Clock extends Date {
    constructor(...a) { super(...(a.length ? a : [now])); }
    static now() { return now; }
  }
  const box = wait && { dataset: { waitMs: String(wait), href: '/p/TOK?embed=1' } };
  const none = new Proxy(function () {}, { get: (_, k) => (k === Symbol.toPrimitive ? () => '' : none), apply: () => none, set: () => true });
  const document = { documentElement: { dataset: {}, lang: 'vi', classList: none, style: none }, get hidden() { return hidden; }, body: none, cookie: '',
    addEventListener: (k, f) => (on[k] ||= []).push(f), getElementById: () => null, createElement: () => none,
    querySelector: (s) => (s === '[data-wait-ms]' ? box ?? null : null), querySelectorAll: (s) => (s === 'input[type="datetime-local"][data-sends]' && field ? [field] : []) };
  const location = { hash: '', origin: 'http://a', pathname: '/', search: '', replace: (u) => visited.push(u) };
  const window = { addEventListener() {}, location, matchMedia: () => ({ matches: false, addEventListener() {} }) };
  const math = Object.create(Math, { random: { value: () => random } });
  vm.runInNewContext(src, { Math: math, window, document, location, Date: Clock, matchMedia: window.matchMedia, localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    navigator: {}, URL, URLSearchParams, Intl, console, setInterval() {}, clearInterval() {}, setTimeout: (f, ms) => timers.push({ f, ms }), clearTimeout: (id) => { if (timers[id - 1]) timers[id - 1].off = true; } });
  const fire = (k, e = {}) => (on[k] || []).forEach((f) => f({ target: { matches: () => false, closest: () => null, dataset: {} }, ...e }));
  return { fire, visited, timers, waited: () => now - Date.UTC(2026, 11, 25), pass: (ms) => { now += ms; }, hide: (v) => { hidden = v; },
    run() { const t = timers.findLast((x) => !x.off && !x.done); t.done = true; now += t.ms; t.f(); } };
}

test('a link that opens in sixty days waits all of them and then opens once', () => {
  const p = open({ wait: 60 * DAY });
  p.fire('DOMContentLoaded');
  let steps = 0;
  while (!p.visited.length && steps < 5000) { p.run(); steps++; }
  assert.equal(steps, 60 * 24);
  assert.ok(p.timers.every((t) => t.ms > 0 && t.ms <= HOUR));
  assert.deepEqual(p.visited, ['/p/TOK?embed=1']);
});

test('a page that slept past the time opens when it is looked at, not before', () => {
  const p = open({ wait: 10 * HOUR });
  p.fire('DOMContentLoaded');
  p.pass(9 * HOUR);
  p.fire('visibilitychange');
  assert.deepEqual(p.visited, []);
  p.pass(2 * HOUR);
  p.hide(true);
  p.fire('visibilitychange');
  assert.deepEqual(p.visited, []);
  p.hide(false);
  p.fire('visibilitychange');
  assert.deepEqual(p.visited, ['/p/TOK?embed=1']);
});

test('visitors come back spread over five seconds, never before the time', () => {
  const waits = [0, 0.5, 0.999].map((random) => {
    const p = open({ wait: 2 * HOUR, random });
    p.fire('DOMContentLoaded');
    while (!p.visited.length) p.run();
    return p.waited() - 2 * HOUR;
  });
  assert.deepEqual(waits.map(Math.round), [0, 2500, 4995]);
});

const control = (type, sends, value, hidden) => ({ type, value, matches: () => false, closest: () => null, dataset: { sends }, form: { elements: { [sends]: hidden } } });

test('the opening time is shown in the local zone and sent in UTC only once someone changes it', () => {
  const opens = { value: '2027-01-31T02:30:45Z', disabled: true };
  const field = control('datetime-local', 'opens', '', opens);
  const p = open({ field });
  p.fire('DOMContentLoaded');
  const at = new Date('2027-01-31T02:30:45Z'), two = (n) => String(n).padStart(2, '0');
  assert.equal(field.value, `${at.getFullYear()}-${two(at.getMonth() + 1)}-${two(at.getDate())}T${two(at.getHours())}:${two(at.getMinutes())}`);
  assert.deepEqual(opens, { value: '2027-01-31T02:30:45Z', disabled: true });
  field.value = '2027-02-01T09:00';
  p.fire('input', { target: field });
  assert.deepEqual(opens, { value: new Date('2027-02-01T09:00').toISOString(), disabled: false });
  field.value = '';
  p.fire('input', { target: field });
  assert.deepEqual(opens, { value: '', disabled: false });
});

test('the last day and guest comments are sent only once someone changes them', () => {
  const p = open();
  const expires = { value: '', disabled: true }, guests = { value: '', disabled: true };
  p.fire('input', { target: control('date', 'expires', '2027-02-01', expires) });
  assert.deepEqual(expires, { value: '2027-02-01', disabled: false });
  const box = control('checkbox', 'guests', 'on', guests);
  box.checked = true;
  p.fire('input', { target: box });
  assert.deepEqual(guests, { value: '1', disabled: false });
  box.checked = false;
  p.fire('input', { target: box });
  assert.deepEqual(guests, { value: '0', disabled: false });
});
