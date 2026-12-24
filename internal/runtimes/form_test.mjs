import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';

const read = (f) => readFileSync(new URL('./files/' + f, import.meta.url), 'utf8');
const window = {};
const ctx = { window, document: { readyState: 'loading', addEventListener() {} } };
vm.createContext(ctx);
for (const f of ['live@1.js', 'sheet-engine@1.js', 'form-edit@1.js']) vm.runInContext(read(f), ctx);
const F = window.FormEdit, E = window.SheetEngine, L = window.Live;
const keys = { keyBetween: E.keyBetween, rekey: E.rekey };
const plain = (v) => JSON.parse(JSON.stringify(v));
const eq = (a, b, m) => assert.deepEqual(plain(a), plain(b), m);
const apply = (st, ops) => L.applyOps(st, ops).state;

function form(...specs) {
  const ks = E.rekey(specs.length), fields = {};
  specs.forEach((s, i) => {
    const [id, type, extra] = s;
    fields[id] = { at: ks[i], type, label: id.toUpperCase(), ...(extra || {}) };
  });
  return { settings: { form: { title: 'T' } }, fields };
}
const order = (st) => F.ordered(st).map((f) => f.id).join(',');

test('ordered sorts fields by key then id', () => {
  const st = form(['a', 'text'], ['b', 'text'], ['c', 'text']);
  st.fields.z = { ...st.fields.a };
  st.fields.bad = 'x';
  assert.equal(order(st), 'a,z,b,c');
  eq(F.settings(st), { title: 'T' });
  eq(F.settings({}), {});
});

test('adding a field places it at the slot with defaults by type', () => {
  let st = form(['a', 'text'], ['b', 'text']);
  let ops = F.addFieldOps(F.ordered(st), 'choice', 1, 'n1', keys);
  eq(ops.map((o) => o.op + ':' + o.id), ['set:n1']);
  eq(ops[0].data.options, ['Lựa chọn 1']);
  st = apply(st, ops);
  assert.equal(order(st), 'a,n1,b');
  st = apply(st, F.addFieldOps(F.ordered(st), 'heading', 0, 'h', keys));
  assert.equal(order(st), 'h,a,n1,b');
  assert.equal(st.fields.h.label, 'Phần mới');
  assert.equal(st.fields.h.options, undefined);
  st = apply(st, F.addFieldOps(F.ordered(st), 'rating', 99, 'r', keys));
  assert.equal(order(st), 'h,a,n1,b,r');
});

test('reordering moves a field up, down and to a slot', () => {
  let st = form(['a', 'text'], ['b', 'text'], ['c', 'text']);
  st = apply(st, F.stepFieldOps(F.ordered(st), 'c', 'up', keys));
  assert.equal(order(st), 'a,c,b');
  st = apply(st, F.stepFieldOps(F.ordered(st), 'a', 'down', keys));
  assert.equal(order(st), 'c,a,b');
  eq(F.stepFieldOps(F.ordered(st), 'c', 'up', keys), []);
  eq(F.stepFieldOps(F.ordered(st), 'b', 'down', keys), []);
  st = apply(st, F.moveFieldOps(F.ordered(st), 'b', 0, keys));
  assert.equal(order(st), 'b,c,a');
});

test('reordering rekeys when neighbours share a key', () => {
  const st = form(['a', 'text'], ['b', 'text'], ['c', 'text']);
  st.fields.b.at = st.fields.a.at;
  const ops = F.moveFieldOps(F.ordered(st), 'c', 1, keys);
  assert.ok(ops.length > 1);
  assert.equal(order(apply(st, ops)), 'a,c,b');
});

test('changing type adds or drops options and required', () => {
  const text = { id: 'a', type: 'text', required: 1 };
  eq(F.typeOps(text, 'multi')[0].fields, { type: 'multi', options: ['Lựa chọn 1'] });
  eq(F.typeOps({ id: 'a', type: 'choice', options: ['X'] }, 'multi')[0].fields, { type: 'multi' });
  eq(F.typeOps({ id: 'a', type: 'choice', options: ['X'] }, 'text')[0].fields, { type: 'text', options: null });
  eq(F.typeOps(text, 'heading')[0].fields, { type: 'heading', required: null });
});

test('options are trimmed, deduplicated and capped', () => {
  eq(F.cleanOptions([' A ', 'A', '', 'B', null]), ['A', 'B']);
  assert.equal(F.cleanOptions(Array.from({ length: 60 }, (_, i) => 'o' + i)).length, F.LIMITS.options);
  assert.equal(F.nextOption(['Lựa chọn 1', 'Lựa chọn 3']), 'Lựa chọn 4');
  assert.equal(F.nextOption(['Lựa chọn 2']), 'Lựa chọn 3');
  assert.equal(F.nextOption([]), 'Lựa chọn 1');
});

test('fill-in validation mirrors the server rules', () => {
  const fields = F.ordered(form(['h', 'heading'], ['name', 'text', { required: 1 }], ['age', 'number'], ['born', 'date'],
    ['team', 'choice', { options: ['A', 'B'], required: 1 }], ['likes', 'multi', { options: ['X', 'Y'] }], ['rate', 'rating'], ['note', 'longtext']));
  eq(F.validate(fields, { name: 'An', team: 'A' }), {});
  eq(F.validate(fields, {}), { name: 'Câu này bắt buộc', team: 'Câu này bắt buộc' });
  eq(F.validate(fields, { name: '  ', team: 'C' }), { name: 'Câu này bắt buộc', team: 'Lựa chọn không hợp lệ' });
  const bad = F.validate(fields, { name: 'An', team: 'A', age: NaN, born: '2001-02-30', likes: ['Z'], rate: 6, note: 'x'.repeat(5001) });
  eq(Object.keys(bad).sort(), ['age', 'born', 'likes', 'note', 'rate']);
  eq(F.validate(fields, { name: 'An', team: 'A', born: '2024-02-29', likes: ['Y', 'X'], rate: 5, note: 'x'.repeat(5000) }), {});
  const many = F.ordered(form(...Array.from({ length: 9 }, (_, i) => ['f' + i, 'longtext'])));
  const vals = Object.fromEntries(many.map((f) => [f.id, 'ữ'.repeat(5000)]));
  assert.ok(F.validate(many, vals)['']);
});

test('answers drop headings and blanks', () => {
  const fields = F.ordered(form(['h', 'heading'], ['name', 'text'], ['likes', 'multi', { options: ['X'] }], ['note', 'longtext']));
  eq(F.answers(fields, { h: 'x', name: 'An', likes: [], note: '  ' }), { name: 'An' });
});

const groups = JSON.parse(readFileSync(new URL('./testdata/form_conditions.json', import.meta.url), 'utf8'));
for (const g of groups) for (const c of g.cases) {
  test(`conditions, ${g.name}: ${c.name}`, () => {
    const got = F.shown(g.fields, c.answers, g.files !== false).map((f) => f.id).filter((id) => !g.always.includes(id));
    eq(got, c.shown);
  });
}
