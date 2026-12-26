import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';

const read = (f) => readFileSync(new URL(f, import.meta.url), 'utf8');

function frame() {
  const on = [], made = [], posted = [];
  const parent = { postMessage: (m) => posted.push(m) };
  const element = () => { const el = { dataset: {}, style: {}, addEventListener: (_, f) => { el.click = () => f({ stopPropagation() {} }); } }; made.push(el); return el; };
  const window = { parent };
  const document = { createElement: element, querySelectorAll: (s) => (s === '[data-remind]' ? made : []) };
  vm.runInNewContext(read('./files/remind@1.js'), { window, document, addEventListener: (_, f) => on.push(f) });
  return { window, made, posted, say: (data, source = parent) => on.forEach((f) => f({ source, data })) };
}

test('remind: a thread offers a reminder only once the page around it can take one', () => {
  const f = frame(), box = { append() {} };
  const early = f.window.Remind.button(box, 'c1', 'x');
  assert.equal(early.style.display, 'none');
  f.say({ k: 'remind-ready' }, {});
  assert.equal(early.style.display, 'none');
  f.say({ k: 'remind-ready' });
  assert.equal(early.style.display, '');
  const late = f.window.Remind.button(box, 'c2', 'x');
  assert.equal(late.style.display, '');
  late.click();
  assert.deepEqual(JSON.parse(JSON.stringify(f.posted)), [{ k: 'remind', id: 'c2' }]);
});

test('remind: both ways into a live page load the button', () => {
  for (const f of ['live@1.js', 'whiteboard@1.js']) assert.match(read('./files/' + f), /remind@1\.js/);
  for (const f of ['doc@1.js', 'tasks@1.js', 'db-ui@1.js', 'design-comments@1.js', 'whiteboard-comments@1.js']) assert.match(read('./files/' + f), /Remind\?\.button\(/, f);
});
