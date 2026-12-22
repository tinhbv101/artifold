window.Whiteboard.register((api) => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const KINDS = [
    ['rect', loc('Chữ nhật')], ['rounded', loc('Bo góc')], ['ellipse', 'Elip'], ['diamond', loc('Hình thoi')], ['pill', loc('Viên thuốc')],
    ['triangle', loc('Tam giác')], ['hexagon', loc('Lục giác')], ['star', loc('Ngôi sao')], ['parallelogram', loc('Hình bình hành')],
    ['cylinder', loc('Hình trụ')], ['cloud', loc('Đám mây')], ['callout', loc('Khung thoại')],
  ];
  const DEFAULT_W = 160, DEFAULT_H = 80, MIN_DRAG = 20, CALLOUT_BODY = 0.78;

  const POLYGONS = {
    triangle: (w, h) => [[w / 2, 1], [w - 1, h - 1], [1, h - 1]],
    hexagon: (w, h) => {
      const q = Math.min(w / 4, h / 2);
      return [[q, 1], [w - q, 1], [w - 1, h / 2], [w - q, h - 1], [q, h - 1], [1, h / 2]];
    },
    parallelogram: (w, h) => {
      const k = Math.min(w * 0.2, h * 0.6);
      return [[k, 1], [w - 1, 1], [w - k, h - 1], [1, h - 1]];
    },
    star: (w, h) => {
      const rx = Math.max(w / 2 - 1, 0), ry = Math.max(h / 2 - 1, 0);
      return Array.from({ length: 10 }, (_, i) => {
        const a = -Math.PI / 2 + (i * Math.PI) / 5, r = i % 2 ? 0.4 : 1;
        return [w / 2 + rx * r * Math.cos(a), h / 2 + ry * r * Math.sin(a)];
      });
    },
  };

  function inside(pts, x, y) {
    let hit = false;
    for (let i = 0, j = pts.length - 1; i < pts.length; j = i++) {
      const [xi, yi] = pts[i], [xj, yj] = pts[j];
      if (yi > y !== yj > y && x < ((xj - xi) * (y - yi)) / (yj - yi) + xi) hit = !hit;
    }
    return hit;
  }

  const pointsAttr = (pts) => pts.map((p) => p.join(',')).join(' ');

  for (const [kind, poly] of Object.entries(POLYGONS)) {
    api.addShape(kind, {
      draw: (svg, w, h) => api.s('polygon', { points: pointsAttr(poly(w, h)) }, svg),
      hit: (x, y, w, h) => inside(poly(w, h), x, y),
      inset: true,
    });
  }

  const cylinder = (w, h) => {
    const rx = Math.max(w / 2 - 1, 0), ry = Math.max(Math.min(h / 6, 14), 0);
    return { rx, ry, top: 1 + ry, bot: h - 1 - ry };
  };
  const inEllipse = (x, y, cx, cy, rx, ry) => rx > 0 && ry > 0 && ((x - cx) / rx) ** 2 + ((y - cy) / ry) ** 2 <= 1;

  api.addShape('cylinder', {
    hit(x, y, w, h) {
      const { rx, ry, top, bot } = cylinder(w, h);
      return (y >= top && y <= bot) || inEllipse(x, y, w / 2, top, rx, ry) || inEllipse(x, y, w / 2, bot, rx, ry);
    },
    draw(svg, w, h) {
      const { rx, ry, top, bot } = cylinder(w, h);
      const arc = (sweep, x, y) => `A${rx},${ry} 0 0 ${sweep} ${x},${y}`;
      const d = `M1,${top} ${arc(1, w - 1, top)} L${w - 1},${bot} ${arc(1, 1, bot)} Z M${w - 1},${top} ${arc(1, 1, top)} Z`;
      return api.s('path', { d }, svg);
    },
    inset: true,
  });

  api.addShape('cloud', {
    draw(svg, w, h) {
      const P = (fx, fy) => `${1 + fx * (w - 2)},${1 + fy * (h - 2)}`;
      const d = `M${P(0.22, 0.96)} C${P(0.04, 0.96)} ${P(0, 0.64)} ${P(0.14, 0.58)} C${P(0.02, 0.36)} ${P(0.2, 0.14)} ${P(0.36, 0.24)}`
        + ` C${P(0.42, 0)} ${P(0.68, 0)} ${P(0.7, 0.2)} C${P(0.84, 0.06)} ${P(1, 0.26)} ${P(0.92, 0.46)}`
        + ` C${P(1, 0.56)} ${P(1, 0.96)} ${P(0.8, 0.96)} Z`;
      return api.s('path', { d }, svg);
    },
    inset: true,
  });

  api.addShape('callout', {
    draw(svg, w, h) {
      const b = h * CALLOUT_BODY, r = Math.max(Math.min(10, b / 4, w / 4), 0);
      const d = `M${1 + r},1 H${w - 1 - r} Q${w - 1},1 ${w - 1},${1 + r} V${b - r} Q${w - 1},${b} ${w - 1 - r},${b}`
        + ` H${w * 0.4} L${w * 0.2},${h - 1} L${w * 0.26},${b} H${1 + r} Q1,${b} 1,${b - r} V${1 + r} Q1,1 ${1 + r},1 Z`;
      return api.s('path', { d }, svg);
    },
  });

  api.addDecorator((n, el) => {
    if (!api.isObj(el) || el.type !== 'shape' || el.kind !== 'callout') return;
    for (const c of n.children) if (c.classList?.contains('wb-label')) c.classList.add('wb-callout-label');
  });

  let kind = 'rounded';

  function rectFrom(p0, p, square) {
    let dx = p.x - p0.x, dy = p.y - p0.y;
    if (square) {
      const side = Math.max(Math.abs(dx), Math.abs(dy));
      dx = (dx < 0 ? -1 : 1) * side;
      dy = (dy < 0 ? -1 : 1) * side;
    }
    return { x: Math.min(p0.x, p0.x + dx), y: Math.min(p0.y, p0.y + dy), w: Math.abs(dx), h: Math.abs(dy) };
  }

  function shapeAt(r) {
    return { type: 'shape', kind, color: 'green', x: Math.round(r.x), y: Math.round(r.y), w: Math.round(r.w), h: Math.round(r.h) };
  }

  const btn = api.addTool({
    id: 'block', label: loc('Hình'), glyph: '◇', key: 'r', mobile: 'primary',
    gesture(p0) {
      let last = null;
      return {
        move(p, e) {
          last = rectFrom(p0, p, e.shiftKey);
          api.tmp(api.drawEl(shapeAt(last)));
        },
        end(moved) {
          api.tmp();
          const big = moved && last && last.w >= MIN_DRAG && last.h >= MIN_DRAG;
          const r = big ? last : { x: p0.x - DEFAULT_W / 2, y: p0.y - DEFAULT_H / 2, w: DEFAULT_W, h: DEFAULT_H };
          const before = api.state, { id, ops } = api.create(shapeAt(r));
          api.commit(before, ops);
          api.setTool('select');
          api.select([id]);
        },
        cancel() { api.tmp(); },
      };
    },
  });

  const icon = (k) => api.drawEl({ type: 'shape', kind: k, x: 0, y: 0, w: 26, h: 18, hollow: true });
  const pop = api.h('div', 'wb-ui wb-shape-pick', api.root);
  pop.hidden = true;
  pop.setAttribute('role', 'group');
  pop.setAttribute('aria-label', loc('Chọn hình'));
  btn.setAttribute('aria-haspopup', 'true');
  btn.setAttribute('aria-expanded', 'false');

  const choices = KINDS.map(([k, label]) => {
    const b = api.h('button', '', pop);
    b.type = 'button';
    b.dataset.kind = k;
    b.title = label;
    b.setAttribute('aria-label', label);
    b.append(icon(k));
    b.addEventListener('click', () => {
      b.blur();
      pick(k);
    });
    return b;
  });

  function paintKind() {
    btn.replaceChildren(icon(kind));
    for (const b of choices) b.setAttribute('aria-pressed', String(b.dataset.kind === kind));
  }

  function setOpen(open) {
    pop.hidden = !open;
    btn.setAttribute('aria-expanded', String(open));
    if (open) api.openSheet(pop, () => setOpen(false));
    else api.closeSheet(pop);
  }

  function pick(k) {
    kind = k;
    paintKind();
    api.setTool('block');
    setOpen(false);
  }

  paintKind();
  btn.addEventListener('click', () => {
    btn.blur();
    api.setTool('block');
    setOpen(pop.hidden);
  });
  api.on('tool', (t) => { if (t !== 'block') setOpen(false); });
  api.on('hello', () => { if (!api.canEdit()) setOpen(false); });
  api.addKey((e) => {
    if (pop.hidden || e.key !== 'Escape') return false;
    setOpen(false);
    return true;
  });
  document.addEventListener('pointerdown', (e) => {
    if (!pop.hidden && !pop.contains(e.target) && !btn.contains(e.target)) setOpen(false);
  });
});
