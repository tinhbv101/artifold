// Artifold Design text editing: "Sửa chữ" in the focus view (see design spec "Text editing"). Loaded before design@1.js.
(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const WAIT = 1000, COMMIT_MS = 300, MAX_HTML = 700 << 10, LB = '\u2028';
  const CHANGED = 'changed', BOX = loc('Nội dung đã thay đổi, bạn sửa lại nhé');

  // Vietnamese IME sends Enter (keyCode 229) to confirm a word; that must not commit.
  function editKey(e) {
    if (e.isComposing || e.keyCode === 229) return null;
    if (e.key === 'Escape') return 'cancel';
    if (e.key !== 'Enter') return null;
    return e.shiftKey ? 'break' : 'commit';
  }

  // Runs inside the artboard in text mode (after bridge); helpers come in as arguments since it is serialised.
  function editBridge(T, textOf, setText, editKey, isEditable, holdsText) {
    const post = (m) => { m.t = T; parent.postMessage(m, '*'); };
    const st = document.createElement('style');
    st.textContent = '[data-dz-tx]{outline:2px dashed #3a6ea5;outline-offset:2px;cursor:text}[data-dz-tx][contenteditable]{outline-style:solid}' +
      '[data-dz-pick]{outline:2px solid #d9822b!important;outline-offset:2px}';
    document.head.append(st);
    let cur = null, old = '', path = null, hover = null, picked = null;
    const instOf = (n) => {
      let w = n.closest('[data-component]');
      for (let p = w; p; p = w.parentElement?.closest('[data-component]')) w = p;
      return w;
    };
    const instIndex = (w) => (w ? [...document.querySelectorAll('[data-component]')].filter((e) => !e.parentElement?.closest('[data-component]')).indexOf(w) : -1);
    const canEdit = (n) => isEditable(n, holdsText) && (!instOf(n) || (n.hasAttribute('data-slot') && n.closest('[data-component]') === instOf(n)));
    const pathOf = (n) => {
      const p = [];
      for (; n !== document.body; n = n.parentElement) p.unshift(Array.prototype.indexOf.call(n.parentElement.children, n));
      return p;
    };
    function finish(save) {
      const n = cur;
      if (!n) return;
      cur = null;
      n.removeAttribute('contenteditable');
      // The editor types U+00A0 for visible spaces; keep it only where the text already had one.
      let text = textOf(n);
      if (!old.includes('\u00a0')) text = text.replace(/\u00a0/g, ' ');
      // Leave the DOM exactly as the stored HTML will be: no stray markup from the editor.
      setText(n, save ? text : old);
      const w = instOf(n);
      if (save && text !== old) post(w ? { k: 'edit', path, old, text, inst: instIndex(w), slot: n.getAttribute('data-slot') } : { k: 'edit', path, old, text });
    }
    // The artboard's own handlers must not run while editing: no navigation, submits or scripted clicks.
    const stop = (e) => e.stopImmediatePropagation();
    const block = (e) => { e.stopImmediatePropagation(); e.preventDefault(); };
    addEventListener('click', block, true);
    addEventListener('dblclick', block, true);
    addEventListener('submit', block, true);
    addEventListener('mousedown', stop, true);
    addEventListener('pointerup', stop, true);
    addEventListener('mouseup', stop, true);
    // Made editable on pointerdown, so the browser's own mousedown puts the caret where the person clicked.
    addEventListener('pointerdown', (e) => {
      stop(e);
      const n = e.target;
      if (e.altKey && n instanceof Element) return pick(n === picked && picked.parentElement !== document.body ? picked.parentElement : n);
      if (n === cur || !canEdit(n) || !document.body.contains(n)) return;
      finish(true);
      cur = n;
      old = textOf(n);
      path = pathOf(n);
      n.contentEditable = 'true';
    }, true);
    addEventListener('pointerover', (e) => {
      const n = canEdit(e.target) ? e.target : null;
      if (n === hover) return;
      hover?.removeAttribute('data-dz-tx');
      hover = n;
      n?.setAttribute('data-dz-tx', '');
    }, true);
    function pick(n) {
      if (n === document.body || !document.body.contains(n)) return;
      picked?.removeAttribute('data-dz-pick');
      picked = n;
      n.setAttribute('data-dz-pick', '');
      post({ k: 'pick', path: pathOf(n), inst: instIndex(instOf(n)) });
    }
    addEventListener('message', (e) => { if (e.source === parent && e.data?.k === 'commit') finish(true); });
    addEventListener('focusout', (e) => { if (e.target === cur) finish(true); }, true);
    addEventListener('keydown', (e) => {
      if (!cur) return;
      if (e.key === ' ' && !e.isComposing && cur.closest('button,summary')) {
        e.preventDefault();
        return void document.execCommand('insertText', false, ' ');
      }
      const k = editKey(e);
      if (!k) return;
      e.preventDefault();
      const n = cur;
      if (k === 'break') document.execCommand('insertLineBreak');
      else if (k === 'commit') n.blur();
      else finish(false), n.blur();
    }, true);
    // Plain text only: no bold/italic, no pasted or dropped markup, no new paragraphs.
    addEventListener('beforeinput', (e) => {
      if (cur && (/^format|^insertParagraph|^insertFromDrop/.test(e.inputType))) e.preventDefault();
    }, true);
    addEventListener('paste', (e) => {
      if (!cur) return;
      e.preventDefault();
      document.execCommand('insertText', false, (e.clipboardData?.getData('text/plain') || '').replace(/\r?\n/g, ' '));
    }, true);
    addEventListener('drop', (e) => { if (cur) e.preventDefault(); }, true);
  }

  // Guarded writes of text edits, per artboard. A frame's base {id, html, seq} is what it showed; its edits are
  // applied to that HTML and guarded by that seq, so any change since (a person, Claude) makes the server refuse.
  // After a write the base takes the HTML sent and the seq send() returned. Nothing depends on echoes.
  function writer(o) {
    const later = o.later || setTimeout, cancel = o.cancel || clearTimeout, max = o.max ?? MAX_HTML;
    const apply = o.apply || ((html, path, old, text, m) => (m?.slot === undefined
      ? window.DesignCore.applyTextEdit(html, path, old, text) : window.DesignCore.overrideEdit(html, m.inst, m.slot, old, text)));
    const seqs = new Map(), inflight = new Map(), waits = new Map(), undos = [];
    let cur = null;
    const show = (t) => t.split(LB).join('\n');
    const bytes = (s) => new TextEncoder().encode(s).length;

    // Pending edits of one artboard go one write at a time, oldest frame first.
    function flushId(id) {
      if (inflight.has(id)) return;
      const [b, w] = [...waits].find(([x]) => x.id === id) || [];
      if (!b) return;
      cancel(w.timer);
      waits.delete(b);
      commit(b, w.edits, false);
    }
    function flush() {
      for (const id of new Set([...waits.keys()].map((b) => b.id))) flushId(id);
    }
    // Only edits whose 1 s window is over; the rest go when their timer fires.
    const flushReady = () => {
      for (const [b, w] of [...waits]) if (!w.timer) flushId(b.id);
    };
    // edits: [{path, old, text}] applied in order; undo applies them reversed.
    function commit(b, edits, undo) {
      const id = b.id, steps = undo ? [...edits].reverse().map((m) => ({ ...m, old: m.text, text: m.old })) : edits;
      const text = steps.map((m) => show(m.text)).join('\n\n');
      let html = b.html;
      for (const m of steps) if (html !== null) html = apply(html, m.path, m.old, m.text, m);
      if (html === null) return void o.onRefused(id, text, CHANGED);
      if (bytes(html) > max) return void o.onRefused(id, text, loc(`HTML của artboard tối đa {0} KB`, MAX_HTML >> 10));
      const entry = { id, edits };
      if (!undo && undos.push(entry) > 100) undos.shift();
      inflight.set(id, html);
      o.onSent(id, html, undo, b);
      o.send([{ op: 'patch', coll: 'html', id, fields: { html }, if_seq: b.seq }]).then((r) => {
        inflight.delete(id);
        if (r.ok && !r.refused?.length && !r.skipped?.length) {
          const seq = r.seq ?? seqs.get(id) ?? b.seq;
          seqs.set(id, Math.max(seqs.get(id) ?? 0, seq));
          // The sending frame and a frame rebuilt from this HTML meanwhile both now stand on this write.
          for (const x of new Set([b, cur])) if (x?.id === id && (x === b || x.html === html)) x.html = html, x.seq = seq;
          flushId(id);
          return o.onDone?.();
        }
        const i = undos.indexOf(entry);
        if (i >= 0) undos.splice(i, 1);
        // Edits held behind a refused write stand on it: refuse them too, in the same box.
        const held = [...waits].filter(([x]) => x.id === id);
        held.forEach(([x, w]) => { cancel(w.timer); waits.delete(x); });
        const all = [text, ...held.flatMap(([, w]) => w.edits.map((m) => show(m.text)))].join('\n\n');
        o.onRefused(id, all, r.error && !/thay đổi/.test(r.error) ? r.error : CHANGED);
      });
    }
    const seen = (id, seq) => seqs.set(id, Math.max(seqs.get(id) ?? 0, seq ?? 0));

    return {
      // Streams only move the last seen seq; a frame's guard stays what it showed.
      hello(recs) {
        for (const r of recs || []) if (r?.coll === 'html') seen(r.id, r.seq);
        flushReady();
      },
      batch(ops, seq) {
        for (const op of ops || []) if (op?.coll === 'html') seen(op.id, seq);
        flushReady();
      },
      // The overlay frame now shows html for artboard id; the frame keeps the returned base for its edits.
      // The same HTML again (a rebuild) keeps the base, and so its guard.
      framed(id, html) {
        if (cur?.id === id && cur.html === html) return cur;
        return (cur = { id, html, seq: seqs.get(id) ?? 0 });
      },
      // b: the base of the frame that sent the edit; an edit naming another artboard than its frame is dropped.
      edit(id, m, b = cur) {
        if (b?.id !== id) return;
        let w = waits.get(b);
        if (!w) waits.set(b, w = { edits: [], timer: 0 });
        w.edits.push(m.slot === undefined ? { path: m.path, old: m.old, text: m.text } : { path: m.path, old: m.old, text: m.text, inst: m.inst, slot: m.slot });
        w.timer ||= later(() => { w.timer = 0; flushId(id); }, WAIT);
      },
      flush,
      undo() {
        if (waits.size || inflight.size || !undos.length) return false;
        const e = undos.pop();
        const b = cur?.id === e.id ? cur : { id: e.id, html: o.html(e.id), seq: seqs.get(e.id) ?? 0 };
        commit(b, e.edits, true);
        return true;
      },
      get busy() { return Boolean(waits.size || inflight.size); },
      get canUndo() { return undos.length > 0 && !waits.size && !inflight.size; },
    };
  }

  // api: root, over, obar, oBefore, h, button, toast, mode(), editable(), reload(), refresh(), shown(id, html, base), html(id), send(ops).
  function mount(api) {
    const { h, button } = api;
    let on = false, waiting = false;
    const btn = button(api.obar, loc('Sửa chữ'), loc('Sửa chữ (T)')), undoBtn = button(api.obar, '↶', loc('Hoàn tác sửa chữ (Ctrl+Z)'));
    api.obar.insertBefore(btn, api.oBefore);
    api.obar.insertBefore(undoBtn, api.oBefore);
    btn.setAttribute('aria-pressed', 'false');
    // On the root, not the focus overlay: a refusal may land after the person left the focus view.
    const box = h('div', 'dz-tbox', api.root), boxTitle = h('div', 'dz-ttitle', box), ta = h('textarea', 'dz-cinput', box);
    const row = h('div', 'dz-crow', box), copy = button(row, loc('Chép'), loc('Chép chữ của bạn')), close = button(row, loc('Đóng'), loc('Đóng'));
    ta.readOnly = true;
    ta.rows = 4;
    ta.setAttribute('aria-label', loc('Chữ bạn đã sửa'));
    box.setAttribute('role', 'alert');
    box.hidden = true;

    const w = writer({
      html: api.html,
      send: api.send,
      onSent: (id, html, undo, b) => { if (!undo) api.shown(id, html, b); paint(); },
      onDone: () => paint(),
      onRefused(id, text, why) {
        boxTitle.textContent = why === CHANGED ? BOX : loc('Không lưu được: ') + why;
        ta.value = box.hidden ? text : ta.value + '\n\n' + text;
        box.hidden = false;
        if (!waiting) api.reload();
        paint();
      },
    });
    const usable = () => api.mode()?.k === 'focus' && api.editable();
    function paint() {
      const u = usable();
      if (on && !u) {
        on = false;
        if (waiting) return paint();
        w.flush();
        api.refresh();
      }
      btn.hidden = !u;
      undoBtn.hidden = !on;
      undoBtn.disabled = !w.canUndo;
      btn.setAttribute('aria-pressed', String(on));
      api.over.classList.toggle('dz-tmode', on);
    }
    function set(v) {
      if (v === on || (v && !usable())) return;
      if (!v) w.flush();
      on = v;
      paint();
      // Not forced: the dropped edit frame stays heard briefly for a blur commit.
      api.refresh();
      if (v) api.toast(loc('Bấm vào chữ để sửa · Enter lưu · Shift+Enter xuống dòng · Esc thôi · Alt+bấm để chọn khối'), 3000);
    }
    function undo() {
      if (w.undo()) return paint();
      if (w.busy) api.toast(loc('Đang lưu, thử lại sau giây lát'));
    }
    btn.addEventListener('click', () => set(!on));
    undoBtn.addEventListener('click', undo);
    copy.addEventListener('click', () => {
      ta.select();
      navigator.clipboard?.writeText(ta.value).catch(() => document.execCommand('copy')) ?? document.execCommand('copy');
    });
    close.addEventListener('click', () => { box.hidden = true; });
    document.addEventListener('keydown', (e) => {
      if (!usable() || e.target.closest?.('input,textarea,select,[contenteditable]')) return;
      const mod = e.ctrlKey || e.metaKey;
      if (!mod && !e.altKey && (e.key === 't' || e.key === 'T')) e.preventDefault(), set(!on);
      else if (on && mod && e.key.toLowerCase() === 'z' && !e.shiftKey) e.preventDefault(), undo();
    });
    // Pending edits are not in the outbox yet, so live's own unload guard does not see them.
    addEventListener('beforeunload', (e) => {
      if (!w.busy) return;
      w.flush();
      e.preventDefault();
      e.returnValue = '';
    });

    return {
      get on() { return on || waiting; },
      locking() {
        if (!on || waiting) return;
        waiting = true;
        api.ask({ k: 'commit' });
        setTimeout(() => {
          waiting = false;
          w.flush();
          api.reload();
        }, COMMIT_MS);
      },
      writer: w,
      paint,
      // Escape from the frame: leave text mode first.
      escape() {
        if (!on) return false;
        set(false);
        return true;
      },
      leave() {
        w.flush();
        if (on) on = false, paint();
      },
      hello: (h0) => { w.hello(h0.snapshot || h0.changes); paint(); },
      batch: (ops, seq) => { w.batch(ops, seq); paint(); },
      framed: (id, html) => w.framed(id, html),
      edit: (id, m, b) => w.edit(id, m, b),
      // A focused frame in text mode may hold typing not committed yet: keep it until the person leaves it.
      hold: (frameEl) => waiting || on && document.activeElement === frameEl,
    };
  }

  window.DesignText = { editKey, editBridge, writer, mount, LB };
})();
