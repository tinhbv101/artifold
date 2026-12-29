(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const K = window.__wbCore;
  const { h, isObj, TYPES, colorOf, GRIP_CLOSE_PX, placeBar, str, arrowPoints, pathMid, labelT, boxOf, TITLE, fontPx, align, inkOn, onPaper, FILLS,
    num } = K;
  K.board.push((C) => {
    const { root, undo, emit, undoStack, redoStack, nodes, select, settle, toast, selected, elsNow, pOp, edit, commit, panels, duplicate,
      toFront, removeSelected, elBox, view, head, people, zoomBar, EDITABLE, world, measure, schedule } = C;
    // ---- toolbar, palette ----
    const tools = h('div', 'wb-ui wb-tools', root), toolBtns = new Map();
    tools.hidden = true;
    tools.setAttribute('role', 'toolbar');
    const tbtn = (label, text, fn) => {
      const b = h('button', '', tools);
      b.type = 'button';
      b.title = label;
      b.setAttribute('aria-label', label);
      b.textContent = text;
      b.dataset.mobile = 'more';
      // Blur so a later Space pans instead of pressing the button again.
      b.addEventListener('click', () => { b.blur(); fn(); });
      return b;
    };
    for (const [t, label, glyph] of [['select', loc('Chọn'), '↖'], ['block', loc('Khối'), '▭'], ['sticky', loc('Ghi chú'), '▤'], ['text', loc('Chữ'), 'T'],
      ['section', loc('Khung'), '⬚'], ['arrow', loc('Mũi tên'), '↗'], ['pen', loc('Bút'), '✎']]) toolBtns.set(t, tbtn(label, glyph, () => setTool(t)));
    for (const t of ['select', 'block', 'text', 'arrow', 'pen']) toolBtns.get(t).dataset.mobile = 'primary';
    const toolSep = h('span', 'wb-sep', tools);
    tbtn(loc('Hoàn tác'), '↶', () => undo(false)).dataset.mobile = 'primary';
    tbtn(loc('Làm lại'), '↷', () => undo(true));
    const moreBtn = tbtn(loc('Thêm'), '⋯', () => setMore(moreSheet.hidden));
    moreBtn.dataset.mobile = 'primary';
    moreBtn.hidden = true;
    moreBtn.setAttribute('aria-haspopup', 'dialog');
    moreBtn.setAttribute('aria-expanded', 'false');
    function setTool(t) {
      finishEdit();
      C.tool = t;
      C.hoverId = null;
      paintTool();
    }
    // A reconnect repaints the tool without touching an open editor.
    function paintTool() {
      for (const [k, b] of toolBtns) b.setAttribute('aria-pressed', String(k === C.tool));
      moreBtn.setAttribute('aria-pressed', String(toolBtns.get(C.tool)?.dataset.mobile === 'more'));
      if (C.phone) panelsOpen = C.tool !== 'select';
      root.classList.toggle('wb-draw', C.tool !== 'select');
      C.renderSelections();
      refreshPanels();
      emit('tool', C.tool);
    }
    // Access gone without a view-only hello (403 on POST, or the stream refused): same as one.
    function revoke(locked = false) {
      if (!C.me?.canEdit && !C.me?.canComment) return;
      const typed = C.me.canEdit ? window.Unsent?.typing() : '';
      C.me = { ...C.me, canEdit: false, canComment: locked, locked };
      tools.hidden = true;
      lostRights(typed);
      paintTool();
      updatePalette();
    }
    function lostRights(typed = '') {
      C.dropDrag();
      C.stopGesture();
      const had = C.outbox.pending, view = C.outbox.view();
      C.outbox.retry();
      const keep = (o) => Boolean(C.me?.canComment) && C.isRemark(o), ops = C.outbox.unsentOps().filter((o) => !keep(o));
      const ids = C.outbox.dropAll(keep);
      undoStack.length = redoStack.length = 0;
      if (C.editing) {
        C.editing.ta.remove();
        nodes.get(C.editing.id)?.classList.remove('wb-editing');
        C.editing = null;
      }
      C.tool = 'select';
      select([]);
      settle(ids);
      if (C.me?.locked) {
        if ((ops.length || typed) && !(window.Unsent ? window.Unsent.give({ ops, view, kept: C.outbox.view(), typed }) : false)) toast(loc('Trang đã chốt — các thay đổi cuối của bạn chưa được lưu'));
      } else if ((ops.length || typed) && window.Unsent?.give({ ops, view, kept: C.outbox.view(), typed, rights: true })) return;
      else if (had && ids.length) toast(loc('Bạn không còn quyền sửa — các thay đổi chưa lưu đã bị huỷ'));
    }

    const FILL_NAMES = { yellow: loc('Vàng'), peach: loc('Cam đào'), pink: loc('Hồng'), green: loc('Xanh lá'), blue: loc('Xanh dương'), purple: loc('Tím'), white: loc('Trắng') };
    const STROKE_NAMES = { ink: loc('Mực'), terracotta: loc('Đất nung'), blue: loc('Xanh dương'), green: loc('Xanh lá'), purple: loc('Tím') };
    const colors = h('div', 'wb-ui wb-colors', root);
    colors.hidden = true;
    let colorMode = '';
    C.colorsOpen = false;
    const colorable = (el, mode) => isObj(el) && !el.locked && (TYPES[el.type]?.color === mode ||
      (mode === 'fill' ? el.type === 'shape' || el.type === 'container' : el.type === 'text' || el.type === 'arrow' || el.type === 'stroke'));
    // Fill swatches when blocks or sections are selected, else line colours for text, arrows and pen.
    function updatePalette() {
      const sel = [...selected].map((id) => elsNow()[id]);
      const mode = !C.me?.canEdit ? '' : sel.some((el) => colorable(el, 'fill')) ? 'fill' : sel.some((el) => colorable(el, 'stroke')) ? 'stroke' : '';
      // Touch shows the palette from the action bar's Màu button, keeping the small screen clear.
      colors.hidden = !mode || (C.touchUI && !C.colorsOpen);
      colorBtn.hidden = !mode;
      if (C.phone && !colors.hidden) openSheet(colors, closeColors);
      else closeSheet(colors);
      if (mode === colorMode) return;
      colorMode = mode;
      colors.replaceChildren();
      for (const [c, label] of Object.entries(mode === 'fill' ? FILL_NAMES : mode ? STROKE_NAMES : {})) {
        const b = h('button', 'wb-swatch', colors);
        b.type = 'button';
        b.title = label;
        b.setAttribute('aria-label', loc('Màu ') + label.toLowerCase());
        b.style.background = colorOf(c, mode);
        b.addEventListener('click', () => {
          const before = C.state, ops = [...selected].filter((id) => colorable(elsNow()[id], mode)).map((id) => pOp(id, { color: c }));
          edit(ops);
          commit(before, ops);
        });
      }
    }

    const panelsEl = h('div', 'wb-ui wb-panels', root);
    function refreshPanels() {
      const ids = [...selected];
      for (const p of panels) p.node.hidden = !C.me?.canEdit || !p.update(ids, C.tool);
      const any = panels.some((p) => !p.node.hidden);
      if (!any) panelsOpen = false;
      styleBtn.hidden = !(C.phone && any && C.tool === 'select');
      panelsEl.hidden = !any || (C.phone && !panelsOpen);
      if (C.phone && !panelsEl.hidden) openSheet(panelsEl, closePanels);
      else closeSheet(panelsEl);
    }
    function closePanels() {
      panelsOpen = false;
      refreshPanels();
    }
    function closeColors() {
      C.colorsOpen = false;
      updatePalette();
    }

    const phoneMq = matchMedia('(pointer:coarse) and (max-width:600px), (pointer:coarse) and (max-height:500px)'), moreItems = [];
    C.phone = false;
    let sheet = null, panelsOpen = false;
    function openSheet(node, close) {
      const prev = sheet;
      sheet = { node, close };
      root.classList.add('wb-sheet-open');
      if (C.phone && prev && prev.node !== node) prev.close();
      placeActions();
    }
    function closeSheet(node) {
      if (sheet?.node !== node) return;
      sheet = null;
      root.classList.remove('wb-sheet-open');
      placeActions();
    }
    function sheetGrip(node, close) {
      const g = h('div', 'wb-sheet-grip');
      g.setAttribute('aria-hidden', 'true');
      node.prepend(g);
      let y0 = null;
      g.addEventListener('pointerdown', (e) => {
        y0 = e.clientY;
        g.setPointerCapture?.(e.pointerId);
      });
      g.addEventListener('pointerup', (e) => {
        if (y0 !== null && e.clientY - y0 >= GRIP_CLOSE_PX) close();
        y0 = null;
      });
      g.addEventListener('pointercancel', () => { y0 = null; });
      return g;
    }
    const panelsHead = h('div', 'wb-sheet-head', panelsEl);
    const panelsClose = h('button', 'wb-sheet-close', panelsHead);
    panelsClose.type = 'button';
    panelsClose.textContent = '✕';
    panelsClose.setAttribute('aria-label', loc('Đóng bảng tuỳ chọn'));
    panelsClose.addEventListener('click', () => {
      panelsClose.blur();
      closePanels();
    });
    sheetGrip(panelsHead, closePanels);

    const moreSheet = h('div', 'wb-ui wb-sheet wb-more', root);
    moreSheet.hidden = true;
    moreSheet.setAttribute('role', 'dialog');
    moreSheet.setAttribute('aria-label', loc('Thêm công cụ'));
    const moreHead = h('div', 'wb-sheet-head', moreSheet);
    h('div', 'wb-sheet-title', moreHead).textContent = loc('Thêm');
    const moreClose = h('button', 'wb-sheet-close', moreHead);
    moreClose.type = 'button';
    moreClose.textContent = '✕';
    moreClose.setAttribute('aria-label', loc('Đóng'));
    moreClose.addEventListener('click', () => setMore(false));
    sheetGrip(moreHead, () => setMore(false));
    const moreList = h('div', 'wb-more-list', moreSheet);
    function moreRow(src) {
      const b = h('button', 'wb-more-item'), label = src.getAttribute('aria-label'), pressed = src.getAttribute('aria-pressed');
      b.type = 'button';
      b.setAttribute('aria-label', label);
      if (pressed !== null) b.setAttribute('aria-pressed', pressed);
      h('span', 'wb-more-glyph', b).textContent = src.dataset.glyph || src.textContent;
      h('span', 'wb-more-label', b).textContent = label;
      b.addEventListener('click', () => {
        setMore(false);
        src.click();
      });
      return b;
    }
    function setMore(open) {
      moreSheet.hidden = !open;
      moreBtn.setAttribute('aria-expanded', String(open));
      if (!open) return closeSheet(moreSheet);
      const srcs = [...tools.children, ...moreItems].filter((b) => b.tagName === 'BUTTON' && b.dataset.mobile === 'more' && !b.hidden);
      moreList.replaceChildren(...srcs.map(moreRow));
      openSheet(moreSheet, () => setMore(false));
    }
    function setPhone() {
      C.phone = phoneMq.matches;
      root.classList.toggle('wb-phone', C.phone);
      moreBtn.hidden = !C.phone;
      sheet?.close();
      panelsOpen = false;
      refreshPanels();
    }

    // ---- floating action bar (touch): no keyboard needed for delete, colour, duplicate, bring to front ----
    const actions = h('div', 'wb-ui wb-actions', root);
    actions.hidden = true;
    actions.setAttribute('role', 'toolbar');
    actions.setAttribute('aria-label', loc('Thao tác với phần đã chọn'));
    const abtn = (text, fn) => {
      const b = h('button', '', actions);
      b.type = 'button';
      b.textContent = text;
      b.addEventListener('click', fn);
      return b;
    };
    const colorBtn = abtn(loc('Màu'), () => {
      C.colorsOpen = !C.colorsOpen;
      updatePalette();
      placeActions();
    });
    const styleBtn = abtn(loc('Kiểu'), () => {
      panelsOpen = !panelsOpen;
      refreshPanels();
    });
    styleBtn.hidden = true;
    abtn(loc('Nhân bản'), duplicate);
    abtn(loc('Đưa lên trên'), toFront);
    abtn(loc('Xoá'), removeSelected).classList.add('wb-danger');

    // At most once per frame, and only when the selection's screen box or the free area changed.
    let actFrame = 0, actKey = '';
    function placeActions() {
      actFrame ||= requestAnimationFrame(doPlaceActions);
    }
    function doPlaceActions() {
      actFrame = 0;
      let x0 = Infinity, y0 = Infinity, x1 = -Infinity, y1 = -Infinity;
      if (C.touchUI && C.me?.canEdit && C.tool === 'select' && !C.editing && !C.pointers.size) {
        for (const id of selected) {
          const b = elBox(id);
          if (!b) continue;
          x0 = Math.min(x0, b.x); y0 = Math.min(y0, b.y); x1 = Math.max(x1, b.x + b.w); y1 = Math.max(y1, b.y + b.h);
        }
      }
      if (x0 === Infinity) {
        actKey = '';
        return (actions.hidden = true);
      }
      // Free area: the visual viewport (keyboard excluded) minus the fixed bars at its top and bottom.
      const vv = window.visualViewport || { offsetLeft: 0, offsetTop: 0, width: innerWidth, height: innerHeight };
      const key = [x0, y0, x1, y1, view.x, view.y, view.z, vv.offsetLeft, vv.offsetTop, vv.width, vv.height, colors.hidden, colorBtn.hidden, panelsEl.hidden, styleBtn.hidden, sheet?.node.className].join();
      if (key === actKey) return;
      actKey = key;
      actions.hidden = false;
      let top = vv.offsetTop + 8, bottom = vv.offsetTop + vv.height - 8;
      for (const n of [head, people, zoomBar, tools, colors, panelsEl, ...(C.phone && sheet ? [sheet.node] : [])]) {
        const r = n.getBoundingClientRect();
        if (!r.height) continue;
        if (r.top + r.height / 2 < vv.offsetTop + vv.height / 2) top = Math.max(top, r.bottom + 8);
        else bottom = Math.min(bottom, r.top - 8);
      }
      const z = view.z, ox = view.x + view.left, oy = view.y + view.top;
      // The gap clears the 44 px handles and connector dots.
      const p = placeBar({ x: x0 * z + ox, y: y0 * z + oy, w: (x1 - x0) * z, h: (y1 - y0) * z }, actions.offsetWidth, actions.offsetHeight,
        { x: vv.offsetLeft + 8, y: top, w: vv.width - 16, h: bottom - top }, 56);
      actions.hidden = !p;
      if (p) Object.assign(actions.style, { left: p.x - view.left + 'px', top: p.y - view.top + 'px' });
    }
    setPhone();
    phoneMq.addEventListener?.('change', setPhone);

    // ---- text editing in place ----
    function startEdit(id, before = C.state, created = null) {
      finishEdit();
      const el = elsNow()[id], field = EDITABLE[el?.type] || TYPES[el?.type]?.edit;
      if (!field || el.locked) return;
      const ta = h('textarea', 'wb-editor', world);
      const fromText = el.type === 'arrow' && !str(el.label) && Boolean(str(el.text));
      ta.value = fromText ? str(el.text) : str(el[field]);
      ta.maxLength = 4000;
      ta.rows = 1;
      ta.setAttribute('aria-label', loc('Sửa chữ'));
      C.editing = { id, field, ta, before, created };
      nodes.get(id)?.classList.add('wb-editing');
      placeEditor();
      // Typing is sent live; the outbox merges keystrokes into one patch per flush.
      ta.addEventListener('input', () => {
        edit([pOp(id, fromText ? { [field]: ta.value, text: null } : { [field]: ta.value })]);
        placeEditor();
        keepEditorVisible();
      });
      ta.addEventListener('keydown', (e) => {
        e.stopPropagation();
        // Vietnamese IMEs use Enter/Escape while composing.
        if (e.isComposing) return;
        if (e.key === 'Escape' || (e.key === 'Enter' && (e.metaKey || e.ctrlKey))) {
          e.preventDefault();
          finishEdit();
        }
      });
      ta.addEventListener('blur', () => finishEdit());
      C.renderSelections();
      ta.focus({ preventScroll: true });
      ta.setSelectionRange(ta.value.length, ta.value.length);
    }

    function placeEditor() {
      const ed = C.editing, el = elsNow()[ed?.id];
      if (!isObj(el)) return;
      const ta = ed.ta, st = ta.style, t = el.type;
      ta.className = 'wb-editor wb-ed-' + t;
      let b;
      if (t === 'arrow') {
        const pts = arrowPoints(C.state, el, measure), [mx, my] = pts ? pathMid(pts, labelT(el)) : [0, 0];
        b = { x: mx - 90, y: my - 12, w: 180, h: 0 };
      } else b = boxOf(el, ed.id, measure);
      Object.assign(st, {
        left: b.x + 'px', top: (t === 'container' ? b.y - TITLE - 2 : b.y) + 'px',
        fontSize: (t === 'shape' ? fontPx(el.size, 15) : t === 'text' ? fontPx(el.size, 16) : t === 'container' ? 16 : 13) + 'px',
        textAlign: t === 'shape' ? align(el.textAlign, 'center') : t === 'text' ? align(el.textAlign, 'left') : t === 'arrow' ? 'center' : 'left',
      });
      if (t === 'shape') {
        st.width = b.w + 'px';
        st.color = el.hollow ? 'var(--wb-ink)' : inkOn(colorOf(el.color, 'fill') || FILLS.green);
        // Centre vertically like the drawn label.
        st.height = 'auto';
        st.paddingTop = '8px';
        st.paddingTop = Math.max(8, (b.h - (ta.scrollHeight - 16)) / 2) + 'px';
        st.height = b.h + 'px';
        return emit('editor', { id: ed.id, ta, el });
      }
      const wrap = t === 'text' && num(el.wrap, 0) > 0;
      ta.wrap = t === 'text' && !wrap ? 'off' : 'soft';
      st.width = (wrap ? el.wrap : t === 'text' ? Math.max(b.w, 40) : b.w) + 'px';
      if (t === 'text') st.color = onPaper(el.color) || '';
      st.height = 'auto';
      st.height = ta.scrollHeight + 'px';
      if (t === 'text' && !wrap) st.width = Math.max(40, ta.scrollWidth + 2) + 'px';
      emit('editor', { id: ed.id, ta, el });
    }

    // The on-screen keyboard shrinks the visual viewport; pan so the editor stays above it.
    function keepEditorVisible() {
      const vv = window.visualViewport;
      if (!C.editing || !vv) return;
      const r = C.editing.ta.getBoundingClientRect(), dy = Math.min(r.bottom - (vv.offsetTop + vv.height - 12), r.top - (vv.offsetTop + 12));
      if (dy <= 0) return;
      view.y -= dy;
      schedule();
    }
    window.visualViewport?.addEventListener('resize', keepEditorVisible);
    window.visualViewport?.addEventListener('scroll', keepEditorVisible);

    function finishEdit() {
      const ed = C.editing;
      if (!ed) return;
      C.editing = null;
      ed.ta.remove();
      nodes.get(ed.id)?.classList.remove('wb-editing');
      C.renderSelections();
      const el = elsNow()[ed.id], val = ed.ta.value;
      if (!isObj(el)) return;
      // A new text left empty is removed and leaves no undo step.
      if (ed.created && el.type === 'text' && !val.trim()) return edit([{ op: 'delete', coll: 'elements', id: ed.id }]);
      if (ed.created || val !== str(ed.before.elements?.[ed.id]?.[ed.field])) commit(ed.before, [...(ed.created || []), pOp(ed.id, { [ed.field]: val })]);
    }
    Object.assign(C, { tools, toolBtns, tbtn, toolSep, setTool, paintTool, revoke, lostRights, updatePalette, panelsEl, refreshPanels,
      moreItems, openSheet, closeSheet, sheetGrip, placeActions, startEdit, finishEdit });
  });
})();
