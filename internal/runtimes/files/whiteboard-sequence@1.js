window.Whiteboard.register((api) => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const { h, s, num, str, isObj, clamp, colorOf, FILLS, STROKES } = api;
  const HEAD = 40, ACTOR_HEAD = 64, BAR = 12, NEAR = 8, MIN_BAR = 10, NEW_BAR = 60;
  const LIFE_W = 120, LIFE_H = 320, FRAME_W = 360, FRAME_H = 200, TAG_H = 22, EDGE = 8, DIVIDER_NEAR = 4, MIN_SECTION = 10;
  const SELF_LOOP = 40, SELF_DROP = 30, MAX_ITEMS = 50;
  const round = (v) => Math.round(v * 1e4) / 1e4;
  const isLife = (el) => isObj(el) && el.type === 'lifeline';
  const isFrame = (el) => isObj(el) && el.type === 'frame';

  const headH = (el) => (el.kind === 'actor' ? ACTOR_HEAD : HEAD);
  function lifeBox(el) {
    const w = Math.max(num(el.w, LIFE_W), 20);
    return { x: num(el.x, 0), y: num(el.y, 0), w, h: Math.max(num(el.h, LIFE_H), headH(el) + MIN_BAR) };
  }
  const bodyLen = (el) => lifeBox(el).h - headH(el);
  function bars(el) {
    const L = bodyLen(el);
    return (Array.isArray(el.activations) ? el.activations : [])
      .map((a) => (Array.isArray(a) ? [num(a[0], NaN), num(a[1], NaN)] : [NaN, NaN]))
      .map(([a, b]) => (Number.isFinite(a) && Number.isFinite(b) ? [clamp(Math.min(a, b), 0, L), clamp(Math.max(a, b), 0, L)] : null));
  }

  function lifeHit(el, x, y) {
    const b = lifeBox(el), cx = b.x + b.w / 2;
    if (x >= b.x && x <= b.x + b.w && y >= b.y && y <= b.y + headH(el)) return true;
    return Math.abs(x - cx) <= NEAR && y >= b.y && y <= b.y + b.h;
  }

  function drawActor(svg, w) {
    const cx = w / 2, g = s('g', { class: 'wb-seq-actor', fill: 'none', 'stroke-width': 2, 'stroke-linecap': 'round' }, svg);
    g.style.stroke = STROKES.ink;
    s('circle', { cx, cy: 9, r: 8 }, g);
    s('path', { d: `M${cx},17 V35 M${cx - 13},23 H${cx + 13} M${cx},35 L${cx - 10},48 M${cx},35 L${cx + 10},48` }, g);
  }

  function drawLife(n, el) {
    const b = lifeBox(el), hh = headH(el), cx = b.w / 2, svg = s('svg', { width: b.w, height: b.h, class: 'wb-seq-svg' }, n);
    const line = s('line', { x1: cx, y1: hh, x2: cx, y2: b.h, 'stroke-width': 1.5, 'stroke-dasharray': '6 5', class: 'wb-seq-life' }, svg);
    line.style.stroke = STROKES.ink;
    for (const bar of bars(el)) {
      if (!bar) continue;
      const r = s('rect', { x: cx - BAR / 2, y: hh + bar[0], width: BAR, height: bar[1] - bar[0], 'stroke-width': 1.5, class: 'wb-seq-bar' }, svg);
      r.style.fill = FILLS.white;
      r.style.stroke = STROKES.ink;
    }
    if (el.kind === 'actor') drawActor(svg, b.w);
    else {
      const r = s('rect', { x: 1, y: 1, width: b.w - 2, height: HEAD - 2, rx: 4, 'stroke-width': 1.5, class: 'wb-seq-head' }, svg);
      r.style.fill = colorOf(el.color, 'fill') || FILLS.blue;
      r.style.stroke = STROKES.ink;
    }
    const label = h('div', 'wb-seq-text' + (el.kind === 'actor' ? ' wb-seq-under' : ''), n);
    label.style.width = b.w + 'px';
    label.textContent = str(el.text);
  }

  function frameBox(el) {
    return { x: num(el.x, 0), y: num(el.y, 0), w: Math.max(num(el.w, FRAME_W), 40), h: Math.max(num(el.h, FRAME_H), TAG_H + MIN_SECTION) };
  }
  const tagW = (el) => clamp([...str(el.text)].length * 8 + 22, 48, 240);
  const dividers = (el) => (Array.isArray(el.dividers) ? el.dividers : []).map((d) => clamp(num(d, 0), TAG_H, frameBox(el).h - MIN_SECTION));

  function frameHit(el, x, y) {
    const b = frameBox(el);
    if (x < b.x - EDGE || x > b.x + b.w + EDGE || y < b.y - EDGE || y > b.y + b.h + EDGE) return false;
    if (x < b.x + EDGE || x > b.x + b.w - EDGE || y < b.y + EDGE || y > b.y + b.h - EDGE) return true;
    if (x <= b.x + tagW(el) && y <= b.y + TAG_H) return true;
    return dividers(el).some((d) => Math.abs(y - b.y - d) <= DIVIDER_NEAR);
  }

  function ftext(n, text, x, y, cls) {
    const t = h('div', 'wb-seq-ftext ' + cls, n);
    t.style.left = x + 'px';
    t.style.top = y + 'px';
    t.textContent = text;
  }

  function drawFrame(n, el) {
    const b = frameBox(el), tw = tagW(el), svg = s('svg', { width: b.w, height: b.h, class: 'wb-seq-svg' }, n);
    const box = s('rect', { x: 0, y: 0, width: b.w, height: b.h, fill: 'none', 'stroke-width': 1.5 }, svg);
    box.style.stroke = STROKES.ink;
    const tag = s('path', { d: `M0,0 H${tw} V${TAG_H - 7} L${tw - 8},${TAG_H} H0 Z`, 'stroke-width': 1.5, class: 'wb-seq-tag' }, svg);
    tag.style.fill = FILLS.white;
    tag.style.stroke = STROKES.ink;
    for (const d of dividers(el)) {
      const l = s('line', { x1: 0, y1: d, x2: b.w, y2: d, 'stroke-width': 1.5, 'stroke-dasharray': '7 5', class: 'wb-seq-divider' }, svg);
      l.style.stroke = STROKES.ink;
    }
    ftext(n, str(el.text), 6, 3, 'wb-seq-kind');
    if (str(el.label)) ftext(n, str(el.label), tw + 8, 3, 'wb-seq-guard');
    const guards = Array.isArray(el.guards) ? el.guards : [];
    dividers(el).forEach((d, i) => { if (str(guards[i])) ftext(n, str(guards[i]), 8, d + 3, 'wb-seq-guard'); });
  }

  api.addRenderer('lifeline', { draw: drawLife, box: lifeBox, hit: lifeHit, resizable: true, color: 'fill', edit: 'text', keepAnchors: true });
  api.addRenderer('frame', { draw: drawFrame, box: frameBox, hit: frameHit, resizable: true, container: true, edit: 'text' });

  api.on('editor', ({ ta, el }) => {
    if (isLife(el)) {
      const b = lifeBox(el);
      Object.assign(ta.style, { top: b.y + (el.kind === 'actor' ? 48 : 10) + 'px', left: b.x + 'px', width: b.w + 'px', textAlign: 'center' });
    } else if (isFrame(el)) {
      const b = frameBox(el);
      Object.assign(ta.style, { top: b.y + 2 + 'px', left: b.x + 4 + 'px', width: Math.max(tagW(el), 80) + 'px' });
    }
  });

  function fieldDrag(id, fieldFor) {
    return () => {
      const before = api.state, el = before.elements?.[id];
      if (!isObj(el)) return {};
      let ops = null;
      return {
        move(p) {
          ops = [api.patchOp(id, fieldFor(el, p))];
          api.drag(ops);
        },
        end() {
          api.flushDrag();
          if (ops) api.commit(before, ops);
        },
        cancel() {
          api.dropDrag();
          if (ops && isObj(api.elements[id])) api.edit([api.patchOp(id, fieldFor(el, null))]);
        },
      };
    };
  }

  function barEnd(i, top) {
    return (el, p) => {
      const list = bars(el), [y0, y1] = list[i], L = bodyLen(el);
      if (!p) return { activations: el.activations };
      const rel = Math.round(p.y - lifeBox(el).y - headH(el));
      list[i] = top ? [clamp(rel, 0, y1 - MIN_BAR), y1] : [y0, clamp(rel, y0 + MIN_BAR, L)];
      return { activations: list.filter(Boolean) };
    };
  }

  function dividerAt(i) {
    return (el, p) => {
      if (!p) return { dividers: el.dividers };
      const list = dividers(el);
      list[i] = Math.round(clamp(p.y - frameBox(el).y, TAG_H, frameBox(el).h - MIN_SECTION));
      return { dividers: list };
    };
  }

  api.addHandles((ids, add) => {
    const id = ids.length === 1 ? ids[0] : null, el = id && api.elements[id];
    if (!isObj(el) || el.locked) return;
    if (isLife(el)) {
      const b = lifeBox(el), cx = b.x + b.w / 2, top = b.y + headH(el);
      bars(el).forEach((bar, i) => {
        if (!bar) return;
        add(cx, top + bar[0], fieldDrag(id, barEnd(i, true)), 'wb-seq-bar-end');
        add(cx, top + bar[1], fieldDrag(id, barEnd(i, false)), 'wb-seq-bar-end');
      });
    } else if (isFrame(el)) {
      const b = frameBox(el);
      dividers(el).forEach((d, i) => add(b.x + b.w / 2, b.y + d, fieldDrag(id, dividerAt(i)), 'wb-seq-divider-end'));
    }
  });

  let pickY = null;
  document.addEventListener('pointerdown', (e) => {
    if (e.target?.closest?.('.wb-ui')) return;
    pickY = api.toBoard(e.clientX, e.clientY).y;
  });

  function patch(id, fields) {
    const before = api.state, ops = [api.patchOp(id, fields)];
    api.edit(ops);
    api.commit(before, ops);
  }

  function pickedRel(el) {
    const b = lifeBox(el);
    return pickY != null && pickY >= b.y && pickY <= b.y + b.h ? pickY - b.y - headH(el) : null;
  }

  function addBar(id, el) {
    const list = bars(el).filter(Boolean), L = bodyLen(el);
    if (list.length >= MAX_ITEMS) return api.toast(loc('Đã đủ 50 thanh kích hoạt'));
    const rel = pickedRel(el) ?? (list.length ? Math.max(...list.map((b) => b[1])) + MIN_BAR : 0);
    const y0 = Math.round(clamp(rel, 0, L - MIN_BAR));
    patch(id, { activations: [...list, [y0, Math.round(Math.min(y0 + NEW_BAR, L))]] });
  }

  function removeBar(id, el) {
    const list = bars(el).filter(Boolean), rel = pickedRel(el);
    if (!list.length) return;
    const at = rel == null ? -1 : list.findIndex(([a, b]) => rel >= a && rel <= b);
    list.splice(at < 0 ? list.length - 1 : at, 1);
    patch(id, { activations: list.length ? list : null });
  }

  function addDivider(id, el) {
    const list = dividers(el), b = frameBox(el);
    if (list.length >= MAX_ITEMS) return api.toast(loc('Đã đủ 50 nhánh'));
    const last = list.length ? Math.max(...list) : TAG_H, guards = Array.isArray(el.guards) ? el.guards.slice(0, list.length) : [];
    while (guards.length < list.length) guards.push('');
    patch(id, { dividers: [...list, Math.round((last + b.h) / 2)], guards: [...guards, ''] });
  }

  function removeDivider(id, el) {
    const list = dividers(el);
    if (!list.length) return;
    const guards = Array.isArray(el.guards) ? el.guards.slice(0, list.length - 1) : [];
    patch(id, { dividers: list.length > 1 ? list.slice(0, -1) : null, guards: guards.length ? guards : null });
  }

  function setGuard(id, el, i, value) {
    if (i < 0) return patch(id, { label: value || null });
    const guards = Array.isArray(el.guards) ? el.guards.map(str) : [];
    while (guards.length <= i) guards.push('');
    guards[i] = value;
    patch(id, { guards });
  }

  const panel = h('div', 'wb-seq-panel');
  let panelKey = '';

  function button(label, glyph, fn) {
    const b = h('button', 'wb-seq-btn', panel);
    b.type = 'button';
    b.title = label;
    b.setAttribute('aria-label', label);
    b.textContent = glyph;
    b.addEventListener('click', () => {
      b.blur();
      const id = api.selection[0], el = api.elements[id];
      if (isObj(el)) fn(id, el);
    });
  }

  function input(id, label, value, fn) {
    const i = h('input', 'wb-seq-input', panel);
    i.type = 'text';
    i.maxLength = 2000;
    i.placeholder = label;
    i.setAttribute('aria-label', label);
    i.value = value;
    i.addEventListener('change', () => {
      const el = api.elements[id];
      if (isFrame(el)) fn(id, el, i.value);
    });
    return i;
  }

  function buildFrame(fid, el) {
    input(fid, loc('Loại khung'), str(el.text), (id, cur, v) => patch(id, { text: v }));
    input(fid, loc('Điều kiện nhánh 1'), str(el.label), (id, cur, v) => setGuard(id, cur, -1, v));
    const guards = Array.isArray(el.guards) ? el.guards : [];
    dividers(el).forEach((_, i) => input(fid, loc(`Điều kiện nhánh {0}`, i + 2), str(guards[i]), (id, cur, v) => setGuard(id, cur, i, v)));
    button(loc('Thêm nhánh'), loc('+ nhánh'), addDivider);
    button(loc('Xoá nhánh cuối'), loc('− nhánh'), removeDivider);
  }

  api.addPanel(panel, (ids) => {
    const el = ids.length === 1 ? api.elements[ids[0]] : null;
    if (!isLife(el) && !isFrame(el)) {
      panelKey = '';
      return false;
    }
    if (el.locked) return false;
    const key = ids[0] + '|' + el.type + '|' + (isFrame(el) ? dividers(el).length + '|' + str(el.text) + '|' + str(el.label) + '|' + JSON.stringify(el.guards || []) : '');
    if (key !== panelKey && !panel.contains(document.activeElement)) {
      panelKey = key;
      panel.replaceChildren();
      if (isLife(el)) {
        button(loc('Thêm thanh kích hoạt'), '+ ▮', addBar);
        button(loc('Xoá thanh kích hoạt'), '− ▮', removeBar);
      } else buildFrame(ids[0], el);
    }
    return true;
  });

  function lifelineAt(p) {
    let found = null;
    for (const [id, el] of Object.entries(api.elements)) {
      if (!isLife(el)) continue;
      const b = lifeBox(el), cx = b.x + b.w / 2;
      if (p.y >= b.y && p.y <= b.y + b.h && Math.abs(p.x - cx) <= Math.max(b.w / 2, NEAR)) found = { id, el, b, cx };
    }
    return found;
  }

  const fy = (l, y) => [0.5, round(clamp((y - l.b.y) / l.b.h, 0, 1))];

  function message(src, dst, y) {
    const el = { type: 'arrow', from: src.id, to: dst.id, fromAt: fy(src, y), msg: 'sync', route: 'straight' };
    if (src.id !== dst.id) return { ...el, toAt: fy(dst, y) };
    const y2 = Math.min(y + SELF_DROP, src.b.y + src.b.h), x = Math.round(src.cx + SELF_LOOP);
    return { ...el, toAt: fy(src, y2), points: [[x, Math.round(y)], [x, Math.round(y2)]] };
  }

  api.addTool({
    id: 'message', label: loc('Tin nhắn'), glyph: '⇢', mobile: 'more',
    gesture(p0) {
      const src = lifelineAt(p0);
      if (!src) {
        api.toast(loc('Kéo từ một đường đời sang đường đời khác'));
        return {};
      }
      return {
        move(p) { api.tmp(api.drawEl({ type: 'arrow', from: [src.cx, p0.y], to: [p.x, p0.y] })); },
        end(moved, p) {
          api.tmp();
          const dst = moved ? lifelineAt(p) : src;
          if (!dst) return;
          const before = api.state, { id, ops } = api.create(message(src, dst, p0.y));
          api.commit(before, ops);
          api.setTool('select');
          api.select([id]);
        },
        cancel() { api.tmp(); },
      };
    },
  });

  const items = [
    { name: 'Lifeline', en: loc('lifeline object sequence đường đời đối tượng'), el: { type: 'lifeline', w: LIFE_W, h: LIFE_H, text: loc('Đối tượng') } },
    { name: 'Actor (sequence)', en: loc('actor sequence tác nhân'), el: { type: 'lifeline', kind: 'actor', w: 100, h: LIFE_H, text: loc('Tác nhân') } },
    { name: 'Khung alt/loop', en: 'frame fragment alt loop opt par khung', el: { type: 'frame', w: FRAME_W, h: FRAME_H, text: 'alt', label: loc('[điều kiện]'), dividers: [110], guards: [loc('[ngược lại]')] } },
  ];
  if (api.library) api.library.add('UML', items);
  else (api.libraryQueue ||= []).push(['UML', items]);
});
