(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const COLS = 12, MAX_Y = 999, MAX_H = 24, ROW_H = 72, GAP = 12, FETCH_MS = 150;
  const SELF = typeof document !== 'undefined' ? document.currentScript?.src || '' : '';
  const PAGE_ID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
  const HREF = /^(https?:\/\/|mailto:)[^\s"<>]+$/i;
  const TYPES = [['kpi', loc('Số liệu')], ['chart', loc('Biểu đồ')], ['table', loc('Bảng')], ['text', loc('Chữ')]];
  const AGGS = [['sum', loc('Tổng')], ['avg', loc('Trung bình')], ['count', loc('Đếm')], ['min', loc('Nhỏ nhất')], ['max', loc('Lớn nhất')]];
  const CHARTS = [['bar', loc('Cột')], ['line', loc('Đường')], ['pie', loc('Tròn')]];
  const SIZES = { kpi: [4, 2], chart: [6, 4], table: [6, 4], text: [12, 2] };
  const TITLES = { kpi: loc('Số liệu'), chart: loc('Biểu đồ'), table: loc('Bảng') };
  const HINT = loc('Mũi tên để di chuyển, Shift + mũi tên để đổi cỡ, Enter để sửa, Delete để xoá');
  const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);
  const str = (v) => (typeof v === 'string' ? v : '');
  const lim = (n, lo, hi) => Math.min(hi, Math.max(lo, Math.round(Number(n) || 0)));

  function clamp(c) {
    const w = lim(c.w, 1, COLS);
    return { x: lim(c.x, 0, COLS - w), y: lim(c.y, 0, MAX_Y), w, h: lim(c.h, 1, MAX_H) };
  }
  const overlap = (a, b) => a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h;
  const box = (c) => ({ x: c.x, y: c.y, w: c.w, h: c.h });

  function settle(cards, next) {
    const placed = [box(next)], out = { [next.id]: box(next) };
    const rest = cards.filter((c) => c.id !== next.id).sort((a, b) => a.y - b.y || a.x - b.x);
    for (const c of rest) {
      const at = box(c);
      for (let hit = placed.filter((p) => overlap(at, p)); hit.length; hit = placed.filter((p) => overlap(at, p))) {
        at.y = Math.max(...hit.map((p) => p.y + p.h));
      }
      placed.push(at);
      if (at.y !== c.y) out[c.id] = at;
    }
    return out;
  }

  function layoutOps(cards, next) {
    const before = cards.find((c) => c.id === next.id), moved = settle(cards, next), ops = [];
    for (const [id, at] of Object.entries(moved)) {
      const old = id === next.id ? before : cards.find((c) => c.id === id), fields = {};
      for (const k of ['x', 'y', 'w', 'h']) if (at[k] !== old?.[k]) fields[k] = at[k];
      if (Object.keys(fields).length) ops.push({ op: 'patch', coll: 'cards', id, fields });
    }
    return ops.length && ops[0].id === next.id ? ops : [];
  }

  function keyMove(c, key, resize) {
    const d = { ArrowLeft: [-1, 0], ArrowRight: [1, 0], ArrowUp: [0, -1], ArrowDown: [0, 1] }[key];
    if (!d) return null;
    const next = clamp(resize ? { ...c, w: c.w + d[0], h: c.h + d[1] } : { ...c, x: c.x + d[0], y: c.y + d[1] });
    return ['x', 'y', 'w', 'h'].some((k) => next[k] !== c[k]) ? next : null;
  }
  const cellDelta = (px, py, width, gap) => ({ dx: Math.round(px / ((width + gap) / COLS)), dy: Math.round(py / (ROW_H + gap)) });
  const dragged = (c, mode, d) => clamp(mode === 'resize' ? { ...c, w: c.w + d.dx, h: c.h + d.dy } : { ...c, x: c.x + d.dx, y: c.y + d.dy });

  function addOps(cards, type, id) {
    const [w, h] = SIZES[type], y = cards.reduce((m, c) => Math.max(m, c.y + c.h), 0);
    const data = { type, x: 0, y, w, h };
    if (TITLES[type]) data.title = TITLES[type];
    return [{ op: 'set', coll: 'cards', id, data }];
  }

  function editOps(id, before, after) {
    const fields = {};
    for (const k of new Set([...Object.keys(before), ...Object.keys(after)])) {
      if (k === 'by') continue;
      if (!(k in after)) fields[k] = null;
      else if (JSON.stringify(before[k]) !== JSON.stringify(after[k])) fields[k] = after[k];
    }
    return Object.keys(fields).length ? [{ op: 'patch', coll: 'cards', id, fields }] : [];
  }

  function parseInline(s) {
    const out = [];
    let b = 0, i = 0, buf = '';
    const push = (t, extra) => {
      if (!t) return;
      const r = { t };
      if (b) r.b = 1;
      if (i) r.i = 1;
      Object.assign(r, extra);
      const last = out.at(-1);
      if (last && !extra && !last.c && !last.a && Boolean(last.b) === Boolean(r.b) && Boolean(last.i) === Boolean(r.i)) last.t += t;
      else out.push(r);
    };
    const flush = () => { push(buf); buf = ''; };
    for (let k = 0; k < s.length;) {
      if (s.startsWith('**', k)) { flush(); b ^= 1; k += 2; continue; }
      if (s[k] === '*') { flush(); i ^= 1; k++; continue; }
      if (s[k] === '`') {
        const e = s.indexOf('`', k + 1);
        if (e > k + 1) { flush(); push(s.slice(k + 1, e), { c: 1 }); k = e + 1; continue; }
      }
      if (s[k] === '[') {
        const m = /^\[([^\]]+)\]\(((?:https?:\/\/|mailto:)[^\s)"<>]+)\)/i.exec(s.slice(k));
        if (m) { flush(); push(m[1], { a: m[2] }); k += m[0].length; continue; }
      }
      buf += s[k++];
    }
    flush();
    return out;
  }
  function toMd(runs) {
    return (Array.isArray(runs) ? runs : []).filter(isObj).map((r) => {
      let t = str(r.t);
      if (r.c) t = '`' + t + '`';
      if (r.i) t = '*' + t + '*';
      if (r.b) t = '**' + t + '**';
      return r.a ? `[${t}](${r.a})` : t;
    }).join('');
  }

  const SOURCE_FIELDS = ['type', 'kind', 'page', 'range', 'view', 'agg', 'col', 'chart', 'label', 'series'];
  const letters = (s) => String(s || '').split(/[\s,;]+/).map((x) => x.trim()).filter(Boolean);
  function cardFrom(before, f) {
    const c = { type: f.type, ...clamp(before) };
    const title = str(f.title).trim();
    if (title) c.title = title;
    if (f.type === 'text') {
      const body = parseInline(str(f.md).trim());
      if (body.length) c.body = body;
      return c;
    }
    const sheet = f.kind === 'sheet', up = (x) => (sheet ? x.toUpperCase() : x);
    if (!PAGE_ID.test(str(f.page)) || (f.kind !== 'db' && !sheet) || (sheet && !str(f.range).trim())) return c;
    const s = { page: f.page, kind: f.kind };
    if (sheet) s.range = str(f.range).trim();
    else if (str(f.view)) s.view = f.view;
    if (f.type === 'kpi') {
      s.agg = str(f.agg) || 'sum';
      if (str(f.col).trim()) s.col = up(str(f.col).trim());
    }
    if (f.type === 'chart') {
      s.chart = str(f.chart) || 'bar';
      if (str(f.label).trim()) s.label = up(str(f.label).trim());
      const series = letters(f.series).map(up);
      if (series.length) s.series = series;
    }
    c.source = s;
    return c;
  }

  const pure = { clamp, overlap, settle, layoutOps, keyMove, cellDelta, dragged, addOps, editOps, parseInline, toMd, cardFrom };

  function h(tag, cls, parent, text) {
    const el = document.createElement(tag);
    if (cls) el.className = cls;
    if (text != null) el.textContent = text;
    if (parent) parent.append(el);
    return el;
  }
  function button(parent, text, k, label) {
    const b = h('button', 'dbd-btn', parent, text);
    b.type = 'button';
    b.dataset.k = k;
    if (label) b.setAttribute('aria-label', label), b.title = label;
    return b;
  }
  const cell = (v) => (typeof v === 'string' ? v.replace(/^(\d{4})-(\d\d)-(\d\d)$/, '$3/$2/$1') : fmt(v));
  const fmt = (v) => (typeof v === 'number' ? new Intl.NumberFormat('vi-VN', { maximumFractionDigits: 2 }).format(v) : typeof v === 'boolean' ? (v ? 'TRUE' : 'FALSE') : str(v));

  function runs(parent, list) {
    for (const r of Array.isArray(list) ? list : []) {
      if (!isObj(r)) continue;
      const tags = [r.a && HREF.test(str(r.a)) ? 'a' : '', r.b ? 'strong' : '', r.i ? 'em' : '', r.c ? 'code' : ''].filter(Boolean);
      let at = parent;
      tags.forEach((t, i) => {
        at = h(t, '', at, i === tags.length - 1 ? str(r.t) : null);
        if (t === 'a') at.setAttribute('href', r.a), at.setAttribute('target', '_blank'), at.setAttribute('rel', 'noopener noreferrer');
      });
      if (!tags.length) h('span', '', parent, str(r.t));
    }
  }

  function chart(parent, type, d, w, hgt) {
    const X = window.SheetExtras, NS = 'http://www.w3.org/2000/svg';
    if (!X?.chartShapes) return h('div', 'dbd-note', parent, loc('Không vẽ được biểu đồ'));
    const svg = document.createElementNS(NS, 'svg');
    svg.setAttribute('width', w);
    svg.setAttribute('height', hgt);
    svg.setAttribute('viewBox', `0 0 ${w} ${hgt}`);
    svg.setAttribute('role', 'img');
    parent.append(svg);
    for (const s of X.chartShapes(type, { labels: d.labels || [], series: d.series || [] }, w, hgt)) {
      const n = document.createElementNS(NS, s.t);
      for (const [k, v] of Object.entries(s.a)) n.setAttribute(k, v);
      if (s.cls) n.setAttribute('class', s.cls);
      if (s.text !== undefined) n.textContent = s.text;
      svg.append(n);
    }
    return svg;
  }

  function table(parent, d) {
    const wrap = h('div', 'dbd-table', parent), t = h('table', '', wrap);
    const tr = h('tr', '', h('thead', '', t));
    for (const c of d.head || []) h('th', '', tr, str(c)).setAttribute('scope', 'col');
    const body = h('tbody', '', t);
    for (const row of d.rows || []) {
      const r = h('tr', '', body);
      for (const v of Array.isArray(row) ? row : []) h('td', typeof v === 'number' ? 'dbd-num' : '', r, cell(v));
    }
    if (d.more) h('div', 'dbd-note', wrap, loc('Chỉ hiện 100 dòng đầu'));
  }

  function init() {
    const root = document.getElementById('dashboard');
    if (!root || !window.Live) return;
    root.classList.add('dbd-on');
    const base = location.pathname.split('/').slice(0, 3).join('/');
    const picked = new Map();
    let state = {}, me = null, data = null, editing = null, opened = null, drag = null, fetchTimer = 0, uid = 0, focusId = null, rendering = false;
    const bar = h('div', 'dbd-bar', root), tools = h('div', 'dbd-tools', bar), status = h('span', 'dbd-status', bar);
    status.setAttribute('role', 'status');
    status.hidden = true;
    const grid = h('div', 'dbd-grid', root);
    const panel = h('div', 'dbd-panel', root);
    panel.hidden = true;
    panel.setAttribute('role', 'dialog');
    panel.setAttribute('aria-label', loc('Sửa thẻ'));

    const canEdit = () => Boolean(me?.canEdit);
    const cards = () => Object.entries(isObj(state.cards) ? state.cards : {}).filter(([, d]) => isObj(d))
      .map(([id, d]) => ({ ...d, id, ...clamp(d) })).sort((a, b) => a.y - b.y || a.x - b.x || (a.id < b.id ? -1 : 1));
    function send(ops) {
      if (!ops.length) return null;
      const done = live.send(ops);
      state = live.state;
      render();
      return done;
    }
    const newId = () => 'c' + Date.now().toString(36) + (++uid).toString(36) + Math.floor(Math.random() * 1296).toString(36);

    async function load() {
      fetchTimer = 0;
      const tok = live.liveToken;
      try {
        const r = await fetch((tok ? '/t/' + tok : base) + '/_live/computed');
        if (!r.ok) return;
        data = await r.json();
        render();
      } catch (_) {
        status.textContent = loc('Không tải được số liệu');
        status.hidden = false;
      }
    }
    const refetch = () => {
      clearTimeout(fetchTimer);
      fetchTimer = setTimeout(load, FETCH_MS);
    };
    const LOOKS = ['x', 'y', 'w', 'h', 'title'];
    const touched = (ops) => (ops || []).some((o) => o.coll === 'settings' ||
      (o.coll === 'cards' && (o.op !== 'patch' || Object.keys(isObj(o.fields) ? o.fields : {}).some((k) => !LOOKS.includes(k)))));

    const isPublic = () => isObj(state.settings?.main) && state.settings.main.public === 1;
    function pageName(page) {
      const at = cards().find((c) => c.source?.page === page && data?.cards?.[c.id]?.title);
      return at ? data.cards[at.id].title : picked.get(page) || page;
    }
    const mayConnect = (page, linked = []) => !isPublic() ||
      confirm(loc('Bảng này đang hiển thị dữ liệu công khai. Ai mở liên kết công khai, và ảnh thu nhỏ của bảng, sẽ thấy số liệu thẻ này lấy từ “{0}”. Vẫn dùng nguồn này?', [pageName(page), ...linked].join('”, “')));

    function renderTools() {
      tools.replaceChildren();
      if (!canEdit()) return;
      h('span', 'dbd-label', tools, loc('Thêm thẻ:'));
      for (const [type, label] of TYPES) {
        const b = button(tools, label, 'add', loc('Thêm thẻ ') + label.toLowerCase());
        b.dataset.type = type;
        b.addEventListener('click', () => send(addOps(cards(), type, newId())));
      }
      if (!me.owner) return;
      const lab = h('label', 'dbd-check', tools), box = h('input', '', lab);
      box.type = 'checkbox';
      box.dataset.k = 'public';
      box.checked = isPublic();
      h('span', '', lab, loc('Hiển thị dữ liệu công khai'));
      lab.title = loc('Người xem qua liên kết công khai thấy số liệu, tính bằng quyền của bạn');
      box.addEventListener('change', (e) => {
        const on = e.target.checked, names = [...new Set(cards().filter((c) => c.type !== 'text' && isObj(c.source) && !data?.cards?.[c.id]?.denied).flatMap((c) => [pageName(c.source.page), ...(data?.cards?.[c.id]?.linked || [])]).map((n) => `“${n}”`))];
        if (on && names.length && !confirm(loc('Ai mở liên kết công khai của bảng này, và ảnh thu nhỏ của nó, sẽ thấy số liệu lấy từ: {0}. Vẫn bật?', names.join(', ')))) {
          e.target.checked = false;
          return;
        }
        send([{ op: 'set', coll: 'settings', id: 'main', data: { public: on ? 1 : 0 } }]);
      });
    }

    function body(c, el) {
      const out = h('div', 'dbd-body', el);
      if (c.type === 'text') return runs(h('p', 'dbd-text', out), c.body);
      const r = data?.cards?.[c.id];
      const note = (t) => h('div', 'dbd-note', out, t);
      if (data?.hidden) return note(loc('Dữ liệu không công khai'));
      if (!data) return note(loc('Đang tải…'));
      if (!r) return note(canEdit() ? loc('Chưa chọn nguồn — bấm Sửa') : loc('Chưa có dữ liệu'));
      if (r.rebind) {
        return note(r.binder ? loc('{0} đã chọn nguồn này nhưng không còn xem được nó. Người sửa xem được nguồn hãy bấm Sửa, rồi bấm “Dùng nguồn này bằng quyền của tôi”.', r.binder)
          : loc('Người chọn nguồn này không còn xem được nó. Người sửa xem được nguồn hãy bấm Sửa, rồi bấm “Dùng nguồn này bằng quyền của tôi”.'));
      }
      if (r.denied) return note(loc('Không có quyền'));
      if (r.error) return note(str(r.error));
      if (c.type === 'kpi') {
        h('div', 'dbd-kpi', out, r.value == null ? '—' : fmt(r.value));
        return h('div', 'dbd-cap', out, AGGS.find(([k]) => k === c.source?.agg)?.[1] || '');
      }
      if (c.type === 'chart') {
        const w = Math.max(120, (el.clientWidth || c.w * 80) - 24), hh = Math.max(80, c.h * ROW_H + (c.h - 1) * GAP - 56);
        return chart(out, str(c.source?.chart) || 'bar', r, w, hh);
      }
      return table(out, r);
    }

    function renderCard(c) {
      const el = h('article', 'dbd-card dbd-' + c.type, grid);
      el.dataset.id = c.id;
      el.style.gridColumn = `${c.x + 1} / span ${c.w}`;
      el.style.gridRow = `${c.y + 1} / span ${c.h}`;
      el.tabIndex = 0;
      el.addEventListener('focus', () => { focusId = c.id; });
      el.addEventListener('blur', () => { if (!rendering) focusId = null; });
      el.setAttribute('aria-label', c.title || TYPES.find(([k]) => k === c.type)?.[1] || loc('Thẻ'));
      const head = h('div', 'dbd-head', el);
      h('h2', 'dbd-title', head, c.title || '');
      if (canEdit()) {
        el.setAttribute('aria-description', HINT);
        const edit = button(head, loc('Sửa'), 'edit', loc('Sửa thẻ ') + (c.title || ''));
        edit.dataset.id = c.id;
        edit.addEventListener('click', () => openEditor(c.id));
        const grip = h('span', 'dbd-grip', el);
        grip.setAttribute('aria-hidden', 'true');
        pointer(head, el, c, 'move');
        pointer(grip, el, c, 'resize');
        el.addEventListener('keydown', (e) => key(e, c));
      }
      body(c, el);
      return el;
    }

    function key(e, c) {
      if (e.target && e.target !== e.currentTarget && e.currentTarget) return;
      focusId = c.id;
      if (e.key === 'Enter') return e.preventDefault(), openEditor(c.id);
      if (e.key === 'Delete' || e.key === 'Backspace') return e.preventDefault(), remove(c.id);
      const next = keyMove(c, e.key, e.shiftKey);
      if (!next) return;
      e.preventDefault();
      send(layoutOps(cards(), { id: c.id, ...next }));
    }

    function pointer(handle, el, c, mode) {
      handle.addEventListener('pointerdown', (e) => {
        if (e.button !== 0 || (mode === 'move' && e.target?.tagName === 'BUTTON')) return;
        e.preventDefault?.();
        handle.setPointerCapture?.(e.pointerId);
        drag = { id: e.pointerId, x: e.clientX, y: e.clientY, next: null };
      });
      handle.addEventListener('pointermove', (e) => {
        if (drag?.id !== e.pointerId) return;
        drag.next = dragged(c, mode, cellDelta(e.clientX - drag.x, e.clientY - drag.y, grid.clientWidth, GAP));
        el.style.gridColumn = `${drag.next.x + 1} / span ${drag.next.w}`;
        el.style.gridRow = `${drag.next.y + 1} / span ${drag.next.h}`;
        el.classList.add('dbd-drag');
      });
      const end = (e, keep) => {
        if (drag?.id !== e.pointerId) return;
        const next = drag.next;
        drag = null;
        el.classList.remove('dbd-drag');
        if (next && keep) send(layoutOps(cards(), { id: c.id, ...next }));
        render();
      };
      handle.addEventListener('pointerup', (e) => end(e, true));
      handle.addEventListener('pointercancel', (e) => end(e, false));
    }

    function remove(id) {
      if (typeof confirm === 'function' && !confirm(loc('Xoá thẻ này?'))) return;
      if (editing === id) closeEditor();
      send([{ op: 'delete', coll: 'cards', id }]);
    }

    function field(parent, label, f, value, opts) {
      const lab = h('label', 'dbd-field', parent);
      h('span', '', lab, label);
      let el;
      if (opts) {
        el = h('select', 'dbd-input', lab);
        for (const [v, t] of opts) {
          const o = h('option', '', el, t);
          o.value = v;
        }
      } else el = h(f === 'md' ? 'textarea' : 'input', 'dbd-input', lab);
      el.dataset.f = f;
      el.value = value ?? '';
      return el;
    }
    function hints(parent, el, id, items) {
      if (!items?.length) return;
      const list = h('datalist', '', parent);
      list.id = 'dbd-' + id;
      for (const it of items) {
        const o = h('option', '', list, it.name);
        o.value = it.id;
      }
      el.setAttribute('list', list.id);
    }

    function openEditor(id) {
      editing = id;
      paintEditor();
    }
    function closeEditor() {
      const back = panel.contains?.(document.activeElement) ? editing : null;
      editing = null;
      panel.hidden = true;
      panel.replaceChildren();
      if (back) root.querySelector(`.dbd-btn[data-id="${CSS.escape(back)}"]`)?.focus();
    }
    function paintEditor(over) {
      const c = cards().find((x) => x.id === editing);
      if (!c || !canEdit()) return closeEditor();
      const meta = data?.cards?.[c.id]?.meta;
      const s = { ...(isObj(c.source) ? c.source : {}), ...(isObj(meta?.now) ? meta.now : {}) };
      const stored = over ? opened : { type: c.type, title: c.title || '', md: toMd(c.body), page: s.page || '', kind: s.kind || 'sheet', range: s.range || '', view: s.view || '',
        agg: s.agg || 'sum', col: s.col || '', chart: s.chart || 'bar', label: s.label || '', series: (s.series || []).join(', '), at: s.at }, v = { ...stored, ...over };
      opened = stored;
      panel.hidden = false;
      panel.replaceChildren();
      h('h2', 'dbd-ptitle', panel, loc('Sửa thẻ'));
      const els = {};
      els.type = field(panel, loc('Loại thẻ'), 'type', v.type, TYPES);
      els.type.addEventListener('change', () => paintEditor({ ...read(), type: els.type.value }));
      els.title = field(panel, loc('Tiêu đề'), 'title', v.title);
      if (v.type === 'text') {
        els.md = field(panel, loc('Nội dung (**đậm**, *nghiêng*, `mã`, [liên kết](https://…))'), 'md', v.md);
      } else {
        const src = h('fieldset', 'dbd-src', panel);
        h('legend', '', src, loc('Nguồn dữ liệu'));
        els.kind = field(src, loc('Loại nguồn'), 'kind', v.kind, [['sheet', loc('Bảng tính')], ['db', loc('Cơ sở dữ liệu')]]);
        els.page = field(src, loc('Mã trang nguồn'), 'page', v.page);
        if (window.PageEmbed && canEdit()) {
          const pick = button(src, loc('Tìm trang…'), 'pick', loc('Tìm trang nguồn'));
          pick.addEventListener('click', () => {
            const r = pick.getBoundingClientRect();
            window.PageEmbed.picker({ x: r.left, y: r.bottom + 4, input: true, label: loc('Chọn trang nguồn'), onPick: (p) => {
              picked.set(p.id, p.title);
              const kind = p.kind === 'db' || p.kind === 'sheet' ? p.kind : read().kind;
              paintEditor({ ...read(), page: p.id, kind });
            } });
          });
        } else loadPicker();
        els.kind.addEventListener('change', () => paintEditor({ ...read(), kind: els.kind.value }));
        const cols = v.kind === 'db' ? [{ id: 'title', name: loc('Tên') }, ...(meta?.props || [])] : [];
        if (v.kind === 'sheet') {
          els.range = field(src, loc('Vùng (A1:C10 hoặc Trang!A1:C10)'), 'range', v.range);
          hints(src, els.range, 'tabs', (meta?.tabs || []).map((t) => ({ id: t + '!A1:C10', name: t })));
        } else {
          els.view = field(src, loc('Dạng xem'), 'view', v.view, [['', loc('Tất cả dòng')], ...(meta?.views || []).map((x) => [x.id, x.name]),
            ...(v.view && !(meta?.views || []).some((x) => x.id === v.view) ? [[v.view, v.view]] : [])]);
        }
        const colLabel = v.kind === 'db' ? loc('thuộc tính') : loc('chữ cột');
        if (v.type === 'kpi') {
          els.agg = field(src, loc('Phép tính'), 'agg', v.agg, AGGS);
          els.col = field(src, loc(`Cột cần tính ({0}, để trống: cả vùng)`, colLabel), 'col', v.col);
          hints(src, els.col, 'col', cols);
        }
        if (v.type === 'chart') {
          els.chart = field(src, loc('Kiểu biểu đồ'), 'chart', v.chart, CHARTS);
          els.label = field(src, loc(`Cột nhãn ({0})`, colLabel), 'label', v.label);
          hints(src, els.label, 'label', cols);
          els.series = field(src, loc(`Cột giá trị ({0}, cách nhau bởi dấu phẩy)`, colLabel), 'series', v.series);
        }
      }
      const acts = h('div', 'dbd-acts', panel);
      const save = button(acts, loc('Lưu'), 'save');
      save.addEventListener('click', () => {
        const before = state.cards[c.id], now = read(), after = cardFrom(before, now);
        const same = SOURCE_FIELDS.every((k) => now[k] === stored[k]);
        if (same && isObj(before.source)) after.source = before.source;
        else if (after.source && after.source.kind === 'sheet' && stored.at?.page === after.source.page) after.source.at = stored.at;
        if (!same && after.source && !mayConnect(after.source.page)) return;
        closeEditor();
        send(editOps(c.id, before, after));
      });
      if (data?.cards?.[c.id]?.rebind) {
        const take = button(acts, loc('Dùng nguồn này bằng quyền của tôi'), 'rebind');
        take.addEventListener('click', () => {
          const { by: _by, ...card } = state.cards[c.id];
          if (!isObj(card.source) || !mayConnect(card.source.page, data?.cards?.[c.id]?.linked)) return;
          take.hidden = true;
          save.focus();
          send([{ op: 'patch', coll: 'cards', id: c.id, fields: { source: null } }, { op: 'set', coll: 'cards', id: c.id, data: card }]);
        });
      }
      button(acts, loc('Huỷ'), 'cancel').addEventListener('click', closeEditor);
      button(acts, loc('Xoá thẻ'), 'delete').addEventListener('click', () => remove(c.id));
      panel.onkeydown = (e) => { if (e.key === 'Escape') closeEditor(); };
      function read() {
        const out = {};
        for (const [k, el] of Object.entries(els)) out[k] = el.value;
        return { ...v, ...out };
      }
    }

    function loadPicker() {
      if (window.PageEmbed || !SELF || loadPicker.started) return;
      loadPicker.started = true;
      const s = document.createElement('script');
      s.src = new URL('page-embed@1.js', SELF).href;
      s.addEventListener('load', () => editing && paintEditor());
      document.head.append(s);
    }

    function render() {
      if (drag) return;
      rendering = true;
      root.classList.toggle('dbd-edit', canEdit());
      renderTools();
      grid.replaceChildren();
      const list = cards();
      if (!list.length) h('div', 'dbd-empty', grid, canEdit() ? loc('Bảng điều khiển trống — thêm thẻ ở thanh trên') : loc('Bảng điều khiển trống'));
      for (const c of list) {
        const el = renderCard(c);
        if (c.id === focusId) el.focus();
      }
      rendering = false;
      if (editing && !panel.hidden && !list.some((c) => c.id === editing)) closeEditor();
    }

    const live = window.Live.connect({
      onHello: (h0, st) => { me = live.me; state = st; render(); refetch(); },
      onBatch: (ops, st) => { state = st; render(); if (touched(ops)) refetch(); },
      onSettle: (refs, st) => { state = st; render(); if (refs.some((r) => r.coll === 'cards' || r.coll === 'settings')) refetch(); },
      onStatus: (t) => { status.textContent = t; status.hidden = !t; },
      onNotice: (t) => { status.textContent = t; status.hidden = !t; },
      onGone: () => { me = live.me; state = live.state; render(); },
      events: { computed: refetch },
    });
    window.DashboardUI = { get state() { return state; }, get data() { return data; }, live };
  }

  window.Dashboard = pure;
  if (typeof document === 'undefined') return;
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', init);
  else init();
})();
