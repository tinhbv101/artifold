import { readFileSync } from 'node:fs';
import vm from 'node:vm';
import { boot } from './fakedom.mjs';

const HERE = new URL('../files/', import.meta.url);
export const read = (f, dir = HERE) => readFileSync(new URL(f, dir), 'utf8');
export const EDITOR = { id: 1, name: 'An', color: '#3a6ea5', canEdit: true, client: 'c1' };
export const VIEWER = { id: 0, name: '', canEdit: false, client: 'r1' };
const ORIGIN = 'http://localhost/r/';

const kebab = (k) => k.replace(/[A-Z]/g, (c) => '-' + c.toLowerCase());

class Text {
  constructor(t) { this.nodeType = 3; this.nodeName = '#text'; this.nodeValue = String(t); this.parentNode = null; this.childNodes = []; }
  get textContent() { return this.nodeValue; }
  get length() { return this.nodeValue.length; }
  get parentElement() { return this.parentNode; }
  remove() { detach(this); }
}
function detach(n) {
  const kids = n.parentNode?.childNodes, doc = n.ownerDocument, had = doc?.activeElement;
  if (kids && had && n.contains(had)) {
    doc.activeElement = null;
    had.fire('focusout');
  }
  if (kids) kids.splice(kids.indexOf(n), 1);
  n.parentNode = null;
}
export class El {
  constructor(tag, ns) {
    this.nodeType = 1;
    this.namespaceURI = ns || 'http://www.w3.org/1999/xhtml';
    this.nodeName = this.tagName = ns ? String(tag) : String(tag).toUpperCase();
    this.childNodes = [];
    this.parentNode = null;
    this.attrs = {};
    this.dataset = {};
    this.style = { setProperty() {} };
    this.on = {};
    this.value = '';
    this.hidden = false;
    const cls = this.cls = new Set();
    this.classList = { add: (...c) => c.forEach((x) => cls.add(x)), remove: (...c) => c.forEach((x) => cls.delete(x)),
      toggle: (c, on = !cls.has(c)) => (on ? cls.add(c) : cls.delete(c), on), contains: (c) => cls.has(c) };
  }
  get className() { return [...this.cls].join(' '); }
  set className(v) { this.cls.clear(); String(v).split(/\s+/).filter(Boolean).forEach((c) => this.cls.add(c)); }
  get children() { return this.childNodes.filter((n) => n.nodeType === 1); }
  get firstChild() { return this.childNodes[0] || null; }
  get nextSibling() { const k = this.parentNode?.childNodes || []; return k[k.indexOf(this) + 1] || null; }
  get parentElement() { return this.parentNode; }
  get isConnected() { return this.root === true || Boolean(this.parentNode?.isConnected); }
  get textContent() { return this.childNodes.map((n) => n.textContent).join(''); }
  set textContent(v) { this.replaceChildren(...(v === '' || v == null ? [] : [String(v)])); }
  append(...list) { for (const n of list) this.insertBefore(n, null); }
  appendChild(n) { this.insertBefore(n, null); return n; }
  prepend(n) { this.insertBefore(n, this.firstChild); }
  insertBefore(n0, ref) {
    const n = typeof n0 === 'object' ? n0 : new Text(n0);
    if (n.parentNode) detach(n);
    this.childNodes.splice(ref ? this.childNodes.indexOf(ref) : this.childNodes.length, 0, n);
    n.parentNode = this;
    return n;
  }
  replaceChildren(...list) { for (const n of [...this.childNodes]) detach(n); this.append(...list); }
  replaceWith(n) { this.parentNode.insertBefore(n, this); detach(this); }
  after(n) { this.parentNode.insertBefore(n, this.nextSibling); }
  remove() { detach(this); }
  setAttribute(k, v) { this.attrs[k] = String(v); }
  getAttribute(k) {
    if (k.startsWith('data-')) { const d = Object.entries(this.dataset).find(([n]) => 'data-' + kebab(n) === k); if (d) return String(d[1]); }
    if (k === 'contenteditable') return this.contentEditable ?? null;
    if (k === 'href' && this.href) return this.href;
    return this.attrs[k] ?? null;
  }
  hasAttribute(k) { return this.getAttribute(k) !== null; }
  removeAttribute(k) { delete this.attrs[k]; }
  addEventListener(type, fn) { (this.on[type] ??= []).push(fn); }
  removeEventListener() {}
  fire(type, init = {}) {
    const e = { type, target: this, preventDefault() {}, stopPropagation() {}, ...init };
    for (let n = this; n; n = n.parentNode) for (const fn of n.on[type] || []) fn(e);
  }
  click() { this.fire('click'); }
  one(sel) {
    return (sel.match(/[a-z]+|\.[\w-]+|\[[^\]]+\]/gi) || []).every((p) => {
      if (p[0] === '.') return this.cls.has(p.slice(1));
      if (p[0] !== '[') return this.nodeName.toLowerCase() === p.toLowerCase();
      const [k, v] = p.slice(1, -1).split('=');
      const got = this.getAttribute(k);
      return got !== null && (v === undefined || got === v.replace(/"/g, ''));
    });
  }
  matches(sel) { return sel.split(',').some((s) => { const parts = s.trim().split(/\s*>\s*|\s+/); return this.one(parts.at(-1)) && (!s.includes('>') || this.parentNode?.one?.(parts.at(-2)) !== false); }); }
  closest(sel) { for (let n = this; n; n = n.parentNode) if (n.matches(sel)) return n; return null; }
  querySelectorAll(sel) {
    if (sel.startsWith(':scope >')) return this.children.filter((n) => n.one(sel.slice(8).trim()));
    return this.children.flatMap((n) => [...(n.matches(sel) ? [n] : []), ...n.querySelectorAll(sel)]);
  }
  querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
  contains(n) { for (let x = n; x; x = x.parentNode) if (x === this) return true; return false; }
  select() {}
  focus() { this.ownerDocument.activeElement = this; this.fire('focusin'); }
  blur() {}
  scrollIntoView() { this.scrolled = (this.scrolled || 0) + 1; }
  getBoundingClientRect() { return { left: 0, top: 0, right: 800, bottom: 600, width: 800, height: 600 }; }
}

export function docPage(opts = {}) {
  const env = boot([], 'doc', { fetch: () => new Promise(() => {}), ...opts }), ctx = env.context, doc = ctx.document, loads = [];
  const make = (tag, ns) => Object.assign(new El(tag, ns), { ownerDocument: doc });
  const root = Object.assign(make('div'), { root: true }), head = Object.assign(make('head'), { root: true });
  Object.assign(doc, { createElement: (t) => make(t), createElementNS: (ns, t) => make(t, ns), createTextNode: (t) => new Text(t), head, body: make('body'), activeElement: null, compatMode: 'CSS1Compat',
    createRange: () => ({ selectNodeContents() {}, setStart() {}, setEnd() {}, toString: () => '' }), getElementById: (id) => (id === 'doc' ? root : null),
    createTreeWalker: () => ({ nextNode: () => null }), execCommand: opts.execCommand || (() => true) });
  Object.assign(ctx, { self: env.window, getSelection: () => ({ rangeCount: 0, toString: () => '', removeAllRanges() {}, addRange() {}, setBaseAndExtent() {} }), NodeFilter: { SHOW_TEXT: 4 }, Element: El, navigator: opts.navigator || {},
    URL: class extends URL { static createObjectURL = () => 'blob:x'; static revokeObjectURL() {} } });
  const run = (f) => vm.runInContext((opts.edit || ((_, src) => src))(f, read(f, opts.dir)), ctx, { filename: f });
  head.insertBefore = function (n) {
    this.childNodes.push(n);
    n.parentNode = this;
    if (n.nodeName !== 'SCRIPT') return n;
    const name = decodeURIComponent(new URL(n.src).pathname.split('/').pop());
    loads.push(name);
    ctx.setTimeout(() => {
      if ((opts.missing || []).includes(name)) return n.onerror?.({}), n.fire('error');
      doc.currentScript = { src: n.src };
      run(name);
      doc.currentScript = null;
      n.onload?.({});
      n.fire('load');
    }, 1);
    return n;
  };
  for (const f of ['live@1.js', 'sheet-engine@1.js', 'doc-edit@1.js']) run(f);
  doc.currentScript = { src: ORIGIN + 'doc@1.js' };
  run('doc@1.js');
  doc.currentScript = null;
  const hello = (blocks, me = EDITOR, extra = {}) => env.streams.at(-1).emit('hello', { seq: 1, me, liveToken: 'tok',
    snapshot: Object.entries(blocks).map(([id, data], i) => ({ coll: 'blocks', id, data: { at: 'a' + i.toString(36), ...data } })), ...extra });
  let seq = 1;
  const batch = (ops) => env.streams.at(-1).emit('batch', { seq: ++seq, ops, op_ids: [], moves: [] });
  const posted = () => env.posts.filter((p) => p.init?.body).flatMap((p) => JSON.parse(p.init.body).ops || []);
  const block = (id) => root.querySelectorAll('.dc-block').find((n) => n.dataset.id === id);
  const shownIds = () => root.querySelectorAll('.dc-block').filter((n) => !n.hasAttribute('hidden')).map((n) => n.dataset.id);
  return { ...env, root, head, loads, hello, batch, posted, block, shownIds, doc, run };
}
