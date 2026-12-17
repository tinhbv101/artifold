window.Whiteboard.register((api) => {
  const { isObj, num, str, h } = api;
  const REC_W = 220, HEAD = 34, STEREO = 16, ROW = 26, PAD = 8, BAND = 32, EDGE = 8, MIN_LANE = 40;
  const POOL_W = 640, POOL_H = 360, INK_ON_FILL = '#2b2622', MAX_ROWS = 200, MAX_LANES = 20;
  const BADGES = Object.assign(Object.create(null), { pk: ['PK'], fk: ['FK'], pkfk: ['PK', 'FK'] }), KEY_CYCLE = ['', 'pk', 'fk', 'pkfk'];
  const inBox = (b, x, y) => x >= b.x && x <= b.x + b.w && y >= b.y && y <= b.y + b.h;
  const boxOnly = (b) => ({ x: b.x, y: b.y, w: b.w, h: b.h });

  const rowOf = (r) => (isObj(r) ? r : { text: str(r) });
  const sectionsOf = (el) => (Array.isArray(el.sections) ? el.sections.filter(Array.isArray).map((s) => s.map(rowOf)) : []);

  function recordLayout(el) {
    const x = num(el.x, 0), y = num(el.y, 0), w = Math.max(num(el.w, REC_W), 40);
    const head = HEAD + (str(el.stereotype) ? STEREO : 0), secs = [], rows = [];
    let at = y + head;
    for (const [s, list] of sectionsOf(el).entries()) {
      secs.push(at);
      at += PAD / 2;
      for (const [i, row] of list.entries()) {
        rows.push({ x, y: at, w, h: ROW, s, i, row });
        at += ROW;
      }
      at += PAD / 2;
    }
    return { x, y, w, h: at - y, head, secs, rows };
  }

  const lanesOf = (el) => (Array.isArray(el.lanes) ? el.lanes.filter(isObj) : []);

  function laneLayout(el) {
    const x = num(el.x, 0), y = num(el.y, 0), vert = el.orientation === 'vertical';
    const w = Math.max(num(el.w, POOL_W), 2 * BAND), hh = Math.max(num(el.h, POOL_H), 2 * BAND);
    const list = lanesOf(el);
    const span = vert ? w : hh, raw = list.map((l) => (num(l.size, 0) > 0 ? l.size : span / list.length));
    const total = raw.reduce((a, b) => a + b, 0) || 1;
    let at = 0;
    const lanes = raw.map((r) => {
      const size = (r * span) / total;
      const box = vert ? { x: x + at, y: y + BAND, w: size, h: hh - BAND } : { x: x + BAND, y: y + at, w: w - BAND, h: size };
      at += size;
      return { ...box, size, band: vert ? { ...box, h: BAND } : { ...box, w: BAND } };
    });
    return { x, y, w, h: hh, vert, lanes, band: vert ? { x, y, w, h: BAND } : { x, y, w: BAND, h: hh } };
  }

  function drawRecord(n, el) {
    const L = recordLayout(el), fill = api.colorOf(el.color, 'fill');
    n.classList.add('wb-rec');
    n.style.width = L.w + 'px';
    n.style.height = L.h + 'px';
    if (fill) n.style.borderColor = fill;
    const head = h('div', 'wb-rec-head', n);
    head.style.height = L.head + 'px';
    if (fill) Object.assign(head.style, { background: fill, color: INK_ON_FILL });
    if (str(el.stereotype)) h('div', 'wb-rec-st', head).textContent = str(el.stereotype);
    h('div', 'wb-rec-title', head).textContent = str(el.title);
    for (const top of L.secs) h('div', 'wb-rec-sec', n).style.top = top - L.y + 'px';
    for (const r of L.rows) {
      const row = h('div', 'wb-rec-row', n);
      row.style.top = r.y - L.y + 'px';
      row.style.height = ROW + 'px';
      for (const b of BADGES[r.row.key] || []) h('span', 'wb-rec-badge', row).textContent = b;
      h('span', 'wb-rec-text', row).textContent = str(r.row.text);
    }
  }

  function drawLanes(n, el) {
    const L = laneLayout(el), fill = api.colorOf(el.color, 'fill');
    n.classList.add('wb-lanes');
    if (L.vert) n.classList.add('wb-lanes-v');
    n.style.width = L.w + 'px';
    n.style.height = L.h + 'px';
    if (fill) n.style.borderColor = fill;
    const band = (b, cls, text) => {
      const d = h('div', cls, n);
      Object.assign(d.style, { left: b.x - L.x + 'px', top: b.y - L.y + 'px', width: b.w + 'px', height: b.h + 'px' });
      if (fill) Object.assign(d.style, { background: fill, color: INK_ON_FILL });
      h('span', 'wb-lanes-title', d).textContent = text;
      return d;
    };
    for (const [i, r] of L.lanes.entries()) {
      const lane = h('div', 'wb-lane', n);
      Object.assign(lane.style, { left: r.x - L.x + 'px', top: r.y - L.y + 'px', width: r.w + 'px', height: r.h + 'px' });
      band(r.band, 'wb-lanes-band', str(lanesOf(el)[i].title));
    }
    band(L.band, 'wb-lanes-band wb-lanes-pool', str(el.title));
  }

  function hitLanes(el, x, y) {
    const L = laneLayout(el);
    if (inBox(L.band, x, y) || L.lanes.some((r) => inBox(r.band, x, y))) return true;
    const outer = { x: L.x - EDGE, y: L.y - EDGE, w: L.w + 2 * EDGE, h: L.h + 2 * EDGE };
    return inBox(outer, x, y) && !(x > L.x + EDGE && x < L.x + L.w - EDGE && y > L.y + EDGE && y < L.y + L.h - EDGE);
  }

  api.addRenderer('record', {
    draw: drawRecord,
    box: (el) => boxOnly(recordLayout(el)),
    rows: (el) => recordLayout(el).rows.map(boxOnly),
    color: 'fill',
  });
  api.addRenderer('lanes', {
    draw: drawLanes,
    box: (el) => boxOnly(laneLayout(el)),
    hit: hitLanes,
    rows: (el) => laneLayout(el).lanes.map(boxOnly),
    resizable: true,
    color: 'fill',
    container: true,
  });

  const layer = h('div', 'wb-rec-layer', api.world);
  let ed = null;

  function targetAt(id, p) {
    const el = api.elements[id];
    if (el.type === 'record') {
      const L = recordLayout(el), row = L.rows.findIndex((r) => inBox(r, p.x, p.y));
      if (row >= 0) return { row };
      return p.y < L.y + L.head ? { title: true } : null;
    }
    const L = laneLayout(el);
    if (inBox(L.band, p.x, p.y)) return { title: true };
    const lane = L.lanes.findIndex((r) => inBox(r.band, p.x, p.y));
    return lane >= 0 ? { lane } : null;
  }

  const ON_UI = '.wb-ui, .wb-editor, .wb-handle';
  let downOnUi = false;
  api.root.addEventListener('pointerdown', (e) => { downOnUi = Boolean(e.target?.closest?.(ON_UI)); }, true);
  api.root.addEventListener('dblclick', (e) => {
    if (downOnUi || e.target?.closest?.(ON_UI)) return;
    const p = api.toBoard(e.clientX, e.clientY), id = api.hitTest(p.x, p.y);
    const type = id && api.elements[id]?.type;
    if (type === 'record' || type === 'lanes') openAt(id, e);
  });

  function openAt(id, e) {
    const el = api.elements[id];
    if (!api.canEdit() || api.tool !== 'select' || !isObj(el) || el.locked) return;
    const t = targetAt(id, api.toBoard(e.clientX, e.clientY));
    if (!t) return;
    e.stopPropagation?.();
    open(id, t);
  }

  function editRect(el, t) {
    if (el.type === 'record') {
      const L = recordLayout(el);
      return t.title ? { x: L.x, y: L.y, w: L.w, h: L.head } : L.rows[t.row];
    }
    const L = laneLayout(el), b = t.title ? L.band : L.lanes[t.lane].band;
    return { x: b.x, y: b.y + b.h / 2 - 14, w: Math.max(b.w, 180), h: 28 };
  }

  function valueOf(el, t) {
    if (t.title) return str(el.title);
    if (el.type === 'record') return str(recordLayout(el).rows[t.row].row.text);
    return str(lanesOf(el)[t.lane].title);
  }

  function open(id, t) {
    close();
    const el = api.elements[id];
    if (!isObj(el) || (t.row !== undefined && !recordLayout(el).rows[t.row])) return;
    const r = editRect(el, t), wrap = h('div', 'wb-rec-edit');
    wrap.addEventListener('pointerdown', (e) => e.stopPropagation());
    Object.assign(wrap.style, { left: r.x + 'px', top: r.y + 'px', width: r.w + 'px', height: r.h + 'px' });
    const input = h('input', 'wb-rec-input', wrap);
    input.value = valueOf(el, t);
    input.maxLength = 2000;
    input.setAttribute('aria-label', t.title ? 'Sửa tiêu đề' : t.lane !== undefined ? 'Sửa tên làn' : 'Sửa hàng');
    const me = { id, t, input, before: api.state, key: t.row !== undefined ? str(recordLayout(el).rows[t.row].row.key) : '' };
    if (t.row !== undefined) keyButton(wrap, me);
    input.addEventListener('keydown', (e) => onKey(me, e));
    input.addEventListener('blur', () => { if (ed === me) close(); });
    layer.replaceChildren(wrap);
    ed = me;
    input.focus({ preventScroll: true });
    input.setSelectionRange(input.value.length, input.value.length);
  }

  function keyButton(wrap, me) {
    const b = h('button', 'wb-rec-key', wrap);
    b.type = 'button';
    const paint = () => {
      b.textContent = (BADGES[me.key] || ['—']).join(' ');
      b.setAttribute('aria-label', 'Đổi khoá: ' + b.textContent);
    };
    paint();
    b.addEventListener('mousedown', (e) => e.preventDefault());
    b.addEventListener('click', () => {
      me.key = KEY_CYCLE[(KEY_CYCLE.indexOf(me.key) + 1) % KEY_CYCLE.length];
      paint();
    });
  }

  function fieldsFor(me, el, change) {
    const value = me.input.value;
    if (me.t.title) return { title: value };
    if (el.type === 'lanes') return { lanes: lanesOf(el).map((l, i) => (i === me.t.lane ? { ...l, title: value } : l)) };
    const secs = sectionsOf(el), at = recordLayout(el).rows[me.t.row];
    if (!at) return null;
    const row = { ...secs[at.s][at.i], text: value };
    if (BADGES[me.key]) row.key = me.key;
    else delete row.key;
    secs[at.s][at.i] = row;
    change?.(secs, at);
    return { sections: secs };
  }

  function rowShift(id, at, by) {
    const ops = [];
    for (const [aid, a] of Object.entries(api.elements)) {
      if (!isObj(a) || a.type !== 'arrow') continue;
      const f = {};
      for (const [end, row, side] of [['from', 'fromRow', 'fromSide'], ['to', 'toRow', 'toSide']]) {
        if (a[end] !== id || !Number.isInteger(a[row]) || a[row] < at) continue;
        if (by < 0 && a[row] === at) Object.assign(f, { [row]: null, [side]: null });
        else f[row] = a[row] + by;
      }
      if (Object.keys(f).length) ops.push(api.patchOp(aid, f));
    }
    return ops;
  }

  function save(me, change, shift) {
    const el = api.elements[me.id];
    if (!isObj(el)) return false;
    if (me.t.title && el.type === 'record' && change) {
      const secs = sectionsOf(el);
      change(secs);
      return apply(me, el, { title: me.input.value, sections: secs }, shift);
    }
    const f = fieldsFor(me, el, change);
    return Boolean(f) && apply(me, el, f, shift);
  }

  function apply(me, el, f, shift) {
    if (Object.entries(f).every(([k, v]) => JSON.stringify(v) === JSON.stringify(el[k] ?? (k === 'title' ? '' : undefined)))) return true;
    const ops = [api.patchOp(me.id, f), ...(shift ? rowShift(me.id, ...shift) : [])];
    api.edit(ops);
    api.commit(me.before, ops);
    return true;
  }

  function close() {
    const me = ed;
    if (!me) return;
    ed = null;
    layer.replaceChildren();
    save(me);
  }

  function reopen(me, t) {
    ed = null;
    layer.replaceChildren();
    if (t) open(me.id, t);
  }

  function onKey(me, e) {
    e.stopPropagation();
    if (e.isComposing || ed !== me) return;
    const { t } = me, isRec = api.elements[me.id]?.type === 'record', rows = isRec ? recordLayout(api.elements[me.id]).rows.length : 0;
    if (e.key === 'Escape') {
      e.preventDefault();
      return close();
    }
    if (e.key === 'Enter') {
      e.preventDefault();
      if (!isRec || rows >= MAX_ROWS) return close();
      if (t.title) {
        save(me, (secs) => (secs.length ? secs[0].unshift({ text: '' }) : secs.push([{ text: '' }])), [0, 1]);
        return reopen(me, { row: 0 });
      }
      save(me, (secs, at) => secs[at.s].splice(at.i + 1, 0, { text: '' }), [t.row + 1, 1]);
      return reopen(me, { row: t.row + 1 });
    }
    if (e.key === 'Backspace' && isRec && t.row !== undefined && me.input.value === '') {
      e.preventDefault();
      save(me, (secs, at) => secs[at.s].splice(at.i, 1), [t.row, -1]);
      return reopen(me, t.row > 0 ? { row: t.row - 1 } : { title: true });
    }
    if (e.key === 'Tab' && isRec) {
      e.preventDefault();
      save(me);
      const next = (t.title ? -1 : t.row) + (e.shiftKey ? -1 : 1);
      return reopen(me, next === -1 ? { title: true } : next >= 0 && next < rows ? { row: next } : null);
    }
  }

  api.addKey((e) => {
    if (e.key !== 'Enter' || e.isComposing || !api.canEdit() || api.editing || api.tool !== 'select') return false;
    const sel = api.selection, el = sel.length === 1 ? api.elements[sel[0]] : null;
    if (!isObj(el) || el.locked || (el.type !== 'record' && el.type !== 'lanes')) return false;
    open(sel[0], { title: true });
    return true;
  });

  api.on('hello', ({ final }) => {
    if (!final && api.canEdit()) return;
    ed = null;
    layer.replaceChildren();
  });

  function divider(id, i, p0) {
    const before = api.state, el = api.elements[id], L = laneLayout(el);
    const sizes = L.lanes.map((l) => l.size), pair = sizes[i] + sizes[i + 1], lo = Math.min(MIN_LANE, pair / 2);
    let last = null;
    const opsAt = (p) => {
      const a = Math.round(api.clamp(sizes[i] + (L.vert ? p.x - p0.x : p.y - p0.y), lo, pair - lo));
      const next = sizes.map((s, k) => (k === i ? a : k === i + 1 ? pair - a : s));
      return [api.patchOp(id, { lanes: lanesOf(el).map((l, k) => ({ ...l, size: Math.round(next[k]) })) })];
    };
    return {
      move(p) {
        last = opsAt(p);
        api.drag(last);
      },
      end() {
        if (!last) return;
        api.flushDrag();
        api.commit(before, last);
      },
      cancel() {
        api.dropDrag();
        if (last) api.edit([api.patchOp(id, { lanes: el.lanes ?? null })]);
      },
    };
  }

  function widthDrag(id, p0) {
    const before = api.state, el = api.elements[id], w0 = recordLayout(el).w;
    let last = null;
    return {
      move(p) {
        last = [api.patchOp(id, { w: Math.round(Math.max(80, w0 + p.x - p0.x)) })];
        api.drag(last);
      },
      end() {
        if (!last) return;
        api.flushDrag();
        api.commit(before, last);
      },
      cancel() {
        api.dropDrag();
        if (last) api.edit([api.patchOp(id, { w: el.w ?? null })]);
      },
    };
  }

  api.addHandles((ids, add) => {
    const id = ids.length === 1 ? ids[0] : null, el = id ? api.elements[id] : null;
    if (isObj(el) && el.type === 'record' && !el.locked) {
      const L = recordLayout(el);
      add(L.x + L.w, L.y + L.h / 2, (p0) => widthDrag(id, p0), 'wb-rec-w');
    }
    if (!isObj(el) || el.type !== 'lanes' || el.locked) return;
    const L = laneLayout(el);
    L.lanes.slice(0, -1).forEach((r, i) => {
      add(L.vert ? r.x + r.w : r.x + r.w / 2, L.vert ? r.y + r.h / 2 : r.y + r.h, (p0) => divider(id, i, p0), 'wb-lane-div' + (L.vert ? ' wb-lane-div-v' : ''));
    });
  });

  const panel = h('div', 'wb-lanes-panel');
  panel.setAttribute('role', 'toolbar');
  panel.setAttribute('aria-label', 'Làn');
  function pbtn(label, glyph, run) {
    const b = h('button', 'wb-lanes-btn', panel);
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
  const poolNow = () => {
    const sel = api.selection, el = sel.length === 1 ? api.elements[sel[0]] : null;
    return isObj(el) && el.type === 'lanes' && !el.locked ? [sel[0], el] : [null, null];
  };
  function resizeLanes(grow) {
    const [id, el] = poolNow();
    if (!id) return;
    const L = laneLayout(el), list = lanesOf(el).map((l, i) => ({ ...l, size: Math.round(L.lanes[i].size) })), dim = L.vert ? 'w' : 'h';
    let span = L.vert ? L.w : L.h;
    if (grow) {
      if (list.length >= MAX_LANES) return;
      const size = list.length ? Math.round(span / list.length) : span;
      if (list.length) span += size;
      list.push({ title: `Làn ${list.length + 1}`, size });
    } else {
      if (list.length < 2) return;
      span -= list.pop().size;
    }
    const before = api.state, ops = [api.patchOp(id, { lanes: list, [dim]: Math.round(span) }), ...(grow ? [] : rowShift(id, list.length, -1))];
    api.edit(ops);
    api.commit(before, ops);
  }
  const addBtn = pbtn('Thêm làn', '+ Làn', () => resizeLanes(true));
  const removeBtn = pbtn('Bớt làn', '− Làn', () => resizeLanes(false));
  api.addPanel(panel, (ids, tool) => {
    const [, el] = poolNow();
    if (tool !== 'select' || !el) return false;
    removeBtn.disabled = lanesOf(el).length < 2;
    addBtn.disabled = lanesOf(el).length >= MAX_LANES;
    return true;
  });

  const rec = (name, en, el) => ({ name, en, el: { type: 'record', w: REC_W, ...el } });
  const pool = (name, en, orientation) => ({
    name, en, el: { type: 'lanes', w: orientation === 'vertical' ? 480 : POOL_W, h: orientation === 'vertical' ? POOL_W : 320, orientation, title: 'Quy trình', color: 'blue', lanes: [{ title: 'Làn 1' }, { title: 'Làn 2' }, { title: 'Làn 3' }] },
  });
  const items = [
    ['UML', [
      rec('Lớp UML', 'uml class', { title: 'Lớp', color: 'blue', sections: [[{ text: '- thuộc tính: kiểu' }], [{ text: '+ phương thức(): kiểu' }]] }),
      rec('Interface UML', 'uml interface', { title: 'Giao diện', stereotype: '«interface»', color: 'purple', sections: [[{ text: '+ phương thức(): kiểu' }]] }),
    ]],
    ['ER', [rec('Bảng ER', 'er entity table database', { title: 'bang', color: 'green', sections: [[{ text: 'id int', key: 'pk' }, { text: 'ten varchar' }, { text: 'nhom_id int', key: 'fk' }]] })]],
    ['BPMN', [pool('Pool ngang', 'bpmn pool lanes swimlane horizontal', 'horizontal'), pool('Pool dọc', 'bpmn pool lanes swimlane vertical', 'vertical')]],
  ];
  if (api.library) for (const [cat, list] of items) api.library.add(cat, list);
  else (api.libraryQueue ||= []).push(...items);
});
