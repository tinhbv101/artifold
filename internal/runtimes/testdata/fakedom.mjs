import vm from 'node:vm';

// Boots runtime sources on a minimal fake DOM with manual timers and a fake EventSource.
export function boot(srcs, rootId, opts = {}) {
  const timers = [], streams = [], posts = [], winOn = {}, docOn = {};
  let now = 1000, tid = 0;
  const collection = (arr) => new Proxy(arr, {
    get(t, k) {
      if (k === 'length' || k === Symbol.iterator) return Reflect.get(t, k);
      if (k === 'item') return (i) => t[i] ?? null;
      return typeof k === 'string' && /^\d+$/.test(k) ? t[k] : undefined;
    },
  });
  class El {
    constructor(tag) {
      this.tagName = String(tag).toUpperCase();
      this.kids = [];
      this.style = { setProperty() {}, removeProperty() {} };
      this.dataset = {};
      this.attrs = {};
      this.hidden = false;
      this.textContent = '';
      this.value = '';
      const cls = this.cls = new Set();
      this.classList = { add: (...c) => c.forEach((x) => cls.add(x)), remove: (...c) => c.forEach((x) => cls.delete(x)),
        toggle: (c, on = !cls.has(c)) => (on ? cls.add(c) : cls.delete(c), on), contains: (c) => cls.has(c) };
    }
    get className() { return [...this.cls].join(' '); }
    set className(v) { this.cls.clear(); String(v).split(/\s+/).filter(Boolean).forEach((c) => this.cls.add(c)); }
    get children() { return collection(this.kids); }
    get firstChild() { return this.kids[0] || null; }
    get lastChild() { return this.kids.at(-1) || null; }
    get childNodes() { return this.children; }
    appendChild(c) { this.kids.push(c); c.parentNode = this; return c; }
    append(...c) { c.forEach((x) => typeof x === 'object' && this.appendChild(x)); }
    prepend(c) { this.kids.unshift(c); c.parentNode = this; }
    insertBefore(c) { return this.appendChild(c); }
    replaceChildren(...c) { this.kids = []; this.append(...c); }
    after(n) { const kids = this.parentNode.kids; kids.splice(kids.indexOf(this) + 1, 0, n); n.parentNode = this.parentNode; }
    remove() {}
    replaceWith(n) {
      const kids = this.parentNode?.kids, i = kids ? kids.indexOf(this) : -1;
      if (i >= 0) { kids[i] = n; n.parentNode = this.parentNode; }
    }
    setAttribute(k, v) { this.attrs[k] = v; }
    getAttribute(k) { return this.attrs[k] ?? null; }
    removeAttribute(k) { delete this.attrs[k]; }
    toggleAttribute() {}
    addEventListener(type, fn) { ((this._on ??= {})[type] ??= []).push(fn); }
    removeEventListener() {}
    fire(type, e = {}) { for (const fn of this._on?.[type] || []) fn(e); }
    getBoundingClientRect() { return { left: 0, top: 0, right: 800, bottom: 600, width: 800, height: 600, x: 0, y: 0 }; }
    get clientWidth() { return 800; }
    get clientHeight() { return 600; }
    get offsetWidth() { return 100; }
    get offsetHeight() { return 40; }
    querySelector() { return null; }
    querySelectorAll() { return []; }
    contains() { return false; }
    closest() { return null; }
    focus() {}
    blur() {}
    click() { this.fire('click', { target: this }); }
    select() {}
    scrollTo() {}
    setSelectionRange(a, b) { this.selectionStart = a; this.selectionEnd = b; }
    setPointerCapture() {}
  }
  class EventSource {
    constructor(url) { this.url = url; this.h = {}; this.closed = false; streams.push(this); }
    addEventListener(name, fn) { this.h[name] = fn; }
    close() { this.closed = true; }
    emit(name, data) { this.h[name]?.({ data: JSON.stringify(data) }); }
  }
  const root = new El('div');
  const window = {};
  const ctx = {
    window, EventSource, AbortController, AbortSignal, Element: El, Math, JSON, TextEncoder, performance: { now: () => now },
    Date: Object.assign(function (...a) { return new globalThis.Date(...(a.length ? a : [now])); }, { now: () => now }),
    document: {
      readyState: 'complete', addEventListener: (type, fn) => { (docOn[type] ??= []).push(fn); }, getElementById: (id) => (id === rootId ? root : null),
      querySelector: () => null, querySelectorAll: () => [], createElement: (t) => new El(t), createElementNS: (_, t) => new El(t),
      createTextNode: (t) => ({ tagName: '#TEXT', className: '', textContent: String(t), children: [] }),
      body: new El('body'), head: new El('head'), title: '', baseURI: 'http://localhost/p/abc/x',
      currentScript: opts.currentScript ? { src: opts.currentScript, after(...n) { this.next = n; } } : null,
    },
    location: { pathname: '/p/abc/x', href: 'http://localhost/p/abc/x', hash: opts.hash ?? '', search: '' },
    CSS: { escape: (s) => String(s) },
    URL: { createObjectURL: () => 'blob:' + ++tid, revokeObjectURL() {} }, Blob, crypto: globalThis.crypto,
    innerWidth: 1280, innerHeight: 960, devicePixelRatio: 1,
    matchMedia: (q) => ({ matches: Boolean(opts.media?.(q)), addEventListener() {} }),
    ResizeObserver: class { observe() {} unobserve() {} disconnect() {} },
    getComputedStyle: () => ({ getPropertyValue: () => '' }),
    requestAnimationFrame: (fn) => ctx.setTimeout(fn, 16), cancelAnimationFrame: (id) => ctx.clearTimeout(id),
    setTimeout: (fn, ms = 0) => { timers.push({ id: ++tid, at: now + ms, fn }); return tid; },
    clearTimeout: (id) => { const i = timers.findIndex((t) => t.id === id); if (i >= 0) timers.splice(i, 1); },
    setInterval: (fn, ms) => { const t = { id: ++tid, at: now + ms, fn: () => { t.at = now + ms; timers.push(t); fn(); } }; timers.push(t); return t.id; },
    clearInterval: (id) => ctx.clearTimeout(id),
    addEventListener: (type, fn) => { (winOn[type] ??= []).push(fn); }, removeEventListener() {},
    fetch: async (url, init) => { posts.push({ url, init }); return opts.fetch ? opts.fetch(url, init) : { ok: true, status: 200, json: async () => ({}) }; },
  };
  ctx.window = Object.assign(window, { visualViewport: null });
  vm.createContext(ctx);
  for (const src of srcs) vm.runInContext(src, ctx);
  async function tick(ms) {
    const end = now + ms;
    for (;;) {
      await new Promise((r) => setImmediate(r));
      timers.sort((a, b) => a.at - b.at);
      const t = timers[0];
      if (!t || t.at > end) break;
      timers.shift();
      now = Math.max(now, t.at);
      t.fn();
    }
    now = end;
    await new Promise((r) => setImmediate(r));
  }
  // First element under root with all the given classes.
  function find(...cls) {
    const walk = (n) => {
      if (cls.every((c) => n.cls?.has(c))) return n;
      for (const c of n.children || []) { const r = walk(c); if (r) return r; }
      return null;
    };
    return walk(root);
  }
  // Calls every window listener for type, as a dispatched event would.
  const emit = (type, e) => (winOn[type] || []).forEach((fn) => fn(e));
  const emitDoc = (type, e) => (docOn[type] || []).forEach((fn) => fn(e));
  return { window, context: ctx, root, streams, posts, tick, find, emit, emitDoc, head: ctx.document.head, script: ctx.document.currentScript };
}
