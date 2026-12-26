(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const MAX_TEXT = 2000, GUEST_TEXT = 1000, GUEST_NAME = 50, GUEST_POLL_MS = 30000, ARM_MS = 3000, POP_W = 300, ID = /^[A-Za-z0-9_.~:@+-]{1,40}$/;
  const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);

  const time = (c) => (c.at === null ? Infinity : c.at);
  const byTime = (a, b) => time(a) - time(b) || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0);

  function threads(st) {
    const recs = isObj(st?.comments) ? st.comments : {}, roots = [], replies = new Map();
    for (const [id, c] of Object.entries(recs)) {
      if (!isObj(c) || typeof c.text !== 'string') continue;
      const item = { id, text: c.text, by: typeof c.by === 'string' ? c.by : '', uid: Number.isInteger(c.uid) ? c.uid : null, at: Number.isFinite(c.at) ? c.at : null, guest: c.guest === 1, bot: c.uid === 0 && c.guest !== 1, re: isObj(c.re) ? c.re : null };
      if (typeof c.parent === 'string') {
        if (c.gone === 1) continue;
        if (!replies.has(c.parent)) replies.set(c.parent, []);
        replies.get(c.parent).push(item);
      } else {
        roots.push({ ...item, x: Number(c.x) || 0, y: Number(c.y) || 0, el: typeof c.el === 'string' ? c.el : null, resolved: c.resolved === 1, gone: c.gone === 1 });
      }
    }
    roots.sort(byTime).forEach((t, i) => {
      t.n = i + 1;
      t.replies = (replies.get(t.id) || []).sort(byTime);
    });
    return roots.filter((t) => !t.gone);
  }
  const isOwn = (c, me) => Boolean(me?.id > 0 && (c.uid == null || c.uid === me.id));

  const REACTIONS = ['👍', '❤️', '😄', '🎉', '😮', '👀'];
  const reactList = (re, e) => (isObj(re) && Array.isArray(re[e]) ? re[e].filter(Number.isInteger) : []);
  function reactOps(id, re, emoji, uid) {
    const next = {};
    for (const e of REACTIONS) {
      let ids = reactList(re, e);
      if (e === emoji) ids = ids.includes(uid) ? ids.filter((x) => x !== uid) : [...ids, uid];
      if (ids.length) next[e] = ids;
    }
    return [{ op: 'patch', coll: 'comments', id, fields: { re: Object.keys(next).length ? next : null } }];
  }
  const reactionCounts = (re, uid) => REACTIONS.map((emoji) => ({ emoji, ids: reactList(re, emoji) }))
    .filter((r) => r.ids.length).map((r) => ({ emoji: r.emoji, count: r.ids.length, mine: r.ids.includes(uid) }));
  function reactRow(parent, re, uid, canReact, onPick) {
    const counts = reactionCounts(re, uid);
    if (!counts.length && !canReact) return null;
    const el = (tag, cls, text) => Object.assign(document.createElement(tag), { className: cls, textContent: text ?? '' });
    const row = el('div', 'rx');
    row.setAttribute('aria-label', loc('Cảm xúc'));
    parent.append(row);
    const btn = (box, text, label, cls) => {
      const b = el('button', cls, text);
      b.type = 'button';
      b.title = label;
      b.setAttribute('aria-label', label);
      box.append(b);
      return b;
    };
    for (const c of counts) {
      const b = btn(row, `${c.emoji} ${c.count}`, loc(`{0} {1} người{2}`, c.emoji, c.count, c.mine ? loc(', có bạn') : ''), c.mine ? 'rx-chip rx-on' : 'rx-chip');
      b.setAttribute('aria-pressed', String(c.mine));
      b.disabled = !canReact;
      b.addEventListener('click', () => onPick(c.emoji));
    }
    if (!canReact) return row;
    const add = btn(row, '☺+', loc('Thêm cảm xúc'), 'rx-chip rx-add'), pick = el('div', 'rx-pick');
    pick.hidden = true;
    row.append(pick);
    add.setAttribute('aria-expanded', 'false');
    add.addEventListener('click', () => {
      pick.hidden = !pick.hidden;
      add.setAttribute('aria-expanded', String(!pick.hidden));
    });
    for (const e of REACTIONS) btn(pick, e, loc('Thả ') + e, 'rx-opt').addEventListener('click', () => onPick(e));
    return row;
  }

  function cleanText(s, max = MAX_TEXT) {
    const t = String(s).trim(), n = [...t].length;
    return n >= 1 && n <= max ? t : null;
  }

  const fold = (s) => String(s).normalize('NFD').replace(/\p{M}/gu, '').replace(/[đĐ]/g, 'd').toLowerCase();
  function mentionAt(text, caret) {
    const m = /(?:^|[^\p{L}\p{N}_])@(\S{0,64})$/u.exec(String(text).slice(0, caret));
    return m ? { start: caret - m[1].length - 1, q: m[1] } : null;
  }
  function matchPeople(list, q) {
    const f = fold(q), rank = (p) => {
      const name = fold(p.name), tok = p.token.slice(1).toLowerCase();
      if (f === '' || name.split(/\s+/).some((w) => w.startsWith(f)) || tok.startsWith(f)) return 0;
      return name.includes(f) || tok.includes(f) ? 1 : 2;
    };
    return list.map((p) => [rank(p), p]).filter(([r]) => r < 2).sort((a, b) => a[0] - b[0]).map(([, p]) => p).slice(0, 6);
  }
  const MENTION = /(^|[^\p{L}\p{N}_])@(~[0-9]{1,19}|[A-Za-z0-9._-]+(?:@[A-Za-z0-9.-]+\.[A-Za-z]{2,})?)/gu;
  function mentionParts(text, people) {
    const s = String(text), known = new Set(people.map((p) => p.token.toLowerCase())), out = [];
    let at = 0;
    for (const m of s.matchAll(MENTION)) {
      const tok = '@' + m[2].replace(/\.+$/, ''), i = m.index + m[1].length;
      if (!known.has(tok.toLowerCase())) continue;
      if (i > at) out.push({ t: s.slice(at, i) });
      out.push({ t: tok, m: true });
      at = i + tok.length;
    }
    if (at < s.length || !out.length) out.push({ t: s.slice(at) });
    return out;
  }
  function hashThread(hash) {
    if (!String(hash).startsWith('#thread=')) return null;
    try { return decodeURIComponent(hash.slice(8)); } catch (_) { return null; }
  }

  window.WhiteboardComments = { REACTIONS, reactOps, reactionCounts, reactRow, threads, isOwn, cleanText, mentionAt, matchPeople, mentionParts, hashThread };

  window.Whiteboard.register((api) => {
    const { h } = api;
    let final = false, last = [], cur = null, ed = null, armed = null, open = false, filter = 'open', people = [], mp = null;
    let want = hashThread(location.hash), popKey = '';
    if (want && !ID.test(want)) want = null;
    const me = () => api.me, member = () => me()?.id > 0 && !final, can = () => member() && api.canComment(), rewords = () => can() && api.canEdit();
    const guestURL = location.pathname.split('/').slice(0, 3).join('/') + '/_live/guest-comments';
    let guestOn = false, guestRecs = {}, guestPoll = null;
    const guest = () => guestOn && me()?.id === 0 && !final, shown = () => member() || guest();

    function button(parent, text, label, cls = 'wb-cb') {
      const b = h('button', cls, parent);
      b.type = 'button';
      b.textContent = text;
      if (label) b.title = label;
      b.setAttribute('aria-label', label || text);
      return b;
    }
    const on = (b, fn) => b.addEventListener('click', (e) => { e.stopPropagation?.(); fn(); b.blur(); });

    const pins = h('div', 'wb-cpins', api.world);
    const listBtn = button(api.root, loc('Bình luận'), loc('Danh sách bình luận'), 'wb-ui wb-cbtn');
    const panel = h('aside', 'wb-ui wb-cpanel', api.root), head = h('div', 'wb-chead', panel);
    panel.setAttribute('aria-label', loc('Bình luận'));
    h('div', 'wb-ctitle', head).textContent = loc('Bình luận');
    const pick = h('select', 'wb-cfilter', head);
    pick.setAttribute('aria-label', loc('Lọc bình luận'));
    for (const [v, t] of [['open', loc('Đang mở')], ['done', loc('Đã xong')], ['all', loc('Tất cả')]]) Object.assign(h('option', '', pick), { value: v, textContent: t });
    const newBtn = button(head, loc('Bình luận mới'), loc('Bình luận mới'));
    newBtn.hidden = true;
    const closePanel = button(head, '×', loc('Đóng danh sách'));
    const list = h('div', 'wb-clist', panel);
    const pop = h('div', 'wb-ui wb-cpop', api.root);
    pop.setAttribute('role', 'dialog');
    pop.setAttribute('aria-label', loc('Chuỗi bình luận'));
    const mlist = h('ul', 'wb-ui wb-mpick', api.root);
    mlist.id = 'wb-mpick';
    mlist.setAttribute('role', 'listbox');
    mlist.setAttribute('aria-label', loc('Nhắc đến'));
    panel.hidden = pop.hidden = mlist.hidden = true;

    const nameIn = h('input', 'wb-cname');
    nameIn.maxLength = GUEST_NAME;
    nameIn.placeholder = loc('Tên của bạn');
    nameIn.autocomplete = 'name';
    nameIn.setAttribute('aria-label', loc('Tên của bạn'));
    nameIn.addEventListener('keydown', (e) => e.stopPropagation());
    const ta = h('textarea', 'wb-cinput');
    ta.rows = 3;
    ta.setAttribute('aria-label', loc('Nội dung bình luận'));
    ta.setAttribute('aria-autocomplete', 'list');
    ta.setAttribute('aria-controls', mlist.id);
    ta.addEventListener('input', () => mFind());
    ta.addEventListener('blur', () => mClose());
    ta.addEventListener('keydown', (e) => {
      e.stopPropagation();
      if (mKey(e)) return;
      if (e.key === 'Enter' && !e.shiftKey && !e.isComposing && e.keyCode !== 229) e.preventDefault(), submit();
      else if (e.key === 'Escape') e.preventDefault(), close();
    });

    function mClose() {
      mp = null;
      mlist.hidden = true;
      ta.setAttribute('aria-expanded', 'false');
    }
    function mFind() {
      const at = people.length && ta.selectionStart === ta.selectionEnd ? mentionAt(ta.value, ta.selectionStart) : null;
      const items = at ? matchPeople(people, at.q) : [];
      if (!items.length) return mClose();
      mp = { start: at.start, items, i: 0 };
      mPaint();
    }
    function mPaint() {
      const r = ta.getBoundingClientRect(), rr = api.root.getBoundingClientRect();
      mlist.replaceChildren();
      mp.items.forEach((p, k) => {
        const o = h('li', 'wb-mopt', mlist);
        o.id = 'wb-mopt-' + k;
        o.setAttribute('role', 'option');
        o.setAttribute('aria-selected', String(k === mp.i));
        o.textContent = p.name + ' · ' + p.token;
        o.addEventListener('pointerdown', (e) => { e.preventDefault(); mp.i = k; mPut(); });
      });
      ta.setAttribute('aria-activedescendant', 'wb-mopt-' + mp.i);
      ta.setAttribute('aria-expanded', 'true');
      Object.assign(mlist.style, { left: r.left - rr.left + 'px', top: r.bottom - rr.top + 4 + 'px' });
      mlist.hidden = false;
    }
    function mPut() {
      const tok = mp.items[mp.i].token + ' ', c = mp.start + tok.length;
      ta.value = ta.value.slice(0, mp.start) + tok + ta.value.slice(ta.selectionStart);
      ta.setSelectionRange(c, c);
      mClose();
    }
    function mKey(e) {
      if (!mp) return false;
      const n = mp.items.length;
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') mp.i = (mp.i + (e.key === 'ArrowDown' ? 1 : n - 1)) % n, mPaint();
      else if ((e.key === 'Enter' || e.key === 'Tab') && !e.isComposing && e.keyCode !== 229) mPut();
      else if (e.key === 'Escape') mClose();
      else return false;
      e.preventDefault();
      return true;
    }

    const comments = () => (isObj(api.state.comments) ? api.state.comments : {});
    function freshId() {
      let id;
      do id = 'k' + api.newId(); while (Object.hasOwn(comments(), id));
      return id;
    }
    const send = (ops) => { if (can()) api.edit(ops); };
    const patch = (id, fields) => send([{ op: 'patch', coll: 'comments', id, fields }]);

    function pinAt(t) {
      if (!t.el) return { x: t.x, y: t.y };
      const b = api.box(t.el);
      return b ? { x: b.x + t.x * b.w, y: b.y + t.y * b.h } : null;
    }
    function place(p) {
      const id = api.hitTest(p.x, p.y), el = id ? api.elements[id] : null, b = el && el.type !== 'arrow' ? api.box(id) : null;
      const frac = (v) => Math.round(Math.min(1, Math.max(0, v)) * 1e4) / 1e4;
      cur = b && b.w > 0 && b.h > 0 && !guest()
        ? { draft: true, el: id, x: frac((p.x - b.x) / b.w), y: frac((p.y - b.y) / b.h) }
        : { draft: true, x: Math.round(p.x), y: Math.round(p.y) };
      ed = null;
      ta.value = '';
      paint(true);
      ta.focus();
    }
    function openThread(id, center) {
      const t = last.find((x) => x.id === id);
      if (!t) return;
      if (cur?.id !== id) ta.value = '';
      cur = { id };
      ed = null;
      const p = center && pinAt(t);
      if (p) {
        const r = api.root.getBoundingClientRect(), z = api.view.z;
        api.setView({ x: r.width / 2 - p.x * z, y: r.height / 2 - p.y * z });
      }
      paint(true);
    }
    function close() {
      cur = ed = null;
      mClose();
      paint(true);
    }
    async function loadGuests() {
      try {
        const r = await fetch(guestURL);
        const j = r.ok ? await r.json() : null;
        guestOn = Array.isArray(j?.comments);
        guestRecs = guestOn ? Object.fromEntries(j.comments.filter((c) => isObj(c) && typeof c.id === 'string' && isObj(c.data)).map((c) => [c.id, c.data])) : {};
      } catch (_) {
        guestOn = false;
      }
      if (guestOn && guestPoll === null) guestPoll = setInterval(loadGuests, GUEST_POLL_MS);
      paint(true);
    }
    function start() {
      if (guest()) return startGuest();
      closeList();
      api.setTool('comment');
    }
    function startGuest() {
      const r = api.root.getBoundingClientRect(), v = api.view;
      place({ x: (r.width / 2 - v.x) / v.z, y: (r.height / 2 - v.y) / v.z });
    }
    async function submitGuest() {
      const name = cleanText(nameIn.value, GUEST_NAME), text = cleanText(ta.value, GUEST_TEXT);
      if (!name) return api.toast(loc(`Hãy nhập tên (tối đa {0} ký tự)`, GUEST_NAME));
      if (!text) return api.toast(loc(`Bình luận dài 1–{0} ký tự`, GUEST_TEXT.toLocaleString('vi-VN')));
      const body = cur?.draft ? { name, text, x: Math.round(cur.x), y: Math.round(cur.y) } : { name, text, parent: cur.id };
      try {
        const r = await fetch(guestURL, { method: 'POST', body: JSON.stringify(body) });
        if (!r.ok) return api.toast((await r.json().catch(() => null))?.error || loc('Không gửi được bình luận'));
        const { id } = await r.json();
        ta.value = '';
        cur = cur?.draft && typeof id === 'string' ? { id } : cur;
      } catch (_) {
        return api.toast(loc('Không gửi được bình luận'));
      }
      await loadGuests();
    }
    function submit() {
      if (guest()) return submitGuest();
      const text = cleanText(ta.value);
      if (!text) return api.toast(loc(`Bình luận dài 1–{0} ký tự`, MAX_TEXT.toLocaleString('vi-VN')));
      const AI = window.AIBridge, asEdit = Boolean(ed);
      if (!ed && AI?.isAsk(text) && !AI.on) api.toast(AI.NO_KEY);
      if (cur?.draft) {
        const id = freshId(), data = cur.el ? { el: cur.el, x: cur.x, y: cur.y, text } : { x: cur.x, y: cur.y, text };
        send([{ op: 'set', coll: 'comments', id, data }]);
        cur = { id };
      } else if (ed) {
        patch(ed, { text });
        ed = null;
      } else if (cur) send([{ op: 'set', coll: 'comments', id: freshId(), data: { parent: cur.id, text } }]);
      if (!asEdit) AI?.thread?.(text);
      ta.value = '';
      paint(true);
    }
    function remove(id) {
      if (armed !== id) {
        armed = id;
        setTimeout(() => { if (armed === id) armed = null, paint(true); }, ARM_MS);
        return paint(true);
      }
      armed = null;
      patch(id, { gone: 1 });
      if (cur?.id === id) cur = null;
      paint(true);
    }

    api.addTool({ id: 'comment', label: loc('Bình luận'), glyph: '❝', key: 'c', gesture: (p0) => ({
      end() {
        api.setTool('select');
        place(p0);
      },
    }) });
    api.addKey((e) => {
      if (!api.canEdit() && can() && !(e.ctrlKey || e.metaKey || e.altKey)) {
        if (e.key.toLowerCase() === 'c') return api.setTool('comment'), true;
        if (e.key === 'Escape' && !cur && api.tool === 'comment') return api.setTool('select'), true;
      }
      if (e.key !== 'Escape' || !cur) return false;
      close();
      return true;
    });

    const author = (c) => (c.by || (isOwn(c, me()) ? me().name : loc('Thành viên'))) + (c.guest ? loc(' · Khách') : '');
    const when = (c) => (c.at === null ? loc('Đang gửi…')
      : new Date(c.at * 1000).toLocaleString('vi-VN', { day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit' }));
    function textInto(parent, text) {
      parent.append(...mentionParts(text, people).map((p) => (p.m ? Object.assign(h('span', 'mention'), { textContent: p.t }) : document.createTextNode(p.t))));
    }
    function entry(parent, c) {
      const el = h('div', 'wb-centry', parent);
      h('div', 'wb-cmeta', el).textContent = author(c) + ' · ' + when(c);
      if (ed === c.id) return el.append(ta);
      textInto(h('div', 'wb-ctext', el), c.text);
      reactRow(el, c.re, me()?.id, can(), (e) => send(reactOps(c.id, c.re, e, me().id)));
      const own = isOwn(c, me());
      if (!can() || !(own || c.guest || c.bot)) return;
      const row = h('div', 'wb-crow', el);
      if (own && rewords()) on(button(row, loc('Sửa'), '', 'wb-cb wb-clink'), () => { ed = c.id; ta.value = c.text; paint(true); ta.focus(); });
      on(button(row, armed === c.id ? loc('Xoá thật?') : loc('Xoá'), '', 'wb-cb wb-clink wb-cdanger'), () => remove(c.id));
    }
    function buildPop(t) {
      pop.replaceChildren();
      const top = h('div', 'wb-crow wb-ctop', pop);
      h('div', 'wb-ctitle', top).textContent = t ? loc(`Bình luận {0}`, t.n) + (t.resolved ? loc(' · Đã xong') : '') : loc('Bình luận mới');
      on(button(top, '×', loc('Đóng')), close);
      if (t) {
        entry(pop, t);
        for (const r of t.replies) entry(pop, r);
        window.Remind?.button(h('div', 'wb-crow', pop), t.id, 'wb-cb');
      }
      if (!can() && !(guest() && (!t || t.guest))) {
        if (!t) cur = null;
        return;
      }
      if (guest()) pop.append(nameIn);
      if (!ed) pop.append(ta);
      const row = h('div', 'wb-crow', pop);
      if (ed) on(button(row, loc('Huỷ'), ''), () => { ed = null; ta.value = ''; paint(true); });
      if (t && !ed && can()) on(button(row, t.resolved ? loc('Mở lại') : loc('Xong'), ''), () => patch(t.id, { resolved: t.resolved ? null : 1 }));
      on(button(row, ed ? loc('Lưu') : t ? loc('Trả lời') : loc('Gửi'), '', 'wb-cb wb-cmain'), submit);
    }
    function placePop() {
      const t = cur?.id ? last.find((x) => x.id === cur.id) : null, p = t ? pinAt(t) : cur?.draft ? pinAt(cur) : null;
      const v = api.view, r = api.root.getBoundingClientRect();
      placeAt(r, p ? p.x * v.z + v.x : r.width / 2, p ? p.y * v.z + v.y : r.height / 3);
    }
    function placeAt(r, sx, sy) {
      pop.style.left = Math.max(8, Math.min(sx + 18, r.width - POP_W - 8)) + 'px';
      pop.style.top = Math.max(8, Math.min(sy - 12, r.height - 160)) + 'px';
    }
    function pin(x, y, label, id) {
      const p = button(pins, label, loc('Bình luận ') + label, 'wb-ui wb-cpin');
      p.style.left = x + 'px';
      p.style.top = y + 'px';
      p.dataset.id = id;
      return p;
    }
    function paintPins() {
      pins.replaceChildren();
      if (!shown()) return;
      for (const t of last) {
        if (t.resolved && t.id !== cur?.id) continue;
        const p = pinAt(t);
        if (!p) continue;
        const b = pin(p.x, p.y, String(t.n), t.id);
        b.classList.toggle('wb-ccur', t.id === cur?.id);
        on(b, () => openThread(t.id));
      }
      if (cur?.draft) {
        const p = cur.el ? pinAt(cur) : cur;
        if (p) pin(p.x, p.y, '+', '').classList.add('wb-ccur');
      }
    }
    function paintList() {
      list.replaceChildren();
      const shown = last.filter((t) => filter === 'all' || (filter === 'done') === t.resolved);
      for (const t of shown) {
        const c = h('article', 'wb-ccard', list);
        c.dataset.id = t.id;
        c.classList.toggle('wb-ccur', t.id === cur?.id);
        const go = button(c, `${t.n}. ${author(t)}`, loc('Mở bình luận ') + t.n, 'wb-cb wb-clink');
        on(go, () => openThread(t.id, true));
        textInto(h('div', 'wb-ctext', c), t.text);
        const n = t.replies.length;
        h('div', 'wb-cmeta', c).textContent = when(t) + (n ? loc(` · {0} trả lời`, n) : '') + (t.el && !api.box(t.el) ? loc(' · phần tử đã xoá') : '');
      }
      if (!shown.length) h('div', 'wb-cmeta', list).textContent = loc('Chưa có bình luận nào');
    }

    function paint(force) {
      if (!shown()) open = false, cur = ed = null;
      last = member() ? threads(api.state) : guest() ? threads({ comments: guestRecs }) : [];
      if (cur?.id && !last.some((t) => t.id === cur.id)) cur = ed = null;
      if (cur?.draft && !can() && !guest()) cur = null;
      if (ed && !rewords()) ed = null, ta.value = '';
      ta.dataset.kept = ed ? '' : '1';
      if (want && member() && last.some((t) => t.id === want)) {
        const id = want;
        want = null;
        openThread(id, true);
      }
      const nOpen = last.filter((t) => !t.resolved).length;
      listBtn.hidden = !shown();
      newBtn.hidden = !guest() && (!can() || api.canEdit());
      listBtn.textContent = nOpen ? loc(`Bình luận · {0}`, nOpen) : loc('Bình luận');
      listBtn.setAttribute('aria-pressed', String(open));
      panel.hidden = !open;
      if (open) api.openSheet(panel, closeList);
      else api.closeSheet(panel);
      paintPins();
      if (open) paintList();
      const t = cur?.id ? last.find((x) => x.id === cur.id) : null;
      const key = JSON.stringify([t, cur, ed, armed, people.length, can(), rewords(), guest()]);
      if (cur && (force || key !== popKey)) {
        const typing = document.activeElement === ta ? [ta.selectionStart, ta.selectionEnd] : null;
        buildPop(t);
        if (typing && ta.isConnected !== false) ta.focus(), ta.setSelectionRange(...typing);
      }
      popKey = key;
      pop.hidden = !cur;
      if (!cur) mClose();
      if (cur && api.isPhone()) {
        pop.style.left = pop.style.top = '';
        api.openSheet(pop, close);
      } else {
        api.closeSheet(pop);
        if (cur) placePop();
      }
    }

    function closeList() {
      open = false;
      paint(true);
    }
    on(listBtn, () => { open = !open; paint(true); });
    on(closePanel, closeList);
    on(newBtn, start);
    listBtn.dataset.glyph = '☰';
    api.addMore(listBtn);
    api.sheetGrip(panel, closeList);
    pick.addEventListener('change', () => { filter = pick.value; paint(true); });
    addEventListener('message', (e) => {
      if (e.source !== window.parent || window.parent === window || !isObj(e.data)) return;
      const m = e.data;
      if (m.k === 'people' && Array.isArray(m.list)) {
        people = m.list.filter((p) => isObj(p) && typeof p.name === 'string' && typeof p.token === 'string' && p.token.startsWith('@'));
        paint(true);
      } else if (m.k === 'open-thread' && typeof m.id === 'string' && ID.test(m.id)) {
        want = m.id;
        paint(true);
      }
    });
    addEventListener('hashchange', () => {
      want = hashThread(location.hash);
      paint(true);
    });
    api.on('hello', ({ final: f }) => {
      final = Boolean(f);
      paint(true);
      if (me()?.id === 0 && !final) loadGuests();
    });
    api.on('render', () => paint(false));
    api.on('view', () => { if (cur) placePop(); });
  });
})();
