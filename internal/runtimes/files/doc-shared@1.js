(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const PAGE_ID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
  const HTTP = /^https?:\/\/[^\s"<>]+$/i;
  const SOON_MS = 60, RETRY_MS = 2000, RETRY_MAX_MS = 60000, REFRESH_MS = 300000, MAX_CHOICES = 50, TITLE_MAX = 80;
  const str = (v) => (typeof v === 'string' ? v : '');
  const list = (v) => (Array.isArray(v) ? v : []);
  const refOf = (b) => `${str(b.page)}#${str(b.block)}`;

  function create(o) {
    const { h } = o;
    let data = null, boxes = [], asked = 0, timer = 0, retry = 0, gone = false;

    const root = () => {
      const tok = o.token();
      return (tok ? '/t/' + tok : location.pathname.split('/').slice(0, 3).join('/')) + '/_live/';
    };
    const shown = () => (boxes = boxes.filter((x) => x.box.isConnected !== false));

    function link(parent, href, text) {
      if (!HTTP.test(str(href))) return;
      const a = h('a', 'ds-link', parent, text);
      a.href = href;
      a.target = '_blank';
      a.rel = 'noopener noreferrer';
    }
    function note(box, text) {
      h('p', 'ds-note', box, text).setAttribute('role', 'status');
    }
    function table(b, body) {
      const tb = h('tbody', '', h('table', 'dc-grid', h('div', 'dc-twrap', body)));
      list(b.rows).forEach((r, i) => {
        const tr = h('tr', '', tb);
        for (const cell of list(r)) o.paintRuns(h(i === 0 ? 'th' : 'td', 'ds-cell', tr), cell);
      });
    }
    function block(b, num, parent, source) {
      const type = str(b.type), el = h('div', `ds-block dc-${type}` + (type === 'heading' ? ` dc-h${b.level}` : ''), parent), body = h('div', 'dc-body', el);
      if (b.poll) return void o.poll?.(b, body, source);
      if (type === 'divider') return h('hr', '', body);
      if (type === 'table') return table(b, body);
      if (type === 'image') {
        const img = h('img', 'dc-img', body);
        if (o.imgSrc.test(str(b.src))) img.src = b.src;
        img.alt = str(b.alt);
        if (b.alt) h('div', 'dc-cap', body, b.alt);
        return;
      }
      if (type === 'embed') {
        if (PAGE_ID.test(str(b.page))) link(body, `${data.origin}/a/${b.page}` + (b.block ? '#block=' + encodeURIComponent(b.block) : ''), b.block ? loc('Mở khối dùng chung ở trang nguồn') : loc('Mở trang nhúng'));
        return;
      }
      if (type === 'check') {
        const c = h('input', 'dc-cbx', body);
        Object.assign(c, { type: 'checkbox', checked: b.checked === 1, disabled: true });
        c.setAttribute('aria-label', loc('Đánh dấu xong'));
      }
      if (type === 'number') h('span', 'dc-mark', body, num + '.');
      if (type === 'bullet') h('span', 'dc-mark', body, '•');
      if (type === 'quote') o.callout?.(b, el, body);
      if (type === 'code') el.dataset.lang = str(b.lang);
      const tx = h(type === 'code' ? 'pre' : 'div', 'ds-text', body);
      if (type === 'heading') tx.setAttribute('role', 'heading'), tx.setAttribute('aria-level', String(b.level));
      o.paintRuns(tx, b.runs);
      if (type === 'check') o.task?.(b, body);
      if (type === 'quote') o.decision?.(b, body);
    }

    function view(x) {
      const mode = gone ? 'none' : o.mode(), got = mode === 'live' ? data?.shared?.[x.ref] : null;
      if (got) return got;
      if (mode === 'draft') return { note: loc('Khối dùng chung hiện ra sau khi bạn xuất bản bản nháp.') };
      if (mode === 'live' && (!data || !x.known || o.unsent().has(x.id))) return { note: retry ? loc('Chưa tải được khối dùng chung, đang thử lại…') : loc('Đang tải…'), waiting: true };
      return { note: loc('Không hiển thị được khối dùng chung này.') };
    }
    function paint(x) {
      const v = view(x), key = JSON.stringify(v);
      x.waiting = Boolean(v.waiting);
      if (x.key === key) return;
      x.key = key;
      const { box } = x, had = box.contains(document.activeElement), held = had && document.activeElement.dataset?.pk;
      box.replaceChildren();
      box.setAttribute('aria-busy', String(x.waiting));
      if (v.note) note(box, v.note);
      if (v.state === 'deleted') note(box, loc('Khối nguồn đã bị xoá.'));
      if (v.state === 'limit') note(box, loc('Mỗi trang chỉ hiện tối đa {0} khối dùng chung.', data.max));
      if (v.state === 'ok') {
        let num = 0;
        for (const b of list(v.blocks)) block(b, num = b.type === 'number' ? num + 1 : 0, box, x.ref.split('#')[0]);
        if (v.cut) note(box, loc('Mục này quá dài nên chỉ hiện phần đầu.'));
      }
      const back = Boolean(held) && o.focusPoll(held, box);
      if (!v.url) return;
      link(h('div', 'ds-src', box), v.url, loc('Nguồn: {0}', str(v.title)));
      if (had && !back) box.querySelector('.ds-src a')?.focus();
    }

    function soon(ms = SOON_MS) {
      clearTimeout(timer);
      timer = setTimeout(load, ms);
    }
    async function load() {
      if (!shown().length || gone || o.mode() !== 'live') return;
      const mine = ++asked, asking = [...boxes];
      let next = null;
      try {
        const r = await fetch(root() + 'computed');
        if (r.ok) next = await r.json();
        else if ([401, 403, 404].includes(r.status)) next = {};
      } catch (_) {
        next = null;
      }
      if (mine !== asked) return;
      if (next) {
        data = next;
        retry = 0;
        for (const x of asking) x.known = true;
      } else {
        retry = Math.min(retry ? retry * 2 : RETRY_MS, RETRY_MAX_MS);
        soon(retry);
      }
      shown().forEach(paint);
      o.painted?.();
    }

    setInterval(() => { if (!document.hidden) load(); }, REFRESH_MS);
    document.addEventListener('visibilitychange', () => { if (!document.hidden) refetch(); });

    function refetch() {
      gone = false;
      if (shown().length) soon();
    }
    return {
      refetch, block,
      mount(box, b) {
        box.classList.add('dc-shared');
        box.setAttribute('role', 'group');
        box.setAttribute('aria-label', loc('Khối dùng chung, chỉ đọc'));
        const ref = refOf(b), x = { box, ref, id: b.id, known: Boolean(data?.shared?.[ref]) || boxes.some((y) => y.ref === ref && y.known) };
        boxes.push(x);
        paint(x);
        if (!x.known) soon();
      },
      settle() {
        if (shown().some((x) => x.waiting)) soon();
      },
      clear() {
        gone = true;
        data = null;
        asked++;
        clearTimeout(timer);
        shown().forEach(paint);
      },
      async choices(page, plain) {
        const r = await fetch(root() + 'refs?page=' + encodeURIComponent(page));
        if (!r.ok) throw new Error(String(r.status));
        const all = list((await r.json()).records).filter((x) => x.coll === 'blocks').map((x) => ({ ...x.data, id: x.id }))
          .sort((a, b) => (a.at < b.at ? -1 : a.at > b.at ? 1 : a.id < b.id ? -1 : 1));
        const named = { image: loc('Ảnh'), table: loc('Bảng') }, items = [{ id: '', title: loc('Cả trang') }];
        for (const b of all) {
          const t = (named[b.type] ? str(b.alt) || list(b.rows).flat().map(plain).join(' ') : plain(b.runs)).trim().slice(0, TITLE_MAX);
          if (named[b.type]) items.push({ id: b.id, title: t ? `${named[b.type]}: ${t}` : named[b.type] });
          else if (t) items.push({ id: b.id, title: b.type === 'heading' ? loc('Mục: {0}', t) : t });
        }
        return (q) => items.filter((x) => x.title.toLowerCase().includes(q.trim().toLowerCase())).slice(0, MAX_CHOICES);
      },
    };
  }

  window.DocShared = { create };
})();
