window.Whiteboard.register((api) => {
  const { h, s, num, str, isObj } = api;
  const ORDER = ['Lưu đồ', 'UML', 'BPMN', 'Kiến trúc & mạng', 'Tổ chức & mind map'];
  const MARK_INK = 'rgb(0 0 0 / .5)', FAINT = 'rgb(0 0 0 / .14)', LABEL_MAX = 200, LABEL_CHAR = 0.6;
  const BELOW = new Set(['bpmn.event-start', 'bpmn.event-intermediate', 'bpmn.event-end', 'bpmn.gateway-exclusive', 'bpmn.gateway-parallel',
    'bpmn.gateway-inclusive', 'bpmn.data-object', 'bpmn.data-store']);

  const inside = (pts, x, y) => {
    let hit = false;
    for (let i = 0, j = pts.length - 1; i < pts.length; j = i++) {
      const [xi, yi] = pts[i], [xj, yj] = pts[j];
      if (yi > y !== yj > y && x < ((xj - xi) * (y - yi)) / (yj - yi) + xi) hit = !hit;
    }
    return hit;
  };
  const inEllipse = (x, y, cx, cy, rx, ry) => rx > 0 && ry > 0 && ((x - cx) / rx) ** 2 + ((y - cy) / ry) ** 2 <= 1;
  const inOval = (x, y, w, h) => inEllipse(x, y, w / 2, h / 2, w / 2 - 1, h / 2 - 1);
  const inCapsule = (x, y, w, h) => {
    const r = Math.min(w, h) / 2;
    const cx = Math.min(Math.max(x, r), w - r), cy = Math.min(Math.max(y, r), h - r);
    return Math.hypot(x - cx, y - cy) <= r;
  };
  const pointsAttr = (pts) => pts.map((p) => p.join(',')).join(' ');
  const look = (el) => ({
    fill: el.hollow ? 'none' : api.colorOf(el.color, 'fill') || api.FILLS.green,
    stroke: api.colorOf(el.stroke, 'stroke') || (el.hollow ? api.STROKES.ink : FAINT),
  });
  const markInk = (el) => api.colorOf(el.stroke, 'stroke') || (el.hollow ? api.STROKES.ink : MARK_INK);

  function mark(svg, el, tag, attrs, width = 1.5, filled = false) {
    const m = s(tag, attrs, svg), ink = markInk(el);
    m.style.fill = filled ? ink : 'none';
    m.style.stroke = ink;
    m.setAttribute('stroke-width', width);
    return m;
  }

  function backPage(svg, el, attrs) {
    const p = s('path', attrs, svg), l = look(el);
    p.style.fill = l.fill;
    p.style.stroke = l.stroke;
    p.setAttribute('stroke-width', 1.5);
  }

  const diamond = (w, h) => [[w / 2, 1], [w - 1, h / 2], [w / 2, h - 1], [1, h / 2]];
  const POLYS = {
    'flow.decision': diamond,
    'flow.data': (w, h) => {
      const k = Math.min(w * 0.2, h * 0.6);
      return [[k, 1], [w - 1, 1], [w - k, h - 1], [1, h - 1]];
    },
    'flow.manual-input': (w, h) => [[1, h * 0.3], [w - 1, 1], [w - 1, h - 1], [1, h - 1]],
    'flow.preparation': (w, h) => {
      const q = Math.min(w / 5, h / 2);
      return [[q, 1], [w - q, 1], [w - 1, h / 2], [w - q, h - 1], [q, h - 1], [1, h / 2]];
    },
    'flow.offpage': (w, h) => [[1, 1], [w - 1, 1], [w - 1, h * 0.6], [w / 2, h - 1], [1, h * 0.6]],
    'bpmn.gateway-exclusive': diamond,
    'bpmn.gateway-parallel': diamond,
    'bpmn.gateway-inclusive': diamond,
    'bpmn.data-object': (w, h) => {
      const f = Math.min(w, h) * 0.25;
      return [[1, 1], [w - 1 - f, 1], [w - 1, 1 + f], [w - 1, h - 1], [1, h - 1]];
    },
  };

  const GATEWAY_MARKS = {
    'bpmn.gateway-exclusive': (svg, w, h, el) => {
      const r = Math.min(w, h) * 0.14;
      mark(svg, el, 'path', { d: `M${w / 2 - r},${h / 2 - r} L${w / 2 + r},${h / 2 + r} M${w / 2 + r},${h / 2 - r} L${w / 2 - r},${h / 2 + r}` }, 3);
    },
    'bpmn.gateway-parallel': (svg, w, h, el) => {
      const r = Math.min(w, h) * 0.2;
      mark(svg, el, 'path', { d: `M${w / 2},${h / 2 - r} V${h / 2 + r} M${w / 2 - r},${h / 2} H${w / 2 + r}` }, 3);
    },
    'bpmn.gateway-inclusive': (svg, w, h, el) => {
      const r = Math.max(Math.min(w, h) * 0.2, 0);
      mark(svg, el, 'circle', { cx: w / 2, cy: h / 2, r }, 2.5);
    },
    'bpmn.data-object': (svg, w, h, el) => {
      const f = Math.min(w, h) * 0.25;
      mark(svg, el, 'path', { d: `M${w - 1 - f},1 V${1 + f} H${w - 1}` });
    },
  };

  const below = (el, b) => {
    if (!str(el.text)) return b;
    const f = api.fontPx(el.size, 15), widths = str(el.text).split('\n').map((l) => l.length * f * LABEL_CHAR);
    const lines = widths.reduce((n, lw) => n + Math.max(1, Math.ceil(lw / LABEL_MAX)), 0);
    const w = Math.max(b.w, Math.min(LABEL_MAX, Math.max(...widths)));
    return { x: b.x + (b.w - w) / 2, y: b.y, w, h: b.h + 4 + lines * Math.ceil(f * 1.35) };
  };

  for (const [kind, poly] of Object.entries(POLYS)) {
    api.addShape(kind, {
      draw(svg, w, h, el) {
        const shp = s('polygon', { points: pointsAttr(poly(w, h)) }, svg);
        GATEWAY_MARKS[kind]?.(svg, w, h, el);
        return shp;
      },
      hit: (x, y, w, h) => inside(poly(w, h), x, y),
      inset: !BELOW.has(kind),
      outer: BELOW.has(kind) ? below : undefined,
    });
  }

  const rect = (svg, w, h, rx) => s('rect', { x: 1, y: 1, width: Math.max(w - 2, 0), height: Math.max(h - 2, 0), rx: Math.max(rx, 0) }, svg);
  const capsule = { draw: (svg, w, h) => rect(svg, w, h, Math.min(w, h) / 2), hit: inCapsule };
  const oval = (svg, w, h) => s('ellipse', { cx: w / 2, cy: h / 2, rx: Math.max(w / 2 - 1, 0), ry: Math.max(h / 2 - 1, 0) }, svg);
  const ovalMark = (svg, el, w, h, pad, width) => mark(svg, el, 'ellipse', { cx: w / 2, cy: h / 2, rx: Math.max(w / 2 - 1 - pad, 0), ry: Math.max(h / 2 - 1 - pad, 0) }, width);

  const cyl = (w, h) => {
    const rx = Math.max(w / 2 - 1, 0), ry = Math.max(Math.min(h / 6, 14), 0);
    return { rx, ry, top: 1 + ry, bot: h - 1 - ry };
  };
  const cylinder = (extra) => ({
    hit(x, y, w, h) {
      const { rx, ry, top, bot } = cyl(w, h);
      return (y >= top && y <= bot && x >= 1 && x <= w - 1) || inEllipse(x, y, w / 2, top, rx, ry) || inEllipse(x, y, w / 2, bot, rx, ry);
    },
    draw(svg, w, h, el) {
      const { rx, ry, top, bot } = cyl(w, h), arc = (x, y) => `A${rx},${ry} 0 0 1 ${x},${y}`;
      const shp = s('path', { d: `M1,${top} ${arc(w - 1, top)} L${w - 1},${bot} ${arc(1, bot)} Z M${w - 1},${top} ${arc(1, top)} Z` }, svg);
      if (extra) for (const k of [1, 2]) mark(svg, el, 'path', { d: `M1,${top + k * ry * 0.6} A${rx},${ry} 0 0 0 ${w - 1},${top + k * ry * 0.6}` });
      return shp;
    },
    inset: !extra,
  });

  const docPath = (w, h, dx = 0, dy = 0) => {
    const k = Math.min(h * 0.1, 10), b = h - 1 - k;
    return `M${1 + dx},${1 + dy} H${w - 1 + dx} V${b + dy} C${w * 0.7 + dx},${b - 2 * k + dy} ${w * 0.3 + dx},${b + 2 * k + dy} ${1 + dx},${b + dy} Z`;
  };

  const SHAPES = {
    'flow.terminator': capsule,
    'flow.process': { draw: (svg, w, h) => rect(svg, w, h, 2) },
    'flow.document': { draw: (svg, w, h) => s('path', { d: docPath(w, h) }, svg) },
    'flow.multi-document': {
      draw(svg, w, h, el) {
        const o = Math.min(w, h) * 0.06;
        backPage(svg, el, { d: docPath(w - 2 * o, h - 2 * o, 2 * o, 0) });
        backPage(svg, el, { d: docPath(w - 2 * o, h - 2 * o, o, o) });
        return s('path', { d: docPath(w - 2 * o, h - 2 * o, 0, 2 * o) }, svg);
      },
    },
    'flow.predefined': {
      draw(svg, w, h, el) {
        const shp = rect(svg, w, h, 2), k = Math.min(w * 0.1, 14);
        mark(svg, el, 'path', { d: `M${k},1 V${h - 1} M${w - k},1 V${h - 1}` });
        return shp;
      },
    },
    'flow.delay': {
      draw(svg, w, h) {
        const r = Math.min(h / 2, w / 2);
        return s('path', { d: `M1,1 H${w - r} A${Math.max(r - 1, 0)},${Math.max(h / 2 - 1, 0)} 0 0 1 ${w - r},${h - 1} H1 Z` }, svg);
      },
      hit(x, y, w, h) {
        const r = Math.min(h / 2, w / 2);
        return x <= w - r || inEllipse(x, y, w - r, h / 2, r - 1, h / 2 - 1);
      },
    },
    'flow.connector': { draw: oval, hit: inOval, inset: true },
    'flow.database': cylinder(false),
    'flow.stored-data': {
      draw(svg, w, h) {
        const k = Math.min(w * 0.15, 20);
        return s('path', { d: `M${k + 1},1 H${w - 1} Q${w - 1 - 2 * k},${h / 2} ${w - 1},${h - 1} H${k + 1} Q${1 - k},${h / 2} ${k + 1},1 Z` }, svg);
      },
      inset: true,
    },
    'bpmn.event-start': { draw: (svg, w, h, el) => { const o = oval(svg, w, h); ovalMark(svg, el, w, h, 0, 2); return o; }, hit: inOval },
    'bpmn.event-intermediate': {
      draw(svg, w, h, el) {
        const o = oval(svg, w, h);
        ovalMark(svg, el, w, h, 0, 1.5);
        ovalMark(svg, el, w, h, Math.min(w, h) * 0.08, 1.5);
        return o;
      },
      hit: inOval,
    },
    'bpmn.event-end': { draw: (svg, w, h, el) => { const o = oval(svg, w, h); ovalMark(svg, el, w, h, 1, 4); return o; }, hit: inOval },
    'bpmn.task': { draw: (svg, w, h) => rect(svg, w, h, Math.min(10, h / 4)) },
    'bpmn.subprocess': {
      draw(svg, w, h, el) {
        const shp = rect(svg, w, h, Math.min(10, h / 4)), q = Math.min(14, w / 4, h / 4), x = w / 2 - q / 2, y = h - 3 - q;
        mark(svg, el, 'rect', { x, y, width: q, height: q });
        mark(svg, el, 'path', { d: `M${w / 2},${y + 3} V${y + q - 3} M${x + 3},${y + q / 2} H${x + q - 3}` });
        return shp;
      },
    },
    'bpmn.data-store': cylinder(true),
    'org.card': { draw: (svg, w, h) => rect(svg, w, h, 8) },
    'mind.topic-central': { draw: oval, hit: inOval, inset: true },
    'mind.topic': capsule,
  };
  for (const [kind, k] of Object.entries(SHAPES)) api.addShape(kind, BELOW.has(kind) ? { ...k, outer: below } : k);

  const KIND_CLASS = { 'org.card': 'wb-org-card', 'mind.topic-central': 'wb-mind-central' };
  api.addDecorator((n, el) => {
    if (!isObj(el) || el.type !== 'shape') return;
    if (Object.hasOwn(KIND_CLASS, el.kind)) n.classList.add(KIND_CLASS[el.kind]);
    if (!BELOW.has(el.kind)) return;
    n.classList.add('wb-lib-below');
    for (const c of n.children) if (c.classList?.contains('wb-label')) c.style.color = 'var(--wb-ink)';
  });

  const cats = new Map(ORDER.map((c) => [c, []]));
  const shapeItem = (name, en, kind, w, h, color) => ({ name, en, el: { type: 'shape', kind, w, h, color } });
  function add(category, list) {
    const cat = str(category);
    if (!cat || !Array.isArray(list)) return;
    if (!cats.has(cat)) cats.set(cat, []);
    const ok = list.filter((it) => isObj(it) && str(it.name) && isObj(it.el));
    cats.get(cat).push(...ok.map((it) => ({ name: str(it.name), en: str(it.en), el: { type: 'shape', ...it.el } })));
    if (!panel.hidden) paintList();
  }

  const panel = h('div', 'wb-ui wb-lib', api.root);
  panel.hidden = true;
  panel.setAttribute('role', 'dialog');
  panel.setAttribute('aria-label', 'Thư viện hình');
  const top = h('div', 'wb-lib-top', panel);
  const search = h('input', 'wb-lib-search', top);
  search.type = 'search';
  search.placeholder = 'Tìm hình…';
  search.setAttribute('aria-label', 'Tìm hình');
  const close = h('button', 'wb-lib-close', top);
  close.type = 'button';
  close.textContent = '✕';
  close.setAttribute('aria-label', 'Đóng thư viện');
  const list = h('div', 'wb-lib-list', panel);
  const empty = h('div', 'wb-lib-empty', panel);
  empty.textContent = 'Không tìm thấy hình nào';
  empty.hidden = true;

  const fold = (t) => str(t).normalize('NFD').replace(/[\u0300-\u036f]/g, '').replace(/[đĐ]/g, 'd').toLowerCase();
  const sizeOf = (el) => [Math.max(num(el.w, 160), 1), Math.max(num(el.h, 80), 1)];
  const THUMB_W = 48, THUMB_H = 36;

  function thumb(el) {
    const box = h('div', 'wb-lib-thumb'), [w, hh] = sizeOf(el), k = Math.min(THUMB_W / w, THUMB_H / hh, 1);
    const n = api.drawEl({ ...el, x: 0, y: 0, w, h: hh, text: '' });
    n.style.transform = `translate(${(THUMB_W - w * k) / 2}px,${(THUMB_H - hh * k) / 2}px) scale(${k})`;
    box.append(n);
    return box;
  }

  function paintList() {
    const words = fold(search.value).split(/\s+/).filter(Boolean);
    list.replaceChildren();
    let shown = 0;
    for (const [cat, its] of cats) {
      const hits = its.filter((it) => {
        const hay = fold(`${it.name} ${it.en} ${it.el.kind || it.el.type} ${cat}`);
        return words.every((wd) => hay.includes(wd));
      });
      if (!hits.length) continue;
      const head = h('div', 'wb-lib-cat', list);
      head.textContent = cat;
      const grid = h('div', 'wb-lib-grid', list);
      for (const it of hits) grid.append(itemBtn(it));
      shown += hits.length;
    }
    empty.hidden = shown > 0;
  }

  function itemBtn(it) {
    const b = h('button', 'wb-lib-item');
    b.type = 'button';
    b.dataset.kind = str(it.el.kind) || str(it.el.type);
    b.title = it.name;
    b.setAttribute('aria-label', it.name);
    b.append(thumb(it.el));
    h('span', 'wb-lib-name', b).textContent = it.name;
    let dragged = false;
    b.addEventListener('click', () => {
      b.blur();
      if (dragged) dragged = false;
      else place(it.el, centre());
    });
    b.addEventListener('pointerdown', (e) => {
      if (!api.canEdit() || e.button > 0) return;
      b.releasePointerCapture?.(e.pointerId);
      dragged = false;
      dragFrom(it.el, e, () => { dragged = true; });
    });
    return b;
  }

  function centre() {
    const r = api.root.getBoundingClientRect();
    return api.toBoard(r.left + api.root.clientWidth / 2, r.top + api.root.clientHeight / 2);
  }

  const at = (el, p) => {
    const [w, hh] = sizeOf(el);
    return { ...el, x: Math.round(p.x - w / 2), y: Math.round(p.y - hh / 2) };
  };

  const BACK = new Set(['lanes', 'frame', 'container']);
  function place(el, p) {
    if (!api.canEdit()) return;
    const before = api.state, { id, ops } = api.create(at(el, p), BACK.has(el.type));
    api.commit(before, ops);
    api.setTool('select');
    api.select([id]);
  }

  const SLOP = 4;
  let dragging = null;
  function dragFrom(el, e0, onDrag) {
    dragging = { el, e0, onDrag, moved: false };
  }
  const own = (e) => dragging && e.pointerId === dragging.e0.pointerId;
  const stopDrag = () => {
    dragging = null;
    api.tmp();
  };
  document.addEventListener('pointermove', (e) => {
    if (!own(e)) return;
    const d = dragging;
    if (!d.moved && Math.hypot(e.clientX - d.e0.clientX, e.clientY - d.e0.clientY) < SLOP) return;
    d.moved = true;
    d.onDrag();
    api.tmp(api.drawEl(at(d.el, api.toBoard(e.clientX, e.clientY))));
  });
  document.addEventListener('pointerup', (e) => {
    if (!own(e)) return;
    const d = dragging;
    stopDrag();
    if (d.moved && !panel.contains(e.target)) place(d.el, api.toBoard(e.clientX, e.clientY));
  });
  document.addEventListener('pointercancel', (e) => { if (own(e)) stopDrag(); });

  function setOpen(open) {
    panel.hidden = !open;
    btn.setAttribute('aria-expanded', String(open));
    if (!open) return;
    paintList();
    if (matchMedia('(pointer: fine)').matches) search.focus();
  }

  const btn = api.addTool({ id: 'library', label: 'Thư viện', glyph: '▦', gesture: () => ({}) });
  btn.setAttribute('aria-haspopup', 'dialog');
  btn.setAttribute('aria-expanded', 'false');
  api.on('tool', (t) => {
    if (t !== 'library') return;
    setOpen(api.canEdit() && panel.hidden);
    api.setTool('select');
  });
  api.on('hello', ({ final }) => { if (final || !api.canEdit()) setOpen(false); });
  search.addEventListener('input', paintList);
  close.addEventListener('click', () => {
    close.blur();
    setOpen(false);
  });
  search.addEventListener('keydown', (e) => {
    if (e.key !== 'Escape') return;
    e.stopPropagation();
    setOpen(false);
  });
  api.addKey((e) => {
    if (panel.hidden || e.key !== 'Escape') return false;
    setOpen(false);
    return true;
  });

  api.library = { add };
  const queued = (api.libraryQueue || []).splice(0);
  api.libraryQueue = Object.assign([], { push: (...pairs) => pairs.forEach((p) => Array.isArray(p) && add(p[0], p[1])) });
  add('Lưu đồ', [
    shapeItem('Bắt đầu / Kết thúc', 'terminator start end', 'flow.terminator', 140, 56, 'green'),
    shapeItem('Xử lý', 'process', 'flow.process', 140, 70, 'blue'),
    shapeItem('Quyết định', 'decision', 'flow.decision', 140, 100, 'yellow'),
    shapeItem('Dữ liệu (vào/ra)', 'data input output', 'flow.data', 150, 70, 'purple'),
    shapeItem('Tài liệu', 'document', 'flow.document', 140, 80, 'white'),
    shapeItem('Nhiều tài liệu', 'multi-document', 'flow.multi-document', 150, 90, 'white'),
    shapeItem('Xử lý định sẵn', 'predefined process subroutine', 'flow.predefined', 150, 70, 'blue'),
    shapeItem('Nhập thủ công', 'manual input', 'flow.manual-input', 140, 70, 'peach'),
    shapeItem('Chuẩn bị', 'preparation', 'flow.preparation', 150, 70, 'peach'),
    shapeItem('Trì hoãn', 'delay', 'flow.delay', 130, 70, 'pink'),
    shapeItem('Điểm nối', 'connector', 'flow.connector', 50, 50, 'white'),
    shapeItem('Nối sang trang', 'off-page connector', 'flow.offpage', 60, 70, 'white'),
    shapeItem('Cơ sở dữ liệu', 'database', 'flow.database', 100, 110, 'blue'),
    shapeItem('Dữ liệu lưu trữ', 'stored data', 'flow.stored-data', 140, 70, 'green'),
  ]);
  add('BPMN', [
    shapeItem('Sự kiện bắt đầu', 'start event', 'bpmn.event-start', 48, 48, 'green'),
    shapeItem('Sự kiện trung gian', 'intermediate event', 'bpmn.event-intermediate', 48, 48, 'yellow'),
    shapeItem('Sự kiện kết thúc', 'end event', 'bpmn.event-end', 48, 48, 'pink'),
    shapeItem('Tác vụ', 'task activity', 'bpmn.task', 140, 80, 'white'),
    shapeItem('Quy trình con', 'sub-process subprocess', 'bpmn.subprocess', 150, 90, 'white'),
    shapeItem('Cổng loại trừ', 'exclusive gateway xor', 'bpmn.gateway-exclusive', 60, 60, 'yellow'),
    shapeItem('Cổng song song', 'parallel gateway and', 'bpmn.gateway-parallel', 60, 60, 'yellow'),
    shapeItem('Cổng bao hàm', 'inclusive gateway or', 'bpmn.gateway-inclusive', 60, 60, 'yellow'),
    shapeItem('Đối tượng dữ liệu', 'data object', 'bpmn.data-object', 50, 66, 'white'),
    shapeItem('Kho dữ liệu', 'data store', 'bpmn.data-store', 70, 66, 'white'),
  ]);
  add('Tổ chức & mind map', [
    shapeItem('Thẻ nhân sự', 'org chart card person name role', 'org.card', 180, 70, 'white'),
    shapeItem('Chủ đề trung tâm', 'mind map central topic', 'mind.topic-central', 200, 100, 'yellow'),
    shapeItem('Chủ đề nhánh', 'mind map branch topic', 'mind.topic', 140, 44, 'blue'),
  ]);
  api.libraryQueue.push(...queued);

  const FAMILY = { 'org.card': 'org', 'mind.topic-central': 'mind', 'mind.topic': 'mind' };
  const RULES = {
    mind: { kind: 'mind.topic', size: [140, 44], gap: [60, 16], sides: ['right', 'left'] },
    org: { kind: 'org.card', gap: [24, 60], sides: ['bottom', 'top'] },
  };
  const familyOf = (el) => (isObj(el) && el.type === 'shape' && Object.hasOwn(FAMILY, el.kind) ? FAMILY[el.kind] : undefined);

  function kids(els, pid, fam) {
    return Object.entries(els)
      .filter(([, a]) => isObj(a) && a.type === 'arrow' && a.from === pid && familyOf(els[a.to]) === fam)
      .map(([, a]) => api.box(a.to)).filter(Boolean);
  }

  function childSpot(els, pid, fam, size) {
    const p = api.box(pid), ks = kids(els, pid, fam), [cw, ch] = size, [gx, gy] = RULES[fam].gap;
    if (fam === 'mind') {
      const x = p.x + p.w + gx;
      return ks.length ? { x, y: Math.max(...ks.map((k) => k.y + k.h)) + gy } : { x, y: p.y + p.h / 2 - ch / 2 };
    }
    const y = p.y + p.h + gy;
    return ks.length ? { x: Math.max(...ks.map((k) => k.x + k.w)) + gx, y } : { x: p.x + p.w / 2 - cw / 2, y };
  }

  function parentOf(els, id, fam) {
    const a = Object.values(els).find((v) => isObj(v) && v.type === 'arrow' && v.to === id && typeof v.from === 'string' && familyOf(els[v.from]) === fam);
    return a?.from;
  }

  function grow(id, sibling) {
    const els = api.elements, el = els[id], fam = familyOf(el), rule = RULES[fam];
    const size = rule.size || [num(el.w, 180), num(el.h, 70)];
    const pid = sibling ? parentOf(els, id, fam) : id;
    const b = api.box(id);
    const spot = pid ? childSpot(els, pid, fam, size)
      : fam === 'mind' ? { x: b.x, y: b.y + b.h + rule.gap[1] } : { x: b.x + b.w + rule.gap[0], y: b.y };
    const child = { type: 'shape', kind: rule.kind, x: Math.round(spot.x), y: Math.round(spot.y), w: size[0], h: size[1] };
    if (el.color) child.color = el.color;
    const before = api.state, cid = api.newId(), ops = [{ op: 'set', coll: 'elements', id: cid, data: child }];
    const front = [cid];
    if (pid) {
      const aid = api.newId();
      ops.push({ op: 'set', coll: 'elements', id: aid, data: { type: 'arrow', from: pid, to: cid, fromSide: rule.sides[0], toSide: rule.sides[1], headEnd: 'none' } });
      front.unshift(aid);
    }
    ops.push(api.orderOp(front));
    api.edit(ops);
    api.select([cid]);
    api.startEdit(cid, before, ops);
  }

  api.addKey((e) => {
    if ((e.key !== 'Tab' && e.key !== 'Enter') || e.shiftKey || e.altKey || e.ctrlKey || e.metaKey || e.isComposing) return false;
    if (!api.canEdit() || api.editing || api.tool !== 'select' || e.target?.closest?.('.wb-ui')) return false;
    const sel = api.selection;
    if (sel.length !== 1 || !familyOf(api.elements[sel[0]]) || api.elements[sel[0]].locked) return false;
    grow(sel[0], e.key === 'Enter');
    return true;
  });
});
