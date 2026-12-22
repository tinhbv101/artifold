(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const K = window.__wbCore;
  const { HEX, str, parseInline, dims, KINDS, SHAPES, colorOf, FILLS, STROKES, fontPx, num, tableParts, tableSize, isObj, IMG,
    strokePoints, MSG, HEAD_KINDS, clamp, DECOR, TYPES } = K;
  // ---- DOM ----
  const NS = 'http://www.w3.org/2000/svg';
  function h(tag, cls, parent) {
    const n = document.createElement(tag);
    if (cls) n.className = cls;
    parent?.append(n);
    return n;
  }
  function s(tag, attrs, parent) {
    const n = document.createElementNS(NS, tag);
    for (const k in attrs) n.setAttribute(k, attrs[k]);
    parent?.append(n);
    return n;
  }

  const align = (v, d) => (v === 'left' || v === 'center' || v === 'right' ? v : d);

  // Dark text on light fills, white on dark custom fills.
  function inkOn(fill) {
    if (!HEX.test(fill)) return '#2b2622';
    const [r, g, b] = [1, 3, 5].map((i) => parseInt(fill.slice(i, i + 2), 16));
    return 0.299 * r + 0.587 * g + 0.114 * b < 115 ? '#ffffff' : '#2b2622';
  }

  const liftable = () => globalThis.CSS?.supports?.('color', 'oklch(from #000 max(l, .5) c h)');
  function onPaper(c) {
    const v = colorOf(c, 'stroke');
    return v && HEX.test(v) && liftable() ? `oklch(from ${v} max(l, var(--tp-min-l)) c h)` : v;
  }

  // Text with inline marks and list lines, built from text nodes only.
  function fillText(div, text) {
    div.replaceChildren();
    for (const line of str(text).split('\n')) {
      const row = h('div', 'wb-line', div);
      const li = /^(- |(\d{1,3})\. )/.exec(line);
      if (li) {
        row.classList.add('wb-li');
        row.dataset.mark = li[2] ? li[2] + '.' : '•';
      }
      for (const t of parseInline(li ? line.slice(li[0].length) : line)) {
        if (t.t === 'text') {
          row.append(t.s);
          continue;
        }
        const n = h(t.t === 'link' ? 'a' : t.t === 'code' ? 'code' : t.t === 'i' ? 'em' : 'strong', '', row);
        n.textContent = t.s;
        if (t.t === 'bi') n.style.fontStyle = 'italic';
        if (t.t === 'link') {
          n.href = t.href;
          n.target = '_blank';
          n.rel = 'noopener noreferrer';
        }
      }
    }
  }

  function sized(n, el) {
    const [w, hh] = dims(el);
    n.style.width = w + 'px';
    n.style.height = hh + 'px';
    return [w, hh];
  }

  function drawShape(n, el) {
    const [w, hh] = sized(n, el);
    const kind = KINDS.has(el.kind) || Object.hasOwn(SHAPES, el.kind) ? el.kind : 'rounded';
    const fill = el.hollow ? 'none' : colorOf(el.color, 'fill') || FILLS.green;
    const sv = s('svg', { width: w, height: hh }, n);
    let shp;
    if (SHAPES[kind]) shp = SHAPES[kind].draw(sv, w, hh, el);
    else if (kind === 'ellipse') shp = s('ellipse', { cx: w / 2, cy: hh / 2, rx: Math.max(w / 2 - 1, 0), ry: Math.max(hh / 2 - 1, 0) }, sv);
    else if (kind === 'diamond') shp = s('polygon', { points: `${w / 2},1 ${w - 1},${hh / 2} ${w / 2},${hh - 1} 1,${hh / 2}` }, sv);
    else {
      const rx = kind === 'rect' ? 2 : kind === 'pill' ? hh / 2 : Math.min(12, hh / 4);
      shp = s('rect', { x: 1, y: 1, width: Math.max(w - 2, 0), height: Math.max(hh - 2, 0), rx }, sv);
    }
    shp.style.fill = fill;
    shp.style.stroke = (el.hollow ? onPaper(el.stroke) : colorOf(el.stroke, 'stroke')) || (el.hollow ? STROKES.ink : 'rgb(0 0 0 / .14)');
    shp.setAttribute('stroke-width', el.stroke ? 2 : 1.5);
    if (!str(el.text)) return;
    const label = h('div', 'wb-label', n);
    if (kind === 'diamond' || kind === 'ellipse' || SHAPES[kind]?.inset) label.classList.add('wb-inset');
    label.style.fontSize = fontPx(el.size, 15) + 'px';
    label.style.textAlign = align(el.textAlign, 'center');
    label.style.color = el.hollow ? 'var(--wb-ink)' : inkOn(fill);
    fillText(label, el.text);
  }

  function drawText(n, el) {
    n.classList.add('wb-text');
    n.style.fontSize = fontPx(el.size, 16) + 'px';
    n.style.textAlign = align(el.textAlign, 'left');
    const c = onPaper(el.color);
    if (c) n.style.color = c;
    if (num(el.wrap, 0) > 0) {
      n.classList.add('wb-wrap');
      n.style.width = el.wrap + 'px';
    }
    if (str(el.text)) fillText(n, el.text);
    else {
      n.classList.add('wb-ph');
      n.textContent = str(el.placeholder) || ' ';
    }
  }

  function drawSection(n, el) {
    sized(n, el);
    n.classList.add('wb-section');
    const c = colorOf(el.color, 'fill');
    if (c) {
      n.style.background = `color-mix(in srgb, ${c} var(--wb-tint), transparent)`;
      n.style.borderColor = c;
    }
    h('div', 'wb-title', n).textContent = str(el.text);
  }

  function drawTable(n, el) {
    n.classList.add('wb-table');
    const { cols, rows } = tableParts(el);
    const t = h('table', '', n), cg = h('colgroup', '', t), body = h('tbody', '', t);
    t.style.fontSize = fontPx(el.size, 14) + 'px';
    t.style.textAlign = align(el.textAlign, 'left');
    // Fixed layout needs the table width, else columns collapse.
    t.style.width = tableSize(el).w + 'px';
    for (const [, c] of cols) h('col', '', cg).style.width = Math.max(num(c.w, 120), 0) + 'px';
    for (const [rid, r] of rows) {
      const tr = h('tr', num(r.at, 0) === 1 ? 'wb-th' : '', body);
      for (const [cid] of cols) {
        const td = h('td', '', tr);
        fillText(td, Object.hasOwn(r, cid) ? r[cid] : '');
        const f = colorOf(isObj(el.fills) && isObj(el.fills[rid]) ? el.fills[rid][cid] : null, 'fill');
        if (f) {
          td.style.background = f;
          td.style.color = inkOn(f);
        }
      }
    }
  }

  function drawImage(n, el) {
    sized(n, el);
    if (typeof el.src !== 'string' || !IMG.test(el.src)) return drawUnknown(n, el, loc('Ảnh không hỗ trợ'));
    n.classList.add('wb-img');
    const img = h('img', '', n);
    img.alt = str(el.alt);
    img.draggable = false;
    img.src = el.src;
  }

  function drawStroke(n, el) {
    const p = strokePoints(el);
    if (!p.length) return;
    const pt = (q) => `${q[0]},${q[1]}`;
    let d = 'M' + pt(p[0]);
    if (p.length < 3) d += p.slice(1).map((q) => ' L' + pt(q)).join('');
    else {
      // Quadratic curves through midpoints smooth the pen line.
      for (let i = 1; i < p.length - 1; i++) d += ` Q${pt(p[i])} ${(p[i][0] + p[i + 1][0]) / 2},${(p[i][1] + p[i + 1][1]) / 2}`;
      d += ' L' + pt(p.at(-1));
    }
    const path = s('path', { d, fill: 'none', 'stroke-linecap': 'round', 'stroke-linejoin': 'round', 'stroke-width': Math.max(num(el.width, 3), 0.5) }, s('svg', { width: 1, height: 1 }, n));
    path.style.stroke = onPaper(el.color) || STROKES.ink;
  }

  function drawHead(g, tip, from, kind, w = 2) {
    const len = Math.hypot(tip[0] - from[0], tip[1] - from[1]) || 1, ux = (tip[0] - from[0]) / len, uy = (tip[1] - from[1]) / len;
    const r = Math.max(4, w * 1.5), l = Math.max(11, w * 4), half = l / 2;
    if (kind === 'circle') return s('circle', { cx: tip[0] - ux * r, cy: tip[1] - uy * r, r, class: 'wb-head-fill' }, g);
    if (kind === 'arrow') {
      const bx = tip[0] - ux * l, by = tip[1] - uy * l;
      return s('polygon', { points: `${tip[0]},${tip[1]} ${bx - uy * half},${by + ux * half} ${bx + uy * half},${by - ux * half}`, class: 'wb-head-fill' }, g);
    }
    const at = (d, o = 0) => [tip[0] - ux * d - uy * o, tip[1] - uy * d + ux * o];
    const shape = (tag, list, look) => {
      const n = s(tag, { points: list.map((q) => q.join(',')).join(' '), class: look === 'fill' ? 'wb-head-fill' : 'wb-head-line' + (look ? ' wb-head-hollow' : '') }, g);
      if (look !== 'fill') headStroke(n, w, look);
      return n;
    };
    const ring = (d) => headStroke(s('circle', { cx: at(d)[0], cy: at(d)[1], r, class: 'wb-head-line wb-head-hollow' }, g), w, true);
    const bar = (d) => shape('polyline', [at(d, half), at(d, -half)]);
    const crow = () => shape('polyline', [at(0, half), at(l), at(0, -half)]);
    const dl = Math.max(16, w * 6), dh = dl / 3, diamond = [tip, at(dl / 2, dh), at(dl), at(dl / 2, -dh)];
    switch (kind) {
      case 'open': return shape('polyline', [at(l, half), tip, at(l, -half)]);
      case 'triangle': return shape('polygon', [tip, at(l, half), at(l, -half)], true);
      case 'diamond': return shape('polygon', diamond, 'fill');
      case 'diamond-open': return shape('polygon', diamond, true);
      case 'circle-open': return ring(r);
      case 'bar': return bar(l * 0.6);
      case 'crow-many': return crow();
      case 'crow-one': return [bar(l * 0.45), bar(l * 0.85)];
      case 'crow-one-many': return [crow(), bar(l + 4)];
      case 'crow-zero-many': return [crow(), ring(l + r + 2)];
      case 'crow-zero-one': return [bar(l * 0.45), ring(l + r + 2)];
    }
  }

  function headStroke(n, w, hollow) {
    Object.entries({ fill: 'none', stroke: 'currentColor', 'stroke-width': w, 'stroke-linejoin': 'round', 'stroke-linecap': 'round' }).forEach(([k, v]) => n.setAttribute(k, v));
    if (hollow) n.style.fill = 'var(--wb-paper)';
    return n;
  }

  function headsOf(el) {
    const legacy = Array.isArray(el.heads) ? el.heads
      : el.head === 'both' ? ['arrow', 'arrow'] : el.head === 'none' ? ['none', 'none'] : ['none', 'arrow'];
    const msg = MSG[el.msg];
    return [el.headStart, el.headEnd].map((v, i) => (v === 'dot' ? 'circle' : HEAD_KINDS.has(v) ? v : msg ? (i ? msg[0] : 'none') : legacy[i]));
  }

  function nextPoint(pts, i, step) {
    for (let j = i + step; j >= 0 && j < pts.length; j += step) if (pts[j][0] !== pts[i][0] || pts[j][1] !== pts[i][1]) return pts[j];
    return pts[i + step] || pts[i];
  }

  const labelOf = (el) => str(el.label) || str(el.text);
  const labelT = (el) => (Number.isFinite(el.labelAt) ? clamp(el.labelAt, 0, 1) : 0.5);

  function drawArrow(n, el, pts) {
    n.classList.add('wb-arrow');
    if (!pts) return;
    const g = s('svg', { width: 1, height: 1 }, n);
    g.style.color = onPaper(el.color) || STROKES.ink;
    const line = s('polyline', { points: pts.map((q) => q.join(',')).join(' '), fill: 'none', 'stroke-width': 2, 'stroke-linejoin': 'round' }, g);
    line.style.stroke = 'currentColor';
    if (el.dash || (MSG[el.msg]?.[1] && !el.lineStyle)) line.setAttribute('stroke-dasharray', '7 6');
    const heads = headsOf(el), w = clamp(num(el.strokeWidth, 2), 0.5, 32);
    drawHead(g, pts[0], nextPoint(pts, 0, 1), heads[0], w);
    drawHead(g, pts.at(-1), nextPoint(pts, pts.length - 1, -1), heads[1], w);
    if (!labelOf(el)) return;
    const [lx, ly] = pathMid(pts, labelT(el)), lab = h('div', 'wb-arrow-label', n);
    lab.style.left = lx + 'px';
    lab.style.top = ly + 'px';
    lab.textContent = labelOf(el);
  }

  function pathMid(pts, t = 0.5) {
    const segs = pts.slice(1).map((q, i) => Math.hypot(q[0] - pts[i][0], q[1] - pts[i][1]));
    let rest = segs.reduce((a, b) => a + b, 0) * t, i = 0;
    while (i < segs.length - 1 && rest > segs[i]) rest -= segs[i++];
    const f = segs[i] ? rest / segs[i] : 0;
    return [pts[i][0] + (pts[i + 1][0] - pts[i][0]) * f, pts[i][1] + (pts[i + 1][1] - pts[i][1]) * f];
  }

  function drawUnknown(n, el, label) {
    sized(n, el);
    n.classList.add('wb-unknown');
    n.textContent = label || str(el.type).slice(0, 40) || loc('Phần tử');
  }

  function drawEl(id, el, pts) {
    const n = h('div', 'wb-el');
    n.dataset.id = id;
    if (!isObj(el)) return n;
    // Arrows and strokes draw in absolute board px from the origin.
    const at = el.type === 'arrow' || el.type === 'stroke';
    n.style.left = (at ? 0 : num(el.x, 0)) + 'px';
    n.style.top = (at ? 0 : num(el.y, 0)) + 'px';
    try {
      drawBody(n, el, id, pts);
    } catch (err) {
      report(err);
      n.replaceChildren();
      drawUnknown(n, el);
    }
    for (const d of DECOR) {
      try {
        d(n, el, id);
      } catch (err) {
        report(err);
      }
    }
    return n;
  }

  function drawBody(n, el, id, pts) {
    switch (el.type) {
      case 'shape': drawShape(n, el); break;
      case 'text': drawText(n, el); break;
      case 'container': drawSection(n, el); break;
      case 'table': drawTable(n, el); break;
      case 'image': drawImage(n, el); break;
      case 'stroke': drawStroke(n, el); break;
      case 'arrow': drawArrow(n, el, pts); break;
      default:
        if (TYPES[el.type]) TYPES[el.type].draw(n, el, id);
        else drawUnknown(n, el);
    }
  }

  function report(err) {
    if (typeof reportError === 'function') reportError(err);
  }
  Object.assign(K, { h, s, align, inkOn, onPaper, labelT, pathMid, drawEl, report });
})();
