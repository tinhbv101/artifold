import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';

const src = fs.readFileSync(new URL('../web/static/app.js', import.meta.url), 'utf8');
const here = Intl.DateTimeFormat().resolvedOptions().timeZone;

function visit(cookies, { shown, keeps = true } = {}) {
  const ready = [], reloads = [], fold = { addEventListener() {}, setAttribute() {}, getAttribute: () => "", dataset: {} };
  const side = { querySelector: () => fold, querySelectorAll: () => [], addEventListener() {} };
  const document = { documentElement: { dataset: {}, classList: { toggle() {} } }, querySelectorAll: () => [],
    addEventListener: (k, h) => k === 'DOMContentLoaded' && ready.push(h),
    getElementById: (id) => (id === 'sidebar' ? side : null),
    querySelector: (s) => (s === '[data-zone]' && shown !== undefined ? { dataset: { zone: shown } } : null),
    get cookie() { return [...cookies].map((c) => c.join('=')).join('; '); },
    set cookie(line) { if (keeps) cookies.set(...line.split(';')[0].split('=')); } };
  const location = { hash: '', pathname: '/my-work', protocol: 'http:', reload: () => reloads.push(1) };
  const window = { addEventListener() {}, location };
  vm.runInNewContext(src, { document, window, location, matchMedia: () => ({ matches: false, addEventListener() {} }), localStorage: { getItem: () => null, setItem() {} },
    navigator: {}, URL, Date, Intl, setTimeout, setInterval() {}, console });
  ready.forEach((h) => h());
  return reloads.length;
}

test('a screen drawn without the zone is drawn once more, and never again', () => {
  const cookies = new Map();
  assert.equal(visit(cookies, { shown: '' }), 1);
  assert.equal(cookies.get('tz'), encodeURIComponent(here));
  assert.equal(visit(cookies, { shown: here }), 0);
});

test('a server that reads another zone than the kept cookie does not make a loop', () => {
  assert.equal(visit(new Map([['tz', encodeURIComponent(here)]]), { shown: 'Elsewhere/Zone' }), 0);
});

test('without a place for cookies, or on a screen without days, nothing is reloaded', () => {
  assert.equal(visit(new Map(), { shown: '', keeps: false }), 0);
  assert.equal(visit(new Map()), 0);
});
