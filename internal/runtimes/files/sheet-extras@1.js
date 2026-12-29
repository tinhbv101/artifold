(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const E = window.SheetEngine, X = window.SheetEdit, L = window.Live;
  const PALETTE = {
    red: { bg: '#fde2e1', fg: '#9b1c1c', solid: '#e5484d' },
    orange: { bg: '#fde9d7', fg: '#9a4a00', solid: '#f08c2e' },
    yellow: { bg: '#fdf3c4', fg: '#7a5d00', solid: '#e8c21a' },
    green: { bg: '#ddf3e4', fg: '#1d6b37', solid: '#2f9e57' },
    blue: { bg: '#dde9fb', fg: '#1e4e9c', solid: '#3b7ddd' },
    purple: { bg: '#ece2fb', fg: '#5b2a9c', solid: '#8b5cf6' },
    gray: { bg: '#e9e9ec', fg: '#3f3f46', solid: '#8b8b93' },
  };
  const SERIES = ['#3b7ddd', '#c96a10', '#dc3f45', '#2f8f50', '#8b5cf6', '#a37b00', '#0f8f84', '#7d7d86'];
  const RULES = [['gt', loc('Lớn hơn')], ['lt', loc('Nhỏ hơn')], ['between', loc('Trong khoảng')], ['eq', loc('Bằng')], ['text', loc('Chứa chữ')], ['scale', loc('Thang màu')]];
  const TYPES = [['bar', loc('Cột')], ['line', loc('Đường')], ['pie', loc('Tròn')]];
  const STYLES = [['red', loc('Đỏ')], ['orange', 'Cam'], ['yellow', loc('Vàng')], ['green', loc('Xanh lá')], ['blue', loc('Xanh dương')], ['purple', loc('Tím')], ['gray', loc('Xám')]];
  const INVALID_BG = '#fdecea';

  const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);
  const own = (o, k) => (isObj(o) && Object.hasOwn(o, k) ? o[k] : undefined);
  const live = (st, coll, tab) => Object.entries(own(st, coll) || {}).filter(([, d]) => isObj(d) && own(d, 'gone') !== 1 && own(d, 'tab') === tab);

  function toIdRange(g, tab, a1) {
    const s = String(a1).trim().toUpperCase();
    if (!/^\$?[A-Z]{1,3}\$?[0-9]{1,7}(:\$?[A-Z]{1,3}\$?[0-9]{1,7})?$/.test(s)) throw new Error(loc(`Vùng "{0}" không hợp lệ — dùng dạng A1:C9`, a1));
    return E.toIdForm(g, tab, '=' + s).slice(1);
  }
  const colNum = (s) => [...s].reduce((n, ch) => n * 26 + ch.charCodeAt(0) - 64, 0);
  function boxOf(g, tab, idRange) {
    const a1 = E.toA1Form(g, tab, '=' + idRange).slice(1).replaceAll('$', '');
    const m = /^([A-Z]+)([0-9]+)(?::([A-Z]+)([0-9]+))?$/.exec(a1);
    if (!m) return null;
    const c1 = colNum(m[1]), r1 = Number(m[2]), c2 = m[3] ? colNum(m[3]) : c1, r2 = m[4] ? Number(m[4]) : r1;
    return { t: Math.min(r1, r2) - 1, b: Math.max(r1, r2) - 1, l: Math.min(c1, c2) - 1, r: Math.max(c1, c2) - 1 };
  }
  const a1Of = (g, tab, idRange) => E.toA1Form(g, tab, '=' + idRange).slice(1);
  function anchorIds(s) {
    const m = /^\{r:([^,}]+),c:([^,}]+)\}$/.exec(String(s));
    return m ? { row: m[1], col: m[2] } : null;
  }
  const inBox = (b, ri, ci) => ri >= b.t && ri <= b.b && ci >= b.l && ci <= b.r;

  const numOf = (v) => (v?.k === 'num' ? v.v : null);
  const textOf = (v) => (v?.k === 'num' ? E.fmtGeneral(v.v) : v?.k === 'bool' ? (v.v ? 'TRUE' : 'FALSE') : v && v.k !== 'empty' ? String(v.v ?? '') : '');
  const KIND_RANK = { num: 0, str: 1, bool: 2, err: 3 };
  const VI = new Intl.Collator('vi');
  function compare(a, b, desc) {
    const ra = KIND_RANK[a?.k] ?? 4, rb = KIND_RANK[b?.k] ?? 4;
    if (ra !== rb || ra === 4) return ra - rb;
    let c;
    if (a.k === 'num') c = a.v - b.v;
    else if (a.k === 'str') c = VI.compare(a.v, b.v);
    else if (a.k === 'bool') c = Number(a.v) - Number(b.v);
    else c = String(a.v).localeCompare(String(b.v));
    return desc ? -c : c;
  }

  function chartData(g, values, tab, b) {
    const val = (r, c) => values.get(E.cellKey(tab, g.rowId(tab, r + 1), g.colId(tab, c + 1)));
    const labelCol = b.r > b.l ? b.l : null, c0 = labelCol === null ? b.l : b.l + 1;
    const first = [];
    for (let c = c0; c <= b.r; c++) first.push(val(b.t, c));
    const filled = first.filter((v) => v && v.k !== 'empty');
    const header = filled.length > 0 && filled.every((v) => v.k === 'str');
    const r0 = header ? b.t + 1 : b.t, labels = [], series = [];
    for (let r = r0; r <= b.b; r++) labels.push(labelCol === null ? String(r - r0 + 1) : textOf(val(r, labelCol)));
    for (let c = c0; c <= b.r; c++) {
      const values = [];
      for (let r = r0; r <= b.b; r++) values.push(numOf(val(r, c)));
      series.push({ name: header ? textOf(val(b.t, c)) : loc(`Chuỗi {0}`, c - c0 + 1), values });
    }
    return { labels, series };
  }

  const r2 = (n) => Math.round(n * 100) / 100;
  const cut = (s, n) => (s.length > n ? s.slice(0, n - 1) + '…' : s);
  function axes(data, w, h) {
    const all = data.series.flatMap((s) => s.values).filter((v) => v !== null);
    let lo = Math.min(0, ...all), hi = Math.max(0, ...all);
    if (lo === hi) hi = lo + 1;
    const ticks = [0, 1, 2, 3, 4].map((i) => lo + ((hi - lo) * i) / 4), labels = ticks.map((v) => E.fmtGeneral(Math.round(v * 100) / 100));
    const left = Math.min(Math.floor(w / 2), Math.max(44, Math.ceil(Math.max(...labels.map((t) => t.length)) * 6.5) + 8));
    const box = { x: left, y: 10, w: Math.max(10, w - left - 10), h: Math.max(10, h - 40) };
    const y = (v) => r2(box.y + box.h - ((v - lo) / (hi - lo)) * box.h), out = [];
    ticks.forEach((v, i) => {
      const yy = y(v);
      out.push({ t: 'line', cls: 'sx-grid', a: { x1: box.x, x2: box.x + box.w, y1: yy, y2: yy } });
      out.push({ t: 'text', cls: 'sx-tick', a: { x: box.x - 4, y: yy + 4, 'text-anchor': 'end' }, text: labels[i] });
    });
    const n = Math.max(1, data.labels.length), step = Math.ceil(n / Math.max(1, Math.floor(box.w / 48)));
    data.labels.forEach((l, i) => {
      if (i % step) return;
      out.push({ t: 'text', cls: 'sx-tick', a: { x: r2(box.x + (box.w * (i + 0.5)) / n), y: box.y + box.h + 16, 'text-anchor': 'middle' }, text: cut(l, 10) });
    });
    return { box, y, out, n };
  }
  function legend(names, w, y0) {
    return names.flatMap((name, i) => {
      const x = 8 + (i % 4) * Math.floor((w - 16) / 4), y = y0 + Math.floor(i / 4) * 16;
      return [{ t: 'rect', cls: 'sx-key', a: { x, y: y - 9, width: 10, height: 10, fill: SERIES[i % SERIES.length] } },
        { t: 'text', cls: 'sx-tick', a: { x: x + 14, y }, text: cut(name, 16) }];
    });
  }
  function chartShapes(type, data, w, h) {
    if (type === 'pie') return pieShapes(data, w, h);
    const keyH = data.series.length > 1 ? 16 * Math.ceil(data.series.length / 4) + 4 : 0;
    const { box, y, out, n } = axes(data, w, h - keyH), slot = box.w / n;
    data.series.forEach((s, si) => {
      const color = SERIES[si % SERIES.length];
      if (type === 'bar') {
        const bw = Math.max(1, (slot * 0.8) / data.series.length);
        s.values.forEach((v, i) => {
          if (v === null) return;
          const y0 = y(0), yv = y(v);
          out.push({ t: 'rect', cls: 'sx-bar', a: { x: r2(box.x + slot * i + slot * 0.1 + bw * si), y: Math.min(y0, yv), width: r2(bw), height: r2(Math.abs(y0 - yv)), fill: color } });
        });
        return;
      }
      let pts = [];
      const flush = () => {
        if (pts.length) out.push({ t: 'polyline', cls: 'sx-line', a: { points: pts.join(' '), fill: 'none', stroke: color } });
        pts = [];
      };
      s.values.forEach((v, i) => (v === null ? flush() : pts.push(`${r2(box.x + slot * (i + 0.5))},${y(v)}`)));
      flush();
    });
    if (keyH) out.push(...legend(data.series.map((s) => s.name), w, h - keyH + 12));
    return out;
  }
  function pieShapes(data, w, h) {
    const s = data.series[0], out = [];
    if (!s) return out;
    const parts = s.values.map((v, i) => [data.labels[i], v]).filter(([, v]) => v > 0), total = parts.reduce((t, [, v]) => t + v, 0);
    if (!total) return out;
    const keyH = 16 * Math.ceil(parts.length / 4) + 4, cx = w / 2, cy = (h - keyH) / 2, rad = Math.max(4, Math.min(w, h - keyH) / 2 - 8);
    let a = -Math.PI / 2;
    parts.forEach(([, v], i) => {
      const da = (v / total) * Math.PI * 2, b = a + da, fill = SERIES[i % SERIES.length];
      const p = (t) => `${r2(cx + rad * Math.cos(t))},${r2(cy + rad * Math.sin(t))}`;
      const d = parts.length === 1 ? `M${r2(cx - rad)},${r2(cy)}a${r2(rad)},${r2(rad)} 0 1,0 ${r2(rad * 2)},0a${r2(rad)},${r2(rad)} 0 1,0 ${r2(-rad * 2)},0`
        : `M${r2(cx)},${r2(cy)}L${p(a)}A${r2(rad)},${r2(rad)} 0 ${da > Math.PI ? 1 : 0},1 ${p(b)}Z`;
      out.push({ t: 'path', cls: 'sx-slice', a: { d, fill } });
      a = b;
    });
    out.push(...legend(parts.map(([l, v]) => `${l} ${Math.round((v / total) * 100)}%`), w, h - keyH + 12));
    return out;
  }

  function cfMatch(f, v) {
    if (!v || v.k === 'empty') return false;
    const n = numOf(v), a = own(f, 'a'), b = own(f, 'b');
    switch (own(f, 'rule')) {
      case 'gt': return n !== null && n > a;
      case 'lt': return n !== null && n < a;
      case 'between': return n !== null && n >= Math.min(a, b) && n <= Math.max(a, b);
      case 'eq': return typeof a === 'number' ? n === a : textOf(v).toLowerCase() === String(a).toLowerCase();
      case 'text': return textOf(v).toLowerCase().includes(String(a).toLowerCase());
    }
    return false;
  }
  const hex = (n) => Math.round(n).toString(16).padStart(2, '0');
  function mix(to, t) {
    const c = [1, 3, 5].map((i) => parseInt(to.slice(i, i + 2), 16));
    return '#' + c.map((x) => hex(255 + (x - 255) * t)).join('');
  }
  function cfStyles(st, g, values, tab) {
    const rules = [];
    for (const [, f] of live(st, 'condfmts', tab)) {
      const b = boxOf(g, tab, own(f, 'range')), pal = PALETTE[own(f, 'style')];
      if (!b || !pal) continue;
      const rule = { f, b, pal };
      if (f.rule === 'scale') {
        let lo = Infinity, hi = -Infinity;
        for (let r = b.t; r <= b.b; r++) {
          for (let c = b.l; c <= b.r; c++) {
            const n = numOf(values.get(E.cellKey(tab, g.rowId(tab, r + 1), g.colId(tab, c + 1))));
            if (n !== null) lo = Math.min(lo, n), hi = Math.max(hi, n);
          }
        }
        Object.assign(rule, { lo, hi });
      }
      rules.push(rule);
    }
    const ra = g.rows.get(tab), ca = g.cols.get(tab);
    return (rowId, colId) => {
      const ri = (ra?.rank.get(rowId) || 0) - 1, ci = (ca?.rank.get(colId) || 0) - 1;
      if (ri < 0 || ci < 0) return null;
      let out = null;
      for (const x of rules) {
        if (!inBox(x.b, ri, ci)) continue;
        const v = values.get(E.cellKey(tab, rowId, colId));
        if (x.f.rule === 'scale') {
          const n = numOf(v);
          if (n !== null) out = { background: mix(x.pal.solid, x.hi > x.lo ? (n - x.lo) / (x.hi - x.lo) : 1) };
        } else if (cfMatch(x.f, v)) out = { background: x.pal.bg, color: x.pal.fg };
      }
      return out;
    };
  }
  function listFor(st, g, tab, rowId, colId) {
    const ri = (g.rows.get(tab)?.rank.get(rowId) || 0) - 1, ci = (g.cols.get(tab)?.rank.get(colId) || 0) - 1;
    if (ri < 0 || ci < 0) return null;
    let out = null;
    for (const [, v] of live(st, 'validations', tab)) {
      const b = boxOf(g, tab, own(v, 'range'));
      if (b && inBox(b, ri, ci) && Array.isArray(own(v, 'list'))) out = v.list;
    }
    return out;
  }
  const listOk = (list, text) => text === '' || list.includes(text);

  function viewIds(ids, spec, valueOf, textOfId) {
    const head = spec.header && ids.length ? [ids[0]] : [], body = spec.header ? ids.slice(1) : ids.slice();
    const filters = Object.entries(spec.filters || {}).filter(([, q]) => q);
    let out = body.filter((id) => filters.every(([col, q]) => textOfId(id, col).toLowerCase().includes(q.toLowerCase())));
    if (spec.sort) {
      const { col, desc } = spec.sort;
      out = out.map((id, i) => [id, i]).sort((a, b) => compare(valueOf(a[0], col), valueOf(b[0], col), desc) || a[1] - b[1]).map((x) => x[0]);
    }
    return [...head, ...out];
  }
  const viewActive = (spec) => Boolean(spec && (spec.sort || Object.values(spec.filters || {}).some(Boolean)));
  function viewGrid(g, specs, valueOf, textOfCell) {
    let v = null;
    for (const [tab, spec] of specs) {
      const ax = g.rows.get(tab);
      if (!ax || !viewActive(spec)) continue;
      v ||= Object.assign({}, g, { rows: new Map(g.rows) });
      const ids = viewIds(ax.ids, spec, (id, col) => valueOf(tab, id, col), (id, col) => textOfCell(tab, id, col));
      v.rows.set(tab, { ids, ats: ids.map((id) => ax.ats[ax.rank.get(id) - 1]), rank: new Map(ids.map((id, i) => [id, i + 1])) });
    }
    return v || g;
  }

  const ROW_FIELDS = new Set(['tab', 'at', 'h', 'gone']);
  function sortOps(ctx, values, tab, i0, i1, colId, desc) {
    const ids = ctx.grid.rows.get(tab).ids.slice(i0, i1 + 1);
    const val = (id) => values.get(E.cellKey(tab, id, colId));
    const src = ids.map((id, i) => [id, i]).sort((a, b) => compare(val(a[0]), val(b[0]), desc) || a[1] - b[1]).map((x) => x[0]);
    const to = new Map(src.map((s, i) => [s, ids[i]]));
    const cellsOf = (id) => Object.entries(own(ctx.state.rows, id) || {}).filter(([k]) => !ROW_FIELDS.has(k));
    const remap = (cell) => {
      const v = own(cell, 'in');
      if (typeof v !== 'string' || !v.startsWith('=')) return cell;
      return { ...cell, in: v.replace(/([{,]r:)([^,}]+)/g, (m, p, id) => (to.has(id) ? p + to.get(id) : m)) };
    };
    const ops = [];
    ids.forEach((id, i) => {
      if (src[i] === id) return;
      const fields = {};
      for (const [k] of cellsOf(id)) fields[k] = null;
      for (const [k, cell] of cellsOf(src[i])) fields[k] = remap(cell);
      ops.push({ op: 'patch', coll: 'rows', id, fields });
    });
    return ops;
  }

  function csvSep(text) {
    let best = ',', same = 0, wide = 0;
    for (const sep of [';', ',', '\t']) {
      const [head = [], ...rest] = parseCSV(text, sep, 21), n = 1 + rest.filter((r) => r.length === head.length).length;
      if (head.length > 1 && (n > same || (n === same && head.length > wide))) [best, same, wide] = [sep, n, head.length];
    }
    return best;
  }
  function parseCSV(text, sep = csvSep(text), max = Infinity) {
    const s = String(text).replace(/^\uFEFF/, '');
    if (!s.trim()) return [];
    const rows = [];
    let row = [], cell = '', q = false;
    for (let i = 0; i < s.length && rows.length < max; i++) {
      const ch = s[i];
      if (q) {
        if (ch === '"' && s[i + 1] === '"') cell += '"', i++;
        else if (ch === '"') q = false;
        else cell += ch;
      } else if (ch === '"' && cell === '') q = true;
      else if (ch === sep) row.push(cell), cell = '';
      else if (ch === '\n' || ch === '\r') {
        if (ch === '\r' && s[i + 1] === '\n') i++;
        row.push(cell), rows.push(row), row = [], cell = '';
      } else cell += ch;
    }
    if (cell !== '' || row.length) row.push(cell), rows.push(row);
    return rows.filter((r) => r.some((c) => c !== ''));
  }
  function freeName(g, name) {
    const base = String(name).replace(/['![\]*?/\\:]/g, '_').trim().slice(0, 50) || loc('Nhập');
    for (let n = 1; ; n++) if (!g.tabByName(n === 1 ? base : `${base} (${n})`)) return n === 1 ? base : `${base} (${n})`;
  }
  const CSV_NUM = /^[-+]?[\d.,]+$/, CSV_CODE = /^(\+|-?(0\d|\d{16}))/, CSV_UNCLEAR = /^[-+]?[1-9]\d{0,2},\d{3}$/;
  const CSV_DECIMAL = /^[-+]?(\d*\.(\d{1,2}|\d{4,})|0\.\d+|\d{4,}\.\d+)$/;
  const CSV_GROUPED = /^[-+]?(\d{1,3}(\.\d{3}){2,}|\d*,\d+|\d{1,3}(\.\d{3})+,\d+)$/, CSV_ONE_GROUP = /^[-+]?[1-9]\d{0,2}\.\d{3}$/;
  function csvDots(vals, semicolons) {
    if (vals.some((v) => CSV_DECIMAL.test(v))) return 'decimal';
    if (semicolons || vals.some((v) => CSV_GROUPED.test(v) && !CSV_UNCLEAR.test(v))) return 'groups';
    const one = vals.filter((v) => CSV_ONE_GROUP.test(v)), round = one.filter((v) => v.endsWith('0')).length;
    return !round ? 'decimal' : round === one.length ? 'groups' : 'unclear';
  }
  function csvCells(rows, semicolons) {
    const width = rows.reduce((n, r) => Math.max(n, r.length), 0), body = rows.slice(1);
    const dots = Array.from({ length: width }, (_, i) => csvDots(body.map((r) => (r[i] || '').trim()), semicolons));
    return rows.map((r) => r.map((raw, i) => {
      const t = raw.replace(/^'(?=[=+\-@\t\r])/, ''), v = t.trim();
      const unclear = (dots[i] !== 'groups' && CSV_UNCLEAR.test(v)) || (dots[i] === 'unclear' && CSV_ONE_GROUP.test(v));
      if (/^[=']/.test(t) || (CSV_NUM.test(v) && (CSV_CODE.test(v) || unclear))) return "'" + t;
      return dots[i] !== 'groups' && /^-?\d*\.\d+$/.test(v) ? v.replace('.', ',') : t;
    }));
  }
  function csvImportOps(ctx, name, rows, semicolons = false) {
    const add = X.addTabOps(ctx, freeName(ctx.grid, name)), tabId = add.find((o) => o.coll === 'tabs').id;
    const st = L.applyOps(ctx.state, add).state, c2 = { state: st, grid: E.loadGrid(st), id: ctx.id };
    return X.order([...add, ...X.pasteOps(c2, tabId, { t: 0, b: 0, l: 0, r: 0 }, X.textClip(csvCells(rows, semicolons)))]);
  }

  const PROTECTED = loc('Vùng ô được bảo vệ — chỉ chủ trang và người được cấp quyền mới sửa được');
  function lockedBoxes(g, st, me) {
    if (!me || me.owner) return [];
    return Object.values(own(st, 'protections') || {})
      .filter((p) => isObj(p) && own(p, 'gone') !== 1 && !(own(p, 'members') || []).includes(me.id))
      .map((p) => ({ tab: own(p, 'tab'), b: boxOf(g, own(p, 'tab'), own(p, 'range')) })).filter((x) => x.b);
  }
  function protectWho(people, ids) {
    if (!ids.length) return loc('chỉ chủ trang');
    return loc('cho phép ') + ids.map((id) => people.find((p) => p.id === id)?.name || '#' + id).join(', ');
  }
  function protectedHit(g, st, me, ops) {
    const boxes = lockedBoxes(g, st, me);
    if (!boxes.length) return null;
    const after = (prev, o) => {
      if (o.op === 'set') return o.data || {};
      if (o.op !== 'patch') return { gone: 1 };
      const next = { ...prev };
      for (const [k, v] of Object.entries(o.fields || {})) if (v === null) delete next[k]; else next[k] = v;
      return next;
    };
    const same = (a, b) => JSON.stringify(a) === JSON.stringify(b);
    for (const o of ops) {
      if (o.coll === 'tabs') {
        if ((o.op === 'delete' || own(after(own(st.tabs, o.id), o), 'gone') === 1) && boxes.some((x) => x.tab === o.id)) return PROTECTED;
        continue;
      }
      if (o.coll !== 'rows' && o.coll !== 'cols') continue;
      const prev = own(own(st, o.coll), o.id), tab = own(prev, 'tab'), i = (g[o.coll].get(tab)?.rank.get(o.id) || 0) - 1;
      if (!isObj(prev) || i < 0) continue;
      const next = after(prev, o), mine = boxes.filter((x) => x.tab === tab);
      const lane = (x) => (o.coll === 'rows' ? i >= x.b.t && i <= x.b.b : i >= x.b.l && i <= x.b.r);
      if (own(next, 'gone') === 1 || !same(own(prev, 'at'), own(next, 'at')) || !same(own(prev, 'tab'), own(next, 'tab'))) {
        if (mine.some(lane)) return PROTECTED;
        continue;
      }
      if (o.coll === 'cols') continue;
      for (const k of new Set([...Object.keys(prev), ...Object.keys(next)])) {
        const c = (g.cols.get(tab)?.rank.get(k) || 0) - 1;
        if (ROW_FIELDS.has(k) || c < 0 || same(prev[k], next[k])) continue;
        if (mine.some((x) => inBox(x.b, i, c))) return PROTECTED;
      }
    }
    return null;
  }
  function pivotRows(g, values, rec) {
    const t = E.pivotTable(g, values, rec);
    return t && t.map((row) => row.map(textOf));
  }

  const NS = 'http://www.w3.org/2000/svg', CHART_HEAD = 28;
  function attachUI(S) {
    if (S.extras) return;
    let people = [];
    addEventListener('message', (e) => {
      if (e.source !== window.parent || window.parent === window || !isObj(e.data) || e.data.k !== 'people' || !Array.isArray(e.data.list)) return;
      people = e.data.list.filter((p) => isObj(p) && Number.isInteger(p.id) && p.id > 0 && typeof p.name === 'string');
    });
    const U = window.SheetUI, views = new Map(), charts = new Map();
    let cache = {}, viewedState = null, pendingTab = null, panelEl = null;
    const px = (n) => n + 'px';
    const el = (tag, cls, parent, text) => {
      const n = document.createElement(tag);
      if (cls) n.className = cls;
      if (text !== undefined) n.textContent = text;
      parent?.append(n);
      return n;
    };
    const btn = (parent, text, title, cls = 'sh-tb') => {
      const b = el('button', cls, parent, text);
      b.type = 'button';
      if (title) b.title = title, b.setAttribute('aria-label', title);
      return b;
    };
    const viewing = () => viewActive(views.get(S.tab));
    const editable = () => Boolean(S.me?.canEdit) && !viewing() && !S.thumb;
    const valueOf = (tab, id, col) => S.recalc?.values.get(E.cellKey(tab, id, col));
    const cellText = (tab, id, col) => U.display(valueOf(tab, id, col), own(own(S.state.rows, id), col)).text;
    const stop = (n) => ['pointerdown', 'click', 'dblclick', 'contextmenu'].forEach((t) => n.addEventListener(t, (e) => e.stopPropagation()));
    const send = (ops) => S.act(ops, { unit: loc('dòng') });
    const removeObject = (coll, id) => send([{ op: 'set', coll, id, data: { ...S.state[coll][id], gone: 1 } }]);
    const addObject = (coll, data) => send([{ op: 'set', coll, id: S.newId(), data }]);

    function rules(tab) {
      if (cache.st === S.state && cache.g === S.data && cache.tab === tab) return cache;
      const ok = Boolean(S.recalc);
      cache = { st: S.state, g: S.data, tab, cf: ok ? cfStyles(S.state, S.data, S.recalc.values, tab) : () => null,
        lists: live(S.state, 'validations', tab).map(([, v]) => ({ b: boxOf(S.data, tab, own(v, 'range')), list: own(v, 'list') })).filter((x) => x.b && Array.isArray(x.list)) };
      return cache;
    }
    function listAt(tab, rowId, colId) {
      const { lists } = rules(tab), ri = (S.data.rows.get(tab)?.rank.get(rowId) || 0) - 1, ci = (S.data.cols.get(tab)?.rank.get(colId) || 0) - 1;
      let out = null;
      for (const x of lists) if (inBox(x.b, ri, ci)) out = x.list;
      return out;
    }

    const ext = {
      view(data) {
        viewedState = S.state;
        return viewGrid(data, views, valueOf, cellText);
      },
      viewing,
      refuse: (ops) => protectedHit(S.data, S.state, S.me, ops),
      style(tab, rowId, colId) {
        const cf = rules(tab).cf(rowId, colId);
        if (cf) return cf;
        const list = cache.lists.length ? listAt(tab, rowId, colId) : null;
        return list && !listOk(list, cellText(tab, rowId, colId)) ? { background: INVALID_BG } : null;
      },
      paint() {
        if (viewing() && viewedState !== S.state) {
          viewedState = S.state;
          Promise.resolve().then(S.rebuild);
        }
        const t = pendingTab && S.grid.tabByName(pendingTab);
        if (t) {
          pendingTab = null;
          Promise.resolve().then(() => S.switchTab(t.id));
        }
        paintCharts();
        paintLocks();
        paintPivots();
        paintDropdown();
        badge.hidden = !viewing();
        banner.hidden = !(viewing() && S.me?.canEdit && !S.thumb);
      },
    };

    function makeChart(id) {
      const box = el('div', 'sx-chart', S.cells), head = el('div', 'sx-chead', box), title = el('span', 'sx-ctitle', head);
      const del = btn(head, '✕', loc('Xoá biểu đồ'), 'sx-x'), svg = document.createElementNS(NS, 'svg');
      box.setAttribute('role', 'figure');
      box.title = loc('Mã biểu đồ để nhúng: ') + id;
      box.append(svg);
      stop(box);
      del.addEventListener('click', () => removeObject('charts', id));
      const n = { box, title, del, svg, sig: '', drag: null };
      head.addEventListener('pointerdown', (e) => {
        if (!editable() || e.target === del) return;
        e.preventDefault();
        head.setPointerCapture(e.pointerId);
        n.drag = { x: e.clientX, y: e.clientY, left: box.offsetLeft, top: box.offsetTop };
      });
      head.addEventListener('pointermove', (e) => {
        if (!n.drag) return;
        box.style.left = px(Math.max(0, n.drag.left + e.clientX - n.drag.x));
        box.style.top = px(Math.max(0, n.drag.top + e.clientY - n.drag.y));
      });
      const drop = () => {
        if (!n.drag) return;
        n.drag = null;
        const tab = S.tab, ri = U.indexAt(S.rowOff, box.offsetTop), ci = U.indexAt(S.colOff, box.offsetLeft), c = own(S.state.charts, id);
        if (ri < 0 || ci < 0 || !c) return;
        const at = `{r:${S.grid.rows.get(tab).ids[ri]},c:${S.grid.cols.get(tab).ids[ci]}}`;
        if (at !== c.at) send([{ op: 'patch', coll: 'charts', id, fields: { at } }]);
        else S.render();
      };
      head.addEventListener('pointerup', drop);
      head.addEventListener('pointercancel', drop);
      return n;
    }
    function draw(n, c, d) {
      const w = own(c, 'w'), h = own(c, 'h') - CHART_HEAD, title = String(own(c, 'title') || '');
      n.title.textContent = title;
      n.box.setAttribute('aria-label', title || loc('Biểu đồ'));
      n.svg.setAttribute('width', w);
      n.svg.setAttribute('height', h);
      n.svg.setAttribute('viewBox', `0 0 ${w} ${h}`);
      n.svg.replaceChildren();
      const shapes = d ? chartShapes(own(c, 'type'), d, w, h) : [{ t: 'text', cls: 'sx-tick', a: { x: 12, y: 24 }, text: loc('Vùng dữ liệu không còn') }];
      for (const s of shapes) {
        const node = document.createElementNS(NS, s.t);
        for (const [k, v] of Object.entries(s.a)) node.setAttribute(k, v);
        if (s.cls) node.setAttribute('class', s.cls);
        if (s.text !== undefined) node.textContent = s.text;
        n.svg.append(node);
      }
    }
    const missing = S.chartOnly ? el('div', 'sx-missing', S.root, loc('Không tìm thấy biểu đồ')) : null;
    function chartOnlyTab() {
      const c = own(S.state.charts, S.chartOnly), ok = isObj(c) && own(c, 'gone') !== 1;
      missing.hidden = ok;
      if (ok && own(c, 'tab') !== S.tab) Promise.resolve().then(() => S.switchTab(own(c, 'tab')));
    }
    function paintCharts() {
      if (S.chartOnly) chartOnlyTab();
      const tab = S.tab, seen = new Set();
      for (const [id, c] of tab ? live(S.state, 'charts', tab) : []) {
        const at = anchorIds(own(c, 'at')), ri = (S.grid.rows.get(tab)?.rank.get(at?.row) || 0) - 1, ci = (S.grid.cols.get(tab)?.rank.get(at?.col) || 0) - 1;
        if (ri < 0 || ci < 0) continue;
        seen.add(id);
        let n = charts.get(id);
        if (!n) charts.set(id, n = makeChart(id));
        n.box.classList.toggle('sx-only', id === S.chartOnly);
        n.del.hidden = !editable();
        if (!n.drag) Object.assign(n.box.style, { left: px(S.colOff[ci]), top: px(S.rowOff[ri]), width: px(own(c, 'w')), height: px(own(c, 'h')) });
        if (n.st === S.state && n.c === c) continue;
        const b = boxOf(S.data, tab, own(c, 'range')), d = b && S.recalc ? chartData(S.data, S.recalc.values, tab, b) : null;
        const sig = JSON.stringify([c, d]);
        Object.assign(n, { st: S.state, c });
        if (n.sig !== sig) n.sig = sig, draw(n, c, d);
      }
      for (const [id, n] of charts) if (!seen.has(id)) n.box.remove(), charts.delete(id);
    }

    const locks = new Map(), pivots = new Map();
    const boxStyle = (tab, b) => ({ left: px(S.colOff[b.l]), top: px(S.rowOff[b.t]), width: px(S.colOff[b.r + 1] - S.colOff[b.l]), height: px(S.rowOff[b.b + 1] - S.rowOff[b.t]) });
    function paintLocks() {
      const tab = S.tab, seen = new Set();
      for (const [id, p] of tab ? live(S.state, 'protections', tab) : []) {
        const b = boxOf(S.data, tab, own(p, 'range'));
        if (!b || !S.colOff[b.r + 1] || !S.rowOff[b.b + 1]) continue;
        seen.add(id);
        let n = locks.get(id);
        if (!n) {
          n = el('div', 'sx-lock', S.cells);
          el('span', 'sx-lockicon', n, '🔒').setAttribute('aria-hidden', 'true');
          n.setAttribute('role', 'note');
          locks.set(id, n);
        }
        const allowed = S.me?.owner || (own(p, 'members') || []).includes(S.me?.id);
        n.classList.toggle('sx-mine', Boolean(allowed));
        n.title = allowed ? loc('Vùng được bảo vệ — bạn được phép sửa') : loc('Vùng được bảo vệ — bạn không sửa được');
        n.setAttribute('aria-label', n.title);
        Object.assign(n.style, boxStyle(tab, b));
      }
      for (const [id, n] of locks) if (!seen.has(id)) n.remove(), locks.delete(id);
    }
    function paintPivots() {
      const tab = S.tab, seen = new Set();
      for (const [id, p] of tab ? live(S.state, 'pivots', tab) : []) {
        const at = anchorIds(own(p, 'at')), ri = (S.grid.rows.get(tab)?.rank.get(at?.row) || 0) - 1, ci = (S.grid.cols.get(tab)?.rank.get(at?.col) || 0) - 1;
        if (ri < 0 || ci < 0) continue;
        seen.add(id);
        let n = pivots.get(id);
        if (!n) {
          const box = el('div', 'sx-pivot', S.cells), head = el('div', 'sx-chead', box), title = el('span', 'sx-ctitle', head);
          const del = btn(head, '✕', loc('Xoá bảng tổng hợp'), 'sx-x'), body = el('div', 'sx-pbody2', box);
          box.setAttribute('role', 'region');
          stop(box);
          del.addEventListener('click', () => removeObject('pivots', id));
          pivots.set(id, n = { box, title, del, body, sig: '' });
        }
        n.del.hidden = !editable();
        Object.assign(n.box.style, { left: px(S.colOff[ci]), top: px(S.rowOff[ri]) });
        const rows = S.recalc ? pivotRows(S.data, S.recalc.values, p) : null, name = String(own(p, 'title') || loc('Bảng tổng hợp'));
        const sig = JSON.stringify([name, rows]);
        if (n.sig === sig) continue;
        n.sig = sig;
        n.title.textContent = name;
        n.box.setAttribute('aria-label', name);
        n.body.replaceChildren();
        if (!rows) {
          el('p', 'sx-note', n.body, loc('Vùng dữ liệu không còn'));
          continue;
        }
        const table = el('table', 'sx-ptable', n.body);
        rows.forEach((row, i) => {
          const tr = el('tr', i === 0 ? 'sx-phead2' : '', table);
          for (const text of row) el(i === 0 ? 'th' : 'td', '', tr, text);
        });
      }
      for (const [id, n] of pivots) if (!seen.has(id)) n.box.remove(), pivots.delete(id);
    }

    const dd = btn(S.cells, '▾', loc('Chọn từ danh sách'), 'sx-dd');
    stop(dd);
    function paintDropdown() {
      const s = S.sel, rowId = s && S.grid.rowId(S.tab, s.r1 + 1), colId = s && S.grid.colId(S.tab, s.c1 + 1);
      const list = s && editable() && !S.editing && rowId && colId ? listAt(S.tab, rowId, colId) : null;
      dd.hidden = !list;
      if (list) Object.assign(dd.style, { left: px(S.colOff[s.c1 + 1] - 20), top: px(S.rowOff[s.r1] + 2) });
    }
    dd.addEventListener('click', () => {
      const s = S.sel, tab = S.tab, list = listAt(tab, S.grid.rowId(tab, s.r1 + 1), S.grid.colId(tab, s.c1 + 1)) || [], r = dd.getBoundingClientRect();
      S.openMenu(r.left, r.bottom, list.map((item) => [item, () => S.run(() => X.inputOps(S.ctx(), tab, s.r1, s.c1, /^[=']/.test(item) ? "'" + item : item))]));
    });

    function panel(title) {
      panelEl?.remove();
      const p = panelEl = el('div', 'sx-panel', S.root), head = el('div', 'sx-phead', p);
      p.setAttribute('role', 'dialog');
      p.setAttribute('aria-label', title);
      el('strong', '', head, title);
      const close = () => { p.remove(); if (panelEl === p) panelEl = null; S.focusGrid(); };
      btn(head, '✕', loc('Đóng'), 'sx-x').addEventListener('click', close);
      p.addEventListener('keydown', (e) => { if (e.key === 'Escape') close(); });
      return { p, close, body: el('div', 'sx-pbody', p) };
    }
    function field(parent, label, input) {
      const l = el('label', 'sx-field', parent);
      el('span', '', l, label);
      l.append(input);
      return input;
    }
    function input(value = '', max = 100) {
      const i = el('input', 'sx-in');
      Object.assign(i, { value, maxLength: max });
      return i;
    }
    function select(options, value) {
      const s = el('select', 'sx-in');
      for (const [v, t] of options) Object.assign(el('option', '', s, t), { value: v });
      s.value = value ?? options[0][0];
      return s;
    }
    const selLabel = () => S.sel?.label || 'A1';
    const tryRange = (text) => {
      try {
        return toIdRange(S.data, S.tab, text);
      } catch (e) {
        S.toast(e.message);
        return null;
      }
    };
    function existing(body, coll, describe) {
      const rows = live(S.state, coll, S.tab);
      if (!rows.length) return;
      const ul = el('ul', 'sx-list', body);
      for (const [id, d] of rows) {
        const li = el('li', '', ul);
        el('span', '', li, `${a1Of(S.data, S.tab, own(d, 'range'))}: ${describe(d)}`);
        btn(li, '✕', loc('Xoá'), 'sx-x').addEventListener('click', () => { removeObject(coll, id); li.remove(); });
      }
    }

    function chartPanel() {
      const { body, close } = panel(loc('Thêm biểu đồ'));
      const type = field(body, loc('Loại'), select(TYPES)), title = field(body, loc('Tiêu đề'), input()), rng = field(body, loc('Vùng dữ liệu'), input(selLabel(), 30));
      btn(body, loc('Thêm biểu đồ'), '', 'sx-ok').addEventListener('click', () => {
        const range = tryRange(rng.value), b = range && boxOf(S.data, S.tab, range);
        if (!b) return;
        const [, nc] = S.data.extent(S.tab), col = Math.min(b.r + 2, nc - 1);
        const data = { tab: S.tab, type: type.value, range, at: `{r:${S.data.rowId(S.tab, b.t + 1)},c:${S.data.colId(S.tab, col + 1)}}`, w: 480, h: 300 };
        if (title.value.trim()) data.title = title.value.trim();
        addObject('charts', data);
        close();
      });
      type.focus();
    }
    function listPanel() {
      const { body, close } = panel(loc('Danh sách thả xuống'));
      const items = field(body, loc('Lựa chọn, mỗi dòng một mục'), el('textarea', 'sx-in')), rng = field(body, loc('Áp dụng cho'), input(selLabel(), 30));
      items.rows = 4;
      btn(body, loc('Thêm danh sách'), '', 'sx-ok').addEventListener('click', () => {
        const list = [...new Set(items.value.split('\n').map((x) => x.trim()).filter(Boolean))].map((x) => [...x].slice(0, 100).join('')).slice(0, 100);
        const range = tryRange(rng.value);
        if (!list.length) return S.toast(loc('Cần ít nhất một lựa chọn'));
        if (range) addObject('validations', { tab: S.tab, range, list }), close();
      });
      existing(body, 'validations', (d) => own(d, 'list').join(', '));
      items.focus();
    }
    function cfPanel() {
      const { body, close } = panel(loc('Tô màu theo điều kiện'));
      const rule = field(body, loc('Khi ô'), select(RULES)), a = field(body, loc('Giá trị'), input()), b = field(body, loc('Đến'), input());
      const style = field(body, loc('Màu'), select(STYLES, 'green')), rng = field(body, loc('Áp dụng cho'), input(selLabel(), 30));
      const shape = () => {
        a.parentNode.hidden = rule.value === 'scale';
        b.parentNode.hidden = rule.value !== 'between';
      };
      rule.addEventListener('change', shape);
      shape();
      btn(body, loc('Thêm quy tắc'), '', 'sx-ok').addEventListener('click', () => {
        const r = rule.value, na = E.parseNumber(a.value), nb = E.parseNumber(b.value), data = { tab: S.tab, rule: r, style: style.value };
        if (['gt', 'lt', 'between'].includes(r) && (na === null || (r === 'between' && nb === null))) return S.toast(loc('Cần nhập số'));
        if ((r === 'eq' || r === 'text') && !a.value.trim()) return S.toast(loc('Cần nhập giá trị'));
        if (r !== 'scale') data.a = r === 'text' || (r === 'eq' && na === null) ? a.value.trim() : na;
        if (r === 'between') data.b = nb;
        const range = tryRange(rng.value);
        if (range) addObject('condfmts', { ...data, range }), close();
      });
      const names = Object.fromEntries(RULES), colours = Object.fromEntries(STYLES);
      existing(body, 'condfmts', (d) => `${names[d.rule]} ${d.a ?? ''}${d.b !== undefined ? ' – ' + d.b : ''} → ${colours[d.style]}`);
      rule.focus();
    }
    function namePanel() {
      const { body, close } = panel(loc('Đặt tên vùng'));
      const name = field(body, loc('Tên (dùng trong công thức)'), input('', 60)), rng = field(body, loc('Vùng'), input(selLabel(), 30));
      btn(body, loc('Thêm tên'), '', 'sx-ok').addEventListener('click', () => {
        const n = name.value.trim();
        if (!/^[\p{L}_][\p{L}\p{N}_.]*$/u.test(n) || /^[A-Za-z]{1,3}[0-9]{1,7}$/.test(n) || /^(true|false)$/i.test(n)) return S.toast(loc('Tên bắt đầu bằng chữ hoặc _, không có dấu cách và không giống địa chỉ ô'));
        const range = tryRange(rng.value);
        if (range) addObject('names', { tab: S.tab, range, name: n }), close();
      });
      existing(body, 'names', (d) => own(d, 'name'));
      el('p', 'sx-note', body, loc('Đổi tên hay xoá tên không sửa công thức: công thức dùng tên cũ sẽ báo #NAME?.'));
      name.focus();
    }
    function protectPanel() {
      if (!S.me?.owner) return S.toast(loc('Chỉ chủ trang mới đặt vùng bảo vệ'));
      const { body, close } = panel(loc('Bảo vệ vùng ô'));
      const rng = field(body, loc('Vùng'), input(selLabel(), 30));
      const others = people.filter((p) => p.id !== S.me.id), boxes = [];
      const fs = el('fieldset', 'sx-who', body);
      el('legend', '', fs, loc('Ai được sửa vùng này (ngoài chủ trang)'));
      if (!others.length) el('p', 'sx-note', fs, loc('Chưa có thành viên nào khác xem được trang.'));
      for (const p of others) {
        const l = el('label', 'sx-check', fs), box = el('input', '', l);
        Object.assign(box, { type: 'checkbox', value: String(p.id) });
        el('span', '', l, p.name);
        boxes.push(box);
      }
      btn(body, loc('Bảo vệ'), '', 'sx-ok').addEventListener('click', () => {
        const members = boxes.filter((b) => b.checked).map((b) => Number(b.value));
        const range = tryRange(rng.value);
        if (range) addObject('protections', { tab: S.tab, range, members }), close();
      });
      existing(body, 'protections', (d) => protectWho(people, own(d, 'members') || []));
      rng.focus();
    }
    function pivotPanel() {
      const { body, close } = panel(loc('Bảng tổng hợp'));
      const rng = field(body, loc('Vùng dữ liệu (dòng đầu là tiêu đề)'), input(selLabel(), 30));
      const rowsIn = field(body, loc('Nhóm theo dòng (cột, ví dụ A)'), input('A', 20)), colsIn = field(body, loc('Nhóm theo cột (tuỳ chọn)'), input('', 20));
      const valIn = field(body, loc('Cột giá trị'), input('B', 4)), fn = field(body, loc('Phép tính'), select([['sum', loc('Tổng')], ['count', loc('Đếm')], ['avg', loc('Trung bình')], ['min', loc('Nhỏ nhất')], ['max', loc('Lớn nhất')]]));
      const title = field(body, loc('Tiêu đề'), input());
      btn(body, loc('Thêm bảng tổng hợp'), '', 'sx-ok').addEventListener('click', () => {
        const range = tryRange(rng.value), b = range && boxOf(S.data, S.tab, range);
        if (!b) return;
        const colOf = (letter) => {
          const t = letter.trim().toUpperCase();
          if (!/^[A-Z]{1,3}$/.test(t)) return null;
          const c = [...t].reduce((n, ch) => n * 26 + ch.charCodeAt(0) - 64, 0) - 1;
          return c >= b.l && c <= b.r ? S.data.colId(S.tab, c + 1) : null;
        };
        const list = (text) => text.split(',').map((x) => x.trim()).filter(Boolean).map(colOf);
        const rows = list(rowsIn.value), cols = list(colsIn.value), val = colOf(valIn.value);
        if ([...rows, ...cols, val].some((x) => !x)) return S.toast(loc('Các cột phải nằm trong vùng dữ liệu'));
        if (rows.length > 4 || cols.length > 4) return S.toast(loc('Tối đa 4 cột mỗi nhóm'));
        const [, nc] = S.data.extent(S.tab), col = Math.min(b.r + 2, nc - 1);
        const data = { tab: S.tab, range, at: `{r:${S.data.rowId(S.tab, b.t + 1)},c:${S.data.colId(S.tab, col + 1)}}`, rows, cols, vals: [{ c: val, fn: fn.value }] };
        if (title.value.trim()) data.title = title.value.trim();
        addObject('pivots', data);
        close();
      });
      rng.focus();
    }
    function viewPanel() {
      const { body, close } = panel(loc('Lọc và sắp xếp riêng'));
      el('p', 'sx-note', body, loc('Chỉ mình bạn thấy, dữ liệu không đổi. Bảng chỉ xem cho đến khi tắt.'));
      const tab = S.tab, cur = views.get(tab) || { header: true, sort: null, filters: {} };
      const colIds = S.data.cols.get(tab)?.ids || [], ci = Math.max(0, S.sel?.c1 ?? 0);
      const col = field(body, loc('Cột'), select(colIds.map((id, i) => [id, E.colName(i + 1)]), colIds[ci]));
      const q = field(body, loc('Lọc: chứa'), input()), dir = field(body, loc('Sắp xếp'), select([['', loc('Không')], ['asc', loc('Tăng dần')], ['desc', loc('Giảm dần')]]));
      const head = el('input');
      head.type = 'checkbox';
      head.checked = cur.header;
      field(body, loc('Dòng 1 là tiêu đề'), head);
      const load = () => {
        q.value = cur.filters[col.value] || '';
        dir.value = cur.sort?.col === col.value ? (cur.sort.desc ? 'desc' : 'asc') : '';
      };
      col.addEventListener('change', load);
      load();
      btn(body, loc('Áp dụng'), '', 'sx-ok').addEventListener('click', () => {
        const spec = { header: head.checked, filters: { ...cur.filters, [col.value]: q.value.trim() }, sort: cur.sort };
        if (dir.value) spec.sort = { col: col.value, desc: dir.value === 'desc' };
        else if (cur.sort?.col === col.value) spec.sort = null;
        views.set(tab, spec);
        S.rebuild();
        close();
      });
      btn(body, loc('Tắt chế độ xem'), '', 'sx-ok sx-off').addEventListener('click', () => { views.delete(tab); S.rebuild(); close(); });
      col.focus();
    }

    function lastUsed(tab) {
      const ids = S.data.rows.get(tab)?.ids || [];
      for (let i = ids.length - 1; i >= 0; i--) {
        if (Object.entries(own(S.state.rows, ids[i]) || {}).some(([k, c]) => !ROW_FIELDS.has(k) && own(c, 'in') !== undefined)) return i;
      }
      return -1;
    }
    function sortData(x, y) {
      const tab = S.tab, b = S.box(), colId = S.data.colId(tab, (S.sel?.c1 ?? 0) + 1), name = E.colName((S.sel?.c1 ?? 0) + 1);
      const [i0, i1] = b.b > b.t ? [b.t, b.b] : [1, lastUsed(tab)];
      const go = (desc) => {
        if (i1 <= i0) return S.toast(loc('Không có dòng nào để sắp xếp'));
        const ops = sortOps(S.ctx(), S.recalc.values, tab, i0, i1, colId, desc);
        send(ops)?.then((ok) => ok && S.toast(loc(`Đã sắp xếp dòng {0}–{1} — Ctrl+Z để hoàn tác`, i0 + 1, i1 + 1)));
      };
      S.openMenu(x, y, [[loc(`Sắp xếp A → Z theo cột {0}`, name), () => go(false)], [loc(`Sắp xếp Z → A theo cột {0}`, name), () => go(true)]]);
    }

    async function importFile(file) {
      if (file.size > 5 << 20) return S.toast(loc('Tệp quá lớn (tối đa 5 MB)'));
      const name = file.name.replace(/\.[^.]+$/, '');
      if (/\.xlsx$/i.test(file.name)) {
        if (!S.token) return S.toast(loc('Chưa kết nối máy chủ — thử lại sau'));
        S.toast(loc('Đang nhập tệp…'), 20000);
        try {
          const r = await fetch(`/t/${S.token}/_live/import`, { method: 'POST', body: await file.arrayBuffer() }), j = await r.json();
          if (!r.ok) return S.toast(j.error || loc('Không nhập được tệp'));
          pendingTab = j.tab;
          const left = (window.Live.importNotes?.(j) ?? '');
          S.toast(loc(`Đã nhập "{0}"`, j.tab) + left, left ? 15000 : undefined);
        } catch (_) {
          S.toast(loc('Mất kết nối — chưa nhập được tệp'));
        }
        return;
      }
      const text = await file.text(), sep = csvSep(text), rows = parseCSV(text, sep);
      if (!rows.length) return S.toast(loc('Tệp trống'));
      const tabName = freeName(S.data, name);
      const ok = S.run(() => csvImportOps(S.ctx(), name, rows, sep === ';'));
      const t = S.grid.tabByName(tabName);
      if (ok && t) S.switchTab(t.id);
    }

    const grp = el('div', 'sh-grp', S.tools), picker = el('input', '', grp);
    Object.assign(picker, { type: 'file', accept: '.csv,.tsv,.txt,.xlsx', hidden: true });
    picker.setAttribute('aria-label', loc('Chọn tệp CSV hoặc XLSX'));
    picker.addEventListener('change', () => {
      const f = picker.files?.[0];
      picker.value = '';
      if (f) importFile(f);
    });
    const insert = S.more(grp, loc('Chèn')), data = S.more(grp, loc('Dữ liệu'));
    for (const [box, name, label, fn] of [
      [insert, loc('Biểu đồ'), loc('Thêm biểu đồ từ vùng chọn'), chartPanel],
      [insert, loc('Danh sách'), loc('Danh sách thả xuống'), listPanel],
      [insert, loc('Tổng hợp'), loc('Thêm bảng tổng hợp (pivot)'), pivotPanel],
      [insert, loc('Nhập tệp'), loc('Nhập CSV hoặc XLSX thành trang tính mới'), () => picker.click()],
      [insert, loc('Công thức AI'), loc('Tạo công thức bằng AI từ mô tả'), formulaPanel],
      [data, loc('Sắp xếp dữ liệu'), loc('Sắp xếp dữ liệu cho mọi người'), (e) => sortData(e.clientX, e.clientY)],
      [data, loc('Tô màu'), loc('Tô màu theo điều kiện'), cfPanel],
      [data, loc('Đặt tên'), loc('Đặt tên cho vùng ô để dùng trong công thức'), namePanel],
      [data, loc('Bảo vệ'), loc('Bảo vệ vùng ô (chủ trang)'), protectPanel],
    ]) btn(box, name, label, 'sh-mi').addEventListener('click', fn);
    function formulaPanel() {
      const B = window.AIBridge;
      if (!B?.on) return S.toast(B?.NO_KEY || loc('Bạn chưa thêm khoá AI. Vào Cài đặt › Trợ lý AI để thêm khoá của bạn.'), 6000);
      if (!editable()) return S.toast(loc('Bạn chỉ xem được trang tính này'));
      const tab = S.tab, ri = Math.max(0, S.sel?.r1 ?? 0), ci = Math.max(0, S.sel?.c1 ?? 0);
      const { body, close } = panel(loc('Công thức AI'));
      el('p', 'sx-note', body, loc(`Ô {0}{1} sẽ nhận công thức. Nội dung mô tả và tiêu đề cột được gửi tới nhà cung cấp AI của bạn.`, E.colName(ci + 1), ri + 1));
      const desc = field(body, loc('Mô tả công thức cần tính'), el('textarea', 'sx-in'));
      desc.rows = 3;
      desc.maxLength = 1000;
      const out = el('p', 'sx-note', body);
      out.setAttribute('aria-live', 'polite');
      const go = btn(body, loc('Tạo công thức'), '', 'sx-ok');
      go.addEventListener('click', async () => {
        if (!desc.value.trim()) return S.toast(loc('Hãy mô tả công thức cần tính'));
        const colIds = S.data.cols.get(tab)?.ids || [], rowId = S.data.rows.get(tab)?.ids[0];
        const prompt = aiFormulaPrompt(S.data, tab, ri, ci, (j) => (rowId ? cellText(tab, rowId, colIds[j]) : ''), desc.value.trim());
        go.disabled = true;
        out.textContent = loc('Đang hỏi AI…');
        try {
          const reply = await B.ask('formula', prompt);
          const r = aiFormulaOps(S.ctx(), tab, ri, ci, reply);
          if (await S.act(r.ops)) close(), S.toast(loc('Đã chèn ') + r.formula);
          else out.textContent = r.formula;
        } catch (err) {
          out.textContent = String(err?.message || err);
        } finally {
          go.disabled = false;
        }
      });
      desc.focus();
    }
    btn(S.side, loc('Lọc'), loc('Lọc và sắp xếp riêng cho bạn'), 'sh-tb sx-viewbtn').addEventListener('click', viewPanel);
    const badge = btn(S.side, loc('Đang lọc'), loc('Chế độ xem riêng đang bật — bấm để đổi hoặc tắt'), 'sx-badge');
    badge.addEventListener('click', viewPanel);
    const banner = el('div', 'sx-banner', S.root);
    banner.setAttribute('role', 'status');
    banner.hidden = true;
    el('span', '', banner).textContent = loc('Bạn đang xem theo bộ lọc riêng nên trang tính đang chỉ đọc.');
    btn(banner, loc('Tắt chế độ xem'), loc('Tắt chế độ xem để sửa tiếp'), 'sx-ok').addEventListener('click', () => { views.delete(S.tab); S.rebuild(); });

    S.extras = ext;
    S.use(ext);
  }

  function aiFormulaOps(ctx, tab, ri, ci, reply) {
    const lines = String(reply).replace(/```[A-Za-z]*/g, '\n').split('\n').map((l) => l.trim().replace(/^`+|`+$/g, '').trim());
    const formula = lines.find((l) => l.startsWith('=') && l.length > 1);
    if (!formula) throw new Error(loc('AI không trả về công thức, hãy mô tả lại rõ hơn.'));
    let ops;
    try {
      ops = X.inputOps(ctx, tab, ri, ci, formula);
    } catch (e) {
      throw new Error(loc('Công thức AI không hợp lệ: ') + e.message);
    }
    const bad = X.check(ctx.state, ops);
    if (bad) throw new Error(bad);
    const row = ctx.grid.rows.get(tab)?.ids[ri], col = ctx.grid.cols.get(tab)?.ids[ci];
    const v = new E.Recalc(L.applyOps(ctx.state, ops).state).values.get(E.cellKey(tab, row, col));
    if (v?.k === 'err' && v.v === '#NAME?') throw new Error(loc('Công thức AI dùng hàm chưa hỗ trợ: ') + formula);
    return { ops, formula };
  }
  function aiFormulaPrompt(g, tab, ri, ci, header, description) {
    const heads = (g.cols.get(tab)?.ids || []).slice(0, 26).map((_, j) => [E.colName(j + 1), String(header(j) ?? '').slice(0, 60)])
      .filter(([, t]) => t).map(([c, t]) => `${c}: ${t}`);
    return loc(`Ô cần điền: {0}{1}\nDòng tiêu đề (dòng 1): {2}\nYêu cầu: {3}`, E.colName(ci + 1), ri + 1, heads.join('; ') || loc('không có'), description);
  }

  const pure = { protectedHit, lockedBoxes, inBox, protectWho, pivotRows, aiFormulaOps, aiFormulaPrompt, PALETTE, toIdRange, boxOf, anchorIds, chartData, chartShapes, cfMatch, cfStyles, listFor, listOk, viewIds, viewActive, viewGrid, sortOps, parseCSV, csvImportOps, compare };
  window.SheetExtras = { ...pure, attach: attachUI };
  if (window.SheetUI?.sheet) attachUI(window.SheetUI.sheet);
})();
