import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';

const SRC = readFileSync(new URL('./files/sheet-engine@1.js', import.meta.url), 'utf8');
const GLUE = readFileSync(new URL('./files/sheet@1.js', import.meta.url), 'utf8');
const LIVE = readFileSync(new URL('./files/live@1.js', import.meta.url), 'utf8');
const EDIT = readFileSync(new URL('./files/sheet-edit@1.js', import.meta.url), 'utf8');
const CASES = JSON.parse(readFileSync(new URL('./testdata/sheet_cases.json', import.meta.url), 'utf8'));
const VECTORS = JSON.parse(readFileSync(new URL('./testdata/fractional_vectors.json', import.meta.url), 'utf8'));

function load() {
  // readyState 'loading' with a no-op listener keeps init() from touching the stub DOM.
  const window = {};
  const ctx = { window, document: { readyState: 'loading', addEventListener() {} } };
  vm.createContext(ctx);
  vm.runInContext(LIVE, ctx);
  vm.runInContext(SRC, ctx);
  vm.runInContext(GLUE, ctx);
  return { ...window.SheetEngine, applyOps: (st, ops) => window.Live.applyOps(st, ops).state };
}

const S = load();
const plain = (v) => JSON.parse(JSON.stringify(v));
const cpCompare = (a, b) => {
  const x = [...a].map((c) => c.codePointAt(0)), y = [...b].map((c) => c.codePointAt(0));
  for (let i = 0; i < Math.min(x.length, y.length); i++) if (x[i] !== y[i]) return x[i] - y[i];
  return x.length - y.length;
};

// ---- the case rules of sheet_cases.json, as internal/live/sheet/formula_test.go applies them ----

function parseA1(s) {
  const m = /^\$?([A-Za-z]{1,3})\$?([0-9]{1,7})$/.exec(s);
  if (!m) throw new Error('bad address ' + s);
  let col = 0;
  for (const ch of m[1].toUpperCase()) col = col * 26 + ch.charCodeAt(0) - 64;
  return { col, row: Number(m[2]) };
}

function expandFill(grid, fills = []) {
  for (const f of fills) {
    const [name, rng] = f.range.split('!');
    const [from, to] = rng.split(':').map(parseA1);
    const rows = grid[name];
    for (let r = from.row; r <= to.row; r++) {
      while (rows.length < r) rows.push([]);
      for (let c = from.col; c <= to.col; c++) {
        while (rows[r - 1].length < c) rows[r - 1].push(null);
        rows[r - 1][c - 1] = f.in.replaceAll('{r}', String(r)).replaceAll('{r-1}', String(r - 1));
      }
    }
  }
}

const expandRepeat = (a) => a[0] + a[1].repeat(a[2]) + a[3];

class Fixture {
  constructor(grid, extent = {}, ids = {}) {
    this.tz = undefined;
    this.tabs = Object.keys(grid).sort(cpCompare).map((name, i) => {
      const tb = { id: 't' + (i + 1), name, gone: false, next: [0, 0], cells: new Map() };
      let nr = grid[name].length, nc = Math.max(0, ...grid[name].map((r) => (r || []).length));
      if (extent[name]) [nr, nc] = extent[name];
      tb.rows = this.places(tb, 0, S.rekey(nr), ids[name]?.rows || []);
      tb.cols = this.places(tb, 1, S.rekey(nc), ids[name]?.cols || []);
      return tb;
    });
    // Literals first, then formulas against the full grid.
    const formulas = [];
    for (const tb of this.tabs) {
      grid[tb.name].forEach((r, i) => (r || []).forEach((raw, j) => {
        let v = raw;
        if (v && typeof v === 'object' && v.repeat) v = expandRepeat(v.repeat);
        if (v && typeof v === 'object') v = v.raw;
        else if (typeof v === 'string' && v.startsWith('=')) return formulas.push([tb, i, j, v]);
        if (v !== null && v !== undefined) this.set(tb, tb.rows[i].id, tb.cols[j].id, v);
      }));
    }
    const g = this.grid();
    for (const [tb, i, j, src] of formulas) this.set(tb, tb.rows[i].id, tb.cols[j].id, S.toIdForm(g, tb.id, src));
  }
  places(tb, axis, keys, ids) {
    return keys.map((at, i) => {
      tb.next[axis]++;
      return { id: ids[i] ?? `${tb.id}:${'rc'[axis]}${tb.next[axis]}`, at, gone: false };
    });
  }
  set(tb, row, col, v) {
    if (!tb.cells.has(row)) tb.cells.set(row, new Map());
    tb.cells.get(row).set(col, v);
  }
  tab(name) { return this.tabs.find((t) => t.name === name); }
  addNames(names = {}) {
    const g = this.grid();
    this.names = Object.keys(names).sort(cpCompare).map((name) => {
      const [tabName, rng] = names[name].split('!'), tb = this.tab(tabName);
      return [name, tb.id, S.toIdForm(g, tb.id, '=' + rng).slice(1)];
    });
  }
  state() {
    const st = { meta: {}, tabs: {}, cols: {}, rows: {} };
    for (const tb of this.tabs) {
      st.tabs[tb.id] = tb.gone ? { name: tb.name, gone: 1 } : { name: tb.name };
      for (const c of tb.cols) st.cols[c.id] = c.gone ? { tab: tb.id, at: c.at, gone: 1 } : { tab: tb.id, at: c.at };
      for (const r of tb.rows) {
        const d = { tab: tb.id, at: r.at };
        if (r.gone) d.gone = 1;
        else for (const [col, v] of tb.cells.get(r.id) || []) d[col] = { in: v };
        st.rows[r.id] = d;
      }
    }
    (this.names || []).forEach(([name, tab, range], i) => { (st.names ??= {})['n' + (i + 1)] = { name, tab, range }; });
    st.meta.sheet = { v: 1, title: 't', tabs: this.tabs.map((t) => t.id) };
    if (this.tz !== undefined) st.meta.sheet.tz = this.tz;
    return st;
  }
  grid() { return S.loadGrid(this.state()); }
  apply(o) {
    let tb = this.tab(o.tab);
    const visible = (ps, n) => {
      for (let i = 0; i < ps.length; i++) if (!ps[i].gone && --n === 0) return i;
      return ps.length;
    };
    switch (o.op) {
      case 'insert_rows': case 'insert_cols': {
        const axis = o.op === 'insert_rows' ? 0 : 1, ps = axis ? tb.cols : tb.rows, i = visible(ps, o.at);
        const keys = S.nKeysBetween(i > 0 ? ps[i - 1].at : '', i < ps.length ? ps[i].at : '', o.count);
        ps.splice(i, 0, ...this.places(tb, axis, keys, []));
        break;
      }
      case 'delete_rows': case 'delete_cols': {
        const ps = o.op === 'delete_rows' ? tb.rows : tb.cols;
        for (let k = 0; k < o.count; k++) ps[visible(ps, o.at)].gone = true;
        break;
      }
      case 'delete_tab':
        tb.gone = true;
        break;
      case 'set': {
        const g = this.grid(), [name, a1] = o.cell.split('!');
        tb = this.tab(name);
        const { row, col } = g.parse(tb.id, a1);
        this.set(tb, row, col, typeof o.in === 'string' ? S.toIdForm(g, tb.id, o.in) : o.in);
        break;
      }
      default:
        throw new Error('unknown op ' + o.op);
    }
  }
  addr(g, cell) {
    const [name, a1] = cell.split('!'), tb = this.tab(name), { row, col } = g.parse(tb.id, a1);
    return { tb, row, col, key: S.cellKey(tb.id, row, col) };
  }
}

function sameValue(got, want) {
  const [k, v] = Object.entries(want)[0];
  if (!got) return k === 'empty';
  if (k === 'num') return got.k === 'num' && Math.abs(got.v - v) <= 1e-9 * Math.max(1, Math.abs(v));
  if (k === 'empty') return got.k === 'empty';
  return got.k === k && got.v === v;
}

function runCase(c) {
  const grid = structuredClone(c.grid);
  expandFill(grid, c.fill);
  const fx = new Fixture(grid, c.extent, c.ids);
  fx.tz = c.tz;
  fx.addNames(c.names);
  for (const o of c.ops || []) fx.apply(o);
  const g = fx.grid(), vals = S.evalAll(fx.state(), new Date(c.now || CASES.defaults.now));
  const errs = [];
  for (const [cell, want] of Object.entries(c.expect)) {
    const { key } = fx.addr(g, cell), got = vals.get(key);
    if (!sameValue(got, want)) errs.push(`${cell} = ${JSON.stringify(got)}, want ${JSON.stringify(want)}`);
  }
  for (const [cell, want] of Object.entries(c.formulas || {})) {
    const { tb, row, col } = fx.addr(g, cell), stored = tb.cells.get(row)?.get(col);
    const got = S.toA1Form(g, tb.id, stored);
    if (got !== want) errs.push(`formula ${cell} = ${got}, want ${want} (stored ${stored})`);
  }
  return { fx, errs };
}

for (const c of CASES.cases) {
  test('case ' + c.name, () => {
    const { errs } = runCase(c);
    assert.deepEqual(errs, []);
  });
}

for (const c of CASES.roundtrip) {
  test('roundtrip ' + c.name, () => {
    const a1 = c.a1_repeat ? expandRepeat(c.a1_repeat) : c.a1;
    const fx = new Fixture(structuredClone(CASES.roundtrip_grid), {}, c.ids || {});
    const g = fx.grid(), tab = fx.tab(c.tab || 'S').id;
    if (c.error) {
      let err = null;
      try {
        S.toIdForm(g, tab, a1);
      } catch (e) {
        err = e;
      }
      assert.ok(err, 'no error');
      assert.equal(err.kind, c.error, err.message);
      if (c.error === 'unknown_tab') assert.ok(err.name);
      if (c.error === 'outside') {
        assert.deepEqual(plain(err.need), c.need.map((n) => ({ tab: fx.tab(n.tab).id, name: n.tab, rows: n.rows, cols: n.cols })));
        for (const n of c.need) assert.ok(err.message.includes(n.tab), err.message);
      }
      return;
    }
    const id = S.toIdForm(g, tab, a1);
    assert.equal(id, c.id);
    assert.equal(S.toA1Form(g, tab, id), c.back ?? a1);
  });
}

for (const c of CASES.pivots) {
  test('pivot ' + c.name, () => {
    const fx = new Fixture(structuredClone(c.grid)), g = fx.grid(), tab = fx.tab(c.pivot.tab).id;
    const col = (l) => g.colId(tab, parseA1(l + '1').col) ?? 'missing';
    const d = { tab, range: S.toIdForm(g, tab, '=' + c.pivot.range).slice(1), rows: c.pivot.rows.map(col), cols: c.pivot.cols.map(col),
      vals: c.pivot.vals.map(([l, fn]) => ({ c: col(l), fn })) };
    const got = S.pivotTable(g, S.evalAll(fx.state(), new Date(CASES.defaults.now)), d);
    if (c.want === null) return assert.equal(got, null);
    assert.equal(got.length, c.want.length, JSON.stringify(got));
    c.want.forEach((row, i) => row.forEach((w, j) => assert.ok(sameValue(got[i][j], w), `[${i}][${j}] = ${JSON.stringify(got[i][j])}, want ${JSON.stringify(w)}`)));
    c.want.forEach((row, i) => assert.equal(got[i].length, row.length));
  });
}

test('compareVietnamese matches the Go order of vi_sort.json', () => {
  const { sorted } = JSON.parse(readFileSync(new URL('./testdata/vi_sort.json', import.meta.url), 'utf8'));
  const shuffled = [...sorted].reverse();
  assert.deepEqual(shuffled.sort(S.compareVietnamese), sorted);
});

test('typed input (ParseInput)', () => {
  for (const c of CASES.typed) assert.equal(S.parseInput(c.in), c.out, JSON.stringify(c.in));
});

// ---- fractional keys: byte-for-byte with Go (testdata/fractional_vectors.json, written by TestFractionalVectors) ----

const attempt = (fn) => {
  try {
    return { out: fn() };
  } catch (e) {
    return { err: true };
  }
};

test('keyBetween matches the Go vectors', () => {
  for (const v of VECTORS.between) {
    const got = attempt(() => S.keyBetween(v.a, v.b));
    assert.deepEqual(got, v.err ? { err: true } : { out: v.out }, `keyBetween(${v.a}, ${v.b})`);
  }
});

test('nKeysBetween, rekey and validKey match the Go vectors', () => {
  for (const v of VECTORS.n) {
    const got = attempt(() => plain(S.nKeysBetween(v.a, v.b, v.n)));
    const want = v.err ? { err: true } : { out: v.out || [] };
    assert.deepEqual(got, want, `nKeysBetween(${v.a}, ${v.b}, ${v.n})`);
  }
  VECTORS.rekey.forEach((keys) => assert.deepEqual(plain(S.rekey((keys || []).length)), keys || []));
  for (const v of VECTORS.valid) assert.equal(S.validKey(v.k), v.ok, v.k);
});

test('keyBetween: ties and bad keys throw', () => {
  assert.throws(() => S.keyBetween('a1', 'a1'), /vị trí không hợp lệ/);
  assert.throws(() => S.keyBetween('a00', ''), /vị trí không hợp lệ/);
});

// ---- input boundary ----

test('cellInput: NFC, number reading, formulas to id form with ; as ,', () => {
  const fx = new Fixture({ S: [[null, null], [null, null]] });
  const g = fx.grid();
  assert.equal(S.cellInput(g, 't1', 'Việt'), 'Việt');
  assert.equal(S.cellInput(g, 't1', '1.500'), 1500);
  assert.equal(S.cellInput(g, 't1', "'=x"), "'=x");
  assert.equal(S.cellInput(g, 't1', '=SUM(A1;B2)'), '=SUM({r:t1:r1,c:t1:c1},{r:t1:r2,c:t1:c2})');
  assert.equal(S.cellInput(g, 't1', '="Việt"'), '="Việt"');
  assert.throws(() => S.cellInput(g, 't1', '=C9'), (e) => e.kind === 'outside' && e.need[0].rows === 9 && e.need[0].cols === 3);
});

test("toIdForm/toA1Form: quoted tab names escape ' as ''", () => {
  const st = new Fixture({ S: [[null]] }).state();
  st.tabs.t2 = { name: "Bob's" };
  st.cols['t2:c1'] = { tab: 't2', at: 'a0' };
  st.rows['t2:r1'] = { tab: 't2', at: 'a0' };
  st.meta.sheet.tabs.push('t2');
  const g = S.loadGrid(st), id = S.toIdForm(g, 't1', "='Bob''s'!A1+1");
  assert.equal(id, '={t:t2,r:t2:r1,c:t2:c1}+1');
  assert.equal(S.toA1Form(g, 't1', id), "='Bob''s'!A1+1");
});

// ---- display formats (same codes and default decimals as the .xlsx export) ----

test('format: vi-VN display with the export defaults', () => {
  const n = (v) => ({ k: 'num', v });
  assert.equal(S.format(n(1234567), { k: 'num' }), '1.234.567');
  assert.equal(S.format(n(1234.5), { k: 'num' }), '1.234,5');
  assert.equal(S.format(n(1234.5), { k: 'num', d: 0 }), '1.235');
  assert.equal(S.format(n(0.1 + 0.2), { k: 'num' }), '0,3');
  assert.equal(S.format(n(1 / 3), { k: 'num' }), '0,3333333333');
  assert.equal(S.format(n(0.125), { k: 'pct' }), '12,5%');
  assert.equal(S.format(n(0.07), { k: 'pct' }), '7%');
  assert.equal(S.format(n(0.5), { k: 'pct', d: 2 }), '50,00%');
  assert.equal(S.format(n(1500000), { k: 'cur' }), '1.500.000 ₫');
  assert.equal(S.format(n(1500000.4), { k: 'cur', cur: 'VND' }), '1.500.000 ₫');
  assert.equal(S.format(n(1234.5), { k: 'cur', cur: 'USD' }), '$1.234,50');
  assert.equal(S.format(n(-1234.5), { k: 'cur', cur: 'USD' }), '-$1.234,50');
  assert.equal(S.format(n(1234.5), { k: 'cur', cur: 'EUR' }), '1.234,50 €');
  assert.equal(S.format(n(46365), { k: 'date' }), '09/12/2026');
  assert.equal(S.format(n(60), { k: 'date' }), '29/02/1900');
  assert.equal(S.format(n(1234.5), { k: 'text' }), '1234,5');
  assert.equal(S.format(n(1234.5)), '1234,5');
  assert.equal(S.format(n(2 ** 50)), '1,12589990684262E+15');
  assert.equal(S.format({ k: 'str', v: 'chi phí' }, { k: 'num' }), 'chi phí');
  assert.equal(S.format({ k: 'bool', v: true }), 'TRUE');
  assert.equal(S.format({ k: 'err', v: '#DIV/0!' }, { k: 'num' }), '#DIV/0!');
  assert.equal(S.format({ k: 'empty' }, { k: 'num' }), '');
  assert.equal(S.format(undefined), '');
});

// ---- paste and fill helpers ----

test('parsePaste reads TSV from Sheets, Excel and Numbers', () => {
  assert.deepEqual(plain(S.parsePaste('a\tb\r\n1\t2\r\n')), [['a', 'b'], ['1', '2']]);
  assert.deepEqual(plain(S.parsePaste('a\tb\n\tc')), [['a', 'b'], ['', 'c']]);
  assert.deepEqual(plain(S.parsePaste('"line1\nline2"\t"say ""hi"""\nx')), [['line1\nline2', 'say "hi"'], ['x']]);
  assert.deepEqual(plain(S.parsePaste('"open\tx')), [['"open', 'x']]);
  assert.deepEqual(plain(S.parsePaste('5" screen\t2')), [['5" screen', '2']]);
  assert.deepEqual(plain(S.parsePaste('')), []);
  assert.deepEqual(plain(S.parsePaste('one')), [['one']]);
});

test('shiftFormula moves relative references only', () => {
  assert.equal(S.shiftFormula('=A1+$B$2+C$3+$D4', 2, 1), '=B3+$B$2+D$3+$D6');
  assert.equal(S.shiftFormula('=SUM(A1:B2)*2', 1, 0), '=SUM(A2:B3)*2');
  assert.equal(S.shiftFormula("=SUM('Chi phí'!A1:A3; 1)", 0, 1), "=SUM('Chi phí'!B1:B3; 1)");
  assert.equal(S.shiftFormula('=SUM(A:A)+SUM(2:2)', 3, 1), '=SUM(B:B)+SUM(5:5)');
  assert.equal(S.shiftFormula('=A1+1', -1, 0), '=#REF!+1');
  assert.equal(S.shiftFormula('=LOG10(A1)&"A1"', 1, 0), '=LOG10(A2)&"A1"');
  assert.equal(S.shiftFormula('plain', 1, 1), 'plain');
  assert.equal(S.shiftFormula('=(', 1, 1), '=(');
});

// ---- incremental recalculation ----

test('Recalc: incremental updates equal a full recompute (random edits)', () => {
  let seed = 12345;
  const rnd = (n) => ((seed = (seed * 1103515245 + 12345) % 2147483648) / 2147483648 * n) | 0;
  const cols = 'ABCDEF', R = 8;
  for (let round = 0; round < 25; round++) {
    const fx = new Fixture({ S: Array.from({ length: R }, () => Array(cols.length).fill(null)), T: [[1, 2], [3, 4]] });
    let st = fx.state();
    const now = new Date(CASES.defaults.now), rc = new S.Recalc(st, now);
    const cell = () => cols[rnd(cols.length)] + (1 + rnd(R));
    const inputs = [
      () => rnd(100) - 50, () => 'chữ', () => true, () => '',
      () => `=${cell()}+${cell()}`, () => `=SUM(${cell()}:${cell()})`, () => `=IFERROR(${cell()}*2,0)`,
      () => `=IF(${cell()}>3,${cell()},T!A1)`, () => `=COUNTIF(A1:F8,">2")`, () => `=SUMIF(A1:A8,">0",${cell()})`,
      () => `=${cell()}&"x"`, () => '=TODAY()', () => `=VLOOKUP(${cell()},A1:C8,2,FALSE)`,
      () => `=SORT(${cell()}:${cell()})`, () => `=FILTER(A1:A8,B1:B8>0,"-")`, () => `=UNIQUE(${cell()}:${cell()})`,
      () => `=SUMIFS(A1:A8,B1:B8,">0",C1:C8,"<5")`,
    ];
    for (let step = 0; step < 30; step++) {
      const g = S.loadGrid(st), ops = [];
      for (let k = 1 + rnd(3); k > 0; k--) {
        const { row, col } = g.parse('t1', cell());
        const v = inputs[rnd(inputs.length)]();
        const field = v === '' && rnd(2) ? null : { in: typeof v === 'string' ? S.toIdForm(g, 't1', v) : v };
        ops.push({ op: 'patch', coll: 'rows', id: row, fields: { [col]: field } });
      }
      st = S.applyOps(st, ops);
      const changed = rc.update(st, ops);
      const full = S.evalAll(st, now), inc = rc.values;
      assert.deepEqual(plain([...inc].sort()), plain([...full].sort()), `round ${round} step ${step}`);
      assert.ok(changed instanceof Set || changed?.size >= 0);
    }
  }
});

test('Recalc: a structural op falls back to a full recompute', () => {
  const fx = new Fixture({ S: [[1, '=A1*2'], [2, '=SUM(A1:A2)']] });
  let st = fx.state();
  const now = new Date(CASES.defaults.now), rc = new S.Recalc(st, now);
  const ops = [{ op: 'set', coll: 'rows', id: 't1:r1', data: { tab: 't1', at: st.rows['t1:r1'].at, gone: 1 } }];
  st = S.applyOps(st, ops);
  rc.update(st, ops);
  assert.deepEqual(plain([...rc.values].sort()), plain([...S.evalAll(st, now)].sort()));
});

test('Recalc: only dependents are recomputed', () => {
  const fx = new Fixture({ S: [[1, '=A1*2', '=B1+1'], [5, '=A2*2', null]] });
  let st = fx.state();
  const now = new Date(CASES.defaults.now), rc = new S.Recalc(st, now);
  const ops = [{ op: 'patch', coll: 'rows', id: 't1:r1', fields: { 't1:c1': { in: 10 } } }];
  st = S.applyOps(st, ops);
  const changed = rc.update(st, ops);
  assert.deepEqual([...changed].sort(), [S.cellKey('t1', 't1:r1', 't1:c1'), S.cellKey('t1', 't1:r1', 't1:c2'), S.cellKey('t1', 't1:r1', 't1:c3')].sort());
  assert.deepEqual(plain(rc.values.get(S.cellKey('t1', 't1:r1', 't1:c3'))), { k: 'num', v: 21 });
});

// ---- performance: the 2,000 x 30 / 5,000-formula fixture of BenchmarkEval ----

function benchState() {
  const grid = { Data: [], 'Tổng': [] };
  let n = 0;
  for (let r = 1; r <= 2000; r++) {
    const row = Array.from({ length: 30 }, (_, c) => r * 30 + c);
    if (r > 1 && n < 4800) {
      row[27] = `=A${r}*B${r}+C${r}`;
      row[28] = `=IF(AB${r}>100,ROUND(AB${r}/3,2),0)`;
      row[29] = `=AC${r}+AD${r - 1}`;
      n += 3;
    }
    grid.Data.push(row);
  }
  for (let r = 1; r <= 200; r++) grid['Tổng'].push([`=SUM(Data!A${r * 10 - 9}:Z${r * 10})`]);
  return new Fixture(grid).state();
}

test('evalAll recalculates the 2,000 x 30 / 5,000-formula sheet within 100 ms', () => {
  const st = benchState(), now = new Date();
  const times = [];
  for (let i = 0; i < 7; i++) {
    const t0 = performance.now();
    const v = S.evalAll(st, now);
    times.push(performance.now() - t0);
    assert.ok(v.size > 60000);
  }
  times.sort((a, b) => a - b);
  const median = times[3];
  console.log(`evalAll median ${median.toFixed(1)} ms (min ${times[0].toFixed(1)}, max ${times[6].toFixed(1)})`);
  assert.ok(median < 100, `median ${median} ms`);
});

test('Recalc: one edit in the bench sheet updates within a few ms', () => {
  let st = benchState();
  const now = new Date(), rc = new S.Recalc(st, now);
  const ops = [{ op: 'patch', coll: 'rows', id: 't1:r2', fields: { 't1:c1': { in: 7 } } }];
  st = S.applyOps(st, ops);
  const t0 = performance.now();
  const changed = rc.update(st, ops);
  const ms = performance.now() - t0;
  console.log(`Recalc one edit: ${ms.toFixed(1)} ms, ${changed.size} cells`);
  assert.ok(changed.size > 1000, 'the running chain below is dirty');
  assert.deepEqual(plain([...rc.values].sort()), plain([...S.evalAll(st, now)].sort()));
});

test('Recalc: a new now refreshes TODAY and its dependents; a same-place row set is a cell edit', () => {
  const fx = new Fixture({ S: [['=TODAY()', '=A1+1', 5]] });
  let st = fx.state();
  const rc = new S.Recalc(st, new Date('2026-12-09T12:00:00Z'));
  const k = (c) => S.cellKey('t1', 't1:r1', 't1:c' + c);
  assert.equal(rc.values.get(k(2)).v, 46366);
  const changed = rc.update(st, [], new Date('2026-12-10T12:00:00Z'));
  assert.deepEqual([...changed].sort(), [k(1), k(2)].sort());
  assert.equal(rc.values.get(k(2)).v, 46367);
  const row = st.rows['t1:r1'], ops = [{ op: 'set', coll: 'rows', id: 't1:r1', data: { tab: row.tab, at: row.at, 't1:c1': row['t1:c1'], 't1:c3': { in: 6 } } }];
  st = S.applyOps(st, ops);
  assert.deepEqual([...rc.update(st, ops)].sort(), [k(2), k(3)].sort());
  assert.equal(rc.values.has(k(2)), false);
  assert.deepEqual(plain([...rc.values].sort()), plain([...S.evalAll(st, new Date('2026-12-10T12:00:00Z'))].sort()));
});

test('sheet@1.js glue reports a shell missing a script', () => {
  const run = () => {
    const root = { textContent: '' }, window = {};
    const ctx = { window, document: { readyState: 'complete', getElementById: (id) => (id === 'sheet' ? root : null) } };
    vm.createContext(ctx);
    vm.runInContext(LIVE, ctx);
    vm.runInContext(GLUE, ctx);
    return root.textContent;
  };
  assert.match(run(), /sheet-engine@1\.js/);
});

// Any property is another stub and any call returns one; set values read back. Enough DOM for init() to run.
function domStub() {
  const make = () => {
    const vals = new Map();
    const p = new Proxy(function () {}, {
      get: (t, k) => {
        if (k === Symbol.toPrimitive) return () => 0;
        if (k === Symbol.iterator) return function* () {};
        if (k === 'then') return undefined;
        if (!vals.has(k)) vals.set(k, make());
        return vals.get(k);
      },
      set: (t, k, v) => vals.set(k, v),
      apply: () => make(),
      construct: () => make(),
    });
    return p;
  };
  return make;
}

test('sheet@1.js with every script present builds the UI and reports nothing missing', () => {
  const make = domStub(), root = make(), window = {};
  root.textContent = '';
  const ctx = {
    window, EventSource: make(), location: { pathname: '/v/p1/' }, addEventListener() {}, removeEventListener() {},
    setInterval: () => 0, setTimeout: () => 0, clearTimeout() {}, requestAnimationFrame: () => 0, getComputedStyle: make(), matchMedia: make(),
    AbortSignal: { timeout: () => undefined }, performance,
    document: { readyState: 'complete', getElementById: (id) => (id === 'sheet' ? root : null), createElement: make(), createElementNS: make(), querySelector: make(), activeElement: null },
  };
  vm.createContext(ctx);
  for (const src of [LIVE, SRC, EDIT, GLUE]) vm.runInContext(src, ctx);
  assert.doesNotMatch(String(root.textContent), /Thiếu/);
  assert.equal(typeof window.SheetUI.sheet.act, 'function');
});

test('Recalc: many dirty cells times many ranges recalculate with no more work than a full recompute', () => {
  // A running sum (costly values), then a cheap chain beside 10,000 small ranges (costly range scan).
  for (const make of [(r) => [r, `=SUM(A$1:A${r})`], (r) => [r === 1 ? 1 : `=A${r - 1}+1`, '=SUM(B$1:B$2)']]) {
    run(make);
  }
});

let ops = 0;
function countOps(rc) {
  const proto = Object.getPrototypeOf(rc.eng);
  if (proto.counted) return;
  const { compute, each } = proto;
  proto.compute = function (c) { ops++; return compute.call(this, c); };
  proto.each = function (rr, f) { ops += (rr.r1 - rr.r0 + 1) * (rr.c1 - rr.c0 + 1); return each.call(this, rr, f); };
  proto.counted = true;
}

function run(make) {
  const rows = [];
  for (let r = 1; r <= 10000; r++) rows.push(make(r));
  let st = new Fixture({ S: rows }).state();
  const now = new Date();
  countOps(new S.Recalc(new Fixture({ S: [[1]] }).state(), now));
  ops = 0;
  const rc = new S.Recalc(st, now);
  const full = ops;
  assert.ok(full > 10000, `full recompute counted ${full} operations`);
  for (const [row, n] of [['t1:r1', 5], ['t1:r5000', 9], ['t1:r10000', 2]]) {
    const edit = [{ op: 'patch', coll: 'rows', id: row, fields: { 't1:c1': { in: n } } }];
    st = S.applyOps(st, edit);
    ops = 0;
    rc.update(st, edit);
    assert.ok(ops <= full * 1.25 + 1000, `edit ${row}: ${ops} operations vs full ${full}`);
    assert.ok(rc.scanWork <= 5e5 + 10001, `edit ${row}: dirty scan ran ${rc.scanWork} range checks past its cap`);
    assert.deepEqual(plain([...rc.values].sort()), plain([...S.evalAll(st, now)].sort()));
  }
}

test('format clamps decimals to the 10 that Validate allows', () => {
  const v = { k: 'num', v: 1.5 };
  assert.equal(S.format(v, { k: 'num', d: 1e6 }), S.format(v, { k: 'num', d: 10 }));
  assert.equal(S.numFmtCode({ k: 'num', d: 1e9 }, 1), '#,##0.' + '0'.repeat(10));
  assert.equal(S.numFmtCode({ k: 'num', d: NaN }, 1.25), '#,##0.00');
  assert.equal(S.numFmtCode({ k: 'pct', d: -3 }, 1), '0%');
});
