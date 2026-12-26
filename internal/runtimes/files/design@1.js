// Artifold Design runtime: a live canvas of HTML artboards, each in a sandboxed blob: iframe (see design spec).
(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const KINDS = { web: [1440, 900], mobile: [390, 844], slide: [1920, 1080], doc: [1200, 1600], other: [1440, 900] };
  const MAX_FRAMES = 12, MIN_FRAME_PX = 120, MAX_H = 10000, GROW_STEP = 32, MAX_GROWS = 3, MINZ = 0.1, FIT_MINZ = 0.02, MAXZ = 2, PEER_TTL = 30000;
  const MAX_NEST = 8, UNDO_MAX = 100, DRAG_PX = 3, EDIT_MIN_W = 640, TAP_PX = 8, TAP_MS = 500, SWIPE_PX = 50;
  const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);
  const own = (o, k) => (isObj(o) && Object.hasOwn(o, k) ? o[k] : undefined);
  const fin = (v, d) => (Number.isFinite(v) ? v : d);
  const size = (v, d) => (Number.isFinite(v) && v >= 1 && v <= MAX_H ? v : d);
  const clamp = (v, lo, hi) => Math.min(hi, Math.max(lo, v));

  // ---- pure core (node-tested) ----

  const NO_COMPS = Object.freeze({});
  let memo = { comps: null, by: new Map() };
  function rendered(html, comps) {
    if (memo.comps !== comps || memo.by.size > 64) memo = { comps, by: new Map() };
    if (!memo.by.has(html)) memo.by.set(html, expand(html, comps));
    return memo.by.get(html);
  }

  // A read view of the live state: non-gone artboards in meta.order, unlisted ones after it by x then id.
  function load(state) {
    const recs = isObj(own(state, 'artboards')) ? state.artboards : {}, html = own(state, 'html');
    const comps = isObj(own(state, 'components')) ? state.components : NO_COMPS;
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
      comps: () => comps,
      view(id) { return rendered(this.html(id), comps); },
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

  const okPath = (p) => Array.isArray(p) && p.length <= 200 && p.every((i) => Number.isInteger(i) && i >= 0);
  // A bridge message, checked; null for anything without the frame's token or of an unknown shape.
  function readMessage(d, tok) {
    if (!isObj(d) || typeof d.t !== 'string' || d.t !== tok) return null;
    switch (d.k) {
      case 'ready': return { k: 'ready' };
      case 'goto': return typeof d.name === 'string' && d.name.length > 0 && d.name.length <= 200 ? { k: 'goto', name: d.name } : null;
      case 'height': return Number.isFinite(d.px) && d.px > 0 ? { k: 'height', px: Math.min(MAX_H, Math.ceil(d.px)) } : null;
      case 'key': return d.key === 'Escape' ? { k: 'key', key: 'Escape' } : null;
      case 'edit': {
        if (!okPath(d.path) || typeof d.old !== 'string' || typeof d.text !== 'string') return null;
        const m = { k: 'edit', path: [...d.path], old: d.old, text: d.text };
        if (d.inst === undefined && d.slot === undefined) return m;
        return Number.isInteger(d.inst) && d.inst >= 0 && typeof d.slot === 'string' && d.slot.length <= 100 ? { ...m, inst: d.inst, slot: d.slot } : null;
      }
      case 'pick': return okPath(d.path) && Number.isInteger(d.inst) && d.inst >= -1 ? { k: 'pick', path: [...d.path], inst: d.inst } : null;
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
    if (!m || (m.k !== 'height' && (f !== over || presenting)) || ((m.k === 'edit' || m.k === 'pick') && !editing)) return null;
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

  const ATTRS = `((?:\\s+[^\\s"'>/=]+(?:\\s*=\\s*(?:"[^"]*"|'[^']*'|[^\\s"'=<>\`]+))?)*)\\s*/?`;
  const TOKEN = new RegExp(`<!--[\\s\\S]*?(?:-->|$)|<(script|style|textarea|title|xmp)\\b${ATTRS}>[\\s\\S]*?(?:</\\1\\s*>|$)|<(/?)([a-zA-Z][\\w:-]*)${ATTRS}>`, 'gi');
  const ATTR = /([^\s"'>/=]+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'=<>`]+)))?/g;
  const VOID = new Set(['area', 'base', 'br', 'col', 'embed', 'hr', 'img', 'input', 'link', 'meta', 'source', 'track', 'wbr']);
  const ENT = { quot: '"', amp: '&', apos: "'", lt: '<', gt: '>', nbsp: '\u00a0' };
  const decode = (s) => s.replace(/&(#x[0-9a-f]+|#\d+|[a-z]+);/gi, (m, e) => (e[0] === '#'
    ? String.fromCodePoint(Number(e[1] === 'x' || e[1] === 'X' ? '0' + e.slice(1) : e.slice(1)) || 0xfffd) : ENT[e.toLowerCase()] ?? m));
  const escText = (s) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;').replace(/'/g, '&#39;');
  const escAttr = (s) => s.replace(/&/g, '&amp;').replace(/"/g, '&quot;');
  function attrsOf(s) {
    const m = new Map();
    for (const a of (s || '').matchAll(ATTR)) if (!m.has(a[1].toLowerCase())) m.set(a[1].toLowerCase(), decode(a[2] ?? a[3] ?? a[4] ?? ''));
    return m;
  }
  const openTag = (tag, attrs) => '<' + tag + [...attrs].map(([k, v]) => ` ${k}="${escAttr(v)}"`).join('') + '>';

  function scan(html, want) {
    const out = [], toks = [...html.matchAll(TOKEN)];
    for (let i = 0; i < toks.length; i++) {
      const t = toks[i];
      if (!t[4] || t[3]) continue;
      const attrs = attrsOf(t[5]), tag = t[4].toLowerCase();
      if (!want(attrs, tag)) continue;
      const openEnd = t.index + t[0].length;
      let depth = 1, j = i + 1;
      if (VOID.has(tag) || t[0].endsWith('/>')) depth = 0;
      for (; depth && j < toks.length; j++) if (toks[j][4]?.toLowerCase() === tag) depth += toks[j][3] ? -1 : 1;
      const close = depth ? null : toks[j - 1];
      out.push({ start: t.index, openEnd, innerEnd: close && close !== t ? close.index : openEnd, end: close && close !== t ? close.index + close[0].length : openEnd, tag, attrs });
      i = depth ? i : j - 1;
    }
    return out;
  }
  const isInst = (a) => a.has('data-component');
  function overridesOf(attrs) {
    try {
      const o = JSON.parse(attrs.get('data-overrides') ?? '{}');
      return isObj(o) ? o : {};
    } catch (_) {
      return {};
    }
  }
  const master = (comps, id) => {
    const c = own(comps, id);
    return isObj(c) && typeof c.html === 'string' ? c : null;
  };
  function fill(html, ov) {
    let out = '', at = 0;
    for (const s of scan(html, (a) => a.has('data-slot') && typeof own(ov, a.get('data-slot')) === 'string')) {
      if (s.end === s.openEnd) continue;
      out += html.slice(at, s.openEnd) + escText(ov[s.attrs.get('data-slot')]).replace(/\u2028/g, '<br>');
      at = s.innerEnd;
    }
    return out + html.slice(at);
  }
  function withStyles(html, css) {
    if (!css.length) return html;
    const st = css.map((c) => '<style>' + c.replace(/<\/style/gi, '<\\/style') + '</style>').join('');
    const at = html.search(/<\/head\s*>/i) >= 0 ? html.search(/<\/head\s*>/i) : html.search(/<body\b/i) >= 0 ? html.search(/<body\b/i)
      : /^\s*(<!doctype[^>]*>)?\s*(<html\b[^>]*>)?/i.exec(html)[0].length;
    return html.slice(0, at) + st + html.slice(at);
  }
  function expand(html, comps, inline = false, only = -1) {
    if (typeof html !== 'string' || !/data-component/i.test(html)) return html;
    const css = new Set(), out = expandInto(html, comps, inline, only, css, 0);
    return withStyles(out, [...css].filter((c) => !(inline && only >= 0 && html.includes(c))));
  }
  function expandInto(html, comps, inline, only, css, depth) {
    if (!/data-component/i.test(html)) return html;
    let out = '', at = 0;
    scan(html, isInst).forEach((el, i) => {
      const c = master(comps, el.attrs.get('data-component'));
      if ((only >= 0 && i !== only) || (!c && !inline) || el.end === el.openEnd) return;
      if (c && typeof c.css === 'string' && c.css) css.add(c.css);
      const attrs = new Map([...el.attrs].filter(([k]) => k !== 'data-component' && k !== 'data-overrides'));
      const inner = c ? fill(c.html, overridesOf(el.attrs)) : html.slice(el.openEnd, el.innerEnd);
      out += html.slice(at, el.start) + (inline ? openTag(el.tag, attrs) : html.slice(el.start, el.openEnd)) +
        (c && !inline && depth < MAX_NEST ? expandInto(inner, comps, false, -1, css, depth + 1) : inner) + '</' + el.tag + '>';
      at = el.end;
    });
    return out + html.slice(at);
  }
  function standalone(html, comps) {
    let out = html, prev = null;
    for (let i = 0; i < 8 && out !== prev; i++) prev = out, out = expand(out, comps, true);
    for (prev = null; out !== prev;) prev = out, out = expand(out, {}, true);
    return out;
  }

  const detach = (html, n, comps) => (Number.isInteger(n) && n >= 0 && scan(html, isInst).length > n ? expand(html, comps, true, n) : null);
  function overrideEdit(html, n, slot, old, text) {
    const el = scan(html, isInst)[n];
    if (!el) return null;
    const ov = overridesOf(el.attrs);
    if (Object.hasOwn(ov, slot) && ov[slot] !== old) return null;
    const attrs = new Map(el.attrs).set('data-overrides', JSON.stringify({ ...ov, [slot]: text }));
    return html.slice(0, el.start) + openTag(el.tag, attrs) + html.slice(el.openEnd);
  }
  function fromArtboard(html) {
    const css = [], body = scan(html, (_, tag) => tag === 'body')[0];
    const bodyEnd = body && (body.end > body.openEnd || /<\/body\s*>/i.test(html)) ? body.innerEnd : html.length;
    let src = body ? html.slice(body.openEnd, bodyEnd) : html.replace(/<!doctype[^>]*>|<\/?html\b[^>]*>|<head\b[\s\S]*?<\/head\s*>/gi, (m) => {
      for (const s of m.matchAll(/<style\b[^>]*>([\s\S]*?)<\/style\s*>/gi)) css.push(s[1]);
      return '';
    });
    if (body) for (const s of html.slice(0, body.start).matchAll(/<style\b[^>]*>([\s\S]*?)<\/style\s*>/gi)) css.push(s[1]);
    src = src.replace(/<style\b[^>]*>([\s\S]*?)<\/style\s*>/gi, (_, c) => (css.push(c), ''));
    return { html: src.trim(), css: css.map((c) => c.trim()).filter(Boolean).join('\n') };
  }
  function extract(html, path, id, parse = (s) => new DOMParser().parseFromString(s, 'text/html')) {
    const doc = path.length ? parse(html) : null, n = doc?.body ? nodeAt(doc.body, path) : null;
    if (!n || n.closest('[data-component]')) return null;
    const fragment = n.outerHTML, w = doc.createElement('div');
    w.setAttribute('data-component', id);
    n.replaceWith(w);
    return { html: (doc.doctype ? '<!DOCTYPE ' + doc.doctype.name + '>' : '') + doc.documentElement.outerHTML, fragment };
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
  const peerName = (p) => (typeof p.by?.name === 'string' && p.by.name) || loc('Thành viên');

  function init() {
    const root = document.getElementById('design');
    if (!root) return;
    if (!window.Live) {
      root.textContent = loc('Thiếu _rt/live@1.js');
      return;
    }
    const vpm = document.querySelector('meta[name=viewport]');
    if (vpm && !/maximum-scale/.test(vpm.content)) vpm.content += ', viewport-fit=cover, maximum-scale=1';
    root.classList.add('dz-on');
    root.setAttribute('aria-label', loc('Thiết kế'));
    root.replaceChildren();

    const bar = h('div', 'dz-bar', root), titleEl = h('div', 'dz-title', bar);
    const zoomG = h('div', 'dz-grp', bar);
    const zOut = button(zoomG, '−', loc('Thu nhỏ'), 'dz-btn dz-zstep'), zPct = button(zoomG, '100%', loc('Về 100%'), 'dz-btn dz-zstep');
    const zIn = button(zoomG, '+', loc('Phóng to'), 'dz-btn dz-zstep'), zFit = button(zoomG, loc('Vừa màn hình'), loc('Vừa màn hình'), 'dz-btn dz-icon');
    zFit.dataset.icon = '⤢';
    const editG = h('div', 'dz-grp', bar), undoBtn = button(editG, '↶', loc('Hoàn tác (Ctrl+Z)')), redoBtn = button(editG, '↷', loc('Làm lại (Ctrl+Y)'));
    const runG = h('div', 'dz-grp', bar);
    const protoBtn = button(runG, loc('Chạy thử'), loc('Chạy thử nguyên mẫu')), presentBtn = button(runG, loc('Trình chiếu'), loc('Trình chiếu các slide'));
    const side = h('div', 'dz-side', bar), statusEl = h('div', 'dz-status', side), roEl = h('div', 'dz-status dz-ro', side);
    const people = h('div', 'dz-people', side);
    roEl.textContent = loc('Chỉ xem');
    const canvas = h('div', 'dz-canvas', root), world = h('div', 'dz-world', canvas), emptyEl = h('div', 'dz-empty', canvas);
    canvas.setAttribute('aria-label', loc('Khung vẽ'));
    emptyEl.textContent = loc('Chưa có artboard nào');
    const over = h('div', 'dz-over', root), obar = h('div', 'dz-obar', over);
    const backBtn = button(obar, loc('‹ Quay lại'), loc('Quay lại')), oname = h('div', 'dz-oname', obar);
    const prevBtn = button(obar, '‹', loc('Trang trước')), counter = h('div', 'dz-count', obar), nextBtn = button(obar, '›', loc('Trang sau'));
    counter.setAttribute('aria-live', 'polite');
    over.tabIndex = -1;
    const dlBtn = button(obar, loc('Tải .html'), loc('Tải artboard dạng .html')), pngBtn = button(obar, loc('Tải PNG'), loc('Tải artboard dạng PNG')), exitBtn = button(obar, loc('Thoát'), loc('Thoát (Esc)'));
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
      const html = d.html(b.id), view = d.view(b.id), tok = token();
      // Stored HTML is a JS string: decode it as UTF-8 even without a meta charset.
      const url = URL.createObjectURL(new Blob([withBridge(view, tok, edit)], { type: 'text/html;charset=utf-8' }));
      const el = document.createElement('iframe');
      el.setAttribute('sandbox', 'allow-scripts allow-forms allow-modals');
      el.setAttribute('referrerpolicy', 'no-referrer');
      el.className = 'dz-frame';
      el.title = b.name;
      // Non-interactive frames must not trap keyboard focus.
      if (!focusable) el.tabIndex = -1;
      el.src = url;
      return { el, url, tok, html, view, id: b.id, edit };
    }
    const stale = (f) => f.html !== d.html(f.id) || f.view !== d.view(f.id);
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
      for (const [id, f] of frames) if (!want.has(id) || stale(f)) dropCanvasFrame(id);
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
      const tag = h('span', 'dz-tag', head), more = button(head, '⋯', loc('Thao tác'), 'dz-hbtn dz-mbtn');
      const open = button(head, loc('Mở'), loc('Mở lớn'), 'dz-hbtn'), dl = button(head, '⤓', loc('Tải .html'), 'dz-hbtn');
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
      titleEl.textContent = d.title || document.title || loc('Thiết kế');
      const seen = new Set();
      boards.forEach((b, i) => {
        let n = nodes.get(b.id);
        if (!n) nodes.set(b.id, n = makeNode(b.id));
        seen.add(b.id);
        Object.assign(n.el.style, { left: px(b.x), top: px(b.y), width: px(b.w), height: px(heightOf(b)), zIndex: String(boards.length - i) });
        n.name.textContent = n.ph.textContent = b.name || loc('Không tên');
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
      KP.paint();
    }

    function paint() {
      frame = 0;
      world.style.transform = `translate(${view.x}px,${view.y}px) scale(${view.z})`;
      root.style.setProperty('--dz-z', view.z);
      zPct.textContent = Math.round(view.z * 100) + '%';
      heads();
      if (me) viewMoved();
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
      if (!applying) unfollow();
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
      if (!applying) unfollow();
      mode = null;
      TX?.leave();
      dropOver();
      CM?.over(null);
      over.hidden = true;
      bar.inert = canvas.inert = false;
      if (document.fullscreenElement) document.exitFullscreen().catch(() => {});
      syncFrames();
      sendPresence();
      KP.paint();
    }
    function showBoard() {
      let b = d.byId(mode.id);
      if (mode.k === 'present') {
        const list = slides(), i = list.findIndex((s) => s.id === mode.id);
        if (!list.length) {
          closeMode();
          return toast(loc('Không còn slide nào để trình chiếu'));
        }
        if (i < 0) b = list[0], mode.id = b.id;
        counter.textContent = `${Math.max(i, 0) + 1} / ${list.length}`;
      }
      if (!b) {
        closeMode();
        return toast(loc('Artboard này đã bị xoá'));
      }
      oname.textContent = b.name || loc('Không tên');
      backBtn.hidden = mode.k !== 'proto';
      backBtn.disabled = !mode.path.length;
      prevBtn.hidden = nextBtn.hidden = counter.hidden = mode.k !== 'present';
      strip.hidden = mode.k !== 'focus';
      pngBtn.hidden = !pngOn();
      const ed = Boolean(TX?.on) && mode.k === 'focus';
      const old = overFrame && stale(overFrame) && !TX?.hold(overFrame.el);
      if (!overFrame || overFrame.id !== b.id || old || overFrame.edit !== ed || overFrame.force) {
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
      KP.paint();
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
        const n = button(strip, b.name || loc('Không tên'), loc('Mở ') + (b.name || 'artboard'), 'dz-chip');
        n.setAttribute('aria-current', String(b.id === cur));
        n.addEventListener('click', () => { mode.id = b.id; showBoard(); sendPresence(); });
      }
    }
    function goto(name) {
      const b = d.byName(name);
      if (!b) return toast(loc(`Không có artboard tên “{0}”`, name));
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
      else if (m.k === 'pick') KP.pick(f, m);
      else if (m.k === 'key' && !CM?.escape() && !TX?.escape()) closeMode();
    });
    // A frame held stale while typing (text mode) catches up once the person uses the page around it.
    document.addEventListener('click', () => { if (mode && overFrame && stale(overFrame)) showBoard(); });

    function download(id) {
      TX?.writer.flush();
      const b = d.byId(id);
      if (!b) return;
      const a = h('a', '', root), url = URL.createObjectURL(new Blob(['\ufeff' + standalone(d.html(id), d.comps())], { type: 'text/html;charset=utf-8' }));
      a.href = url;
      a.download = fileName(b.name);
      a.click();
      a.remove();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
    }

    const KP = (() => {
      const barBtn = button(editG, loc('Thành phần'), loc('Thành phần (component)')), oBtn = button(obar, loc('Thành phần'), loc('Thành phần (component)'));
      const mkBtn = button(obar, loc('Tạo component'), loc('Tạo component từ khối đã chọn (Alt+bấm để chọn khối)'));
      const unBtn = button(obar, loc('Tách khỏi component'), loc('Tách khỏi component (Alt+bấm một khối trong component)'));
      for (const b of [oBtn, mkBtn, unBtn]) obar.insertBefore(b, dlBtn);
      const panel = h('div', 'dz-kpanel', root), head = h('div', 'dz-chead', panel), title = h('div', 'dz-ctitle', head);
      const closeBtn = button(head, '×', loc('Đóng')), list = h('div', 'dz-klist', panel);
      title.textContent = loc('Thành phần');
      panel.setAttribute('role', 'dialog');
      panel.setAttribute('aria-label', loc('Thành phần'));
      panel.hidden = mkBtn.hidden = unBtn.hidden = oBtn.hidden = true;
      let picked = null, editing = null;
      const named = (c) => (typeof c.name === 'string' && c.name) || loc('Không tên');
      function paint() {
        const on = editable();
        barBtn.hidden = !on;
        oBtn.hidden = !on || mode?.k !== 'focus';
        if (!on) panel.hidden = true;
        const tx = on && Boolean(TX?.on) && mode?.k === 'focus', p = tx && picked?.f === overFrame ? picked : null;
        mkBtn.hidden = unBtn.hidden = !tx;
        mkBtn.disabled = !p || p.inst >= 0;
        unBtn.disabled = !p || p.inst < 0;
        if (!panel.hidden && !editing) fillList();
      }
      function fillList() {
        list.replaceChildren();
        const all = Object.entries(d.comps()).filter(([, c]) => isObj(c));
        if (!all.length) h('div', 'dz-cnote', list).textContent = loc('Chưa có component. Tạo từ menu ⋯ của artboard, hoặc Alt+bấm một khối khi sửa chữ.');
        for (const [id, c] of all) {
          const row = h('div', 'dz-krow', list), name = h('span', 'dz-kname', row);
          name.textContent = named(c);
          const ins = button(row, loc('Chèn'), loc('Chèn vào artboard đang mở')), ed = button(row, loc('Sửa'), loc('Sửa ') + named(c));
          ins.disabled = mode?.k !== 'focus';
          ins.addEventListener('click', () => insert(id));
          ed.addEventListener('click', () => edit(id));
          button(row, loc('Xoá'), loc('Xoá ') + named(c)).addEventListener('click', () => {
            act([{ op: 'delete', coll: 'components', id }]);
            toast(loc('Đã xoá ') + named(c) + loc('. Các bản sao của nó sẽ trống hoặc hiện nội dung đã lưu; Ctrl+Z để hoàn tác.'));
          });
        }
      }
      function edit(id) {
        const c = d.comps()[id];
        if (!isObj(c)) return;
        editing = id;
        list.replaceChildren();
        const field = (label, v, tag) => {
          const n = h(tag, 'dz-cinput', list);
          n.value = typeof v === 'string' ? v : '';
          n.setAttribute('aria-label', label);
          n.placeholder = label;
          if (tag === 'textarea') n.rows = 8;
          return n;
        };
        const nm = field(loc('Tên'), c.name, 'input'), ht = field(loc('HTML (data-slot="tên" cho chữ thay được)'), c.html, 'textarea'), cs = field('CSS', c.css, 'textarea');
        const row = h('div', 'dz-crow', list), save = button(row, loc('Lưu'), loc('Lưu component')), cancel = button(row, loc('Huỷ'), loc('Huỷ'));
        const done = () => { editing = null; fillList(); };
        cancel.addEventListener('click', done);
        save.addEventListener('click', () => {
          const name = [...nm.value.trim()].slice(0, 100).join('');
          if (!name) return toast(loc('Component cần có tên'));
          if (!d.comps()[id]) return done();
          act([{ op: 'patch', coll: 'components', id, fields: { name, html: ht.value, css: cs.value } }]);
          done();
        });
        nm.focus();
      }
      async function writeHtml(id, html, extra = []) {
        if (TX?.writer.busy) return toast(loc('Đang lưu, thử lại sau giây lát'));
        const base = overFrame?.id === id && overFrame.html === d.html(id) ? overFrame.base : null;
        const op = { op: 'patch', coll: 'html', id, fields: { html } };
        if (base?.seq) op.if_seq = base.seq;
        const ops = [...extra, op], entry = E.record(state, ops);
        undoSt.push(entry);
        if (undoSt.length > UNDO_MAX) undoSt.shift();
        redoSt.length = 0;
        const r = await live.send(ops);
        if (r.ok && r.seq) TX?.writer.batch([op], r.seq);
        changed(live.state);
        if (r.refused?.length || r.skipped?.length) {
          entry.changes = E.forget(entry, [...r.refused, ...r.skipped]).changes;
          toast(loc('Artboard vừa được sửa ở nơi khác, thử lại nhé'));
        }
      }
      function insert(cid) {
        if (mode?.k !== 'focus' || !editable()) return;
        const html = d.html(mode.id), tag = `<div data-component="${escAttr(cid)}"></div>`;
        let at = -1;
        for (const m of html.matchAll(/<\/body\s*>/gi)) at = m.index;
        writeHtml(mode.id, at < 0 ? html + tag : html.slice(0, at) + tag + html.slice(at));
      }
      const newId = () => {
        let id;
        [id, idN] = E.freshId(state, me.client, idN);
        return id;
      };
      const nextName = () => 'Component ' + (Object.keys(d.comps()).length + 1);
      function make() {
        const p = picked;
        if (!p || p.f !== overFrame || p.inst >= 0 || !editable()) return;
        const cid = newId(), r = extract(overFrame.html, p.path, cid);
        if (!r) return toast(loc('Không tạo được component từ khối này'));
        picked = null;
        const m = fromArtboard(standalone(r.fragment, d.comps()));
        writeHtml(overFrame.id, r.html, [{ op: 'set', coll: 'components', id: cid, data: { name: nextName(), html: m.html, css: m.css } }]);
        toast(loc('Đã tạo component · sửa và chèn ở bảng Thành phần'));
      }
      function split() {
        const p = picked;
        if (!p || p.f !== overFrame || p.inst < 0 || !editable()) return;
        const html = detach(overFrame.html, p.inst, d.comps());
        if (html === null) return toast(loc('Không tìm thấy component này nữa'));
        picked = null;
        writeHtml(overFrame.id, html);
      }
      barBtn.addEventListener('click', () => { panel.hidden = !panel.hidden; paint(); });
      oBtn.addEventListener('click', () => { panel.hidden = !panel.hidden; paint(); });
      closeBtn.addEventListener('click', () => { panel.hidden = true; editing = null; });
      mkBtn.addEventListener('click', make);
      unBtn.addEventListener('click', split);
      return {
        paint,
        pick(f, m) {
          picked = { f, path: m.path, inst: m.inst };
          paint();
        },
        fromBoard(id) {
          const b = d.byId(id);
          if (!b || !editable()) return;
          const m = fromArtboard(standalone(d.html(id), d.comps()));
          act([{ op: 'set', coll: 'components', id: newId(), data: { name: [...(b.name || nextName())].slice(0, 100).join(''), html: m.html, css: m.css } }]);
          toast(loc('Đã tạo component · chèn vào artboard khác ở bảng Thành phần'));
          panel.hidden = false;
          paint();
        },
      };
    })();

    // ---- editing ----
    // Phones and viewers keep view, pan and zoom; moving and menus need a mouse and room.
    const editable = () => Boolean(E && me?.canEdit && matchMedia('(pointer: fine)').matches && innerWidth >= EDIT_MIN_W);
    function gate() {
      const on = editable();
      root.classList.toggle('dz-edit', on);
      editG.hidden = !on;
      KP.paint();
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
      if (skipped) toast(loc(`{0} mục đã được người khác sửa sau bạn nên giữ nguyên`, skipped));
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
      inp.setAttribute('aria-label', loc('Tên artboard'));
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
      toast(loc(`Đã xoá {0} artboard · Ctrl+Z để hoàn tác`, ops.length));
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
        [loc('Đổi tên'), () => startRename(id)],
        [loc('Nhân bản'), () => duplicate(id)],
        [loc('Đưa lên trước'), () => act(E.stepOps(state, id, -1)), !E.stepOps(state, id, -1).length],
        [loc('Đưa ra sau'), () => act(E.stepOps(state, id, 1)), !E.stepOps(state, id, 1).length],
        [loc('Đặt làm màn hình bắt đầu'), () => act(E.startOps(state, id)), !E.startOps(state, id).length],
        [loc('Tạo component'), () => KP.fromBoard(id), many],
        [loc('Tải .html'), () => download(id), many],
        [many ? loc(`Xoá {0} artboard`, sel.size) : loc('Xoá'), () => remove([...sel]), false, 'dz-danger'],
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
    const views = new Map(), followers = new Set();
    let lead = null, idleTimer = 0, applying = false, lastView = '';
    const followBar = h('div', 'dz-follow-bar', root), followText = h('span', '', followBar);
    const stopFollow = button(followBar, loc('Dừng'), loc('Dừng theo dõi'));
    const followedEl = h('div', 'dz-followed', root);
    followBar.setAttribute('role', 'status');
    followedEl.setAttribute('role', 'status');
    followBar.hidden = followedEl.hidden = true;
    function viewNow() {
      const r = canvas.getBoundingClientRect(), v = {
        x: clamp(Math.round((r.width / 2 - view.x) / view.z), -1e6, 1e6),
        y: clamp(Math.round((r.height / 2 - view.y) / view.z), -1e6, 1e6),
        z: Math.round(view.z * 1000) / 1000,
      };
      if (mode) v.artboard = mode.id;
      if (lead) v.follow = lead;
      return v;
    }
    function sendPresence() {
      clearTimeout(idleTimer);
      idleTimer = 0;
      if (me && !final) live.presence({ selection: me.canEdit ? (mode ? [mode.id] : [...sel]) : [], view: viewNow() });
    }
    function viewMoved() {
      const key = JSON.stringify(viewNow());
      if (key === lastView) return;
      lastView = key;
      if (lead || followers.size) return sendPresence();
      if (!idleTimer) idleTimer = setTimeout(sendPresence, 500);
    }
    function applyLead(v) {
      const r = canvas.getBoundingClientRect(), z = clamp(Number(v.z) || 1, FIT_MINZ, MAXZ);
      Object.assign(view, { x: r.width / 2 - (Number(v.x) || 0) * z, y: r.height / 2 - (Number(v.y) || 0) * z, z });
      schedule();
      const b = typeof v.artboard === 'string' ? d.byId(v.artboard) : null;
      applying = true;
      try {
        if (b && (mode?.k !== 'focus' || mode.id !== b.id)) openMode('focus', b.id);
        else if (!b && mode) closeMode();
      } finally {
        applying = false;
      }
    }
    function follow(client) {
      if (final || client === lead) return unfollow();
      lead = client;
      moved = true;
      if (views.has(client)) applyLead(views.get(client));
      paintFollow();
      sendPresence();
    }
    function unfollow() {
      if (!lead) return;
      lead = null;
      paintFollow();
      sendPresence();
    }
    function paintFollow() {
      for (const c of followers) if (!peers.has(c)) followers.delete(c);
      followBar.hidden = final || !lead;
      if (lead) followText.textContent = loc(`Đang theo dõi {0} · Esc để dừng`, peerName(peers.get(lead) || {}));
      followedEl.hidden = final || !followers.size;
      followedEl.textContent = followers.size > 1 ? loc(`Bạn đang được theo dõi · {0}`, followers.size) : loc('Bạn đang được theo dõi');
    }
    stopFollow.addEventListener('click', unfollow);
    for (const b of [zOut, zPct, zIn, zFit]) b.addEventListener('click', unfollow);
    canvas.addEventListener('pointerdown', unfollow);
    canvas.addEventListener('wheel', unfollow);
    document.addEventListener('keydown', (e) => { if (e.key === 'Escape') unfollow(); });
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
        list.push({ ...p, client });
      }
      for (const p of list.slice(0, 6)) {
        const a = h('div', 'dz-avatar', people), name = peerName(p);
        a.style.background = peerColor(p);
        a.textContent = ([...name.trim()][0] || '?').toUpperCase();
        a.title = p.self ? name + loc(' (bạn)') : name;
        if (p.self) continue;
        a.dataset.client = p.client;
        a.setAttribute('role', 'button');
        a.setAttribute('aria-label', loc('Theo dõi ') + name);
        a.tabIndex = 0;
        a.addEventListener('click', () => follow(p.client));
        a.addEventListener('keydown', (e) => {
          if (e.key !== 'Enter' && e.key !== ' ') return;
          e.preventDefault();
          e.stopPropagation();
          follow(p.client);
        });
      }
      if (list.length > 6) h('div', 'dz-avatar dz-more', people).textContent = '+' + (list.length - 6);
    }
    function onPresence(p) {
      if (p.gone) peers.delete(p.client);
      else peers.set(p.client, { by: p.by, sel: Array.isArray(p.selection) ? p.selection.filter((s) => typeof s === 'string') : [], t: Date.now() });
      const v = !p.gone && isObj(p.view) ? p.view : null;
      if (v) views.set(p.client, v);
      else views.delete(p.client);
      if (v && v.follow === me?.client) followers.add(p.client);
      else followers.delete(p.client);
      if (p.client === lead && p.gone) unfollow();
      else if (p.client === lead && v) applyLead(v);
      paintPeers();
      paintPeople();
      paintFollow();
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
      statusEl.classList.toggle('dz-lost', text !== '' && text !== loc('Đang kết nối…'));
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
      ask: (m) => overFrame?.el.contentWindow?.postMessage(m, '*'),
      // Only the frame that made the edit already shows it; a newer frame must reload.
      shown: (id, html, base) => { if (overFrame?.id === id && overFrame.base === base) overFrame.html = html, overFrame.view = rendered(html, d.comps()); },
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
        views.clear();
        followers.clear();
        lead = null;
        paintFollow();
        roEl.hidden = Boolean(me?.canEdit);
        roEl.textContent = me?.locked ? loc('Đã chốt') : loc('Chỉ xem');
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
      onLocking: () => TX?.locking(),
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
      view, frames, xframes, nodes, live, fit, zoomAt, schedule, openMode, closeMode, goto, sel, select, act, undoRedo, openMenu, startRename,
      get undo() { return undoSt.length; }, get redo() { return redoSt.length; }, comments: CM, text: TX,
    };
  }

  window.DesignCore = { expand, standalone, detach, overrideEdit, fromArtboard, extract, load, visibleFrames, fitView, headRoom, gesture, zoomTo, growDoc, route, withBridge, token, readMessage, editPath, nodeAt, isEditable, textOf, setText, applyTextEdit, hear, fitScale, presentKey, fileName, exportMode, printCSS };
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', init);
  else init();
})();
