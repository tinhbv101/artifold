import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';

const SRC = readFileSync(new URL('../web/static/time-off.js', import.meta.url), 'utf8');

function open(checked = ['2'], people = ['1', '2']) {
  const on = {}, asked = [], timers = [];
  const values = { when: 'time', start: '2027-01-04T09:00', end: '2027-01-04T10:00', start_day: '2027-01-04', end_day: '2027-01-04', zone: 'UTC', repeat: '' }, said = [];
  const boxes = people.map((value) => {
    const label = { notes: [], append(n) { this.notes.push(n); n.remove = () => { this.notes = this.notes.filter((x) => x !== n); }; } };
    return { name: 'people', value, checked: checked.includes(value), closest: (s) => (s === 'fieldset' ? { after: (n) => said.push(n) } : label), label };
  });
  const form = { addEventListener: (k, f) => (on[k] = f), elements: Object.fromEntries(Object.entries(values).map(([k, value]) => [k, { value }])), querySelectorAll: () => boxes };
  if (boxes[0]) boxes[0].form = form;
  const document = { querySelector: () => boxes[0] || null, createElement: () => ({ attrs: {}, setAttribute(k, v) { this.attrs[k] = v; } }) };
  const fetch = (url) => new Promise((resolve, reject) => asked.push({ url, answer: (v, ok = true) => resolve({ ok, json: async () => v }), fail: reject }));
  vm.runInNewContext(SRC, { document, fetch, URLSearchParams, setTimeout: (f) => timers.push(f), clearTimeout: (n) => { if (n) timers[n - 1] = null; } });
  return { said: () => said.map((n) => n.textContent).join('|'), role: () => said[0]?.attrs.role, check: (value, checked) => { boxes.find((b) => b.value === value).checked = checked; on.change({ target: { name: 'people' } }); }, asked, form, boxes, type: (name, value) => { if (form.elements[name]) form.elements[name].value = value; on.input({ target: { name } }); }, change: (name) => on.change({ target: { name } }),
    wait: async () => { for (const f of timers.splice(0)) f?.(); await new Promise((r) => setTimeout(r, 5)); }, notes: () => boxes.map((b) => b.label.notes.map((n) => n.textContent).join('|')) };
}

test('each invited person who is away has a note, and the text is never read as HTML', async () => {
  const p = open();
  assert.equal(p.asked.length, 1);
  assert.match(p.asked[0].url, /^\/time-off\/away\?/);
  assert.equal(new URLSearchParams(p.asked[0].url.split('?')[1]).get('start'), '2027-01-04T09:00');
  p.asked[0].answer({ 2: 'Vắng <b>', 9: 'x' });
  await p.wait();
  assert.deepEqual(p.notes(), ['', 'Vắng <b>']);
});

test('typing a time asks once after a pause, and an old answer does not replace a newer one', async () => {
  const p = open();
  p.type('start', '2027-01-05T09:00');
  p.type('end', '2027-01-05T10:00');
  p.type('title', 'x');
  assert.equal(p.asked.length, 1, 'nothing waits for the network');
  await p.wait();
  assert.equal(p.asked.length, 2);
  p.asked[1].answer({ 1: 'mới' });
  p.asked[0].answer({ 2: 'cũ' });
  await p.wait();
  assert.deepEqual(p.notes(), ['mới', '']);
  p.change('people');
  await p.wait();
  assert.equal(p.asked.length, 2, 'choosing a person asks nothing');
});

test('a failure or the end of access takes the notes away and says nothing', async () => {
  const p = open();
  p.asked[0].answer({ 2: 'Vắng' });
  await p.wait();
  p.change('when');
  await p.wait();
  p.asked[1].answer({}, false);
  await p.wait();
  assert.deepEqual(p.notes(), ['', '']);
  p.change('zone');
  await p.wait();
  p.asked[2].fail(new Error('offline'));
  await p.wait();
  assert.deepEqual(p.notes(), ['', '']);
});

test('one line tells how many invited people are away, and follows the choice', async () => {
  const p = open(['2'], ['1', '2', '3']);
  assert.equal(p.said(), '');
  assert.equal(p.role(), 'status');
  p.asked[0].answer({ 1: 'Vắng', 2: 'Vắng' });
  await p.wait();
  assert.equal(p.said(), '1 người được mời vắng.');
  p.check('1', true);
  assert.equal(p.said(), '2 người được mời vắng.');
  p.check('1', false);
  p.check('2', false);
  assert.equal(p.said(), '');
});

test('a repeating event says that only the first time was checked, also when nobody is away then', async () => {
  const p = open();
  p.asked[0].answer({});
  await p.wait();
  assert.equal(p.said(), '');
  for (const repeat of ['daily', 'weekly', 'monthly']) {
    p.type('repeat', repeat);
    assert.equal(p.said(), 'Ngày vắng chỉ được kiểm tra cho lần đầu.', repeat);
  }
  p.type('start', '2027-01-05T09:00');
  await p.wait();
  p.asked[1].answer({ 2: 'Vắng' });
  await p.wait();
  assert.equal(p.said(), '1 người được mời vắng. Ngày vắng chỉ được kiểm tra cho lần đầu.');
  p.type('repeat', '');
  assert.equal(p.said(), '1 người được mời vắng.');
  p.type('repeat', 'daily');
  p.change('zone');
  await p.wait();
  p.asked[2].fail(new Error('offline'));
  await p.wait();
  assert.equal(p.said(), '', 'nothing was checked');
});

test('a form without people does nothing', () => assert.equal(open([], []).asked.length, 0));
