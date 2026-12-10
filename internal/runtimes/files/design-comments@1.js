// Artifold Design comments: pins on artboards and a thread panel (reply, resolve, edit, delete). Loaded before design@1.js.
(() => {
  const MAX_TEXT = 4000, NARROW = 640, ARM_MS = 3000, PIN_PX = 28;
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
      const item = { id, board: c.board, text: c.text, by: typeof c.by === 'string' ? c.by : '', uid: Number.isInteger(c.uid) ? c.uid : null, at: Number.isFinite(c.at) ? c.at : null };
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

  // Code points, as the server counts them.
  function cleanText(s) {
    const t = String(s).trim(), n = [...t].length;
    return n >= 1 && n <= MAX_TEXT ? t : null;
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

  // ---- UI ----
  // api: root, bar, side, obar, oBefore, fitBox, nodes, h, button, me(), state(), d(), mode(), busy(), send(ops), open(id), toast(msg).
  function mount(api) {
    const { h, button, root } = api;
    let open = false, cmode = false, draft = null, pick = null, filter = '', key = '', ed = null, armed = null, idN = 0, last = [];
    const me = () => api.me(), member = () => me()?.id > 0, can = () => Boolean(member() && me().canEdit);

    const grp = h('div', 'dz-grp dz-cgrp');
    api.bar.insertBefore(grp, api.side);
    const tBtn = button(grp, 'Bình luận', 'Bình luận (C)');
    const oBtn = button(api.obar, 'Bình luận', 'Bình luận', 'dz-btn dz-ocmt');
    api.obar.insertBefore(oBtn, api.oBefore);

    const panel = h('aside', 'dz-cpanel', root), head = h('div', 'dz-chead', panel);
    panel.setAttribute('aria-label', 'Bình luận');
    h('div', 'dz-ctitle', head).textContent = 'Bình luận';
    const pick1 = h('select', 'dz-cfilter', head);
    pick1.setAttribute('aria-label', 'Lọc theo artboard');
    const addBtn = button(head, '+ Ghim', 'Ghim bình luận mới (C)'), xBtn = button(head, '×', 'Đóng');
    const note = h('div', 'dz-cnote', panel), hint = h('div', 'dz-cnote', panel);
    note.textContent = 'Chỉ xem: cần quyền sửa để bình luận';
    hint.textContent = 'Bấm vào một điểm trên artboard để ghim bình luận';
    const compose = h('div', 'dz-compose', panel), cLabel = h('div', 'dz-cmeta', compose);
    const cText = textBox(compose, () => submitNew(), () => { draft = null; paint(true); });
    const cRow = h('div', 'dz-crow', compose);
    button(cRow, 'Huỷ', '').addEventListener('click', () => { draft = null; paint(true); });
    button(cRow, 'Gửi', 'Gửi (Enter)', 'dz-btn dz-cmain').addEventListener('click', () => submitNew());
    const list = h('div', 'dz-clist', panel), overLayer = layer(h('div', 'dz-pins'));
    panel.hidden = grp.hidden = oBtn.hidden = true;

    function textBox(parent, ok, cancel) {
      const ta = h('textarea', 'dz-cinput', parent);
      ta.rows = 3;
      ta.setAttribute('aria-label', 'Nội dung bình luận');
      ta.addEventListener('keydown', (e) => {
        e.stopPropagation();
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
      if (!t) api.toast(`Bình luận dài 1–${MAX_TEXT.toLocaleString('vi-VN')} ký tự`);
      return t;
    };
    function submitNew() {
      const text = draft && take(cText);
      if (!text) return;
      const id = nextId();
      send(newOps(id, draft.board, draft, text));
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
      api.toast('Bình luận này không còn — nội dung bạn gõ đã được giữ ở ô soạn mới');
    }
    function submitEd() {
      if (!target(ed)) return strand(), paint(true);
      const text = take(ed.ta), t = last.find((x) => x.id === ed.root);
      if (!text) return;
      send(ed.kind === 'reply' ? replyOps(nextId(), t, text) : editOps(ed.id, text));
      ed = null;
      paint(true);
    }
    function startEd(kind, id, root, text) {
      const ta = textBox(null, submitEd, () => { ed = null; paint(true); });
      ta.value = text;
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
      cmode = on && can();
      // On a phone the panel would cover the artboards to pin on.
      if (cmode) open = innerWidth >= NARROW;
      paint(true);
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
      if (!can() || innerWidth < NARROW) return show(!open);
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
      if (!member() || (m && m.k !== 'focus')) return false;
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
      if (!member() || (m && m.k !== 'focus') || e.target.closest?.('input,textarea,select,[contenteditable]')) return;
      if (e.key === 'Escape') {
        if (escape()) e.stopPropagation();
      } else if ((e.key === 'c' || e.key === 'C') && !e.ctrlKey && !e.metaKey && !e.altKey && can()) {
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
        if (!cmode || !can()) return;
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
      if (!member()) return;
      const W = flip ? l.clientWidth : 0, H = flip ? l.clientHeight : 0;
      const put = (t, label, id) => {
        const p = button(l, label, 'Bình luận ' + label, 'dz-pin');
        Object.assign(p.style, { left: t.x * 100 + '%', top: t.y * 100 + '%' });
        p.classList.toggle('dz-fy', Boolean(flip) && t.y * H < PIN_PX);
        p.classList.toggle('dz-fx', Boolean(flip) && (1 - t.x) * W < PIN_PX);
        p.dataset.id = id;
        return p;
      };
      for (const t of last) if (t.board === l.dataset.id && (!t.resolved || t.id === pick)) put(t, String(t.n), t.id).classList.toggle('dz-cur', t.id === pick);
      if (draft?.board === l.dataset.id) put(draft, '+', '').classList.add('dz-cur');
    }

    const boardName = (id) => api.d().byId(id)?.name || 'Không tên';
    const author = (c) => c.by || (isOwn(c, me()) ? me().name : 'Thành viên');
    const when = (c) => (c.at === null ? 'Đang gửi…'
      : new Date(c.at * 1000).toLocaleString('vi-VN', { day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit' }));

    // One comment: meta line, text (as text), own actions and the open editor for it.
    function entry(parent, c, root) {
      const el = h('div', root ? 'dz-cbody' : 'dz-reply', parent), meta = h('div', 'dz-cmeta', el);
      meta.textContent = (root ? boardName(c.board) + ' · ' : '') + author(c) + ' · ' + when(c);
      if (root && c.resolved) h('span', 'dz-cdone', meta).textContent = 'Đã xong';
      if (ed?.kind === 'edit' && ed.id === c.id) return editor(el);
      h('div', 'dz-ctext', el).textContent = c.text;
      if (!can() || !isOwn(c, me())) return;
      const row = h('div', 'dz-crow', el);
      button(row, 'Sửa', '', 'dz-btn dz-clink').addEventListener('click', () => startEd('edit', c.id, root ? c.id : null, c.text));
      button(row, armed === c.id ? 'Xoá thật?' : 'Xoá', '', 'dz-btn dz-clink dz-danger').addEventListener('click', () => remove(c.id));
    }
    function editor(parent) {
      parent.append(ed.ta);
      const row = h('div', 'dz-crow', parent);
      button(row, 'Huỷ', '').addEventListener('click', () => { ed = null; paint(true); });
      button(row, ed.kind === 'reply' ? 'Trả lời' : 'Lưu', '', 'dz-btn dz-cmain').addEventListener('click', submitEd);
    }
    function card(t) {
      const c = h('article', 'dz-card', list), top = h('div', 'dz-ctop', c);
      c.dataset.id = t.id;
      c.classList.toggle('dz-cur', t.id === pick);
      c.classList.toggle('dz-done', t.resolved);
      const num = button(top, String(t.n), 'Mở artboard của bình luận ' + t.n, 'dz-cnum');
      num.addEventListener('click', () => { pick = t.id; api.open(t.board); paint(true); });
      entry(top, t, true);
      for (const r of t.replies) entry(c, r, false);
      if (ed?.kind === 'reply' && ed.root === t.id) return editor(c);
      if (!can()) return;
      const row = h('div', 'dz-crow', c);
      button(row, 'Trả lời', '', 'dz-btn dz-clink').addEventListener('click', () => startEd('reply', null, t.id, ''));
      button(row, t.resolved ? 'Mở lại' : 'Xong', '', 'dz-btn dz-clink').addEventListener('click', () => send(resolveOps(t.id, !t.resolved)));
    }

    function renderPanel() {
      const d = api.d(), boards = d.order(), shown = forBoard(last, filter || null);
      pick1.replaceChildren();
      const opt = (v, text) => Object.assign(h('option', '', pick1), { value: v, textContent: text });
      opt('', 'Tất cả artboard');
      for (const b of boards) opt(b.id, `${b.name || 'Không tên'} (${last.filter((t) => t.board === b.id && !t.resolved).length})`);
      pick1.value = filter;
      addBtn.hidden = !can();
      addBtn.setAttribute('aria-pressed', String(cmode));
      note.hidden = can();
      hint.hidden = !cmode || Boolean(draft);
      compose.hidden = !draft;
      if (draft) cLabel.textContent = 'Bình luận mới · ' + boardName(draft.board);
      const typing = ed && document.activeElement === ed.ta ? [ed.ta.selectionStart, ed.ta.selectionEnd] : null;
      list.replaceChildren();
      shown.forEach(card);
      if (!shown.length) h('div', 'dz-cnote', list).textContent = 'Chưa có bình luận nào';
      if (ed && !ed.ta.isConnected) strand();
      if (typing && ed) ed.ta.focus(), ed.ta.setSelectionRange(...typing);
    }

    // Cheap when nothing comment-related changed: design@1.js calls this on every batch.
    function paint(force) {
      const m = me(), d = api.d();
      grp.hidden = oBtn.hidden = !member();
      if (!member()) open = cmode = false, draft = ed = null;
      if (!can()) cmode = false, draft = ed = null;
      last = member() ? threads(api.state(), (id) => Boolean(d.byId(id))) : [];
      if (draft && !d.byId(draft.board)) draft = null;
      if (filter && !d.byId(filter)) filter = '';
      let fresh = false;
      for (const [id, n] of api.nodes) {
        if (!n.pins) n.pins = layer(h('div', 'dz-pins', n.el)), fresh = true;
        n.pins.dataset.id = id;
      }
      const k = JSON.stringify([last, draft, pick, filter, open, cmode, armed, m?.canEdit, d.order().map((b) => [b.id, b.name])]);
      if (k === key && !force && !fresh) return;
      key = k;
      const nOpen = last.filter((t) => !t.resolved).length;
      tBtn.textContent = oBtn.textContent = nOpen ? `Bình luận · ${nOpen}` : 'Bình luận';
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

  window.DesignComments = { toFrac, toPx, threads, forBoard, isOwn, cleanText, newOps, replyOps, resolveOps, editOps, removeOps, freshId, mount };
})();
