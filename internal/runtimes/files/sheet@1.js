// Artifold Sheet runtime: renders and edits the live sheet in <div id="sheet"> over _rt/live@1.js (sync),
// _rt/sheet-engine@1.js (formulas) and _rt/sheet-edit@1.js (edit ops).
(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const SELF = document.currentScript?.src || '', DIR = /^(.*\/)sheet@1\.js(?:[?#].*)?$/.exec(SELF)?.[1];
  const EMBEDDED = /^#embed(&|$)/.test(globalThis.location?.hash || '');
  const ROW_H = 24, COL_W = 100, HEAD_H = 24, ROWHEAD_W = 48, OVER = 4, MAX_SIZE = 2000, ADD_ROWS = 50, ADD_H = 52;
  const PEER_TTL = 30000, TAG_MS = 3000, PAD = 12, UNDO_MAX = 100, HOLD_MS = 500, ECHO_MS = 2000;
  const FIND_FILES = ['text-marks@1.js', 'text-find@1.js', 'sheet-find@1.js'], FIND_AHEAD_MS = 10 * 60000;
  const HEX = /^#[0-9a-fA-F]{6}$/, ALIGNS = new Set(['left', 'center', 'right']), ID = /^[A-Za-z0-9_.~:@+-]{1,40}$/;
  const chartParam = (hash) => {
    try {
      const v = decodeURIComponent(/&chart=([^&]*)/.exec(hash)?.[1] || '');
      return ID.test(v) ? v : null;
    } catch {
      return null;
    }
  };
  const CHART_ONLY = EMBEDDED ? chartParam(globalThis.location.hash) : null;
  // Characters after which a click in the grid inserts a reference into the formula being typed.
  const REF_AFTER = new Set(['=', '+', '-', '*', '/', '^', '&', '(', ',', ';', '<', '>', ':']);
  const E = window.SheetEngine, X = window.SheetEdit;

  const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);
  const own = (o, k) => (isObj(o) && Object.hasOwn(o, k) ? o[k] : undefined);
  const str = (v) => (typeof v === 'string' ? v : '');

  // ---- pure parts (node-tested) ----

  // Pixel offset of each entry's start, plus the total at the end.
  function offsets(ids, sizeOf, def) {
    const off = new Float64Array(ids.length + 1);
    for (let i = 0; i < ids.length; i++) {
      const s = sizeOf(ids[i]);
      off[i + 1] = off[i] + (Number.isFinite(s) && s >= 1 && s <= MAX_SIZE ? s : def);
    }
    return off;
  }

  // Index of the entry covering px, clamped to the axis; -1 when empty.
  function indexAt(off, px) {
    const n = off.length - 1;
    if (n < 1) return -1;
    let lo = 0, hi = n - 1;
    while (lo < hi) {
      const mid = (lo + hi + 1) >> 1;
      if (off[mid] <= px) lo = mid;
      else hi = mid - 1;
    }
    return lo;
  }

  // Inclusive [first, last] entries touching [start, start+len), widened by `over`.
  function span(off, start, len, over) {
    const n = off.length - 1;
    if (n < 1) return null;
    return [Math.max(0, indexAt(off, start) - over), Math.min(n - 1, indexAt(off, start + Math.max(0, len - 1)) + over)];
  }

  // Scroll position as (first visible id, offset into it), so inserts above keep the view still.
  function anchor(ids, off, scroll) {
    const i = indexAt(off, scroll);
    return i < 0 ? null : { id: ids[i], delta: scroll - off[i] };
  }
  function restore(a, ids, off, fallback) {
    const i = a ? ids.indexOf(a.id) : -1;
    return i < 0 ? fallback : off[i] + a.delta;
  }

  function display(v, cell) {
    if (!v || v.k === 'empty') return { text: '', kind: '' };
    return { text: E.format(v, own(cell, 'fmt')), kind: v.k };
  }

  // Formula bar text of a stored input: formulas in A1 form, numbers with a decimal comma.
  function barText(g, tab, input) {
    if (typeof input === 'number') return E.fmtGeneral(input);
    if (typeof input === 'boolean') return input ? 'TRUE' : 'FALSE';
    if (typeof input !== 'string') return '';
    return input.startsWith('=') ? E.toA1Form(g, tab, input) : input;
  }

  function rangeLabel(r1, c1, r2, c2) {
    const a = E.colName(Math.min(c1, c2)) + Math.min(r1, r2), b = E.colName(Math.max(c1, c2)) + Math.max(r1, r2);
    return a === b ? a : a + ':' + b;
  }

  // Presence carries ids only (the server checks each against its id pattern).
  const selOut = (s) => (s ? [s.tab, s.r1, s.c1, s.r2, s.c2] : null);
  function selIn(a) {
    if (!Array.isArray(a) || a.length !== 5 || !a.every((x) => typeof x === 'string' && ID.test(x))) return null;
    return { tab: a[0], r1: a[1], c1: a[2], r2: a[3], c2: a[4] };
  }

  // Only validated values reach style properties.
  function cellStyle(c) {
    const s = {};
    if (own(c, 'b') === true) s.fontWeight = '650';
    if (own(c, 'i') === true) s.fontStyle = 'italic';
    if (HEX.test(own(c, 'color'))) s.color = c.color;
    if (HEX.test(own(c, 'bg'))) s.background = c.bg;
    if (ALIGNS.has(own(c, 'align'))) s.textAlign = c.align;
    return s;
  }

  function readable(st) {
    if (st.background && !st.color) {
      const [r, g, b] = [1, 3, 5].map((i) => parseInt(st.background.slice(i, i + 2), 16));
      return { ...st, color: 0.299 * r + 0.587 * g + 0.114 * b < 115 ? '#ffffff' : '#2b2622' };
    }
    const lift = st.color && !st.background && globalThis.CSS?.supports?.('color', 'oklch(from #000 max(l, .5) c h)');
    return lift ? { ...st, color: `oklch(from ${st.color} max(l, var(--tp-min-l)) c h)` } : st;
  }

  const cellOf = (row, colId) => {
    const c = own(row, colId);
    return isObj(c) ? c : null;
  };

  // True unless every ref is a cell edit of a row that keeps its place and height.
  function structural(refs, before, after) {
    for (const { coll, id } of refs) {
      if (coll !== 'rows') return true;
      const a = own(own(before, 'rows'), id), b = own(own(after, 'rows'), id);
      if (!isObj(a) || !isObj(b)) return true;
      for (const k of ['tab', 'at', 'h', 'gone']) if (own(a, k) !== own(b, k)) return true;
    }
    return false;
  }

  // Recalc reads the merged view, so refs (incl. own pending edits) go in as sets of the current state.
  const recalcOps = (refs, st) => refs.map(({ coll, id }) => {
    const d = own(own(st, coll), id);
    return d === undefined ? { op: 'delete', coll, id } : { op: 'set', coll, id, data: d };
  });

  // Overflow of left-aligned text into the empty cells to its right; '####' for numbers too wide (as Excel).
  // cells: [{text, kind, align, w}] of one row; measure(text, i) gives the text width. Returns [{text, w}].
  function fitRow(cells, measure) {
    return cells.map((c, i) => {
      const room = c.w - PAD;
      if (!c.text || measure(c.text, i) <= room) return { text: c.text, w: c.w };
      if (c.kind === 'num') return { text: '#'.repeat(Math.max(1, Math.floor(room / measure('#', i)))), w: c.w };
      if (c.kind !== 'str' || (c.align && c.align !== 'left')) return { text: c.text, w: c.w };
      let w = c.w;
      for (let j = i + 1; j < cells.length && !cells[j].text && measure(c.text, i) > w - PAD; j++) w += cells[j].w;
      return { text: c.text, w };
    });
  }

  // Rows of a pasted HTML table (Excel, Sheets); null when there is none.
  function htmlRows(html, parse) {
    const rows = [...parse(html).querySelectorAll('tr')].map((tr) => [...tr.cells].map((td) => td.textContent));
    return rows.length ? rows : null;
  }

  // Cell menu as [key, label] ('' is a separator); touch adds what a phone has no keys for.
  function menuSpec(nr, nc, { touch, clip } = {}) {
    const clipItems = touch ? [['copy', loc('Sao chép')], ['cut', loc('Cắt')], ...(clip ? [['paste', loc('Dán')]] : []), ['']] : [];
    return [
      ...clipItems,
      ['rowsAbove', loc(`Chèn {0} dòng phía trên`, nr)], ['rowsBelow', loc(`Chèn {0} dòng phía dưới`, nr)],
      ['colsLeft', loc(`Chèn {0} cột bên trái`, nc)], ['colsRight', loc(`Chèn {0} cột bên phải`, nc)], [''],
      ['delRows', loc(`Xoá {0} dòng`, nr)], ['delCols', loc(`Xoá {0} cột`, nc)], ['clear', loc('Xoá nội dung')],
      ...(touch ? [[''], ['format', loc('Định dạng…')]] : []),
    ];
  }

  // Selection at the start of a handle drag: the far corner moves, the opposite one stays.
  const handleSel = (b, which) => (which === 'start' ? { r1: b.b, c1: b.r, r2: b.t, c2: b.l } : { r1: b.t, c1: b.l, r2: b.b, c2: b.r });

  // Box of the visual viewport when the on-screen keyboard shrinks it (not when pinch-zoomed); null otherwise.
  function vvBox(vv, innerH) {
    if (!vv || Math.abs(vv.scale - 1) > 0.01 || (vv.offsetTop === 0 && vv.height >= innerH - 1)) return null;
    return { top: vv.offsetTop, height: vv.height };
  }

  const refsOf = (ops) => {
    const seen = new Set();
    return ops.filter((o) => !seen.has(o.coll + '\n' + o.id) && seen.add(o.coll + '\n' + o.id)).map((o) => ({ coll: o.coll, id: o.id }));
  };

  function h(tag, cls, parent) {
    const n = document.createElement(tag);
    if (cls) n.className = cls;
    if (parent) parent.append(n);
    return n;
  }
  const px = (n) => n + 'px';
  function button(parent, text, title, cls = 'sh-tb') {
    const b = h('button', cls, parent);
    b.type = 'button';
    b.textContent = text;
    if (title) b.title = title, b.setAttribute('aria-label', title);
    return b;
  }

  function more(parent, label) {
    const opener = button(parent, label, '', 'sh-tb sh-open');
    window.Live.icon(opener, 'down');
    return window.Live.flyout(opener, parent, 'sh-fly');
  }

  function loadScript(file) {
    return new Promise((ok, fail) => {
      const s = document.createElement('script');
      s.src = DIR + file;
      s.onload = ok;
      s.onerror = () => { s.remove(); fail(new Error(file)); };
      document.head.append(s);
    });
  }

  // ---- UI ----
  function init() {
    const root = document.getElementById('sheet');
    if (!root) return;
    if (CHART_ONLY) root.classList.add('sh-chart-only');
    // Defer scripts run in order, so a missing global means the shell left a script out.
    if (!window.Live || !E || !X) {
      root.textContent = loc('Thiếu _rt/live@1.js, _rt/sheet-engine@1.js hoặc _rt/sheet-edit@1.js');
      return;
    }
    // Top-level only (a frame ignores it): reach under a notch, and no iOS zoom on focusing the 13 px editor.
    const vp = document.querySelector('meta[name=viewport]');
    if (vp && !/maximum-scale/.test(vp.content)) vp.content += ', viewport-fit=cover, maximum-scale=1';
    root.classList.add('sh-on');
    root.setAttribute('aria-label', loc('Bảng tính'));
    root.replaceChildren();

    // Toolbar (editors), then one row: address, formula, connection state and who is online.
    const tools = h('div', 'sh-tools', root);
    const bar = h('div', 'sh-bar', root), addrEl = h('div', 'sh-addr', bar), fxEl = h('div', 'sh-fx', bar);
    fxEl.textContent = 'fx';
    const barEl = h('textarea', 'sh-input', bar), side = h('div', 'sh-side', bar);
    barEl.rows = 1;
    barEl.spellcheck = false;
    barEl.setAttribute('aria-label', loc('Nội dung ô'));
    const statusEl = h('div', 'sh-status', side), roEl = h('div', 'sh-status sh-ro', side), people = h('div', 'sh-people', side);
    const findBtn = window.Live.icon(button(side, '', loc('Tìm trong bảng tính (Ctrl+F)')), 'search');
    roEl.textContent = loc('Chỉ xem');
    roEl.hidden = statusEl.hidden = true;
    const scroller = h('div', 'sh-scroll', root);
    scroller.setAttribute('aria-label', loc('Lưới ô'));
    const space = h('div', 'sh-space', scroller), colHead = h('div', 'sh-colhead', space), corner = h('div', 'sh-corner', colHead);
    const rowHead = h('div', 'sh-rowhead', space), cells = h('div', 'sh-cells', space);
    const peerLayer = h('div', 'sh-peers', cells), selEl = h('div', 'sh-sel', cells);
    // One textarea, always focused at the active cell, so typing and IME composition start an edit in place.
    // It sits above the sticky headers, so a frozen-row cell can be edited too.
    const ed = h('textarea', 'sh-ed', space);
    ed.rows = 1;
    ed.spellcheck = false;
    ed.setAttribute('aria-label', loc('Sửa ô'));
    // Phone keyboards would capitalise or "correct" data and formulas.
    for (const n of [ed, barEl]) for (const a of ['autocapitalize', 'autocorrect', 'autocomplete']) n.setAttribute(a, 'off');
    // Touch handles to extend the selection (44 px targets around a small knob).
    const handles = ['start', 'end'].map((w) => {
      const n = h('div', 'sh-hd', cells);
      n.dataset.h = w;
      n.hidden = true;
      return n;
    });
    const guide = h('div', 'sh-guide', space);
    const moreBtn = h('button', 'sh-more', cells);
    moreBtn.type = 'button';
    moreBtn.textContent = loc('Thêm 50 dòng');
    const emptyEl = h('div', 'sh-empty', scroller);
    const tabsEl = h('div', 'sh-tabs', root);
    const toastEl = h('div', 'sh-toast', root);
    toastEl.setAttribute('role', 'status');
    const menuEl = h('div', 'sh-menu', root);
    menuEl.setAttribute('role', 'menu');
    selEl.hidden = moreBtn.hidden = emptyEl.hidden = toastEl.hidden = guide.hidden = menuEl.hidden = true;

    let state = {}, grid = E.loadGrid({}), data = grid, ext = null, liveTok = null, recalc = null, me = null, tab = null, sel = null, frame = 0, idN = 0, ready = false, thumb = false;
    let rowIds = [], colIds = [], rowOff = offsets([], null, ROW_H), colOff = offsets([], null, COL_W), frozenH = 0;
    let edit = null, clip = null, drag = null, findUI = null;
    // touchUI: the last pointer was touch or pen (handles, long-press menu, keyboard only on tap-to-edit).
    let touchUI = matchMedia('(pointer:coarse)').matches, skipClick = false, press = null;
    const undoSt = [], redoSt = [];
    const cellNodes = new Map(), frozenNodes = new Map(), rowNodes = new Map(), colNodes = new Map(), peers = new Map();
    const tabView = new Map(); // tabId -> {sel, rowA, colA} when switching tabs
    const perf = { renders: 0, last: 0, samples: [], apply: [] };
    const canEdit = () => Boolean(me?.canEdit) && !ext?.viewing();

    let toastTimer = 0;
    function toast(msg, ms = 4000) {
      toastEl.textContent = msg.charAt(0).toUpperCase() + msg.slice(1); // engine messages start lower-case
      toastEl.hidden = false;
      clearTimeout(toastTimer);
      toastTimer = setTimeout(() => { toastEl.hidden = true; }, ms);
    }

    // ---- layout ----
    const rowsOf = () => own(state, 'rows');
    const sizeIn = (coll, field) => (id) => own(own(own(state, coll), id), field);

    // Rebuilds tabs and axes; the first visible row/column and the selection stay on the same ids.
    function rebuild() {
      const rowA = anchor(rowIds, rowOff, scroller.scrollTop), colA = anchor(colIds, colOff, scroller.scrollLeft);
      const was = JSON.stringify(selOut(sel));
      data = E.loadGrid(state);
      grid = ext?.view(data) || data;
      if (edit && !edit.orphan && !grid.rows.has(edit.tab)) {
        // The text floats in a read-only box so it can still be copied.
        Object.assign(edit, { dead: true, orphan: true });
        ed.classList.add('sh-orphan');
        toast(loc('Trang tính đang sửa vừa bị xoá — nội dung chưa lưu vẫn còn để bạn sao chép (Esc để đóng)'), 8000);
      }
      if (tab && !grid.rows.has(tab)) {
        if (ready && !edit?.orphan) toast(loc('Trang tính bạn đang xem vừa bị xoá'));
        tab = null;
      }
      const switched = !tab;
      if (!tab) tab = grid.tabs[0]?.id ?? null;
      layout();
      if (switched) restoreTab();
      else {
        scroller.scrollTop = restore(rowA, rowIds, rowOff, scroller.scrollTop);
        scroller.scrollLeft = restore(colA, colIds, colOff, scroller.scrollLeft);
        fixSel();
      }
      paintTabs();
      paintHead();
      render();
      // Others see where this selection went when its rows or columns moved or went away.
      if (JSON.stringify(selOut(sel)) !== was) sendPresence();
    }

    function layout() {
      const t = grid.tabs.find((x) => x.id === tab);
      rowIds = tab ? grid.rows.get(tab).ids : [];
      colIds = tab ? grid.cols.get(tab).ids : [];
      rowOff = offsets(rowIds, sizeIn('rows', 'h'), ROW_H);
      colOff = offsets(colIds, sizeIn('cols', 'w'), COL_W);
      frozenH = t?.frozen && rowIds.length ? rowOff[1] : 0;
      const W = colOff[colIds.length], H = rowOff[rowIds.length], edits = canEdit() && Boolean(tab);
      space.style.width = px(ROWHEAD_W + W);
      space.style.height = px(HEAD_H + H + (edits ? ADD_H : 0));
      colHead.style.height = corner.style.height = px(HEAD_H + frozenH);
      rowHead.style.height = px(Math.max(0, H - frozenH));
      cells.style.width = px(W);
      cells.style.height = px(H);
      moreBtn.hidden = !edits;
      moreBtn.style.top = px(H + 10);
      emptyEl.hidden = !ready || Boolean(tab);
      emptyEl.textContent = loc('Bảng tính chưa có trang tính nào');
      space.hidden = !tab;
      tools.hidden = !canEdit();
      barEl.readOnly = !canEdit();
      ed.readOnly = !canEdit() || Boolean(edit?.orphan);
      for (const m of [cellNodes, frozenNodes, rowNodes, colNodes]) {
        for (const n of m.values()) n.remove();
        m.clear();
      }
    }

    function saveTab() {
      if (tab) tabView.set(tab, { sel, rowA: anchor(rowIds, rowOff, scroller.scrollTop), colA: anchor(colIds, colOff, scroller.scrollLeft) });
    }
    function restoreTab() {
      const v = tabView.get(tab);
      scroller.scrollTop = restore(v?.rowA, rowIds, rowOff, 0);
      scroller.scrollLeft = restore(v?.colA, colIds, colOff, 0);
      sel = v?.sel || null;
      if (!sel && rowIds.length && colIds.length) sel = { tab, r1: rowIds[0], c1: colIds[0], r2: rowIds[0], c2: colIds[0] };
      fixSel();
    }
    function switchTab(id) {
      if (id === tab || !commit(0, 0)) return;
      saveTab();
      tab = id;
      layout();
      restoreTab();
      paintTabs();
      paintHead();
      render();
      sendPresence();
    }

    // ---- selection ----
    let selIdx = { r1: 0, c1: 0, r2: 0, c2: 0 }; // last known indices, for when the selected ids go away
    const rankOf = (ax, id) => (ax?.rank.get(id) || 0) - 1;
    function fixSel() {
      if (!tab || !rowIds.length || !colIds.length) {
        sel = null;
        return;
      }
      const ra = grid.rows.get(tab), ca = grid.cols.get(tab), at = (ids, i) => ids[Math.min(Math.max(i, 0), ids.length - 1)];
      const s = sel?.tab === tab ? sel : null, idx = {};
      for (const [k, ax, ids] of [['r1', ra, rowIds], ['c1', ca, colIds], ['r2', ra, rowIds], ['c2', ca, colIds]]) {
        const i = s ? rankOf(ax, s[k]) : -1;
        idx[k] = Math.min(i >= 0 ? i : selIdx[k], ids.length - 1);
      }
      selIdx = idx;
      sel = { tab, r1: at(rowIds, idx.r1), c1: at(colIds, idx.c1), r2: at(rowIds, idx.r2), c2: at(colIds, idx.c2) };
    }
    // still: no scrolling (a handle drag; revealing would move the cells under a still finger).
    function setSel(idx, still) {
      if (!tab || !rowIds.length || !colIds.length) return;
      const cr = (i) => Math.min(Math.max(i, 0), rowIds.length - 1), cc = (i) => Math.min(Math.max(i, 0), colIds.length - 1);
      selIdx = { r1: cr(idx.r1), c1: cc(idx.c1), r2: cr(idx.r2), c2: cc(idx.c2) };
      sel = { tab, r1: rowIds[selIdx.r1], c1: colIds[selIdx.c1], r2: rowIds[selIdx.r2], c2: colIds[selIdx.c2] };
      if (!still) reveal(selIdx.r2, selIdx.c2);
      paintHead();
      render();
      sendPresence();
    }
    const select = (ri, ci) => setSel({ r1: ri, c1: ci, r2: ri, c2: ci });
    // Scrolls a cell into the part of the viewport not covered by the sticky headers (and the frozen row).
    function reveal(ri, ci) {
      const vh = scroller.clientHeight - HEAD_H, vw = scroller.clientWidth - ROWHEAD_W;
      if (!(frozenH && ri === 0)) {
        const y0 = rowOff[ri], y1 = rowOff[ri + 1], top = scroller.scrollTop + frozenH;
        if (y0 < top) scroller.scrollTop = y0 - frozenH;
        else if (y1 > scroller.scrollTop + vh) scroller.scrollTop = y1 - vh;
      }
      const x0 = colOff[ci], x1 = colOff[ci + 1];
      if (x0 < scroller.scrollLeft) scroller.scrollLeft = x0;
      else if (x1 > scroller.scrollLeft + vw) scroller.scrollLeft = x1 - vw;
    }
    function sendPresence() {
      live?.presence({ cursor: null, selection: sel ? selOut(sel) : [] });
    }
    const curBox = () => X.box(selIdx);

    // ---- painting ----
    let tbState = null;
    function paintHead() {
      if (!sel) {
        addrEl.textContent = '';
        if (!edit) barEl.value = '';
        return;
      }
      addrEl.textContent = rangeLabel(selIdx.r1 + 1, selIdx.c1 + 1, selIdx.r2 + 1, selIdx.c2 + 1);
      const cell = cellOf(own(rowsOf(), sel.r1), sel.c1);
      if (!edit) barEl.value = barText(data, tab, own(cell, 'in'));
      tbState?.(cell);
    }

    function paintTabs() {
      tabsEl.replaceChildren();
      for (const t of grid.tabs) {
        const b = button(tabsEl, t.name, '', 'sh-tab');
        b.setAttribute('aria-pressed', String(t.id === tab));
        b.addEventListener('click', () => switchTab(t.id));
        if (!canEdit()) continue;
        b.addEventListener('dblclick', () => renameTab(t.id, b));
        const menu = (x, y) => {
          switchTab(t.id);
          openMenu(x, y, [
            [loc('Đổi tên'), () => renameTab(t.id, [...tabsEl.children].find((n) => n.textContent === t.name))],
            [loc('Chuyển sang trái'), () => act(X.moveTabOps(ctx(), t.id, -1), { undo: true })],
            [loc('Chuyển sang phải'), () => act(X.moveTabOps(ctx(), t.id, 1), { undo: true })],
            [loc('Xoá trang tính'), () => deleteTab(t.id)],
          ]);
        };
        b.addEventListener('contextmenu', (e) => {
          e.preventDefault();
          if (e.pointerType === 'mouse' || !touchUI) menu(e.clientX, e.clientY);
        });
        b.addEventListener('pointerdown', (e) => { if (e.pointerType !== 'mouse') hold(e, () => menu(e.clientX, e.clientY)); });
      }
      if (canEdit() && grid.tabs.length) button(tabsEl, '+', loc('Thêm trang tính'), 'sh-tab sh-addtab').addEventListener('click', addTab);
      tabsEl.hidden = !grid.tabs.length;
    }

    function schedule() {
      if (!frame) frame = requestAnimationFrame(() => { frame = 0; render(); });
    }

    // Text widths for overflow and '####', measured once per font and text.
    const mctx = document.createElement('canvas').getContext?.('2d');
    const widths = new Map();
    let family = '';
    function measure(text, font) {
      if (!mctx) return text.length * 7;
      const k = font + '\n' + text;
      let w = widths.get(k);
      if (w === undefined) {
        if (widths.size > 20000) widths.clear();
        family ||= getComputedStyle(root).fontFamily;
        mctx.font = font + ' 13px ' + family;
        widths.set(k, w = mctx.measureText(text).width);
      }
      return w;
    }

    // Puts a node in place and updates only what changed since the last paint.
    function paintCell(n, x, y, w, hh, d, st, wide) {
      const sig = `${x},${y},${w},${hh}|${d.kind}|${d.text}|${wide}|${st.fontWeight || ''}${st.fontStyle || ''}${st.color || ''}${st.background || ''}${st.textAlign || ''}`;
      if (n.sig === sig) return;
      n.sig = sig;
      n.style.cssText = '';
      Object.assign(n.style, { left: px(x), top: px(y), width: px(w), height: px(hh), lineHeight: px(hh - 1) }, st);
      n.className = 'sh-c' + (d.kind ? ' sh-' + d.kind : '') + (wide ? ' sh-wide' : '');
      n.textContent = d.text;
    }

    // One row's cells for columns c0..c1, fitted (overflow and ####).
    function rowCells(rowId, c0, c1) {
      const row = own(rowsOf(), rowId), list = [];
      for (let c = c0; c <= c1; c++) {
        const cell = cellOf(row, colIds[c]), d = display(recalc?.values.get(E.cellKey(tab, rowId, colIds[c])), cell), st = readable({ ...cellStyle(cell), ...ext?.style(tab, rowId, colIds[c], cell) });
        list.push({ ...d, st, align: st.textAlign, w: colOff[c + 1] - colOff[c], font: `${st.fontStyle || ''} ${st.fontWeight || ''}` });
      }
      const fit = fitRow(list, (text, i) => measure(text, list[i].font));
      return list.map((d, i) => ({ d: { kind: d.kind, text: fit[i].text }, st: d.st, w: fit[i].w, wide: fit[i].w > d.w }));
    }

    const getter = (map, parent) => (k, cls) => {
      let n = map.get(k);
      if (!n) map.set(k, n = h('div', cls, parent));
      return n;
    };

    function render() {
      const t0 = performance.now();
      if (!tab || !rowIds.length || !colIds.length) {
        for (const m of [cellNodes, frozenNodes, rowNodes, colNodes]) {
          for (const n of m.values()) n.remove();
          m.clear();
        }
        selEl.hidden = true;
        peerLayer.replaceChildren();
        placeEditor();
        ext?.paint();
        return;
      }
      const top = scroller.scrollTop, left = scroller.scrollLeft;
      const rs = span(rowOff, top, scroller.clientHeight, OVER), cs = span(colOff, left, scroller.clientWidth, OVER);
      const ri0 = Math.max(rs[0], frozenH ? 1 : 0);
      const keepC = new Set(), keepF = new Set(), keepR = new Set(), keepH = new Set();
      const getC = getter(cellNodes, cells), getF = getter(frozenNodes, colHead);
      const getR = getter(rowNodes, rowHead), getH = getter(colNodes, colHead);
      const b = sel && !thumb ? curBox() : { t: -1, b: -1, l: -1, r: -1 };
      for (let c = cs[0]; c <= cs[1]; c++) {
        const id = colIds[c], n = getH(id, 'sh-ch');
        keepH.add(id);
        const sig = `${colOff[c]},${colOff[c + 1]},${c >= b.l && c <= b.r}`;
        if (n.sig !== sig) {
          n.sig = sig;
          Object.assign(n.style, { left: px(ROWHEAD_W + colOff[c]), width: px(colOff[c + 1] - colOff[c]) });
          n.textContent = E.colName(c + 1);
          n.dataset.c = c;
          h('span', 'sh-rz', n).dataset.c = c;
          n.classList.toggle('sh-hl', c >= b.l && c <= b.r);
        }
      }
      if (frozenH) {
        rowCells(rowIds[0], cs[0], cs[1]).forEach((x, i) => {
          const c = cs[0] + i, k = rowIds[0] + ' ' + colIds[c];
          keepF.add(k);
          paintCell(getF(k, 'sh-c'), ROWHEAD_W + colOff[c], HEAD_H, x.w, frozenH, x.d, x.st, x.wide);
        });
      }
      const rowNum = (i, y) => {
        const id = rowIds[i], n = getR(id, 'sh-rh');
        keepR.add(id);
        const sig = `${y},${rowOff[i + 1] - rowOff[i]},${i >= b.t && i <= b.b}`;
        if (n.sig !== sig) {
          n.sig = sig;
          Object.assign(n.style, { top: px(y), height: px(rowOff[i + 1] - rowOff[i]), lineHeight: px(rowOff[i + 1] - rowOff[i]) });
          n.textContent = String(i + 1);
          n.dataset.r = i;
          n.classList.toggle('sh-hl', i >= b.t && i <= b.b);
        }
      };
      for (let r = ri0; r <= rs[1]; r++) {
        rowNum(r, rowOff[r] - frozenH);
        rowCells(rowIds[r], cs[0], cs[1]).forEach((x, i) => {
          const c = cs[0] + i, k = rowIds[r] + ' ' + colIds[c];
          keepC.add(k);
          paintCell(getC(k, 'sh-c'), colOff[c], rowOff[r], x.w, rowOff[r + 1] - rowOff[r], x.d, x.st, x.wide);
        });
      }
      // The frozen row's number sits in the sticky corner.
      let fr = corner.firstChild;
      if (frozenH) {
        if (!fr) fr = h('div', 'sh-rh', corner);
        Object.assign(fr.style, { top: px(HEAD_H), height: px(frozenH), lineHeight: px(frozenH) });
        fr.textContent = '1';
        fr.dataset.r = 0;
        fr.classList.toggle('sh-hl', b.t === 0);
      } else fr?.remove();
      for (const [m, keep] of [[cellNodes, keepC], [frozenNodes, keepF], [rowNodes, keepR], [colNodes, keepH]]) {
        for (const [k, n] of m) {
          if (!keep.has(k)) {
            n.remove();
            m.delete(k);
          }
        }
      }
      selEl.hidden = !sel || thumb;
      if (!selEl.hidden) boxStyle(selEl, b.t, b.b, b.l, b.r);
      root.classList.toggle('sh-touch', touchUI);
      const showHd = touchUI && Boolean(sel) && canEdit() && !edit;
      handles.forEach((n, i) => {
        n.hidden = !showHd;
        if (showHd) Object.assign(n.style, { left: px(colOff[i ? b.r + 1 : b.l]), top: px(rowOff[i ? b.b + 1 : b.t]) });
      });
      paintPeers();
      placeEditor();
      ext?.paint();
      findUI?.painted();
      perf.renders++;
      perf.last = performance.now() - t0;
      if (perf.samples.length < 5000) perf.samples.push(perf.last);
    }

    function boxStyle(n, r0, r1, c0, c1) {
      Object.assign(n.style, { left: px(colOff[c0]), top: px(rowOff[r0]), width: px(colOff[c1 + 1] - colOff[c0]), height: px(rowOff[r1 + 1] - rowOff[r0]) });
    }

    // ---- presence ----
    const peerColor = (p) => (HEX.test(p.by?.color) ? p.by.color : '#7a6f63');
    const peerName = (p) => str(p.by?.name) || loc('Thành viên');
    function paintPeers() {
      peerLayer.replaceChildren();
      if (!tab) return;
      const ra = grid.rows.get(tab), ca = grid.cols.get(tab);
      for (const p of peers.values()) {
        const s = p.sel;
        if (!s || s.tab !== tab) continue;
        const r1 = rankOf(ra, s.r1), r2 = rankOf(ra, s.r2), c1 = rankOf(ca, s.c1), c2 = rankOf(ca, s.c2);
        if (r1 < 0 || r2 < 0 || c1 < 0 || c2 < 0) continue;
        const n = h('div', 'sh-peer', peerLayer);
        boxStyle(n, Math.min(r1, r2), Math.max(r1, r2), Math.min(c1, c2), Math.max(c1, c2));
        n.style.borderColor = peerColor(p);
        n.title = peerName(p);
        // The name shows for a moment after each move, then gets out of the way of the cells.
        if (Date.now() - p.moved > TAG_MS) continue;
        const tag = h('span', 'sh-tag', n);
        tag.style.background = peerColor(p);
        if (Math.min(r1, r2) === 0) tag.classList.add('sh-in'); // row 1's tag would hide under the sticky header
        tag.textContent = peerName(p);
      }
    }

    function paintPeople() {
      people.replaceChildren();
      const seen = new Set(), list = me ? [{ by: { name: me.name, color: me.color }, self: true }] : [];
      for (const [client, p] of peers) {
        const key = p.by?.id ? 'u' + p.by.id : client;
        if (seen.has(key) || (me && p.by?.id && p.by.id === me.id)) continue;
        seen.add(key);
        list.push(p);
      }
      for (const p of list.slice(0, 6)) {
        const a = h('div', 'sh-avatar', people), name = peerName(p);
        a.style.background = peerColor(p);
        a.textContent = ([...name.trim()][0] || '?').toUpperCase();
        a.title = p.self ? name + loc(' (bạn)') : name;
      }
      if (list.length > 6) h('div', 'sh-avatar sh-more-av', people).textContent = '+' + (list.length - 6);
    }

    function onPresence(p) {
      if (p.gone) peers.delete(p.client);
      else {
        const prev = peers.get(p.client), s = selIn(p.selection);
        const moved = !prev || JSON.stringify(selOut(prev.sel)) !== JSON.stringify(selOut(s)) ? Date.now() : prev.moved;
        peers.set(p.client, { by: p.by, sel: s, t: Date.now(), moved });
        setTimeout(paintPeers, TAG_MS + 50);
      }
      paintPeers();
      paintPeople();
    }
    // A presence may arrive after its client's gone, so silent peers expire.
    setInterval(() => {
      let n = 0;
      for (const [client, p] of peers) if (Date.now() - p.t > PEER_TTL) peers.delete(client), n++;
      if (n) {
        paintPeers();
        paintPeople();
      }
    }, 5000);
    // TODAY() and NOW() move on without any edit.
    setInterval(() => {
      if (recalc?.update(state, [], new Date()).size) {
        paintHead();
        schedule();
      }
    }, 60000);

    // ---- sync ----
    function setStatus(text) {
      statusEl.textContent = text;
      statusEl.hidden = !text;
      statusEl.classList.toggle('sh-lost', text !== '' && text !== loc('Đang kết nối…'));
    }

    function changed(next, refs) {
      const t0 = performance.now(), prev = state;
      state = next;
      if (!recalc) recalc = new E.Recalc(state);
      else recalc.update(state, recalcOps(refs, state));
      if (structural(refs, prev, state)) rebuild();
      else {
        paintHead();
        schedule();
      }
      if (perf.apply.length < 5000) perf.apply.push(performance.now() - t0);
      findUI?.changed();
    }

    function onHello(h0, st) {
      thumb = Boolean(h0.final);
      me = live.me;
      liveTok = h0.liveToken || liveTok;
      state = st;
      recalc = new E.Recalc(state);
      ready = true;
      peers.clear();
      roEl.hidden = canEdit();
      roEl.textContent = me?.locked ? loc('Đã chốt') : loc('Chỉ xem');
      rebuild();
      findUI?.changed();
      paintPeople();
      sendPresence();
      if (!canEdit()) lostRights();
      // Thumbnail render: the grid only, no selection; the bar holds status, badge and people.
      if (thumb) tools.hidden = bar.hidden = true;
    }

    // Read-only from now on; text being typed stays on screen (selectable) but is never sent.
    function lostRights() {
      undoSt.length = redoSt.length = 0;
      if (edit) {
        edit.dead = true;
        if (!me?.locked) toast(loc('Bạn không còn quyền sửa — nội dung đang gõ vẫn còn để bạn sao chép (Esc để đóng)'), 8000);
      }
    }

    const live = window.Live.connect({
      readOnly: EMBEDDED,
      onHello,
      onBatch: (ops, st, refs) => (ready ? changed(st, refs) : null),
      onSettle: (refs, st) => (ready ? changed(st, refs) : null),
      onPresence,
      onStatus: setStatus,
      onNotice: toast,
      onGone: () => {
        me = live.me;
        roEl.hidden = canEdit();
        layout();
        paintTabs();
        render();
        lostRights();
      },
    });

    // ---- sending ----
    function newId() {
      let id;
      [id, idN] = X.freshId(state, me.client, idN);
      return id;
    }
    const ctx = () => ({ state, grid, id: newId });

    const holds = (o) => Object.entries(o.fields).every(([k, v]) => X.same(live.state[o.coll]?.[o.id]?.[k] ?? null, v));
    async function landedAfterAll(ops) {
      const was = ops.map((o) => live.state[o.coll]?.[o.id]), until = Date.now() + ECHO_MS;
      while (canEdit() && Date.now() < until && ops.some((o, i) => !holds(o) && live.state[o.coll]?.[o.id] === was[i])) await new Promise((ok) => setTimeout(ok, 50));
      return new Set(ops.filter(holds).map((o) => o.id));
    }

    // One user action: limits checked, undo recorded, every chunk queued at once, applied on screen once.
    async function act(ops, { undo = true, unit = loc('bản ghi'), lostOut } = {}) {
      if (!ops.length) return true;
      if (!canEdit()) {
        toast(loc('Bạn chỉ có quyền xem'));
        return false;
      }
      const locked = ext?.refuse?.(ops);
      if (locked) {
        toast(locked);
        return false;
      }
      const bad = X.check(state, ops);
      if (bad) {
        toast(bad);
        return false;
      }
      const entry = undo ? { ...X.record(state, ops), tab, sel: { ...selIdx } } : null;
      if (entry) {
        undoSt.push(entry);
        if (undoSt.length > UNDO_MAX) undoSt.shift();
        redoSt.length = 0;
      }
      // With unit 'dòng' only row records count, so new columns don't inflate the figure.
      const counts = (o) => unit !== loc('dòng') || o.coll === 'rows';
      const parts = X.chunks(ops), total = ops.filter(counts).length;
      let saved = 0;
      const sends = parts.map((p) => live.send(p).then((r) => {
        const bad = new Set([...r.refused, ...r.skipped]);
        saved += p.filter((o) => counts(o) && !bad.has(o.id)).length;
        if (parts.length > 1) toast(loc(`Đang lưu… {0}/{1} {2}`, saved, total, unit), 20000);
        return r;
      }));
      changed(live.state, refsOf(ops));
      const results = await Promise.all(sends);
      const refused = new Set(results.flatMap((r) => r.refused)), guarded = ops.filter((o) => o.if_seq != null && refused.has(o.id));
      const landed = guarded.length ? await landedAfterAll(guarded) : new Set(), lost = results.flatMap((r) => [...r.refused, ...r.skipped]).filter((id) => !landed.has(id));
      saved += landed.size;
      lostOut?.push(...lost);
      if (entry && lost.length) entry.changes = X.forget(entry, lost).changes;
      const err = results.find((r) => r.error)?.error;
      if (parts.length > 1) {
        toast(lost.length ? loc(`Đã lưu {0}/{1} {2}; {3} không lưu được{4}`, saved, total, unit, total - saved || lost.length, err ? ': ' + err : '') : loc(`Đã lưu {0} {1}`, total, unit), lost.length ? 10000 : 3000);
      }
      return !lost.length;
    }
    // Builds ops (a thrown edit error becomes a toast) and sends them.
    function run(build, opts) {
      let ops;
      try {
        ops = build();
      } catch (e) {
        toast(e.message);
        return null;
      }
      return act(ops, opts);
    }

    async function undoRedo(dir) {
      const from = dir === 'undo' ? undoSt : redoSt, to = dir === 'undo' ? redoSt : undoSt;
      if (!from.length || !canEdit() || !commit(0, 0)) return;
      const entry = from.pop();
      const { ops, skipped, note } = X.revert(entry, state, dir);
      to.push(entry);
      if (entry.tab !== tab && grid.rows.has(entry.tab)) switchTab(entry.tab);
      if (note || skipped) toast(note || loc(`{0} ô đã được người khác sửa sau bạn nên giữ nguyên`, skipped));
      if (entry.tab === tab) setSel(entry.sel);
      // The refused part of an undo (redo) stays where it was, to be tried again; the applied part moves on.
      const lost = [];
      if (!(await act(ops, { undo: false, lostOut: lost })) && to.includes(entry)) {
        // No lost ids means it was refused before sending (limits), so nothing was applied.
        const ids = new Set(lost), all = !lost.length;
        to.splice(to.indexOf(entry), 1, ...(all ? [] : [X.forget(entry, lost)]));
        from.push(all ? entry : { ...entry, changes: entry.changes.filter((c) => ids.has(c.id)) });
      }
    }

    // ---- cell editor ----
    function placeEditor() {
      const s = ed.style;
      if (edit?.orphan) {
        Object.assign(s, { left: px(scroller.scrollLeft + ROWHEAD_W + 8), top: px(scroller.scrollTop + HEAD_H + 8), width: '', height: '', minWidth: '', minHeight: '' });
        return;
      }
      const at = edit ? { r: rankOf(grid.rows.get(edit.tab), edit.row), c: rankOf(grid.cols.get(edit.tab), edit.col) } : sel ? { r: selIdx.r1, c: selIdx.c1 } : null;
      if (!at || (edit && edit.tab !== tab)) return;
      if (at.r < 0 || at.c < 0) {
        if (edit && !edit.lost) toast(loc('Ô đang sửa vừa bị người khác xoá — nội dung chưa lưu, hãy sao chép nếu cần'), 8000);
        if (edit) edit.lost = true;
        return;
      }
      const w = colOff[at.c + 1] - colOff[at.c], hh = rowOff[at.r + 1] - rowOff[at.r];
      const y = HEAD_H + (frozenH && at.r === 0 ? scroller.scrollTop : rowOff[at.r]);
      Object.assign(s, { left: px(ROWHEAD_W + colOff[at.c]), top: px(y), minWidth: px(w), minHeight: px(hh), width: px(w), height: px(hh) });
      if (edit) {
        s.width = px(Math.max(w, Math.min(ed.scrollWidth + 4, 600)));
        s.height = px(Math.max(hh, ed.scrollHeight));
      }
    }

    function startEdit(mode, text, focusBar) {
      if (!sel || !canEdit()) return;
      if (ed.inputMode === 'none') {
        ed.inputMode = '';
        // A tap-to-edit refocuses so the on-screen keyboard opens; typed keys (maybe an IME) keep their focus.
        if (mode === 'edit' && document.activeElement === ed) ed.blur();
      }
      const cur = barText(data, tab, own(cellOf(own(rowsOf(), sel.r1), sel.c1), 'in'));
      edit = { tab, row: sel.r1, col: sel.c1, mode, orig: cur, ref: null };
      // Re-assigning the same value would disturb an IME composition that just started.
      if (ed.value !== (text ?? cur)) ed.value = text ?? cur;
      barEl.value = ed.value;
      ed.classList.add('sh-editing');
      root.classList.add('sh-typing');
      schedule();
      reveal(selIdx.r1, selIdx.c1);
      placeEditor();
      if (focusBar) return;
      ed.focus({ preventScroll: true });
      if (text === undefined) ed.setSelectionRange(ed.value.length, ed.value.length);
    }

    function endEdit() {
      edit = null;
      ed.value = '';
      ed.classList.remove('sh-editing', 'sh-orphan');
      root.classList.remove('sh-typing');
      schedule();
      ed.readOnly = !canEdit();
      paintHead();
      placeEditor();
    }

    // Stores the edit (Enter/Tab/blur) and moves by dr/dc; false keeps the editor open (error or no rights).
    function commit(dr, dc) {
      if (!edit) return true;
      if (edit.dead) return false;
      const ra = grid.rows.get(edit.tab), ca = grid.cols.get(edit.tab), ri = rankOf(ra, edit.row), ci = rankOf(ca, edit.col);
      if (ri < 0 || ci < 0) {
        toast(loc('Ô này vừa bị người khác xoá — không lưu được; hãy sao chép nội dung rồi bấm Esc'), 8000);
        return false;
      }
      const text = ed.value !== edit.orig ? ed.value : null, tr = ri + dr, tc = ci + dc;
      const nr = ra.ids.length, nc = ca.ids.length;
      // Checked before the editor closes, so a refusal never loses the text; growing past the edge is optional.
      const build = (reach) => {
        if (text === null && !reach) return { ops: [] };
        try {
          const ops = X.inputOps(ctx(), edit.tab, ri, ci, text, reach);
          return { ops, err: X.check(state, ops) };
        } catch (e) {
          return { err: e.message };
        }
      };
      // Only a real edit grows the sheet past its edge; F2 + Enter with no change just stays.
      const past = (text !== null || edit.mode === 'enter') && (tr >= nr || tc >= nc);
      let r = build(past ? { ri: tr, ci: tc } : null), to = past ? [tr, tc] : [Math.min(tr, nr - 1), Math.min(tc, nc - 1)];
      if (r.err && past) r = build(null), to = [Math.min(tr, nr - 1), Math.min(tc, nc - 1)];
      if (r.err) {
        toast(r.err, 6000);
        return false;
      }
      const t = edit.tab;
      endEdit();
      if (r.ops.length) act(r.ops);
      if ((dr || dc) && t === tab) select(Math.max(0, to[0]), Math.max(0, to[1]));
      return true;
    }

    function cancel() {
      endEdit();
      focusGrid();
    }
    // Desktop keeps keys in the grid; on touch a focused editor means an open keyboard, so it goes away instead.
    // On touch the grid keeps focus with inputmode=none: hardware keys work, the on-screen keyboard stays closed.
    function focusGrid() {
      if (!touchUI) return ed.focus({ preventScroll: true });
      if (edit) return;
      const a = document.activeElement;
      if (a === barEl || (a === ed && ed.inputMode !== 'none')) a.blur(); // closes an open keyboard
      ed.inputMode = 'none';
      ed.focus({ preventScroll: true });
    }

    // A click while typing a formula after an operator inserts the clicked cell (drag makes a range).
    function refSpot() {
      const el = document.activeElement === barEl ? barEl : ed, v = el.value;
      if (!edit || edit.dead || !v.startsWith('=') || edit.tab !== tab) return null;
      const p = el.selectionStart;
      if (edit.ref && edit.ref.el === el && p === edit.ref.end) return el;
      const before = v.slice(0, p).trimEnd();
      return REF_AFTER.has(before[before.length - 1]) ? el : null;
    }
    function putRef(el, a, b) {
      const text = rangeLabel(a.ri + 1, a.ci + 1, b.ri + 1, b.ci + 1), r = edit.ref?.el === el ? edit.ref : { el, start: el.selectionStart };
      el.setRangeText(text, r.start, r.end ?? el.selectionEnd, 'end');
      edit.ref = { el, start: r.start, end: r.start + text.length };
      edit.mode = 'edit';
      (el === ed ? barEl : ed).value = el.value;
      placeEditor();
    }

    // ---- clipboard ----
    const shown = (rowId, colId) => display(recalc?.values.get(E.cellKey(tab, rowId, colId)), cellOf(own(rowsOf(), rowId), colId)).text;
    let cutting = false;
    function takeClip(cut) {
      const c = X.clipOf(ctx(), tab, curBox(), shown);
      clip = { ...c, cut: cut && canEdit() };
      return c.text;
    }
    function onCopy(e, cut) {
      if (edit || !sel) return;
      e.preventDefault();
      e.clipboardData.setData('text/plain', takeClip(cut || cutting));
      ed.value = '';
    }
    // Menu copy (touch): the Ctrl+C path through a copy command; the internal clip works even when the browser refuses.
    function copyCmd(cut) {
      if (!sel) return;
      const had = document.activeElement === ed;
      const im = ed.inputMode;
      ed.inputMode = 'none'; // no keyboard for this focus
      ed.value = ' ';
      ed.focus({ preventScroll: true });
      ed.select();
      cutting = cut;
      const ok = document.execCommand('copy');
      cutting = false;
      if (!ok) takeClip(cut);
      ed.value = '';
      ed.inputMode = im;
      if (!had) ed.blur();
      toast(ok ? loc('Đã sao chép') : loc('Đã sao chép để dán trong bảng tính này'));
    }
    function onPaste(e) {
      if (edit) return; // pasted into the text being edited
      e.preventDefault();
      if (!sel) return;
      if (!canEdit()) return toast(loc('Bạn chỉ có quyền xem'));
      const text = e.clipboardData.getData('text/plain'), html = e.clipboardData.getData('text/html');
      let c = null;
      if (clip && text === clip.text) c = clip;
      else if (text) c = X.textClip(E.parsePaste(text));
      else if (html) c = X.textClip(htmlRows(html, (s) => new DOMParser().parseFromString(s, 'text/html')) || []);
      if (c) pasteClip(c);
    }
    function pasteClip(c) {
      const b = curBox();
      run(() => {
        let ops = X.pasteOps(ctx(), tab, b, c);
        if (c.cut && grid.rows.has(c.tab)) {
          // Moved cells leave their old place, except where the paste just wrote.
          const st = window.Live.applyOps(state, ops).state, g = E.loadGrid(st), H = c.cells.length, W = c.cells[0]?.length || 0;
          const inDest = (r, col) => c.tab === tab && r >= b.t && r < b.t + H && col >= b.l && col < b.l + W;
          ops = X.order([...ops, ...X.clearOps({ state: st, grid: g }, c.tab, { t: c.r, b: c.r + H - 1, l: c.c, r: c.c + W - 1 }, inDest)]);
          clip = null;
        }
        return ops;
      }, { unit: loc('dòng') });
    }
    ed.addEventListener('copy', (e) => onCopy(e, false));
    ed.addEventListener('cut', (e) => onCopy(e, true));
    ed.addEventListener('paste', onPaste);

    // ---- actions on the selection ----
    const clearSel = () => run(() => X.clearOps(ctx(), tab, curBox()));
    const fill = (dir) => run(() => X.fillOps(ctx(), tab, curBox(), dir));
    const restyle = (fn) => sel && run(() => X.styleOps(ctx(), tab, curBox(), fn()));
    function insertAt(coll, after) {
      const b = curBox(), [i0, i1] = coll === 'rows' ? [b.t, b.b] : [b.l, b.r];
      run(() => X.insertOps(ctx(), tab, coll, after ? i1 + 1 : i0, i1 - i0 + 1));
    }
    function removeSel(coll) {
      const b = curBox(), [i0, i1] = coll === 'rows' ? [b.t, b.b] : [b.l, b.r];
      run(() => X.removeOps(ctx(), tab, coll, i0, i1 - i0 + 1));
    }
    function addTab() {
      if (!commit(0, 0)) return;
      const before = new Set(grid.tabs.map((t) => t.id));
      run(() => X.addTabOps(ctx(), X.newTabName(grid)));
      const t = grid.tabs.find((x) => !before.has(x.id));
      if (t) switchTab(t.id);
    }
    function deleteTab(id) {
      const name = grid.tabs.find((t) => t.id === id)?.name;
      run(() => X.deleteTabOps(ctx(), id))?.then((ok) => ok && toast(loc(`Đã xoá "{0}" — Ctrl+Z để hoàn tác`, name)));
    }
    function renameTab(id, btn) {
      if (!btn || !canEdit()) return;
      const inp = document.createElement('input');
      inp.className = 'sh-tabname';
      inp.value = btn.textContent;
      inp.setAttribute('aria-label', loc('Tên trang tính'));
      btn.replaceWith(inp);
      inp.focus();
      inp.select();
      let done = false;
      const finish = (save) => {
        if (done) return;
        done = true;
        if (save) run(() => X.renameTabOps(ctx(), id, inp.value));
        paintTabs();
        focusGrid();
      };
      inp.addEventListener('keydown', (e) => {
        if (e.isComposing || e.keyCode === 229) return;
        if (e.key === 'Enter') finish(true);
        else if (e.key === 'Escape') finish(false);
      });
      inp.addEventListener('blur', () => finish(true));
    }

    // ---- toolbar ----
    const FMTS = [['', 'Chung'], ['num', loc('Số')], ['cur:VND', loc('Tiền ₫')], ['cur:USD', loc('Tiền $')], ['cur:EUR', loc('Tiền €')], ['pct', loc('Phần trăm')], ['date', loc('Ngày')], ['text', loc('Chữ')]];
    (function toolbar() {
      const grp = () => h('div', 'sh-grp', tools);
      let g = grp();
      window.Live.icon(button(g, '', loc('Hoàn tác (Ctrl+Z)')), 'undo').addEventListener('click', () => undoRedo('undo'));
      window.Live.icon(button(g, '', loc('Làm lại (Ctrl+Y)')), 'redo').addEventListener('click', () => undoRedo('redo'));
      g = grp();
      const fmtSel = h('select', 'sh-fmt', g);
      fmtSel.setAttribute('aria-label', loc('Định dạng số'));
      for (const [v, t] of FMTS) {
        const o = h('option', '', fmtSel);
        o.value = v;
        o.textContent = t;
      }
      fmtSel.addEventListener('change', () => {
        const [k, cur] = fmtSel.value.split(':');
        restyle(() => X.style.fmt(k, cur));
        focusGrid();
      });
      const decOf = (c) => (typeof c.in === 'number' ? (E.fmtGeneral(c.in * (c.fmt?.k === 'pct' ? 100 : 1)).split(',')[1] || '').length : 0);
      button(g, '.0←', loc('Giảm số thập phân')).addEventListener('click', () => restyle(() => X.style.decimals(-1, decOf)));
      button(g, '.00→', loc('Tăng số thập phân')).addEventListener('click', () => restyle(() => X.style.decimals(1, decOf)));
      g = grp();
      const bold = button(g, 'B', loc('Đậm (Ctrl+B)'), 'sh-tb sh-b'), ital = button(g, 'I', loc('Nghiêng (Ctrl+I)'), 'sh-tb sh-i');
      bold.addEventListener('click', () => restyle(() => X.style.toggle(ctx(), tab, curBox(), 'b')));
      ital.addEventListener('click', () => restyle(() => X.style.toggle(ctx(), tab, curBox(), 'i')));
      const colour = (field, label, title) => {
        const l = h('label', 'sh-tb sh-color', g), inp = h('input', '', l), sw = h('span', '', l);
        l.title = title;
        if (label) sw.textContent = label;
        else window.Live.icon(sw, 'fill');
        inp.type = 'color';
        inp.setAttribute('aria-label', title);
        inp.addEventListener('change', () => restyle(() => X.style.set(field, inp.value)));
        return inp;
      };
      colour('color', 'A', loc('Màu chữ'));
      colour('bg', '', loc('Màu nền'));
      window.Live.icon(button(g, '', loc('Bỏ màu')), 'erase').addEventListener('click', () => restyle(() => (c) => X.style.set('bg', '')(X.style.set('color', '')(c))));
      g = grp();
      const al = [['left', loc('Căn trái')], ['center', loc('Căn giữa')], ['right', loc('Căn phải')]].map(([a, title]) => {
        const b = window.Live.icon(button(g, '', title), a);
        b.addEventListener('click', () => restyle(() => X.style.set('align', a)));
        return [a, b];
      });
      g = grp();
      const lines = more(g, loc('Dòng và cột'));
      for (const [label, fn] of [
        [loc('Chèn dòng phía trên'), () => insertAt('rows', false)], [loc('Xoá dòng đã chọn'), () => removeSel('rows')],
        [loc('Chèn cột bên trái'), () => insertAt('cols', false)], [loc('Xoá cột đã chọn'), () => removeSel('cols')],
      ]) button(lines, label, '', 'sh-mi').addEventListener('click', fn);
      // Toolbar presses keep focus in the grid; a pending edit is committed on click, so panning the toolbar never ends it.
      tools.addEventListener('pointerdown', (e) => {
        if (!e.target.closest('select,input')) e.preventDefault();
      });
      tools.addEventListener('click', (e) => {
        const was = edit;
        if (!commit(0, 0)) return e.stopPropagation();
        if (was) focusGrid();
      }, true);
      tbState = (cell) => {
        bold.setAttribute('aria-pressed', String(own(cell, 'b') === true));
        ital.setAttribute('aria-pressed', String(own(cell, 'i') === true));
        const f = own(cell, 'fmt');
        fmtSel.value = isObj(f) ? (f.k === 'cur' ? 'cur:' + (f.cur || 'VND') : f.k) : '';
        for (const [a, b] of al) b.setAttribute('aria-pressed', String(own(cell, 'align') === a));
      };
    })();

    // ---- context menu ----
    function openMenu(x, y, items) {
      menuEl.replaceChildren();
      for (const [label, fn] of items) {
        if (!label) {
          h('div', 'sh-sep', menuEl);
          continue;
        }
        const b = button(menuEl, label, '', 'sh-mi');
        b.setAttribute('role', 'menuitem');
        b.addEventListener('click', () => {
          closeMenu();
          fn();
        });
      }
      menuEl.hidden = false;
      const r = root.getBoundingClientRect(), m = menuEl.getBoundingClientRect();
      menuEl.style.left = px(Math.max(4, Math.min(x - r.left, r.width - m.width - 4)));
      menuEl.style.top = px(Math.max(4, Math.min(y - r.top, r.height - m.height - 4)));
      menuEl.firstChild?.focus();
    }
    function closeMenu() {
      if (menuEl.hidden) return;
      menuEl.hidden = true;
      focusGrid();
    }
    addEventListener('pointerdown', (e) => { if (!menuEl.contains(e.target)) closeMenu(); }, true);
    menuEl.addEventListener('keydown', (e) => { if (e.key === 'Escape') closeMenu(); });
    function cellMenu(x, y, touch) {
      const b = curBox(), acts = {
        copy: () => copyCmd(false), cut: () => copyCmd(true), paste: () => clip && pasteClip(clip),
        rowsAbove: () => insertAt('rows', false), rowsBelow: () => insertAt('rows', true),
        colsLeft: () => insertAt('cols', false), colsRight: () => insertAt('cols', true),
        delRows: () => removeSel('rows'), delCols: () => removeSel('cols'), clear: clearSel, format: () => formatMenu(x, y),
      };
      openMenu(x, y, menuSpec(b.b - b.t + 1, b.r - b.l + 1, { touch, clip: Boolean(clip) }).map(([k, label]) => [label, acts[k]]));
    }
    function formatMenu(x, y) {
      openMenu(x, y, [
        [loc('Đậm'), () => restyle(() => X.style.toggle(ctx(), tab, curBox(), 'b'))],
        [loc('Nghiêng'), () => restyle(() => X.style.toggle(ctx(), tab, curBox(), 'i'))],
        [''],
        ...FMTS.map(([v, t]) => [loc('Kiểu số: ') + t, () => restyle(() => X.style.fmt(...v.split(':')))]),
      ]);
    }
    // Selects what was pressed (unless inside the selection) and opens the cell menu, as a right-click does.
    function menuAt(p, x, y, touch) {
      const b = curBox();
      if (p && p.ri !== undefined && (p.ri < b.t || p.ri > b.b || p.ci < b.l || p.ci > b.r)) pickAt(p, false);
      if (p?.row !== undefined && (p.row < b.t || p.row > b.b)) pickAt(p, false);
      if (p?.col !== undefined && (p.col < b.l || p.col > b.r)) pickAt(p, false);
      if (commit(0, 0)) cellMenu(x, y, touch);
    }
    // Touch long-press: fires once the finger has stayed still; a move, lift, cancel or scroll stops it.
    function hold(e, fn) {
      clearTimeout(press?.timer);
      press = { x: e.clientX, y: e.clientY, timer: setTimeout(() => { press = null; skipClick = true; fn(); }, HOLD_MS) };
    }
    const unhold = () => { clearTimeout(press?.timer); press = null; };
    root.addEventListener('pointermove', (e) => { if (press && Math.hypot(e.clientX - press.x, e.clientY - press.y) > 8) unhold(); }, true);
    for (const t of ['pointerup', 'pointercancel']) root.addEventListener(t, unhold, true);

    // ---- input ----
    scroller.addEventListener('scroll', () => { unhold(); schedule(); }, { passive: true });
    // The on-screen keyboard: the sheet fits what is left of the screen and keeps the edited cell in it.
    function fitKeyboard() {
      const box = vvBox(window.visualViewport, innerHeight);
      Object.assign(root.style, box ? { top: px(box.top), height: px(box.height), bottom: 'auto' } : { top: '', height: '', bottom: '' });
      if (edit && !edit.orphan && edit.tab === tab) {
        const r = rankOf(grid.rows.get(tab), edit.row), c = rankOf(grid.cols.get(tab), edit.col);
        if (r >= 0 && c >= 0) reveal(r, c);
      }
      schedule();
    }
    addEventListener('resize', fitKeyboard);
    window.visualViewport?.addEventListener('resize', fitKeyboard);
    window.visualViewport?.addEventListener('scroll', fitKeyboard);

    // Viewport point -> cell indices (clamped into the grid when clamp), or a header hit.
    function hit(e, clamp) {
      const r = scroller.getBoundingClientRect(), vx = e.clientX - r.left, vy = e.clientY - r.top;
      if (!clamp && vx < ROWHEAD_W && vy < HEAD_H) return { corner: true };
      const x = vx - ROWHEAD_W + scroller.scrollLeft;
      const y = frozenH && vy < HEAD_H + frozenH && vy >= HEAD_H ? vy - HEAD_H : vy - HEAD_H + scroller.scrollTop;
      const p = { ri: indexAt(rowOff, y), ci: indexAt(colOff, x) };
      if (clamp) return p;
      if (vy < HEAD_H) return x < colOff[colIds.length] ? { col: p.ci } : null;
      if (vx < ROWHEAD_W) return y < rowOff[rowIds.length] ? { row: p.ri } : null;
      return x < colOff[colIds.length] && y < rowOff[rowIds.length] ? p : null;
    }
    const nR = () => rowIds.length, nC = () => colIds.length;
    function pickAt(p, extend) {
      const s = selIdx;
      if (p.corner) return setSel({ r1: 0, c1: 0, r2: nR() - 1, c2: nC() - 1 });
      if (p.col !== undefined) return setSel(extend ? { r1: 0, c1: s.c1, r2: nR() - 1, c2: p.col } : { r1: 0, c1: p.col, r2: nR() - 1, c2: p.col });
      if (p.row !== undefined) return setSel(extend ? { r1: s.r1, c1: 0, r2: p.row, c2: nC() - 1 } : { r1: p.row, c1: 0, r2: p.row, c2: nC() - 1 });
      setSel(extend ? { ...s, r2: p.ri, c2: p.ci } : { r1: p.ri, c1: p.ci, r2: p.ri, c2: p.ci });
    }

    root.addEventListener('pointerdown', (e) => {
      const t = e.pointerType !== 'mouse';
      if (t !== touchUI) {
        touchUI = t;
        schedule();
      }
    }, true);
    // Touch: a handle press becomes a selection drag only once it moves; a still tap falls through to the cell under it.
    function startHandle(e) {
      e.preventDefault();
      drag = { kind: 'hd', id: e.pointerId, which: e.target.dataset.h, x0: e.clientX, y0: e.clientY };
      scroller.setPointerCapture(e.pointerId);
    }
    // The existing drag path, anchored on the opposite corner; the finger aims at the corner cell's centre.
    function handleMoved() {
      skipClick = true;
      setSel(handleSel(curBox(), drag.which), true);
      const r = scroller.getBoundingClientRect(), s = selIdx;
      const cx = r.left + ROWHEAD_W - scroller.scrollLeft + (colOff[s.c2] + colOff[s.c2 + 1]) / 2;
      const cy = r.top + HEAD_H - scroller.scrollTop + (rowOff[s.r2] + rowOff[s.r2 + 1]) / 2;
      drag = { kind: 'sel', id: drag.id, p: { ri: s.r2, ci: s.c2 }, dx: cx - drag.x0, dy: cy - drag.y0, still: true };
    }
    // Touch acts on click, which a pan never fires; while editing, a press keeps focus (and the formula) in the editor.
    function touchDown(e) {
      if (e.target === ed) return;
      const p = hit(e, false);
      if (!p) return;
      if (edit) e.preventDefault();
      if (canEdit()) hold(e, () => menuAt(p, e.clientX, e.clientY, true));
    }

    // Mouse selects on press and drags a range; touch and pen select on click, which a pan never fires.
    let pointerType = 'mouse';
    scroller.addEventListener('pointerdown', (e) => {
      if (drag) return; // a second finger neither drives nor ends a drag, nor starts a long-press
      pointerType = e.pointerType;
      skipClick = false;
      if (e.target.classList.contains('sh-hd')) return startHandle(e);
      if (e.target.closest('button,textarea') && e.target !== ed) return;
      if (pointerType !== 'mouse') return touchDown(e);
      if (e.button !== 0) return;
      // Column resize handle in the header.
      if (e.target.classList.contains('sh-rz') && canEdit()) {
        e.preventDefault();
        const c = Number(e.target.dataset.c);
        drag = { kind: 'resize', id: e.pointerId, c, x0: e.clientX, w0: colOff[c + 1] - colOff[c] };
        scroller.setPointerCapture(e.pointerId);
        return;
      }
      const p = hit(e, false);
      if (!p) return;
      const refEl = p.ri !== undefined && refSpot();
      if (refEl) {
        e.preventDefault(); // keep the caret in the formula
        drag = { kind: 'ref', id: e.pointerId, el: refEl, a: p };
        putRef(refEl, p, p);
        scroller.setPointerCapture(e.pointerId);
        return;
      }
      if (edit && !commit(0, 0)) return;
      e.preventDefault();
      pickAt(p, e.shiftKey);
      ed.focus({ preventScroll: true });
      drag = { kind: 'sel', id: e.pointerId, p };
      scroller.setPointerCapture(e.pointerId);
    });
    scroller.addEventListener('pointermove', (e) => {
      if (!drag || e.pointerId !== drag.id) return;
      if (drag.kind === 'hd') {
        if (Math.hypot(e.clientX - drag.x0, e.clientY - drag.y0) <= 8) return;
        handleMoved();
      }
      if (drag.kind === 'resize') {
        const w = Math.max(20, Math.min(MAX_SIZE, drag.w0 + e.clientX - drag.x0));
        guide.hidden = false;
        Object.assign(guide.style, { left: px(ROWHEAD_W + colOff[drag.c] + w), top: px(scroller.scrollTop), height: px(scroller.clientHeight) });
        drag.w = w;
        return;
      }
      const q = hit(drag.dx === undefined ? e : { clientX: e.clientX + drag.dx, clientY: e.clientY + drag.dy }, true);
      if (drag.kind === 'ref') return putRef(drag.el, drag.a, q);
      const p = drag.p;
      if (p.col !== undefined) setSel({ ...selIdx, r2: nR() - 1, c2: q.ci });
      else if (p.row !== undefined) setSel({ ...selIdx, r2: q.ri, c2: nC() - 1 });
      else if (p.ri !== undefined && (q.ri !== selIdx.r2 || q.ci !== selIdx.c2)) setSel({ ...selIdx, r2: q.ri, c2: q.ci }, drag.still);
    });
    const endDrag = (e) => {
      if (drag && e.pointerId !== drag.id) return;
      if (drag?.kind === 'resize' && drag.w) run(() => X.widthOps(ctx(), colIds[drag.c], drag.w));
      guide.hidden = true;
      drag = null;
    };
    scroller.addEventListener('pointerup', endDrag);
    scroller.addEventListener('pointercancel', endDrag);
    scroller.addEventListener('click', (e) => {
      if (pointerType === 'mouse' || e.target.closest('button') || e.target === ed) return;
      if (skipClick) return (skipClick = false); // the end of a long-press or a handle drag
      const p = hit(e, false);
      if (!p) return;
      const was = edit;
      if (edit) {
        const refEl = p.ri !== undefined && refSpot();
        if (refEl) return putRef(refEl, p, p);
        if (!commit(0, 0)) return;
        focusGrid();
      }
      // A tap on the selected cell edits it; focusing inside the tap is what lets the keyboard open.
      const s = selIdx;
      if (!was && canEdit() && p.ri === s.r1 && p.ci === s.c1 && s.r1 === s.r2 && s.c1 === s.c2) return startEdit('edit');
      pickAt(p, false);
      focusGrid();
    });
    scroller.addEventListener('dblclick', (e) => {
      if (pointerType === 'mouse' && !e.target.closest('button') && hit(e, false)?.ri !== undefined) startEdit('edit');
    });
    scroller.addEventListener('contextmenu', (e) => {
      if (e.target === ed) return; // native text selection and paste in the cell editor
      if (pointerType !== 'mouse') return e.preventDefault(); // touch has its own long-press
      if (!canEdit()) return;
      e.preventDefault();
      menuAt(hit(e, false), e.clientX, e.clientY, false);
    });

    // Keys while the grid has focus (the hidden editor) or while editing (cell editor or formula bar).
    function onKey(e) {
      // Vietnamese IMEs use Enter/Escape while composing.
      if (e.isComposing || e.keyCode === 229) return;
      const k = e.key, mod = e.ctrlKey || e.metaKey, lk = k.length === 1 ? k.toLowerCase() : k;
      const arrows = { ArrowUp: [-1, 0], ArrowDown: [1, 0], ArrowLeft: [0, -1], ArrowRight: [0, 1] };
      if (edit) {
        if (k === 'Escape') return e.preventDefault(), cancel();
        if (edit.dead) return;
        if (k === 'Enter' && e.altKey) {
          e.preventDefault();
          e.target.setRangeText('\n', e.target.selectionStart, e.target.selectionEnd, 'end');
          (e.target === ed ? barEl : ed).value = e.target.value;
          return placeEditor();
        }
        if (k === 'Enter') return e.preventDefault(), commit(e.shiftKey ? -1 : 1, 0), focusGrid();
        if (k === 'Tab') return e.preventDefault(), commit(0, e.shiftKey ? -1 : 1), focusGrid();
        if (arrows[k] && edit.mode === 'enter' && e.target === ed && !e.shiftKey) {
          e.preventDefault();
          return commit(...arrows[k]);
        }
        return;
      }
      if (e.target !== ed || !sel) return;
      const s = selIdx;
      if (mod && lk === 'z') return e.preventDefault(), undoRedo(e.shiftKey ? 'redo' : 'undo');
      if (mod && lk === 'y') return e.preventDefault(), undoRedo('redo');
      if (mod && lk === 'a') return e.preventDefault(), setSel({ r1: 0, c1: 0, r2: nR() - 1, c2: nC() - 1 });
      if (mod && (lk === 'c' || lk === 'x')) {
        // Something selected in the textarea, so the browser fires copy/cut on it.
        ed.value = ' ';
        ed.select();
        setTimeout(() => { if (!edit) ed.value = ''; });
        return;
      }
      if (mod && lk === 'v') return;
      if (mod && canEdit() && (lk === 'd' || lk === 'r')) return e.preventDefault(), fill(lk === 'd' ? 'down' : 'right');
      if (mod && canEdit() && (lk === 'b' || lk === 'i')) return e.preventDefault(), restyle(() => X.style.toggle(ctx(), tab, curBox(), lk));
      if (arrows[k]) {
        e.preventDefault();
        const [dr, dc] = arrows[k], far = mod ? (dr ? (dr < 0 ? -s.r2 : nR() - 1 - s.r2) : 0) : dr, farC = mod ? (dc ? (dc < 0 ? -s.c2 : nC() - 1 - s.c2) : 0) : dc;
        return setSel(X.moveSel(s, far, farC, nR(), nC(), e.shiftKey));
      }
      if (k === 'Enter' || k === 'Tab') {
        e.preventDefault();
        const d = k === 'Enter' ? [e.shiftKey ? -1 : 1, 0] : [0, e.shiftKey ? -1 : 1];
        return setSel(X.moveSel(s, d[0], d[1], nR(), nC(), false));
      }
      if (k === 'F2' && canEdit()) return e.preventDefault(), startEdit('edit');
      if ((k === 'Delete' || k === 'Backspace') && canEdit()) return e.preventDefault(), clearSel();
      if (k === 'Home') return e.preventDefault(), select(mod ? 0 : s.r1, 0);
    }
    root.addEventListener('keydown', onKey);

    let finding = null, findLost = !DIR;
    const loadFind = () => (finding ??= FIND_FILES.reduce((p, f) => p.then(() => loadScript(f)), Promise.resolve())
      .then(() => { findUI = window.SheetFind.create(window.SheetUI.sheet); }).catch(() => { finding = null; }));
    async function openFind() {
      await loadFind();
      if (findUI) findUI.show();
      else findLost = true, toast(loc('Không tải được phần tìm kiếm. Hãy tải lại trang.'));
    }
    findBtn.hidden = findLost;
    if (!findLost) setTimeout(loadFind, FIND_AHEAD_MS);
    findBtn.addEventListener('click', openFind);
    if (!findLost) document.addEventListener('keydown', (e) => {
      if (findLost || !ready || CHART_ONLY || e.defaultPrevented || e.altKey || e.shiftKey || !(e.ctrlKey || e.metaKey) || String(e.key).toLowerCase() !== 'f') return;
      if (findUI?.open && findUI.el.contains(document.activeElement)) return;
      e.preventDefault();
      openFind();
    });
    // A printable key (or an IME composition) lands in the hidden editor and starts an edit with it.
    ed.addEventListener('input', () => {
      if (edit) {
        barEl.value = ed.value;
        edit.ref = null;
        return placeEditor();
      }
      if (!canEdit() || !sel || !ed.value.trim()) {
        ed.value = '';
        return;
      }
      startEdit('enter', ed.value);
    });
    ed.addEventListener('compositionstart', () => {
      if (!edit && canEdit() && sel) startEdit('enter', ed.value);
    });
    ed.addEventListener('blur', (e) => {
      if (edit && e.relatedTarget !== barEl && !drag && !menuEl.contains(e.relatedTarget)) commit(0, 0);
    });
    // Some phone keyboards send Enter as text (keyCode 229) rather than a key; an IME's own Enter only ends its composition.
    for (const el of [ed, barEl]) {
      el.addEventListener('beforeinput', (e) => {
        if (!edit || edit.dead || (e.inputType !== 'insertLineBreak' && e.inputType !== 'insertParagraph')) return;
        e.preventDefault();
        if (e.isComposing) return;
        commit(1, 0);
        focusGrid();
      });
    }
    barEl.addEventListener('focus', () => {
      if (!edit && canEdit() && sel) startEdit('edit', undefined, true);
    });
    barEl.addEventListener('input', () => {
      if (!edit) return;
      ed.value = barEl.value;
      edit.mode = 'edit';
      edit.ref = null;
      placeEditor();
    });
    barEl.addEventListener('blur', (e) => {
      if (edit && e.relatedTarget !== ed && !drag) commit(0, 0);
    });

    moreBtn.addEventListener('click', () => {
      if (canEdit() && tab) run(() => X.insertOps(ctx(), tab, 'rows', rowIds.length, ADD_ROWS));
    });

    window.SheetUI.sheet = {
      get state() { return state; },
      get grid() { return grid; },
      get tab() { return tab; },
      get sel() { return sel ? { ...sel, ...selIdx, label: addrEl.textContent, bar: barEl.value } : null; },
      get me() { return me; },
      get recalc() { return recalc; },
      get edit() { return edit && { ...edit, text: ed.value }; },
      get undo() { return undoSt.length; },
      get redo() { return redoSt.length; },
      get lastUndo() { return undoSt.at(-1); },
      cellNode: (k) => cellNodes.get(k) || frozenNodes.get(k),
      get data() { return data; },
      get rowOff() { return rowOff; },
      get colOff() { return colOff; },
      get token() { return liveTok; },
      get thumb() { return thumb; },
      get editing() { return Boolean(edit); },
      live, peers, perf, cellNodes, render, select, setSel, switchTab, toast, ed, barEl, act, newId, undoRedo,
      root, tools, side, cells, ctx, run, openMenu, more, chartOnly: CHART_ONLY, rebuild, focusGrid, box: () => curBox(),
      use(x) {
        ext = x;
        rebuild();
      },
      selectA1(a1) {
        const p = grid.parse(tab, a1);
        select(rankOf(grid.rows.get(tab), p.row), rankOf(grid.cols.get(tab), p.col));
      },
    };
    focusGrid();
    window.SheetExtras?.attach(window.SheetUI.sheet);
  }

  window.SheetUI = { offsets, indexAt, span, anchor, restore, display, barText, rangeLabel, selOut, selIn, cellStyle, readable, cellOf, structural, recalcOps, fitRow, htmlRows, menuSpec, handleSel, vvBox };
  if (DIR && !window.SheetExtras) {
    const js = document.createElement('script');
    js.src = DIR + 'sheet-extras@1.js';
    document.head.append(js);
  }
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', init);
  else init();
})();
