(() => {
  const K = window.__wbCore;
  const { isObj, num, fontPx, LH, KINDS, SHAPES, TYPES, layoutText, NORMAL, STUB, STRAIGHT, clamp, MAX_WAY, CURVE_STEPS, ROUTES,
    HIT_FRAMES, NEAR, EDGE, TITLE, zOrder } = K;
  function tableParts(el) {
    const byAt = (o) => Object.entries(isObj(o) ? o : {}).filter(([, v]) => isObj(v))
      .sort(([, a], [, b]) => num(a.at, 0) - num(b.at, 0));
    return { cols: byAt(el.cols), rows: byAt(el.rows) };
  }

  function tableSize(el) {
    const { cols, rows } = tableParts(el);
    return { w: cols.reduce((n, [, c]) => n + num(c.w, 120), 0), h: rows.length * Math.ceil(fontPx(el.size, 14) * LH + 13) };
  }

  const DEFAULT_SIZE = { container: [400, 300], image: [160, 120] };
  // Drawn width and height; render and hit test share it.
  function dims(el) {
    const [dw, dh] = DEFAULT_SIZE[el.type === 'container' || el.type === 'image' ? el.type : ''] || [160, 80];
    return [Math.max(num(el.w, dw), 0), Math.max(num(el.h, dh), 0)];
  }

  function outerOf(el, b) {
    const k = isObj(el) && el.type === 'shape' && !KINDS.has(el.kind) && Object.hasOwn(SHAPES, el.kind) ? SHAPES[el.kind] : null;
    const o = (k?.outer && k.outer(el, b)) || b, deg = num(el?.rotation, 0);
    if (o === b || !deg) return o;
    const t = (deg * Math.PI) / 180, cx = b.x + b.w / 2, cy = b.y + b.h / 2, c = Math.cos(t), sn = Math.sin(t);
    const pts = [[o.x, o.y], [o.x + o.w, o.y], [o.x, o.y + o.h], [o.x + o.w, o.y + o.h]]
      .map(([x, y]) => [cx + (x - cx) * c - (y - cy) * sn, cy + (x - cx) * sn + (y - cy) * c]);
    const xs = pts.map((p) => p[0]), ys = pts.map((p) => p[1]), x = Math.min(...xs), y = Math.min(...ys);
    const r = (v) => Math.round(v * 1e6) / 1e6;
    return { x: r(x), y: r(y), w: r(Math.max(...xs) - x), h: r(Math.max(...ys) - y) };
  }

  // Box of a placed element in board px; measure(id, el) may supply the DOM size of text and tables.
  function boxOf(el, id, measure) {
    if (!isObj(el) || el.type === 'arrow') return null;
    const x = num(el.x, 0), y = num(el.y, 0);
    if (TYPES[el.type]?.box) return TYPES[el.type].box(el, id, measure);
    if (el.type === 'text' || el.type === 'table') {
      const m = measure?.(id, el) || (el.type === 'text' ? layoutText(el.text, el.size, el.wrap) : tableSize(el));
      return { x, y, w: m.w, h: m.h };
    }
    if (el.type === 'stroke') {
      const p = strokePoints(el);
      if (!p.length) return { x, y, w: 0, h: 0 };
      const xs = p.map((q) => q[0]), ys = p.map((q) => q[1]);
      const x0 = Math.min(...xs), y0 = Math.min(...ys);
      return { x: x0, y: y0, w: Math.max(...xs) - x0, h: Math.max(...ys) - y0 };
    }
    const [w, h] = dims(el);
    return { x, y, w, h };
  }

  // Absolute pen points.
  function strokePoints(el) {
    const p = Array.isArray(el.points) ? el.points : [], x = num(el.x, 0), y = num(el.y, 0), out = [];
    for (let i = 0; i + 1 < p.length; i += 2) if (Number.isFinite(p[i]) && Number.isFinite(p[i + 1])) out.push([x + p[i], y + p[i + 1]]);
    return out;
  }

  function anchor(b, side) {
    switch (side) {
      case 'top': return [b.x + b.w / 2, b.y];
      case 'bottom': return [b.x + b.w / 2, b.y + b.h];
      case 'left': return [b.x, b.y + b.h / 2];
      default: return [b.x + b.w, b.y + b.h / 2];
    }
  }

  // Right-angle route between two boxes; facing sides less than 44 px apart go straight.
  function routeArrow(fb, tb, fs, ts, fp, tp) {
    const dx = tb.x + tb.w / 2 - (fb.x + fb.w / 2), dy = tb.y + tb.h / 2 - (fb.y + fb.h / 2);
    const horiz = Math.abs(dx) >= Math.abs(dy);
    if (!NORMAL[fs]) fs = horiz ? (dx >= 0 ? 'right' : 'left') : (dy >= 0 ? 'bottom' : 'top');
    if (!NORMAL[ts]) ts = horiz ? (dx >= 0 ? 'left' : 'right') : (dy >= 0 ? 'top' : 'bottom');
    const p = fp || anchor(fb, fs), q = tp || anchor(tb, ts), [nx, ny] = NORMAL[fs], [mx, my] = NORMAL[ts];
    const fh = nx !== 0, th = mx !== 0;
    const a = [p[0] + nx * STUB, p[1] + ny * STUB], b = [q[0] + mx * STUB, q[1] + my * STUB];
    if (fh !== th) {
      const c = fh ? [q[0], p[1]] : [p[0], q[1]];
      if ((c[0] - p[0]) * nx + (c[1] - p[1]) * ny > 0 && (c[0] - q[0]) * mx + (c[1] - q[1]) * my > 0) return [p, c, q];
      return fh ? [p, a, [a[0], b[1]], b, q] : [p, a, [b[0], a[1]], b, q];
    }
    const along = fh ? 0 : 1, cross = 1 - along, dir = fh ? nx : ny;
    if (dir === -(fh ? mx : my) && (q[along] - p[along]) * dir > 0) {
      // Straight across a gap too short for legs, or when already aligned.
      if ((q[along] - p[along]) * dir < STRAIGHT || Math.abs(q[cross] - p[cross]) < 0.5) return [p, q];
      const m = (p[along] + q[along]) / 2;
      return fh ? [p, [m, p[1]], [m, q[1]], q] : [p, [p[0], m], [q[0], m], q];
    }
    if (dir === (fh ? mx : my)) {
      const e = dir > 0 ? Math.max(p[along], q[along]) + STUB : Math.min(p[along], q[along]) - STUB;
      return fh ? [p, [e, p[1]], [e, q[1]], q] : [p, [p[0], e], [q[0], e], q];
    }
    const m = (p[cross] + q[cross]) / 2;
    return fh ? [p, a, [a[0], m], [b[0], m], b, q] : [p, a, [m, a[1]], [m, b[1]], b, q];
  }

  function endBox(state, end, measure) {
    if (Array.isArray(end) && Number.isFinite(end[0]) && Number.isFinite(end[1])) return { x: end[0], y: end[1], w: 0, h: 0 };
    if (typeof end !== 'string') return null;
    const els = state.elements || {};
    return Object.hasOwn(els, end) ? boxOf(els[end], end, measure) : null;
  }

  function rowBoxOf(state, id, row) {
    const els = state.elements || {}, el = typeof id === 'string' && Object.hasOwn(els, id) ? els[id] : null;
    const rows = Number.isInteger(row) && isObj(el) ? TYPES[el.type]?.rows?.(el, id) : null;
    return Array.isArray(rows) && isObj(rows[row]) ? rows[row] : null;
  }

  function arrowPoints(state, el, measure) {
    const fr = rowBoxOf(state, el.from, el.fromRow), tr = rowBoxOf(state, el.to, el.toRow);
    const fb = fr ? { ...fr, row: true } : endBox(state, el.from, measure), tb = tr ? { ...tr, row: true } : endBox(state, el.to, measure);
    return fb && tb ? routeConnector(fb, tb, el) : null;
  }

  const centre = (b) => [b.x + b.w / 2, b.y + b.h / 2];

  function facing(from, to) {
    const dx = to[0] - from[0], dy = to[1] - from[1];
    return Math.abs(dx) >= Math.abs(dy) ? (dx >= 0 ? 'right' : 'left') : (dy >= 0 ? 'bottom' : 'top');
  }

  function fracPoint(b, at) {
    if (!Array.isArray(at) || !Number.isFinite(at[0]) || !Number.isFinite(at[1])) return null;
    return [b.x + clamp(at[0], 0, 1) * b.w, b.y + clamp(at[1], 0, 1) * b.h];
  }

  function edgeOf(b, p) {
    const d = { right: b.x + b.w - p[0], left: p[0] - b.x, bottom: b.y + b.h - p[1], top: p[1] - b.y };
    const side = Object.keys(d).reduce((a, k) => (d[k] < d[a] ? k : a));
    return d[side] <= 0.5 ? side : null;
  }

  function clipBox(b, to) {
    const [cx, cy] = centre(b), dx = to[0] - cx, dy = to[1] - cy;
    const s = Math.min(dx ? b.w / 2 / Math.abs(dx) : Infinity, dy ? b.h / 2 / Math.abs(dy) : Infinity, 1);
    return [cx + dx * s, cy + dy * s];
  }

  function wayPoints(points) {
    if (!Array.isArray(points)) return [];
    return points.slice(0, MAX_WAY).filter((q) => Array.isArray(q) && Number.isFinite(q[0]) && Number.isFinite(q[1])).map((q) => [q[0], q[1]]);
  }

  function connEnd(b, at, side, toward, sided) {
    const p = fracPoint(b, at);
    let s = NORMAL[side] ? side : null;
    if (!s && p) s = edgeOf(b, p) || facing(p, toward);
    if (!s && b.row) s = toward[0] >= b.x + b.w / 2 ? 'right' : 'left';
    if (!s && sided) s = facing(centre(b), toward);
    return { p: p || (s ? anchor(b, s) : clipBox(b, toward)), s };
  }

  function elbows(ctrl, fs, ts) {
    const out = [ctrl[0]];
    let horiz = NORMAL[fs][0] !== 0;
    for (let i = 1; i < ctrl.length; i++) {
      const a = out.at(-1), c = ctrl[i];
      if (a[0] !== c[0] && a[1] !== c[1]) {
        const first = i === ctrl.length - 1 ? NORMAL[ts][0] === 0 : horiz;
        out.push(first ? [c[0], a[1]] : [a[0], c[1]]);
        horiz = first;
      } else horiz = a[1] !== c[1];
      out.push(c);
    }
    return out;
  }

  function curve(ctrl, fs, ts) {
    const n = ctrl.length, tan = ctrl.map((c, i) => {
      if (i > 0 && i < n - 1) return [(ctrl[i + 1][0] - ctrl[i - 1][0]) / 2, (ctrl[i + 1][1] - ctrl[i - 1][1]) / 2];
      const o = ctrl[i ? i - 1 : 1], d = Math.hypot(o[0] - c[0], o[1] - c[1]), s = i ? ts : fs;
      if (s) return i ? [-NORMAL[s][0] * d, -NORMAL[s][1] * d] : [NORMAL[s][0] * d, NORMAL[s][1] * d];
      return i ? [c[0] - o[0], c[1] - o[1]] : [o[0] - c[0], o[1] - c[1]];
    });
    const out = [ctrl[0]];
    for (let i = 0; i < n - 1; i++) {
      const a = ctrl[i], d = ctrl[i + 1], b = [a[0] + tan[i][0] / 3, a[1] + tan[i][1] / 3], c = [d[0] - tan[i + 1][0] / 3, d[1] - tan[i + 1][1] / 3];
      for (let k = 1; k <= CURVE_STEPS; k++) {
        const t = k / CURVE_STEPS, u = 1 - t, w = [u * u * u, 3 * u * u * t, 3 * u * t * t, t * t * t];
        out.push([0, 1].map((j) => w[0] * a[j] + w[1] * b[j] + w[2] * c[j] + w[3] * d[j]));
      }
    }
    return out;
  }

  function routeConnector(fb, tb, el) {
    const way = wayPoints(el.points), route = ROUTES.has(el.route) ? el.route : 'orthogonal';
    const plain = route === 'orthogonal' && !way.length && !fracPoint(fb, el.fromAt) && !fracPoint(tb, el.toAt);
    if (plain) return routeArrow(fb, tb, el.fromSide || rowSide(fb, tb), el.toSide || rowSide(tb, fb));
    const sided = route !== 'straight';
    const f = connEnd(fb, el.fromAt, el.fromSide, way[0] || centre(tb), sided);
    const t = connEnd(tb, el.toAt, el.toSide, way.at(-1) || centre(fb), sided);
    if (route === 'orthogonal' && !way.length) return routeArrow(fb, tb, f.s, t.s, f.p, t.p);
    const ctrl = [f.p, ...way, t.p];
    if (route === 'orthogonal') return elbows(ctrl, f.s, t.s);
    return route === 'curved' ? curve(ctrl, f.s, t.s) : ctrl;
  }

  function rowSide(b, o) {
    return b.row ? (o.x + o.w / 2 >= b.x + b.w / 2 ? 'right' : 'left') : undefined;
  }

  function nearLine(pts, x, y, tol) {
    for (let i = 1; i < pts.length; i++) {
      const [ax, ay] = pts[i - 1], [bx, by] = pts[i], vx = bx - ax, vy = by - ay, len = vx * vx + vy * vy;
      const t = len ? clamp(((x - ax) * vx + (y - ay) * vy) / len, 0, 1) : 0;
      if (Math.hypot(x - ax - t * vx, y - ay - t * vy) <= tol) return true;
    }
    return pts.length === 1 && Math.hypot(x - pts[0][0], y - pts[0][1]) <= tol;
  }

  function hits(state, id, el, x, y, measure) {
    if (!isObj(el)) return false;
    for (const f of HIT_FRAMES) [x, y] = f(el, id, x, y, measure) || [x, y];
    if (TYPES[el.type]?.hit) return Boolean(TYPES[el.type].hit(el, x, y, id, measure));
    if (el.type === 'arrow') {
      const pts = arrowPoints(state, el, measure);
      return Boolean(pts) && nearLine(pts, x, y, NEAR);
    }
    if (el.type === 'stroke') return nearLine(strokePoints(el), x, y, Math.max(NEAR, num(el.width, 3) / 2 + 2));
    const b = boxOf(el, id, measure);
    const inside = x >= b.x && x <= b.x + b.w && y >= b.y && y <= b.y + b.h;
    const kind = el.type === 'shape' && !KINDS.has(el.kind) ? SHAPES[el.kind] : null;
    if (inside && kind?.hit) return Boolean(kind.hit(x - b.x, y - b.y, b.w, b.h, el));
    if (el.type !== 'container') return inside;
    // Sections are grabbed by their title or edge, so their empty inside still pans.
    const outer = x >= b.x - EDGE && x <= b.x + b.w + EDGE && y >= b.y - TITLE && y <= b.y + b.h + EDGE;
    const inner = x > b.x + EDGE && x < b.x + b.w - EDGE && y > b.y + EDGE && y < b.y + b.h - EDGE;
    return outer && !inner;
  }

  const inBox = (b, x, y) => Boolean(b) && x >= b.x && x <= b.x + b.w && y >= b.y && y <= b.y + b.h;

  // Topmost element at board point x,y, or null; `inner` also finds a section by its empty inside, below everything else.
  function hitTest(state, x, y, measure, inner) {
    const els = state.elements || {}, ids = zOrder(state);
    for (let i = ids.length - 1; i >= 0; i--) if (hits(state, ids[i], els[ids[i]], x, y, measure)) return ids[i];
    if (inner) for (let i = ids.length - 1; i >= 0; i--) if (els[ids[i]]?.type === 'container' && inBox(boxOf(els[ids[i]], ids[i]), x, y)) return ids[i];
    return null;
  }

  const pointIn = (b, e) => Array.isArray(e) && inBox(b, num(e[0], NaN), num(e[1], NaN));

  // Ids a move carries, each mapped to null (whole element) or the arrow point ends to shift.
  function moveSet(els, sel, measure) {
    const out = new Map();
    for (const id of sel) if (isObj(els[id]) && !els[id].locked) out.set(id, null);
    for (const sid of [...out.keys()]) {
      if (els[sid].type !== 'container' && !TYPES[els[sid].type]?.container) continue;
      const b = boxOf(els[sid], sid, measure);
      // A section carries what lies fully inside it, and arrow ends pinned to points inside it.
      for (const [cid, c] of Object.entries(els)) {
        if (!isObj(c) || c.locked || cid === sid || out.get(cid) === null) continue;
        if (c.type === 'arrow') {
          const ends = [...new Set([...(out.get(cid) || []), ...['from', 'to'].filter((k) => pointIn(b, c[k]))])];
          if (ends.length) out.set(cid, ends.length === 2 ? null : ends);
          continue;
        }
        const cb = boxOf(c, cid, measure);
        if (cb && cb.x >= b.x && cb.y >= b.y && cb.x + cb.w <= b.x + b.w && cb.y + cb.h <= b.y + b.h) out.set(cid, null);
      }
    }
    const whole = (e) => typeof e === 'string' && out.get(e) === null;
    for (const [cid, c] of Object.entries(els)) {
      if (c?.type === 'arrow' && !c.locked && Array.isArray(c.points) && !out.has(cid) && whole(c.from) && whole(c.to)) out.set(cid, null);
    }
    return out;
  }

  // Patch fields that move el by dx, dy; for arrows only the point ends listed in `ends` (all when null).
  function shifted(el, dx, dy, ends) {
    if (el.type !== 'arrow') return { x: num(el.x, 0) + dx, y: num(el.y, 0) + dy };
    const f = {};
    for (const k of ends || ['from', 'to']) if (Array.isArray(el[k])) f[k] = [num(el[k][0], 0) + dx, num(el[k][1], 0) + dy];
    if (!ends && Array.isArray(el.points)) f.points = wayPoints(el.points).map(([x, y]) => [x + dx, y + dy]);
    return Object.keys(f).length ? f : null;
  }

  // Copies of ids (back to front) as [newId, data]; arrows and groups inside the copy point at the copies.
  function dupEls(els, ids, newId, d) {
    const map = new Map(ids.filter((id) => isObj(els[id])).map((id) => [id, newId()])), gmap = new Map();
    return [...map].map(([id, nid]) => {
      const el = els[id], c = { ...el, ...shifted(el, d, d) };
      if (el.type === 'arrow') for (const k of ['from', 'to']) if (map.has(el[k])) c[k] = map.get(el[k]);
      if (Array.isArray(el.groups)) c.groups = el.groups.map((g) => (gmap.has(g) ? gmap : gmap.set(g, newId())).get(g));
      return [nid, c];
    });
  }

  // meta.order with `front` on top and `back` at the bottom; dead ids stay listed.
  function orderWith(state, front, back) {
    const moved = new Set([...front, ...back]), order = state.meta?.board?.order;
    const cur = Array.isArray(order) ? order.filter((x) => typeof x === 'string' && !moved.has(x)) : [], listed = new Set(cur);
    return [...back, ...cur, ...zOrder(state).filter((x) => !listed.has(x) && !moved.has(x)), ...front];
  }

  // Screen top-left for a bar of bw x bh: above the selection, else below, else at the area top; null when off screen.
  function placeBar(sel, bw, bh, area, gap) {
    if (sel.x > area.x + area.w || sel.x + sel.w < area.x || sel.y > area.y + area.h || sel.y + sel.h < area.y) return null;
    const x = clamp(sel.x + sel.w / 2 - bw / 2, area.x, area.x + area.w - bw);
    if (sel.y - gap - bh >= area.y) return { x, y: sel.y - gap - bh };
    if (sel.y + sel.h + gap + bh <= area.y + area.h) return { x, y: sel.y + sel.h + gap };
    return { x, y: area.y };
  }

  // Viewport meta for a top-level board: reach under a notch, and no iOS zoom on focusing the <16px editor.
  function viewportContent(c) {
    return [c, !/viewport-fit/.test(c) && 'viewport-fit=cover', !/maximum-scale/.test(c) && 'maximum-scale=1'].filter(Boolean).join(', ');
  }

  // view: {x, y, z} maps board to screen as screen = board * z + (x, y), offset by the board's client rect {left, top}.
  function toBoard(view, clientX, clientY) {
    return { x: (clientX - (view.left || 0) - view.x) / view.z, y: (clientY - (view.top || 0) - view.y) / view.z };
  }
  Object.assign(K, { tableParts, tableSize, dims, outerOf, boxOf, strokePoints, anchor, routeArrow, rowBoxOf, arrowPoints, wayPoints,
    routeConnector, nearLine, hits, inBox, hitTest, moveSet, shifted, dupEls, orderWith, placeBar, viewportContent, toBoard });
})();
