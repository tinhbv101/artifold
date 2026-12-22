window.Whiteboard.register((api) => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const GRID = 24, SNAP_PX = 6, FREEHAND = new Set(['pen', 'highlighter', 'eraser', 'arrow', 'message']);
  const groupsOf = (el) => (api.isObj(el) && Array.isArray(el.groups) ? el.groups : []);
  const union = (bs) => {
    const x = Math.min(...bs.map((b) => b.x)), y = Math.min(...bs.map((b) => b.y));
    return { x, y, w: Math.max(...bs.map((b) => b.x + b.w)) - x, h: Math.max(...bs.map((b) => b.y + b.h)) - y };
  };

  function unitsOf(ids) {
    const els = api.elements;
    let units = [];
    for (const id of ids) {
      const el = els[id], b = api.box(id);
      if (!api.isObj(el) || (el.type === 'arrow' && !(Array.isArray(el.from) && Array.isArray(el.to))) || !b) continue;
      const gs = groupsOf(el), hit = units.filter((u) => u.gs.some((g) => gs.includes(g)));
      units = units.filter((u) => !hit.includes(u));
      units.push({ ids: [id, ...hit.flatMap((u) => u.ids)], gs: [...gs, ...hit.flatMap((u) => u.gs)], boxes: [b, ...hit.flatMap((u) => u.boxes)] });
    }
    return units.map((u) => ({ ids: u.ids, box: union(u.boxes) }));
  }

  const ALIGN = {
    left: ['x', 0], center: ['x', 0.5], right: ['x', 1],
    top: ['y', 0], middle: ['y', 0.5], bottom: ['y', 1],
  };
  const sizeKey = (k) => (k === 'x' ? 'w' : 'h');

  function alignShifts(units, how) {
    const [k, f] = ALIGN[how], s = sizeKey(k), all = union(units.map((u) => u.box));
    const target = all[k] + all[s] * f;
    return units.map((u) => [u, target - (u.box[k] + u.box[s] * f)]);
  }

  function distributeShifts(units, k) {
    const s = sizeKey(k), sorted = [...units].sort((a, b) => a.box[k] - b.box[k]);
    const first = sorted[0].box, last = sorted.at(-1).box;
    const gap = (last[k] + last[s] - first[k] - sorted.reduce((t, u) => t + u.box[s], 0)) / (sorted.length - 1);
    let at = first[k];
    return sorted.map((u) => {
      const d = Math.round(at) - u.box[k];
      at += u.box[s] + gap;
      return [u, d];
    });
  }

  function applyShifts(shifts, k) {
    const ops = [], seen = new Set();
    for (const [u, d] of shifts) {
      if (!d) continue;
      for (const o of api.moveOps(u.ids, k === 'x' ? d : 0, k === 'y' ? d : 0)) {
        if (seen.has(o.id)) continue;
        seen.add(o.id);
        ops.push(o);
      }
    }
    if (!ops.length) return;
    const before = api.state;
    api.edit(ops);
    api.commit(before, ops);
  }

  const align = (how) => applyShifts(alignShifts(unitsOf(api.selection), how), ALIGN[how][0]);
  const distribute = (k) => applyShifts(distributeShifts(unitsOf(api.selection), k), k);

  function patchAll(fieldsOf) {
    const els = api.elements, ops = [];
    for (const id of api.selection) {
      const f = api.isObj(els[id]) && fieldsOf(els[id]);
      if (f) ops.push(api.patchOp(id, f));
    }
    if (!ops.length) return;
    const before = api.state;
    api.edit(ops);
    api.commit(before, ops);
  }

  function group() {
    if (api.selection.length < 2) return;
    const g = api.newId();
    patchAll((el) => ({ groups: [...groupsOf(el), g] }));
  }
  const ungroup = () => patchAll((el) => groupsOf(el).length > 0 && { groups: groupsOf(el).length > 1 ? groupsOf(el).slice(0, -1) : null });
  const allLocked = () => api.selection.length > 0 && api.selection.every((id) => api.elements[id]?.locked);
  function toggleLock() {
    const lock = !allLocked();
    patchAll((el) => Boolean(el.locked) !== lock && { locked: lock || null });
  }

  const panel = api.h('div', 'wb-layout-panel');
  panel.setAttribute('role', 'toolbar');
  panel.setAttribute('aria-label', loc('Bố cục'));
  function pbtn(label, glyph, run) {
    const b = api.h('button', 'wb-layout-btn', panel);
    b.type = 'button';
    b.title = label;
    b.textContent = glyph;
    b.setAttribute('aria-label', label);
    b.addEventListener('click', () => {
      run();
      b.blur();
    });
    return b;
  }
  const sep = () => api.h('span', 'wb-layout-sep', panel);
  const alignBtns = [
    pbtn(loc('Căn trái'), '⇤', () => align('left')),
    pbtn(loc('Căn giữa ngang'), '↔', () => align('center')),
    pbtn(loc('Căn phải'), '⇥', () => align('right')),
    pbtn(loc('Căn trên'), '⤒', () => align('top')),
    pbtn(loc('Căn giữa dọc'), '↕', () => align('middle')),
    pbtn(loc('Căn dưới'), '⤓', () => align('bottom')),
  ];
  sep();
  const distBtns = [pbtn(loc('Giãn đều ngang'), '⋯', () => distribute('x')), pbtn(loc('Giãn đều dọc'), '⋮', () => distribute('y'))];
  sep();
  const groupBtn = pbtn(loc('Nhóm'), '▣', group), ungroupBtn = pbtn(loc('Bỏ nhóm'), '▢', ungroup);
  const lockBtn = pbtn(loc('Khoá'), loc('Khoá'), toggleLock);

  api.addPanel(panel, (ids, tool) => {
    if (tool !== 'select' || !ids.length) return false;
    const n = unitsOf(ids).length;
    for (const b of alignBtns) b.disabled = n < 2;
    for (const b of distBtns) b.disabled = n < 3;
    groupBtn.disabled = ids.length < 2;
    ungroupBtn.disabled = !ids.some((id) => groupsOf(api.elements[id]).length);
    const locked = allLocked(), label = locked ? loc('Mở khoá') : loc('Khoá');
    lockBtn.textContent = label;
    lockBtn.title = label;
    lockBtn.setAttribute('aria-label', label);
    lockBtn.setAttribute('aria-pressed', String(locked));
    return true;
  });

  let gridOn = false;
  const gridEl = api.h('div', 'wb-grid');
  gridEl.hidden = true;
  api.root.prepend(gridEl);
  const bar = api.h('div', 'wb-ui wb-gridbar', api.root);
  const gridBtn = api.h('button', '', bar);
  gridBtn.type = 'button';
  gridBtn.title = loc('Lưới (\')');
  gridBtn.textContent = '#';
  gridBtn.setAttribute('aria-label', loc('Lưới'));
  gridBtn.setAttribute('aria-pressed', 'false');
  api.addMore(gridBtn);
  function paintGrid(v = api.view) {
    gridEl.hidden = !gridOn;
    if (!gridOn) return;
    let step = GRID * v.z;
    while (step < 12) step *= 2;
    gridEl.style.backgroundSize = `${step}px ${step}px`;
    gridEl.style.backgroundPosition = `${v.x - step / 2}px ${v.y - step / 2}px`;
  }
  function toggleGrid() {
    gridOn = !gridOn;
    gridBtn.setAttribute('aria-pressed', String(gridOn));
    paintGrid();
  }
  gridBtn.addEventListener('click', () => {
    toggleGrid();
    gridBtn.blur();
  });
  api.on('view', paintGrid);
  api.on('hello', ({ final }) => {
    if (!final) return;
    bar.hidden = true;
    gridEl.hidden = true;
  });

  const toGrid = (v) => Math.round(v / GRID) * GRID;
  api.onPoint((p, tool, e) => (gridOn && !e?.altKey && !FREEHAND.has(tool) ? { x: toGrid(p.x), y: toGrid(p.y) } : undefined));

  const guides = api.h('div', 'wb-guides', api.world);
  const spans = (b, k) => [b[k], b[k] + b[sizeKey(k)] / 2, b[k] + b[sizeKey(k)]];

  function snapAxis(k, m, d, others, tol) {
    let best = null;
    for (const o of others) {
      for (const t of spans(o, k)) {
        for (const s of spans(m, k)) {
          const off = t - (s + d);
          if (Math.abs(off) <= tol && (!best || Math.abs(off) < Math.abs(best.off))) best = { off, at: t };
        }
      }
    }
    if (best) return { d: d + best.off, at: best.at };
    if (gridOn) return { d: toGrid(m[k] + d) - m[k], at: null };
    return { d, at: null };
  }

  function guide(k, at, moved, others) {
    const o = k === 'x' ? 'y' : 'x', s = sizeKey(o);
    const near = [moved, ...others.filter((b) => spans(b, k).some((v) => Math.abs(v - at) < 0.5))];
    const from = Math.min(...near.map((b) => b[o])), to = Math.max(...near.map((b) => b[o] + b[s]));
    const n = api.h('div', 'wb-guide', guides), t = 1 / api.view.z;
    Object.assign(n.style, k === 'x'
      ? { left: at - t / 2 + 'px', top: from + 'px', width: t + 'px', height: to - from + 'px' }
      : { left: from + 'px', top: at - t / 2 + 'px', width: to - from + 'px', height: t + 'px' });
  }

  let dragBoxes = null, others = [];
  api.onMove(({ dx, dy, ids, boxes, e }) => {
    guides.replaceChildren();
    const bs = [...boxes.values()].filter(Boolean);
    if (e?.altKey || !bs.length) return undefined;
    if (dragBoxes !== boxes) {
      dragBoxes = boxes;
      const moving = new Set(ids);
      others = Object.keys(api.elements).filter((id) => !moving.has(id) && api.elements[id]?.type !== 'arrow').map(api.box).filter(Boolean);
    }
    const m = union(bs), tol = SNAP_PX / api.view.z;
    const sx = snapAxis('x', m, dx, others, tol), sy = snapAxis('y', m, dy, others, tol);
    const moved = { x: m.x + sx.d, y: m.y + sy.d, w: m.w, h: m.h };
    if (sx.at !== null) guide('x', sx.at, moved, others);
    if (sy.at !== null) guide('y', sy.at, moved, others);
    return { dx: sx.d, dy: sy.d };
  });
  api.on('moveend', () => {
    guides.replaceChildren();
    dragBoxes = null;
    others = [];
  });

  const ALT_KEYS = { KeyA: 'left', KeyH: 'center', KeyD: 'right', KeyW: 'top', KeyV: 'middle', KeyS: 'bottom' };
  api.addKey((e) => {
    const mod = e.metaKey || e.ctrlKey, k = String(e.key).toLowerCase();
    if (e.key === "'" && !mod && !e.altKey) return toggleGrid(), true;
    if (!api.canEdit() || api.tool !== 'select') return false;
    if (mod && !e.altKey && k === 'g') return (e.shiftKey ? ungroup() : group()), true;
    if (mod && e.shiftKey && !e.altKey && k === 'l') return toggleLock(), true;
    const how = e.altKey && !mod && !e.shiftKey && ALT_KEYS[e.code];
    if (how && unitsOf(api.selection).length > 1) return align(how), true;
    return false;
  });
});
