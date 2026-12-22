// Artifold Sheet editing: pure builders of record ops (input, paste, fill, structure, tabs, formats) and undo. Loaded before sheet@1.js.
(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const E = window.SheetEngine, L = window.Live;
  const MAX_COLS = 200, MAX_TABS = 20, MAX_RECORDS = 10000, MAX_INPUT = 10000, BATCH = 100;
  const TOO_MANY = loc('Bảng tính tối đa 10.000 bản ghi (dòng, cột, trang tính)'), TOO_LONG = loc('Ô tối đa 10.000 ký tự');
  const NEW_ROWS = 50, NEW_COLS = 26, MIN_W = 20, MAX_W = 2000;
  const HEX = /^#[0-9a-fA-F]{6}$/, ALIGNS = new Set(['left', 'center', 'right']), BAD_NAME = /['![\]*?/\\:]/;

  const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);
  const own = (o, k) => (isObj(o) && Object.hasOwn(o, k) ? o[k] : undefined);
  const fail = (msg) => Object.assign(new Error(msg), { kind: 'edit' });
  const apply = (st, ops) => L.applyOps(st, ops).state;
  const cellOf = (row, col) => (isObj(own(row, col)) ? row[col] : null);

  // Deep equality of JSON values, key order ignored; undefined counts as null.
  function same(a, b) {
    a ??= null;
    b ??= null;
    if (a === b) return true;
    if (typeof a !== 'object' || typeof b !== 'object' || a === null || b === null || Array.isArray(a) !== Array.isArray(b)) return false;
    const ka = Object.keys(a), kb = Object.keys(b);
    return ka.length === kb.length && ka.every((k) => Object.hasOwn(b, k) && same(a[k], b[k]));
  }

  // ---- selection ----
  const box = (s) => ({ t: Math.min(s.r1, s.r2), b: Math.max(s.r1, s.r2), l: Math.min(s.c1, s.c2), r: Math.max(s.c1, s.c2) });
  const clamp = (v, n) => Math.min(Math.max(v, 0), n - 1);
  // r1/c1 is the active cell; extending moves only the far corner r2/c2.
  function moveSel(s, dr, dc, nR, nC, extend) {
    if (extend) return { r1: s.r1, c1: s.c1, r2: clamp(s.r2 + dr, nR), c2: clamp(s.c2 + dc, nC) };
    const r = clamp(s.r1 + dr, nR), c = clamp(s.c1 + dc, nC);
    return { r1: r, c1: c, r2: r, c2: c };
  }

  // ---- ids and limits ----
  function freshId(st, client, n) {
    for (;;) {
      const id = `${client}:${++n}`;
      if (!Object.values(st || {}).some((recs) => isObj(recs) && Object.hasOwn(recs, id))) return [id, n];
    }
  }
  const countRecords = (st) => Object.values(st || {}).reduce((n, recs) => n + (isObj(recs) ? Object.keys(recs).length : 0), 0);

  // The server's limits, checked before sending; null when the ops fit. Op count is not limited: callers send in chunks.
  function check(st, ops) {
    const next = apply(st, ops);
    if (countRecords(next) > MAX_RECORDS) return TOO_MANY;
    const g = E.loadGrid(next);
    if (g.tabs.length > MAX_TABS) return loc('Tối đa 20 trang tính');
    if (g.tabs.some((t) => g.cols.get(t.id).ids.length > MAX_COLS)) return loc('Tối đa 200 cột mỗi trang tính');
    return null;
  }

  // One op per record (patches folded into the set or patch before them), then structure first.
  const RANK = { tabs: 0, meta: 1, cols: 2 };
  function order(ops) {
    const by = new Map();
    for (const o of ops) {
      const k = o.coll + '\n' + o.id, prev = by.get(k);
      if (prev && o.op === 'patch' && prev.op === 'set') by.set(k, { ...prev, data: apply({ c: { r: prev.data } }, [{ op: 'patch', coll: 'c', id: 'r', fields: o.fields }]).c.r });
      else if (prev && o.op === 'patch' && prev.op === 'patch') by.set(k, { ...prev, fields: { ...prev.fields, ...o.fields } });
      else by.set(k, o);
    }
    const rank = (o) => RANK[o.coll] ?? (o.op === 'set' ? 3 : 4);
    return [...by.values()].map((o, i) => [o, i]).sort((a, b) => rank(a[0]) - rank(b[0]) || a[1] - b[1]).map((x) => x[0]);
  }
  // Batches of at most 100 ops, in order, so structure travels in or before the batch that needs it.
  function chunks(ops, n = BATCH) {
    const out = [];
    for (let i = 0; i < ops.length; i += n) out.push(ops.slice(i, i + n));
    return out;
  }

  // ---- structure ----
  const axisOf = (g, tab, coll) => (coll === 'rows' ? g.rows : g.cols).get(tab) || { ids: [], ats: [] };

  // n new rows or columns before 0-based index i; rows tied with the one before are re-keyed (as Go's insert).
  function insertOps(ctx, tab, coll, i, n) {
    const a = axisOf(ctx.grid, tab, coll), lo = i > 0 ? a.ats[i - 1] : '';
    let j = i;
    while (lo !== '' && j < a.ats.length && a.ats[j] === lo) j++;
    const keys = E.nKeysBetween(lo, j < a.ats.length ? a.ats[j] : '', n + j - i), ops = [];
    for (let k = i; k < j; k++) ops.push({ op: 'patch', coll, id: a.ids[k], fields: { at: keys[n + k - i] } });
    for (let k = 0; k < n; k++) ops.push({ op: 'set', coll, id: ctx.id(), data: { tab, at: keys[k] } });
    return ops;
  }

  function removeOps(ctx, tab, coll, i, n) {
    const a = axisOf(ctx.grid, tab, coll);
    if (n >= a.ids.length) throw fail(coll === 'rows' ? loc('Không thể xoá hết các dòng') : loc('Không thể xoá hết các cột'));
    return a.ids.slice(i, i + n).map((id, k) => ({ op: 'set', coll, id, data: { tab, at: a.ats[i + k], gone: 1 } }));
  }

  // Grows each tab in need ({tab: [rows, cols]}) to at least that extent.
  // Limits are checked before any key is made, so a far reference (=A200000) fails fast.
  function growOps(ctx, need) {
    let add = 0, ops = [];
    for (const [tab, [rows, cols]] of need) {
      const [n, c] = ctx.grid.extent(tab);
      if (cols > MAX_COLS && cols > c) throw fail(loc('Tối đa 200 cột mỗi trang tính'));
      add += Math.max(0, rows - n) + Math.max(0, cols - c);
    }
    if (add && countRecords(ctx.state) + add > MAX_RECORDS) throw fail(TOO_MANY);
    for (const [tab, [rows, cols]] of need) {
      const [n, c] = ctx.grid.extent(tab);
      if (rows > n) ops = ops.concat(insertOps(ctx, tab, 'rows', n, rows - n));
      if (cols > c) ops = ops.concat(insertOps(ctx, tab, 'cols', c, cols - c));
    }
    return ops;
  }

  // ---- cells ----
  const style = (cell) => {
    const s = { ...(cell || {}) };
    delete s.in;
    return s;
  };
  // A cell without content or format is removed from its row (null).
  function tidy(cell) {
    if (!cell) return null;
    const c = { ...cell };
    if (c.in === undefined || c.in === '') delete c.in;
    return Object.keys(c).length ? c : null;
  }
  const cpLen = (s) => [...s].length;

  // writes: [{ri, ci, make(grid, oldCell) -> cell}]; grows the tab (and tabs that formulas reach) in the same ops.
  function writeOps(ctx, tab, writes) {
    const need = new Map([[tab, [0, 0]]]);
    for (const w of writes) {
      const e = need.get(tab);
      need.set(tab, [Math.max(e[0], w.ri + 1), Math.max(e[1], w.ci + 1)]);
    }
    for (let pass = 0; ; pass++) {
      const grow = growOps(ctx, need), st = apply(ctx.state, grow), g = E.loadGrid(st), fields = new Map();
      let more = false;
      for (const w of writes) {
        const rowId = g.rowId(tab, w.ri + 1), colId = g.colId(tab, w.ci + 1), old = cellOf(own(st.rows, rowId), colId);
        let cell;
        try {
          cell = tidy(w.make(g, old));
          if (typeof cell?.in === 'string' && cpLen(cell.in) > MAX_INPUT) throw fail(TOO_LONG);
        } catch (e) {
          if (e.kind === 'outside' && pass < 2) {
            for (const x of e.need) {
              const cur = need.get(x.tab) || [0, 0];
              need.set(x.tab, [Math.max(cur[0], x.rows), Math.max(cur[1], x.cols)]);
            }
            more = true;
            continue;
          }
          throw fail(writes.length > 1 ? loc(`Ô {0}{1}: {2}`, E.colName(w.ci + 1), w.ri + 1, e.message) : e.message);
        }
        if (same(cell, old)) continue;
        if (!fields.has(rowId)) fields.set(rowId, {});
        fields.get(rowId)[colId] = cell;
      }
      if (more) continue;
      return order([...grow, ...[...fields].map(([id, f]) => ({ op: 'patch', coll: 'rows', id, fields: f }))]);
    }
  }

  // Typed text into one cell; reach ({ri, ci}, may be past the end) is created in the same ops, for Enter/Tab off the edge.
  function inputOps(ctx, tab, ri, ci, text, reach) {
    if (text !== null && cpLen(String(text)) > MAX_INPUT) throw fail(TOO_LONG);
    const writes = text === null ? [] : [{ ri, ci, make: (g, old) => ({ ...style(old), in: E.cellInput(g, tab, text) }) }];
    if (reach) writes.push({ ...reach, make: (g, old) => old });
    return writes.length ? writeOps(ctx, tab, writes) : [];
  }

  // ---- clipboard ----
  const textClip = (rows) => ({ cells: rows.map((r) => r.map((text) => ({ text }))) });

  // Own cells as a clip: formulas in A1 form (shifted on paste), formats kept; text is what the grid shows.
  function clipOf(ctx, tab, b, show) {
    const g = ctx.grid, cells = [], text = [];
    for (let r = b.t; r <= b.b; r++) {
      const rowId = g.rowId(tab, r + 1), row = own(ctx.state.rows, rowId), cr = [], tr = [];
      for (let c = b.l; c <= b.r; c++) {
        const colId = g.colId(tab, c + 1), cell = cellOf(row, colId), v = own(cell, 'in');
        cr.push({ in: typeof v === 'string' && v.startsWith('=') ? E.toA1Form(g, tab, v) : v, style: style(cell) });
        tr.push(show(rowId, colId));
      }
      cells.push(cr);
      text.push(tr);
    }
    return { tab, r: b.t, c: b.l, cells, text: toTSV(text) };
  }

  // A clip into the selection's top-left; tiled when the selection is a whole multiple of it.
  function pasteOps(ctx, tab, b, clip) {
    const h = clip.cells.length, w = clip.cells.reduce((m, r) => Math.max(m, r.length), 0);
    if (!h || !w) return [];
    const bh = b.b - b.t + 1, bw = b.r - b.l + 1, H = bh % h === 0 ? bh : h, W = bw % w === 0 ? bw : w, writes = [];
    for (let i = 0; i < H; i++) {
      for (let j = 0; j < W; j++) {
        const src = clip.cells[i % h][j % w] || { text: '' }, ri = b.t + i, ci = b.l + j;
        let make;
        if ('text' in src) make = (g, old) => ({ ...style(old), in: E.cellInput(g, tab, src.text) });
        else {
          const v = src.in, a1 = typeof v === 'string' && v.startsWith('=') ? E.shiftFormula(v, ri - clip.r - (i % h), ci - clip.c - (j % w)) : null;
          make = (g) => ({ ...src.style, in: a1 === null ? v : E.cellInput(g, tab, a1) });
        }
        writes.push({ ri, ci, make });
      }
    }
    return writeOps(ctx, tab, writes);
  }

  // Ctrl+D / Ctrl+R: the first row (column) into the rest; a single row (column) copies the one before it.
  function fillOps(ctx, tab, b, dir) {
    const down = dir === 'down', first = down ? b.t : b.l, last = down ? b.b : b.r, src = first === last ? first - 1 : first;
    if (src < 0) return [];
    const from = down ? { t: src, b: src, l: b.l, r: b.r } : { t: b.t, b: b.b, l: src, r: src };
    const to = down ? { ...b, t: src + 1 } : { ...b, l: src + 1 };
    return pasteOps(ctx, tab, to, clipOf(ctx, tab, from, () => ''));
  }

  // Calls f(oldCell) for each cell of the box inside the extent, except where skip(r, c); collects changed cells as patches.
  function eachCell(ctx, tab, b, f, skip) {
    const g = ctx.grid, [n, m] = g.extent(tab), ops = [];
    for (let r = b.t; r <= Math.min(b.b, n - 1); r++) {
      const rowId = g.rowId(tab, r + 1), row = own(ctx.state.rows, rowId), fields = {};
      let any = false;
      for (let c = b.l; c <= Math.min(b.r, m - 1); c++) {
        if (skip?.(r, c)) continue;
        const colId = g.colId(tab, c + 1), old = cellOf(row, colId), cell = tidy(f(old));
        if (!same(cell, old)) fields[colId] = cell, any = true;
      }
      if (any) ops.push({ op: 'patch', coll: 'rows', id: rowId, fields });
    }
    return ops;
  }
  const clearOps = (ctx, tab, b, skip) => eachCell(ctx, tab, b, style, skip);
  const styleOps = (ctx, tab, b, fn) => eachCell(ctx, tab, b, (old) => fn({ ...(old || {}) }));

  // Cell transforms for the toolbar.
  const DEF_D = { VND: 0, USD: 2, EUR: 2 };
  const styleFns = {
    // On when any cell of the box lacks the flag, else off.
    toggle(ctx, tab, b, flag) {
      let all = true;
      eachCell(ctx, tab, b, (old) => {
        if (own(old, flag) !== true) all = false;
        return old;
      });
      return (c) => {
        if (all) delete c[flag];
        else c[flag] = true;
        return c;
      };
    },
    fmt: (k, cur) => (c) => {
      if (!k) delete c.fmt;
      else c.fmt = k === 'cur' ? { k, cur: cur || 'VND' } : { k };
      return c;
    },
    // shown(cell) gives the decimals on screen when the format has none.
    decimals: (delta, shown) => (c) => {
      const f = isObj(c.fmt) ? c.fmt : { k: 'num' };
      if (f.k === 'date' || f.k === 'text') return c;
      const base = Number.isInteger(f.d) ? f.d : f.k === 'cur' ? DEF_D[f.cur] ?? 0 : shown?.(c) ?? 0;
      c.fmt = { ...f, d: Math.min(10, Math.max(0, base + delta)) };
      return c;
    },
    set: (field, v) => (c) => {
      const ok = field === 'align' ? ALIGNS.has(v) : HEX.test(v);
      if (ok) c[field] = v;
      else delete c[field];
      return c;
    },
  };

  const widthOps = (ctx, colId, w) => [{ op: 'patch', coll: 'cols', id: colId, fields: { w: Math.min(MAX_W, Math.max(MIN_W, Math.round(w))) } }];

  // ---- tabs ----
  function validName(ctx, name, self) {
    if (cpLen(name) < 1 || cpLen(name) > 60) throw fail(loc('Tên trang tính dài 1–60 ký tự'));
    if (BAD_NAME.test(name)) throw fail(loc("Tên trang tính không chứa ' ! [ ] * ? / \\ :"));
    const other = ctx.grid.tabByName(name);
    if (other && other.id !== self) throw fail(loc(`Tên trang tính "{0}" đã có`, name));
  }
  function newTabName(g) {
    for (let n = g.tabs.length + 1; ; n++) if (!g.tabByName(loc('Trang tính ') + n)) return loc('Trang tính ') + n;
  }
  const metaOf = (st) => own(own(st, 'meta'), 'sheet');
  function addTabOps(ctx, name) {
    name = E.nfc(name.trim());
    validName(ctx, name, null);
    const id = ctx.id(), meta = metaOf(ctx.state);
    const ops = [{ op: 'set', coll: 'tabs', id, data: { name } }];
    if (meta) ops.push({ op: 'patch', coll: 'meta', id: 'sheet', fields: { tabs: [...(Array.isArray(meta.tabs) ? meta.tabs : []), id] } });
    else ops.push({ op: 'set', coll: 'meta', id: 'sheet', data: { v: 1, title: '', tabs: [id], tz: 'Asia/Ho_Chi_Minh' } });
    ops.push(...insertOps(ctx, id, 'cols', 0, NEW_COLS), ...insertOps(ctx, id, 'rows', 0, NEW_ROWS));
    return order(ops);
  }
  function renameTabOps(ctx, tabId, name) {
    name = E.nfc(name.trim());
    validName(ctx, name, tabId);
    return own(own(ctx.state.tabs, tabId), 'name') === name ? [] : [{ op: 'patch', coll: 'tabs', id: tabId, fields: { name } }];
  }
  function deleteTabOps(ctx, tabId) {
    if (ctx.grid.tabs.length <= 1) throw fail(loc('Không thể xoá trang tính cuối cùng'));
    return [{ op: 'set', coll: 'tabs', id: tabId, data: { ...ctx.state.tabs[tabId], gone: 1 } }];
  }
  function moveTabOps(ctx, tabId, delta) {
    const ids = ctx.grid.tabs.map((t) => t.id), i = ids.indexOf(tabId), j = i + delta;
    if (i < 0 || j < 0 || j >= ids.length) return [];
    [ids[i], ids[j]] = [ids[j], ids[i]];
    const rest = (metaOf(ctx.state)?.tabs || []).filter((id) => !ids.includes(id));
    return [{ op: 'patch', coll: 'meta', id: 'sheet', fields: { tabs: [...ids, ...rest] } }];
  }

  // ---- undo ----
  // Created records are undone by marking them gone (soft delete, like every sheet delete).
  function goneOf(coll, d) {
    if (coll === 'tabs') return { name: own(d, 'name'), gone: 1 };
    if (coll === 'rows' || coll === 'cols') return { tab: own(d, 'tab'), at: own(d, 'at'), gone: 1 };
    if (['charts', 'validations', 'condfmts', 'names', 'protections', 'pivots'].includes(coll)) return { ...d, gone: 1 };
    return d;
  }
  // Per changed cell field (patches) or record (sets): u is the value undo writes, r the value redo writes.
  function record(before, ops) {
    const after = apply(before, ops), changes = [];
    for (const o of ops) {
      const b = own(own(before, o.coll), o.id), a = own(own(after, o.coll), o.id);
      if (o.op === 'patch') {
        for (const f of Object.keys(o.fields)) changes.push({ coll: o.coll, id: o.id, field: f, u: own(b, f) ?? null, r: own(a, f) ?? null });
      } else if (o.op === 'set') changes.push({ coll: o.coll, id: o.id, field: null, u: b === undefined ? goneOf(o.coll, a) : b, r: a });
    }
    return { changes };
  }
  // Writes back only what still holds this client's value; anything changed since by someone else stays.
  // Undoing a creation never hides others' data: a created column with their cells stays, a created tab is all or nothing.
  function revert(entry, st, dir) {
    const undo = dir === 'undo', ops = [], held = new Set();
    let skipped = 0, note = null;
    const holds = (c) => {
      const rec = own(own(st, c.coll), c.id);
      return same(c.field === null ? rec : own(rec, c.field), undo ? c.r : c.u);
    };
    const made = (c) => undo && c.field === null && own(c.u, 'gone') === 1 && own(c.r, 'gone') !== 1;
    const put = (c) => (c.field === null ? { op: 'set', coll: c.coll, id: c.id, data: c[undo ? 'u' : 'r'] } : { op: 'patch', coll: c.coll, id: c.id, fields: { [c.field]: c[undo ? 'u' : 'r'] } });
    // Column data is judged after this entry's own cell reverts, so only others' values keep a created column.
    const after = apply(st, entry.changes.filter((c) => !(c.coll === 'cols' && made(c)) && holds(c)).map(put));
    const filled = (colId) => Object.values(after.rows || {}).some((row) => own(row, 'gone') !== 1 && own(row, colId) != null);
    for (const t of entry.changes) {
      if (t.coll !== 'tabs' || !made(t)) continue;
      const unit = entry.changes.filter((c) => (c.coll === 'tabs' && c.id === t.id) || c.coll === 'meta' || (c.field === null && own(c.r, 'tab') === t.id));
      if (unit.some((c) => c.coll !== 'meta' && (!holds(c) || (c.coll === 'cols' && filled(c.id))))) {
        unit.forEach((c) => held.add(c));
        note = loc(`Trang tính "{0}" đã được người khác sửa sau bạn nên giữ nguyên`, own(t.r, 'name'));
      }
    }
    for (const c of entry.changes) {
      if (held.has(c)) continue;
      if (!holds(c)) {
        skipped++;
        continue;
      }
      if (c.coll === 'cols' && made(c) && filled(c.id)) {
        note ??= loc('Cột bạn thêm đã có dữ liệu của người khác nên giữ nguyên');
        continue;
      }
      ops.push(put(c));
    }
    return { ops: order(ops), skipped, note };
  }
  const forget = (entry, ids) => {
    const gone = new Set(ids);
    return { ...entry, changes: entry.changes.filter((c) => !gone.has(c.id)) };
  };

  // TSV as Sheets and Excel read it: a cell with a tab, newline or leading quote is quoted.
  const toTSV = (rows) => rows.map((r) => r.map((s) => (/[\t\n\r]|^"/.test(s) ? '"' + s.replaceAll('"', '""') + '"' : s)).join('\t')).join('\n');

  window.SheetEdit = {
    box, moveSel, freshId, countRecords, check, order, chunks, same,
    insertOps, removeOps, inputOps, writeOps, textClip, clipOf, pasteOps, fillOps, clearOps, styleOps, style: styleFns, widthOps,
    newTabName, addTabOps, renameTabOps, deleteTabOps, moveTabOps, record, revert, forget, toTSV,
  };
})();
