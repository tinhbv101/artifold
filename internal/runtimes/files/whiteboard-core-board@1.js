(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const K = window.__wbCore;
  const { viewportContent, h, Outbox, report, zOrder, arrowPoints, drawEl, str, clamp, MINZ, MAXZ, toBoard, boxOf, outerOf, TITLE, TYPES,
    isObj, NORMAL, applyOps, invert, orderWith, dupEls, FLUSH_MS, wireOp, netSkipped, num, opIds } = K;
  K.board.push((C) => {
    const root = document.getElementById('board');
    if (!root) return false;
    // Has no effect inside a frame; bars use env(safe-area-inset-*).
    const vp = document.querySelector('meta[name=viewport]');
    if (vp) vp.content = viewportContent(vp.content);
    root.classList.add('wb-on');
    root.setAttribute('aria-label', loc('Bảng trắng'));
    root.replaceChildren();
    const world = h('div', 'wb-world', root), elLayer = h('div', 'wb-els', world), selLayer = h('div', 'wb-sels', world);
    const tmpLayer = h('div', 'wb-tmp', world), marq = h('div', 'wb-marquee', world);
    marq.hidden = true;
    const cursorLayer = h('div', 'wb-cursors', root);
    const head = h('div', 'wb-ui wb-head', root), titleEl = h('div', 'wb-name', head), statusEl = h('div', 'wb-status', head);
    const roEl = h('div', 'wb-status wb-ro', head);
    roEl.textContent = loc('Chỉ xem');
    roEl.hidden = true;
    const people = h('div', 'wb-ui wb-people', root);
    const zoomBar = h('div', 'wb-ui wb-zoom', root);
    const btn = (label, text, fn) => {
      const b = h('button', '', zoomBar);
      b.type = 'button';
      b.setAttribute('aria-label', label);
      b.title = label;
      b.textContent = text;
      b.addEventListener('click', fn);
      return b;
    };

    C.state = {};
    C.me = null;
    C.es = null;
    let fitted = false, frame = 0, movingTimer = 0;
    // Confirmed server state plus own pending edits; `state` is always outbox.view() or a local edit on top of it.
    C.outbox = Outbox({});
    // touchUI: the last pointer was touch or pen, so the floating action bar is shown.
    C.touchUI = matchMedia('(pointer:coarse)').matches;
    C.metaMissing = false;
    C.tool = 'select';
    C.gesture = null;
    C.editing = null;
    C.hoverId = null;
    let idN = 0, batchN = 0;
    const view = { x: 0, y: 0, z: 1, left: 0, top: 0 };
    const nodes = new Map(), sizes = new Map(), peers = new Map(), selected = new Set(), undoStack = [], redoStack = [];
    const base = location.pathname.split('/').slice(0, 3).join('/'), loadedAt = Date.now();
    const measure = (id) => sizes.get(id) || null;
    const listeners = Object.create(null), pluginTools = new Map(), knobGestures = new WeakMap();
    const keyHooks = [], moveHooks = [], handleHooks = [], panels = [], pointHooks = [];
    C.lastHello = null;
    function emit(name, arg) {
      if (name === 'hello') C.lastHello = arg;
      for (const f of listeners[name] || []) {
        try {
          f(arg);
        } catch (err) {
          report(err);
        }
      }
    }

    // ---- rendering ----
    function reorder() {
      const ids = zOrder(C.state), kids = elLayer.children;
      if (ids.length === kids.length && ids.every((id, i) => kids[i] === nodes.get(id))) return;
      for (const id of ids) elLayer.append(nodes.get(id));
    }

    function safePoints(el) {
      try {
        return arrowPoints(C.state, el, measure);
      } catch (err) {
        report(err);
        return null;
      }
    }

    function renderIds(ids) {
      const els = C.state.elements || {}, arrows = new Set();
      let selDirty = false;
      for (const id of ids) {
        const old = nodes.get(id);
        if (!Object.hasOwn(els, id)) {
          old?.remove();
          nodes.delete(id);
          sizes.delete(id);
          if (selected.delete(id)) selDirty = true;
          continue;
        }
        if (els[id]?.type === 'arrow') {
          arrows.add(id);
          continue;
        }
        const n = drawEl(id, els[id]);
        if (old) old.replaceWith(n);
        else elLayer.append(n);
        nodes.set(id, n);
      }
      if (C.editing && nodes.has(C.editing.id)) nodes.get(C.editing.id).classList.add('wb-editing');
      // One forced layout for all changed text and tables.
      for (const id of ids) {
        const t = els[id]?.type;
        if (t === 'text' || t === 'table') sizes.set(id, { w: nodes.get(id).offsetWidth, h: nodes.get(id).offsetHeight });
      }
      const changed = new Set(ids);
      for (const [id, el] of Object.entries(els)) {
        if (el?.type === 'arrow' && (changed.has(el.from) || changed.has(el.to))) arrows.add(id);
      }
      for (const id of arrows) {
        const n = drawEl(id, els[id], safePoints(els[id])), old = nodes.get(id);
        if (old) old.replaceWith(n);
        else elLayer.append(n);
        nodes.set(id, n);
        if (C.editing?.id === id) n.classList.add('wb-editing');
      }
      reorder();
      if (selDirty) selChanged();
      else C.renderSelections();
      if ([...changed].some((id) => selected.has(id))) C.refreshPanels();
      emit('render', [...changed]);
    }

    function renderAll() {
      elLayer.replaceChildren();
      nodes.clear();
      sizes.clear();
      renderIds(Object.keys(C.state.elements || {}));
    }

    function showTitle() {
      const t = str(C.state.meta?.board?.title);
      titleEl.textContent = t;
      titleEl.hidden = !t;
    }

    // A stream batch lands on the server copy; own pending edits are re-applied on top.
    function applyRemote(ops, at) {
      const ids = new Set(C.outbox.remote(at, ops));
      C.state = C.outbox.view();
      for (const o of ops) if (o.coll === 'elements') ids.add(o.id);
      renderIds(ids);
      showTitle();
      editGone();
      if (C.outbox.pending) scheduleFlush();
    }
    function editGone() {
      if (!C.editing || Object.hasOwn(C.state.elements || {}, C.editing.id)) return;
      C.finishEdit();
      toast(loc('Phần tử bạn đang sửa vừa bị người khác xoá'));
    }

    // ---- view ----
    function paint() {
      frame = 0;
      world.style.transform = `translate(${view.x}px,${view.y}px) scale(${view.z})`;
      // Grid spacing doubles when zoomed out so dots never turn into a texture.
      let g = 24 * view.z;
      while (g < 12) g *= 2;
      root.style.backgroundSize = `${g}px ${g}px`;
      root.style.backgroundPosition = `${view.x}px ${view.y}px`;
      zoomPct.textContent = Math.round(view.z * 100) + '%';
      // Handles and outlines divide by this to stay the same size on screen.
      root.style.setProperty('--wb-z', view.z);
      C.renderCursors();
      C.placeActions();
      emit('view', { ...view });
    }
    function schedule() {
      frame ||= requestAnimationFrame(paint);
      // will-change only while moving, so text re-rasterizes sharp once still.
      root.classList.add('wb-moving');
      clearTimeout(movingTimer);
      movingTimer = setTimeout(() => root.classList.remove('wb-moving'), 200);
    }
    function zoomAt(cx, cy, factor) {
      const z = clamp(view.z * factor, MINZ, MAXZ), p = toBoard(view, cx, cy);
      view.x = cx - view.left - p.x * z;
      view.y = cy - view.top - p.y * z;
      view.z = z;
      schedule();
    }
    function fitOnce() {
      const r = root.getBoundingClientRect();
      if (fitted || !C.me || r.width < 160 || r.height < 160) return;
      fitted = true;
      fit();
    }
    function fit() {
      const r = root.getBoundingClientRect(), els = C.state.elements || {};
      let x0 = Infinity, y0 = Infinity, x1 = -Infinity, y1 = -Infinity;
      for (const [id, el] of Object.entries(els)) {
        const b = boxOf(el, id, measure) && outerOf(el, boxOf(el, id, measure));
        if (!b) continue;
        const top = el.type === 'container' ? b.y - TITLE : b.y;
        x0 = Math.min(x0, b.x); y0 = Math.min(y0, top); x1 = Math.max(x1, b.x + b.w); y1 = Math.max(y1, b.y + b.h);
      }
      if (x0 === Infinity) [x0, y0, x1, y1] = [0, 0, 0, 0];
      const pad = 56, z = clamp(Math.min((r.width - 2 * pad) / Math.max(x1 - x0, 1), (r.height - 2 * pad) / Math.max(y1 - y0, 1)), MINZ, 1);
      view.z = z;
      view.x = (r.width - (x1 - x0) * z) / 2 - x0 * z;
      view.y = (r.height - (y1 - y0) * z) / 2 - y0 * z;
      schedule();
    }

    btn(loc('Thu nhỏ'), '−', () => { const r = root.getBoundingClientRect(); zoomAt(r.left + r.width / 2, r.top + r.height / 2, 1 / 1.25); });
    const zoomPct = btn(loc('Về 100%'), '100%', () => { const r = root.getBoundingClientRect(); zoomAt(r.left + r.width / 2, r.top + r.height / 2, 1 / view.z); });
    zoomPct.classList.add('wb-pct');
    btn(loc('Phóng to'), '+', () => { const r = root.getBoundingClientRect(); zoomAt(r.left + r.width / 2, r.top + r.height / 2, 1.25); });
    btn(loc('Vừa khung'), '⤢', fit);

    // ---- local edits: apply at once, queue for the server, undo own ops ----
    const RESIZABLE = new Set(['shape', 'container', 'image', 'table']);
    const resizable = (el) => RESIZABLE.has(el?.type) || Boolean(TYPES[el?.type]?.resizable);
    const EDITABLE = { shape: 'text', text: 'text', container: 'text', arrow: 'label' };
    const boxed = (el) => isObj(el) && el.type !== 'arrow' && el.type !== 'stroke' && !TYPES[el.type]?.line;
    const elsNow = () => C.state.elements || {};
    const pOp = (id, fields) => ({ op: 'patch', coll: 'elements', id, fields });

    const toastEl = h('div', 'wb-ui wb-toast', root);
    toastEl.setAttribute('role', 'status');
    toastEl.hidden = true;
    let toastTimer = 0;
    function toast(msg) {
      toastEl.textContent = msg;
      toastEl.hidden = false;
      clearTimeout(toastTimer);
      toastTimer = setTimeout(() => { toastEl.hidden = true; }, 4000);
    }

    function withValidSides(ops) {
      const els = C.state.elements || {};
      return ops.map((o) => {
        const el = o.coll === 'elements' && o.op === 'patch' && isObj(o.fields) ? els[o.id] : null;
        if (!isObj(el) || el.type !== 'arrow') return o;
        const bad = ['fromSide', 'toSide'].filter((k) => Object.hasOwn(el, k) && !Object.hasOwn(o.fields, k) && !NORMAL[el[k]]);
        return bad.length ? { ...o, fields: { ...o.fields, ...Object.fromEntries(bad.map((k) => [k, null])) } } : o;
      });
    }

    const isRemark = (o) => o.coll === 'comments' && !(o.op === 'patch' && isObj(o.fields) && Object.hasOwn(o.fields, 'text'));
    function edit(input) {
      if (!input.length || !(C.me?.canEdit || (C.me?.canComment && input.every(isRemark)))) return;
      const ops = withValidSides(input);
      C.state = applyOps(C.state, ops).state;
      C.outbox.push(ops);
      renderIds(new Set(ops.filter((o) => o.coll === 'elements').map((o) => o.id)));
      if (ops.some((o) => o.coll === 'meta')) showTitle();
      scheduleFlush();
    }

    // Undo covers element ops only: meta.order keeps dead ids, so a restored element regains its place.
    function commit(before, ops) {
      const redo = ops.filter((o) => o.coll === 'elements');
      if (!redo.length || !C.me?.canEdit) return;
      undoStack.push({ undo: invert(redo, before), redo });
      if (undoStack.length > 100) undoStack.shift();
      redoStack.length = 0;
    }
    function undo(again) {
      const e = (again ? redoStack : undoStack).pop();
      if (!e) return;
      C.finishEdit();
      edit(again ? e.redo : e.undo);
      (again ? undoStack : redoStack).push(e);
    }

    function newId() {
      let id;
      do id = `${C.me.client}:${++idN}`; while (Object.hasOwn(elsNow(), id));
      return id;
    }

    // New elements go on top, sections to the back; dead ids stay listed.
    function orderOp(front, back = []) {
      const meta = C.state.meta?.board, order = orderWith(C.state, front, back);
      // A whole-record set could overwrite a meta someone else just created; only use it right after a hello said none exists.
      if (isObj(meta) || !C.metaMissing) return { op: 'patch', coll: 'meta', id: 'board', fields: { order } };
      C.metaMissing = false;
      return { op: 'set', coll: 'meta', id: 'board', data: { v: 1, order } };
    }

    function create(el, back) {
      const id = newId(), ops = [{ op: 'set', coll: 'elements', id, data: el }, back ? orderOp([], [id]) : orderOp([id])];
      edit(ops);
      return { id, ops };
    }

    function removeSelected() {
      const els = elsNow(), del = new Set([...selected].filter((id) => Object.hasOwn(els, id) && !els[id]?.locked));
      if (!del.size) return;
      for (const [id, el] of Object.entries(els)) if (el?.type === 'arrow' && !el.locked && (del.has(el.from) || del.has(el.to))) del.add(id);
      const before = C.state, ops = [...del].map((id) => ({ op: 'delete', coll: 'elements', id }));
      edit(ops);
      commit(before, ops);
    }

    // Copies go on top (sections to the back), offset so they don't hide the originals.
    function duplicate() {
      const copies = dupEls(elsNow(), zOrder(C.state).filter((id) => selected.has(id)), newId, 24);
      if (!copies.length) return;
      const before = C.state, ops = copies.map(([id, data]) => ({ op: 'set', coll: 'elements', id, data }));
      const sec = (want) => copies.filter(([, c]) => (c.type === 'container') === want).map(([id]) => id);
      edit([...ops, orderOp(sec(false), sec(true))]);
      commit(before, ops);
      select(copies.map(([id]) => id));
    }
    // Order is meta only, so this leaves no undo step.
    function toFront() {
      const ids = zOrder(C.state).filter((id) => selected.has(id));
      if (ids.length) edit([orderOp(ids)]);
    }

    // 'wait' while the reconnect a 403 triggered is pending, so its own hello doesn't re-arm a retry loop.
    C.flushTimer = 0;
    C.failures = 0;
    C.retried403 = false;
    let lastFlush = 0;
    addEventListener('beforeunload', (e) => {
      if (!C.outbox.pending) return;
      e.preventDefault();
      e.returnValue = '';
    });
    function scheduleFlush(delay) {
      if (C.flushTimer || C.outbox.busy) return;
      C.flushTimer = setTimeout(flush, delay ?? Math.max(0, FLUSH_MS - (Date.now() - lastFlush)));
    }
    // One batch in flight, at most every 100 ms (the server allows 20 per second).
    let checkpointing = null;
    function checkpoint() {
      if (!C.canSend() || checkpointing) return checkpointing;
      checkpointing = C.post('checkpoint', {}, AbortSignal.timeout(5000)).catch(() => {}).finally(() => {
        checkpointing = null;
        scheduleFlush();
      });
      return checkpointing;
    }
    async function flush() {
      C.flushTimer = 0;
      if (!C.canPost()) return; // the next hello resumes
      if (checkpointing) return;
      const ops = C.outbox.take();
      if (!ops) return;
      lastFlush = Date.now();
      let r = null, body = {}, held = null;
      try {
        // A hung request would block the outbox; a timeout turns it into a retry.
        r = await C.post('ops', { ops: ops.map(wireOp), client_batch_id: `${C.me.client}:${++batchN}` }, AbortSignal.timeout(15000));
        body = await r.json().catch(() => ({}));
      } catch (_) {
        r = null;
      }
      if (r?.ok) {
        C.failures = 0;
        const skipped = Array.isArray(body.skipped) ? body.skipped : [], gone = netSkipped(ops, skipped);
        settle(C.outbox.ack(num(body.seq, 0), skipped));
        if (gone.length) toast(loc('Một số thay đổi không được lưu vì phần tử đã bị xoá'));
      } else if (!r || r.status === 429 || r.status >= 500) {
        // Rate limit, outage or server error: keep the edits and resend later.
        C.outbox.retry();
        C.failures++;
        if (C.failures >= 3 && r?.status !== 429) toast(loc('Chưa lưu được — đang thử lại'));
        return scheduleFlush(Math.min(10000, FLUSH_MS * 2 ** C.failures));
      } else if (r.status === 403 && !C.retried403 && C.es) {
        // Maybe a stale live token or a role change: reconnect for a fresh hello, then retry once.
        C.retried403 = 'wait';
        C.outbox.retry();
        C.es.close();
        C.es = null;
        C.connect();
        return;
      } else if (r.status === 403) {
        // Stream already closed by the revoke, or a second 403: edit rights are gone.
        return C.revoke();
      } else if (r.status === 409 && body.locked === true) {
        C.revoke(true);
        C.es?.close();
        C.es = null;
        C.connect();
        return;
      } else if (r.status === 409 && body.conflict === true && Array.isArray(body.refused) && (held = C.outbox.conflict(body.refused[0]))) {
        settle(held);
      } else {
        const sets = opIds(ops.filter((o) => o.op === 'set'));
        // Too large: drop the new records and resend the plain edits once.
        const ids = r.status === 409 && Array.isArray(body.refused) && body.refused.length ? body.refused
          : r.status === 413 && sets.length && sets.length < opIds(ops).length ? sets : null;
        settle(C.outbox.refuse(ids));
        // A dropped `set meta/board` must be sent again by the next create.
        if (!isObj(C.state.meta?.board)) C.metaMissing = true;
        toast(loc('Không lưu được thay đổi') + (typeof body.error === 'string' && body.error ? ': ' + body.error : ''));
      }
      if (r.ok) C.retried403 = false;
      scheduleFlush();
    }
    // Pending shrank: show server state again for those ids.
    function settle(ids) {
      if (!ids.length) return;
      C.state = C.outbox.view();
      renderIds(new Set(ids));
      showTitle();
      if (C.editing && !Object.hasOwn(elsNow(), C.editing.id)) C.finishEdit();
    }

    // ---- selection ----
    function selChanged() {
      if (!selected.size) C.colorsOpen = false;
      C.renderSelections();
      C.updatePalette();
      C.queuePresence(C.lastCursor);
      C.refreshPanels();
      emit('select', [...selected]);
    }
    function select(ids, add) {
      if (!add) selected.clear();
      for (const id of ids) selected.add(id);
      selChanged();
    }
    // Elements sharing a group with any of ids select and move together.
    function withGroups(ids) {
      const els = elsNow(), gs = new Set(ids.flatMap((id) => (Array.isArray(els[id]?.groups) ? els[id].groups : [])));
      if (!gs.size) return ids;
      return [...new Set(ids.concat(Object.keys(els).filter((id) => Array.isArray(els[id]?.groups) && els[id].groups.some((g) => gs.has(g)))))];
    }
    function elExtent(id) {
      const b = elBox(id);
      return b && outerOf(elsNow()[id], b);
    }

    function elBox(id) {
      const el = elsNow()[id];
      if (!isObj(el)) return null;
      if (el.type !== 'arrow') return boxOf(el, id, measure);
      const pts = arrowPoints(C.state, el, measure);
      if (!pts) return null;
      const xs = pts.map((q) => q[0]), ys = pts.map((q) => q[1]), x = Math.min(...xs), y = Math.min(...ys);
      return { x, y, w: Math.max(...xs) - x, h: Math.max(...ys) - y };
    }
    Object.assign(C, { root, world, selLayer, tmpLayer, marq, cursorLayer, head, statusEl, roEl, people, zoomBar, view, nodes, sizes,
      peers, selected, undoStack, redoStack, base, loadedAt, measure, listeners, pluginTools, knobGestures, keyHooks, moveHooks,
      handleHooks, panels, pointHooks, emit, renderIds, renderAll, showTitle, applyRemote, editGone, paint, schedule, zoomAt, fitOnce, fit,
      isRemark, resizable, EDITABLE, boxed, elsNow, pOp, toast, edit, commit, undo, newId, orderOp, create, removeSelected, duplicate, toFront,
      scheduleFlush, checkpoint, settle, selChanged, select, withGroups, elExtent, elBox });
  });
})();
