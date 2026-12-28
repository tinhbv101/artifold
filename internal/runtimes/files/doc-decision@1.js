(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const D = window.DocEdit;
  const STATUS = { proposed: loc('Đang đề xuất'), decided: loc('Đã quyết định'), replaced: loc('Đã thay thế') };
  const NEWER = /^([0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12})?#([A-Za-z0-9_.~:@+-]{1,40})$/;
  const NEAR = '600px 0px';
  const HTTP = /^https?:\/\/[^\s"<>]+$/i;
  const EDGE = 8, TITLE_MAX = 80, MAX_FOUND = 10, WAIT_MS = 8000, FRESH_MS = 300000, ASK_MS = 100, MAX_LINKS = 50, FIRST_ASK = 1e9;
  const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);
  const str = (v) => (typeof v === 'string' ? v : '');
  const isDay = (v) => typeof v === 'string' && /^\d{4}-\d\d-\d\d$/.test(v) && !Number.isNaN(new Date(v).getTime()) && new Date(v).toISOString().startsWith(v);
  const isWho = (v) => Number.isSafeInteger(v) && v > 0;
  const isDecision = (b) => b?.type === 'quote' && b.tone === 'decision' && !b.poll;
  const statusOf = (b) => (Object.hasOwn(STATUS, str(b.status)) ? b.status : 'decided');
  const plain = (b) => D.runsText(D.baseRuns(b.runs)).replace(/\s+/g, ' ').trim();
  const short = (t) => ([...t].length > TITLE_MAX ? [...t].slice(0, TITLE_MAX - 1).join('') + '…' : t);
  const fold = (t) => String(t).normalize('NFD').replace(/\p{M}/gu, '').toLowerCase().replace(/\u0111/g, 'd');
  const dayText = (day) => (isDay(day) ? day.split('-').reverse().join('/') : '');

  function search(blocks, own, q) {
    const words = fold(q).split(/\s+/).filter(Boolean);
    return blocks.filter((b) => b.id !== own && isDecision(b) && plain(b)).map((b) => ({ newer: '#' + b.id, title: short(plain(b)) }))
      .filter((x) => words.every((w) => fold(x.title).includes(w))).slice(0, MAX_FOUND);
  }

  function copied(b, c) {
    const text = D.runsText(b?.runs);
    if (!isDecision(b) || !text || !c || c.start !== 0 || c.end !== text.length) return null;
    return JSON.stringify({ t: text, who: b.who, due: b.due, status: b.status, newer: b.newer });
  }
  function pasted(raw, text, b, people, samePage) {
    let clip = null;
    try { clip = JSON.parse(raw); } catch { return null; }
    if (!isObj(clip) || clip.t !== text || !D.isText(b?.type) || b.type === 'code' || D.lengthOf(b.runs)) return null;
    const known = isWho(clip.who) && (samePage || Boolean(people?.some((p) => p.id === clip.who))), newer = NEWER.exec(str(clip.newer));
    const { fields } = D.retype(b, 'quote', { tone: 'decision' });
    Object.assign(fields, { runs: [{ t: text }] });
    const facts = { who: known && clip.who, due: isDay(clip.due) && clip.due, status: Object.hasOwn(STATUS, str(clip.status)) && clip.status, newer: newer && (newer[1] || samePage) && clip.newer };
    for (const [k, v] of Object.entries(facts)) if (v || b[k] != null) fields[k] = v || null;
    return { fields, lost: isWho(clip.who) && !known };
  }

  function create(o) {
    const { h, button } = o, found = new Map(), waiting = new Map(), watched = new Map(), near = new Set();
    let asks = FIRST_ASK, dialog = null, openId = null, was = null, picking = false, memory = null, timer = 0, asking = false;
    const seen = window.IntersectionObserver && new window.IntersectionObserver((es) => {
      for (const e of es) near[e.isIntersecting ? 'add' : 'delete'](e.target);
      soon();
    }, { rootMargin: NEAR });
    const rowOf = (id) => o.nodes.get(id)?.el.querySelector('.dc-dec');

    addEventListener('message', (e) => {
      const d = e.data;
      if (e.source !== window.parent || !isObj(d) || d.k !== 'decision-find' || !waiting.has(d.n)) return;
      const done = waiting.get(d.n);
      waiting.delete(d.n);
      done((Array.isArray(d.items) ? d.items : []).filter((x) => isObj(x) && NEWER.test(`${str(x.page_id)}#${str(x.block_id)}`) && x.page_id && str(x.text) && HTTP.test(str(x.url))));
    });
    function ask(msg) {
      if (!o.member() || window.parent === window) return Promise.resolve([]);
      return new Promise((ok) => {
        const n = ++asks;
        waiting.set(n, ok);
        setTimeout(() => { if (waiting.delete(n)) ok([]); }, WAIT_MS);
        window.parent.postMessage({ ...msg, k: 'decision-find', n }, '*');
      });
    }

    const farLink = (b) => (statusOf(b) === 'replaced' && NEWER.exec(str(b.newer))?.[1] ? b.newer : '');
    function forget(el) {
      watched.delete(el);
      near.delete(el);
      seen?.unobserve(el);
    }
    function watch(el, b) {
      const link = farLink(b);
      if (!link || !o.member()) return void (watched.has(el) && forget(el));
      if (!watched.has(el)) seen ? seen.observe(el) : near.add(el);
      watched.set(el, link);
      soon();
    }
    function wanted() {
      const links = new Set(), old = Date.now() - FRESH_MS;
      for (const [el, link] of watched) {
        if (!el.isConnected) forget(el);
        else if (near.has(el) && !(found.get(link)?.at > old)) links.add(link);
      }
      return [...links].slice(0, MAX_LINKS);
    }
    function soon() {
      if (!timer && !asking) timer = setTimeout(askLinks, ASK_MS);
    }
    async function askLinks() {
      timer = 0;
      const links = wanted();
      if (!links.length) return;
      asking = true;
      const items = await ask({ links: links.map((l) => { const [page, block] = l.split('#'); return { page, block }; }) });
      asking = false;
      const at = Date.now(), got = new Map(items.map((x) => [`${x.page_id}#${x.block_id}`, { url: x.url, text: short(x.text), here: x.here === true }]));
      for (const l of links) found.set(l, { at, item: got.get(l) || null });
      o.changed();
      soon();
    }

    function onPage(b, id) {
      const next = id !== b.id && o.block(id);
      return isDecision(next) && plain(next) ? { id, text: short(plain(next)) } : null;
    }
    function newerOf(b) {
      const m = statusOf(b) === 'replaced' && NEWER.exec(str(b.newer));
      if (!m) return null;
      const item = m[1] && found.get(b.newer)?.item;
      return !m[1] || item?.here ? onPage(b, m[2]) : item || null;
    }
    function nameOf(b, elsewhere) {
      const people = o.people();
      if (!isWho(b.who) || !people) return '';
      return people.find((p) => p.id === b.who)?.name || (elsewhere ? '' : loc('Người quyết định không còn mở được trang'));
    }
    function facts(b, el, name) {
      const status = statusOf(b), day = dayText(b.due);
      h('span', `dc-decst dc-decst-${status}`, el, STATUS[status]);
      if (day) h('span', '', el, day);
      if (name) h('span', 'dc-decwho', el, name);
      return [STATUS[status], day, name].filter(Boolean).join(', ');
    }
    function link(row, newer) {
      if (!newer) return;
      const text = loc('Được thay bằng: {0}', newer.text);
      if (!newer.url) return void button('dc-declink', row, text).addEventListener('click', () => o.go(newer.id));
      const a = h('a', 'dc-declink', row, text);
      a.href = newer.url;
      a.target = '_blank';
      a.rel = 'noopener noreferrer';
    }
    function view(b, body, unnamed) {
      if (!isDecision(b)) return;
      const row = h('div', 'dc-dec', body);
      facts(b, h('span', 'dc-decfacts', row), unnamed ? '' : nameOf(b, true));
      if (unnamed || !farLink(b)) return;
      watch(row, b);
      link(row, newerOf(b));
    }

    function paint() {
      const can = o.canEdit();
      for (const [id, n] of o.nodes) {
        const b = o.block(id), is = isDecision(b);
        if (is || watched.has(n.el)) watch(n.el, is ? b : {});
        const newer = is ? newerOf(b) : null, name = is ? nameOf(b) : '';
        const key = is ? JSON.stringify([b.status, b.due, name, newer, can]) : '';
        if ((n.decided || '') === key) continue;
        n.decided = key;
        const old = rowOf(id), had = old?.contains(document.activeElement);
        old?.remove();
        if (!is || !n.el.querySelector('.dc-text')) continue;
        const row = h('div', 'dc-dec', n.el.querySelector('.dc-body')), box = can ? button('dc-decfacts', row, '') : h('span', 'dc-decfacts', row);
        const said = facts(b, box, name);
        if (can) {
          box.dataset.act = 'decision';
          box.setAttribute('aria-haspopup', 'dialog');
          box.title = loc('Sửa quyết định: {0}', said);
          box.setAttribute('aria-label', box.title);
        }
        link(row, newer);
        if (had) row.querySelector('button')?.focus();
      }
      if (openId && !(can && isDecision(o.block(openId)))) close();
    }

    function close(back) {
      if (!dialog) return;
      const id = openId, el = dialog;
      dialog = openId = null;
      el.remove();
      if (back) rowOf(id)?.querySelector('button')?.focus();
    }
    function save(now) {
      const id = openId, fields = {};
      for (const k of ['who', 'due', 'status', 'newer']) if ((now[k] || null) !== (was[k] ?? null)) fields[k] = now[k] || null;
      if (fields.status === 'decided' && !was.status) delete fields.status;
      if (Object.keys(fields).length) o.patch(id, fields);
      close(true);
    }
    function open(id) {
      close();
      const b = o.block(id);
      if (!isDecision(b) || !o.canEdit()) return;
      was = { who: b.who, due: b.due, status: b.status, newer: b.newer };
      openId = id;
      let newer = str(b.newer);
      const el = dialog = h('div', 'dc-tkdlg', o.root);
      el.setAttribute('role', 'dialog');
      el.setAttribute('aria-label', loc('Quyết định'));
      const field = (tag, cls, label) => {
        const wrap = h('label', 'dc-tkfield', el);
        h('span', '', wrap, label);
        const control = h(tag, cls, wrap);
        control.setAttribute('aria-label', label);
        return control;
      };
      const option = (sel, value, text) => { h('option', '', sel, text).value = value; };
      const status = field('select', 'dc-type dc-decstatus', loc('Trạng thái'));
      for (const [k, t] of Object.entries(STATUS)) option(status, k, t);
      status.value = statusOf(b);
      const person = field('select', 'dc-type dc-decwhosel', loc('Người quyết định')), people = o.people() || [];
      option(person, '', loc('Không ghi ai'));
      for (const p of people) option(person, String(p.id), p.name);
      if (isWho(b.who) && !people.some((p) => p.id === b.who)) option(person, String(b.who), nameOf(b) || loc('Người đã ghi'));
      person.value = isWho(b.who) ? String(b.who) : '';
      const day = field('input', 'dc-type dc-tkdate', loc('Ngày quyết định'));
      day.type = 'date';
      day.value = isDay(b.due) ? b.due : '';

      const next = h('div', 'dc-tkfield dc-decnext', el);
      h('span', '', next, loc('Quyết định thay thế'));
      const chosen = h('p', 'dc-decnow', next), pick = button('dc-tb dc-decpick', next, loc('Chọn…'), loc('Chọn quyết định thay thế')), drop = button('dc-tb dc-decdrop', next, loc('Bỏ liên kết'));
      let title = newerOf({ ...b, status: 'replaced' })?.text || '';
      const tell = () => {
        next.hidden = status.value !== 'replaced';
        drop.hidden = !newer;
        chosen.textContent = newer ? title || loc('Đã chọn một quyết định') : loc('Chưa chọn');
      };
      tell();
      status.addEventListener('change', tell);
      drop.addEventListener('click', () => { newer = title = ''; tell(); pick.focus(); });
      pick.hidden = !window.PageEmbed;
      pick.addEventListener('click', () => {
        const r = pick.getBoundingClientRect(), label = loc('Tìm quyết định');
        picking = true;
        window.PageEmbed.picker({ x: r.left, y: r.bottom + 4, input: true, label, placeholder: label,
          search: async (q) => {
            const here = search(o.blocks(), id, q), there = await ask({ q: String(q).slice(0, 80) });
            return [...here, ...there.map((x) => ({ newer: `${x.page_id}#${x.block_id}`, title: `${short(x.text)} · ${str(x.page_title)}` }))].slice(0, MAX_FOUND);
          },
          onPick: (it) => { newer = it.newer; title = it.title; tell(); },
          onClose: () => { picking = false; if (dialog === el) pick.focus(); } });
      });

      const acts = h('div', 'dc-tkacts', el), done = () => save({ who: person.value ? Number(person.value) : null, due: day.value, status: status.value, newer });
      button('dc-tb', acts, loc('Huỷ')).addEventListener('click', () => close(true));
      button('dc-tb dc-primary', acts, loc('Lưu')).addEventListener('click', done);
      el.addEventListener('keydown', (e) => {
        if (e.key === 'Escape') e.preventDefault(), close(true);
        else if (e.key === 'Enter' && e.target === day) e.preventDefault(), done();
      });
      el.addEventListener('focusout', (e) => { if (!picking && e.relatedTarget && dialog === el && !el.contains(e.relatedTarget)) close(); });
      const at = (rowOf(id) || o.nodes.get(id).el).getBoundingClientRect(), size = el.getBoundingClientRect();
      el.style.left = Math.max(EDGE, Math.min(at.left, innerWidth - size.width - EDGE)) + 'px';
      el.style.top = Math.max(EDGE, at.bottom + size.height + EDGE > innerHeight ? at.top - size.height - 4 : at.bottom + 4) + 'px';
      status.focus();
    }
    document.addEventListener('pointerdown', (e) => { if (dialog && !picking && !dialog.contains(e.target) && !e.target.closest?.('.dc-decfacts,.pe-pick')) close(); });

    function copy(e, id, c) {
      const b = o.block(id), raw = copied(b, c);
      if (!raw || !e.clipboardData) return false;
      e.preventDefault();
      memory = { raw, text: D.runsText(b.runs) };
      e.clipboardData.setData('text/plain', memory.text);
      const mark = h('span', '', null, memory.text);
      mark.setAttribute('data-doc-decision', encodeURIComponent(raw));
      e.clipboardData.setData('text/html', mark.outerHTML);
      return true;
    }
    function marked(html) {
      const m = /data-doc-decision="([^"]*)"/.exec(html);
      try { return m ? decodeURIComponent(m[1]) : ''; } catch { return ''; }
    }
    function paste(html, text, id) {
      const raw = marked(html);
      return raw ? pasted(raw, text, o.block(id), o.people(), memory?.raw === raw) : null;
    }
    return { paint, view, open, copy, paste, close };
  }

  window.DocDecision = { create, copied, pasted, search, isDecision };
})();
