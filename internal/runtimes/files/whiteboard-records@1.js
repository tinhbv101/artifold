window.Whiteboard.register((api) => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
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
    input.setAttribute('aria-label', t.title ? loc('Sửa tiêu đề') : t.lane !== undefined ? loc('Sửa tên làn') : loc('Sửa hàng'));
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
      b.setAttribute('aria-label', loc('Đổi khoá: ') + b.textContent);
    };
    paint();
    b.addEventListener('mousedown', (e) => e.preventDefault());
    b.addEventListener('click', () => {
      me.key = KEY_CYCLE[(KEY_CYCLE.indexOf(me.key) + 1) % KEY_CYCLE.length];
      paint();
    });
  }

  const nearest = (list, i, same) => {
    let best = -1;
    list.forEach((x, j) => { if (same(x) && (best < 0 || Math.abs(j - i) < Math.abs(best - i))) best = j; });
    return best;
  };
  const textIs = (t) => (r) => str(r.text) === t;
  const titleIs = (t) => (l) => str(l.title) === t;

  function runRows(el, steps) {
    const secs = sectionsOf(el), shifts = [];
    const flat = (s, j) => secs.slice(0, s).reduce((n, l) => n + l.length, 0) + j;
    for (const st of steps) {
      if (st.ins) {
        if (!secs.length && st.s === 0) secs.push([]);
        const list = secs[st.s];
        if (!list || secs.flat().length >= MAX_ROWS) return null;
        const j = st.prev === null ? -1 : nearest(list, st.i - 1, textIs(st.prev));
        const at = st.prev === null ? 0 : j >= 0 ? j + 1 : Math.min(st.i, list.length);
        list.splice(at, 0, { text: '' });
        shifts.push([flat(st.s, at), 1]);
        continue;
      }
      const list = secs[st.s] || [], j = nearest(list, st.i, textIs(st.old));
      if (j < 0 && st.del) continue;
      if (j < 0) return null;
      if (st.del) {
        shifts.push([flat(st.s, j), -1]);
        list.splice(j, 1);
        continue;
      }
      const row = { ...list[j], text: st.text };
      if (BADGES[st.key]) row.key = st.key;
      else delete row.key;
      list[j] = row;
    }
    return { fields: { sections: secs }, shifts };
  }

  function shiftEnds(a, id, shifts) {
    if (!isObj(a) || a.type !== 'arrow') return null;
    const f = {};
    for (const [end, row, side] of [['from', 'fromRow', 'fromSide'], ['to', 'toRow', 'toSide']]) {
      if (a[end] !== id || !Number.isInteger(a[row])) continue;
      let r = a[row];
      for (const [at, by] of shifts) if (r !== null && r >= at) r = by < 0 && r === at ? null : r + by;
      if (r !== a[row]) Object.assign(f, r === null ? { [row]: null, [side]: null } : { [row]: r });
    }
    return Object.keys(f).length ? f : null;
  }

  function guardedOps(id, run, extra = {}) {
    const res = { shifts: [] }, group = res;
    const rebase = (el) => {
      const out = isObj(el) ? run(el) : null;
      res.shifts = out ? out.shifts : [];
      return out && { ...extra, ...out.fields };
    };
    const first = rebase(api.elements[id]);
    if (!first) return [];
    const ops = [{ ...api.patchOp(id, first), rebase, group }];
    for (const [aid, a] of Object.entries(api.elements)) {
      const ends = (cur) => shiftEnds(cur, id, res.shifts), f = ends(a);
      if (f) ops.push({ ...api.patchOp(aid, f), rebase: ends, group });
    }
    return ops;
  }

  function rowOps(me, el, extra) {
    if (me.t.title) return extra.length ? guardedOps(me.id, (cur) => runRows(cur, extra), { title: me.input.value }) : [api.patchOp(me.id, { title: me.input.value })];
    if (el.type === 'lanes') {
      const old = str(lanesOf(el)[me.t.lane]?.title), title = me.input.value, i = me.t.lane;
      return guardedOps(me.id, (cur) => {
        const list = lanesOf(cur), j = nearest(list, i, titleIs(old));
        return j < 0 ? null : { fields: { lanes: list.map((l, k) => (k === j ? { ...l, title } : l)) }, shifts: [] };
      });
    }
    const at = recordLayout(el).rows[me.t.row];
    if (!at) return [];
    const old = str(at.row.text), key = BADGES[me.key] ? me.key : '', more = extra.map((st) => ({ s: at.s, ...st(at, old) }));
    const edited = !more.some((st) => st.del) && (old !== me.input.value || str(at.row.key) !== key);
    const steps = edited ? [{ s: at.s, i: at.i, old, text: me.input.value, key }, ...more] : more;
    return guardedOps(me.id, (cur) => runRows(cur, steps));
  }

  function save(me, extra = []) {
    const el = api.elements[me.id];
    if (!isObj(el)) return false;
    const ops = rowOps(me, el, extra);
    if (!ops.length) return Boolean(me.t.title || el.type === 'lanes');
    const f = ops[0].fields;
    if (Object.entries(f).every(([k, v]) => JSON.stringify(v) === JSON.stringify(el[k] ?? (k === 'title' ? '' : undefined)))) return true;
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
        save(me, [{ ins: true, s: 0, i: 0, prev: null }]);
        return reopen(me, { row: 0 });
      }
      save(me, [(at) => ({ ins: true, i: at.i + 1, prev: me.input.value })]);
      return reopen(me, { row: t.row + 1 });
    }
    if (e.key === 'Backspace' && isRec && t.row !== undefined && me.input.value === '') {
      e.preventDefault();
      save(me, [(at, old) => ({ del: true, i: at.i, old })]);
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
      const t0 = str(lanesOf(el)[i].title), t1 = str(lanesOf(el)[i + 1].title);
      return guardedOps(id, (cur) => {
        const list = sizedLanes(cur), j = nearest(list, i, titleIs(t0));
        if (j < 0 || str(list[j + 1]?.title) !== t1) return null;
        list[j] = { ...list[j], size: a };
        list[j + 1] = { ...list[j + 1], size: pair - a };
        return { fields: { lanes: list }, shifts: [] };
      });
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
  panel.setAttribute('aria-label', loc('Làn'));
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
  function sizedLanes(el) {
    const L = laneLayout(el);
    return lanesOf(el).map((l, i) => ({ ...l, size: Math.round(L.lanes[i].size) }));
  }
  function laneCount(grow, title, i) {
    return (el) => {
      const L = laneLayout(el), list = sizedLanes(el), dim = L.vert ? 'w' : 'h';
      let span = L.vert ? L.w : L.h, shifts = [];
      if (grow) {
        if (list.length >= MAX_LANES) return null;
        const size = list.length ? Math.round(span / list.length) : span;
        if (list.length) span += size;
        list.push({ title, size });
      } else {
        const j = nearest(list, i, titleIs(title));
        if (j < 0 || list.length < 2) return null;
        span -= list.splice(j, 1)[0].size;
        shifts = [[j, -1]];
      }
      return { fields: { lanes: list, [dim]: Math.round(span) }, shifts };
    };
  }
  function resizeLanes(grow) {
    const [id, el] = poolNow();
    if (!id) return;
    const list = lanesOf(el), last = list.length - 1;
    const before = api.state, ops = guardedOps(id, laneCount(grow, grow ? loc(`Làn {0}`, list.length + 1) : str(list[last]?.title), last));
    if (!ops.length) return;
    api.edit(ops);
    api.commit(before, ops);
  }
  const addBtn = pbtn(loc('Thêm làn'), loc('+ Làn'), () => resizeLanes(true));
  const removeBtn = pbtn(loc('Bớt làn'), loc('− Làn'), () => resizeLanes(false));
  api.addPanel(panel, (ids, tool) => {
    const [, el] = poolNow();
    if (tool !== 'select' || !el) return false;
    removeBtn.disabled = lanesOf(el).length < 2;
    addBtn.disabled = lanesOf(el).length >= MAX_LANES;
    return true;
  });

  const rec = (name, en, el) => ({ name, en, el: { type: 'record', w: REC_W, ...el } });
  const pool = (name, en, orientation) => ({
    name, en, el: { type: 'lanes', w: orientation === 'vertical' ? 480 : POOL_W, h: orientation === 'vertical' ? POOL_W : 320, orientation, title: loc('Quy trình'), color: 'blue', lanes: [{ title: loc('Làn 1') }, { title: loc('Làn 2') }, { title: loc('Làn 3') }] },
  });
  const items = [
    ['UML', [
      rec(loc('Lớp UML'), 'uml class', { title: loc('Lớp'), color: 'blue', sections: [[{ text: loc('- thuộc tính: kiểu') }], [{ text: loc('+ phương thức(): kiểu') }]] }),
      rec('Interface UML', 'uml interface', { title: loc('Giao diện'), stereotype: '«interface»', color: 'purple', sections: [[{ text: loc('+ phương thức(): kiểu') }]] }),
    ]],
    ['ER', [rec(loc('Bảng ER'), 'er entity table database', { title: 'bang', color: 'green', sections: [[{ text: 'id int', key: 'pk' }, { text: 'ten varchar' }, { text: 'nhom_id int', key: 'fk' }]] })]],
    ['BPMN', [pool('Pool ngang', 'bpmn pool lanes swimlane horizontal', 'horizontal'), pool(loc('Pool dọc'), 'bpmn pool lanes swimlane vertical', 'vertical')]],
  ];
  if (api.library) for (const [cat, list] of items) api.library.add(cat, list);
  else (api.libraryQueue ||= []).push(...items);
});
