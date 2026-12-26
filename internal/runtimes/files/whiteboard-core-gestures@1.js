(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const K = window.__wbCore;
  const { moveSet, shifted, invert, boxOf, TYPES, wayPoints, clamp, dict, isObj, num, drawEl, MAX_PEN, hitTest, zOrder, hits, inBox,
    arrowPoints, toBoard } = K;
  K.board.push((C) => {
    const { edit, marq, view, schedule, withGroups, selected, selChanged, select, elsNow, measure, elBox, moveHooks, pOp, emit, commit,
      startEdit, base, create, setTool, tmpLayer, boxed, pointHooks, pluginTools, knobGestures, root, updatePalette, placeActions,
      finishEdit, zoomAt, keyHooks, undo, removeSelected, fitOnce } = C;
    let spaceDown = false;

    // ---- pointer gestures: one pointer edits or pans, two pan + pinch ----
    const pointers = new Map();
    let pinch = null, dragOps = null, dragFrame = 0;
    const mid = () => {
      const [a, b] = [...pointers.values()];
      return { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2, d: Math.hypot(a.x - b.x, a.y - b.y) || 1 };
    };
    // Drags apply once per frame, from positions taken at the start, so remote re-renders cannot make them drift.
    function dragEdit(ops) {
      dragOps = ops;
      dragFrame ||= requestAnimationFrame(flushDrag);
    }
    function dropDrag() {
      cancelAnimationFrame(dragFrame);
      dragFrame = 0;
      dragOps = null;
    }
    function flushDrag() {
      cancelAnimationFrame(dragFrame);
      dragFrame = 0;
      const ops = dragOps;
      dragOps = null;
      if (ops) edit(ops);
    }
    const rectOf = (a, b) => ({ x: Math.min(a.x, b.x), y: Math.min(a.y, b.y), w: Math.abs(a.x - b.x), h: Math.abs(a.y - b.y) });
    function showMarq(r) {
      marq.hidden = !r;
      if (r) Object.assign(marq.style, { left: r.x + 'px', top: r.y + 'px', width: r.w + 'px', height: r.h + 'px' });
    }

    function panG() {
      const vx = view.x, vy = view.y;
      return {
        pan: true,
        move(p, e, g) {
          view.x = vx + e.clientX - g.sx;
          view.y = vy + e.clientY - g.sy;
          schedule();
        },
      };
    }

    function moveG(id, shift, p0) {
      const ids = withGroups([id]), wasSel = selected.has(id);
      if (shift && wasSel) {
        for (const x of ids) selected.delete(x);
        selChanged();
        return {};
      }
      if (!wasSel) select(ids, shift);
      const els = elsNow(), before = C.state, start = moveSet(els, selected, measure);
      const boxes = new Map([...start.keys()].map((eid) => [eid, elBox(eid)]));
      let last = [];
      return {
        move(p, e) {
          let dx = Math.round(p.x - p0.x), dy = Math.round(p.y - p0.y);
          for (const f of moveHooks) ({ dx, dy } = f({ dx, dy, ids: [...start.keys()], boxes, p, e }) || { dx, dy });
          last = [];
          for (const [eid, ends] of start) {
            const f = shifted(els[eid], dx, dy, ends);
            if (f) last.push(pOp(eid, f));
          }
          dragEdit(last);
        },
        end(moved, p, e) {
          flushDrag();
          emit('moveend', { moved });
          if (moved) commit(before, last);
          else if (!shift && selected.size > ids.length) select(ids);
          // A tap on what was already selected edits its text (touch has no double-click).
          else if (wasSel && e?.pointerType !== 'mouse') startEdit(id);
        },
        cancel() {
          dropDrag();
          emit('moveend', { moved: false });
          if (last.length) edit(invert(last, before));
        },
      };
    }

    function resizeG(id, hd, p0) {
      const el = elsNow()[id], b = boxOf(el, id, measure), before = C.state, MIN = 20;
      const keepPx = Boolean(TYPES[el?.type]?.keepAnchors), linked = Object.entries(elsNow()).filter(([, a]) => a?.type === 'arrow' && (a.from === id || a.to === id));
      const scaled = (nb) => linked.map(([aid, a]) => {
        const f = {}, loop = a.from === id && a.to === id && Array.isArray(a.points);
        if (loop) f.points = wayPoints(a.points).map(([x, y]) => (keepPx ? [Math.round(x + nb.x + nb.w / 2 - b.x - b.w / 2), y]
          : [Math.round(nb.x + ((x - b.x) * nb.w) / Math.max(b.w, 1)), Math.round(nb.y + ((y - b.y) * nb.h) / Math.max(b.h, 1))]));
        for (const [end, at] of keepPx ? [['from', 'fromAt'], ['to', 'toAt']] : []) {
          const v = a[at];
          if (a[end] === id && Array.isArray(v) && Number.isFinite(v[1])) f[at] = [v[0], clamp(Math.round(((b.y + v[1] * b.h - nb.y) / Math.max(nb.h, 1)) * 1e4) / 1e4, 0, 1)];
        }
        return Object.keys(f).length ? pOp(aid, f) : null;
      }).filter(Boolean);
      let last = [];
      return {
        move(p) {
          const dx = p.x - p0.x, dy = p.y - p0.y;
          let { x, y, w, h: hh } = b;
          if (hd[1] === 'e') w = Math.max(MIN, b.w + dx);
          else {
            w = Math.max(MIN, b.w - dx);
            x = b.x + b.w - w;
          }
          if (hd[0] === 's') hh = Math.max(MIN, b.h + dy);
          else {
            hh = Math.max(MIN, b.h - dy);
            y = b.y + b.h - hh;
          }
          [x, y, w, hh] = [x, y, w, hh].map(Math.round);
          let f = { x, y, w, h: hh };
          if (el.type === 'table') {
            // Tables size from their columns, so scale those.
            const k = w / Math.max(b.w, 1), cols = dict();
            for (const [cid, c] of Object.entries(isObj(el.cols) ? el.cols : {})) cols[cid] = isObj(c) ? { ...c, w: Math.max(30, Math.round(num(c.w, 120) * k)) } : c;
            f = { x, y, cols };
          }
          last = [pOp(id, f), ...scaled({ x, y, w, h: hh })];
          dragEdit(last);
        },
        end(moved) {
          flushDrag();
          if (moved) commit(before, last);
        },
        cancel() {
          dropDrag();
          if (last.length) edit(invert(last, before));
        },
      };
    }

    function marqueeG(p0, add) {
      return {
        move(p) { showMarq(rectOf(p0, p)); },
        end(moved, p) {
          showMarq(null);
          if (!moved) return;
          const r = rectOf(p0, p), ids = [];
          for (const id of Object.keys(elsNow())) {
            const b = elBox(id);
            if (b && b.x >= r.x && b.y >= r.y && b.x + b.w <= r.x + r.w && b.y + b.h <= r.y + r.h) ids.push(id);
          }
          select(ids, add);
        },
        cancel() { showMarq(null); },
      };
    }

    const PRESET = {
      block: [{ type: 'shape', kind: 'rounded', color: 'green' }, 160, 80],
      sticky: [{ type: 'shape', kind: 'rounded', color: 'yellow' }, 160, 160],
      section: [{ type: 'container', text: loc('Khung mới') }, 400, 300],
      text: [{ type: 'text', text: '' }, 0, 20],
    };
    // Click places a default size; drag draws the box.
    function createG(kind, p0) {
      const [base, dw, dh] = PRESET[kind];
      return {
        move(p) { if (kind !== 'text') showMarq(rectOf(p0, p)); },
        end(moved, p) {
          showMarq(null);
          const r = rectOf(p0, p), big = moved && kind !== 'text' && r.w >= 20 && r.h >= 20;
          const el = { ...base, x: Math.round(big ? r.x : p0.x - dw / 2), y: Math.round(big ? r.y : p0.y - dh / 2) };
          if (kind !== 'text') Object.assign(el, { w: Math.round(big ? r.w : dw), h: Math.round(big ? r.h : dh) });
          const before = C.state, { id, ops } = create(el, kind === 'section');
          setTool('select');
          select([id]);
          if (kind === 'text' || kind === 'sticky') startEdit(id, before, ops);
          else commit(before, ops);
        },
        cancel() { showMarq(null); },
      };
    }

    function penG(p0) {
      const pts = [p0.x, p0.y];
      const draw = () => tmpLayer.replaceChildren(drawEl('', { type: 'stroke', x: 0, y: 0, points: pts, width: 3 }));
      draw();
      return {
        move(p) {
          const n = pts.length;
          if (n >= MAX_PEN || Math.hypot(p.x - pts[n - 2], p.y - pts[n - 1]) < 2 / view.z) return;
          pts.push(p.x, p.y);
          draw();
        },
        end() {
          tmpLayer.replaceChildren();
          if (pts.length < 4) return;
          const x = Math.floor(Math.min(...pts.filter((_, i) => i % 2 === 0))), y = Math.floor(Math.min(...pts.filter((_, i) => i % 2)));
          const points = pts.map((v, i) => Math.round((v - (i % 2 ? y : x)) * 10) / 10);
          const before = C.state, { ops } = create({ type: 'stroke', x, y, points, width: 3 });
          commit(before, ops);
        },
        cancel() { tmpLayer.replaceChildren(); },
      };
    }

    function arrowTarget(p, from) {
      const id = hitTest(C.state, p.x, p.y, measure, true);
      return id && id !== from && boxed(elsNow()[id]) ? id : [Math.round(p.x), Math.round(p.y)];
    }
    function targetAt(x, y, skip) {
      const els = elsNow(), ids = zOrder(C.state).filter((id) => id !== skip && boxed(els[id]));
      return ids.findLast((id) => hits(C.state, id, els[id], x, y, measure)) || ids.findLast((id) => inBox(boxOf(els[id], id, measure), x, y)) || null;
    }
    function arrowG(fromId, side, p0) {
      const from = fromId || [Math.round(p0.x), Math.round(p0.y)];
      const make = (p) => {
        const a = { type: 'arrow', from, to: arrowTarget(p, fromId) };
        if (side) a.fromSide = side;
        return a;
      };
      return {
        move(p) {
          const a = make(p);
          tmpLayer.replaceChildren(drawEl('', a, arrowPoints(C.state, a, measure)));
        },
        end(moved, p) {
          tmpLayer.replaceChildren();
          if (!moved) return;
          const before = C.state, { id, ops } = create(make(p));
          commit(before, ops);
          setTool('select');
          select([id]);
        },
        cancel() { tmpLayer.replaceChildren(); },
      };
    }

    function gesturePt(e) {
      let p = toBoard(view, e.clientX, e.clientY);
      if (C.tool !== 'select') for (const f of pointHooks) p = f(p, C.tool, e) || p;
      return p;
    }
    function startGesture(e, p) {
      if (!(C.me?.canEdit || (C.me?.canComment && C.tool === 'comment')) || spaceDown || e.button === 1) return panG();
      if (pluginTools.has(C.tool)) return pluginTools.get(C.tool).gesture(p, e) || {};
      if (C.tool === 'pen') return penG(p);
      if (C.tool !== 'select' && C.tool !== 'arrow') return createG(C.tool, p);
      const k = e.target.closest('.wb-handle, .wb-dot');
      if (knobGestures.has(k)) return knobGestures.get(k)(p, e) || {};
      if (k?.dataset.handle) return resizeG(k.dataset.id, k.dataset.handle, p);
      if (k) return arrowG(k.dataset.id, k.dataset.side, p);
      const id = hitTest(C.state, p.x, p.y, measure);
      if (C.tool === 'arrow') return arrowG(id && boxed(elsNow()[id]) ? id : null, null, p);
      if (id) return moveG(id, e.shiftKey, p);
      if (e.shiftKey) return marqueeG(p, true);
      const sec = hitTest(C.state, p.x, p.y, measure, true), g = panG();
      // A click without drag selects the section around it, or clears the selection on bare board.
      g.end = (moved) => { if (!moved) select(sec ? withGroups([sec]) : []); };
      g.cancel = () => {};
      // Touch has no shift: a still long-press on empty space starts a marquee.
      if (e.pointerType !== 'mouse') {
        setTimeout(() => {
          if (C.gesture !== g || g.moved) return;
          C.gesture = Object.assign(marqueeG(p, false), { sx: g.sx, sy: g.sy, moved: false });
          root.classList.remove('wb-panning');
          showMarq(rectOf(p, p));
        }, 500);
      }
      return g;
    }

    function stopGesture() {
      const g = C.gesture;
      C.gesture = null;
      if (g?.cancel) g.cancel();
      else g?.end?.(true);
    }

    function resetPointers() {
      stopGesture();
      pinch = null;
      pointers.clear();
      root.classList.remove('wb-panning');
    }
    let downKnob = null;
    root.addEventListener('pointerdown', (e) => {
      downKnob = e.target.closest('.wb-handle');
      // A new primary pointer means earlier ones ended without an up event (ghosts).
      if (e.isPrimary && pointers.size) resetPointers();
      const t = e.pointerType !== 'mouse';
      if (t !== C.touchUI) {
        // Hybrid devices: palette and bar follow the input in use.
        C.touchUI = t;
        updatePalette();
        placeActions();
      }
      if (e.target.closest('.wb-ui, a, .wb-editor') || pointers.size >= 2 || (e.pointerType === 'mouse' && e.button > 1)) return;
      // Touch and pen: no compatibility mousedown, which would blur an editor opened on pointerup.
      if (e.button === 1 || C.touchUI) e.preventDefault();
      finishEdit();
      C.hoverId = null;
      root.setPointerCapture(e.pointerId);
      pointers.set(e.pointerId, { x: e.clientX, y: e.clientY });
      if (pointers.size === 2) {
        stopGesture();
        pinch = mid();
      } else {
        C.gesture = Object.assign(startGesture(e, gesturePt(e)), { sx: e.clientX, sy: e.clientY, moved: false });
      }
      if (pinch || C.gesture?.pan) root.classList.add('wb-panning');
      placeActions();
    });
    root.addEventListener('pointermove', (e) => {
      C.sendCursor(e);
      const pt = pointers.get(e.pointerId);
      if (!pt) return hover(e);
      pt.x = e.clientX;
      pt.y = e.clientY;
      if (pointers.size === 1) {
        const g = C.gesture;
        // Fingers wobble: a bigger slop keeps taps as taps.
        if (!g?.move || (!g.moved && Math.hypot(e.clientX - g.sx, e.clientY - g.sy) < (e.pointerType === 'mouse' ? 3 : 8))) return;
        g.moved = true;
        return g.move(gesturePt(e), e, g);
      }
      const m = mid();
      view.x += m.x - pinch.x;
      view.y += m.y - pinch.y;
      zoomAt(m.x, m.y, m.d / pinch.d);
      pinch = m;
    });
    const up = (e) => {
      if (!pointers.delete(e.pointerId)) return;
      if (pinch) {
        pinch = null;
        // The finger still down keeps panning.
        const [rest] = pointers.values();
        if (rest) C.gesture = Object.assign(panG(), { sx: rest.x, sy: rest.y, moved: true });
      } else if (C.gesture) {
        const g = C.gesture, p = gesturePt(e);
        C.gesture = null;
        if (e.type === 'pointercancel' && g.cancel) g.cancel();
        else {
          // The browser may coalesce the last move away; the release point is final.
          if (g.moved && e.type === 'pointerup') g.move?.(p, e, g);
          g.end?.(g.moved, p, e);
        }
      }
      if (!pointers.size) {
        C.gesture = null;
        root.classList.remove('wb-panning');
        // A lifted finger leaves no cursor behind for others.
        if (e.pointerType !== 'mouse') C.queuePresence(null);
        placeActions();
      }
    };
    root.addEventListener('pointerup', up);
    root.addEventListener('pointercancel', up);
    root.addEventListener('lostpointercapture', up);
    root.addEventListener('pointerleave', (e) => { if (e.pointerType === 'mouse') C.queuePresence(null); });
    // Long-press on touch would open the context menu (and cancel the pointer) instead of a marquee.
    root.addEventListener('contextmenu', (e) => { if (C.touchUI && !e.target.closest('.wb-editor')) e.preventDefault(); });

    // Connector dots follow the hovered block, and stay while the pointer travels out to them.
    function hover(e) {
      if (e.pointerType !== 'mouse' || !C.me?.canEdit || C.tool !== 'select') return;
      const p = toBoard(view, e.clientX, e.clientY);
      let id = e.target.closest('.wb-dot, .wb-handle') ? C.hoverId : hitTest(C.state, p.x, p.y, measure);
      const b = !id && C.hoverId ? elBox(C.hoverId) : null, pad = 28 / view.z;
      if (b && inBox({ x: b.x - pad, y: b.y - pad, w: b.w + 2 * pad, h: b.h + 2 * pad }, p.x, p.y)) id = C.hoverId;
      if (id && !boxed(elsNow()[id])) id = null;
      if (id !== C.hoverId) {
        C.hoverId = id;
        C.renderSelections();
      }
    }

    root.addEventListener('dblclick', (e) => {
      if (!C.me?.canEdit || C.tool !== 'select' || C.editing || e.target.closest('.wb-ui, .wb-editor') || knobGestures.has(e.target.closest('.wb-handle')) || knobGestures.has(downKnob)) return;
      const p = toBoard(view, e.clientX, e.clientY), id = hitTest(C.state, p.x, p.y, measure, true);
      if (id) startEdit(id);
    });

    const typing = (t) => t instanceof Element && t.closest('textarea, input, select, [contenteditable]');
    document.addEventListener('keydown', (e) => {
      if (typing(e.target)) return;
      if (e.key === ' ') {
        if (e.target.closest?.('button, a, summary')?.matches(':focus-visible')) return;
        e.preventDefault();
        spaceDown = true;
        root.classList.add('wb-space');
        return;
      }
      if (keyHooks.some((f) => f(e))) return e.preventDefault();
      if (!C.me?.canEdit) return;
      const mod = e.metaKey || e.ctrlKey, k = e.key.toLowerCase();
      const keyed = !mod && !e.altKey && [...pluginTools.values()].find((t) => t.key === k);
      if (keyed) return setTool(keyed.id);
      if (mod && (k === 'z' || k === 'y')) {
        e.preventDefault();
        undo(k === 'y' || e.shiftKey);
      } else if (e.key === 'Delete' || e.key === 'Backspace') {
        e.preventDefault();
        removeSelected();
      } else if (e.key === 'Escape') {
        if (C.tool !== 'select') setTool('select');
        else select([]);
      }
    });
    const spaceUp = () => {
      spaceDown = false;
      root.classList.remove('wb-space');
    };
    document.addEventListener('keyup', (e) => { if (e.key === ' ') spaceUp(); });
    addEventListener('blur', spaceUp);
    root.addEventListener('wheel', (e) => {
      if (!(e.ctrlKey || e.metaKey) && e.target?.closest?.('.wb-ui, .wb-editor')) return;
      e.preventDefault();
      const dy = e.deltaMode === 1 ? e.deltaY * 33 : e.deltaY;
      // Trackpad pinch arrives as ctrl+wheel; plain wheel and trackpad scroll pan.
      if (e.ctrlKey || e.metaKey) return zoomAt(e.clientX, e.clientY, Math.exp(-dy * (e.ctrlKey ? 0.01 : 0.002)));
      view.x -= e.deltaX;
      view.y -= e.deltaY;
      schedule();
    }, { passive: false });
    addEventListener('resize', () => {
      const r = root.getBoundingClientRect();
      view.left = r.left;
      view.top = r.top;
      fitOnce();
      schedule();
    });
    const placeAt = (p) => {
      const e = { target: root, button: 0, shiftKey: false, pointerType: 'mouse', preventDefault() {} };
      startGesture(e, p).end?.(false, p, e);
    };
    Object.assign(C, { placeAt, pointers, dragEdit, dropDrag, flushDrag, showMarq, targetAt, stopGesture });
  });
})();
