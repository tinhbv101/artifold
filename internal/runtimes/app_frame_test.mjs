import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';

const src = fs.readFileSync(new URL('../web/static/app.js', import.meta.url), 'utf8');

function open(dataset, { active = true, elements = () => null, htmx } = {}) {
  const doc = {}, win = {}, loads = [], comps = {}, posted = [], fetched = [], visited = [], ticks = [], store = new Map();
  const el = () => new Proxy(function () {}, { get: (_, k) => (k === Symbol.toPrimitive ? () => '' : k === 'forEach' ? () => {} : k === 'contains' ? () => false : el()), apply: () => el(), set: () => true });
  const frame = { tagName: 'IFRAME', hasAttribute: () => true, addEventListener: (k, f) => { if (k === 'load') loads.push(f); }, getAttribute: () => 'http://c/t/V1/index.html', src: 'http://c/t/V1/index.html', contentWindow: { postMessage: (m) => posted.push(m) } };
  const document = { documentElement: { dataset: {}, classList: { toggle() {}, contains: () => false, add() {}, remove() {} }, style: { setProperty() {} } }, visibilityState: 'visible',
    addEventListener: (k, f) => (doc[k] ||= []).push(f), querySelector: () => null, querySelectorAll: () => [], getElementById: elements, createElement: () => el(), body: el(), cookie: '' };
  const localStorage = { getItem: (k) => store.get(k) ?? null, setItem: (k, v) => store.set(k, v), removeItem: (k) => store.delete(k) };
  const ctx = { document, localStorage, matchMedia: () => ({ matches: false, addEventListener() {} }), location: { hash: '', origin: 'http://a', assign: (u) => visited.push(u) },
    fetch: async (u) => { fetched.push(u); return { ok: true, status: 200, json: async () => ({ url: 'http://c/t/NEW/index.html', shell: true, version: 7, people: [] }), blob: async () => ({}), headers: { get: () => '' } }; },
    Alpine: { data: (n, f) => { comps[n] = f; }, store() {} }, CustomEvent: class {}, URL, URLSearchParams, FormData, setTimeout, clearTimeout, setInterval: (f) => { ticks.push(f); }, clearInterval() {}, WeakMap, Date, console, navigator: { userActivation: { isActive: active } }, history: {} };
  ctx.window = { addEventListener: (k, f) => (win[k] ||= []).push(f), dispatchEvent() {}, location: ctx.location };
  ctx.window.htmx = ctx.htmx = htmx;
  ctx.globalThis = ctx;
  vm.runInNewContext(src, ctx);
  for (const f of doc['alpine:init'] || []) f();
  const c = comps.frame();
  c.$root = { addEventListener() {}, dataset: { endpoint: '/a/ID/frame-url', refreshMs: '1000', ...dataset }, classList: { toggle() {}, remove() {}, contains: () => false }, querySelector: () => null };
  c.$refs = { frame };
  c.init();
  const load = () => { for (const f of [...(doc.load || []), ...loads]) f({ target: frame }); };
  load();
  const fire = (k, e) => { for (const f of doc[k] || []) f(e); };
  return { c, fire, context: ctx, posted, fetched, visited, ticks, store, load, tick: () => new Promise((r) => setTimeout(r, 20)),
    say: (data) => { for (const f of win.message || []) f({ source: frame.contentWindow, data }); } };
}

test('a form token is asked for the version the frame was loaded with, without the claim', async () => {
  const a = open({ form: '', frameVersion: '1' });
  a.say({ k: 'form-token', n: 1 });
  await a.tick();
  assert.deepEqual(a.fetched, ['/a/ID/frame-url?v=1']);
  assert.equal(a.posted.at(-1).k, 'form-token');
  await a.c.reload();
  assert.equal(a.fetched.at(-1), '/a/ID/frame-url?own=1');
  a.load();
  a.say({ k: 'form-token', n: 2 });
  await a.tick();
  assert.equal(a.fetched.at(-1), '/a/ID/frame-url?v=7');
});

test('an old version and a public page ask for their form token too', async () => {
  const old = open({ form: '', endpoint: '/a/ID/frame-url?v=3', frameVersion: '3' });
  old.say({ k: 'form-token', n: 1 });
  const pub = open({ form: '', endpoint: '/p/TOK/frame-url' });
  pub.say({ k: 'form-token', n: 1 });
  await pub.tick();
  assert.deepEqual([...old.fetched, ...pub.fetched], ['/a/ID/frame-url?v=3', '/p/TOK/frame-url']);
});

const PAGE = '0a1b2c3d-0000-4000-8000-00000000000a';

test('a frame opens another page only after a click', () => {
  const quiet = open({ live: '', people: '/a/ID/people' }, { active: false });
  quiet.say({ k: 'open-page', id: PAGE });
  assert.deepEqual(quiet.visited, []);
  const clicked = open({ live: '', people: '/a/ID/people' });
  clicked.say({ k: 'open-page', id: PAGE });
  assert.deepEqual(clicked.visited, ['/a/' + PAGE]);
});

test('a frame that navigated itself away gets no page change and no export', async () => {
  const a = open({ live: '', people: '/a/ID/people', exportPng: '/a/ID/export.png' });
  await a.tick();
  a.load();
  const before = a.fetched.length;
  a.say({ k: 'open-page', id: PAGE });
  a.say({ k: 'export-png', artboard: 'a1' });
  await a.tick();
  assert.deepEqual(a.visited, []);
  assert.equal(a.fetched.length, before);
});

test('a document frame gets the glossary, fresh after a while away and gone with the access', async () => {
  const a = open({ live: '', glossary: '/a/ID/glossary', glossaryForm: '/glossary/form?workspace=3' }), doc = a.context.document, said = () => a.posted.filter((m) => m.k === 'glossary');
  let answer = { ok: true, status: 200, json: async () => ({ on: true, terms: [{ id: 1 }] }) }, now = Date.now();
  const tags = [];
  a.context.fetch = async (u, o) => { a.fetched.push(u); tags.push(o.headers['If-None-Match']); return { headers: { get: () => null }, ...answer }; };
  a.context.Date = { now: () => now };
  const back = async (ms) => { now += ms; a.fire('visibilitychange', {}); await a.tick(); };
  await a.tick();
  assert.deepEqual(a.fetched, ['/a/ID/glossary']);
  await back(1000);
  assert.equal(a.fetched.length, 1);
  await back(61000);
  assert.deepEqual(JSON.parse(JSON.stringify(said().at(-1))), { k: 'glossary', on: true, terms: [{ id: 1 }] });
  answer = { ok: false, status: 500 };
  const before = said().length;
  await back(61000);
  assert.equal(said().length, before);
  answer = { ok: false, status: 404 };
  await back(61000);
  assert.deepEqual(JSON.parse(JSON.stringify(said().at(-1))), { k: 'glossary', on: false, terms: [] });
  const asked = a.fetched.length, pass = async (ms) => { now += ms; for (const f of a.ticks) f(); await a.tick(); };
  answer = { ok: true, status: 200, json: async () => ({ on: true, terms: [{ id: 2 }] }) };
  await back(61000);
  answer = { ok: true, status: 200, headers: { get: (k) => (k === 'ETag' ? '"t3"' : null) }, json: async () => ({ on: true, terms: [{ id: 3 }] }) };
  await pass(58000);
  assert.deepEqual(JSON.parse(JSON.stringify(said().at(-1).terms)), [{ id: 3 }], 'a tick less than a minute after the last answer asks too');
  assert.equal(tags.at(-1), undefined);
  answer = { ok: false, status: 304 };
  const heard = said().length;
  await pass(60000);
  assert.equal(tags.at(-1), '"t3"');
  assert.equal(said().length, heard + 1);
  assert.deepEqual(JSON.parse(JSON.stringify(said().at(-1))), { k: 'glossary', on: true, terms: [{ id: 3 }] }, 'unchanged terms stay');
  answer = { ok: false, status: 404 };
  await pass(60000);
  assert.deepEqual(JSON.parse(JSON.stringify(said().at(-1))), { k: 'glossary', on: false, terms: [] });
  await pass(60000);
  assert.equal(tags.at(-1), undefined, 'the tag goes with the access');
  doc.visibilityState = 'hidden';
  await pass(61000);
  assert.equal(a.fetched.length, asked + 5);
  doc.visibilityState = 'visible';
  a.say({ k: 'glossary-add', n: 0, term: 'a&b' });
  assert.deepEqual(a.visited, ['/glossary/form?workspace=3&term=a%26b']);
  a.fire('keydown', { key: 'Escape' });
  assert.equal(a.posted.at(-1).k, 'glossary-close');
  doc.visibilityState = 'hidden';
  const none = open({ live: '' });
  await none.tick();
  none.say({ k: 'glossary-add', n: 0, term: 'x' });
  assert.deepEqual([none.fetched, none.visited], [[], []]);
  const quiet = open({ live: '', glossary: '/g', glossaryForm: '/f?workspace=0' }, { active: false });
  quiet.say({ k: 'glossary-add', n: 0, term: 'x' });
  assert.deepEqual(quiet.visited, []);
});

test('an export needs a click', async () => {
  const a = open({ exportPng: '/a/ID/export.png' }, { active: false });
  a.say({ k: 'export-png', artboard: 'a1' });
  await a.tick();
  assert.deepEqual(a.fetched, []);
});

test('a frame keeps one set of database views, not storage under any number it names', () => {
  const a = open({ live: '', people: '/a/ID/people' });
  for (let who = 5; who < 50; who++) a.say({ k: 'db-views', n: who, who, set: '{}' });
  assert.deepEqual([...a.store.keys()].filter((k) => k.startsWith('db-views:')), ['db-views:/a/ID/frame-url:5']);
});

test('forms and dashboards, which have no people list, still open pages and search them', async () => {
  const a = open({ live: '', pageSearch: '' });
  a.say({ k: 'open-page', id: PAGE });
  a.say({ k: 'page-search', n: 4, q: 'so' });
  await a.tick();
  assert.deepEqual(a.visited, ['/a/' + PAGE]);
  assert.deepEqual([a.posted.at(-1).k, a.posted.at(-1).n], ['page-search', 4]);
  assert.ok(!a.posted.some((m) => m.k === 'people'));
});

test('a refresh of the page list asks for the part, search and number of cards on screen', () => {
  const a = open({});
  const rows = (url, cards) => ({ id: 'rows', querySelector: (s) => (s === '[data-list-url]' && url
    ? { dataset: { listUrl: url }, querySelectorAll: (q) => (q === '.card-item' ? Array(cards) : []) } : null) });
  const ask = (target) => {
    const detail = { path: '/?tab=mine', parameters: {} };
    a.fire('htmx:configRequest', { target, detail });
    return detail;
  };
  assert.deepEqual(ask(rows('/?after=1.5.x&q=quy', 120)), { path: '/?after=1.5.x&q=quy', parameters: { shown: 120 } });
  assert.deepEqual(ask(rows('', 0)), { path: '/?tab=mine', parameters: {} });
  assert.deepEqual(ask({ ...rows('/?q=quy', 60), id: 'search' }), { path: '/?tab=mine', parameters: {} });
});

function lockTab(dataset) {
  const asked = [], els = {}, a = open(dataset, { elements: (id) => els[id] ?? null, htmx: { config: {}, trigger: (n, k) => asked.push([n.id, k]) } });
  for (const id of ['lock-state', 'attachments']) els[id] = { id };
  return { ...a, asked, els };
}

test('a tab asks the server for the lock when its frame tells of a change, and only then', () => {
  const a = lockTab({ live: '', people: '/a/ID/people' });
  a.say({ k: 'lock', on: false });
  assert.deepEqual(a.asked, []);
  a.say({ k: 'lock', on: true });
  assert.deepEqual(a.asked, [['lock-state', 'refresh']]);
  a.els.locked = {};
  a.say({ k: 'lock', on: true });
  assert.equal(a.asked.length, 1);
  a.say({ k: 'lock', on: false });
  assert.equal(a.asked.length, 2);
  a.load();
  a.say({ k: 'lock', on: false });
  assert.equal(a.asked.length, 2, 'a frame that navigated itself away is not heard');
});

test('a page without a live connection asks when its tab is looked at again', () => {
  const a = lockTab({});
  a.context.document.visibilityState = 'hidden';
  a.fire('visibilitychange', {});
  assert.deepEqual(a.asked, []);
  a.context.document.visibilityState = 'visible';
  a.fire('visibilitychange', {});
  assert.deepEqual(a.asked, [['lock-state', 'refresh']]);
  const live = lockTab({ live: '' });
  live.fire('visibilitychange', {});
  assert.deepEqual(live.asked, []);
});

test('the answer about the lock hides what a locked page refuses and brings it back', () => {
  let closed = 0;
  const swapped = { id: 'lock-state', querySelectorAll: () => [] }, dialog = { close: () => closed++ }, edits = { hidden: false, querySelectorAll: () => [dialog] }, badge = { hidden: true };
  const a = lockTab({ live: '' }), find = (q) => (q === '[data-while-open]' ? [edits] : q === '[data-while-locked]' ? [badge] : []);
  a.context.document.querySelectorAll = find;
  a.els.locked = {};
  a.fire('htmx:afterSwap', { target: swapped, detail: { target: swapped } });
  assert.deepEqual([edits.hidden, badge.hidden, closed], [true, false, 1]);
  delete a.els.locked;
  a.fire('htmx:afterSwap', { target: swapped, detail: { target: swapped } });
  assert.deepEqual([edits.hidden, badge.hidden, closed], [false, true, 1]);
});

test('the attachments are loaded again only when the lock changed, so a chosen file is not lost', () => {
  const a = lockTab({}), swapped = { id: 'lock-state', querySelectorAll: () => [] };
  a.context.document.querySelectorAll = () => [];
  a.context.document.visibilityState = 'visible';
  const back = (answer) => {
    a.asked.length = 0;
    a.fire('visibilitychange', {});
    answer();
    a.fire('htmx:afterSwap', { target: swapped, detail: { target: swapped } });
    return a.asked.map(([id]) => id);
  };
  assert.deepEqual(back(() => {}), ['lock-state']);
  assert.deepEqual(back(() => { a.els.locked = {}; }), ['lock-state', 'attachments']);
  assert.deepEqual(back(() => {}), ['lock-state']);
  assert.deepEqual(back(() => { delete a.els.locked; }), ['lock-state', 'attachments']);
});

test('asking for the lock with an ended session does not take the person away from the page', () => {
  const a = lockTab({});
  const stopped = (id, status) => {
    let n = 0;
    a.fire('htmx:beforeOnLoad', { target: { id }, detail: { xhr: { status } }, preventDefault: () => n++ });
    return n;
  };
  assert.deepEqual([stopped('lock-state', 401), stopped('lock-state', 200), stopped('share-body', 401)], [1, 0, 0]);
});

function reminders({ active = true, zone = 'Asia/Ho_Chi_Minh', now, dataset = {}, answer } = {}) {
  process.env.TZ = zone;
  const field = () => ({ value: '', min: '' }), elements = { ref: field(), at: field(), note: field(), local: field(), when: field() };
  const sent = [], focused = [], save = { disabled: false }, alert = { hidden: true, textContent: '' }, title = { textContent: '' }, hints = ['hour', 'tomorrow', 'monday'].map((k) => ({ dataset: { remindAt: k }, textContent: '' }));
  const form = { elements, attrs: {}, matches: (s) => s === '[data-remind-form]', closest: () => dlg, setAttribute(k, v) { this.attrs[k] = v; }, getAttribute(k) { return this.attrs[k]; },
    reset() { for (const f of Object.values(elements)) f.value = ''; elements.when.value = 'hour'; }, dispatchEvent() {}, querySelectorAll: (s) => (s === '[data-remind-at]' ? hints : []), querySelector: (s) => (s === '[name=when]:checked' ? { focus: () => { focused.push(elements.when.value); } } : null) };
  const dlg = { open: false, dataset: { add: 'Nhắc tôi', edit: 'Sửa lời nhắc' }, showModal() { this.open = true; }, close() { this.open = false; }, addEventListener() {},
    querySelector: (s) => ({ '[data-remind-save]': save, '[data-remind-form]': form, '[data-remind-error]': alert, '#remind-title': title })[s] ?? null };
  const a = open({ live: '', reminders: '/a/ID/reminders', ...dataset }, { active, elements: (id) => (id === 'remind' ? dlg : null) });
  const RealDate = Date;
  a.context.Event = class {};
  a.context.FormData = class { constructor(f) { return Object.entries(f.elements).map(([k, v]) => [k, v.value]); } };
  a.context.location.reload = () => a.visited.push('reload');
  if (now) a.context.Date = class extends RealDate { constructor(...x) { super(...(x.length ? x : [now])); } static now() { return +new RealDate(now); } };
  a.context.fetch = async (url, o) => { sent.push({ url, body: Object.fromEntries(o.body) }); if (typeof answer === 'function') return answer(sent.length); return answer ?? { ok: true, status: 204, text: async () => '' }; };
  const submit = async () => { a.fire('submit', { target: form, preventDefault() {} }); await a.tick(); };
  const click = (data, more = {}) => { const b = { dataset: { remind: '/a/ID/reminders', ...data }, closest: () => null, ...more }; a.fire('click', { target: { closest: (s) => (s === '[data-remind]' ? b : null) } }); };
  return { ...a, dlg, form, elements, sent, alert, title, submit, click, save, focused };
}

test('a reminder is sent as an instant: 09:00 where the person is, across a clock change', async () => {
  const cases = [
    ['Asia/Ho_Chi_Minh', '2027-01-01T16:30:00Z', 'tomorrow', '2027-01-02T02:00:00.000Z'],
    ['Asia/Ho_Chi_Minh', '2027-01-01T17:30:00Z', 'tomorrow', '2027-01-03T02:00:00.000Z'],
    ['America/New_York', '2027-03-13T17:00:00Z', 'tomorrow', '2027-03-14T13:00:00.000Z'],
    ['Asia/Ho_Chi_Minh', '2027-01-03T03:00:00Z', 'monday', '2027-01-04T02:00:00.000Z'],
    ['Asia/Ho_Chi_Minh', '2027-01-04T01:00:00Z', 'monday', '2027-01-11T02:00:00.000Z'],
    ['Asia/Ho_Chi_Minh', '2027-01-04T01:00:00Z', 'hour', '2027-01-04T02:00:00.000Z'],
  ];
  for (const [zone, now, when, want] of cases) {
    const r = reminders({ zone, now });
    r.click({ ref: 'c5' });
    assert.ok(r.dlg.open);
    r.elements.when.value = when;
    r.elements.note.value = 'gọi An';
    await r.submit();
    assert.equal(r.sent[0].url, '/a/ID/reminders');
    assert.deepEqual([r.sent[0].body.at, r.sent[0].body.ref, r.sent[0].body.note], [want, 'c5', 'gọi An'], `${zone} ${now} ${when}`);
    assert.equal(r.dlg.open, false);
  }
});

test('changing a reminder starts from its own time and note, and reloads the list', async () => {
  const r = reminders({ now: '2027-01-01T01:00:00Z' });
  r.click({ remind: '/reminders/7', at: '2027-01-05T03:30:00Z', note: 'cũ' });
  assert.deepEqual([r.elements.when.value, r.elements.local.value, r.elements.note.value, r.title.textContent], ['pick', '2027-01-05T10:30', 'cũ', 'Sửa lời nhắc']);
  await r.submit();
  assert.deepEqual([r.sent[0].url, r.sent[0].body.at], ['/reminders/7', '2027-01-05T03:30:00.000Z']);
  assert.deepEqual(r.visited, ['reload']);
});

test('a refused reminder keeps the dialog open and says why', async () => {
  const r = reminders({ answer: { ok: false, status: 400, text: async () => 'giờ nhắc đã qua' } });
  r.click({});
  await r.submit();
  assert.deepEqual([r.dlg.open, r.alert.hidden, r.alert.textContent], [true, false, 'giờ nhắc đã qua']);
});

test('a thread in the frame asks for a reminder only after a click, with a proper id, where the page offers it', () => {
  const quiet = reminders({ active: false });
  quiet.say({ k: 'remind', id: 'c1' });
  assert.equal(quiet.dlg.open, false);
  const bad = reminders();
  bad.say({ k: 'remind', id: 'c1&x=1' });
  bad.say({ k: 'remind', id: 7 });
  assert.equal(bad.dlg.open, false);
  const gone = reminders();
  gone.load();
  gone.say({ k: 'remind', id: 'c1' });
  assert.equal(gone.dlg.open, false);
  const pub = reminders({ dataset: { reminders: undefined } });
  assert.ok(!pub.posted.some((m) => m.k === 'remind-ready'));
  pub.say({ k: 'remind', id: 'c1' });
  assert.equal(pub.dlg.open, false);
  const ok = reminders();
  assert.ok(ok.posted.some((m) => m.k === 'remind-ready'));
  ok.say({ k: 'remind', id: 'k3:c1' });
  assert.deepEqual([ok.dlg.open, ok.elements.ref.value], [true, 'tk3:c1']);
});

test('two taps on save send one reminder, and save works again after a refusal', async () => {
  let done;
  const r = reminders({ answer: () => new Promise((yes) => { done = yes; }) });
  r.click({});
  r.submit();
  assert.equal(r.save.disabled, true);
  await r.submit();
  assert.equal(r.sent.length, 1);
  done({ ok: false, status: 400, text: async () => 'không được' });
  await r.tick();
  assert.deepEqual([r.dlg.open, r.save.disabled], [true, false]);
});

test('saving again after a lost answer asks for the same instant, so the server knows it', async () => {
  const lost = new TypeError('Failed to fetch');
  const r = reminders({ now: '2027-01-01T01:00:00Z', answer: async (n) => { if (n === 1) throw lost; return n === 2 ? { ok: false, status: 400, text: async () => 'đã qua' } : { ok: true, status: 204 }; } });
  r.context.TypeError = TypeError;
  r.click({});
  await r.submit();
  r.context.Date = class extends Date { constructor(...x) { super(...(x.length ? x : ['2027-01-01T01:05:00Z'])); } static now() { return +new Date('2027-01-01T01:05:00Z'); } };
  await r.submit();
  await r.submit();
  assert.deepEqual(r.sent.map((s) => s.body.at), ['2027-01-01T02:00:00.000Z', '2027-01-01T02:00:00.000Z', '2027-01-01T02:05:00.000Z']);
  r.click({});
  r.elements.when.value = 'tomorrow';
  await r.submit();
  assert.equal(r.sent.at(-1).body.at, '2027-01-02T02:00:00.000Z');
});

test('another choice after a lost answer is sent as chosen', async () => {
  const r = reminders({ now: '2027-01-01T01:00:00Z', answer: async () => { throw new TypeError('Failed to fetch'); } });
  r.click({});
  await r.submit();
  r.elements.when.value = 'tomorrow';
  r.fire('change', { target: { form: r.form } });
  await r.submit();
  assert.deepEqual(r.sent.map((s) => s.body.at), ['2027-01-01T02:00:00.000Z', '2027-01-02T02:00:00.000Z']);
});

test('the dialog opens with the focus on the chosen time', () => {
  const r = reminders();
  r.click({});
  r.click({ remind: '/reminders/7', at: '2027-01-05T03:30:00Z' });
  assert.deepEqual(r.focused, ['hour', 'pick']);
});

test('the fresh address waits while a document is presented, comes after it, and cannot be put off for ever', async () => {
  const a = open({ endpoint: '/p/TOK/frame-url' }), hour = 3600000, start = Date.now();
  const later = (ms) => { a.context.Date = class extends Date { static now() { return start + ms; } }; };
  const back = async () => { a.fire('visibilitychange'); await a.tick(); return a.fetched.filter((u) => u.includes('own=1')).length; };
  a.say({ k: 'presenting', on: true });
  later(hour);
  assert.equal(await back(), 0);
  a.say({ k: 'presenting', on: false });
  await a.tick();
  assert.equal(await back(), 1, 'once, right after leaving');
  a.load();
  a.say({ k: 'presenting', on: true });
  later(2 * hour);
  assert.equal(await back(), 1);
  a.say({ k: 'presenting', on: true });
  later(5 * hour + 60000);
  a.say({ k: 'presenting', on: true });
  assert.equal(await back(), 2, 'four hours after the first claim');
});

test('leaving a presentation reloads nothing that was not put off, and a strange page cannot claim one', async () => {
  const a = open({ endpoint: '/p/TOK/frame-url' }), start = Date.now();
  a.say({ k: 'presenting', on: true });
  a.context.Date = class extends Date { static now() { return start + 3600000; } };
  a.say({ k: 'presenting', on: false });
  await a.tick();
  assert.deepEqual(a.fetched, []);
  a.load();
  a.say({ k: 'presenting', on: true });
  a.fire('visibilitychange');
  await a.tick();
  assert.equal(a.fetched.length, 1);
});

test('a page learns who is away, again after a while elsewhere, and forgets it with the access', async () => {
  const a = open({ live: '', away: '/a/ID/away' }), said = () => JSON.parse(JSON.stringify(a.posted.filter((m) => m.k === 'away')));
  let answer = { ok: true, status: 200, json: async () => ({ today: '2027-01-01', days: { 2: { '2027-01-04': 3 } } }) }, now = Date.now();
  a.context.fetch = async (u) => { a.fetched.push(u); return answer; };
  a.context.Date = { now: () => now };
  const back = async (ms) => { now += ms; a.fire('visibilitychange', {}); await a.tick(); };
  await a.tick();
  assert.deepEqual(a.fetched, ['/a/ID/away']);
  await back(1000);
  assert.equal(a.fetched.length, 1);
  await back(61000);
  assert.deepEqual(said().at(-1), { k: 'away', today: '2027-01-01', days: { 2: { '2027-01-04': 3 } } });
  const before = said().length;
  answer = { ok: false, status: 502 };
  await back(61000);
  a.context.fetch = async () => { throw new Error('offline'); };
  await back(61000);
  assert.equal(said().length, before, 'a hiccup changes nothing');
  a.context.fetch = async () => ({ ok: false, status: 404 });
  await back(61000);
  assert.deepEqual(said().at(-1), { k: 'away', days: {} });
  const none = open({ live: '' });
  await none.tick();
  assert.deepEqual([none.fetched, none.posted.filter((m) => m.k === 'away')], [[], []]);
});
