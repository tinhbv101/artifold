(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const MARK = 'dc-term', TEXTS = '.dc-text,.ds-text,.dc-cell,.ds-cell', PLAIN = '.dc-code,.dc-heading', SPARED = 'a,code,del';
  const NOW_MS = 8, SLICE_MS = 12, REST_MS = 250, LEAVE_MS = 300, EDGE = 8, MAX_TERM = 80, NEAR = '800px 0px', NOWHERE = { at: () => null };
  const PIECE = /[\p{L}\p{N}\p{M}_]+|\S/gu, WORD = /[\p{L}\p{N}\p{M}_]/u;
  const NAVIGATION = new Set(['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown', 'Home', 'End', 'PageUp', 'PageDown']);
  const str = (v) => (typeof v === 'string' ? v : '');

  const allCapitals = (s) => /\p{Lu}/u.test(s) && !/\p{Ll}/u.test(s);
  function lower(s) {
    const low = s.toLowerCase();
    return low.length === s.length ? low : Array.from(s, (c) => (c.toLowerCase().length === c.length ? c.toLowerCase() : c)).join('');
  }
  function normal(raw) {
    const text = raw.replace(/\s/g, ' '), whole = text.normalize('NFC');
    if (whole === text && !text.includes('  ')) return { text, at: (i) => i };
    const from = [];
    let out = '';
    for (const m of text.matchAll(/ +|\P{M}\p{M}*|\p{M}+/gu)) {
      const part = m[0].startsWith('  ') ? ' ' : m[0].normalize('NFC');
      for (let i = 0; i < part.length; i++) from.push(m.index);
      out += part;
    }
    from.push(text.length);
    return { text: out, at: (i) => from[i] };
  }

  function build(terms) {
    const index = new Map();
    terms.forEach((term, rank) => {
      for (const spelling of [term.term, ...(Array.isArray(term.also) ? term.also : [])]) {
        const text = str(spelling).normalize('NFC').replace(/\s+/g, ' ').trim(), low = lower(text), head = low.match(PIECE)?.[0];
        if (!head) continue;
        if (!index.has(head)) index.set(head, []);
        index.get(head).push({ term, rank, text, low, exact: allCapitals(text), team: term.place ? 0 : 1 });
      }
    });
    return index;
  }

  function wordEnds(text, start, end) {
    const first = text[start], last = text[end - 1], before = text.slice(Math.max(0, start - 2), start), after = text.slice(end, end + 2);
    if (WORD.test(before.slice(-1)) || WORD.test(String.fromCodePoint(after.codePointAt(0) ?? 32))) return false;
    if (/\p{N}/u.test(first) && /\p{N}[/.,]$/u.test(before) || /\p{N}/u.test(last) && /^[/.,]\p{N}/u.test(after)) return false;
    if (!WORD.test(first) && before.endsWith(first)) return false;
    return WORD.test(last) ? !after.startsWith('#') && after !== '++' : after[0] !== last;
  }
  function match(index, raw, allowed = () => true) {
    const { text, at } = normal(raw), low = lower(text), hits = [];
    for (const m of low.matchAll(PIECE)) {
      for (const e of index.get(m[0]) || []) {
        const start = m.index, end = start + e.low.length;
        if (!(e.exact ? text.startsWith(e.text, start) : low.startsWith(e.low, start)) || !wordEnds(text, start, end)) continue;
        if (allowed(at(start), at(end))) hits.push({ ...e, start, end });
      }
    }
    if (!hits.length) return hits;
    hits.sort((a, b) => b.low.length - a.low.length || a.start - b.start || a.team - b.team || b.exact - a.exact || a.rank - b.rank);
    const taken = new Uint8Array(text.length), seen = new Set(), out = [];
    for (const m of hits) {
      if (taken[m.start] || taken[m.end - 1]) continue;
      taken.fill(1, m.start, m.end);
      out.push(m);
    }
    return out.sort((a, b) => a.start - b.start).filter((m) => !seen.has(m.term.id) && seen.add(m.term.id))
      .map((m) => ({ start: at(m.start), end: at(m.end), term: m.term }));
  }

  function create(o) {
    const { h, button, root, side, list } = o, M = window.TextMarks, marks = new Map(), painted = new Map(), near = new Set(), queue = new Set();
    let index = new Map(), on = false, timer = 0, lost = false, dialog = null;
    const unitOf = (el) => el.closest('.dc-grid') || el;
    const textsOf = (unit) => (unit.matches(TEXTS) ? [unit] : [...unit.querySelectorAll(TEXTS)]);

    function spare(el, map) {
      if (!el.querySelector(SPARED)) return undefined;
      return (start, end) => {
        for (let i = start; i < end; i++) if (map.at(i)[0].parentElement.closest(SPARED)) return false;
        return true;
      };
    }
    const watch = M.on && window.IntersectionObserver && new IntersectionObserver((entries) => {
      for (const e of entries) {
        if (e.isIntersecting) near.add(e.target);
        else near.delete(e.target);
        paint(e.target);
      }
    }, { root: document, rootMargin: NEAR });
    function paint(unit) {
      const all = !watch || near.has(unit) ? marks.get(unit) || [] : [], els = all.map((m) => m.el);
      for (const el of new Set([...(painted.get(unit) || []), ...els])) {
        const mine = all.filter((m) => m.el === el);
        M.set(el, MARK, mine.map((m) => [m.start, m.end]), mine.length ? M.read(el) : NOWHERE);
      }
      if (els.length) painted.set(unit, els);
      else painted.delete(unit);
    }
    function scan(unit) {
      const seen = new Set(), all = [], plain = !on || !unit.isConnected || unit.closest(PLAIN);
      for (const el of plain ? [] : textsOf(unit)) {
        const map = M.read(el);
        for (const m of match(index, map.text, spare(el, map))) if (!seen.has(m.term.id)) seen.add(m.term.id), all.push({ ...m, el });
      }
      if (all.length) marks.set(unit, all);
      else marks.delete(unit);
      if (watch && !plain) watch.observe(unit);
      paint(unit);
    }
    function pump(ms) {
      clearTimeout(timer);
      timer = 0;
      const until = performance.now() + ms;
      for (const unit of queue) {
        if (performance.now() > until) return void (timer = setTimeout(pump, 0, SLICE_MS));
        queue.delete(unit);
        scan(unit);
      }
      if (lost) {
        lost = false;
        for (const unit of [...marks.keys()]) if (!unit.isConnected) marks.delete(unit), painted.delete(unit), near.delete(unit);
        M.prune();
      }
      if (shown && !marks.get(unitOf(shown.el))?.includes(shown)) hide();
    }
    const everything = () => { for (const el of list.querySelectorAll(TEXTS)) queue.add(unitOf(el)); };
    function changed(records) {
      if (!on) return;
      for (const r of records) {
        const at = r.target.nodeType === 1 ? r.target : r.target.parentElement, unit = at?.closest('.dc-grid') || at?.closest(TEXTS);
        if (unit) queue.add(unit);
        else for (const n of r.addedNodes) if (n.nodeType === 1) for (const el of n.matches(TEXTS) ? [n] : n.querySelectorAll(TEXTS)) queue.add(unitOf(el));
        if (r.removedNodes.length) lost = true;
      }
      if (queue.size || lost) pump(NOW_MS);
    }
    new MutationObserver(changed).observe(list, { childList: true, characterData: true, subtree: true });

    const openPage = (page) => window.parent.postMessage({ k: 'open-page', n: 0, id: page.id }, '*');
    function explain(box, term) {
      const head = h('div', 'dc-glhead', box);
      h('strong', '', head, term.term);
      if (term.place) h('span', 'dc-status', head, term.place);
      if (term.also?.length) h('div', 'dc-glalso', box, loc('Cách viết khác: {0}', term.also.join(', ')));
      h('div', 'dc-gltext', box, term.meaning);
      if (term.page) button('dc-link', box, loc('Mở trang {0}', term.page.title)).addEventListener('click', () => openPage(term.page));
    }

    const card = h('div', 'dc-glcard', root);
    card.hidden = true;
    card.setAttribute('role', 'status');
    let shown = null, dismissed = null, byCaret = false, typing = false, showT = 0, hideT = 0;
    function rangeOf(m) {
      const map = M.read(m.el), a = map.at(m.start), b = map.at(m.end, true);
      if (!a || !b) return null;
      const r = document.createRange();
      r.setStart(...a);
      r.setEnd(...b);
      return r;
    }
    const linesOf = (m) => [...(rangeOf(m)?.getClientRects() || [])];
    function place() {
      const lines = shown ? linesOf(shown) : [], first = lines[0], last = lines.at(-1);
      if (!last || last.bottom < 0 || first.top > innerHeight) return hide();
      const size = card.getBoundingClientRect(), below = last.bottom + EDGE;
      card.style.left = Math.max(EDGE, Math.min(last.left, innerWidth - size.width - EDGE)) + 'px';
      card.style.top = (below + size.height > innerHeight && first.top - size.height - EDGE > 0 ? first.top - size.height - EDGE : below) + 'px';
    }
    function hide() {
      clearTimeout(hideT);
      if (!shown) return;
      shown = null;
      card.hidden = true;
      card.replaceChildren();
    }
    function show(m, caret) {
      clearTimeout(hideT);
      if (m === dismissed && caret === byCaret) return;
      byCaret = caret;
      dismissed = null;
      if (m === shown) return;
      shown = m;
      card.replaceChildren();
      card.hidden = false;
      explain(card, m.term);
      place();
    }
    function leave() {
      dismissed = null;
      clearTimeout(hideT);
      if (shown && !card.contains(document.activeElement)) hideT = setTimeout(hide, LEAVE_MS);
    }
    function dismiss() {
      if (!shown) return;
      const had = card.contains(document.activeElement), m = shown;
      hide();
      dismissed = m;
      if (had) m.el.focus();
    }
    const marksIn = (node) => {
      const el = (node?.nodeType === 3 ? node.parentElement : node)?.closest?.(TEXTS);
      return el && list.contains(el) ? (marks.get(unitOf(el)) || []).filter((m) => m.el === el) : [];
    };
    const under = (target, x, y) => marksIn(target).find((m) => linesOf(m).some((r) => x >= r.left && x <= r.right && y >= r.top && y <= r.bottom));
    function atCaret() {
      const s = getSelection();
      return s?.isCollapsed && s.anchorNode ? marksIn(s.anchorNode).find((m) => rangeOf(m)?.comparePoint(s.anchorNode, s.anchorOffset) === 0) : undefined;
    }

    if (M.on) {
      list.addEventListener('pointermove', (e) => {
        clearTimeout(showT);
        if (e.pointerType !== 'mouse' || e.buttons || !marks.size) return;
        showT = setTimeout(() => {
          const m = under(e.target, e.clientX, e.clientY);
          if (m) show(m, false);
          else if (!byCaret) leave();
        }, shown ? 0 : REST_MS);
      });
      list.addEventListener('pointerleave', () => { clearTimeout(showT); if (!byCaret) leave(); });
      list.addEventListener('click', (e) => {
        const m = getSelection()?.isCollapsed === false ? null : under(e.target, e.clientX, e.clientY);
        typing = false;
        dismissed = null;
        if (m) show(m, true);
        else hide();
      });
      card.addEventListener('pointerenter', () => clearTimeout(hideT));
      card.addEventListener('pointerleave', leave);
      list.addEventListener('input', () => { typing = true; clearTimeout(showT); hide(); });
      document.addEventListener('selectionchange', () => {
        if (typing || !marks.size) return;
        clearTimeout(showT);
        showT = setTimeout(() => {
          const m = typing ? null : atCaret();
          if (m) show(m, true);
          else if (byCaret || dismissed) leave();
        }, REST_MS);
      });
      document.addEventListener('keydown', (e) => {
        if (NAVIGATION.has(e.key)) typing = false;
        if (e.key === 'Escape') dismiss();
      }, true);
      document.addEventListener('pointerdown', (e) => { if (shown && !card.contains(e.target) && !list.contains(e.target)) hide(); });
      for (const type of ['scroll', 'resize']) addEventListener(type, () => { if (shown) requestAnimationFrame(() => shown && place()); }, { passive: true, capture: true });
    }

    const book = window.Live.icon(button('dc-tb', side, '', loc('Thuật ngữ trong trang này')), 'book');
    book.setAttribute('aria-haspopup', 'dialog');
    book.hidden = true;
    book.addEventListener('pointerdown', (e) => e.preventDefault());
    function close(back) {
      dialog?.remove();
      dialog = null;
      if (back) book.focus();
    }
    function open() {
      const picked = String(getSelection() || '').trim(), word = picked.length <= MAX_TERM && !picked.includes('\n') ? picked : '';
      const terms = [...new Set([...marks.values()].flat().map((m) => m.term))].sort((a, b) => a.term.localeCompare(b.term, 'vi'));
      hide();
      const el = dialog = h('div', 'dc-tkdlg dc-gllist', root);
      el.setAttribute('role', 'dialog');
      el.setAttribute('aria-label', loc('Thuật ngữ trong trang này'));
      const head = h('div', 'dc-phead', el);
      h('strong', '', head, loc('Thuật ngữ trong trang này'));
      const x = button('dc-tb', head, '×', loc('Đóng'));
      x.addEventListener('click', () => close(true));
      const box = h('div', 'dc-glterms', el);
      if (!terms.length) h('p', 'dc-toc-empty', box, loc('Trang này chưa có thuật ngữ nào trong từ điển.'));
      else {
        const items = h('ul', '', box);
        for (const t of terms) explain(h('li', '', items), t);
        box.tabIndex = 0;
        box.setAttribute('role', 'group');
        box.setAttribute('aria-label', loc('Giải thích'));
      }
      button('dc-tb dc-primary', h('div', 'dc-tkacts', el), word ? loc('Thêm “{0}” vào từ điển', word) : loc('Thêm vào từ điển'))
        .addEventListener('click', () => { window.parent.postMessage({ k: 'glossary-add', n: 0, term: word }, '*'); close(); });
      el.addEventListener('keydown', (e) => { if (e.key === 'Escape') e.preventDefault(), close(true); });
      const at = book.getBoundingClientRect(), size = el.getBoundingClientRect();
      el.style.left = Math.max(EDGE, Math.min(at.right - size.width, innerWidth - size.width - EDGE)) + 'px';
      el.style.top = at.bottom + 4 + 'px';
      x.focus();
    }
    book.addEventListener('click', () => (dialog ? close(true) : open()));
    document.addEventListener('pointerdown', (e) => { if (dialog && !dialog.contains(e.target) && !book.contains(e.target)) close(); });

    return {
      dismiss,
      set(shows, terms) {
        everything();
        on = shows;
        index = build(shows ? terms : []);
        book.hidden = !shows;
        if (!shows) close();
        pump(SLICE_MS);
      },
    };
  }

  window.DocGlossary = { build, match, create };
})();
