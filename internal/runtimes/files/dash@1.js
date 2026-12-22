// Artifold Data runtime: the claude.ai dashboard API (`dash`), so migrated pages run unchanged.
// Sources come from window.DASH_SOURCES: {rows: [...]}, {csv: 'file.csv'}, {notion: true} for Artifold _data, {empty: true} for per-viewer stores.
(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const SRC = window.DASH_SOURCES || {};
  const state = {}, loaders = {}, calcs = {}, draws = {}, listeners = [];
  const ctxs = new WeakMap();
  const loading = {status: 'loading', data: [], columns: [], refreshing: false, truncated: false, meta: {}};
  const base = location.pathname.split('/').slice(0, 3).join('/');

  const set = (id, s) => {
    const data = Array.isArray(s.data) ? s.data : [];
    state[id] = Object.assign({refreshing: false, truncated: false, meta: {}}, s, {data, columns: s.columns || (data[0] ? Object.keys(data[0]) : [])});
  };

  function runCalcs() {
    for (const [id, c] of Object.entries(calcs)) {
      const ins = (c.inputs || []).map((i) => dash.data(i));
      const bad = ins.find((d) => d.status === 'error');
      if (bad) { set(id, {status: 'error', message: bad.message}); continue; }
      if (ins.some((d) => d.status !== 'ok')) { set(id, {status: 'loading'}); continue; }
      try { set(id, {status: 'ok', data: c.fn(...ins.map((d) => d.data)) || []}); }
      catch (e) { set(id, {status: 'error', message: String(e && e.message || e)}); }
    }
  }

  function drawOne(name, el) {
    const d = draws[name];
    if (!d) return;
    try {
      if (typeof d === 'function') { d(el); return; }
      if (!ctxs.has(el)) ctxs.set(el, d.mount ? d.mount(el) : undefined);
      if (d.update) d.update(el, ctxs.get(el));
    } catch (e) { console.error('draw ' + name, e); }
  }
  const drawAll = (name) => document.querySelectorAll('[data-draw="' + name + '"]').forEach((el) => drawOne(name, el));
  function refreshAll() {
    runCalcs();
    Object.keys(draws).forEach(drawAll);
    listeners.forEach((f) => { try { f(); } catch (e) { console.error(e); } });
  }

  // Notion rows from Artifold, reshaped like the Notion MCP answer the original loaders parse.
  const UUID = /^[0-9a-f]{8}-?[0-9a-f]{4}-?[0-9a-f]{4}-?[0-9a-f]{4}-?[0-9a-f]{12}$/i;
  const DATE = /^\d{4}-\d{2}-\d{2}/;
  function toMcp(row) {
    const o = {url: row.url, id: row.id};
    for (const [k, v] of Object.entries(row.props || {})) {
      if (v == null) continue;
      if (Array.isArray(v)) o[k] = v.map((x) => typeof x === 'string' && UUID.test(x) ? 'https://www.notion.so/' + x.replace(/-/g, '') : x);
      else if (typeof v === 'object' && 'start' in v) { o['date:' + k + ':start'] = v.start; if (v.end) o['date:' + k + ':end'] = v.end; o[k] = v.start; }
      else { o[k] = v; if (typeof v === 'string' && DATE.test(v)) o['date:' + k + ':start'] = v; }
    }
    return o;
  }

  // Our own errors are already Vietnamese; others (network, CORS, loader) get a Vietnamese prefix.
  const viErr = (m) => Object.assign(new Error(m), {vi: true});
  const errMsg = (e, prefix) => e && e.vi ? e.message : prefix + String(e && e.message || e);

  // RFC 4180: header row, values as strings; tolerates a BOM and CRLF.
  function parseCSV(text) {
    const recs = [];
    let rec = [], f = '', q = false;
    text = text.replace(/^\uFEFF/, '');
    for (let i = 0; i < text.length; i++) {
      const c = text[i];
      if (q) {
        if (c === '"' && text[i + 1] === '"') { f += '"'; i++; }
        else if (c === '"') q = false;
        else f += c;
      } else if (c === '"' && f === '') q = true;
      else if (c === ',') { rec.push(f); f = ''; }
      else if (c === '\n' || c === '\r') {
        if (c === '\r' && text[i + 1] === '\n') i++;
        rec.push(f); recs.push(rec); rec = []; f = '';
      } else f += c;
    }
    if (f !== '' || rec.length) { rec.push(f); recs.push(rec); }
    const [head = [], ...body] = recs.filter((r) => r.length > 1 || r[0] !== '');
    return body.map((r) => Object.fromEntries(head.map((h, j) => [h, r[j] ?? ''])));
  }

  async function loadCSV(id, file) {
    try {
      const r = await fetch(new URL(file, document.baseURI), {credentials: 'same-origin'});
      if (!r.ok) throw viErr(loc('Không đọc được tệp ') + file + ' (' + r.status + ').');
      set(id, {status: 'ok', data: parseCSV(await r.text())});
    } catch (e) {
      set(id, {status: 'error', message: errMsg(e, loc('Không đọc được tệp ') + file + ': ')});
    }
    refreshAll();
  }

  async function loadNotion(id) {
    try {
      const r = await fetch(base + '/_data/' + encodeURIComponent(id), {credentials: 'same-origin'});
      if (!r.ok) throw viErr(r.status === 403 ? loc('Dữ liệu sống chỉ mở được khi đăng nhập.') : loc('Không đọc được dữ liệu (') + r.status + ').');
      const j = await r.json();
      const answer = {results: (j.rows || []).map(toMcp), has_more: false, next_cursor: null};
      const L = loaders[id];
      const out = L ? await L.fn({answer, call: async () => ({results: [], has_more: false}), args: {data: {}}}) : {rows: answer.results};
      set(id, {status: 'ok', data: out.rows, columns: out.columns, truncated: !!(j.truncated || out.truncated), meta: {fetched_at: j.fetched_at}});
    } catch (e) {
      set(id, {status: 'error', message: errMsg(e, loc('Không đọc được dữ liệu: '))});
    }
    refreshAll();
  }

  function start() {
    for (const [id, s] of Object.entries(SRC)) {
      if (s.notion) { set(id, {status: 'loading'}); loadNotion(id); }
      else if (s.csv) { set(id, {status: 'loading'}); loadCSV(id, s.csv); }
      else set(id, {status: 'ok', data: s.rows || []});
    }
    refreshAll();
    // Redraw when an element's width changes, like the original runtime.
    let t;
    new ResizeObserver(() => { clearTimeout(t); t = setTimeout(() => Object.keys(draws).forEach(drawAll), 120); })
      .observe(document.getElementById('dash-root') || document.body);
  }

  window.dash = {
    data: (id) => state[id] || loading,
    onData: (f) => { listeners.push(f); },
    loader: (id, spec) => { loaders[id] = spec; },
    calc: (id, spec) => { calcs[id] = spec; runCalcs(); },
    draw: (name, d) => {
      if (d !== undefined) draws[name] = d;
      runCalcs();
      drawAll(name);
    },
    colors: ['#3b7dd8', '#c8643f', '#2c8f69', '#a77a1e', '#8b6cc8', '#d0598a', '#2f8a9f', '#7a8a3a'],
    params: {},
    setParams() {}, resetParams() {}, setLink() {},
    refresh: () => { Object.entries(SRC).forEach(([id, s]) => { if (s.notion) loadNotion(id); }); },
    _parseCSV: parseCSV, _toMcp: toMcp,
  };
  // Per-viewer saving is a claude.ai feature; returning null makes the pages report "not saved".
  window.claude = window.claude || {use: async () => null};
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', start); else start();
})();
