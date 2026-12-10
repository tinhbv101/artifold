// Artifold Design runtime: a live canvas of HTML artboards, each in a sandboxed blob: iframe (see design spec).
(() => {
  const KINDS = { web: [1440, 900], mobile: [390, 844], slide: [1920, 1080], doc: [1200, 1600], other: [1440, 900] };
  const MAX_FRAMES = 12, MIN_FRAME_PX = 120, MAX_H = 10000, GROW_STEP = 32, MAX_GROWS = 3, MINZ = 0.1, FIT_MINZ = 0.02, MAXZ = 2, PEER_TTL = 30000;
  const UNDO_MAX = 100, DRAG_PX = 3, EDIT_MIN_W = 640, TAP_PX = 8, TAP_MS = 500, SWIPE_PX = 50;
  const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);
  const own = (o, k) => (isObj(o) && Object.hasOwn(o, k) ? o[k] : undefined);
  const fin = (v, d) => (Number.isFinite(v) ? v : d);
  const size = (v, d) => (Number.isFinite(v) && v >= 1 && v <= MAX_H ? v : d);
  const clamp = (v, lo, hi) => Math.min(hi, Math.max(lo, v));

  // ---- pure core (node-tested) ----

  // A read view of the live state: non-gone artboards in meta.order, unlisted ones after it by x then id.
  function load(state) {
    const recs = isObj(own(state, 'artboards')) ? state.artboards : {}, html = own(state, 'html');
    const meta = own(own(state, 'meta'), 'design'), order = Array.isArray(own(meta, 'order')) ? meta.order : [];
    const board = (id) => {
      const a = recs[id];
      if (!isObj(a) || a.gone) return null;
      const kind = Object.hasOwn(KINDS, a.kind) ? a.kind : 'web', [dw, dh] = KINDS[kind];
      return { id, name: typeof a.name === 'string' ? a.name : '', kind, x: fin(a.x, 0), y: fin(a.y, 0), w: size(a.w, dw), h: size(a.h, dh), start: a.start === 1 };
    };
    const seen = new Set(), boards = [];
    for (const id of order) {
      const b = typeof id === 'string' && !seen.has(id) && Object.hasOwn(recs, id) ? board(id) : null;
      if (b) seen.add(id), boards.push(b);
    }
    const rest = Object.keys(recs).filter((id) => !seen.has(id)).map(board).filter(Boolean);
    rest.sort((a, b) => a.x - b.x || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0));
    boards.push(...rest);
    const byId = new Map(boards.map((b) => [b.id, b]));
    return {
      title: typeof own(meta, 'title') === 'string' ? meta.title : '',
      start: boards.find((b) => b.start)?.id ?? null,
      order: () => boards,
      visibleFrames: (vp, zoom, max) => visibleFrames(boards, vp, zoom, max),
      byId: (id) => byId.get(id) ?? null,
      byName: (name) => boards.find((b) => b.name === name) ?? null,
      html: (id) => {
        const r = own(html, id);
        return typeof own(r, 'html') === 'string' ? r.html : '';
      },
    };
  }

  // Ids of boards that get a live frame: on screen, drawn at least MIN_FRAME_PX wide, largest visible area first.
  function visibleFrames(boards, vp, zoom, max = MAX_FRAMES) {
    const out = [];
    boards.forEach((b, i) => {
      if (b.w * zoom < MIN_FRAME_PX) return;
      const w = Math.min(b.x + b.w, vp.x + vp.w) - Math.max(b.x, vp.x), h = Math.min(b.y + b.h, vp.y + vp.h) - Math.max(b.y, vp.y);
      if (w > 0 && h > 0) out.push({ id: b.id, a: w * h, i });
    });
    return out.sort((p, q) => q.a - p.a || p.i - q.i).slice(0, max).map((p) => p.id);
  }

  // Runs inside the artboard (opaque origin); talks to the runtime only by postMessage with the frame's token.
  function bridge(T, edit) {
    const post = (m) => { m.t = T; parent.postMessage(m, '*'); };
    // Text mode: links stay text, so the editing script can take the click.
    if (!edit) addEventListener('click', (e) => {
      const a = e.target instanceof Element ? e.target.closest('[data-goto],a[href^="#artboard:"]') : null;
      if (!a) return;
      let name = a.getAttribute('data-goto');
      if (name === null) {
        name = a.getAttribute('href').slice('#artboard:'.length);
        try { name = decodeURIComponent(name); } catch (_) { /* keep the raw name */ }
      }
      e.preventDefault();
      post({ k: 'goto', name });
    }, true);
    // Keys typed inside the frame never reach the runtime; Escape must still leave focus/prototype.
    // An Escape inside text being edited only cancels that edit.
    addEventListener('keydown', (e) => {
      if (e.key === 'Escape' && !(edit && document.activeElement?.isContentEditable)) post({ k: 'key', key: 'Escape' });
    }, true);
    let last = 0;
    const height = () => {
      const px = Math.ceil(document.documentElement.scrollHeight);
      if (px > last) last = px, post({ k: 'height', px });
    };
    new ResizeObserver(height).observe(document.documentElement);
    post({ k: 'ready' });
  }

  // The bridge as the last child of <body> (the last </body>), or at the end when there is none.
  // edit adds the text-editing script of design-text@1.js.
  function withBridge(html, token, edit = false) {
    const T = window.DesignText, tok = JSON.stringify(token);
    let src = '<script>(' + bridge + ')(' + tok + ',' + Boolean(edit) + ')</script>';
    if (edit && T) src += '<script>(' + T.editBridge + ')(' + [tok, textOf, setText, T.editKey, isEditable, holdsText].join(',') + ')</script>';
    let at = -1;
    for (const m of html.matchAll(/<\/body\s*>/gi)) at = m.index;
    return at < 0 ? html + src : html.slice(0, at) + src + html.slice(at);
  }

  // getRandomValues, not randomUUID: the latter needs a secure context.
  function token(rand = (a) => crypto.getRandomValues(a)) {
    const a = new Uint8Array(16);
    rand(a);
    return [...a].map((b) => b.toString(16).padStart(2, '0')).join('');
  }

  // A bridge message, checked; null for anything without the frame's token or of an unknown shape.
  function readMessage(d, tok) {
    if (!isObj(d) || typeof d.t !== 'string' || d.t !== tok) return null;
    switch (d.k) {
      case 'ready': return { k: 'ready' };
      case 'goto': return typeof d.name === 'string' && d.name.length > 0 && d.name.length <= 200 ? { k: 'goto', name: d.name } : null;
      case 'height': return Number.isFinite(d.px) && d.px > 0 ? { k: 'height', px: Math.min(MAX_H, Math.ceil(d.px)) } : null;
      case 'key': return d.key === 'Escape' ? { k: 'key', key: 'Escape' } : null;
      case 'edit':
        return Array.isArray(d.path) && d.path.length <= 200 && d.path.every((i) => Number.isInteger(i) && i >= 0) &&
          typeof d.old === 'string' && typeof d.text === 'string' ? { k: 'edit', path: [...d.path], old: d.old, text: d.text } : null;
      default: return null;
    }
  }

  // Next local height of a doc artboard, or null. Viewport-sized CSS (100vh plus margin) grows with the frame,
  // so small steps are ignored and one HTML grows at most MAX_GROWS times.
  function growDoc(prev, base, html, px) {
    const p = prev && prev.html === html ? prev : { h: base, html, n: 0 };
    if (p.n >= MAX_GROWS || px <= Math.max(base, p.h) + GROW_STEP) return null;
    return { h: Math.min(MAX_H, px), html, n: p.n + 1 };
  }

  // The checked message and its frame: the sender must be that frame's window with its token.
  // Canvas frames and present mode are not interactive, so they only report height.
  // Text edits only come from the overlay while the focus view is in text mode.
  function route(e, over, canvas, presenting, editing = false) {
    let f = over && e.source === over.el.contentWindow ? over : null;
    if (!f) for (const x of canvas) if (e.source === x.el.contentWindow) f = x;
    const m = f && readMessage(e.data, f.tok);
    if (!m || (m.k !== 'height' && (f !== over || presenting)) || (m.k === 'edit' && !editing)) return null;
    return { f, m };
  }

  // route, plus a just-dropped text-mode frame (last = {f, until}) heard for edits only: a blur commit may arrive after
  // the click that dropped it.
  function hear(e, over, canvas, presenting, editing, last, now = Date.now()) {
    const r = route(e, over, canvas, presenting, editing);
    if (r || !last || now >= last.until) return r;
    const l = route(e, last.f, [], false, true);
    return l?.m.k === 'edit' ? l : null;
  }

  // Element-child indexes from root to el; null when el is not inside root.
  function editPath(root, el) {
    const path = [];
    for (let n = el; n !== root; n = n.parentElement) {
      const p = n?.parentElement;
      if (!p) return null;
      path.unshift(Array.prototype.indexOf.call(p.children, n));
    }
    return path;
  }
  function nodeAt(root, path) {
    let n = root;
    for (const i of path) if (!(n = n?.children?.[i])) return null;
    return n;
  }

  // Text with br children only: anything else would be flattened by a text write; raw-text elements
  // (script, style, xmp…) would turn typed text into markup.
  function holdsText(n) {
    return Boolean(n) && n.nodeType === 1 && n.nodeName !== 'BODY' &&
      !n.closest('script,style,svg,math,input,textarea,select,option,iframe,canvas,video,audio,object,template,noscript,xmp,noembed,noframes,plaintext') &&
      [...n.childNodes].every((c) => c.nodeType === 3 || c.nodeName === 'BR');
  }
  // Clicking needs visible text; a write only needs holdsText, so an emptied element can be filled again (undo).
  // holds is passed in inside the frame, where this function is serialised without its scope.
  function isEditable(n, holds = holdsText) {
    return holds(n) && n.childNodes.length > 0 && /\S/.test(n.textContent);
  }

  // An element's text with each <br> as U+2028, so line breaks survive a text write and source newlines stay text.
  function textOf(n) {
    let s = '';
    for (const c of n.childNodes) s += c.nodeType === 3 ? c.data : c.nodeName === 'BR' ? '\u2028' : c.nodeType === 1 ? textOf(c) : '';
    return s;
  }
  function setText(n, text) {
    const parts = text.split('\u2028');
    if (parts.length === 1) return void (n.textContent = text);
    n.replaceChildren(...parts.flatMap((s, i) => [...(i ? [n.ownerDocument.createElement('br')] : []), ...(s ? [s] : [])]));
  }

  // The stored HTML with the element at path set to text (as text), or null when its text is no longer old.
  function applyTextEdit(html, path, old, text, parse = (s) => new DOMParser().parseFromString(s, 'text/html')) {
    const doc = parse(html), n = doc?.body ? nodeAt(doc.body, path) : null;
    if (!holdsText(n) || textOf(n) !== old) return null;
    setText(n, text);
    return (doc.doctype ? '<!DOCTYPE ' + doc.doctype.name + '>' : '') + doc.documentElement.outerHTML;
  }

  // View that shows every board centred (zoom 2–100%); null for a canvas not laid out yet.
  function fitView(boards, W, H) {
    if (!(W > 0 && H > 0)) return null;
    let x0 = Infinity, y0 = Infinity, x1 = -Infinity, y1 = -Infinity;
    for (const b of boards) x0 = Math.min(x0, b.x), y0 = Math.min(y0, b.y), x1 = Math.max(x1, b.x + b.w), y1 = Math.max(y1, b.y + b.h);
    if (!boards.length) [x0, y0, x1, y1] = [0, 0, 0, 0];
    const pad = 48, head = 28;
    const z = clamp(Math.min((W - 2 * pad) / Math.max(x1 - x0, 1), (H - 2 * pad - head) / Math.max(y1 - y0, 1)), FIT_MINZ, 1);
    return { x: (W - (x1 - x0) * z) / 2 - x0 * z, y: (H - (y1 - y0) * z + head) / 2 - y0 * z, z };
  }

  // Free world units above each board up to the nearest board overlapping it sideways (null: none); the title bar needs room there.
  function headRoom(boards) {
    const out = new Map();
    for (const b of boards) {
      let g = null;
      for (const o of boards) if (o !== b && o.y < b.y && o.x < b.x + b.w && o.x + o.w > b.x) g = Math.min(g ?? Infinity, b.y - o.y - o.h);
      out.set(b.id, g);
    }
    return out;
  }

  // Manual zoom: 10–200%, or down to the last fit (fitZ) when that fit is below 10%.
  const zoomTo = (z, factor, fitZ) => clamp(z * factor, Math.min(MINZ, fitZ), MAXZ);

  // A pointer's press-to-release move: 'tap' (still and short), 'next'/'prev' (sideways swipe left/right) or null.
  function gesture(dx, dy, ms) {
    if (Math.hypot(dx, dy) <= TAP_PX && ms < TAP_MS) return 'tap';
    return Math.abs(dx) > SWIPE_PX && Math.abs(dx) > Math.abs(dy) ? (dx < 0 ? 'next' : 'prev') : null;
  }

  // Focus and prototype fit the width up to 100% (scroll for the rest); present fits both sides.
  function fitScale(w, h, W, H, both) {
    const s = W / w;
    return both ? Math.min(s, H / h) : Math.min(1, s);
  }

  // Present-mode keys, as slides@1, plus number + Enter and Escape.
  function presentKey(e) {
    if (e.ctrlKey || e.metaKey || e.altKey) return null;
    switch (e.key) {
      case 'ArrowRight': case 'PageDown': return 'next';
      case 'ArrowLeft': case 'PageUp': return 'prev';
      case ' ': return e.shiftKey ? 'prev' : 'next';
      case 'Home': return 'first';
      case 'End': return 'last';
      case 'f': case 'F': return 'fullscreen';
      case 'Enter': return 'enter';
      case 'Escape': return 'exit';
      default: return /^[0-9]$/.test(e.key) ? 'digit' : null;
    }
  }

  // Same as the live store's record id check (internal/live/ops.go).
  const ID = /^[A-Za-z0-9_.~:@+-]{1,40}$/;
  // Server export layout from the URL fragment; only a final (render-token) hello may switch it on.
  function exportMode(hash, final) {
    if (final !== true) return null;
    if (hash === '#print=slides') return { k: 'slides' };
    if (!hash.startsWith('#only=')) return null;
    let id;
    try { id = decodeURIComponent(hash.slice(6)); } catch (_) { return null; }
    return ID.test(id) ? { k: 'only', id } : null;
  }
  const pageName = (b) => ('dz-p' + b.w + 'x' + b.h).replace(/\./g, '_');
  // One named @page per slide size, so each PDF page takes its slide's own size.
  function printCSS(list) {
    let css = 'html,body{-webkit-print-color-adjust:exact;print-color-adjust:exact}\n';
    for (const b of new Map(list.map((b) => [pageName(b), b])).values()) {
      const n = pageName(b);
      css += `@page ${n}{size:${b.w}px ${b.h}px;margin:0}\n.${n}{page:${n};width:${b.w}px;height:${b.h}px}\n`;
    }
    return css + '.dz-xbox{break-after:page}\n.dz-xbox:last-child{break-after:auto}\n';
  }

  const fileName = (name) => (name.trim() || 'artboard').replace(/[/\\:*?"<>|\u0000-\u001f]/g, '-') + '.html';

  // ---- UI ----
  function h(tag, cls, parent) {
    const n = document.createElement(tag);
    if (cls) n.className = cls;
    if (parent) parent.append(n);
    return n;
  }
  const px = (n) => n + 'px';
  function button(parent, text, title, cls = 'dz-btn') {
    const b = h('button', cls, parent);
    b.type = 'button';
    b.textContent = text;
    if (title) b.title = title, b.setAttribute('aria-label', title);
    return b;
  }
  const HEX = /^#[0-9a-f]{6}$/i;
  const peerColor = (p) => (HEX.test(p.by?.color) ? p.by.color : '#7a6f63');
  const peerName = (p) => (typeof p.by?.name === 'string' && p.by.name) || 'Thành viên';

  function init() {
    const root = document.getElementById('design');
    if (!root) return;
    if (!window.Live) {
      root.textContent = 'Thiếu _rt/live@1.js';
      return;
    }
    const vpm = document.querySelector('meta[name=viewport]');
    if (vpm && !/maximum-scale/.test(vpm.content)) vpm.content += ', viewport-fit=cover, maximum-scale=1';
    root.classList.add('dz-on');
    root.setAttribute('aria-label', 'Thiết kế');
    root.replaceChildren();

    const bar = h('div', 'dz-bar', root), titleEl = h('div', 'dz-title', bar);
    const zoomG = h('div', 'dz-grp', bar);
    const zOut = button(zoomG, '−', 'Thu nhỏ', 'dz-btn dz-zstep'), zPct = button(zoomG, '100%', 'Về 100%', 'dz-btn dz-zstep');
    const zIn = button(zoomG, '+', 'Phóng to', 'dz-btn dz-zstep'), zFit = button(zoomG, 'Vừa màn hình', 'Vừa màn hình', 'dz-btn dz-icon');
    zFit.dataset.icon = '⤢';
    const editG = h('div', 'dz-grp', bar), undoBtn = button(editG, '↶', 'Hoàn tác (Ctrl+Z)'), redoBtn = button(editG, '↷', 'Làm lại (Ctrl+Y)');
    const runG = h('div', 'dz-grp', bar);
    const protoBtn = button(runG, 'Chạy thử', 'Chạy thử nguyên mẫu'), presentBtn = button(runG, 'Trình chiếu', 'Trình chiếu các slide');
    const side = h('div', 'dz-side', bar), statusEl = h('div', 'dz-status', side), roEl = h('div', 'dz-status dz-ro', side);
    const people = h('div', 'dz-people', side);
    roEl.textContent = 'Chỉ xem';
    const canvas = h('div', 'dz-canvas', root), world = h('div', 'dz-world', canvas), emptyEl = h('div', 'dz-empty', canvas);
    canvas.setAttribute('aria-label', 'Khung vẽ');
    emptyEl.textContent = 'Chưa có artboard nào';
    const over = h('div', 'dz-over', root), obar = h('div', 'dz-obar', over);
    const backBtn = button(obar, '‹ Quay lại', 'Quay lại'), oname = h('div', 'dz-oname', obar);
    const prevBtn = button(obar, '‹', 'Trang trước'), counter = h('div', 'dz-count', obar), nextBtn = button(obar, '›', 'Trang sau');
    counter.setAttribute('aria-live', 'polite');
    over.tabIndex = -1;
    const dlBtn = button(obar, 'Tải .html', 'Tải artboard dạng .html'), pngBtn = button(obar, 'Tải PNG', 'Tải artboard dạng PNG'), exitBtn = button(obar, 'Thoát', 'Thoát (Esc)');
    const stage = h('div', 'dz-stage', over), fitBox = h('div', 'dz-fit', stage), strip = h('div', 'dz-strip', over);
    const toastEl = h('div', 'dz-toast', root);
    toastEl.setAttribute('role', 'status');
    roEl.hidden = statusEl.hidden = emptyEl.hidden = over.hidden = toastEl.hidden = editG.hidden = true;

    let state = {}, d = load({}), me = null, frame = 0, settleTimer = 0, toastTimer = 0, rooms = new Map(), fitZ = MINZ;
    let mode = null, overFrame = null, moved = false, lastEdit = null, final = false, exp = null, exportReady = false;
    const pngOn = () => exportReady && mode?.k === 'focus' && !final;
    const xframes = new Map();
    const view = { x: 0, y: 0, z: 1 };
    const nodes = new Map(), frames = new Map(), docH = new Map(), peers = new Map();
    // Editing (desktop editors with design-edit@1.js loaded): selection, title-bar drag, rename, menu, undo.
    const E = window.DesignEdit, sel = new Set(), undoSt = [], redoSt = [];
    let idN = 0, drag = null, renaming = null, menu = null, space = false;

    function toast(msg, ms = 4000) {
      // It would print over the first exported board.
      if (exp) return;
      toastEl.textContent = msg;
      toastEl.hidden = false;
      clearTimeout(toastTimer);
      toastTimer = setTimeout(() => { toastEl.hidden = true; }, ms);
    }
    const heightOf = (b) => {
      const g = b.kind === 'doc' ? docH.get(b.id) : null;
      return g && g.html === d.html(b.id) ? Math.max(b.h, g.h) : b.h;
    };

    // ---- frames ----
    function makeFrame(b, focusable, edit = false) {
      const html = d.html(b.id), tok = token();
      // Stored HTML is a JS string: decode it as UTF-8 even without a meta charset.
      const url = URL.createObjectURL(new Blob([withBridge(html, tok, edit)], { type: 'text/html;charset=utf-8' }));
      const el = document.createElement('iframe');
      el.setAttribute('sandbox', 'allow-scripts allow-forms allow-modals');
      el.setAttribute('referrerpolicy', 'no-referrer');
      el.className = 'dz-frame';
      el.title = b.name;
      // Non-interactive frames must not trap keyboard focus.
      if (!focusable) el.tabIndex = -1;
      el.src = url;
      return { el, url, tok, html, id: b.id, edit };
    }
    // Revoked only once the frame is gone, never while it may still be loading.
    function dropFrame(f) {
      f.el.remove();
      URL.revokeObjectURL(f.url);
    }
    function dropCanvasFrame(id) {
      const f = frames.get(id);
      if (!f) return;
      dropFrame(f);
      frames.delete(id);
      nodes.get(id)?.el.classList.remove('dz-live');
    }
    // Live frames for the boards on screen; overlays take the whole budget.
    function syncFrames() {
      clearTimeout(settleTimer);
      const r = canvas.getBoundingClientRect(), z = view.z;
      const vp = { x: -view.x / z, y: -view.y / z, w: r.width / z, h: r.height / z };
      const want = new Set(mode || exp ? [] : visibleFrames(d.order().map((b) => ({ ...b, h: heightOf(b) })), vp, z));
      for (const [id, f] of frames) if (!want.has(id) || f.html !== d.html(id)) dropCanvasFrame(id);
      for (const id of want) {
        if (frames.has(id)) continue;
        const f = makeFrame(d.byId(id), false), n = nodes.get(id);
        frames.set(id, f);
        n.body.append(f.el);
        n.el.classList.add('dz-live');
      }
    }
    // Doc artboards grow to their content (local only), bounded by growDoc.
    function grow(id, h1) {
      const b = d.byId(id), g = b?.kind === 'doc' ? growDoc(docH.get(id), b.h, d.html(id), h1) : null;
      if (!g) return;
      docH.set(id, g);
      const n = nodes.get(id);
      if (n) n.el.style.height = px(heightOf(b));
      measure();
      if (mode?.id === id) layoutOver();
      sizeExport();
    }

    // ---- server export (final hello only) ----
    // The boards alone, each in its own isolated frame at 1:1 from 0,0; nothing else of the canvas is shown.
    function showExport() {
      const list = exp.k === 'only' ? [d.byId(exp.id)].filter(Boolean) : slides();
      for (const n of root.children) n.hidden = true;
      root.classList.add('dz-export');
      const box = h('div', 'dz-xport', root);
      if (exp.k === 'slides') h('style', '', box).textContent = printCSS(list);
      for (const b of list) {
        const blk = h('div', 'dz-xbox' + (exp.k === 'slides' ? ' ' + pageName(b) : ''), box), f = makeFrame(b, false);
        blk.append(f.el);
        xframes.set(b.id, { f, blk });
      }
      sizeExport();
    }
    function sizeExport() {
      for (const [id, x] of xframes) {
        const b = d.byId(id);
        if (b) Object.assign(x.blk.style, { width: px(b.w), height: px(heightOf(b)) });
      }
    }

    // ---- canvas ----
    function makeNode(id) {
      const el = h('div', 'dz-board', world), head = h('div', 'dz-head', el), name = h('span', 'dz-name', head);
      const tag = h('span', 'dz-tag', head), more = button(head, '⋯', 'Thao tác', 'dz-hbtn dz-mbtn');
      const open = button(head, 'Mở', 'Mở lớn', 'dz-hbtn'), dl = button(head, '⤓', 'Tải .html', 'dz-hbtn');
      const body = h('div', 'dz-body', el), ph = h('div', 'dz-ph', body);
      el.dataset.id = id;
      open.addEventListener('click', () => openMode('focus', id));
      dl.addEventListener('click', () => download(id));
      more.setAttribute('aria-haspopup', 'menu');
      more.addEventListener('click', () => {
        const r = more.getBoundingClientRect();
        openMenu(id, r.left, r.bottom);
      });
      return { el, name, tag, body, ph };
    }

    function rebuild() {
      d = load(state);
      const boards = d.order();
      titleEl.textContent = d.title || document.title || 'Thiết kế';
      const seen = new Set();
      boards.forEach((b, i) => {
        let n = nodes.get(b.id);
        if (!n) nodes.set(b.id, n = makeNode(b.id));
        seen.add(b.id);
        Object.assign(n.el.style, { left: px(b.x), top: px(b.y), width: px(b.w), height: px(heightOf(b)), zIndex: String(boards.length - i) });
        n.name.textContent = n.ph.textContent = b.name || 'Không tên';
        n.el.classList.toggle('dz-start', b.start);
        n.el.classList.toggle('dz-sel', sel.has(b.id));
        n.el.dataset.kind = b.kind;
        if (frames.has(b.id)) frames.get(b.id).el.title = b.name;
      });
      for (const [id, n] of nodes) {
        if (seen.has(id)) continue;
        dropCanvasFrame(id);
        n.el.remove();
        nodes.delete(id);
      }
      const lostSel = [...sel].filter((id) => !seen.has(id));
      lostSel.forEach((id) => sel.delete(id));
      if (lostSel.length) sendPresence();
      if (renaming && !seen.has(renaming.id)) renaming.done(false);
      if (menu && !seen.has(menu.id)) closeMenu();
      undoBtn.disabled = !undoSt.length;
      redoBtn.disabled = !redoSt.length;
      measure();
      emptyEl.hidden = boards.length > 0;
      protoBtn.disabled = !boards.length;
      presentBtn.disabled = !boards.some((b) => b.kind === 'slide');
      paintPeers();
      syncFrames();
      if (mode) showBoard();
      CM?.paint();
    }

    function paint() {
      frame = 0;
      world.style.transform = `translate(${view.x}px,${view.y}px) scale(${view.z})`;
      root.style.setProperty('--dz-z', view.z);
      zPct.textContent = Math.round(view.z * 100) + '%';
      heads();
    }
    // A title bar taller than the gap above its board would sit under the board above; editors keep it as the drag handle.
    function heads() {
      const headPx = matchMedia('(pointer: coarse)').matches ? 44 : 26, keep = editable();
      for (const [id, n] of nodes) n.el.classList.toggle('dz-nohead', !keep && rooms.get(id) != null && rooms.get(id) * view.z < headPx);
    }
    const measure = () => { rooms = headRoom(d.order().map((b) => ({ ...b, h: heightOf(b) }))); heads(); };
    // Frames are added or removed once pan/zoom settles, so moving stays smooth.
    function schedule() {
      frame ||= requestAnimationFrame(paint);
      clearTimeout(settleTimer);
      settleTimer = setTimeout(syncFrames, 150);
    }
    function zoomAt(cx, cy, factor) {
      moved = true;
      const r = canvas.getBoundingClientRect(), z = zoomTo(view.z, factor, fitZ);
      const x = (cx - r.left - view.x) / view.z, y = (cy - r.top - view.y) / view.z;
      view.x = cx - r.left - x * z;
      view.y = cy - r.top - y * z;
      view.z = z;
      schedule();
    }
    const zoomMid = (f) => {
      const r = canvas.getBoundingClientRect();
      zoomAt(r.left + r.width / 2, r.top + r.height / 2, f);
    };
    function fit() {
      const r = canvas.getBoundingClientRect(), v = fitView(d.order().map((b) => ({ ...b, h: heightOf(b) })), r.width, r.height);
      if (!v) return false;
      Object.assign(view, v);
      fitZ = v.z;
      schedule();
      return true;
    }
    // The embedding frame starts small (300×150) and is sized later: keep fitting until the user moves the view.
    function autoFit() {
      if (me && !moved) fit();
    }
    new ResizeObserver(autoFit).observe(canvas);
    zOut.addEventListener('click', () => zoomMid(1 / 1.25));
    zPct.addEventListener('click', () => zoomMid(1 / view.z));
    zIn.addEventListener('click', () => zoomMid(1.25));
    zFit.addEventListener('click', fit);

    // One pointer pans, two pan and pinch; frames take no pointer events on the canvas.
    const pointers = new Map();
    let pinch = null, pan0 = null;
    const mid = () => {
      const [a, b] = [...pointers.values()];
      return { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2, d: Math.hypot(a.x - b.x, a.y - b.y) || 1 };
    };
    canvas.addEventListener('pointerdown', (e) => {
      if (e.target.closest('button,input') || (e.pointerType === 'mouse' && e.button > 1)) return;
      const head = editable() && !space && e.button === 0 && e.isPrimary ? e.target.closest('.dz-head') : null;
      if (head) return pickBoard(e, head.parentElement.dataset.id);
      pan0 = e.isPrimary ? { x: e.clientX, y: e.clientY, t: e.timeStamp } : null;
      // A new primary pointer means earlier ones ended without an up event.
      if (e.isPrimary && pointers.size) pointers.clear(), pinch = null;
      canvas.setPointerCapture(e.pointerId);
      pointers.set(e.pointerId, { x: e.clientX, y: e.clientY });
      if (pointers.size === 2) pinch = mid();
      canvas.classList.add('dz-panning');
    });
    canvas.addEventListener('pointermove', (e) => {
      if (drag?.pid === e.pointerId) return dragTo(e);
      const p = pointers.get(e.pointerId);
      if (!p) return;
      if (pointers.size === 1) {
        moved = true;
        view.x += e.clientX - p.x;
        view.y += e.clientY - p.y;
        p.x = e.clientX;
        p.y = e.clientY;
        return schedule();
      }
      p.x = e.clientX;
      p.y = e.clientY;
      if (!pinch) return;
      const m = mid();
      view.x += m.x - pinch.x;
      view.y += m.y - pinch.y;
      zoomAt(m.x, m.y, m.d / pinch.d);
      pinch = m;
    });
    const up = (e) => {
      if (drag?.pid === e.pointerId) return endDrag();
      // A click on the background (no pan) clears the selection.
      if (pan0 && e.type === 'pointerup' && Math.hypot(e.clientX - pan0.x, e.clientY - pan0.y) < DRAG_PX && sel.size && !e.shiftKey) select([]);
      // Touch has no double-click: a tap on a board opens it (a second finger clears pan0, so pinches never do).
      if (pan0 && e.type === 'pointerup' && matchMedia('(pointer: coarse)').matches && gesture(e.clientX - pan0.x, e.clientY - pan0.y, e.timeStamp - pan0.t) === 'tap') {
        const el = document.elementFromPoint(e.clientX, e.clientY)?.closest('.dz-board');
        if (el) {
          openMode('focus', el.dataset.id);
          // The tap's synthetic click (iOS) must not land in the new view or its frame.
          over.style.pointerEvents = 'none';
          setTimeout(() => { over.style.pointerEvents = ''; }, 350);
        }
      }
      pan0 = null;
      if (!pointers.delete(e.pointerId)) return;
      if (pointers.size < 2) pinch = null;
      if (!pointers.size) canvas.classList.remove('dz-panning');
    };
    canvas.addEventListener('pointerup', up);
    // Pointer capture retargets dblclick to the canvas, so find the board under the pointer.
    canvas.addEventListener('dblclick', (e) => {
      const at = e.target.closest('button,input') ? null : document.elementFromPoint(e.clientX, e.clientY), el = at?.closest('.dz-board');
      if (el && editable() && at.closest('.dz-head')) startRename(el.dataset.id);
      else if (el) openMode('focus', el.dataset.id);
    });
    canvas.addEventListener('pointercancel', up);
    canvas.addEventListener('wheel', (e) => {
      e.preventDefault();
      const k = e.deltaMode === 1 ? 33 : 1;
      // Trackpad pinch arrives as ctrl+wheel; plain wheel and trackpad scroll pan.
      if (e.ctrlKey || e.metaKey) return zoomAt(e.clientX, e.clientY, Math.exp(-e.deltaY * k * (e.ctrlKey ? 0.01 : 0.002)));
      moved = true;
      view.x -= e.deltaX * k;
      view.y -= e.deltaY * k;
      schedule();
    }, { passive: false });
    addEventListener('resize', () => {
      gate();
      schedule();
      if (mode) layoutOver();
    });

    // ---- focus, prototype, present ----
    const slides = () => d.order().filter((b) => b.kind === 'slide');
    function openMode(k, id) {
      if (!id) return;
      closeMenu();
      renaming?.done(false);
      mode = { k, id, path: [], digits: '' };
      over.hidden = false;
      // Controls under the overlay must not keep focus or take Space/Enter.
      bar.inert = canvas.inert = true;
      over.focus();
      over.dataset.mode = k;
      syncFrames();
      showBoard();
      sendPresence();
      // Prototype and present fill the screen when the embedding frame allows it.
      if (k !== 'focus' && !document.fullscreenElement) over.requestFullscreen?.()?.catch?.(() => {});
    }
    // A text-mode frame's commit on blur may arrive just after a click dropped it: hear its edit for a second more.
    function dropOver() {
      if (overFrame?.edit) lastEdit = { f: { el: { contentWindow: overFrame.el.contentWindow }, tok: overFrame.tok, id: overFrame.id, base: overFrame.base }, until: Date.now() + 1000 };
      if (overFrame) dropFrame(overFrame);
      overFrame = null;
    }
    function closeMode() {
      if (!mode) return;
      mode = null;
      TX?.leave();
      dropOver();
      CM?.over(null);
      over.hidden = true;
      bar.inert = canvas.inert = false;
      if (document.fullscreenElement) document.exitFullscreen().catch(() => {});
      syncFrames();
      sendPresence();
    }
    function showBoard() {
      let b = d.byId(mode.id);
      if (mode.k === 'present') {
        const list = slides(), i = list.findIndex((s) => s.id === mode.id);
        if (!list.length) {
          closeMode();
          return toast('Không còn slide nào để trình chiếu');
        }
        if (i < 0) b = list[0], mode.id = b.id;
        counter.textContent = `${Math.max(i, 0) + 1} / ${list.length}`;
      }
      if (!b) {
        closeMode();
        return toast('Artboard này đã bị xoá');
      }
      oname.textContent = b.name || 'Không tên';
      backBtn.hidden = mode.k !== 'proto';
      backBtn.disabled = !mode.path.length;
      prevBtn.hidden = nextBtn.hidden = counter.hidden = mode.k !== 'present';
      strip.hidden = mode.k !== 'focus';
      pngBtn.hidden = !pngOn();
      const ed = Boolean(TX?.on) && mode.k === 'focus';
      const stale = overFrame && overFrame.html !== d.html(b.id) && !TX?.hold(overFrame.el);
      if (!overFrame || overFrame.id !== b.id || stale || overFrame.edit !== ed || overFrame.force) {
        const same = overFrame?.id === b.id;
        dropOver();
        overFrame = makeFrame(b, mode.k !== 'present', ed);
        overFrame.base = TX?.framed(b.id, overFrame.html);
        fitBox.replaceChildren(overFrame.el);
        if (!same) stage.scrollTop = 0;
      }
      if (mode.k === 'focus') paintStrip(b.id);
      layoutOver();
      CM?.over(mode.k === 'focus' ? b.id : null);
      TX?.paint();
    }
    function layoutOver() {
      const b = d.byId(mode.id);
      if (!b || !overFrame) return;
      const hh = heightOf(b), s = fitScale(b.w, hh, stage.clientWidth, stage.clientHeight, mode.k === 'present');
      Object.assign(overFrame.el.style, { width: px(b.w), height: px(hh), transform: `scale(${s})` });
      Object.assign(fitBox.style, { width: px(b.w * s), height: px(hh * s) });
    }
    function paintStrip(cur) {
      strip.replaceChildren();
      for (const b of d.order()) {
        const n = button(strip, b.name || 'Không tên', 'Mở ' + (b.name || 'artboard'), 'dz-chip');
        n.setAttribute('aria-current', String(b.id === cur));
        n.addEventListener('click', () => { mode.id = b.id; showBoard(); sendPresence(); });
      }
    }
    function goto(name) {
      const b = d.byName(name);
      if (!b) return toast(`Không có artboard tên “${name}”`);
      if (mode.k === 'proto') mode.path.push(mode.id);
      mode.id = b.id;
      showBoard();
      sendPresence();
    }
    function back() {
      if (!mode?.path.length) return;
      mode.id = mode.path.pop();
      showBoard();
      sendPresence();
    }
    function go(i) {
      const list = slides();
      if (!list.length) return;
      mode.id = list[clamp(i, 0, list.length - 1)].id;
      showBoard();
      sendPresence();
    }
    const slideAt = () => slides().findIndex((s) => s.id === mode.id);
    const toggleFullscreen = () => (document.fullscreenElement ? document.exitFullscreen() : over.requestFullscreen?.())?.catch?.(() => {});

    protoBtn.addEventListener('click', () => openMode('proto', d.start || d.order()[0]?.id));
    presentBtn.addEventListener('click', () => openMode('present', slides()[0]?.id));
    exitBtn.addEventListener('click', closeMode);
    backBtn.addEventListener('click', back);
    prevBtn.addEventListener('click', () => go(slideAt() - 1));
    nextBtn.addEventListener('click', () => go(slideAt() + 1));
    dlBtn.addEventListener('click', () => download(mode.id));
    pngBtn.addEventListener('click', () => window.parent.postMessage({ k: 'export-png', artboard: mode.id }, '*'));
    // Present: a tap or click on the left or right half, or a sideways swipe, changes slide (the frame takes no pointer events).
    let down = null;
    stage.addEventListener('pointerdown', (e) => { down = mode?.k === 'present' ? { x: e.clientX, y: e.clientY, t: e.timeStamp } : null; });
    stage.addEventListener('pointerup', (e) => {
      if (!down) return;
      const g = gesture(e.clientX - down.x, e.clientY - down.y, e.timeStamp - down.t), r = stage.getBoundingClientRect();
      down = null;
      if (g === 'next' || g === 'prev') go(slideAt() + (g === 'next' ? 1 : -1));
      else if (g === 'tap' || e.pointerType === 'mouse') go(slideAt() + (e.clientX - r.left < r.width / 2 ? -1 : 1));
    });

    document.addEventListener('keydown', (e) => {
      if (!mode || e.target.closest?.('input,textarea,select,[contenteditable]')) return;
      if (mode.k === 'present') {
        const a = presentKey(e);
        if (!a) return;
        e.preventDefault();
        if (a === 'digit') return void (mode.digits = (mode.digits + e.key).slice(-3));
        if (a === 'enter' && mode.digits) go(Number(mode.digits) - 1);
        mode.digits = '';
        if (a === 'next' || a === 'prev') go(slideAt() + (a === 'next' ? 1 : -1));
        else if (a === 'first' || a === 'last') go(a === 'first' ? 0 : Infinity);
        else if (a === 'fullscreen') toggleFullscreen();
        else if (a === 'exit') closeMode();
      } else if (e.key === 'Escape') {
        if (!TX?.escape()) closeMode();
      }
      else if (mode.k === 'proto' && (e.key === 'Backspace' || (e.altKey && e.key === 'ArrowLeft'))) e.preventDefault(), back();
    });

    // Web only: the view page says export-ready when it can turn export-png into a download (not public, old versions or export off).
    addEventListener('message', (e) => {
      if (e.source !== window.parent || window.parent === window || e.data?.k !== 'export-ready') return;
      exportReady = true;
      pngBtn.hidden = !pngOn();
    });
    // Only the frame's own window with its token is heard; artboard code can at most ask to go to another artboard.
    addEventListener('message', (e) => {
      const r = hear(e, overFrame, [...frames.values(), ...[...xframes.values()].map((x) => x.f)], mode?.k === 'present', Boolean(TX?.on) && mode?.k === 'focus', lastEdit);
      if (!r) return;
      const { f, m } = r;
      if (m.k === 'height') grow(f.id, m.px);
      else if (m.k === 'goto') goto(m.name);
      else if (m.k === 'edit') TX?.edit(f.id, m, f.base);
      else if (m.k === 'key' && !CM?.escape() && !TX?.escape()) closeMode();
    });
    // A frame held stale while typing (text mode) catches up once the person uses the page around it.
    document.addEventListener('click', () => { if (mode && overFrame && overFrame.html !== d.html(overFrame.id)) showBoard(); });

    // Stored HTML only, without the bridge: it carries nothing the viewer does not already see.
    function download(id) {
      const b = d.byId(id);
      if (!b) return;
      const a = h('a', '', root), url = URL.createObjectURL(new Blob([d.html(id)], { type: 'text/html;charset=utf-8' }));
      a.href = url;
      a.download = fileName(b.name);
      a.click();
      a.remove();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
    }

    // ---- editing ----
    // Phones and viewers keep view, pan and zoom; moving and menus need a mouse and room.
    const editable = () => Boolean(E && me?.canEdit && matchMedia('(pointer: fine)').matches && innerWidth >= EDIT_MIN_W);
    function gate() {
      const on = editable();
      root.classList.toggle('dz-edit', on);
      editG.hidden = !on;
      if (on) return;
      if (drag) cancelAnimationFrame(drag.raf), drag = null;
      if (sel.size) select([]);
      if (!me?.canEdit) undoSt.length = redoSt.length = 0;
      TX?.paint();
      closeMenu();
      renaming?.done(false);
    }
    function select(ids) {
      sel.clear();
      ids.forEach((id) => sel.add(id));
      for (const [id, n] of nodes) n.el.classList.toggle('dz-sel', sel.has(id));
      sendPresence();
    }

    // One user action: undo recorded, sent, shown at once; refused records leave the undo entry.
    async function act(ops, entry) {
      if (!ops.length || !editable()) return;
      entry ??= E.record(state, ops);
      undoSt.push(entry);
      if (undoSt.length > UNDO_MAX) undoSt.shift();
      redoSt.length = 0;
      await sendFor(entry, ops);
    }
    async function sendFor(entry, ops) {
      const sent = live.send(ops);
      changed(live.state);
      const r = await sent;
      if (r.refused.length || r.skipped.length) entry.changes = E.forget(entry, [...r.refused, ...r.skipped]).changes;
    }
    async function undoRedo(dir) {
      const from = dir === 'undo' ? undoSt : redoSt, to = dir === 'undo' ? redoSt : undoSt;
      if (!from.length || !editable() || drag) return;
      const entry = from.pop(), { ops, skipped } = E.revert(entry, state, dir);
      to.push(entry);
      if (skipped) toast(`${skipped} mục đã được người khác sửa sau bạn nên giữ nguyên`);
      if (ops.length) await sendFor(entry, ops);
      else rebuild();
    }
    undoBtn.addEventListener('click', () => undoRedo('undo'));
    redoBtn.addEventListener('click', () => undoRedo('redo'));

    // Title-bar press: shift toggles the board in the selection; otherwise select it and start a drag.
    function pickBoard(e, id) {
      closeMenu();
      if (e.shiftKey) return select(sel.has(id) ? [...sel].filter((x) => x !== id) : [...sel, id]);
      if (!sel.has(id)) select([id]);
      canvas.setPointerCapture(e.pointerId);
      const from = [...sel].map((x) => d.byId(x)).filter(Boolean).map((b) => ({ id: b.id, x: b.x, y: b.y }));
      drag = { pid: e.pointerId, x0: e.clientX, y0: e.clientY, before: state, from, moved: false, raf: 0, dx: 0, dy: 0 };
    }
    // Moves go out once per frame (the outbox folds them), so others watch the board travel.
    const dragOps = (g) => E.moveOps(state, g.from.map((f) => ({ id: f.id, x: f.x + g.dx, y: f.y + g.dy })));
    function sendDrag() {
      drag.raf = 0;
      live.send(dragOps(drag));
      changed(live.state);
    }
    function dragTo(e) {
      const dx = e.clientX - drag.x0, dy = e.clientY - drag.y0;
      if (!drag.moved && Math.hypot(dx, dy) < DRAG_PX) return;
      drag.moved = true;
      drag.dx = dx / view.z;
      drag.dy = dy / view.z;
      drag.raf ||= requestAnimationFrame(sendDrag);
    }
    function endDrag() {
      const g = drag;
      drag = null;
      cancelAnimationFrame(g.raf);
      if (!g.moved) return;
      const ops = dragOps(g);
      act(ops, E.record(g.before, ops));
    }

    function startRename(id) {
      const n = nodes.get(id), b = d.byId(id);
      if (!n || !b || !editable()) return;
      closeMenu();
      renaming?.done(false);
      const inp = h('input', 'dz-rename');
      inp.value = b.name;
      inp.setAttribute('aria-label', 'Tên artboard');
      n.name.after(inp);
      n.name.hidden = true;
      const done = (ok) => {
        if (renaming?.inp !== inp) return;
        renaming = null;
        inp.remove();
        n.name.hidden = false;
        if (ok) act(E.renameOps(state, id, inp.value));
      };
      renaming = { id, inp, done };
      inp.addEventListener('keydown', (e) => {
        e.stopPropagation();
        if (e.key === 'Enter') done(true);
        else if (e.key === 'Escape') done(false);
      });
      inp.addEventListener('blur', () => done(true));
      inp.focus();
      inp.select();
    }

    function remove(ids) {
      const ops = E.deleteOps(state, ids);
      if (!ops.length) return;
      select([]);
      act(ops);
      toast(`Đã xoá ${ops.length} artboard · Ctrl+Z để hoàn tác`);
    }
    function duplicate(id) {
      let nid;
      [nid, idN] = E.freshId(state, me.client, idN);
      act(E.duplicateOps(state, id, nid));
      select([nid]);
    }
    function closeMenu() {
      menu?.el.remove();
      menu = null;
    }
    function openMenu(id, x, y) {
      const b = d.byId(id);
      if (!b || !editable()) return;
      closeMenu();
      if (!sel.has(id)) select([id]);
      const el = h('div', 'dz-menu', root), r = root.getBoundingClientRect(), many = sel.size > 1;
      el.setAttribute('role', 'menu');
      menu = { id, el };
      const items = [
        ['Đổi tên', () => startRename(id)],
        ['Nhân bản', () => duplicate(id)],
        ['Đưa lên trước', () => act(E.stepOps(state, id, -1)), !E.stepOps(state, id, -1).length],
        ['Đưa ra sau', () => act(E.stepOps(state, id, 1)), !E.stepOps(state, id, 1).length],
        ['Đặt làm màn hình bắt đầu', () => act(E.startOps(state, id)), !E.startOps(state, id).length],
        [many ? `Xoá ${sel.size} artboard` : 'Xoá', () => remove([...sel]), false, 'dz-danger'],
      ];
      for (const [label, fn, off, cls] of items) {
        const it = button(el, label, '', 'dz-btn dz-mi' + (cls ? ' ' + cls : ''));
        it.setAttribute('role', 'menuitem');
        it.disabled = Boolean(off);
        it.addEventListener('click', () => { closeMenu(); fn(); });
      }
      el.style.left = px(clamp(x - r.left, 4, r.width - el.offsetWidth - 4));
      el.style.top = px(clamp(y - r.top, 4, r.height - el.offsetHeight - 4));
      el.querySelector('button:not(:disabled)')?.focus();
    }
    canvas.addEventListener('contextmenu', (e) => {
      const head = editable() ? e.target.closest('.dz-head') : null;
      if (!head) return;
      e.preventDefault();
      openMenu(head.parentElement.dataset.id, e.clientX, e.clientY);
    });
    document.addEventListener('pointerdown', (e) => { if (menu && !menu.el.contains(e.target)) closeMenu(); }, true);

    document.addEventListener('keydown', (e) => {
      if (mode || e.target.closest?.('input,textarea,select,[contenteditable]')) return;
      if (e.key === 'Escape' && menu) return closeMenu();
      if (!editable()) return;
      const mod = e.ctrlKey || e.metaKey, k = e.key.toLowerCase();
      if (e.key === ' ') {
        // Space+drag pans even over a title bar; a focused button must not take it.
        e.preventDefault();
        space = true;
        canvas.classList.add('dz-grab');
      } else if (mod && (k === 'z' || k === 'y')) {
        e.preventDefault();
        undoRedo(k === 'y' || e.shiftKey ? 'redo' : 'undo');
      } else if ((e.key === 'Delete' || e.key === 'Backspace') && sel.size && !menu) {
        e.preventDefault();
        remove([...sel]);
      } else if (e.key === 'F2' && sel.size === 1) startRename([...sel][0]);
      else if (e.key === 'Escape' && sel.size) select([]);
    });
    const spaceUp = () => {
      space = false;
      canvas.classList.remove('dz-grab');
    };
    document.addEventListener('keyup', (e) => { if (e.key === ' ') spaceUp(); });
    addEventListener('blur', spaceUp);

    // ---- presence ----
    function sendPresence() {
      if (me?.canEdit) live.presence({ selection: mode ? [mode.id] : [...sel] });
    }
    function paintPeers() {
      const by = new Map();
      for (const p of peers.values()) for (const id of p.sel) if (!by.has(id)) by.set(id, p);
      for (const [id, n] of nodes) {
        const p = by.get(id);
        n.el.classList.toggle('dz-peer', Boolean(p));
        n.tag.textContent = p ? peerName(p) : '';
        if (p) n.el.style.setProperty('--dz-peer', peerColor(p));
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
        const a = h('div', 'dz-avatar', people), name = peerName(p);
        a.style.background = peerColor(p);
        a.textContent = ([...name.trim()][0] || '?').toUpperCase();
        a.title = p.self ? name + ' (bạn)' : name;
      }
      if (list.length > 6) h('div', 'dz-avatar dz-more', people).textContent = '+' + (list.length - 6);
    }
    function onPresence(p) {
      if (p.gone) peers.delete(p.client);
      else peers.set(p.client, { by: p.by, sel: Array.isArray(p.selection) ? p.selection.filter((s) => typeof s === 'string') : [], t: Date.now() });
      paintPeers();
      paintPeople();
    }
    // A presence may arrive after its client's gone, so silent peers expire.
    setInterval(() => {
      let n = 0;
      for (const [client, p] of peers) if (Date.now() - p.t > PEER_TTL) peers.delete(client), n++;
      if (n) paintPeers(), paintPeople();
    }, 5000);

    // ---- sync ----
    function setStatus(text) {
      statusEl.textContent = statusEl.title = text;
      statusEl.hidden = !text;
      statusEl.classList.toggle('dz-lost', text !== '' && text !== 'Đang kết nối…');
    }
    function changed(st) {
      state = st;
      rebuild();
    }
    // Comments (design-comments@1.js): members only; public streams carry none.
    const CM = window.DesignComments?.mount({
      root, bar, side, obar, oBefore: dlBtn, fitBox, nodes, h, button, toast, me: () => me, state: () => state, d: () => d, mode: () => mode,
      busy: () => !mode && Boolean(menu || sel.size),
      open: (id) => (mode ? ((mode.id = id), showBoard(), sendPresence()) : openMode('focus', id)),
      send(ops) {
        const sent = live.send(ops);
        changed(live.state);
        return sent;
      },
    });
    // Text editing in the focus view (design-text@1.js): desktop editors only.
    const TX = window.DesignText?.mount({
      root, over, obar, oBefore: dlBtn, h, button, toast, editable, mode: () => mode, html: (id) => d.html(id),
      reload: () => {
        if (!mode) return;
        // Forced even while held: the frame must show the stored HTML again.
        if (overFrame) overFrame.force = true;
        showBoard();
      },
      refresh: () => { if (mode) showBoard(); },
      // Only the frame that made the edit already shows it; a newer frame must reload.
      shown: (id, html, base) => { if (overFrame?.id === id && overFrame.base === base) overFrame.html = html; },
      send(ops) {
        const sent = live.send(ops);
        changed(live.state);
        return sent;
      },
    });
    const live = window.Live.connect({
      onHello(h0, st) {
        me = h0.me;
        final = h0.final === true;
        exp = exportMode(location.hash, final);
        TX?.hello(h0);
        peers.clear();
        roEl.hidden = Boolean(me?.canEdit);
        gate();
        changed(st);
        autoFit();
        paintPeople();
        sendPresence();
        // Thumbnail render: keep the title, hide controls, status, badge and people.
        if (h0.final) for (const n of bar.children) n.hidden = n !== titleEl;
        if (exp) showExport();
      },
      onBatch: (ops, st) => {
        TX?.batch(ops, live.seq);
        if (me) changed(st);
      },
      onSettle: (refs, st) => (me ? changed(st) : null),
      onPresence,
      onStatus: setStatus,
      onNotice: toast,
      onGone: () => {
        me = live.me;
        roEl.hidden = Boolean(me?.canEdit);
        gate();
        rebuild();
      },
    });

    // Test and debug handle.
    window.__design = {
      get state() { return state; }, get d() { return d; }, get mode() { return mode; }, get overFrame() { return overFrame; },
      view, frames, nodes, live, fit, zoomAt, schedule, openMode, closeMode, goto, sel, select, act, undoRedo, openMenu, startRename,
      get undo() { return undoSt.length; }, get redo() { return redoSt.length; }, comments: CM, text: TX,
    };
  }

  window.DesignCore = { load, visibleFrames, fitView, headRoom, gesture, zoomTo, growDoc, route, withBridge, token, readMessage, editPath, nodeAt, isEditable, textOf, setText, applyTextEdit, hear, fitScale, presentKey, fileName, exportMode, printCSS };
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', init);
  else init();
})();
