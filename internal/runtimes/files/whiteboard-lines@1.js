window.Whiteboard.register((api) => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const { h, s, num, isObj, colorOf, clamp, strokePoints, nearLine, STROKES } = api;
  const WIDTHS = [[2, loc('Nét mảnh')], [4, loc('Nét vừa')], [8, loc('Nét dày')]];
  const COLORS = { ink: loc('Mực'), terracotta: loc('Đất nung'), blue: loc('Xanh dương'), green: loc('Xanh lá'), purple: loc('Tím'), '#f2c230': loc('Vàng') };
  const HIGHLIGHT_WIDTH = 16, MAX_POINTS = 8000, SNAP = Math.PI / 12, NEAR = 6, ERASER = 8;
  const opts = { pen: { width: 4, color: 'ink' }, highlighter: { color: '#f2c230' }, line: { width: 2, color: 'ink' } };
  const optsOf = (tool) => (tool === 'freearrow' ? opts.line : Object.hasOwn(opts, tool) ? opts[tool] : null);
  const round1 = (v) => Math.round(v * 10) / 10;
  const widthOf = (el) => clamp(num(el.strokeWidth, 2), 0.5, 64);
  const isInk = (el) => isObj(el) && !el.locked && (el.type === 'stroke' || el.type === 'line');

  function lineBox(el) {
    const p = strokePoints(el);
    if (!p.length) return { x: num(el.x, 0), y: num(el.y, 0), w: 0, h: 0 };
    const xs = p.map((q) => q[0]), ys = p.map((q) => q[1]), x = Math.min(...xs), y = Math.min(...ys);
    return { x, y, w: Math.max(...xs) - x, h: Math.max(...ys) - y };
  }

  function head(g, tip, from, kind, w) {
    const len = Math.hypot(tip[0] - from[0], tip[1] - from[1]) || 1, ux = (tip[0] - from[0]) / len, uy = (tip[1] - from[1]) / len;
    if (kind === 'dot') return s('circle', { cx: tip[0], cy: tip[1], r: Math.max(4, w * 1.5), class: 'wb-head-fill' }, g);
    if (kind !== 'arrow') return;
    const l = Math.max(11, w * 4), half = l / 2, bx = tip[0] - ux * l, by = tip[1] - uy * l;
    s('polygon', { points: `${tip[0]},${tip[1]} ${bx - uy * half},${by + ux * half} ${bx + uy * half},${by - ux * half}`, class: 'wb-head-fill' }, g);
  }

  function dashOf(el, w) {
    const style = el.lineStyle || (el.dash ? 'dashed' : 'solid');
    if (style === 'dashed') return `${w * 3.5} ${w * 3}`;
    if (style === 'dotted') return `0 ${w * 2.5}`;
    return '';
  }

  function drawLine(n, el) {
    n.style.left = n.style.top = '0px';
    const p = strokePoints(el);
    if (p.length < 2) return;
    const w = widthOf(el), g = s('svg', { width: 1, height: 1 }, n);
    g.style.color = api.onPaper(el.color) || STROKES.ink;
    const line = s('polyline', { points: p.map((q) => q.join(',')).join(' '), fill: 'none', 'stroke-width': w, 'stroke-linejoin': 'round', 'stroke-linecap': 'round' }, g);
    line.style.stroke = 'currentColor';
    const dash = dashOf(el, w);
    if (dash) line.setAttribute('stroke-dasharray', dash);
    head(g, p[0], p[1], el.headStart, w);
    head(g, p.at(-1), p.at(-2), el.headEnd, w);
  }

  api.addRenderer('line', {
    draw: drawLine,
    box: lineBox,
    hit: (el, x, y) => nearLine(strokePoints(el), x, y, Math.max(NEAR, widthOf(el) / 2 + 2)),
    line: true,
    color: 'stroke',
  });

  api.addDecorator((n, el) => {
    if (!isObj(el) || el.type !== 'stroke' || !el.highlight) return;
    n.style.opacity = '0.35';
    n.style.mixBlendMode = 'multiply';
  });

  function snap(dx, dy, on) {
    if (!on) return [dx, dy];
    const len = Math.hypot(dx, dy), a = Math.round(Math.atan2(dy, dx) / SNAP) * SNAP;
    return [len * Math.cos(a), len * Math.sin(a)];
  }

  function lineG(p0, arrow) {
    const x = Math.round(p0.x), y = Math.round(p0.y), o = opts.line;
    const make = (p, e) => {
      const [dx, dy] = snap(p.x - x, p.y - y, e.shiftKey).map(round1);
      const el = { type: 'line', x, y, points: [0, 0, dx, dy], color: o.color, strokeWidth: o.width };
      if (arrow) el.headEnd = 'arrow';
      return el;
    };
    return {
      move(p, e) { api.tmp(api.drawEl(make(p, e))); },
      end(moved, p, e) {
        api.tmp();
        const el = make(p, e);
        if (!moved || (!el.points[2] && !el.points[3])) return;
        const before = api.state, { id, ops } = api.create(el);
        api.commit(before, ops);
        api.setTool('select');
        api.select([id]);
      },
      cancel() { api.tmp(); },
    };
  }

  function penG(p0, highlight) {
    const o = highlight ? opts.highlighter : opts.pen, width = highlight ? HIGHLIGHT_WIDTH : o.width, pts = [p0.x, p0.y];
    const el = (points, x = 0, y = 0) => {
      const out = { type: 'stroke', x, y, points, width, color: o.color };
      if (highlight) out.highlight = true;
      return out;
    };
    const draw = () => api.tmp(api.drawEl(el(pts)));
    draw();
    return {
      move(p) {
        const n = pts.length;
        if (n >= MAX_POINTS || Math.hypot(p.x - pts[n - 2], p.y - pts[n - 1]) < 2 / api.view.z) return;
        pts.push(p.x, p.y);
        draw();
      },
      end() {
        api.tmp();
        if (pts.length < 4) return;
        const x = Math.floor(Math.min(...pts.filter((_, i) => i % 2 === 0))), y = Math.floor(Math.min(...pts.filter((_, i) => i % 2)));
        const before = api.state, { ops } = api.create(el(pts.map((v, i) => round1(v - (i % 2 ? y : x))), x, y));
        api.commit(before, ops);
      },
      cancel() { api.tmp(); },
    };
  }

  function pointSeg(px, py, ax, ay, bx, by) {
    const dx = bx - ax, dy = by - ay, l2 = dx * dx + dy * dy;
    const t = l2 ? clamp(((px - ax) * dx + (py - ay) * dy) / l2, 0, 1) : 0;
    return Math.hypot(px - ax - t * dx, py - ay - t * dy);
  }

  function crosses(a, b, c, d) {
    const side = (p, q, r) => Math.sign((q[0] - p[0]) * (r[1] - p[1]) - (q[1] - p[1]) * (r[0] - p[0]));
    return side(a, b, c) * side(a, b, d) < 0 && side(c, d, a) * side(c, d, b) < 0;
  }

  function segDist(a, b, c, d) {
    if (crosses(a, b, c, d)) return 0;
    return Math.min(pointSeg(a[0], a[1], c[0], c[1], d[0], d[1]), pointSeg(b[0], b[1], c[0], c[1], d[0], d[1]),
      pointSeg(c[0], c[1], a[0], a[1], b[0], b[1]), pointSeg(d[0], d[1], a[0], a[1], b[0], b[1]));
  }

  function inkOf(id, el, tol) {
    const pts = strokePoints(el);
    if (!pts.length) return null;
    const reach = tol + (el.type === 'line' ? widthOf(el) : num(el.width, 3)) / 2, b = lineBox(el);
    return { id, pts, reach, x0: b.x - reach, y0: b.y - reach, x1: b.x + b.w + reach, y1: b.y + b.h + reach };
  }

  function touchesInk(ink, a, b) {
    if (Math.max(a[0], b[0]) < ink.x0 || Math.min(a[0], b[0]) > ink.x1 || Math.max(a[1], b[1]) < ink.y0 || Math.min(a[1], b[1]) > ink.y1) return false;
    const p = ink.pts;
    if (p.length === 1) return pointSeg(p[0][0], p[0][1], a[0], a[1], b[0], b[1]) <= ink.reach;
    for (let i = 1; i < p.length; i++) if (segDist(a, b, p[i - 1], p[i]) <= ink.reach) return true;
    return false;
  }

  function eraserG(p0) {
    const before = api.state, ops = [], tol = ERASER / api.view.z;
    let inks = Object.entries(api.elements).filter(([, el]) => isInk(el)).map(([id, el]) => inkOf(id, el, tol)).filter(Boolean);
    let last = [p0.x, p0.y];
    const eraseAt = (p) => {
      const at = [p.x, p.y], hit = inks.filter((ink) => touchesInk(ink, last, at));
      last = at;
      if (!hit.length) return;
      inks = inks.filter((ink) => !hit.includes(ink));
      const now = hit.map((ink) => ({ op: 'delete', coll: 'elements', id: ink.id }));
      ops.push(...now);
      api.edit(now);
    };
    eraseAt(p0);
    const done = () => api.commit(before, ops);
    return { move: eraseAt, end: done, cancel: done };
  }

  function endG(id, first) {
    return () => {
      const before = api.state, el = before.elements?.[id];
      if (!isObj(el) || !Array.isArray(el.points)) return {};
      const pts = el.points.slice();
      const i = first ? 0 : pts.length - 2, other = strokePoints(el)[first ? strokePoints(el).length - 1 : 0];
      let ops = null;
      return {
        move(p, e) {
          const [dx, dy] = snap(p.x - other[0], p.y - other[1], e.shiftKey);
          const next = pts.slice();
          next[i] = round1(other[0] + dx - num(el.x, 0));
          next[i + 1] = round1(other[1] + dy - num(el.y, 0));
          ops = [api.patchOp(id, { points: next })];
          api.drag(ops);
        },
        end() {
          api.flushDrag();
          if (ops) api.commit(before, ops);
        },
        cancel() {
          api.dropDrag();
          if (ops && isObj(api.elements[id])) api.edit([api.patchOp(id, { points: el.points })]);
        },
      };
    };
  }

  api.addHandles((ids, add) => {
    const el = ids.length === 1 ? api.elements[ids[0]] : null;
    if (!isObj(el) || el.type !== 'line' || el.locked) return;
    const p = strokePoints(el);
    if (p.length < 2 || p.length * 2 !== el.points.length) return;
    add(p[0][0], p[0][1], endG(ids[0], true), 'wb-line-end');
    add(p.at(-1)[0], p.at(-1)[1], endG(ids[0], false), 'wb-line-end');
  });

  api.addTool({ id: 'line', label: loc('Đường thẳng'), glyph: '╱', key: 'l', mobile: 'more', gesture: (p) => lineG(p, false) });
  api.addTool({ id: 'freearrow', label: loc('Mũi tên tự do'), glyph: '➚', key: 'a', mobile: 'more', gesture: (p) => lineG(p, true) });
  api.addTool({ id: 'pen', label: loc('Bút'), glyph: '✎', key: 'p', mobile: 'primary', gesture: (p) => penG(p, false) });
  api.addTool({ id: 'highlighter', label: loc('Bút dạ quang'), glyph: '▍', key: 'h', mobile: 'more', gesture: (p) => penG(p, true) });
  api.addTool({ id: 'eraser', label: loc('Tẩy'), glyph: '⌫', key: 'e', mobile: 'more', gesture: eraserG });

  const panel = h('div', 'wb-pen-opts'), painters = [];
  function choice(parent, label, isOn, fn) {
    const b = h('button', 'wb-pen-opt', parent);
    b.type = 'button';
    b.title = label;
    b.setAttribute('aria-label', label);
    b.addEventListener('click', () => {
      b.blur();
      const o = optsOf(api.tool);
      if (o) fn(o);
      paint(api.tool);
    });
    painters.push((o) => b.setAttribute('aria-pressed', String(isOn(o))));
    return b;
  }
  const widthsEl = h('span', 'wb-pen-ws', panel);
  for (const [w, label] of WIDTHS) {
    const b = choice(widthsEl, label, (o) => o.width === w, (o) => { o.width = w; });
    h('span', 'wb-pen-w', b).style.height = w + 'px';
  }
  h('span', 'wb-pen-sep', widthsEl);
  for (const [c, label] of Object.entries(COLORS)) {
    choice(panel, loc('Màu ') + label.toLowerCase(), (o) => o.color === c, (o) => { o.color = c; }).style.background = colorOf(c, 'stroke');
  }
  function paint(tool) {
    const o = optsOf(tool);
    if (!o) return false;
    widthsEl.hidden = !o.width;
    for (const p of painters) p(o);
    return true;
  }
  api.addPanel(panel, (ids, tool) => paint(tool));
});
