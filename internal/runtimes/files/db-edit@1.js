(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);
  const list = (v) => (Array.isArray(v) ? v : []);
  const str = (v) => (typeof v === 'string' ? v : '');
  const byKey = (a, b) => (a.at < b.at ? -1 : a.at > b.at ? 1 : a.id < b.id ? -1 : a.id > b.id ? 1 : 0);
  const DATE = /^\d{4}-\d{2}-\d{2}$/;
  const PAGE = /[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/;
  const NO_ACCESS = loc('Không có quyền');
  const TYPES = [['text', loc('Chữ')], ['number', loc('Số')], ['select', loc('Chọn một')], ['multi', loc('Chọn nhiều')], ['date', loc('Ngày')], ['person', loc('Người')],
    ['checkbox', loc('Hộp kiểm')], ['url', loc('Liên kết')], ['relation', loc('Quan hệ')], ['rollup', loc('Tổng hợp')]];
  const FNS = [['count', loc('Đếm')], ['sum', loc('Tổng')], ['avg', loc('Trung bình')], ['min', loc('Nhỏ nhất')], ['max', loc('Lớn nhất')]];
  const OPS = [['contains', loc('chứa')], ['eq', loc('là')], ['neq', loc('không là')], ['gt', loc('lớn hơn')], ['lt', loc('nhỏ hơn')], ['empty', loc('trống')], ['notempty', loc('không trống')],
    ['checked', loc('đã đánh dấu')], ['unchecked', loc('chưa đánh dấu')]];
  const COLORS = ['gray', 'yellow', 'peach', 'pink', 'green', 'blue', 'purple'];
  const VIEW_TYPES = [['table', loc('Bảng')], ['board', 'Kanban'], ['calendar', loc('Lịch')], ['gallery', loc('Thư viện')], ['timeline', loc('Dòng thời gian')]];
  const TITLE = { id: 'title', name: loc('Tên'), type: 'title' };

  const recs = (st, coll) => (isObj(st?.[coll]) ? Object.entries(st[coll]).filter(([, d]) => isObj(d)).map(([id, d]) => ({ ...d, id, at: String(d.at ?? '') })) : []);

  function model(st) {
    const rows = recs(st, 'rows').sort(byKey);
    const alive = new Set(rows.map((r) => r.id));
    const body = new Map();
    for (const b of recs(st, 'body').sort(byKey)) if (alive.has(b.row)) body.set(b.row, [...(body.get(b.row) || []), b]);
    return { props: recs(st, 'props').sort(byKey), rows, views: recs(st, 'views').sort(byKey), body, alive };
  }

  function refModel(records) {
    const st = {};
    for (const r of list(records)) {
      if (!isObj(r) || typeof r.coll !== 'string' || typeof r.id !== 'string' || !isObj(r.data)) continue;
      (st[r.coll] ||= {})[r.id] = r.data;
    }
    const m = model(st);
    return { props: m.props, rows: new Map(m.rows.map((r) => [r.id, r])) };
  }

  const option = (p, id) => list(p?.options).find((o) => isObj(o) && o.id === id) || null;
  const ids = (v) => (Array.isArray(v) ? v.filter((x) => typeof x === 'string') : typeof v === 'string' && v ? [v] : []);
  const num = (v) => (typeof v === 'number' && Number.isFinite(v) ? v : null);
  const lower = (v) => String(v).toLocaleLowerCase('vi');
  const numberText = (n) => String(n).replace('.', ',');
  const fmtNum = (n) => numberText(Number.isInteger(n) ? n : Math.round(n * 1e6) / 1e6);
  const GROUPED = /^[+-]?[1-9]\d{0,2}(\.\d{3})+(,\d+)?$/;
  function parseNumber(text) {
    const t = String(text).replace(/\s/g, '');
    return t ? Number((GROUPED.test(t) ? t.replaceAll('.', '') : t).replace(',', '.')) : NaN;
  }

  function related(p, row, ctx) {
    const ref = ctx?.refs?.get(p.target);
    if (ref === null) return null;
    if (!ref) return [];
    return ids(row[p.id]).map((id) => ref.rows.get(id)).filter(Boolean);
  }

  function rollup(fn, vals, n) {
    if (fn === 'count') return n;
    if (fn === 'sum') return vals.reduce((a, b) => a + b, 0);
    if (!vals.length) return null;
    if (fn === 'avg') return vals.reduce((a, b) => a + b, 0) / vals.length;
    if (fn === 'min') return Math.min(...vals);
    if (fn === 'max') return Math.max(...vals);
    return null;
  }

  function cell(p, row, ctx) {
    if (p.type === 'title') return { text: str(row.title) };
    const v = row[p.id];
    switch (p.type) {
      case 'number': return num(v) === null ? { text: '' } : { text: fmtNum(v), num: v };
      case 'checkbox': return { text: v === 1 ? '✓' : '', on: v === 1 };
      case 'select': case 'multi': {
        const opts = ids(v).map((id) => option(p, id)).filter(Boolean);
        return { text: opts.map((o) => o.name).join(', '), opts };
      }
      case 'person': {
        const people = list(v).filter(Number.isInteger).map((id) => ctx?.people?.find((x) => x.id === id) || { id, name: loc('Thành viên') });
        return { text: people.map((x) => x.name).join(', '), people };
      }
      case 'relation': {
        const rows = related(p, row, ctx);
        if (rows === null) return { text: NO_ACCESS, denied: true };
        return { text: rows.map((r) => str(r.title) || loc('Không tên')).join(', '), rows };
      }
      case 'rollup': {
        const rel = ctx?.props?.find((x) => x.id === p.rollup?.rel && x.type === 'relation');
        if (!rel) return { text: '' };
        if (ctx.refs?.get(rel.target) === undefined) return { text: '', loading: true };
        const rows = related(rel, row, ctx);
        if (rows === null) return { text: NO_ACCESS, denied: true };
        const n = rollup(p.rollup.fn, rows.map((r) => num(r[p.rollup.prop])).filter((x) => x !== null), rows.length);
        return n === null ? { text: '' } : { text: fmtNum(n), num: n };
      }
    }
    return { text: str(v) };
  }

  function sortKey(p, row, ctx) {
    const c = cell(p, row, ctx);
    if (c.num !== undefined) return c.num;
    if (p.type === 'checkbox') return c.on ? 1 : 0;
    if (p.type === 'select') return c.opts.length ? list(p.options).indexOf(c.opts[0]) : Infinity;
    return c.text.toLocaleLowerCase('vi');
  }

  function matches(row, f, props, ctx) {
    const p = f.prop === 'title' ? TITLE : props.find((x) => x.id === f.prop);
    if (!p) return true;
    const c = cell(p, row, ctx), raw = p.type === 'title' ? row.title : row[p.id];
    if (p.type === 'rollup' && (c.denied || c.loading)) return false;
    const empty = p.type === 'rollup' ? c.num === undefined : raw === undefined || raw === '' || (Array.isArray(raw) && !raw.length);
    const val = f.val ?? '';
    const has = () => {
      const named = (xs, key) => list(xs).some((x) => lower(x[key]) === lower(val));
      if (p.type === 'select' || p.type === 'multi') return ids(raw).includes(String(val));
      if (p.type === 'relation') return ids(raw).includes(String(val)) || named(c.rows, 'title');
      if (p.type === 'person') return list(raw).includes(Number(val)) || named(c.people, 'name');
      if (c.num !== undefined && val !== '' && Number.isFinite(Number(val))) return c.num === Number(val);
      return lower(c.text) === lower(val);
    };
    const contains = () => {
      if ((p.type === 'select' || p.type === 'multi') && option(p, val)) return has();
      if (p.type === 'person' && val !== '' && Number.isInteger(Number(val))) return has();
      if (p.type === 'relation' && has()) return true;
      return lower(c.text).includes(lower(typeof val === 'number' ? numberText(val) : val));
    };
    const cmp = () => (c.num !== undefined ? c.num - Number(val) : c.text < String(val) ? -1 : c.text > String(val) ? 1 : 0);
    switch (f.op) {
      case 'empty': return p.type === 'checkbox' ? !c.on : empty;
      case 'notempty': return p.type === 'checkbox' ? Boolean(c.on) : !empty;
      case 'checked': return raw === 1;
      case 'unchecked': return raw !== 1;
      case 'eq': return has();
      case 'neq': return !has();
      case 'contains': return contains();
      case 'gt': return !empty && val !== '' && cmp() > 0;
      case 'lt': return !empty && val !== '' && cmp() < 0;
    }
    return true;
  }

  function query(rows, view, props, ctx) {
    const fs = list(view?.filters).filter(isObj), ss = list(view?.sorts).filter(isObj);
    const out = rows.filter((r) => fs.every((f) => matches(r, f, props, ctx)));
    const keyed = ss.map((s) => ({ p: s.prop === 'title' ? TITLE : props.find((x) => x.id === s.prop), dir: s.dir === 'desc' ? -1 : 1 })).filter((s) => s.p);
    if (!keyed.length) return out;
    const cmpv = (a, b) => (typeof a === 'number' && typeof b === 'number' ? a - b : String(a).localeCompare(String(b), 'vi'));
    return out.map((r, i) => ({ r, i, k: keyed.map((s) => sortKey(s.p, r, ctx)) }))
      .sort((a, b) => {
        for (let j = 0; j < keyed.length; j++) {
          const c = cmpv(a.k[j], b.k[j]);
          if (c) return c * keyed[j].dir;
        }
        return a.i - b.i;
      }).map((x) => x.r);
  }

  function visible(view, props) {
    const want = list(view?.props).filter((x) => typeof x === 'string');
    if (!want.length) return [TITLE, ...props];
    const out = want.map((id) => (id === 'title' ? TITLE : props.find((p) => p.id === id))).filter(Boolean);
    return out.some((p) => p.id === 'title') ? out : [TITLE, ...out];
  }

  function search(rows, text, view, props, ctx) {
    const q = lower(text).trim();
    if (!q) return rows;
    const cols = visible(view, props);
    const shown = (p, c) => (c.denied || p.type === 'checkbox' ? '' : p.type === 'date' ? c.text.split('-').reverse().join('/') : c.text);
    return rows.filter((r) => cols.some((p) => lower(shown(p, cell(p, r, ctx))).includes(q)));
  }

  function groups(rows, p) {
    const out = list(p?.options).filter(isObj).map((o) => ({ id: o.id, name: o.name, color: o.color, rows: [] }));
    const none = { id: '', name: loc('Chưa có ') + (p?.name || loc('nhóm')).toLocaleLowerCase('vi'), color: 'gray', rows: [] };
    for (const r of rows) (out.find((g) => g.id === r[p?.id]) || none).rows.push(r);
    return [none, ...out].filter((g, i) => i > 0 || g.rows.length);
  }

  function slotKey(rows, index, keys) {
    const a = index > 0 ? rows[index - 1].at : '', b = index < rows.length ? rows[index].at : '';
    try {
      if (a && b && a >= b) throw new Error('tied');
      return keys.keyBetween(a, b);
    } catch (_) {
      return null;
    }
  }

  function moveOps(all, groupRows, id, prop, group, slot, keys) {
    const row = all.find((r) => r.id === id);
    if (!row) return [];
    const fields = {};
    if (prop && (row[prop.id] ?? '') !== group) fields[prop.id] = group || null;
    const rest = groupRows.filter((r) => r.id !== id), from = groupRows.findIndex((r) => r.id === id);
    const index = slot == null ? from : Math.max(0, Math.min(rest.length, from >= 0 && from < slot ? slot - 1 : slot));
    if (slot != null && (from !== index || from < 0)) {
      const at = slotKey(rest, index, keys);
      if (!at) return rekeyOps(all, row, rest, index, fields, keys);
      fields.at = at;
    }
    return Object.keys(fields).length ? [{ op: 'patch', coll: 'rows', id, fields }] : [];
  }

  function rekeyOps(all, row, rest, index, fields, keys) {
    const seq = all.filter((r) => r.id !== row.id), at = (x) => seq.findIndex((r) => r.id === x.id);
    const pos = rest[index] ? at(rest[index]) : rest.length ? at(rest[rest.length - 1]) + 1 : seq.length;
    seq.splice(pos, 0, row);
    const ks = keys.rekey(seq.length);
    return seq.map((r, j) => (r.id === row.id ? { op: 'patch', coll: 'rows', id: r.id, fields: { ...fields, at: ks[j] } }
      : r.at === ks[j] ? null : { op: 'patch', coll: 'rows', id: r.id, fields: { at: ks[j] } })).filter(Boolean);
  }

  function newRowOps(rows, id, data, keys) {
    const last = rows.reduce((m, r) => (r.at > m ? r.at : m), '');
    return [{ op: 'set', coll: 'rows', id, data: { ...data, at: keys.keyBetween(last, '') } }];
  }

  function newPropOps(props, id, name, type, extra, keys) {
    const last = props.length ? props[props.length - 1].at : '';
    return [{ op: 'set', coll: 'props', id, data: { ...extra, name, type, at: keys.keyBetween(last, '') } }];
  }

  function parseInput(p, text) {
    const t = String(text ?? '').trim();
    switch (p.type) {
      case 'title': return { ok: true, v: String(text ?? '').slice(0, 500) };
      case 'text': return { ok: true, v: t ? String(text).slice(0, 2000) : null };
      case 'url': return t && !/^https?:\/\//i.test(t) ? { ok: false, error: loc('Liên kết phải bắt đầu bằng http:// hoặc https://') } : { ok: true, v: t || null };
      case 'number': {
        if (!t) return { ok: true, v: null };
        const n = parseNumber(t);
        return Number.isFinite(n) ? { ok: true, v: n } : { ok: false, error: loc('Cần một số') };
      }
      case 'date': {
        if (!t) return { ok: true, v: null };
        const m = /^(\d{1,2})\/(\d{1,2})\/(\d{4})$/.exec(t);
        const iso = m ? `${m[3]}-${m[2].padStart(2, '0')}-${m[1].padStart(2, '0')}` : t;
        return DATE.test(iso) && !Number.isNaN(Date.parse(iso)) ? { ok: true, v: iso } : { ok: false, error: loc('Ngày có dạng YYYY-MM-DD hoặc dd/mm/yyyy') };
      }
    }
    return { ok: false, error: loc('Thuộc tính này không sửa bằng chữ') };
  }

  function editOp(row, p, text) {
    const r = parseInput(p, text);
    if (!r.ok) return r;
    const key = p.type === 'title' ? 'title' : p.id;
    if ((row[key] ?? null) === r.v || (key === 'title' && (row.title ?? '') === r.v)) return { ok: true, ops: [] };
    return { ok: true, ops: [{ op: 'patch', coll: 'rows', id: row.id, fields: { [key]: r.v } }] };
  }

  function toggleOp(row, p, id) {
    if (p.type === 'checkbox') return { op: 'patch', coll: 'rows', id: row.id, fields: { [p.id]: row[p.id] === 1 ? null : 1 } };
    if (p.type === 'select') return { op: 'patch', coll: 'rows', id: row.id, fields: { [p.id]: row[p.id] === id ? null : id } };
    const cur = p.type === 'person' ? list(row[p.id]).filter(Number.isInteger) : ids(row[p.id]);
    const next = cur.includes(id) ? cur.filter((x) => x !== id) : [...cur, id];
    return { op: 'patch', coll: 'rows', id: row.id, fields: { [p.id]: next.length ? next : null } };
  }

  function addOptionOps(p, name, id) {
    const opts = list(p.options).filter(isObj);
    const n = String(name).trim().slice(0, 100);
    const have = opts.find((o) => o.name.toLocaleLowerCase('vi') === n.toLocaleLowerCase('vi'));
    if (!n) return { ops: [], id: null };
    if (have) return { ops: [], id: have.id };
    const color = COLORS[(opts.length + 1) % COLORS.length];
    return { ops: [{ op: 'patch', coll: 'props', id: p.id, fields: { options: [...opts, { id, name: n, color }] } }], id };
  }

  function monthGrid(y, m, rows, p) {
    const first = new Date(Date.UTC(y, m - 1, 1)), lead = (first.getUTCDay() + 6) % 7;
    const start = Date.UTC(y, m - 1, 1 - lead), weeks = [];
    const byDate = new Map();
    for (const r of rows) {
      const d = str(r[p?.id]);
      if (DATE.test(d)) byDate.set(d, [...(byDate.get(d) || []), r]);
    }
    for (let w = 0; w < 6; w++) {
      const week = [];
      for (let i = 0; i < 7; i++) {
        const t = new Date(start + (w * 7 + i) * 864e5), date = t.toISOString().slice(0, 10);
        week.push({ date, day: t.getUTCDate(), inMonth: t.getUTCMonth() === m - 1, rows: byDate.get(date) || [] });
      }
      if (w >= 4 && !week.some((d) => d.inMonth)) break;
      weeks.push(week);
    }
    return weeks;
  }

  function bodyOps(ops, row) {
    return ops.map((o) => {
      const out = { ...o, coll: 'body' };
      if (o.op === 'set') out.data = { ...o.data, row };
      return out;
    });
  }

  const pageId = (s) => (PAGE.exec(String(s || '')) || [null])[0];
  function timelineProps(v, props, self) {
    const dates = props.filter((p) => p.type === 'date'), deps = props.filter((p) => p.type === 'relation' && (p.target === self || (!self && p.id === v.deps)));
    const start = (dates.find((p) => p.id === v.date) || dates[0])?.id || '';
    const end = dates.find((p) => p.id === v.end && p.id !== start)?.id || '';
    return { start, end, deps: (deps.find((p) => p.id === v.deps) || deps[0])?.id || '' };
  }
  function timelineItems(rows, v, props, self) {
    const t = timelineProps(v, props, self), day = (r, k) => (k && DATE.test(str(r[k])) ? r[k] : '');
    return rows.map((r) => ({
      id: r.id, title: str(r.title) || loc('Không tên'), start: day(r, t.start) || day(r, t.end), end: (t.end ? day(r, t.end) : '') || day(r, t.start),
      milestone: false, deps: t.deps ? ids(r[t.deps]) : [],
    }));
  }
  function timelineOps(row, v, props, self, start, end) {
    const t = timelineProps(v, props, self);
    if (!t.start) return [];
    const fields = { [t.start]: start };
    if (t.end) fields[t.end] = end;
    return [{ op: 'patch', coll: 'rows', id: row.id, fields }];
  }
  const targets = (props) => [...new Set(props.filter((p) => p.type === 'relation' && pageId(p.target)).map((p) => p.target))];

  window.DbEdit = {
    TYPES, FNS, OPS, COLORS, VIEW_TYPES, TITLE, NO_ACCESS, timelineProps, timelineItems, timelineOps,
    model, refModel, option, cell, matches, query, search, numberText, parseNumber, visible, groups, moveOps, newRowOps, newPropOps, parseInput, editOp, toggleOp, addOptionOps,
    monthGrid, bodyOps, pageId, targets, rollup,
  };
})();
