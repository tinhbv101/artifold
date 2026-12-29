(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  if (window.Timeline) return;
  const DAY_MS = 86400000, ROW_H = 32, LABEL_W = 200;
  const ZOOMS = { day: 32, week: 12, month: 4 };
  const ZOOM_NAMES = [['day', loc('Ngày|thang thời gian').split('|')[0]], ['week', loc('Tuần')], ['month', loc('Tháng')]];
  const DATE = /^\d{4}-\d{2}-\d{2}$/;
  const pad = (n) => String(n).padStart(2, '0');
  const list = (v) => (Array.isArray(v) ? v : []);

  const leap = (y) => (y % 4 === 0 && y % 100 !== 0) || y % 400 === 0;
  const monthDays = (y, m) => [31, leap(y) ? 29 : 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31][m - 1];
  function civil(y, m, d) {
    const yy = m <= 2 ? y - 1 : y, era = Math.floor(yy / 400), yoe = yy - era * 400;
    const doy = Math.floor((153 * (m + (m > 2 ? -3 : 9)) + 2) / 5) + d - 1;
    return era * 146097 + yoe * 365 + Math.floor(yoe / 4) - Math.floor(yoe / 100) + doy - 719468;
  }
  const dayNum = (s) => civil(...String(s).split('-').map(Number));
  const ymd = (n) => {
    const d = new Date(n * DAY_MS);
    return `${d.getUTCFullYear()}-${pad(d.getUTCMonth() + 1)}-${pad(d.getUTCDate())}`;
  };
  const addDays = (s, n) => ymd(dayNum(s) + n);
  const isoWeekday = (n) => ((((n + 3) % 7) + 7) % 7) + 1;
  const fmt = (s) => (s ? s.split('-').reverse().join('/') : '');
  const scheduled = (it) => DATE.test(it.start || '') && DATE.test(it.end || '');

  function nextDate(base, r) {
    let n = dayNum(base);
    const k = r?.interval;
    if (!DATE.test(base) || !Number.isInteger(k) || k < 1) return '';
    switch (r.every) {
      case 'daily': return ymd(n + k);
      case 'weekly':
        if (!r.weekday) return ymd(n + 7 * k);
        n += 7 * (k - 1) + 1;
        while (isoWeekday(n) !== r.weekday) n++;
        return ymd(n);
      case 'monthly': {
        const [y, m, d] = base.split('-').map(Number), m0 = m - 1 + k, y2 = y + Math.floor(m0 / 12), m2 = (m0 % 12) + 1;
        const day = r.day || (r.anchor && d === Math.min(r.anchor, monthDays(y, m)) ? r.anchor : d);
        return ymd(civil(y2, m2, Math.min(day, monthDays(y2, m2))));
      }
    }
    return '';
  }

  function layout(items, zoom, today) {
    const ppd = ZOOMS[zoom] || ZOOMS.week, t = dayNum(today);
    const dated = items.filter(scheduled), unscheduled = items.filter((it) => !scheduled(it));
    const lo = Math.min(t, ...dated.map((it) => dayNum(it.start))) - 3;
    const hi = Math.max(t, ...dated.map((it) => dayNum(it.end))) + 14;
    const bars = dated.map((it, row) => {
      const s = dayNum(it.start), e = Math.max(s, dayNum(it.end));
      return { id: it.id, title: it.title, row, x: (s - lo) * ppd, w: (e - s + 1) * ppd, start: it.start, end: it.end, milestone: Boolean(it.milestone), deps: list(it.deps) };
    });
    return { zoom, ppd, from: ymd(lo), days: hi - lo + 1, today: (t - lo) * ppd, bars, unscheduled };
  }

  function ticks(l) {
    const lo = dayNum(l.from), out = [];
    for (let n = lo; n < lo + l.days; n++) {
      const d = new Date(n * DAY_MS), day = d.getUTCDate(), x = (n - lo) * l.ppd;
      if (l.zoom === 'day') out.push({ date: ymd(n), x, label: day === 1 ? `${day}/${d.getUTCMonth() + 1}` : String(day) });
      else if (l.zoom === 'week' && isoWeekday(n) === 1) out.push({ date: ymd(n), x, label: `${pad(day)}/${pad(d.getUTCMonth() + 1)}` });
      else if (l.zoom === 'month' && day === 1) out.push({ date: ymd(n), x, label: `${d.getUTCMonth() + 1}/${d.getUTCFullYear()}` });
    }
    return out;
  }

  function dragDates(bar, mode, delta) {
    const s = dayNum(bar.start), e = dayNum(bar.end);
    if (mode === 'start') return { start: ymd(Math.min(s + delta, e)), end: bar.end };
    if (mode === 'end') return { start: bar.start, end: ymd(Math.max(e + delta, s)) };
    return { start: ymd(s + delta), end: ymd(e + delta) };
  }
  const deltaDays = (px, zoom) => Math.round(px / (ZOOMS[zoom] || ZOOMS.week)) + 0;

  function criticalPath(items) {
    const nodes = new Map(items.filter(scheduled).map((it) => [it.id, it]));
    const deps = (it) => [...new Set(list(it.deps))].filter((d) => nodes.has(d) && d !== it.id);
    const indeg = new Map(), next = new Map();
    for (const it of nodes.values()) {
      indeg.set(it.id, deps(it).length);
      for (const d of deps(it)) next.set(d, [...(next.get(d) || []), it.id]);
    }
    const queue = [...nodes.keys()].filter((id) => indeg.get(id) === 0), dist = new Map(), prev = new Map();
    while (queue.length) {
      const id = queue.shift(), it = nodes.get(id);
      let best = 0, from = null;
      for (const d of deps(it)) if (dist.get(d) > best) best = dist.get(d), from = d;
      dist.set(id, best + (it.milestone ? 0 : dayNum(it.end) - dayNum(it.start) + 1));
      if (from) prev.set(id, from);
      for (const n of next.get(id) || []) {
        indeg.set(n, indeg.get(n) - 1);
        if (indeg.get(n) === 0) queue.push(n);
      }
    }
    let end = null;
    for (const id of nodes.keys()) if (dist.has(id) && (end === null || dist.get(id) > dist.get(end))) end = id;
    const ids = new Set(), edges = new Set();
    for (let id = end; id; id = prev.get(id)) {
      ids.add(id);
      if (prev.get(id)) edges.add(prev.get(id) + '>' + id);
    }
    return { ids, edges };
  }

  function links(l, rowH) {
    const at = new Map(l.bars.map((b) => [b.id, b])), mid = (b) => b.row * rowH + rowH / 2, out = [];
    for (const b of l.bars) {
      for (const d of b.deps) {
        const a = at.get(d);
        if (!a || a === b) continue;
        const x1 = a.x + a.w;
        out.push({ key: a.id + '>' + b.id, d: `M${x1} ${mid(a)} H${x1 + 6} V${mid(b)} H${b.x}` });
      }
    }
    return out;
  }

  function h(tag, cls, parent, text) {
    const el = document.createElement(tag);
    if (cls) el.className = cls;
    if (text != null) el.textContent = text;
    if (parent) parent.append(el);
    return el;
  }
  function button(cls, parent, text, label) {
    const b = h('button', cls, parent, text);
    b.type = 'button';
    if (label) b.setAttribute('aria-label', label), b.title = label;
    return b;
  }
  const SVG = 'http://www.w3.org/2000/svg';
  const svg = (tag, parent, attrs) => {
    const el = document.createElementNS(SVG, tag);
    for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, v);
    parent.append(el);
    return el;
  };

  function mount(host, opts) {
    let zoom = 'week', crit = false, drag = null, pending = false, scrolled = false;
    const undo = [];
    const root = h('div', 'tl', host);
    const bar = h('div', 'tl-bar', root);
    const zooms = h('div', 'tl-zooms', bar);
    zooms.setAttribute('role', 'group');
    zooms.setAttribute('aria-label', loc('Thu phóng'));
    const zoomBtns = ZOOM_NAMES.map(([z, t]) => {
      const b = button('tl-btn', zooms, t);
      b.dataset.zoom = z;
      b.addEventListener('click', () => { zoom = z; scrolled = false; render(); });
      return b;
    });
    const critBtn = button('tl-btn', bar, loc('Đường găng'), loc('Tô chuỗi phụ thuộc dài nhất'));
    critBtn.addEventListener('click', () => { crit = !crit; render(); });
    const todayBtn = button('tl-btn', bar, loc('Hôm nay'));
    const hint = h('span', 'tl-hint', bar);
    const scroll = h('div', 'tl-scroll', root);
    scroll.tabIndex = -1;
    const note = h('p', 'tl-note', root);
    note.setAttribute('role', 'status');

    function commit(id, dates) {
      const ops = opts.opsFor(id, dates);
      if (!ops.length || !opts.canEdit()) return;
      const inv = window.Live?.invert ? window.Live.invert(ops, opts.state()) : [];
      opts.send(ops).then((r) => { if (r?.ok && inv.length) undo.push(inv), undo.splice(0, undo.length - 50); });
    }
    root.addEventListener('keydown', (e) => {
      if ((e.metaKey || e.ctrlKey) && !e.shiftKey && !e.altKey && e.key.toLowerCase() === 'z' && opts.canEdit() && undo.length) {
        e.preventDefault();
        opts.send(undo.pop());
      }
    });

    function barKey(e, b) {
      if (e.key === 'Enter' || e.key === ' ') return e.preventDefault(), opts.open(b.id);
      const step = { ArrowLeft: -1, ArrowRight: 1 }[e.key];
      if (!step || !opts.canEdit()) return;
      e.preventDefault();
      commit(b.id, dragDates(b, e.shiftKey ? 'end' : e.altKey ? 'start' : 'move', step));
    }

    function startDrag(e, b, el, mode) {
      if (e.button !== 0 || drag || !opts.canEdit()) return;
      e.preventDefault();
      e.stopPropagation();
      el.setPointerCapture?.(e.pointerId);
      el.focus({ preventScroll: true });
      drag = { b, el, mode, x0: e.clientX, pid: e.pointerId, delta: 0 };
    }
    function onMove(e) {
      if (!drag || e.pointerId !== drag.pid) return;
      drag.delta = deltaDays(e.clientX - drag.x0, zoom);
      const d = dragDates(drag.b, drag.mode, drag.delta), ppd = ZOOMS[zoom], s = dayNum(d.start), en = dayNum(d.end);
      drag.el.style.left = drag.b.x + (s - dayNum(drag.b.start)) * ppd + 'px';
      drag.el.style.width = (en - s + 1) * ppd + 'px';
      hint.textContent = `${fmt(d.start)} → ${fmt(d.end)}`;
    }
    function onUp(e, drop) {
      if (!drag || e.pointerId !== drag.pid) return;
      const d = drag;
      drag = null;
      hint.textContent = '';
      if (drop && d.delta) commit(d.b.id, dragDates(d.b, d.mode, d.delta));
      else if (drop && d.mode === 'move') opts.open(d.b.id);
      if (pending || !drop || !d.delta) pending = false, render();
    }
    addEventListener('pointermove', onMove);
    addEventListener('pointerup', (e) => onUp(e, true));
    addEventListener('pointercancel', (e) => onUp(e, false));

    function render() {
      if (drag) return void (pending = true);
      const items = opts.items(), ro = !opts.canEdit();
      const l = layout(items, zoom, opts.today()), cp = crit ? criticalPath(items) : { ids: new Set(), edges: new Set() };
      l.days = Math.max(l.days, Math.floor((scroll.clientWidth - LABEL_W) / l.ppd) || 0);
      zoomBtns.forEach((b) => b.setAttribute('aria-pressed', String(b.dataset.zoom === zoom)));
      critBtn.setAttribute('aria-pressed', String(crit));
      root.classList.toggle('tl-ro', ro);
      const sx = scroll.scrollLeft, sy = scroll.scrollTop, focused = document.activeElement?.closest?.('[data-bar]')?.dataset.bar;
      scroll.replaceChildren();
      const width = l.days * l.ppd, grid = h('div', 'tl-grid tl-z-' + zoom, scroll);
      grid.style.width = LABEL_W + width + 'px';
      grid.setAttribute('role', 'list');
      grid.setAttribute('aria-label', loc('Dòng thời gian'));
      const head = h('div', 'tl-head', grid);
      h('div', 'tl-corner', head, opts.noun || loc('Việc'));
      const scale = h('div', 'tl-scale', head);
      scale.style.width = width + 'px';
      for (const t of ticks(l)) Object.assign(h('span', 'tl-tick', scale, t.label).style, { left: t.x + 'px' });
      const body = h('div', 'tl-body', grid);
      body.style.height = l.bars.length * ROW_H + 'px';
      const lines = svg('svg', body, { class: 'tl-links', width, height: Math.max(1, l.bars.length * ROW_H), 'aria-hidden': 'true' });
      lines.style.left = LABEL_W + 'px';
      const defs = svg('defs', lines, {});
      const mk = svg('marker', defs, { id: 'tl-arrow', viewBox: '0 0 6 6', refX: '6', refY: '3', markerWidth: '6', markerHeight: '6', orient: 'auto' });
      svg('path', mk, { d: 'M0 0 L6 3 L0 6 z' });
      for (const k of links(l, ROW_H)) svg('path', lines, { d: k.d, class: 'tl-link' + (cp.edges.has(k.key) ? ' tl-crit' : ''), 'marker-end': 'url(#tl-arrow)' });
      Object.assign(h('div', 'tl-today', body).style, { left: LABEL_W + l.today + 'px' });
      for (const b of l.bars) {
        const row = h('div', 'tl-row', body);
        row.setAttribute('role', 'listitem');
        row.style.top = b.row * ROW_H + 'px';
        row.style.width = LABEL_W + width + 'px';
        const label = button('tl-label', row, b.title || loc('Không tên'));
        label.addEventListener('click', () => opts.open(b.id));
        const track = h('div', 'tl-track', row);
        track.style.width = width + 'px';
        const el = h('div', 'tl-item' + (b.milestone ? ' tl-mile' : '') + (cp.ids.has(b.id) ? ' tl-crit' : ''), track);
        el.dataset.bar = b.id;
        Object.assign(el.style, { left: b.x + 'px', width: b.w + 'px' });
        el.tabIndex = 0;
        el.setAttribute('role', 'button');
        const when = b.start === b.end ? fmt(b.start) : `${fmt(b.start)} → ${fmt(b.end)}`;
        el.setAttribute('aria-label', `${b.title || loc('Không tên')}${b.milestone ? loc(', mốc') : ''}, ${when}${cp.ids.has(b.id) ? loc(', trên đường găng') : ''}`);
        el.title = when + (ro ? '' : loc(' · kéo để dời, kéo mép để đổi độ dài; ←/→ dời, Shift+←/→ đổi ngày kết thúc, Alt+←/→ đổi ngày bắt đầu'));
        if (!b.milestone) h('span', 'tl-text', el, b.title || '');
        el.addEventListener('keydown', (e) => barKey(e, b));
        if (ro) {
          el.addEventListener('click', () => opts.open(b.id));
          continue;
        }
        el.setAttribute('aria-keyshortcuts', 'ArrowLeft ArrowRight Shift+ArrowLeft Shift+ArrowRight Alt+ArrowLeft Alt+ArrowRight');
        el.addEventListener('pointerdown', (e) => startDrag(e, b, el, 'move'));
        if (!b.milestone) for (const mode of ['start', 'end']) {
          const grip = h('span', 'tl-grip tl-grip-' + mode, el);
          grip.setAttribute('aria-hidden', 'true');
          grip.addEventListener('pointerdown', (e) => startDrag(e, b, el, mode));
        }
      }
      if (!l.bars.length) h('p', 'tl-empty', body, loc(`Chưa có {0} nào có ngày.`, (opts.noun || loc('việc')).toLocaleLowerCase('vi')));
      note.textContent = l.unscheduled.length ? loc(`{0} {1} chưa có ngày không hiện trên dòng thời gian.`, l.unscheduled.length, (opts.noun || loc('việc')).toLocaleLowerCase('vi')) : '';
      note.hidden = !l.unscheduled.length;
      if (scrolled) scroll.scrollLeft = sx, scroll.scrollTop = sy;
      else scroll.scrollLeft = Math.max(0, l.today - 120), scrolled = true;
      todayBtn.onclick = () => { scroll.scrollLeft = Math.max(0, l.today - 120); };
      if (focused) scroll.querySelector(`[data-bar="${CSS.escape(focused)}"]`)?.focus();
    }
    return { render, root };
  }

  window.Timeline = { ZOOMS, ZOOM_NAMES, dayNum, ymd, addDays, isoWeekday, nextDate, layout, ticks, dragDates, deltaDays, criticalPath, links, mount };
})();
