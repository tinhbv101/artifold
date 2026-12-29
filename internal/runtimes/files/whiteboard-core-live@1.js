(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const K = window.__wbCore;
  const { PRESENCE_MS, toBoard, HEARTBEAT_MS, HEX, str, h, s, num, report, NORMAL, anchor, isObj, PEER_TTL, applyOps, recordsToOps,
    PUBLIC_TTL, MAX_RETRY, hitTest, arrowPoints, pathMid, rowBoxOf, TYPES, inBox, drawEl, clamp, MINZ, MAXZ, SHAPES, DECOR, HIT_FRAMES,
    moveSet, shifted, colorOf, fontPx, strokePoints, nearLine, dims, FILLS, STROKES, invert, Outbox, netSkipped, viewportContent, dupEls,
    orderWith, placeBar, layoutText, routeArrow, parseInline, zOrder, boxOf, routeConnector, SELF, plugins } = K;
  const MODULES = ['shapes', 'lines', 'images', 'props', 'layout', 'nav', 'library', 'stencils', 'connectors', 'records', 'sequence', 'diagram-parse', 'mermaid', 'export', 'comments', 'follow', 'retro', 'links', 'present', 'keys'], MODULE_WAIT_MS = 2000;
  let pluginApi = null;
  K.board.push((C) => {
    const { selected, pointers, view, peers, cursorLayer, selLayer, knobGestures, elBox, placeActions, handleHooks, resizable, boxed,
      people, emit, statusEl, renderAll, showTitle, editGone, applyRemote, roEl, tools, lostRights, paintTool, updatePalette,
      refreshPanels, zoomBar, panelsEl, scheduleFlush, fitOnce, base, loadedAt, revoke, paint, listeners, elsNow, root, world, tmpLayer,
      elExtent, measure, targetAt, showMarq, schedule, zoomAt, fit, edit, commit, create, newId, orderOp, checkpoint, pOp, dragEdit,
      flushDrag, dropDrag, select, setTool, toast, startEdit, finishEdit, removeSelected, duplicate, undo, toolBtns, tbtn, toolSep,
      pluginTools, moreItems, openSheet, closeSheet, sheetGrip, panels, keyHooks, moveHooks, pointHooks, undoStack, nodes, sizes,
      redoStack, renderIds } = C;
    let seq = 0, liveTok = null, live = false, retry = 0;

    // ---- presence ----
    C.lastCursor = null;
    let lastSent = 0, presTimer = 0, presExtra = null;
    // Only after this stream's hello, so the server knows me.client.
    const canSend = () => Boolean(C.me?.canEdit && liveTok && live);
    const canPost = () => canSend() || Boolean(C.me?.canComment && liveTok && live);
    const lasering = () => Boolean(C.me && !C.me.canEdit && liveTok && live && (Array.isArray(presExtra?.laser) || isObj(presExtra?.view)));
    function post(path, body, signal) {
      // A string body goes as text/plain, so the opaque-origin fetch needs no CORS preflight.
      return fetch(`/t/${liveTok}/_live/${path}`, { method: 'POST', body: JSON.stringify(body), signal });
    }
    function flushPresence() {
      presTimer = 0;
      if (lasering()) {
        lastSent = Date.now();
        return post('presence', { client: C.me.client, laser: presExtra.laser, view: presExtra.view }).catch(() => {});
      }
      if (!canSend()) return;
      lastSent = Date.now();
      // Presence is best-effort; a lost update is replaced by the next one or the heartbeat.
      // Bounded so a huge selection stays under the server's 64 KB presence body cap.
      post('presence', { ...presExtra, client: C.me.client, cursor: C.lastCursor, selection: [...selected].slice(0, 500) }).catch(() => {});
    }
    function queuePresence(cursor) {
      C.lastCursor = cursor;
      if (!(canSend() || lasering()) || presTimer) return;
      presTimer = setTimeout(flushPresence, Math.max(0, PRESENCE_MS - (Date.now() - lastSent)));
    }
    function sendCursor(e) {
      if (e.pointerType !== 'mouse' && !pointers.size) return;
      const p = toBoard(view, e.clientX, e.clientY);
      queuePresence({ x: Math.round(p.x), y: Math.round(p.y) });
    }
    setInterval(() => { if ((canSend() || lasering()) && Date.now() - lastSent > HEARTBEAT_MS - 500) flushPresence(); }, HEARTBEAT_MS);

    const peerColor = (p) => (HEX.test(p.by?.color) ? p.by.color : '#7a6f63');
    const peerName = (p) => str(p.by?.name) || loc('Thành viên');

    function renderCursors() {
      for (const [client, p] of peers) {
        let n = p.node;
        if (!n) {
          n = p.node = h('div', 'wb-cursor', cursorLayer);
          const g = s('svg', { width: 14, height: 18, viewBox: '0 0 14 18' }, n);
          s('path', { d: 'M1 1 L1 15 L5 11.5 L8 17 L10.5 16 L7.5 10.5 L12.5 10.5 Z', stroke: '#fff', 'stroke-width': 1.2 }, g);
          h('span', '', n);
          n.dataset.client = client;
        }
        n.style.color = n.lastChild.style.background = peerColor(p);
        n.lastChild.textContent = peerName(p);
        n.hidden = !p.cursor;
        if (p.cursor) n.style.transform = `translate(${num(p.cursor.x, 0) * view.z + view.x}px,${num(p.cursor.y, 0) * view.z + view.y}px)`;
      }
    }

    function outline(b, cls, color) {
      const n = h('div', cls, selLayer);
      Object.assign(n.style, { left: b.x + 'px', top: b.y + 'px', width: b.w + 'px', height: b.h + 'px' });
      if (color) n.style.outlineColor = color;
    }
    function knob(cls, x, y, data) {
      const n = h('div', cls, selLayer);
      n.style.left = x + 'px';
      n.style.top = y + 'px';
      Object.assign(n.dataset, data);
      return n;
    }
    function addKnob(x, y, gesture, cls) {
      const n = knob('wb-handle' + (cls ? ' ' + cls : ''), x, y, {});
      knobGestures.set(n, gesture);
      return n;
    }

    // Peer outlines, own outlines, then resize handles and connector dots.
    function renderSelections() {
      selLayer.replaceChildren();
      const els = C.state.elements || {};
      for (const p of peers.values()) {
        for (const id of p.sel) {
          const b = elBox(id);
          if (b) outline(b, 'wb-peer-sel', peerColor(p));
        }
      }
      for (const id of selected) {
        const b = id === C.editing?.id ? null : elBox(id);
        if (b) outline(b, 'wb-sel');
      }
      placeActions();
      if (!C.me?.canEdit || C.tool !== 'select' || C.editing) return;
      const one = selected.size === 1 ? [...selected][0] : null;
      for (const f of handleHooks) {
        try {
          f([...selected], addKnob);
        } catch (err) {
          report(err);
        }
      }
      if (one && resizable(els[one]) && !els[one].locked) {
        const b = elBox(one);
        for (const hd of ['nw', 'ne', 'sw', 'se']) knob('wb-handle wb-' + hd, b.x + (hd[1] === 'e' ? b.w : 0), b.y + (hd[0] === 's' ? b.h : 0), { handle: hd, id: one });
      }
      const dot = C.hoverId && Object.hasOwn(els, C.hoverId) ? C.hoverId : one;
      if (!dot || !boxed(els[dot])) return;
      const b = elBox(dot);
      for (const [side, [nx, ny]] of Object.entries(NORMAL)) {
        const [ax, ay] = anchor(b, side), n = knob('wb-dot', ax, ay, { side, id: dot });
        n.style.setProperty('--nx', nx);
        n.style.setProperty('--ny', ny);
      }
    }

    function renderPeople() {
      people.replaceChildren();
      const seen = new Set(), list = C.me ? [{ by: { name: C.me.name, color: C.me.color }, self: true }] : [];
      for (const [client, p] of peers) {
        const key = p.by?.id ? 'u' + p.by.id : client;
        if (seen.has(key) || (C.me && p.by?.id && p.by.id === C.me.id)) continue;
        seen.add(key);
        list.push({ ...p, client });
      }
      for (const p of list.slice(0, 6)) {
        const a = h('div', 'wb-avatar', people), name = peerName(p);
        a.style.background = peerColor(p);
        a.textContent = ([...name.trim()][0] || '?').toUpperCase();
        a.title = p.self ? name + loc(' (bạn)') : name;
        if (p.self) continue;
        a.dataset.client = p.client;
        a.setAttribute('role', 'button');
        a.setAttribute('aria-label', loc('Theo dõi ') + name);
        a.tabIndex = 0;
        a.addEventListener('click', () => emit('avatar', p.client));
        a.addEventListener('keydown', (e) => {
          if (e.key !== 'Enter' && e.key !== ' ') return;
          e.preventDefault();
          e.stopPropagation();
          emit('avatar', p.client);
        });
      }
      if (list.length > 6) h('div', 'wb-avatar wb-more', people).textContent = '+' + (list.length - 6);
    }

    function dropPeer(client) {
      peers.get(client)?.node?.remove();
      peers.delete(client);
    }

    function onPresence(p) {
      if (!p?.client || p.client === C.me?.client) return;
      if (p.gone) dropPeer(p.client);
      else {
        const old = peers.get(p.client);
        peers.set(p.client, { by: p.by, cursor: isObj(p.cursor) ? p.cursor : null, sel: Array.isArray(p.selection) ? p.selection : [], t: Date.now(), node: old?.node });
      }
      renderCursors();
      renderSelections();
      renderPeople();
      emit('presence', p);
    }

    // A presence may arrive after its client's gone, so silent peers expire.
    setInterval(() => {
      let n = 0;
      for (const [client, p] of peers) if (Date.now() - p.t > PEER_TTL) dropPeer(client), n++;
      if (n) {
        renderSelections();
        renderPeople();
      }
    }, 5000);

    // ---- connection ----
    function setStatus(text) {
      statusEl.textContent = text;
      statusEl.hidden = !text;
      statusEl.classList.toggle('wb-lost', text !== '' && text !== loc('Đang kết nối…'));
    }

    function onHello(h0) {
      if (Number.isFinite(h0.now)) C.clockOffset = h0.now - Date.now();
      if (h0.final) {
        // Thumbnail render: the server ends the stream after this snapshot; close first so nothing below can leave a reconnect.
        C.es?.close();
        C.es = null;
      }
      const typed = C.me?.canEdit && !h0.me?.canEdit ? window.Unsent?.typing() : '';
      C.me = /^#embed(&|$)/.test(globalThis.location?.hash || '') && isObj(h0.me) ? { ...h0.me, canEdit: false, canComment: false } : h0.me;
      live = true;
      if (typeof parent !== 'undefined' && parent !== self) parent.postMessage({ k: 'lock', on: Boolean(h0.me?.locked) }, '*');
      if (h0.liveToken) liveTok = h0.liveToken;
      retry = 0;
      C.retried403 = C.retried403 === 'wait';
      for (const c of [...peers.keys()]) dropPeer(c);
      if (h0.snapshot) {
        // Own unconfirmed edits survive a reconnect and are re-applied on the fresh snapshot.
        C.outbox.reset(applyOps({}, recordsToOps(h0.snapshot)).state, num(h0.seq, 0));
        C.state = C.outbox.view();
        renderAll();
        showTitle();
        editGone();
      } else applyRemote(recordsToOps(h0.changes || []), num(h0.seq, 0));
      seq = h0.seq;
      roEl.hidden = Boolean(C.me?.canEdit);
      roEl.textContent = C.me?.locked ? loc('Đã chốt') : loc('Chỉ xem');
      tools.hidden = !C.me?.canEdit;
      if (!C.me?.canEdit) lostRights(typed);
      paintTool();
      updatePalette();
      C.metaMissing = !isObj(C.state.meta?.board);
      refreshPanels();
      if (h0.final) {
        live = false;
        // A screenshot shows the board only, not viewer chrome.
        roEl.hidden = people.hidden = zoomBar.hidden = panelsEl.hidden = true;
      } else {
        // Back online: send pending edits now, not after the last failure's backoff.
        clearTimeout(C.flushTimer);
        C.flushTimer = 0;
        C.failures = 0;
        scheduleFlush(0);
        // Announce at once so others list this editor before the first heartbeat.
        queuePresence(C.lastCursor);
      }
      setStatus('');
      renderPeople();
      renderSelections();
      fitOnce();
      emit('hello', { final: Boolean(h0.final), me: C.me, title: str(h0.title) });
    }

    let held = null;
    const listen = (src, name, fn) => src.addEventListener(name, (e) => {
      let d;
      // The server only sends JSON; a garbled event is dropped and the next reconnect resyncs.
      try { d = JSON.parse(e.data); } catch (_) { return; }
      if (!held) return fn(d);
      if (name === 'hello' && d.final && C.es === src) {
        src.close();
        C.es = null;
      }
      held.push(() => fn(d));
    });
    function loadModules() {
      const dir = /^(.*\/)whiteboard@1\.js(?:[?#].*)?$/.exec(SELF)?.[1];
      if (!dir) return;
      held = [];
      const tags = MODULES.flatMap((m) => {
        const js = h('script'), css = h('link');
        js.async = false;
        js.src = dir + `whiteboard-${m}@1.js`;
        css.rel = 'stylesheet';
        css.href = dir + `whiteboard-${m}@1.css`;
        return [css, js];
      });
      let left = tags.length;
      const timer = setTimeout(release, MODULE_WAIT_MS);
      for (const n of tags) {
        n.onload = n.onerror = () => { if (--left === 0) release(); };
        document.head.append(n);
      }
      function release() {
        clearTimeout(timer);
        const q = held;
        held = null;
        q?.forEach((f) => f());
      }
    }

    // EventSource hides the HTTP status; after repeated failures one fetch tells a refusal from a network outage.
    async function refused(url) {
      const ac = new AbortController();
      try {
        const r = await fetch(url, { signal: ac.signal });
        ac.abort();
        return r.status === 401 || r.status === 403 || r.status === 404;
      } catch (_) {
        return false; // offline or server down: keep retrying
      }
    }

    function connect() {
      setStatus(loc('Đang kết nối…'));
      live = false;
      const url = (liveTok ? '/t/' + liveTok : base) + '/_live/stream' + (seq ? '?since=' + seq : '');
      const src = C.es = new EventSource(url);
      listen(src, 'hello', onHello);
      listen(src, 'batch', (b) => {
        if (Number.isFinite(b.now)) C.clockOffset = b.now - Date.now();
        if (!(b.seq > seq) || !Array.isArray(b.ops)) return;
        applyRemote(b.ops, b.seq);
        seq = b.seq;
      });
      listen(src, 'presence', onPresence);
      // EventSource would retry the first URL forever; reconnect by hand with the live token and since.
      src.onerror = async () => {
        src.close();
        if (C.es !== src) return;
        C.es = null;
        live = false;
        if (!liveTok && Date.now() - loadedAt > PUBLIC_TTL) return setStatus(loc('Mất kết nối · tải lại trang để xem tiếp'));
        setStatus(loc('Mất kết nối'));
        if (++retry >= MAX_RETRY && await refused(url)) {
          revoke();
          return setStatus(loc('Mất quyền truy cập hoặc phiên đã hết — tải lại trang'));
        }
        setTimeout(connect, Math.min(30000, 1000 * 2 ** (retry - 1)) * (0.5 + Math.random() / 2));
      };
    }

    Object.assign(C, { canSend, canPost, post, queuePresence, sendCursor, renderCursors, renderSelections, connect });
    pluginApi = makeApi();
    for (const fn of plugins.splice(0)) runPlugin(fn);
    paint();
    loadModules();
    connect();

    function makeApi() {
      const on = (name, fn) => {
        (listeners[name] ||= []).push(fn);
        if (name === 'hello' && C.lastHello) fn(C.lastHello);
        return () => listeners[name].splice(listeners[name].indexOf(fn) >>> 0, 1);
      };
      const rerender = () => { if (Object.keys(elsNow()).length) renderAll(); };
      return {
        get state() { return C.state; },
        get elements() { return elsNow(); },
        get selection() { return [...selected]; },
        get view() { return { ...view }; },
        get me() { return C.me; },
        get tool() { return C.tool; },
        get editing() { return C.editing ? C.editing.id : null; },
        canEdit: () => Boolean(C.me?.canEdit),
        canComment: () => Boolean(C.me?.canEdit || C.me?.canComment),
        serverNow: () => Date.now() + (C.clockOffset || 0),
        root, world, tmpLayer,
        toBoard: (clientX, clientY) => toBoard(view, clientX, clientY),
        box: elBox,
        extent: elExtent,
        hitTest: (x, y, inner) => hitTest(C.state, x, y, measure, inner),
        targetAt,
        placeAt: C.placeAt,
        arrowPoints: (el) => (isObj(el) && el.type === 'arrow' ? arrowPoints(C.state, el, measure) : null),
        pathAt: pathMid,
        rowBox: (id, row) => rowBoxOf(C.state, id, row),
        rowAt(id, x, y) {
          const el = elsNow()[id], rows = isObj(el) ? TYPES[el.type]?.rows?.(el, id) : null;
          return Array.isArray(rows) ? rows.findIndex((b) => inBox(b, x, y)) : -1;
        },
        drawEl: (el, id = '') => drawEl(id, el, el?.type === 'arrow' ? arrowPoints(C.state, el, measure) : undefined),
        tmp: (...ns) => tmpLayer.replaceChildren(...ns),
        marquee: showMarq,
        setView(v) {
          Object.assign(view, { x: num(v.x, view.x), y: num(v.y, view.y), z: clamp(num(v.z, view.z), MINZ, MAXZ) });
          schedule();
        },
        zoomAt, fit,
        edit, commit, create, newId, orderOp, checkpoint,
        patchOp: pOp,
        drag: dragEdit, flushDrag, dropDrag,
        select, setTool, toast, startEdit, finishEdit, removeSelected, duplicate,
        undo: () => undo(false), redo: () => undo(true),
        addTool(t) {
          const label = str(t.label), glyph = str(t.glyph);
          let b = toolBtns.get(t.id);
          if (b) Object.assign(b, { title: label, textContent: glyph }).setAttribute('aria-label', label);
          else {
            b = tbtn(label, glyph, () => setTool(t.id));
            tools.insertBefore(b, toolSep);
            toolBtns.set(t.id, b);
          }
          if (t.mobile) b.dataset.mobile = t.mobile === 'primary' ? 'primary' : 'more';
          pluginTools.set(t.id, { id: t.id, gesture: t.gesture, key: t.key ? String(t.key).toLowerCase() : '' });
          paintTool();
          return b;
        },
        addRenderer(type, r) {
          TYPES[type] = r;
          rerender();
        },
        addShape(kind, k) {
          SHAPES[kind] = k;
          rerender();
        },
        addDecorator(fn) {
          DECOR.push(fn);
          rerender();
        },
        addHitFrame(fn) { HIT_FRAMES.push(fn); },
        addMore(b) {
          b.dataset.mobile = 'more';
          moreItems.push(b);
        },
        openSheet, closeSheet, sheetGrip,
        isPhone: () => C.phone,
        addPanel(node, update) {
          node.hidden = true;
          panelsEl.append(node);
          panels.push({ node, update });
          refreshPanels();
        },
        addHandles(fn) { handleHooks.push(fn); },
        addKey(fn) { keyHooks.push(fn); },
        onMove(fn) { moveHooks.push(fn); },
        onPoint(fn) { pointHooks.push(fn); },
        moveOps(ids, dx, dy) {
          const els = elsNow(), out = [];
          for (const [id, ends] of moveSet(els, ids, measure)) {
            const f = shifted(els[id], dx, dy, ends);
            if (f) out.push(pOp(id, f));
          }
          return out;
        },
        on,
        setPresence(extra) {
          const next = isObj(extra) ? { ...presExtra, ...extra } : {};
          for (const k of Object.keys(next)) if (next[k] === null || next[k] === undefined) delete next[k];
          presExtra = Object.keys(next).length ? next : null;
          queuePresence(C.lastCursor);
        },
        get peers() { return peers; },
        liveFetch: (path, init) => (liveTok ? fetch(`/t/${liveTok}/_live/${path}`, init) : null),
        colorOf, onPaper: K.onPaper, inkOn: K.inkOn, fontPx, strokePoints, nearLine, dims, isObj, num, str, clamp, h, s, FILLS, STROKES,
      };
    }

    window.__wb.undoStack = undoStack;
    window.__wb.board = {
      get state() { return C.state; },
      get seq() { return seq; },
      get me() { return C.me; },
      get outbox() { return C.outbox; },
      get tool() { return C.tool; },
      get editing() { return C.editing ? C.editing.id : null; },
      view, nodes, sizes, peers, selected, undoStack, redoStack, fit, renderIds, renderSelections, queuePresence, post,
      // Editing entry points for Task 8 (touch) and browser tests.
      edit, commit, select, setTool, startEdit, finishEdit, removeSelected, toast,
      undo: () => undo(false), redo: () => undo(true),
    };
  });

  function runPlugin(fn) {
    try {
      fn(pluginApi);
    } catch (err) {
      if (typeof reportError !== 'function') throw err;
      reportError(err);
    }
  }
  window.Whiteboard = { register: (fn) => (pluginApi ? runPlugin(fn) : plugins.push(fn)) };

  window.__wb = { applyOps, invert, Outbox, netSkipped, viewportContent, moveSet, shifted, dupEls, orderWith, placeBar, layoutText, routeArrow, hitTest, toBoard, parseInline, colorOf, zOrder, boxOf, arrowPoints, recordsToOps, routeConnector };

  function init() {
    const C = Object.create(null);
    for (const part of K.board) if (part(C) === false) return;
  }
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', init);
  else init();
})();
