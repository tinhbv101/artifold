// Artifold Design comments: pins on artboards and a thread panel (reply, resolve, edit, delete). Loaded before design@1.js.
(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const MAX_TEXT = 4000, GUEST_TEXT = 1000, GUEST_NAME = 50, GUEST_POLL_MS = 30000, NARROW = 640, ARM_MS = 3000, PIN_PX = 28;
  const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);
  const own = (o, k) => (isObj(o) && Object.hasOwn(o, k) ? o[k] : undefined);
  const frac = (v) => (Number.isFinite(v) ? Math.min(1, Math.max(0, v)) : 0);

  // ---- pure (node-tested) ----

  // A pin as fractions of the artboard, so it stays on the same spot after a resize.
  const toFrac = (x, y, w, h) => (w > 0 && h > 0 ? { x: Math.round(frac(x / w) * 1e4) / 1e4, y: Math.round(frac(y / h) * 1e4) / 1e4 } : null);
  const toPx = (c, w, h) => ({ x: frac(c.x) * w, y: frac(c.y) * h });

  // Own pending records have no server time yet: they sort last.
  const time = (c) => (c.at === null ? Infinity : c.at);
  const byTime = (a, b) => time(a) - time(b) || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0);

  // Live threads on live artboards with their live replies; open first, then by time.
  // n numbers every root by creation, gone ones too, so deletes never renumber the rest.
  function threads(st, isLive) {
    const recs = isObj(own(st, 'comments')) ? st.comments : {}, roots = [], replies = new Map(), hidden = new Set();
    for (const [id, c] of Object.entries(recs)) {
      if (!isObj(c) || typeof c.text !== 'string') continue;
      const item = { id, board: c.board, text: c.text, by: typeof c.by === 'string' ? c.by : '', uid: Number.isInteger(c.uid) ? c.uid : null, at: Number.isFinite(c.at) ? c.at : null, guest: c.guest === 1, bot: c.uid === 0 && c.guest !== 1, re: isObj(c.re) ? c.re : null };
      if (typeof c.parent === 'string') {
        if (c.gone === 1) continue;
        if (!replies.has(c.parent)) replies.set(c.parent, []);
        replies.get(c.parent).push(item);
      } else {
        roots.push({ ...item, x: frac(c.x), y: frac(c.y), resolved: c.resolved === 1, replies: [] });
        if (c.gone === 1 || !isLive(c.board)) hidden.add(id);
      }
    }
    roots.sort(byTime).forEach((t, i) => {
      t.n = i + 1;
      t.replies = (replies.get(t.id) || []).sort(byTime);
    });
    return roots.filter((t) => !hidden.has(t.id)).sort((a, b) => a.resolved - b.resolved || byTime(a, b));
  }
  const forBoard = (list, board) => (board ? list.filter((t) => t.board === board) : list);

  // Only the writer can hold a record the server has not stamped yet.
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


  // Code points, as the server counts them.
  function cleanText(s, max = MAX_TEXT) {
    const t = String(s).trim(), n = [...t].length;
    return n >= 1 && n <= max ? t : null;
  }

  // The server stamps by, uid and at; a set must not carry them.
  const newOps = (id, board, pin, text) => [{ op: 'set', coll: 'comments', id, data: { board, x: pin.x, y: pin.y, text } }];
  const replyOps = (id, root, text) => [{ op: 'set', coll: 'comments', id, data: { board: root.board, parent: root.id, text } }];
  const patch = (id, fields) => [{ op: 'patch', coll: 'comments', id, fields }];
  const resolveOps = (id, on) => patch(id, { resolved: on ? 1 : null });
  const editOps = (id, text) => patch(id, { text });
  const removeOps = (id) => patch(id, { gone: 1 });

  // The "c" keeps these apart from design@1.js's artboard ids from the same client.
  function freshId(st, client, n) {
    for (;;) {
      const id = `${client}:c${++n}`;
      if (!Object.values(st || {}).some((recs) => isObj(recs) && Object.hasOwn(recs, id))) return [id, n];
    }
  }

  // ---- mentions (node-tested) ----
  const fold = (s) => String(s).normalize('NFD').replace(/\p{M}/gu, '').replace(/[đĐ]/g, 'd').toLowerCase();
  // Same boundary as the server's parser, so "mail@x" never opens the picker.
  function mentionAt(text, caret) {
    const m = /(?:^|[^\p{L}\p{N}_])@(\S{0,64})$/u.exec(String(text).slice(0, caret));
    return m ? { start: caret - m[1].length - 1, q: m[1] } : null;
  }
  // Word starts (name words, token local part) rank before mid-word matches, so the cap never hides a better one.
  function matchPeople(list, q) {
    const f = fold(q), rank = (p) => {
      const name = fold(p.name), tok = p.token.slice(1).toLowerCase();
      if (f === '' || name.split(/\s+/).some((w) => w.startsWith(f)) || tok.startsWith(f)) return 0;
      return name.includes(f) || tok.includes(f) ? 1 : 2;
    };
    return list.map((p) => [rank(p), p]).filter(([r]) => r < 2).sort((a, b) => a[0] - b[0]).map(([, p]) => p).slice(0, 6);
  }
  // Mirrors mentionRE in internal/notify/mentions.go; ambiguous people carry full-email tokens, so a bare local part stays plain.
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
  const ID = /^[A-Za-z0-9_.~:@+-]{1,40}$/;
  function hashThread(hash) {
    if (!String(hash).startsWith('#thread=')) return null;
    try { return decodeURIComponent(hash.slice(8)); } catch (_) { return null; }
  }

  // ---- UI ----
  // api: root, bar, side, obar, oBefore, fitBox, nodes, h, button, me(), state(), d(), mode(), busy(), send(ops), open(id), toast(msg).
  function mount(api) {
    const { h, button, root } = api;
    let open = false, cmode = false, draft = null, pick = null, filter = '', key = '', ed = null, armed = null, idN = 0, last = [];
    let people = [], mp = null, want = hashThread(location.hash);
    const me = () => api.me(), member = () => me()?.id > 0, rewords = () => Boolean(member() && me().canEdit), can = () => rewords() || Boolean(member() && me().canComment);
    const guestURL = location.pathname.split('/').slice(0, 3).join('/') + '/_live/guest-comments';
    let guestOn = false, guestTried = false, guestRecs = {}, guestPoll = null;
    const guest = () => guestOn && me()?.id === 0, shown = () => member() || guest(), canWrite = () => can() || guest();

    // One picker for every comment box; under root so a panel repaint cannot drop it.
    const mlist = h('ul', 'dz-mpick', root);
    mlist.id = 'dz-mpick';
    mlist.setAttribute('role', 'listbox');
    mlist.setAttribute('aria-label', loc('Nhắc đến'));
    mlist.hidden = true;

    const grp = h('div', 'dz-grp dz-cgrp');
    api.bar.insertBefore(grp, api.side);
    const tBtn = button(grp, loc('Bình luận'), loc('Bình luận (C)'));
    const oBtn = button(api.obar, loc('Bình luận'), loc('Bình luận'), 'dz-btn dz-ocmt');
    api.obar.insertBefore(oBtn, api.oBefore);

    const panel = h('aside', 'dz-cpanel', root), head = h('div', 'dz-chead', panel);
    panel.setAttribute('aria-label', loc('Bình luận'));
    h('div', 'dz-ctitle', head).textContent = loc('Bình luận');
    const pick1 = h('select', 'dz-cfilter', head);
    pick1.setAttribute('aria-label', loc('Lọc theo artboard'));
    const addBtn = button(head, loc('+ Ghim'), loc('Ghim bình luận mới (C)')), xBtn = button(head, '×', loc('Đóng'));
    const note = h('div', 'dz-cnote', panel), hint = h('div', 'dz-cnote', panel);
    const nameIn = h('input', 'dz-cname', panel);
    nameIn.maxLength = GUEST_NAME;
    nameIn.placeholder = loc('Tên của bạn (khách)');
    nameIn.autocomplete = 'name';
    nameIn.setAttribute('aria-label', loc('Tên của bạn'));
    nameIn.addEventListener('keydown', (e) => e.stopPropagation());
    hint.textContent = loc('Bấm vào một điểm trên artboard để ghim bình luận');
    const compose = h('div', 'dz-compose', panel), cLabel = h('div', 'dz-cmeta', compose);
    const cText = textBox(compose, () => submitNew(), () => { draft = null; paint(true); });
    cText.dataset.kept = '1';
    const cRow = h('div', 'dz-crow', compose);
    button(cRow, loc('Huỷ'), '').addEventListener('click', () => { draft = null; paint(true); });
    button(cRow, loc('Gửi'), loc('Gửi (Enter)'), 'dz-btn dz-cmain').addEventListener('click', () => submitNew());
    const list = h('div', 'dz-clist', panel), overLayer = layer(h('div', 'dz-pins'));
    panel.hidden = grp.hidden = oBtn.hidden = true;

    function mClose() {
      if (!mp) return;
      mp.ta.removeAttribute('aria-activedescendant');
      mp.ta.setAttribute('aria-expanded', 'false');
      mp = null;
      mlist.hidden = true;
    }
    function mFind(ta) {
      const at = people.length && ta.selectionStart === ta.selectionEnd ? mentionAt(ta.value, ta.selectionStart) : null;
      const items = at ? matchPeople(people, at.q) : [];
      if (!items.length) return mClose();
      mp = { ta, start: at.start, items, i: 0 };
      mPaint();
    }
    function mPaint() {
      const { ta, items, i } = mp, r = ta.getBoundingClientRect();
      mlist.replaceChildren();
      items.forEach((p, k) => {
        const o = h('li', 'dz-mopt', mlist);
        o.id = 'dz-mopt-' + k;
        o.setAttribute('role', 'option');
        o.setAttribute('aria-selected', String(k === i));
        o.textContent = p.name + ' · ' + p.token;
        // pointerdown + preventDefault: the textarea keeps focus and its caret.
        o.addEventListener('pointerdown', (e) => { e.preventDefault(); mp.i = k; mPut(); });
      });
      ta.setAttribute('aria-activedescendant', 'dz-mopt-' + i);
      ta.setAttribute('aria-expanded', 'true');
      Object.assign(mlist.style, { left: r.left + 'px', top: r.bottom + 4 + 'px', width: Math.max(r.width, 200) + 'px' });
      mlist.hidden = false;
    }
    function mPut() {
      const { ta, start, items, i } = mp, tok = items[i].token + ' ', c = start + tok.length;
      ta.value = ta.value.slice(0, start) + tok + ta.value.slice(ta.selectionStart);
      ta.setSelectionRange(c, c);
      mClose();
    }
    // True when the open picker took the key.
    function mKey(e, ta) {
      if (mp?.ta !== ta) return false;
      const n = mp.items.length;
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') mp.i = (mp.i + (e.key === 'ArrowDown' ? 1 : n - 1)) % n, mPaint();
      else if ((e.key === 'Enter' || e.key === 'Tab') && !e.isComposing && e.keyCode !== 229) mPut();
      else if (e.key === 'Escape') mClose();
      else return false;
      e.preventDefault();
      return true;
    }
    function goThread(id) {
      if (typeof id !== 'string' || !ID.test(id)) return;
      want = id;
      if (member()) paint(true);
    }
    // The runtime has no session: the view page sends who can be mentioned and the #thread= it was opened with.
    addEventListener('message', (e) => {
      if (e.source !== window.parent || window.parent === window || !isObj(e.data)) return;
      const m = e.data;
      if (m.k === 'people' && Array.isArray(m.list)) {
        people = m.list.filter((p) => isObj(p) && typeof p.name === 'string' && typeof p.token === 'string' && p.token.startsWith('@'));
        if (member()) paint(true);
      } else if (m.k === 'open-thread') goThread(m.id);
    });
    addEventListener('hashchange', () => goThread(hashThread(location.hash)));
    // The list sits at a fixed spot under its box: any other scroll or a resize would leave it behind.
    addEventListener('scroll', (e) => { if (mp && e.target !== mlist && e.target !== mp.ta) mClose(); }, true);
    addEventListener('resize', () => mClose());

    function textBox(parent, ok, cancel) {
      const ta = h('textarea', 'dz-cinput', parent);
      ta.rows = 3;
      ta.setAttribute('aria-label', loc('Nội dung bình luận'));
      ta.setAttribute('aria-autocomplete', 'list');
      ta.setAttribute('aria-controls', mlist.id);
      ta.setAttribute('aria-expanded', 'false');
      ta.addEventListener('input', () => mFind(ta));
      ta.addEventListener('blur', () => { if (mp?.ta === ta) mClose(); });
      ta.addEventListener('keydown', (e) => {
        e.stopPropagation();
        if (mKey(e, ta)) return;
        if (e.key === 'Enter' && !e.shiftKey && !e.isComposing && e.keyCode !== 229) e.preventDefault(), ok();
        else if (e.key === 'Escape') e.preventDefault(), cancel();
      });
      return ta;
    }
    const nextId = () => {
      let id;
      [id, idN] = freshId(api.state(), me().client, idN);
      return id;
    };
    const send = (ops) => (can() ? api.send(ops) : null);
    const take = (ta) => {
      const t = cleanText(ta.value);
      if (!t) api.toast(loc(`Bình luận dài 1–{0} ký tự`, MAX_TEXT.toLocaleString('vi-VN')));
      const AI = window.AIBridge;
      if (t && AI?.isAsk(t) && !AI.on) api.toast(AI.NO_KEY);
      return t;
    };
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
    async function postGuest(body, ta) {
      const name = cleanText(nameIn.value, GUEST_NAME), text = cleanText(ta.value, GUEST_TEXT);
      if (!name) return api.toast(loc(`Hãy nhập tên (tối đa {0} ký tự)`, GUEST_NAME)), false;
      if (!text) return api.toast(loc(`Bình luận dài 1–{0} ký tự`, GUEST_TEXT.toLocaleString('vi-VN'))), false;
      try {
        const r = await fetch(guestURL, { method: 'POST', body: JSON.stringify({ name, text, ...body }) });
        if (!r.ok) return api.toast((await r.json().catch(() => null))?.error || loc('Không gửi được bình luận')), false;
      } catch (_) {
        return api.toast(loc('Không gửi được bình luận')), false;
      }
      ta.value = '';
      await loadGuests();
      return true;
    }
    async function submitNew() {
      if (guest()) {
        if (draft && await postGuest({ board: draft.board, x: draft.x, y: draft.y }, cText)) draft = null, paint(true);
        return;
      }
      const text = draft && take(cText);
      if (!text) return;
      const id = nextId();
      send(newOps(id, draft.board, draft, text));
      window.AIBridge?.thread?.(text);
      draft = null;
      pick = id;
      cText.value = '';
      paint(true);
    }
    // The reply's thread or the edited comment is still listed (not deleted, not filtered out).
    const target = (e) => last.some((t) => t.id === (e.kind === 'reply' ? e.root : e.id) || (e.kind === 'edit' && t.replies.some((r) => r.id === e.id)));
    // Its target went away: keep what was typed in the compose box rather than lose it.
    function strand() {
      const typed = ed.ta.value.trim() && ed.ta.value !== ed.orig ? ed.ta.value : '';
      ed = null;
      if (!typed) return;
      cText.value = cText.value.trim() ? cText.value + '\n' + typed : typed;
      api.toast(loc('Bình luận này không còn — nội dung bạn gõ đã được giữ ở ô soạn mới'));
    }
    async function submitEd() {
      if (!target(ed)) return strand(), paint(true);
      if (guest()) {
        if (ed.kind === 'reply' && await postGuest({ parent: ed.root }, ed.ta)) ed = null, paint(true);
        return;
      }
      const text = take(ed.ta), t = last.find((x) => x.id === ed.root);
      if (!text) return;
      send(ed.kind === 'reply' ? replyOps(nextId(), t, text) : editOps(ed.id, text));
      if (ed.kind === 'reply') window.AIBridge?.thread?.(text);
      ed = null;
      paint(true);
    }
    function startEd(kind, id, root, text) {
      const ta = textBox(null, submitEd, () => { ed = null; paint(true); });
      ta.value = text;
      if (kind === 'reply') ta.dataset.kept = '1';
      ed = { kind, id, root, ta, orig: text };
      paint(true);
      ta.focus();
    }
    function remove(id) {
      if (armed !== id) {
        armed = id;
        setTimeout(() => { if (armed === id) armed = null, paint(true); }, ARM_MS);
        return paint(true);
      }
      armed = null;
      if (pick === id) pick = null;
      send(removeOps(id));
      paint(true);
    }

    function show(on) {
      open = on;
      if (!on) draft = null;
      paint(true);
    }
    function setMode(on) {
      cmode = on && canWrite();
      // On a phone the panel would cover the artboards to pin on.
      if (cmode) open = innerWidth >= NARROW;
      paint(true);
    }
    // Deep link: the thread's artboard full-size, the thread selected and its pin in view.
    function jump(t) {
      pick = t.id;
      api.open(t.board);
      choose(t.id);
      overLayer.querySelector(`[data-id="${CSS.escape(t.id)}"]`)?.scrollIntoView({ block: 'center' });
    }
    function choose(id) {
      if (!id) return;
      pick = id;
      if (filter && last.find((t) => t.id === id)?.board !== filter) filter = '';
      open = true;
      paint(true);
      list.querySelector(`[data-id="${CSS.escape(id)}"]`)?.scrollIntoView({ block: 'nearest' });
    }
    // One click from closed starts commenting; viewers and phones (where comment mode hides the panel) just toggle it.
    function toggle() {
      if (!canWrite() || innerWidth < NARROW) return show(!open);
      if (open && cmode) return (cmode = false), show(false);
      open = true;
      setMode(true);
    }
    tBtn.addEventListener('click', toggle);
    oBtn.addEventListener('click', () => {
      if (!open) filter = api.mode()?.id ?? '';
      toggle();
    });
    xBtn.addEventListener('click', () => show(false));
    addBtn.addEventListener('click', () => setMode(!cmode));
    pick1.addEventListener('change', () => { filter = pick1.value; paint(true); });

    // Escape order: draft, comment mode, then (after design@1.js's menu and selection) the panel; true when used.
    function escape() {
      const m = api.mode();
      if (!shown() || (m && m.k !== 'focus')) return false;
      if (draft) draft = null;
      else if (cmode) cmode = false;
      else if (open && !api.busy()) open = false;
      else return false;
      paint(true);
      return true;
    }
    // Capture phase: runs before design@1.js would close the focus view.
    document.addEventListener('keydown', (e) => {
      const m = api.mode();
      if (!shown() || (m && m.k !== 'focus') || e.target.closest?.('input,textarea,select,[contenteditable]')) return;
      if (e.key === 'Escape') {
        if (escape()) e.stopPropagation();
      } else if ((e.key === 'c' || e.key === 'C') && !e.ctrlKey && !e.metaKey && !e.altKey && canWrite()) {
        e.preventDefault();
        setMode(!cmode);
      }
    }, true);

    // A pin layer covers an artboard; in comment mode it takes the click instead of the canvas or the frame.
    function layer(l) {
      l.addEventListener('pointerdown', (e) => { if (cmode && !e.target.closest('.dz-pin')) e.stopPropagation(); });
      l.addEventListener('click', (e) => {
        const pin = e.target.closest('.dz-pin');
        if (pin) return choose(pin.dataset.id);
        if (!cmode || !canWrite()) return;
        const r = l.getBoundingClientRect(), f = toFrac(e.clientX - r.left, e.clientY - r.top, r.width, r.height);
        if (!f) return;
        draft = { board: l.dataset.id, ...f };
        pick = null;
        open = true;
        paint(true);
        cText.focus();
      });
      return l;
    }
    // flip: the focus view clips at the artboard, so pins near its top or right edge open inward.
    function pinsInto(l, flip) {
      l.replaceChildren();
      if (!shown()) return;
      const W = flip ? l.clientWidth : 0, H = flip ? l.clientHeight : 0;
      const put = (t, label, id) => {
        const p = button(l, label, loc('Bình luận ') + label, 'dz-pin');
        Object.assign(p.style, { left: t.x * 100 + '%', top: t.y * 100 + '%' });
        p.classList.toggle('dz-fy', Boolean(flip) && t.y * H < PIN_PX);
        p.classList.toggle('dz-fx', Boolean(flip) && (1 - t.x) * W < PIN_PX);
        p.dataset.id = id;
        return p;
      };
      for (const t of last) if (t.board === l.dataset.id && (!t.resolved || t.id === pick)) put(t, String(t.n), t.id).classList.toggle('dz-cur', t.id === pick);
      if (draft?.board === l.dataset.id) put(draft, '+', '').classList.add('dz-cur');
    }

    const boardName = (id) => api.d().byId(id)?.name || loc('Không tên');
    const author = (c) => (c.by || (isOwn(c, me()) ? me().name : loc('Thành viên'))) + (c.guest ? loc(' · Khách') : '');
    const when = (c) => (c.at === null ? loc('Đang gửi…')
      : new Date(c.at * 1000).toLocaleString('vi-VN', { day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit' }));

    // One comment: meta line, text (as text), own actions and the open editor for it.
    function entry(parent, c, root) {
      const el = h('div', root ? 'dz-cbody' : 'dz-reply', parent), meta = h('div', 'dz-cmeta', el);
      meta.textContent = (root ? boardName(c.board) + ' · ' : '') + author(c) + ' · ' + when(c);
      if (root && c.resolved) h('span', 'dz-cdone', meta).textContent = loc('Đã xong');
      if (ed?.kind === 'edit' && ed.id === c.id) return editor(el);
      h('div', 'dz-ctext', el).append(...mentionParts(c.text, people).map((p) => (p.m ? Object.assign(h('span', 'mention'), { textContent: p.t }) : document.createTextNode(p.t))));
      reactRow(el, c.re, me()?.id, can(), (e) => send(reactOps(c.id, c.re, e, me().id)));
      const mine = isOwn(c, me());
      if (!can() || !(mine || c.guest || c.bot)) return;
      const row = h('div', 'dz-crow', el);
      if (mine && rewords()) button(row, loc('Sửa'), '', 'dz-btn dz-clink').addEventListener('click', () => startEd('edit', c.id, root ? c.id : null, c.text));
      button(row, armed === c.id ? loc('Xoá thật?') : loc('Xoá'), '', 'dz-btn dz-clink dz-danger').addEventListener('click', () => remove(c.id));
    }
    function editor(parent) {
      parent.append(ed.ta);
      const row = h('div', 'dz-crow', parent);
      button(row, loc('Huỷ'), '').addEventListener('click', () => { ed = null; paint(true); });
      button(row, ed.kind === 'reply' ? loc('Trả lời') : loc('Lưu'), '', 'dz-btn dz-cmain').addEventListener('click', submitEd);
    }
    function card(t) {
      const c = h('article', 'dz-card', list), top = h('div', 'dz-ctop', c);
      c.dataset.id = t.id;
      c.classList.toggle('dz-cur', t.id === pick);
      c.classList.toggle('dz-done', t.resolved);
      const num = button(top, String(t.n), loc('Mở artboard của bình luận ') + t.n, 'dz-cnum');
      num.addEventListener('click', () => { pick = t.id; api.open(t.board); paint(true); });
      entry(top, t, true);
      for (const r of t.replies) entry(c, r, false);
      if (ed?.kind === 'reply' && ed.root === t.id) return editor(c);
      const row = h('div', 'dz-crow', c);
      window.Remind?.button(row, t.id, 'dz-btn dz-clink');
      if (!can() && !(guest() && t.guest)) return;
      button(row, loc('Trả lời'), '', 'dz-btn dz-clink').addEventListener('click', () => startEd('reply', null, t.id, ''));
      if (can()) button(row, t.resolved ? loc('Mở lại') : loc('Xong'), '', 'dz-btn dz-clink').addEventListener('click', () => send(resolveOps(t.id, !t.resolved)));
    }

    function renderPanel() {
      const d = api.d(), boards = d.order(), shown = forBoard(last, filter || null);
      pick1.replaceChildren();
      const opt = (v, text) => Object.assign(h('option', '', pick1), { value: v, textContent: text });
      opt('', loc('Tất cả artboard'));
      for (const b of boards) opt(b.id, `${b.name || loc('Không tên')} (${last.filter((t) => t.board === b.id && !t.resolved).length})`);
      pick1.value = filter;
      addBtn.hidden = !canWrite();
      addBtn.setAttribute('aria-pressed', String(cmode));
      note.hidden = canWrite();
      note.textContent = loc('Chỉ xem: cần quyền sửa để bình luận');
      nameIn.hidden = !guest();
      hint.hidden = !cmode || Boolean(draft);
      compose.hidden = !draft;
      if (draft) cLabel.textContent = loc('Bình luận mới · ') + boardName(draft.board);
      const typing = ed && document.activeElement === ed.ta ? [ed.ta.selectionStart, ed.ta.selectionEnd] : null;
      list.replaceChildren();
      shown.forEach(card);
      if (!shown.length) h('div', 'dz-cnote', list).textContent = loc('Chưa có bình luận nào');
      if (ed && !ed.ta.isConnected) strand();
      if (typing && ed) ed.ta.focus(), ed.ta.setSelectionRange(...typing);
    }

    // Cheap when nothing comment-related changed: design@1.js calls this on every batch.
    function paint(force) {
      const m = me(), d = api.d();
      if (!guestTried && m?.id === 0) guestTried = true, loadGuests();
      grp.hidden = oBtn.hidden = !shown();
      if (!shown()) open = cmode = false, draft = ed = null;
      if (!canWrite()) cmode = false, draft = ed = null;
      last = member() ? threads(api.state(), (id) => Boolean(d.byId(id))) : guest() ? threads({ comments: guestRecs }, (id) => Boolean(d.byId(id))) : [];
      if (ed?.kind === 'edit' && !rewords()) ed = null;
      if (draft && !d.byId(draft.board)) draft = null;
      if (filter && !d.byId(filter)) filter = '';
      if (mp && mp.ta.isConnected === false) mClose();
      if (want && member()) {
        const t = last.find((x) => x.id === want);
        want = null;
        if (t) return jump(t);
      }
      let fresh = false;
      for (const [id, n] of api.nodes) {
        if (!n.pins) n.pins = layer(h('div', 'dz-pins', n.el)), fresh = true;
        n.pins.dataset.id = id;
      }
      const k = JSON.stringify([last, draft, pick, filter, open, cmode, armed, can(), rewords(), guest(), d.order().map((b) => [b.id, b.name])]);
      if (k === key && !force && !fresh) return;
      key = k;
      const nOpen = last.filter((t) => !t.resolved).length;
      tBtn.textContent = oBtn.textContent = nOpen ? loc(`Bình luận · {0}`, nOpen) : loc('Bình luận');
      tBtn.setAttribute('aria-pressed', String(open));
      root.classList.toggle('dz-cmode', cmode);
      panel.hidden = !open;
      for (const n of api.nodes.values()) pinsInto(n.pins);
      if (overLayer.isConnected) pinsInto(overLayer, true);
      if (open) renderPanel();
    }

    return {
      paint,
      // Focus view: the pin layer over the open artboard (showBoard replaces fitBox's children).
      over(id) {
        if (!id) return overLayer.remove();
        overLayer.dataset.id = id;
        if (overLayer.parentNode !== api.fitBox) api.fitBox.append(overLayer);
        pinsInto(overLayer, true);
      },
      escape,
      get open() { return open; }, get cmode() { return cmode; }, get pick() { return pick; }, show, setMode, choose,
    };
  }

  window.DesignComments = { REACTIONS, reactOps, reactionCounts, reactRow, toFrac, toPx, threads, forBoard, isOwn, cleanText, newOps, replyOps, resolveOps, editOps, removeOps, freshId, mentionAt, matchPeople, mentionParts, mount };
})();
