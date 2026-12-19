import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';
import { boot } from './testdata/fakedom.mjs';

const read = (f) => readFileSync(new URL('./files/' + f, import.meta.url), 'utf8');
const FILES = ['live@1.js', 'sheet-engine@1.js', 'sheet-edit@1.js', 'sheet-extras@1.js', 'sheet@1.js'];
const window = {};
const ctx = { window, document: { readyState: 'loading', addEventListener() {} } };
vm.createContext(ctx);
for (const f of FILES) vm.runInContext(read(f), ctx);
const E = window.SheetEngine, XT = window.SheetExtras;

function snapshot() {
  const st = { meta: { sheet: { v: 1, title: '', tabs: ['t1', 't2'] } }, tabs: { t1: { name: 'S' }, t2: { name: 'Số liệu' } }, rows: {}, cols: {} };
  for (const tab of ['t1', 't2']) {
    E.nKeysBetween('', '', 5).forEach((at, i) => { st.rows[`${tab}r${i + 1}`] = { tab, at }; });
    E.nKeysBetween('', '', 3).forEach((at, i) => { st.cols[`${tab}c${i + 1}`] = { tab, at }; });
  }
  [['Tên', 'Điểm'], ['An', 5], ['Bình', 9]].forEach((row, i) => row.forEach((v, j) => { st.rows[`t2r${i + 1}`][`t2c${j + 1}`] = { in: v }; }));
  const g = E.loadGrid(st), out = [];
  for (const [coll, recs] of Object.entries(st)) for (const [id, data] of Object.entries(recs)) out.push({ coll, id, data });
  out.push(
    { coll: 'charts', id: 'k1', data: { tab: 't2', type: 'bar', range: XT.toIdRange(g, 't2', 'A1:B3'), at: '{r:t2r1,c:t2c3}', w: 400, h: 260, title: 'Điểm' } },
    { coll: 'charts', id: 'k2', data: { tab: 't2', type: 'bar', range: XT.toIdRange(g, 't2', 'A1:B3'), at: '{r:t2r2,c:t2c3}', w: 400, h: 260, title: 'Khác' } },
  );
  return out;
}
const all = (n, f, out = []) => { if (f(n)) out.push(n); for (const c of n.kids || []) all(c, f, out); return out; };

test('an embedded sheet with a chart id shows only that chart, read-only', async () => {
  const dom = boot(FILES.map(read), 'sheet', { hash: '#embed&chart=k1' });
  dom.streams[0].emit('hello', { seq: 1, me: { id: 1, name: 'A', canEdit: true, client: 'c1' }, snapshot: snapshot(), liveToken: 'tok' });
  await dom.tick(100);
  const S = dom.window.SheetUI.sheet;
  assert.equal(S.root.classList.contains('sh-chart-only'), true);
  assert.equal(S.tab, 't2', 'switched to the chart tab');
  const only = all(dom.root, (n) => n.cls?.has('sx-only'));
  assert.equal(only.length, 1);
  assert.equal(all(only[0], (n) => n.cls?.has('sx-ctitle'))[0].textContent, 'Điểm');
  assert.equal(all(only[0], (n) => n.attrs?.class === 'sx-bar').length, 2);
  assert.equal(dom.find('sh-tools').hidden, true, 'read-only');
});

test('an embedded sheet keeps a missing chart as a notice, not the whole sheet', async () => {
  const dom = boot(FILES.map(read), 'sheet', { hash: '#embed&chart=gone' });
  dom.streams[0].emit('hello', { seq: 1, me: { id: 1, name: 'A', canEdit: true, client: 'c1' }, snapshot: snapshot(), liveToken: 'tok' });
  await dom.tick(100);
  const miss = dom.find('sx-missing');
  assert.ok(miss && !miss.hidden);
  assert.match(miss.textContent, /Không tìm thấy biểu đồ/);
});
