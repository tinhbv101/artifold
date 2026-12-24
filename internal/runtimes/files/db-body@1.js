(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const D = window.DocEdit, B = window.DbEdit;
  const TYPES = [['paragraph', loc('Đoạn văn')], ['h1', loc('Tiêu đề 1')], ['h2', loc('Tiêu đề 2')], ['h3', loc('Tiêu đề 3')], ['bullet', loc('Danh sách')],
    ['number', loc('Danh sách số')], ['check', loc('Việc cần làm')], ['quote', loc('Trích dẫn')], ['code', loc('Mã')]];
  const IMG_SRC = /^data:image\/(svg\+xml|png|jpeg|webp)[;,]/;

  function h(tag, cls, parent, text) {
    const el = document.createElement(tag);
    if (cls) el.className = cls;
    if (text != null) el.textContent = text;
    if (parent) parent.append(el);
    return el;
  }
  function runNode(r) {
    let n = document.createTextNode(r.t);
    const wrap = (tag) => { const w = document.createElement(tag); w.append(n); n = w; };
    if (r.c) wrap('code');
    if (r.i) wrap('em');
    if (r.b) wrap('strong');
    if (r.a && D.validHref(r.a)) {
      const a = Object.assign(document.createElement('a'), { href: r.a, target: '_blank', rel: 'noopener noreferrer' });
      a.append(n);
      n = a;
    }
    return n;
  }
  const paintRuns = (el, runs) => el.replaceChildren(...D.normalize(runs).map(runNode));
  function offsetIn(el, node, off) {
    const r = document.createRange();
    r.selectNodeContents(el);
    r.setEnd(node, off);
    return r.toString().length;
  }
  function caretIn(el) {
    const s = getSelection();
    if (!el || !s || !s.rangeCount) return null;
    const r = s.getRangeAt(0);
    if (!el.contains(r.startContainer) || !el.contains(r.endContainer)) return null;
    return { start: offsetIn(el, r.startContainer, r.startOffset), end: offsetIn(el, r.endContainer, r.endOffset) };
  }
  function pointAt(el, offset) {
    const w = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
    let left = offset, last = null;
    while (w.nextNode()) {
      last = w.currentNode;
      if (left <= last.length) return [last, left];
      left -= last.length;
    }
    return last ? [last, last.length] : [el, 0];
  }
  function place(el, start, end = start) {
    el.focus();
    const r = document.createRange();
    r.setStart(...pointAt(el, start));
    r.setEnd(...pointAt(el, end));
    const s = getSelection();
    s.removeAllRanges();
    s.addRange(r);
  }
  const typeOf = (b) => (b.type === 'heading' ? 'h' + (b.level || 1) : b.type);

  const TONE = { note: loc('Ghi chú'), tip: loc('Mẹo'), warning: loc('Cảnh báo'), danger: loc('Nguy hiểm') };

  function mount(host, o) {
    const wrap = h('div', 'db-body', host);
    const tools = h('div', 'db-btools', wrap);
    const typeSel = h('select', 'db-sel', tools);
    typeSel.setAttribute('aria-label', loc('Loại khối'));
    for (const [v, t] of TYPES) Object.assign(h('option', '', typeSel, t), { value: v });
    const listEl = h('div', 'db-blocks', wrap);
    const emptyEl = h('p', 'db-note', wrap, loc('Chưa có nội dung.'));
    const addBtn = h('button', 'db-add', wrap, loc('+ Viết nội dung'));
    addBtn.type = 'button';
    const nodes = new Map();
    let current = null, focusWant = null;
    const blocks = () => o.blocks();
    const block = (id) => blocks().find((b) => b.id === id) || null;
    const textEl = (id) => nodes.get(id)?.querySelector('.db-btext') || null;
    const send = (ops) => o.send(B.bodyOps(ops, o.row));
    const session = D.createSession({
      read: (id) => (textEl(id) ? D.domToRuns(textEl(id)) : []),
      current: (id) => block(id)?.runs || [],
      send, delay: 300, setTimeout: (f, ms) => setTimeout(f, ms), clearTimeout: (t) => clearTimeout(t),
      suggest: () => null, repaint: () => {},
    });
    function apply(ops, focus) {
      session.flush();
      focusWant = focus || null;
      send(ops);
    }

    function build(b, n) {
      const el = h('div', 'db-blk db-t-' + typeOf(b));
      el.dataset.id = b.id;
      el.dataset.t = typeOf(b) + (b.checked === 1 ? '+' : '');
      if (b.type === 'check') {
        const box = h('input', 'db-bcheck', el);
        Object.assign(box, { type: 'checkbox', checked: b.checked === 1, disabled: !o.canEdit() });
        box.setAttribute('aria-label', loc('Đã xong'));
        box.addEventListener('change', () => apply([{ op: 'patch', coll: 'blocks', id: b.id, fields: { checked: box.checked ? 1 : null } }]));
      }
      if (b.type === 'number') h('span', 'db-bnum', el, n + '.');
      if (b.type === 'quote' && Object.hasOwn(TONE, b.tone || '')) h('strong', 'db-tone', el, TONE[b.tone]);
      if (D.isText(b.type)) {
        const t = h('div', 'db-btext', el);
        paintRuns(t, b.runs);
        if (o.canEdit()) {
          t.contentEditable = 'true';
          t.setAttribute('role', 'textbox');
          t.setAttribute('aria-label', loc('Nội dung'));
          t.setAttribute('aria-multiline', String(b.type === 'code'));
        }
      } else if (b.type === 'image' && IMG_SRC.test(String(b.src || ''))) {
        Object.assign(h('img', 'db-bimg', el), { src: b.src, alt: String(b.alt || '') });
      } else if (b.type === 'divider') {
        h('hr', '', el);
      } else if (b.type === 'table') {
        const tb = h('table', 'db-btable', el);
        for (const row of Array.isArray(b.rows) ? b.rows : []) {
          const tr = h('tr', '', tb);
          for (const c of Array.isArray(row) ? row : []) paintRuns(h('td', '', tr), c);
        }
      } else {
        h('p', 'db-note', el, loc('Khối này xem đầy đủ trong tài liệu.'));
      }
      return el;
    }

    function render() {
      const list = blocks(), ids = new Set(list.map((b) => b.id));
      for (const [id, el] of nodes) if (!ids.has(id)) el.remove(), nodes.delete(id);
      let num = 0, prev = null;
      for (const b of list) {
        num = b.type === 'number' ? num + 1 : 0;
        const old = nodes.get(b.id), editing = old && old.contains(document.activeElement) && old.dataset.t === typeOf(b) + (b.checked === 1 ? '+' : '');
        const el = editing ? old : build(b, num);
        if (old && old !== el) old.replaceWith(el);
        nodes.set(b.id, el);
        if (prev ? prev.nextSibling !== el : listEl.firstChild !== el) prev ? prev.after(el) : listEl.prepend(el);
        prev = el;
      }
      addBtn.hidden = !o.canEdit() || list.length > 0;
      tools.hidden = !o.canEdit() || !list.length;
      emptyEl.hidden = list.length > 0 || o.canEdit();
      if (focusWant && textEl(focusWant.id)) place(textEl(focusWant.id), focusWant.offset), focusWant = null;
      syncType();
    }
    function syncType() {
      const b = current && block(current);
      typeSel.disabled = !b || !D.isText(b.type);
      if (b) typeSel.value = typeOf(b);
    }
    const idOf = (node) => node?.closest?.('.db-blk')?.dataset.id || null;

    addBtn.addEventListener('click', () => {
      const id = o.newId();
      apply(D.placeOps([], 0, D.blockData('paragraph', []), id, o.keys), { id, offset: 0 });
    });
    typeSel.addEventListener('change', () => {
      const b = current && block(current);
      if (!b) return;
      const v = typeSel.value, m = /^h([123])$/.exec(v);
      apply([D.retype({ ...b, runs: session.pendingRuns(b.id) || b.runs }, m ? 'heading' : v, m ? { level: Number(m[1]) } : {})], { id: b.id, offset: 0 });
    });
    listEl.addEventListener('focusin', (e) => { current = idOf(e.target); syncType(); });
    listEl.addEventListener('input', (e) => {
      const id = idOf(e.target);
      if (!id || !session.input(id, e.isComposing)) return;
      const b = block(id), sc = b && D.shortcut({ ...b, runs: session.pendingRuns(id) });
      if (sc) apply([sc], { id, offset: 0 });
    });
    listEl.addEventListener('compositionstart', () => session.compositionStart());
    listEl.addEventListener('compositionend', (e) => session.compositionEnd(idOf(e.target)));
    listEl.addEventListener('focusout', (e) => { const id = idOf(e.target); if (id) session.flush(id); });
    listEl.addEventListener('paste', (e) => {
      const id = idOf(e.target), c = caretIn(textEl(id));
      if (!id || !c || !o.canEdit()) return;
      e.preventDefault();
      session.flush(id);
      const r = D.pasteOps(blocks(), id, c.start, c.end, e.clipboardData?.getData('text/plain') || '', o.newId, o.keys);
      if (r) apply(r.ops, r.focus);
    });
    listEl.addEventListener('keydown', (e) => {
      const id = idOf(e.target), el = textEl(id);
      if (!id || !el || !session.blocksKey(e)) return;
      const c = caretIn(el), b = block(id);
      if (e.key === 'Enter' && !e.shiftKey && b.type !== 'code') {
        e.preventDefault();
        session.flush(id);
        if (!c) return;
        let runs = D.normalize(block(id).runs);
        if (c.end > c.start) runs = D.concatRuns(D.sliceRuns(runs, 0, c.start), D.sliceRuns(runs, c.end));
        const r = D.split(blocks().map((x) => (x.id === id ? { ...x, runs } : x)), id, c.start, o.newId(), o.keys);
        if (r) apply(r.ops, r.focus);
      } else if (e.key === 'Backspace' && c && c.start === 0 && c.end === 0) {
        e.preventDefault();
        session.flush(id);
        const r = D.merge(blocks(), id);
        if (r) apply(r.ops, r.focus);
      } else if ((e.ctrlKey || e.metaKey) && ['b', 'i', 'e'].includes(e.key.toLowerCase()) && c && c.end > c.start) {
        e.preventDefault();
        const mark = { b: 'b', i: 'i', e: 'c' }[e.key.toLowerCase()];
        session.flush(id);
        apply([{ op: 'patch', coll: 'blocks', id, fields: { runs: D.toggleMark(block(id).runs, c.start, c.end, mark) } }], { id, offset: c.end });
      }
    });
    render();
    return { render, flush: () => session.flush(), el: wrap };
  }

  window.DbBody = { mount };
})();
