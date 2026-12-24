import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';

const read = (f) => readFileSync(new URL('./files/' + f, import.meta.url), 'utf8');

class El {
  constructor(tag) { Object.assign(this, { tag, dataset: {}, attrs: {}, on: {}, kids: [], valid: true }); }
  append(...k) { this.kids.push(...k); }
  setAttribute(k, v) { this.attrs[k] = v; }
  addEventListener(k, fn) { this.on[k] = fn; }
  checkValidity() { return this.valid; }
  reportValidity() { this.told = true; return this.valid; }
  find(key) { return this.dataset.f === key ? this : this.kids.map((k) => k.find(key)).find(Boolean); }
}
const window = {};
const ctx = vm.createContext({ window, document: { createElement: (t) => new El(t), readyState: 'loading', addEventListener() {} }, URL });
for (const f of ['live@1.js', 'tasks-timeline@1.js']) vm.runInContext(read(f), ctx);

function panel(c, ro = false) {
  const root = new El('div'), sent = [];
  window.TasksTimeline.fields({ c: { id: 'k', ...c }, ro, today: '2026-12-23', cards: [], open() {}, patch: (f) => sent.push(JSON.parse(JSON.stringify(f))),
    field(label) { const f = new El('section'); f.label = label; root.append(f); return f; } });
  return { input: root.find('tl:est'), sent };
}

test('the estimate field shows, saves and clears hours, and changes nothing else', () => {
  const { input, sent } = panel({ estimate: 7.5 });
  assert.deepEqual([input.type, input.value, input.min, input.max, input.step, input.attrs['aria-label']], ['number', 7.5, 0.25, 1000, 0.25, 'Ước lượng (giờ)']);
  input.value = '2.25';
  input.on.change();
  input.value = '';
  input.on.change();
  assert.deepEqual(sent, [{ estimate: 2.25 }, { estimate: null }]);
});

test('a value the browser refuses is told to the person and not sent', () => {
  const { input, sent } = panel({});
  assert.equal(input.value, '');
  Object.assign(input, { value: '0.3', valid: false });
  input.on.change();
  assert.deepEqual([sent, input.told], [[], true]);
});

test('a reader cannot change the estimate', () => assert.equal(panel({ estimate: 1 }, true).input.disabled, true));

test('a tab that does not know the estimate keeps it when it changes other fields', () => {
  const st = { cards: { k: { column: 'a', at: 'a0', title: 'A', estimate: 3 } } };
  const { state } = window.Live.applyOps(st, [{ op: 'patch', coll: 'cards', id: 'k', fields: { title: 'B', due: '2026-12-25', start: null } }]);
  assert.equal(state.cards.k.estimate, 3);
});
