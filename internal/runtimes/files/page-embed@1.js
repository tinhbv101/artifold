(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  if (window.PageEmbed) return;
  const PAGE_ID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
  const HTTP = /^https?:\/\/[^\s"<>]+$/i;
  const CHART_ID = /^[A-Za-z0-9_.~:@+-]{1,40}$/;
  const WAIT_MS = 8000, SEARCH_MS = 150, MAX_ITEMS = 10, PICK_W = 280, PICK_H = 320, EDGE = 8;
  const NO_ACCESS = loc('Không có quyền xem');
  const CSS = '.pe-box{position:relative;width:100%;height:100%;min-height:120px;border:1px solid var(--tp-line-strong,#d9d4c7);border-radius:8px;overflow:hidden;background:var(--tp-card,#fff)}' +
    '.pe-box iframe{display:block;width:100%;height:100%;min-height:120px;border:0}' +
    '.pe-ph{display:flex;align-items:center;justify-content:center;height:100%;min-height:120px;color:var(--tp-muted,#6b6457);font:14px system-ui,sans-serif;padding:12px;text-align:center}' +
    '.pe-pick{position:fixed;z-index:1000;width:280px;max-height:320px;overflow:auto;background:var(--tp-card,#fff);color:var(--tp-ink,#2b2622);border:1px solid var(--tp-line-strong,#d9d4c7);border-radius:8px;box-shadow:0 8px 24px rgba(0,0,0,.15);font:14px system-ui,sans-serif}' +
    '.pe-pick input{box-sizing:border-box;width:100%;border:0;border-bottom:1px solid var(--tp-line,#eee);padding:8px 10px;background:none;color:inherit;font:inherit}' +
    '.pe-opt{padding:7px 10px;cursor:pointer}.pe-opt[aria-selected=true]{background:var(--tp-hl,#f1ede2)}.pe-empty{padding:8px 10px;color:var(--tp-muted,#6b6457)}';
  let seq = 0, titles = null, styled = false, current = null;
  const waiting = new Map();

  function h(tag, cls, parent, text) {
    const n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text != null) n.textContent = text;
    if (parent) parent.append(n);
    return n;
  }
  function style() {
    if (styled || !document.head) return;
    styled = true;
    h('style', '', document.head, CSS);
  }
  const frameName = () => {
    const b = new Uint8Array(8);
    crypto.getRandomValues(b);
    return 'pe-' + Array.from(b, (x) => x.toString(16).padStart(2, '0')).join('');
  };
  const bridged = () => Boolean(window.parent && window.parent !== window);

  function ask(msg) {
    if (!bridged()) return Promise.reject(new Error('no bridge'));
    const n = ++seq;
    return new Promise((resolve, reject) => {
      const t = setTimeout(() => { waiting.delete(n); reject(new Error('timeout')); }, WAIT_MS);
      waiting.set(n, (d) => { clearTimeout(t); resolve(d); });
      window.parent.postMessage({ ...msg, n }, '*');
    });
  }
  addEventListener('message', (e) => {
    const d = e.data;
    if (!bridged() || e.source !== window.parent || !d || typeof d !== 'object' || !waiting.has(d.n)) return;
    const done = waiting.get(d.n);
    waiting.delete(d.n);
    done(d);
  });

  function clean(p) {
    if (!p || typeof p !== 'object' || !PAGE_ID.test(p.id) || typeof p.title !== 'string' || !HTTP.test(p.url)) return null;
    return { id: p.id, title: p.title.slice(0, 200), kind: typeof p.kind === 'string' ? p.kind : '', url: p.url };
  }
  async function search(q) {
    const d = await ask({ k: 'page-search', q: String(q).slice(0, 100) });
    return (Array.isArray(d.pages) ? d.pages : []).map(clean).filter(Boolean).slice(0, MAX_ITEMS);
  }

  function publicTitles() {
    if (!titles) {
      const base = location.pathname.split('/').slice(0, 3).join('/');
      titles = fetch(base + '/_live/embeds').then((r) => (r.ok ? r.json() : {})).then((d) => (d && typeof d.titles === 'object' && d.titles) || {}).catch(() => ({}));
    }
    return titles;
  }

  function placeholder(box, text) {
    box.replaceChildren();
    h('div', 'pe-ph', box, text);
  }
  function mount(box, o) {
    style();
    box.classList.add('pe-box');
    box.hidden = false;
    const page = String(o.page || '');
    if (!PAGE_ID.test(page)) return placeholder(box, NO_ACCESS);
    if (!o.member || !bridged()) {
      box.replaceChildren();
      publicTitles().then((t) => {
        if (typeof t[page] === 'string') placeholder(box, t[page]);
        else box.hidden = true;
      });
      return;
    }
    const chart = o.chart == null || o.chart === '' ? '' : String(o.chart);
    if (chart && !CHART_ID.test(chart)) return placeholder(box, NO_ACCESS);
    const f = h('iframe', '', null);
    f.setAttribute('sandbox', 'allow-scripts allow-popups');
    f.setAttribute('title', o.title || loc('Trang nhúng'));
    f.setAttribute('name', frameName());
    f.src = 'about:blank';
    f.hidden = true;
    box.replaceChildren(f);
    const wait = h('div', 'pe-ph', box, loc('Đang tải…'));
    const msg = { k: 'embed-frame', page, name: f.getAttribute('name') };
    if (chart) msg.chart = chart;
    if (o.slides) msg.slides = true, box.dataset.paper = '';
    return ask(msg).then((d) => {
      delete box.dataset.paper;
      if (d.ok !== true || (o.slides && d.slides !== true)) return placeholder(box, NO_ACCESS);
      wait.remove();
      f.hidden = false;
      if (!o.slides) return;
      box.dataset.paper = loc('Trang nhúng: {0}', String(d.title || ''));
      return new Promise((done) => f.addEventListener('load', () => { delete box.dataset.paper; done(); }));
    }, () => { delete box.dataset.paper; placeholder(box, NO_ACCESS); });
  }

  function picker(o) {
    current?.close();
    style();
    const el = h('div', 'pe-pick', document.body);
    el.setAttribute('role', 'dialog');
    el.setAttribute('aria-label', o.label || loc('Chọn trang'));
    const within = (v, room) => (o.input ? Math.max(EDGE, Math.min(v || 0, room - EDGE)) : v || 0) + 'px';
    el.style.left = within(o.x, innerWidth - PICK_W);
    el.style.top = within(o.y, innerHeight - PICK_H);
    const input = o.input ? h('input', '', el) : null;
    if (input) {
      input.type = 'search';
      input.placeholder = o.placeholder || loc('Tìm trang…');
      input.setAttribute('aria-label', o.placeholder ? o.label : loc('Tìm trang'));
    }
    const list = h('div', '', el);
    list.setAttribute('role', 'listbox');
    const listId = 'pe-list' + ++seq;
    if (input) {
      list.id = listId;
      input.setAttribute('role', 'combobox');
      input.setAttribute('aria-expanded', 'true');
      input.setAttribute('aria-controls', listId);
    }
    let items = [], active = 0, timer = 0, ask0 = 0;
    const paint = () => {
      list.replaceChildren();
      if (!items.length) h('div', 'pe-empty', list, o.search ? loc('Không có mục phù hợp') : loc('Không có trang phù hợp'));
      items.forEach((it, i) => {
        const opt = h('div', 'pe-opt', list, it.title);
        opt.setAttribute('role', 'option');
        opt.setAttribute('aria-selected', String(i === active));
        opt.id = `${listId}-${i}`;
        if (i === active && input) opt.scrollIntoView?.({ block: 'nearest' });
        opt.addEventListener('pointerdown', (e) => { e.preventDefault?.(); choose(i); });
      });
      if (input) input.setAttribute('aria-activedescendant', items.length ? `${listId}-${active}` : '');
    };
    const close = () => {
      if (current === ui) current = null;
      el.hidden = true;
      clearTimeout(timer);
      el.remove();
      o.onClose?.();
    };
    const choose = (i) => {
      const it = items[i];
      close();
      if (it) o.onPick(it);
    };
    const query = (q) => {
      clearTimeout(timer);
      const mine = ++ask0;
      timer = setTimeout(() => (o.search || search)(q).then((r) => {
        if (mine !== ask0) return;
        items = r;
        active = 0;
        paint();
      }, () => {}), SEARCH_MS);
    };
    const key = (e) => {
      if (el.hidden) return false;
      const moves = { ArrowDown: 1, ArrowUp: -1 };
      if (e.key in moves && items.length) active = (active + moves[e.key] + items.length) % items.length, paint();
      else if (e.key === 'Enter' && items.length) choose(active);
      else if (e.key === 'Escape') close();
      else return false;
      e.preventDefault();
      return true;
    };
    if (input) {
      input.addEventListener('input', () => query(input.value));
      input.addEventListener('keydown', key);
      input.focus();
      query('');
    }
    const ui = { el, query, key, close };
    current = ui;
    return ui;
  }

  window.PageEmbed = { mount, search, picker, PAGE_ID, get open() { return current; } };
})();
