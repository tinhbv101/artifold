window.Whiteboard.register((api) => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const HEX = /^#[0-9a-fA-F]{6}$/;
  const ROTATES = new Set(['shape', 'text', 'image']);
  const HIGHLIGHT_OPACITY = 0.35;
  const STYLES = ['solid', 'dashed', 'dotted'], HEADS = ['none', 'arrow', 'dot'], WIDTHS = [1, 2, 4, 8];
  const MORE_HEADS = [['open', loc('mũi tên mở')], ['triangle', loc('tam giác rỗng')], ['diamond', loc('thoi đặc')], ['diamond-open', loc('thoi rỗng')], ['circle-open', loc('tròn rỗng')],
    ['bar', loc('vạch')], ['crow-one', loc('chân gà một')], ['crow-many', loc('chân gà nhiều')], ['crow-one-many', loc('chân gà một hoặc nhiều')], ['crow-zero-many', loc('chân gà không hoặc nhiều')], ['crow-zero-one', loc('chân gà không hoặc một')]];
  const ARROW_HEADS = [...HEADS, ...MORE_HEADS.map(([v]) => v)];
  const MSG_HEAD = { sync: 'arrow', async: 'open', return: 'open', create: 'open' };
  const LINE = ['stroke', 'width', 'lineStyle', 'opacity', 'heads'];
  const CONTROLS = {
    shape: ['fill', 'stroke', 'width', 'lineStyle', 'opacity', 'size', 'bold', 'align', 'kind'],
    container: ['fill', 'opacity'],
    text: ['stroke', 'opacity', 'size', 'bold', 'align'],
    table: ['opacity', 'size', 'bold', 'align'],
    stroke: ['stroke', 'lineStyle', 'opacity'],
    arrow: LINE,
    line: LINE,
  };
  const KINDS = [['rect', loc('Chữ nhật')], ['rounded', loc('Bo góc')], ['ellipse', 'Elip'], ['diamond', 'Thoi'], ['pill', loc('Viên thuốc')], ['triangle', loc('Tam giác')],
    ['hexagon', loc('Lục giác')], ['star', loc('Ngôi sao')], ['parallelogram', loc('Hình bình hành')], ['cylinder', loc('Hình trụ')], ['cloud', loc('Đám mây')], ['callout', loc('Khung thoại')]];
  const SIZES = [['small', loc('Nhỏ')], ['body', loc('Vừa')], ['large', loc('Lớn')], ['title', loc('Tiêu đề')], ['huge', loc('Rất lớn')]];
  const FILLS = [['yellow', loc('vàng')], ['peach', loc('cam đào')], ['pink', loc('hồng')], ['green', loc('xanh lá')], ['blue', loc('xanh dương')], ['purple', loc('tím')], ['white', loc('trắng')],
    ['#ffd8a8', 'cam'], ['#f8c4c4', loc('đỏ nhạt')], ['#c3ece6', loc('xanh ngọc')], ['#e6e3df', loc('xám')], ['#3d3a36', 'than']];
  const STROKES = [['ink', loc('mực')], ['terracotta', loc('đất nung')], ['blue', loc('xanh dương')], ['green', loc('xanh lá')], ['purple', loc('tím')],
    ['#c0392b', loc('đỏ')], ['#d9822b', 'cam'], ['#2a8c82', loc('xanh ngọc')], ['#8a8580', loc('xám')], ['#000000', loc('đen')]];

  const rotationOf = (el) => (ROTATES.has(el.type) ? api.num(el.rotation, 0) % 360 : 0);

  function angleAt(cx, cy, x, y, snap) {
    const deg = (Math.atan2(x - cx, cy - y) * 180) / Math.PI;
    let a = snap ? Math.round(deg / 15) * 15 : Math.round(deg);
    if (a > 180) a -= 360;
    if (a <= -180) a += 360;
    return a || 0;
  }

  function dashFor(style, w) {
    if (style === 'dashed') return `${4 * w} ${3 * w}`;
    if (style === 'dotted') return `0 ${2 * w}`;
    return '';
  }

  const ANY = ['fill', 'stroke'];
  const controlsOf = (el) => (!api.isObj(el) || el.locked ? [] : (Object.hasOwn(CONTROLS, el.type) && CONTROLS[el.type]) || ['opacity']);
  const takes = (el, key) => controlsOf(el).includes(key);

  function common(els) {
    let keys = null;
    for (const el of els) {
      const own = controlsOf(el);
      keys = keys ? new Set(own.filter((k) => keys.has(k))) : new Set(own);
    }
    const out = keys || new Set();
    if (out.size) for (const k of ANY) if (els.some((el) => takes(el, k))) out.add(k);
    return out;
  }

  function headsOf(el) {
    const own = [el.headStart, el.headEnd];
    if (el.type === 'line') return own.map((v) => (HEADS.includes(v) ? v : 'none'));
    const raw = Object.hasOwn(MSG_HEAD, el.msg) ? ['none', MSG_HEAD[el.msg]]
      : Array.isArray(el.heads) ? el.heads : el.head === 'both' ? ['arrow', 'arrow'] : el.head === 'none' ? ['none', 'none'] : ['none', 'arrow'];
    return [0, 1].map((i) => (own[i] === 'circle' ? 'dot' : ARROW_HEADS.includes(own[i]) ? own[i] : raw[i] === 'circle' ? 'dot' : ARROW_HEADS.includes(raw[i]) ? raw[i] : 'none'));
  }

  function unrotate(b, deg, x, y) {
    const t = (-deg * Math.PI) / 180, cx = b.x + b.w / 2, cy = b.y + b.h / 2, dx = x - cx, dy = y - cy;
    return [cx + dx * Math.cos(t) - dy * Math.sin(t), cy + dx * Math.sin(t) + dy * Math.cos(t)];
  }

  function strokeTargets(n, type) {
    const svg = [...(n.children || [])].find((c) => String(c.tagName).toLowerCase() === 'svg');
    if (!svg) return [];
    if (type === 'shape') return [...svg.children];
    const out = [];
    const walk = (c) => {
      const tag = String(c.tagName).toLowerCase();
      if ((tag === 'path' || tag === 'polyline' || tag === 'line') && !String(c.getAttribute?.('class') || '').includes('wb-head')) out.push(c);
      for (const k of c.children || []) walk(k);
    };
    walk(svg);
    return out;
  }

  function decorate(n, el) {
    if (!api.isObj(el)) return;
    const r = rotationOf(el);
    if (r) {
      n.style.transform = `rotate(${r}deg)`;
      n.style.transformOrigin = '50% 50%';
    }
    if (Number.isFinite(el.opacity)) n.style.opacity = String(api.clamp(el.opacity, 0.1, 1));
    if (el.bold === true) n.style.fontWeight = '700';
    const widthSet = Number.isFinite(el.strokeWidth) && el.type !== 'stroke', styled = STYLES.includes(el.lineStyle);
    if (!widthSet && !styled) return;
    const fallback = el.type === 'shape' ? (el.stroke ? 2 : 1.5) : el.type === 'stroke' ? api.num(el.width, 3) : api.num(el.width, 2);
    const w = widthSet ? api.clamp(el.strokeWidth, 0.5, 32) : fallback;
    for (const t of strokeTargets(n, el.type)) {
      if (widthSet) t.style.strokeWidth = w + 'px';
      if (!styled) continue;
      t.style.strokeDasharray = dashFor(el.lineStyle, w) || 'none';
      if (el.lineStyle === 'dotted') t.style.strokeLinecap = 'round';
    }
  }

  api.addDecorator(decorate);

  api.addHitFrame((el, id, x, y) => {
    const r = api.isObj(el) ? rotationOf(el) : 0;
    const b = r && id ? api.box(id) : null;
    return b ? unrotate(b, r, x, y) : undefined;
  });

  function rotateGesture(id, b) {
    const before = api.state, cx = b.x + b.w / 2, cy = b.y + b.h / 2;
    let ops = null;
    return {
      move(p, e) {
        ops = [api.patchOp(id, { rotation: angleAt(cx, cy, p.x, p.y, e?.shiftKey) || null })];
        api.drag(ops);
      },
      end() {
        if (!ops) return;
        api.flushDrag();
        api.commit(before, ops);
      },
      cancel() {
        api.dropDrag();
        if (ops) api.edit([api.patchOp(id, { rotation: before.elements?.[id]?.rotation ?? null })]);
      },
    };
  }

  api.addHandles((ids, add) => {
    const el = ids.length === 1 ? api.elements[ids[0]] : null;
    if (!api.isObj(el) || el.locked || !ROTATES.has(el.type)) return;
    const b = api.box(ids[0]);
    if (b) add(b.x + b.w / 2, b.y - 44 / api.view.z, () => rotateGesture(ids[0], b), 'wb-rot');
  });

  api.on('editor', ({ ta, el }) => { ta.style.fontWeight = api.isObj(el) && el.bold === true ? '700' : ''; });

  const picked = () => api.selection.map((id) => [id, api.elements[id]]).filter(([, el]) => api.isObj(el));
  const opsFor = (fieldsFor, key) => picked().filter(([, el]) => !key || takes(el, key)).map(([id, el]) => api.patchOp(id, fieldsFor(el)));
  function apply(fieldsFor, key) {
    const before = api.state, ops = opsFor(fieldsFor, key);
    if (!ops.length) return;
    api.edit(ops);
    api.commit(before, ops);
  }
  let live = null;
  function preview(fieldsFor, key) {
    live ||= { before: api.state };
    live.ops = opsFor(fieldsFor, key);
    api.drag(live.ops);
  }
  function settle(fieldsFor, key) {
    if (fieldsFor) preview(fieldsFor, key);
    if (!live) return;
    api.flushDrag();
    if (live.ops.length) api.commit(live.before, live.ops);
    live = null;
  }

  const fillFields = (c) => (el) => (el.type === 'shape' ? { color: c, hollow: null } : { color: c });
  const strokeFields = (c) => (el) => (el.type === 'shape' ? { stroke: c } : { color: c });
  const opacityFields = (v) => (el) => ({ opacity: v >= 1 && !el.highlight ? null : v });
  function headFields(end, v) {
    return (el) => {
      if (el.type === 'line') return { [end ? 'headEnd' : 'headStart']: v };
      const hs = headsOf(el);
      hs[end] = v;
      return { headStart: hs[0], headEnd: hs[1], heads: null, head: null };
    };
  }

  const bar = api.h('div', 'wb-props');
  bar.setAttribute('role', 'toolbar');
  bar.setAttribute('aria-label', loc('Định dạng phần đã chọn'));
  const groups = new Map(), painters = [];
  const group = (key, cls) => {
    const g = api.h('div', 'wb-pg' + (cls ? ' ' + cls : ''), bar);
    groups.set(key, g);
    return g;
  };
  function button(parent, label, text, fn, isOn) {
    const b = api.h('button', 'wb-pb', parent);
    b.type = 'button';
    b.title = label;
    b.setAttribute('aria-label', label);
    b.textContent = text;
    b.addEventListener('click', () => { b.blur(); fn(); });
    if (isOn) painters.push((el) => b.setAttribute('aria-pressed', String(Boolean(el) && isOn(el))));
    return b;
  }
  function choice(parent, label, options, fn, current) {
    const sel = api.h('select', 'wb-psel', parent);
    sel.setAttribute('aria-label', label);
    sel.title = label;
    for (const [v, text] of [['', label], ...options]) {
      const o = api.h('option', '', sel);
      o.value = v;
      o.textContent = text;
    }
    sel.addEventListener('change', () => {
      const v = sel.value;
      if (options.some(([k]) => k === v)) apply(fn(v));
      sel.blur();
    });
    painters.push((el) => { sel.value = el ? current(el) : ''; });
  }
  const colorRows = [];
  function colorGroup(key, title, list, fields, current) {
    const g = group(key, 'wb-pcolors');
    const toggle = button(g, title, '', () => {
      const open = row.hidden;
      for (const r of colorRows) r.hidden = true;
      row.hidden = !open;
    });
    toggle.classList.add('wb-pdot');
    const row = api.h('div', 'wb-prow', g);
    row.hidden = true;
    colorRows.push(row);
    for (const [c, name] of list) {
      const b = button(row, `${title} ${name}`, '', () => {
        apply(fields(c), key);
        row.hidden = true;
      }, (el) => current(el) === c);
      b.classList.add('wb-swatch');
      b.style.background = api.colorOf(c, key === 'fill' ? 'fill' : 'stroke');
    }
    const pick = api.h('input', 'wb-pcustom', row);
    pick.type = 'color';
    pick.title = loc(`{0} tuỳ chọn`, title);
    pick.setAttribute('aria-label', loc(`{0} tuỳ chọn`, title));
    pick.addEventListener('input', () => { if (HEX.test(pick.value)) preview(fields(pick.value), key); });
    pick.addEventListener('change', () => settle(HEX.test(pick.value) ? fields(pick.value) : null, key));
    pick.addEventListener('blur', () => settle());
    painters.push((first, els) => {
      const el = els.find((e) => takes(e, key));
      const c = el ? api.colorOf(current(el), key === 'fill' ? 'fill' : 'stroke') : null;
      toggle.style.backgroundColor = c || 'transparent';
      toggle.classList.toggle('wb-pnone', !c);
      if (c && HEX.test(c)) pick.value = c.toLowerCase();
    });
  }

  colorGroup('fill', loc('Nền'), FILLS, fillFields, (el) => (el.hollow ? '' : el.color));
  colorGroup('stroke', loc('Màu nét'), STROKES, strokeFields, (el) => (el.type === 'shape' ? el.stroke : el.color));
  const widthG = group('width');
  for (const w of WIDTHS) button(widthG, loc(`Độ dày {0}`, w), String(w), () => apply(() => ({ strokeWidth: w })), (el) => el.strokeWidth === w);
  const styleG = group('lineStyle');
  const styleOf = (el) => (STYLES.includes(el.lineStyle) ? el.lineStyle : el.dash || el.msg === 'return' || el.msg === 'create' ? 'dashed' : 'solid');
  for (const [v, label, glyph] of [['solid', loc('Nét liền'), '—'], ['dashed', loc('Nét đứt'), '┄'], ['dotted', loc('Nét chấm'), '⋯']]) {
    button(styleG, label, glyph, () => apply((el) => (el.type === 'arrow' ? { lineStyle: v, dash: null } : { lineStyle: v })), (el) => styleOf(el) === v);
  }
  const headG = group('heads', 'wb-pcolors');
  for (const [end, side] of [[0, loc('Đầu')], [1, loc('Cuối')]]) {
    for (const [v, name, glyph] of [['none', loc('không'), '—'], ['arrow', loc('mũi tên'), end ? '→' : '←'], ['dot', loc('chấm'), '●']]) {
      button(headG, `${side}: ${name}`, glyph, () => apply(headFields(end, v)), (el) => headsOf(el)[end] === v);
    }
    const toggle = button(headG, loc(`{0}: kiểu khác`, side), '⋯', () => { row.hidden = !row.hidden; });
    const row = api.h('div', 'wb-prow', headG);
    row.hidden = true;
    for (const [v, name] of MORE_HEADS) {
      const b = button(row, `${side}: ${name}`, '', () => { apply(headFields(end, v)); row.hidden = true; }, (el) => headsOf(el)[end] === v);
      const svg = api.drawEl({ type: 'arrow', from: end ? [4, 10] : [32, 10], to: end ? [32, 10] : [4, 10], headStart: 'none', headEnd: v }).children[0];
      if (!svg) continue;
      svg.setAttribute('width', 36);
      svg.setAttribute('height', 20);
      b.appendChild(svg);
    }
    painters.push((first, els) => {
      const all = els.length > 0 && els.every((el) => el.type === 'arrow');
      toggle.hidden = !all;
      if (!all) row.hidden = true;
    });
  }
  const opG = group('opacity');
  const op = api.h('input', 'wb-prange', opG);
  Object.assign(op, { type: 'range', min: '10', max: '100', step: '5', title: loc('Độ mờ') });
  op.setAttribute('aria-label', loc('Độ mờ'));
  const opValue = () => api.clamp(Math.round(Number(op.value)) || 100, 10, 100) / 100;
  op.addEventListener('input', () => preview(opacityFields(opValue())));
  op.addEventListener('change', () => settle(opacityFields(opValue())));
  const opacityOf = (el) => (Number.isFinite(el.opacity) ? api.clamp(el.opacity, 0.1, 1) : el.type === 'stroke' && el.highlight ? HIGHLIGHT_OPACITY : 1);
  painters.push((el) => { op.value = String(Math.round((el ? opacityOf(el) : 1) * 100)); });
  choice(group('size'), loc('Cỡ chữ'), SIZES, (v) => () => ({ size: v }), (el) => (SIZES.some(([k]) => k === el.size) ? el.size : ''));
  const toggleBold = () => {
    const all = picked().every(([, el]) => el.bold === true);
    apply(() => ({ bold: all ? null : true }));
  };
  button(group('bold'), loc('Chữ đậm'), 'B', toggleBold, (el) => el.bold === true).classList.add('wb-pbold');
  const alignG = group('align');
  for (const [v, label, glyph] of [['left', loc('Chữ căn trái'), '⇤'], ['center', loc('Chữ căn giữa'), '↔'], ['right', loc('Chữ căn phải'), '⇥']]) {
    button(alignG, label, glyph, () => apply(() => ({ textAlign: v })), (el) => el.textAlign === v);
  }
  choice(group('kind'), loc('Đổi hình'), KINDS, (v) => () => ({ kind: v }), (el) => (KINDS.some(([k]) => k === el.kind) ? el.kind : 'rounded'));

  let shown = new Set();
  api.addPanel(bar, (ids, tool) => {
    shown = tool === 'select' && !api.editing ? common(ids.map((id) => api.elements[id])) : new Set();
    for (const [k, g] of groups) g.hidden = !shown.has(k);
    const first = api.elements[ids[0]], all = ids.map((id) => api.elements[id]).filter(api.isObj);
    for (const p of painters) p(api.isObj(first) ? first : null, all);
    return shown.size > 0;
  });

  api.addKey((e) => {
    if (!(e.ctrlKey || e.metaKey) || e.altKey || String(e.key).toLowerCase() !== 'b' || !api.canEdit()) return false;
    if (!shown.has('bold')) return false;
    toggleBold();
    return true;
  });

  window.__wbProps = { angleAt, dashFor, common, headsOf, unrotate };
});
