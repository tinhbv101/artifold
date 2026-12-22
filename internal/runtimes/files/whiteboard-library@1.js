window.Whiteboard.register((api) => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const { h, s, num, str, isObj } = api;
  const TEAM = loc('Của nhóm'), TEAM_TTL_MS = 60000;
  const ORDER = [TEAM, loc('Lưu đồ'), 'UML', 'BPMN', loc('Kiến trúc & mạng'), loc('Tổ chức & mind map')];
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
    stroke: (el.hollow ? api.onPaper(el.stroke) : api.colorOf(el.stroke, 'stroke')) || (el.hollow ? api.STROKES.ink : FAINT),
  });
  const markInk = (el) => (el.hollow ? api.onPaper(el.stroke) : api.colorOf(el.stroke, 'stroke')) || (el.hollow ? api.STROKES.ink : MARK_INK);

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
  panel.setAttribute('aria-label', loc('Thư viện hình'));
  const top = h('div', 'wb-lib-top', panel);
  const search = h('input', 'wb-lib-search', top);
  search.type = 'search';
  search.placeholder = loc('Tìm hình…');
  search.setAttribute('aria-label', loc('Tìm hình'));
  const close = h('button', 'wb-lib-close', top);
  close.type = 'button';
  close.textContent = '✕';
  close.setAttribute('aria-label', loc('Đóng thư viện'));
  const saveBtn = h('button', 'wb-lib-save', panel);
  saveBtn.type = 'button';
  saveBtn.textContent = loc('Lưu vào thư viện nhóm');
  saveBtn.setAttribute('aria-label', loc('Lưu vào thư viện nhóm'));
  const dialog = h('div', 'wb-lib-dialog', panel);
  dialog.hidden = true;
  dialog.setAttribute('role', 'group');
  dialog.setAttribute('aria-label', loc('Đặt tên mục thư viện'));
  const nameIn = h('input', 'wb-lib-search', dialog);
  nameIn.maxLength = 100;
  nameIn.placeholder = loc('Tên mục…');
  nameIn.setAttribute('aria-label', loc('Tên mục'));
  const okBtn = h('button', 'wb-lib-ok', dialog);
  okBtn.type = 'button';
  okBtn.textContent = loc('Lưu');
  okBtn.setAttribute('aria-label', loc('Lưu mục'));
  const cancelBtn = h('button', 'wb-lib-ok', dialog);
  cancelBtn.type = 'button';
  cancelBtn.textContent = loc('Huỷ');
  cancelBtn.setAttribute('aria-label', loc('Huỷ lưu mục'));
  const list = h('div', 'wb-lib-list', panel);
  const empty = h('div', 'wb-lib-empty', panel);
  empty.textContent = loc('Không tìm thấy hình nào');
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
        const hay = fold(`${it.name} ${it.en} ${it.el?.kind || it.el?.type || ''} ${cat}`);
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
    b.dataset.kind = it.team ? '' : str(it.el.kind) || str(it.el.type);
    b.title = it.team ? `${it.name} · ${it.en}` : it.name;
    b.setAttribute('aria-label', it.name);
    b.append(it.team ? groupThumb(it.team.preview) : thumb(it.el));
    h('span', 'wb-lib-name', b).textContent = it.name;
    let dragged = false;
    b.addEventListener('click', () => {
      b.blur();
      if (dragged) dragged = false;
      else placeItem(it, tapPoint());
    });
    b.addEventListener('contextmenu', (e) => e.preventDefault());
    b.addEventListener('pointerdown', (e) => {
      if (!api.canEdit() || e.button > 0) return;
      b.releasePointerCapture?.(e.pointerId);
      dragged = false;
      if (it.team) fullTeam(it.team);
      dragFrom(it, e, () => { dragged = true; });
    });
    if (!it.team?.can_delete) return b;
    const cell = h('div', 'wb-lib-cell'), del = h('button', 'wb-lib-del');
    cell.append(b, del);
    del.type = 'button';
    del.textContent = '✕';
    del.title = loc('Xoá khỏi thư viện nhóm');
    del.setAttribute('aria-label', loc(`Xoá "{0}" khỏi thư viện nhóm`, it.name));
    del.addEventListener('click', () => {
      del.blur();
      removeTeam(it);
    });
    return cell;
  }

  const wb = window.__wb;
  const dataBox = (d) => ({ x: num(d.x, 0), y: num(d.y, 0), w: num(d.w, 160), h: num(d.h, 80) });
  function extent(elements) {
    let w = 1, hh = 1;
    for (const { data } of elements) {
      if (data.type === 'arrow') continue;
      const b = dataBox(data);
      w = Math.max(w, b.x + b.w);
      hh = Math.max(hh, b.y + b.h);
    }
    return [w, hh];
  }

  function flat(elements) {
    const by = new Map(elements.map((e) => [e.id, e.data]));
    const end = (v) => {
      if (!by.has(v)) return v;
      const b = dataBox(by.get(v));
      return [b.x + b.w / 2, b.y + b.h / 2];
    };
    return elements.map(({ data }) => (data.type === 'arrow' ? { ...data, from: end(data.from), to: end(data.to) } : data));
  }

  function groupThumb(elements) {
    const box = h('div', 'wb-lib-thumb'), g = h('div', 'wb-lib-group', box), [w, hh] = extent(elements);
    const k = Math.min(THUMB_W / w, THUMB_H / hh, 1);
    g.style.transform = `translate(${(THUMB_W - w * k) / 2}px,${(THUMB_H - hh * k) / 2}px) scale(${k})`;
    for (const el of flat(elements)) g.append(api.drawEl(el));
    return box;
  }

  function teamAt(elements, p) {
    const [w, hh] = extent(elements), dx = Math.round(p.x - w / 2), dy = Math.round(p.y - hh / 2);
    return elements.map(({ id, data }) => ({ id, data: { ...data, ...wb.shifted(data, dx, dy) } }));
  }

  const teamFull = new Map(), teamWait = new Map();
  async function fetchTeam(team) {
    const body = await ask(`library/item?id=${encodeURIComponent(team.id)}`, undefined, loc('Không tải được mục thư viện'));
    teamWait.delete(team.id);
    if (!body || !validTeam({ name: team.name, elements: body.elements })) return null;
    teamFull.set(team.id, body.elements);
    return body.elements;
  }
  function fullTeam(team) {
    if (teamFull.has(team.id)) return Promise.resolve(teamFull.get(team.id));
    if (!teamWait.has(team.id)) teamWait.set(team.id, fetchTeam(team));
    return teamWait.get(team.id);
  }

  async function insertTeam(team, p) {
    const elements = await fullTeam(team);
    if (!elements || !api.canEdit()) return;
    const moved = teamAt(elements, p), els = Object.fromEntries(moved.map((e) => [e.id, e.data]));
    const copies = wb.dupEls(els, moved.map((e) => e.id), api.newId, 0);
    if (!copies.length) return;
    const before = api.state, ops = copies.map(([id, data]) => ({ op: 'set', coll: 'elements', id, data }));
    const layer = (back) => copies.filter(([, c]) => BACK.has(c.type) === back).map(([id]) => id);
    api.edit([...ops, api.orderOp(layer(false), layer(true))]);
    api.commit(before, ops);
    api.setTool('select');
    api.select(copies.map(([id]) => id));
  }

  const placeItem = (it, p) => (it.team ? api.canEdit() && insertTeam(it.team, p) : place(it.el, p));
  const ghost = (it, p) => (it.team ? flat(teamAt(teamFull.get(it.team.id) || it.team.preview, p)).map((el) => api.drawEl(el)) : [api.drawEl(at(it.el, p))]);

  const validEls = (list) => Array.isArray(list) && list.length > 0 && list.every((e) => isObj(e) && typeof e.id === 'string' && isObj(e.data));
  const validTeam = (it) => isObj(it) && str(it.name) && validEls(it.elements);
  const validItem = (it) => isObj(it) && str(it.name) && validEls(it.preview);
  function setTeam(items) {
    cats.set(TEAM, (Array.isArray(items) ? items : []).filter(validItem).map((it) => ({ name: str(it.name), en: str(it.author), team: it })));
    if (!panel.hidden) paintList();
  }

  async function ask(path, init, failed) {
    const r = api.liveFetch(path, init);
    if (!r) return null;
    try {
      const res = await r, body = await res.json().catch(() => ({}));
      if (res.ok) return body;
      api.toast(str(body?.error) || failed);
    } catch {
      api.toast(failed);
    }
    return null;
  }

  let teamLoads = 0, teamAt0 = -Infinity;
  async function loadTeam(force) {
    if (!force && Date.now() - teamAt0 < TEAM_TTL_MS) return;
    const n = ++teamLoads;
    teamAt0 = Date.now();
    const body = await ask('library', undefined, loc('Không tải được thư viện nhóm'));
    if (!body) teamAt0 = -Infinity;
    if (body && n === teamLoads) setTeam(body.items);
  }

  async function removeTeam(it) {
    if (!await ask('library/delete', { method: 'POST', body: JSON.stringify({ id: it.team.id }) }, loc('Không xoá được, hãy thử lại'))) return;
    cats.set(TEAM, cats.get(TEAM).filter((x) => x !== it));
    paintList();
  }

  function selectionPayload() {
    const els = api.elements, sel = new Set(api.selection.filter((id) => isObj(els[id])));
    const inside = (v) => typeof v !== 'string' || sel.has(v);
    const order = api.state.meta?.board?.order, rank = new Map((Array.isArray(order) ? order : []).map((id, i) => [id, i]));
    const ids = [...sel].filter((id) => els[id].type !== 'arrow' || (inside(els[id].from) && inside(els[id].to)))
      .sort((a, b) => (rank.get(a) ?? 1e9) - (rank.get(b) ?? 1e9));
    const boxes = ids.map((id) => api.box(id)).filter(Boolean);
    if (!boxes.length) return [];
    const x0 = Math.floor(Math.min(...boxes.map((b) => b.x))), y0 = Math.floor(Math.min(...boxes.map((b) => b.y)));
    return ids.map((id) => ({ id, data: { ...els[id], ...wb.shifted(els[id], -x0, -y0) } }));
  }

  function showDialog(open) {
    dialog.hidden = !open;
    saveBtn.hidden = open;
    if (!open) return;
    nameIn.value = '';
    nameIn.focus();
  }

  async function saveSelection() {
    const name = str(nameIn.value).trim(), elements = selectionPayload();
    if (!name) return api.toast(loc('Hãy đặt tên cho mục'));
    if (!elements.length) return showDialog(false);
    showDialog(false);
    const body = { name, elements };
    if (!await ask('library', { method: 'POST', body: JSON.stringify(body) }, loc('Không lưu được, hãy thử lại'))) return;
    api.toast(loc('Đã lưu vào thư viện nhóm'));
    loadTeam(true);
  }

  const paintSave = () => { saveBtn.disabled = !api.selection.length; };
  api.on('select', paintSave);
  saveBtn.addEventListener('click', () => {
    saveBtn.blur();
    showDialog(true);
  });
  okBtn.addEventListener('click', () => {
    okBtn.blur();
    saveSelection();
  });
  cancelBtn.addEventListener('click', () => {
    cancelBtn.blur();
    showDialog(false);
  });
  nameIn.addEventListener('keydown', (e) => {
    if (e.key === 'Enter') saveSelection();
    if (e.key !== 'Escape') return;
    e.stopPropagation();
    showDialog(false);
  });

  function tapPoint() {
    const free = panel.getBoundingClientRect().top - api.root.getBoundingClientRect().top;
    if (api.isPhone() && !panel.hidden && free < MIN_FREE_PX) setOpen(false);
    return centre();
  }
  function centre() {
    const r = api.root.getBoundingClientRect(), bottom = r.top + api.root.clientHeight;
    const free = api.isPhone() && !panel.hidden ? Math.min(panel.getBoundingClientRect().top, bottom) : bottom;
    return api.toBoard(r.left + api.root.clientWidth / 2, (r.top + free) / 2);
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

  const SLOP = 4, TOUCH_SLOP = 10, HOLD_MS = 450, MIN_FREE_PX = 120;
  let dragging = null;
  function dragFrom(it, e0, onDrag) {
    const touch = e0.pointerType === 'touch';
    const d = { it, e0, onDrag, moved: false, touch, held: false, y: e0.clientY };
    if (touch) d.timer = setTimeout(() => { d.held = true; }, HOLD_MS);
    dragging = d;
  }
  const own = (e) => dragging && e.pointerId === dragging.e0.pointerId;
  const stopDrag = () => {
    clearTimeout(dragging?.timer);
    dragging = null;
    api.tmp();
  };
  const inPanel = (e) => {
    const r = panel.getBoundingClientRect();
    return e.clientX >= r.left && e.clientX <= r.right && e.clientY >= r.top && e.clientY <= r.bottom;
  };
  document.addEventListener('pointermove', (e) => {
    if (!own(e)) return;
    const d = dragging;
    if (!d.moved && !d.held && Math.hypot(e.clientX - d.e0.clientX, e.clientY - d.e0.clientY) < (d.touch ? TOUCH_SLOP : SLOP)) return;
    if (!d.moved) {
      d.moved = true;
      clearTimeout(d.timer);
      d.onDrag();
    }
    if (d.touch && !d.held && inPanel(e)) {
      list.scrollTop += d.y - e.clientY;
      d.y = e.clientY;
      return;
    }
    d.held = d.touch;
    api.tmp(...ghost(d.it, api.toBoard(e.clientX, e.clientY)));
  });
  document.addEventListener('pointerup', (e) => {
    if (!own(e)) return;
    const d = dragging;
    stopDrag();
    const out = d.touch ? !inPanel(e) : !panel.contains(e.target);
    if (d.moved && out) placeItem(d.it, api.toBoard(e.clientX, e.clientY));
  });
  document.addEventListener('pointercancel', (e) => { if (own(e)) stopDrag(); });

  function setOpen(open) {
    panel.hidden = !open;
    btn.setAttribute('aria-expanded', String(open));
    if (!open) {
      api.closeSheet(panel);
      return showDialog(false);
    }
    api.openSheet(panel, () => setOpen(false));
    paintSave();
    paintList();
    loadTeam();
    if (matchMedia('(pointer: fine)').matches) search.focus();
  }

  const btn = api.addTool({ id: 'library', label: loc('Thư viện'), glyph: '▦', mobile: 'primary', gesture: () => ({}) });
  api.sheetGrip(panel, () => setOpen(false));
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
  add(loc('Lưu đồ'), [
    shapeItem(loc('Bắt đầu / Kết thúc'), 'terminator start end', 'flow.terminator', 140, 56, 'green'),
    shapeItem(loc('Xử lý'), 'process', 'flow.process', 140, 70, 'blue'),
    shapeItem(loc('Quyết định'), 'decision', 'flow.decision', 140, 100, 'yellow'),
    shapeItem(loc('Dữ liệu (vào/ra)'), 'data input output', 'flow.data', 150, 70, 'purple'),
    shapeItem(loc('Tài liệu'), 'document', 'flow.document', 140, 80, 'white'),
    shapeItem(loc('Nhiều tài liệu'), 'multi-document', 'flow.multi-document', 150, 90, 'white'),
    shapeItem(loc('Xử lý định sẵn'), 'predefined process subroutine', 'flow.predefined', 150, 70, 'blue'),
    shapeItem(loc('Nhập thủ công'), 'manual input', 'flow.manual-input', 140, 70, 'peach'),
    shapeItem(loc('Chuẩn bị'), 'preparation', 'flow.preparation', 150, 70, 'peach'),
    shapeItem(loc('Trì hoãn'), 'delay', 'flow.delay', 130, 70, 'pink'),
    shapeItem(loc('Điểm nối'), 'connector', 'flow.connector', 50, 50, 'white'),
    shapeItem(loc('Nối sang trang'), 'off-page connector', 'flow.offpage', 60, 70, 'white'),
    shapeItem(loc('Cơ sở dữ liệu'), 'database', 'flow.database', 100, 110, 'blue'),
    shapeItem(loc('Dữ liệu lưu trữ'), 'stored data', 'flow.stored-data', 140, 70, 'green'),
  ]);
  add('BPMN', [
    shapeItem(loc('Sự kiện bắt đầu'), 'start event', 'bpmn.event-start', 48, 48, 'green'),
    shapeItem(loc('Sự kiện trung gian'), 'intermediate event', 'bpmn.event-intermediate', 48, 48, 'yellow'),
    shapeItem(loc('Sự kiện kết thúc'), 'end event', 'bpmn.event-end', 48, 48, 'pink'),
    shapeItem(loc('Tác vụ'), 'task activity', 'bpmn.task', 140, 80, 'white'),
    shapeItem(loc('Quy trình con'), 'sub-process subprocess', 'bpmn.subprocess', 150, 90, 'white'),
    shapeItem(loc('Cổng loại trừ'), 'exclusive gateway xor', 'bpmn.gateway-exclusive', 60, 60, 'yellow'),
    shapeItem(loc('Cổng song song'), 'parallel gateway and', 'bpmn.gateway-parallel', 60, 60, 'yellow'),
    shapeItem(loc('Cổng bao hàm'), 'inclusive gateway or', 'bpmn.gateway-inclusive', 60, 60, 'yellow'),
    shapeItem(loc('Đối tượng dữ liệu'), 'data object', 'bpmn.data-object', 50, 66, 'white'),
    shapeItem(loc('Kho dữ liệu'), 'data store', 'bpmn.data-store', 70, 66, 'white'),
  ]);
  add(loc('Tổ chức & mind map'), [
    shapeItem(loc('Thẻ nhân sự'), 'org chart card person name role', 'org.card', 180, 70, 'white'),
    shapeItem(loc('Chủ đề trung tâm'), 'mind map central topic', 'mind.topic-central', 200, 100, 'yellow'),
    shapeItem(loc('Chủ đề nhánh'), 'mind map branch topic', 'mind.topic', 140, 44, 'blue'),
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
