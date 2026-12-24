(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const SELF = globalThis.document?.currentScript?.src || '';
  const SLICE_MS = 10, WAIT_MS = 200, MAX_FOUND = 20000, LISTED = 100, AROUND = 30, MAX_QUERY = 200;

  const SINGLE = /^[\0\t\n\x20-\x7e\xa0-\u02ff\u0370-\u0482\u048a-\u0559\u1e00-\u1fff\u2010-\u2027\u2030-\u205e\u20a0-\u20cf\u2100-\u2bff\u3001-\u3029\u3041-\u3096\u30a0-\u30ff\u4e00-\u9fff]*$/;
  const WORD = /[\p{L}\p{N}\p{M}_]/u, CONTROL = /[\0-\x1f\x7f]/g;
  const segmenter = globalThis.Intl?.Segmenter ? new Intl.Segmenter(undefined, { granularity: 'grapheme' }) : null;
  const clusters = (text) => (segmenter ? Array.from(segmenter.segment(text), (x) => x.segment) : text.match(/\P{M}(?:[\p{M}\p{Emoji_Modifier}]|\u200d\P{M})*|\p{M}+/gu) || []);

  function fold(text, o) {
    let s = text.normalize(o.loose ? 'NFD' : 'NFC').replace(/\xa0/g, ' ');
    if (o.loose) s = s.replace(/[\u0300-\u036f]/g, '').replace(/\u0111/g, 'd').replace(/\u0110/g, 'D');
    return o.exact ? s : s.toLowerCase().replace(/\u03c2/g, '\u03c3');
  }
  function folded(text, o) {
    if (SINGLE.test(text)) {
      const key = fold(text, o);
      if (key.length === text.length) return { key, start: (i) => i, end: (i) => i };
    }
    const parts = [], starts = new Map(), ends = new Map();
    let from = 0, to = 0;
    for (const c of clusters(text)) {
      const part = fold(c, o);
      if (part) starts.set(to, from);
      from += c.length;
      to += part.length;
      if (part) ends.set(to, from), parts.push(part);
    }
    return { key: parts.join(''), start: (i) => starts.get(i) ?? -1, end: (i) => ends.get(i) ?? -1 };
  }

  const compile = (query, o = {}) => ({ ...o, key: folded(String(query).replace(CONTROL, ''), o).key });
  function alone(text, start, end) {
    const first = String.fromCodePoint(text.codePointAt(start)), last = [...text.slice(Math.max(start, end - 2), end)].at(-1);
    const before = [...text.slice(Math.max(0, start - 2), start)].at(-1) || '', after = end < text.length ? String.fromCodePoint(text.codePointAt(end)) : '';
    return !(WORD.test(first) && WORD.test(before)) && !(WORD.test(last) && WORD.test(after));
  }
  function find(text, q) {
    const out = [];
    if (!q.key || !text) return out;
    const { key, start, end } = folded(text, q);
    for (let i = key.indexOf(q.key); i >= 0;) {
      const a = start(i), b = end(i + q.key.length), hit = a >= 0 && b >= 0 && (!q.word || alone(text, a, b));
      if (hit) out.push([a, b]);
      i = key.indexOf(q.key, i + (hit ? q.key.length : 1));
    }
    return out;
  }

  function carry(from, to, [start, end]) {
    if (from === to) return [start, end];
    const most = Math.min(from.length, to.length);
    let head = 0, tail = 0;
    while (head < most && from[head] === to[head]) head++;
    if (end <= head) return [start, end];
    while (tail < most - head && from[from.length - 1 - tail] === to[to.length - 1 - tail]) tail++;
    const by = to.length - from.length;
    return start >= from.length - tail ? [start + by, end + by] : null;
  }

  const WHY = {
    shared: (n) => loc('{0} chỗ nằm trong khối dùng chung, hãy sửa ở trang nguồn.', n),
    pending: (n) => loc('{0} chỗ nằm trong đề xuất đang chờ duyệt.', n),
    table: (n) => loc('{0} chỗ nằm trong bảng, mà ô bảng không nhận đề xuất.', n),
    locked: (n) => loc('{0} chỗ nằm trong vùng được bảo vệ.', n),
    formula: (n) => loc('{0} chỗ là kết quả của công thức.', n),
    view: (n) => loc('{0} chỗ nằm trong trang tính đang lọc.', n),
    kind: (n) => loc('{0} chỗ giữ nguyên vì số, ngày hoặc công thức sẽ không còn hợp lệ.', n),
    long: (n) => loc('{0} chỗ giữ nguyên vì nội dung sẽ quá dài.', n),
    changed: (n) => loc('{0} chỗ đã đổi từ lúc xem trước nên giữ nguyên.', n),
    refused: (n) => loc('{0} chỗ không lưu được.', n),
  };
  function tally(list) {
    const out = new Map();
    for (const why of list) if (why) out.set(why, (out.get(why) || 0) + 1);
    return [...out].map(([why, n]) => WHY[why](n));
  }

  const pause = () => new Promise((ok) => setTimeout(ok, 0));
  const slicer = () => {
    let until = performance.now() + SLICE_MS;
    return async () => {
      if (performance.now() < until) return;
      await pause();
      until = performance.now() + SLICE_MS;
    };
  };
  const spot = (m) => `${m.unit.key}|${m.start}`;
  const words = (m) => m.unit.text.slice(m.start, m.end);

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
    if (label) b.title = label, b.setAttribute('aria-label', label);
    return b;
  }
  function field(parent, cls, label) {
    const el = h('input', cls, parent);
    Object.assign(el, { type: 'text', placeholder: label, maxLength: MAX_QUERY, spellcheck: false });
    for (const [k, v] of [['aria-label', label], ['autocomplete', 'off'], ['autocapitalize', 'off'], ['autocorrect', 'off']]) el.setAttribute(k, v);
    return el;
  }
  function tick(parent, label, checked) {
    const box = h('label', 'tf-opt', parent), el = h('input', '', box);
    Object.assign(el, { type: 'checkbox', checked });
    h('span', '', box, label);
    return el;
  }

  function marker() {
    const painted = new Map(), M = window.TextMarks;
    const wipe = (el) => {
      painted.delete(el);
      M.clear(el, 'tp-find');
      M.clear(el, 'tp-find-now');
      el.classList.remove('tf-has', 'tf-now');
    };
    function draw(el, list, now) {
      const { unit } = list[0], here = list.includes(now), sig = JSON.stringify([list.map((m) => [m.start, m.end]), here && now.start]);
      const was = painted.get(el), node = el.firstChild;
      if (was?.sig === sig && was.node === node && was.text === unit.text) return;
      wipe(el);
      painted.set(el, { sig, node, text: unit.text });
      const map = M.read(el);
      if (!M.on || map.text !== (unit.raw ?? unit.text)) return void el.classList.add('tf-has', ...(here ? ['tf-now'] : []));
      M.set(el, 'tp-find', list.filter((m) => m !== now).map((m) => [m.start, m.end]), map);
      if (here) M.set(el, 'tp-find-now', [[now.start, now.end]], map);
    }
    return {
      async show(found, now, elOf, alive, breathe) {
        const kept = new Set();
        for (let i = 0; i < found.length;) {
          const from = i, { unit } = found[i], el = elOf(unit);
          while (i < found.length && found[i].unit === unit) i++;
          if (el) kept.add(el), draw(el, found.slice(from, i), now);
          await breathe();
          if (!alive()) return;
        }
        for (const el of [...painted.keys()]) if (!kept.has(el)) wipe(el);
      },
      clear() { for (const el of [...painted.keys()]) wipe(el); },
    };
  }

  function styles() {
    if (!SELF || document.querySelector('link[href*="text-find@1.css"]')) return;
    const link = h('link', '', document.head);
    link.rel = 'stylesheet';
    link.href = new URL('text-find@1.css', SELF).href;
  }

  function create(host) {
    styles();
    const el = h('div', 'tf');
    el.hidden = true;
    el.tabIndex = -1;
    el.setAttribute('role', 'search');
    el.setAttribute('aria-label', loc('Tìm và thay thế'));
    const top = h('div', 'tf-row', el), qEl = field(top, 'tf-in tf-q', loc('Tìm trong trang'));
    const count = h('span', 'tf-count', top);
    count.setAttribute('role', 'status');
    const prev = button('tf-b', top, '↑', loc('Chỗ trước (Shift+Enter)')), next = button('tf-b', top, '↓', loc('Chỗ sau (Enter)'));
    const swap = button('tf-b tf-swap', top, loc('Thay thế'));
    const shut = button('tf-b', top, '×', loc('Đóng tìm kiếm (Esc)'));
    const more = h('div', 'tf-row tf-more', el), toEl = field(more, 'tf-in tf-to', loc('Thay bằng'));
    const one = button('tf-b', more, loc('Thay chỗ này')), all = button('tf-b tf-all', more, loc('Thay tất cả'));
    const opts = h('div', 'tf-row tf-opts', el);
    const caseEl = tick(opts, loc('Phân biệt hoa thường'), false), wordEl = tick(opts, loc('Khớp cả từ'), false), looseEl = tick(opts, loc('Bỏ qua dấu'), true);
    let scopeEl = null, formulaEl = null;
    if (host.scopes) {
      formulaEl = tick(opts, loc('Tìm trong công thức'), false);
      scopeEl = h('select', 'tf-scope', opts);
      scopeEl.setAttribute('aria-label', loc('Phạm vi tìm'));
      for (const [value, label] of host.scopes) h('option', '', scopeEl, label).value = value;
      scopeEl.value = host.scopes[0][0];
    }
    const note = h('div', 'tf-note', el), said = h('div', 'tf-said', el), saidText = h('span', '', said), undoBtn = button('tf-b', said, loc('Hoàn tác'));
    said.setAttribute('role', 'status');
    const old = h('div', 'tf-old', el);
    old.setAttribute('role', 'status');
    h('span', '', old, loc('Nội dung vừa đổi, danh sách này là của lúc trước.'));
    const again = button('tf-b', old, loc('Tìm lại'));
    const list = h('ul', 'tf-list', el), moreBtn = button('tf-b tf-more-b', el, loc('Hiện thêm'));
    list.setAttribute('aria-label', loc('Các chỗ sẽ được thay'));

    let open = false, replacing = false, busy = false, composing = false, stale = false, timer = 0, searchRun = 0, markRun = 0;
    let found = [], over = false, now = -1, listed = LISTED, asked = '', searched = '', before = null, rows = [], skip = new Set(), last = null;
    const query = () => ({ ...compile(qEl.value, { exact: caseEl.checked, word: wordEl.checked, loose: looseEl.checked && !replacing }), id: JSON.stringify([qEl.value, caseEl.checked, wordEl.checked, looseEl.checked && !replacing, formulaEl?.checked, scopeEl?.value]) });
    const outdated = () => searched !== query().id;
    const chosen = () => found.filter((m) => !m.why && !skip.has(spot(m)));
    const current = () => found[now] || null;

    async function collect(q, from) {
      const run = ++searchRun, breathe = slicer(), out = [];
      let first = -1, passed = false, full = false;
      if (q.key) {
        for (const u of host.units({ scope: scopeEl?.value, formulas: Boolean(formulaEl?.checked) })) {
          await breathe();
          if (run !== searchRun) return null;
          if (!u) continue;
          if (u.q !== q.id) Object.assign(u, { q: q.id, spans: find(u.text, q) });
          const here = from && (from.key ? from.key === u.key : from.id === u.id);
          for (const [start, end] of u.spans) {
            if (first < 0 && ((here && start >= (from.at || 0)) || (passed && !here))) first = out.length;
            out.push({ unit: u, start, end, why: host.why(u, start, end) });
          }
          passed ||= here;
          if (out.length >= MAX_FOUND) {
            full = true;
            break;
          }
        }
      }
      return { id: q.id, asked: q.key, found: out, over: full, now: out.length ? Math.max(0, first) : -1 };
    }
    async function search({ keep = null, go = false } = {}) {
      clearTimeout(timer);
      el.setAttribute('aria-busy', 'true');
      const r = await collect(query(), keep || at() || host.start());
      if (!r) return;
      el.setAttribute('aria-busy', 'false');
      adopt(r);
      if (go && current()) host.go(current());
    }
    function adopt(r) {
      ({ id: searched, asked, found, over, now } = r);
      stale = false;
      listed = LISTED;
      paint();
      paintList();
      mark();
    }
    function mark() {
      const run = ++markRun;
      return host.mark(found, current(), () => run === markRun && open, slicer());
    }
    const at = () => (current() ? { key: current().unit.key, at: current().start } : null);

    function recarry(r) {
      if (!skip.size) return;
      const units = new Map(r.found.map((m) => [m.unit.key, m.unit])), kept = new Set();
      for (const m of found) {
        const u = skip.has(spot(m)) && units.get(m.unit.key), to = u && carry(m.unit.text, u.text, [m.start, m.end]);
        if (to) kept.add(`${u.key}|${to[0]}`);
      }
      skip = kept;
    }
    const same = (r) => r.found.length === found.length && r.found.every((m, i) => spot(m) === spot(found[i]) && words(m) === words(found[i]) && m.why === found[i].why);
    async function refresh() {
      if (!open || busy || composing) return;
      if (outdated()) return settleQuery();
      const r = await collect(query(), at() || host.start());
      if (!r || !open || busy) return;
      if (!replacing || same(r)) return adopt(r);
      stale = true;
      paint();
      mark();
    }
    function changed() {
      if (!open || busy) return;
      clearTimeout(timer);
      timer = setTimeout(refresh, WAIT_MS);
    }
    again.addEventListener('click', async () => {
      const r = await collect(query(), at() || host.start());
      if (!r) return;
      recarry(r);
      adopt(r);
      qEl.focus();
    });

    function countText() {
      if (!asked) return '';
      if (!found.length) return loc('Không tìm thấy');
      return over ? loc('{0} trong hơn {1} chỗ', now + 1, found.length) : loc('{0} trong {1} chỗ', now + 1, found.length);
    }
    function paint() {
      const can = host.canReplace(), may = can === true, left = replacing ? chosen().length : 0, m = current();
      count.textContent = countText();
      prev.disabled = next.disabled = !found.length;
      swap.hidden = can === null;
      swap.setAttribute('aria-expanded', String(replacing));
      more.hidden = !replacing;
      looseEl.disabled = replacing;
      toEl.readOnly = busy;
      one.disabled = busy || !may || !m || Boolean(m.why) || skip.has(spot(m));
      all.disabled = busy || !may || !left;
      all.textContent = left ? loc('Thay tất cả ({0})', left) : loc('Thay tất cả');
      note.textContent = replacing ? [...(typeof can === 'string' ? [can] : []), ...tally(found.map((x) => x.why)), ...(over ? [loc('Chỉ thay những chỗ đã tìm thấy. Hãy tìm lại sau đó để thay tiếp.')] : [])].join(' ') : '';
      note.hidden = !note.textContent;
      undoBtn.hidden = !host.canUndo();
      said.hidden = !saidText.textContent;
      old.hidden = !stale;
      rows.forEach((row, i) => row.setAttribute('aria-current', String(i === now)));
    }
    const flat = (text) => text.replace(CONTROL, ' ');
    function item(m, i) {
      const li = h('li', 'tf-item', list), { text } = m.unit, hit = flat(words(m));
      const box = h('input', '', li);
      Object.assign(box, { type: 'checkbox', checked: !m.why && !skip.has(spot(m)), disabled: Boolean(m.why) });
      const go = button('tf-hit', li), place = host.place(m.unit);
      if (place) h('span', 'tf-place', go, place);
      h('span', '', go, [...flat(text.slice(Math.max(0, m.start - 2 * AROUND), m.start))].slice(-AROUND).join(''));
      h('mark', '', go, hit);
      h('span', '', go, [...flat(text.slice(m.end, m.end + 2 * AROUND))].slice(0, AROUND).join(''));
      box.setAttribute('aria-label', loc('Thay chỗ {0}: {1}', i + 1, go.textContent));
      box.addEventListener('change', () => {
        if (box.checked) skip.delete(spot(m));
        else skip.add(spot(m));
        paint();
      });
      go.addEventListener('click', () => jump(i));
      rows.push(go);
    }
    function paintList() {
      const shown = replacing ? found.slice(0, listed) : [];
      rows = [];
      list.replaceChildren();
      shown.forEach(item);
      list.hidden = !shown.length;
      moreBtn.hidden = !replacing || found.length <= listed;
      paint();
    }
    moreBtn.addEventListener('click', () => {
      const from = listed;
      listed += LISTED;
      found.slice(from, listed).forEach((m, i) => item(m, from + i));
      moreBtn.hidden = found.length <= listed;
      rows[from]?.focus();
      paint();
    });

    function jump(i) {
      now = i;
      paint();
      host.go(current());
      mark();
    }
    async function step(by) {
      if (outdated()) return settleQuery();
      if (found.length) jump((now + by + found.length) % found.length);
    }
    function settleQuery() {
      skip = new Set();
      saidText.textContent = '';
      return search({ go: true });
    }
    function typed() {
      clearTimeout(timer);
      if (!composing) timer = setTimeout(settleQuery, WAIT_MS);
    }

    async function replace(only) {
      const picked = only ? [current()].filter((m) => m && !m.why && !skip.has(spot(m))) : chosen(), to = toEl.value.replace(CONTROL, '');
      if (busy || host.canReplace() !== true) return;
      if (outdated()) return settleQuery();
      if (!picked.length) return;
      before = { id: searched, skip };
      busy = true;
      clearTimeout(timer);
      searchRun++;
      saidText.textContent = loc('Đang thay…');
      paint();
      const ref = current(), inside = el.contains(document.activeElement);
      let r;
      try {
        r = await host.replace(picked, to, query());
      } catch (err) {
        r = { left: new Map(picked.map((m) => [m, 'refused'])), error: String(err?.message || err), grow: () => 0 };
      }
      const done = picked.filter((m) => !r.left.has(m)), gone = new Set(done), moved = new Map();
      const kept = new Set();
      for (const m of found) {
        const by = moved.get(m.unit.key) || 0;
        if (skip.has(spot(m))) kept.add(`${m.unit.key}|${m.start + by}`);
        if (m === ref) last = { key: m.unit.key, at: m.start + by + (gone.has(m) ? m.end - m.start + r.grow(m) : only ? 1 : 0) };
        if (gone.has(m)) moved.set(m.unit.key, by + r.grow(m));
      }
      skip = kept;
      busy = false;
      const text = [loc('Đã thay {0} chỗ.', done.length), ...tally(r.left.values()), ...(r.error ? [r.error] : [])].join(' ');
      saidText.textContent = text;
      if (!open) return host.toast(text);
      await search({ keep: last, go: only });
      hold(inside);
    }
    function hold(inside) {
      const a = document.activeElement;
      if (open && inside && (!el.contains(a) || a.disabled || a === undoBtn && undoBtn.hidden)) el.focus();
    }

    async function undo() {
      if (busy || !host.canUndo()) return;
      const inside = el.contains(document.activeElement);
      const { done, left } = host.undo();
      saidText.textContent = [...(done ? [loc('Đã hoàn tác.')] : []), ...(left ? [loc('{0} chỗ không quay lại được vì đã bị người khác sửa.', left)] : [])].join(' ');
      paint();
      hold(inside);
      const r = await collect(query(), at() || host.start());
      if (!r) return;
      recarry(r);
      if (before?.id === r.id) skip = new Set([...skip, ...before.skip]);
      adopt(r);
    }

    qEl.addEventListener('input', (e) => { if (!e.isComposing) typed(); });
    qEl.addEventListener('compositionstart', () => { composing = true; clearTimeout(timer); });
    qEl.addEventListener('compositionend', () => { composing = false; typed(); });
    for (const box of [caseEl, wordEl, looseEl, formulaEl, scopeEl]) {
      box?.addEventListener('change', () => {
        if (box === scopeEl) host.scoped?.(scopeEl.value);
        settleQuery();
      });
    }
    prev.addEventListener('click', () => step(-1));
    next.addEventListener('click', () => step(1));
    swap.addEventListener('click', () => {
      replacing = !replacing;
      skip = new Set();
      paint();
      if (replacing) toEl.focus();
      search({ keep: at() });
    });
    shut.addEventListener('click', close);
    one.addEventListener('click', () => replace(true));
    all.addEventListener('click', () => replace(false));
    undoBtn.addEventListener('click', undo);
    el.addEventListener('keydown', (e) => {
      if (e.isComposing || composing || e.keyCode === 229) return;
      const undoes = (e.ctrlKey || e.metaKey) && !e.shiftKey && !e.altKey && String(e.key).toLowerCase() === 'z' && e.target !== qEl && e.target !== toEl;
      if (e.key === 'Escape') close();
      else if (e.key === 'Enter' && e.target === qEl) step(e.shiftKey ? -1 : 1);
      else if (e.key === 'Enter' && e.target === toEl) replace(true);
      else if (undoes) undo();
      else {
        if (e.key === 'Enter' || e.key === 'Tab') e.stopPropagation();
        return;
      }
      e.preventDefault();
      e.stopPropagation();
    });

    function close() {
      if (!open) return;
      open = false;
      clearTimeout(timer);
      searchRun++;
      markRun++;
      host.unmark();
      el.hidden = true;
      host.back();
    }
    return {
      el, changed, close, painted: mark,
      get open() { return open; },
      get found() { return found; },
      get idle() { return !busy; },
      show() {
        if (open && el.contains(document.activeElement)) return false;
        const fresh = !open;
        if (fresh) {
          const text = host.leave();
          open = true;
          el.hidden = false;
          if (text) qEl.value = text.slice(0, MAX_QUERY);
          saidText.textContent = '';
          paint();
        }
        qEl.focus();
        qEl.select();
        if (fresh) settleQuery();
        return true;
      },
    };
  }

  window.TextFind = { compile, find, carry, marker, create };
})();
