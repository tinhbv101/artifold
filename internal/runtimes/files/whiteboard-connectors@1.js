window.Whiteboard.register((api) => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const { isObj, h } = api;
  const SNAP = 8, TAP_MS = 400, MAX_WAY = 50, LABEL_LIFT = 18;
  const ROUTES = [['orthogonal', loc('Nối gấp khúc'), '┐'], ['straight', loc('Nối thẳng'), '╲'], ['curved', loc('Nối cong'), '∿']];
  const MSGS = [['sync', loc('Gọi đồng bộ')], ['async', loc('Gọi bất đồng bộ')], ['return', loc('Trả về')], ['create', loc('Tạo đối tượng')]];
  const round = (v, d = 1000) => Math.round(v * d) / d;
  const labelOf = (el) => api.str(el.label) || api.str(el.text);
  const labelT = (el) => (Number.isFinite(el.labelAt) ? api.clamp(el.labelAt, 0, 1) : 0.5);
  const waysOf = (el) => (Array.isArray(el.points) ? el.points : []).slice(0, MAX_WAY)
    .filter((q) => Array.isArray(q) && Number.isFinite(q[0]) && Number.isFinite(q[1])).map((q) => [q[0], q[1]]);
  const restore = (el, keys) => Object.fromEntries(keys.map((k) => [k, el[k] ?? null]));

  function outlineAttach(b, x, y, snap) {
    const px = api.clamp(x, b.x, b.x + b.w), py = api.clamp(y, b.y, b.y + b.h);
    const d = { right: b.x + b.w - px, left: px - b.x, bottom: b.y + b.h - py, top: py - b.y };
    const side = Object.keys(d).reduce((a, k) => (d[k] < d[a] ? k : a));
    const upright = side === 'left' || side === 'right';
    if (Math.abs(upright ? py - b.y - b.h / 2 : px - b.x - b.w / 2) <= snap) return { side };
    const fx = side === 'left' ? 0 : side === 'right' ? 1 : round(b.w ? (px - b.x) / b.w : 0.5);
    const fy = side === 'top' ? 0 : side === 'bottom' ? 1 : round(b.h ? (py - b.y) / b.h : 0.5);
    return { at: [fx, fy] };
  }

  function nearestT(pts, x, y) {
    let total = 0, best = Infinity, at = 0;
    for (let i = 1; i < pts.length; i++) {
      const [ax, ay] = pts[i - 1], vx = pts[i][0] - ax, vy = pts[i][1] - ay, len = Math.hypot(vx, vy);
      const u = len ? api.clamp(((x - ax) * vx + (y - ay) * vy) / (len * len), 0, 1) : 0;
      const d = Math.hypot(x - ax - u * vx, y - ay - u * vy);
      if (d < best) [best, at] = [d, total + u * len];
      total += len;
    }
    return total ? at / total : 0.5;
  }

  function attachFields(key, tid, p) {
    const clear = { [key + 'Side']: null, [key + 'At']: null, [key + 'Row']: null };
    const b = tid ? api.box(tid) : null;
    if (!b) return { ...clear, [key]: [Math.round(p.x), Math.round(p.y)] };
    const row = api.rowAt ? api.rowAt(tid, p.x, p.y) : -1;
    if (row >= 0) return { ...clear, [key]: tid, [key + 'Row']: row };
    if (api.elements[tid]?.type === 'lifeline') return { ...clear, [key]: tid, [key + 'At']: [0.5, round(b.h ? api.clamp((p.y - b.y) / b.h, 0, 1) : 0.5, 1e4)] };
    const a = outlineAttach(b, p.x, p.y, SNAP / api.view.z);
    return { ...clear, [key]: tid, ...(a.side ? { [key + 'Side']: a.side } : { [key + 'At']: a.at }) };
  }

  function preview(tid, el, key) {
    const nodes = [], b = tid ? api.box(tid) : null, pts = api.arrowPoints(el);
    if (b) {
      const o = h('div', 'wb-ctarget');
      Object.assign(o.style, { left: b.x + 'px', top: b.y + 'px', width: b.w + 'px', height: b.h + 'px' });
      nodes.push(o);
    }
    if (b && pts) {
      const [x, y] = key === 'from' ? pts[0] : pts.at(-1), d = h('div', 'wb-cdot');
      Object.assign(d.style, { left: x + 'px', top: y + 'px' });
      nodes.push(d);
    }
    api.tmp(...nodes);
  }

  function endG(id, key) {
    return () => {
      const before = api.state, el = before.elements?.[id];
      if (!isObj(el)) return {};
      let ops = null;
      return {
        move(p) {
          const tid = api.targetAt(p.x, p.y, id), fields = attachFields(key, tid, p);
          ops = [api.patchOp(id, fields)];
          api.drag(ops);
          preview(tid, { ...el, ...fields }, key);
        },
        end() {
          api.tmp();
          api.flushDrag();
          if (ops) api.commit(before, ops);
        },
        cancel() {
          api.tmp();
          api.dropDrag();
          if (ops && isObj(api.elements[id])) api.edit([api.patchOp(id, restore(el, [key, key + 'Side', key + 'At', key + 'Row']))]);
        },
      };
    };
  }

  let lastTap = null;
  function doubleTap(id, what) {
    const now = Date.now(), again = lastTap?.id === id && lastTap.what === what && now - lastTap.t < TAP_MS;
    lastTap = again ? null : { id, what, t: now };
    return again;
  }

  function dragField(id, field, valueAt, onTap) {
    return () => {
      const before = api.state, el = before.elements?.[id];
      if (!isObj(el)) return {};
      let ops = null;
      return {
        move(p) {
          ops = [api.patchOp(id, { [field]: valueAt(el, p) })];
          api.drag(ops);
        },
        end() {
          api.flushDrag();
          if (ops) api.commit(before, ops);
          else onTap?.(before, el);
        },
        cancel() {
          api.dropDrag();
          if (ops && isObj(api.elements[id])) api.edit([api.patchOp(id, restore(el, [field]))]);
        },
      };
    };
  }

  const at = (p) => [Math.round(p.x), Math.round(p.y)];
  function addWay(id, i) {
    return dragField(id, 'points', (el, p) => waysOf(el).toSpliced(i, 0, at(p)));
  }
  function moveWay(id, i) {
    return dragField(id, 'points', (el, p) => waysOf(el).with(i, at(p)), (before, el) => {
      if (!doubleTap(id, 'way' + i)) return;
      const rest = waysOf(el).toSpliced(i, 1), ops = [api.patchOp(id, { points: rest.length ? rest : null })];
      api.edit(ops);
      api.commit(before, ops);
    });
  }
  function moveLabel(id, pts) {
    return dragField(id, 'labelAt', (el, p) => round(nearestT(pts, p.x, p.y)), () => {
      if (doubleTap(id, 'label')) api.startEdit(id);
    });
  }

  api.addHandles((ids, add) => {
    const id = ids.length === 1 ? ids[0] : null, el = id ? api.elements[id] : null;
    if (!isObj(el) || el.type !== 'arrow' || el.locked) return;
    const pts = api.arrowPoints(el);
    if (!pts) return;
    const way = waysOf(el), ctrl = [pts[0], ...way, pts.at(-1)];
    add(pts[0][0], pts[0][1], endG(id, 'from'), 'wb-cend');
    add(pts.at(-1)[0], pts.at(-1)[1], endG(id, 'to'), 'wb-cend');
    if (way.length < MAX_WAY) {
      for (let i = 0; i + 1 < ctrl.length; i++) add((ctrl[i][0] + ctrl[i + 1][0]) / 2, (ctrl[i][1] + ctrl[i + 1][1]) / 2, addWay(id, i), 'wb-wpadd');
    }
    way.forEach((q, i) => add(q[0], q[1], moveWay(id, i), 'wb-wp'));
    if (!labelOf(el)) return;
    const [lx, ly] = api.pathAt(pts, labelT(el));
    add(lx, ly - LABEL_LIFT / api.view.z, moveLabel(id, pts), 'wb-clab');
  });

  const arrows = () => api.selection.filter((id) => api.elements[id]?.type === 'arrow' && !api.elements[id].locked);
  function apply(fields) {
    const before = api.state, ops = arrows().map((id) => api.patchOp(id, fields));
    if (!ops.length) return;
    api.edit(ops);
    api.commit(before, ops);
  }

  const panel = h('div', 'wb-conn'), painters = [];
  panel.setAttribute('role', 'toolbar');
  panel.setAttribute('aria-label', loc('Kiểu đường nối'));
  for (const [v, label, glyph] of ROUTES) {
    const b = h('button', 'wb-pb', panel);
    b.type = 'button';
    b.title = label;
    b.setAttribute('aria-label', label);
    b.textContent = glyph;
    b.addEventListener('click', () => {
      b.blur();
      apply({ route: v === 'orthogonal' ? null : v });
    });
    painters.push((el) => b.setAttribute('aria-pressed', String((el.route || 'orthogonal') === v)));
  }
  const msg = h('select', 'wb-psel', panel);
  msg.setAttribute('aria-label', loc('Kiểu thông điệp'));
  msg.title = loc('Kiểu thông điệp');
  for (const [v, text] of [['', loc('Thông điệp: không')], ...MSGS]) {
    const o = h('option', '', msg);
    o.value = v;
    o.textContent = text;
  }
  msg.addEventListener('change', () => {
    const v = msg.value;
    if (!v) apply({ msg: null });
    else if (MSGS.some(([k]) => k === v)) apply({ msg: v, headStart: null, headEnd: null, heads: null, head: null, dash: null, lineStyle: null });
    msg.blur();
  });
  painters.push((el) => { msg.value = MSGS.some(([k]) => k === el.msg) ? el.msg : ''; });

  api.addPanel(panel, (ids, tool) => {
    const list = arrows();
    if (tool !== 'select' || api.editing || !list.length || list.length !== ids.length) return false;
    for (const p of painters) p(api.elements[list[0]]);
    return true;
  });

  window.__wbConnectors = { outlineAttach, nearestT };
});
