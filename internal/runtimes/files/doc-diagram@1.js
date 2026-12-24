(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const NS = 'http://www.w3.org/2000/svg';
  const MAX_SOURCE = 20000, MAX_NODES = 200, MAX_LINKS = 300, MAX_ELEMENTS = 4000, MAX_BUILD_MS = 1500;
  const PAD = 16, LINE = 18, CH = 8, HEAD = 34, STEREO = 16, ROW = 26, GAP = 8, LIFE_HEAD = 40;
  const { __wbDiagram: Parse, __wbMermaid: Build, __wbCore: K } = window;
  if (!Parse || !Build || !K) return;
  const SENT = { sync: 'arrow', async: 'open', return: 'open', create: 'open' };
  const str = (v) => (typeof v === 'string' ? v : '');
  const at = (q) => q.map((v) => Math.round(v * 10) / 10).join(',');

  function canvas() {
    let left = MAX_ELEMENTS;
    const make = (tag, attrs, parent, text) => {
      if (--left < 0) throw new Error(loc('Sơ đồ quá lớn để vẽ trong tài liệu.'));
      const n = document.createElementNS(NS, tag);
      for (const [k, v] of Object.entries(attrs)) n.setAttribute(k, v);
      if (text != null) n.append(document.createTextNode(text));
      parent?.append(n);
      return n;
    };
    return { s: make, used: () => MAX_ELEMENTS - left };
  }

  function lines(s, parent, text, x, y, attrs = {}) {
    const all = str(text).split('\n');
    all.forEach((t, i) => s('text', { x, y: y + (i - (all.length - 1) / 2) * LINE, 'text-anchor': 'middle', 'dominant-baseline': 'central', ...attrs }, parent, t));
  }
  const fit = (text, w) => (text.length * CH > w ? text.slice(0, Math.max(1, Math.floor(w / CH) - 1)) + '…' : text);

  const poly = (...pts) => ['polygon', { points: pts.map(at).join(' ') }];
  const OUTLINES = {
    'flow.terminator': ({ x, y, w, h }) => ['rect', { x, y, width: w, height: h, rx: h / 2 }],
    rounded: ({ x, y, w, h }) => ['rect', { x, y, width: w, height: h, rx: 12 }],
    'flow.decision': ({ x, y, w, h }) => poly([x + w / 2, y], [x + w, y + h / 2], [x + w / 2, y + h], [x, y + h / 2]),
    'flow.connector': ({ x, y, w, h }) => ['ellipse', { cx: x + w / 2, cy: y + h / 2, rx: w / 2, ry: h / 2 }],
    'flow.data': ({ x, y, w, h }) => poly([x + 16, y], [x + w, y], [x + w - 16, y + h], [x, y + h]),
    'flow.manual-input': ({ x, y, w, h }) => poly([x, y + 14], [x + w, y], [x + w, y + h], [x, y + h]),
    'flow.preparation': ({ x, y, w, h }) => poly([x + 16, y], [x + w - 16, y], [x + w, y + h / 2], [x + w - 16, y + h], [x + 16, y + h], [x, y + h / 2]),
    'flow.offpage': ({ x, y, w, h }) => poly([x, y], [x + w, y], [x + w, y + h - 16], [x + w / 2, y + h], [x, y + h - 16]),
    'flow.database': ({ x, y, w, h }) => ['path', { d: `M${x} ${y + 10}a${w / 2} 10 0 0 1 ${w} 0v${h - 20}a${w / 2} 10 0 0 1 ${-w} 0z` }],
  };
  const DETAILS = {
    'flow.predefined': ({ x, y, w, h }) => `M${x + 10} ${y}v${h}M${x + w - 10} ${y}v${h}`,
    'flow.database': ({ x, y, w }) => `M${x} ${y + 10}a${w / 2} 10 0 0 0 ${w} 0`,
  };
  const DRAW = {
    shape(s, g, el) {
      const [tag, attrs] = OUTLINES[el.kind]?.(el) || ['rect', { x: el.x, y: el.y, width: el.w, height: el.h, rx: 3 }];
      s(tag, { ...attrs, class: el.kind === 'uml.note' ? 'dg-note' : 'dg-box' }, g);
      if (DETAILS[el.kind]) s('path', { d: DETAILS[el.kind](el), class: 'dg-line' }, g);
      lines(s, g, el.text, el.x + el.w / 2, el.y + el.h / 2);
    },
    container(s, g, el) {
      s('rect', { x: el.x, y: el.y, width: el.w, height: el.h, rx: 8, class: 'dg-group' }, g);
      lines(s, g, fit(str(el.text), el.w), el.x + el.w / 2, el.y + 16, { class: 'dg-strong' });
    },
    frame(s, g, el) {
      s('rect', { x: el.x, y: el.y, width: el.w, height: el.h, class: 'dg-frame' }, g);
      lines(s, g, fit([el.text, el.label].filter(Boolean).join(' · '), el.w), el.x + 8, el.y + 14, { 'text-anchor': 'start', class: 'dg-strong' });
      (el.dividers || []).forEach((d, i) => {
        const y = el.y + d;
        s('path', { d: `M${el.x} ${y}h${el.w}`, class: 'dg-line dg-dash' }, g);
        if (el.guards?.[i]) lines(s, g, fit(str(el.guards[i]), el.w), el.x + 8, y + 14, { 'text-anchor': 'start' });
      });
    },
    lifeline(s, g, el) {
      const cx = el.x + el.w / 2;
      s('path', { d: `M${cx} ${el.y + LIFE_HEAD}V${el.y + el.h}`, class: 'dg-line dg-dash' }, g);
      s('rect', { x: el.x, y: el.y, width: el.w, height: LIFE_HEAD, rx: el.kind === 'actor' ? LIFE_HEAD / 2 : 4, class: 'dg-box' }, g);
      lines(s, g, el.text, cx, el.y + LIFE_HEAD / 2, { class: 'dg-strong' });
      for (const [from, to] of el.activations || []) s('rect', { x: cx - 5, y: el.y + from, width: 10, height: Math.max(4, to - from), class: 'dg-box' }, g);
    },
    record(s, g, el) {
      const head = HEAD + (el.stereotype ? STEREO : 0), cx = el.x + el.w / 2;
      s('rect', { x: el.x, y: el.y, width: el.w, height: el.h, rx: 4, class: 'dg-box' }, g);
      if (el.stereotype) lines(s, g, fit(`«${el.stereotype}»`, el.w), cx, el.y + 13);
      lines(s, g, fit(str(el.title), el.w), cx, el.y + head - HEAD / 2, { class: 'dg-strong' });
      let y = el.y + head;
      for (const rows of el.sections || []) {
        s('path', { d: `M${el.x} ${y}h${el.w}`, class: 'dg-line' }, g);
        rows.forEach((r, i) => lines(s, g, fit((r.key ? r.key + ' ' : '') + str(r.text), el.w - 20), el.x + 10, y + GAP / 2 + (i + 0.5) * ROW, { 'text-anchor': 'start' }));
        y += GAP + rows.length * ROW;
      }
    },
  };

  function head(s, g, tip, from, kind) {
    const len = Math.hypot(tip[0] - from[0], tip[1] - from[1]) || 1, ux = (tip[0] - from[0]) / len, uy = (tip[1] - from[1]) / len;
    const p = (back, side = 0) => [tip[0] - ux * back - uy * side, tip[1] - uy * back + ux * side];
    const shape = (tag, cls, ...pts) => s(tag, { points: pts.map(at).join(' '), class: cls }, g);
    const bar = (d) => shape('polyline', 'dg-line', p(d, 6), p(d, -6));
    const ring = (d, cls = 'dg-hollow') => s('circle', { cx: p(d)[0], cy: p(d)[1], r: 4, class: cls }, g);
    const crow = () => shape('polyline', 'dg-line', p(0, 6), p(11), p(0, -6));
    const diamond = (cls) => shape('polygon', cls, tip, p(8, 5), p(16), p(8, -5));
    ({
      arrow: () => shape('polygon', 'dg-solid', tip, p(10, 5), p(10, -5)), open: () => shape('polyline', 'dg-line', p(10, 5), tip, p(10, -5)),
      triangle: () => shape('polygon', 'dg-hollow', tip, p(12, 7), p(12, -7)), diamond: () => diamond('dg-solid'), 'diamond-open': () => diamond('dg-hollow'),
      circle: () => ring(4, 'dg-solid'), 'circle-open': () => ring(4), bar: () => bar(7), 'crow-many': crow, 'crow-one': () => { bar(5); bar(9); },
      'crow-one-many': () => { crow(); bar(15); }, 'crow-zero-many': () => { crow(); ring(15); }, 'crow-zero-one': () => { bar(5); ring(13); },
    })[kind]?.();
  }
  function middle(pts) {
    const segs = pts.slice(1).map((q, i) => Math.hypot(q[0] - pts[i][0], q[1] - pts[i][1]));
    let rest = segs.reduce((a, b) => a + b, 0) / 2, i = 0;
    while (i < segs.length - 1 && rest > segs[i]) rest -= segs[i++];
    const f = segs[i] ? rest / segs[i] : 0;
    return [0, 1].map((k) => pts[i][k] + (pts[i + 1][k] - pts[i][k]) * f);
  }
  function arrow(s, g, labels, el, pts) {
    const dash = el.lineStyle === 'dashed' || el.msg === 'return' || el.msg === 'create';
    s('polyline', { points: pts.map(at).join(' '), class: 'dg-line' + (dash ? ' dg-dash' : '') + (el.strokeWidth > 2 ? ' dg-thick' : '') }, g);
    head(s, g, pts[0], pts[1], str(el.headStart));
    head(s, g, pts.at(-1), pts.at(-2), str(el.headEnd) || SENT[el.msg]);
    if (el.label) lines(s, labels, el.label, ...middle(pts), { class: 'dg-label' });
  }

  function layout(source) {
    const model = Parse.parse(source);
    if (model.error) throw new Error(model.error);
    if (model.count > MAX_NODES || model.links > MAX_LINKS) throw new Error(loc('Sơ đồ quá lớn để vẽ trong tài liệu: tối đa {0} nút và {1} liên kết.', MAX_NODES, MAX_LINKS));
    const started = performance.now(), { items, skipped } = Build.build(model);
    if (performance.now() - started > MAX_BUILD_MS) throw new Error(loc('Sơ đồ quá lớn để vẽ trong tài liệu.'));
    const boxes = new Map();
    for (const { key, el } of items) if (el.type !== 'arrow') boxes.set(key, el.type === 'record' ? { ...el, h: Build.recordHeight(el) } : el);
    const routes = items.filter(({ el }) => el.type === 'arrow' && boxes.has(el.from) && boxes.has(el.to))
      .map(({ el }) => ({ el, pts: K.routeConnector(boxes.get(el.from), boxes.get(el.to), el) })).filter((r) => r.pts?.length > 1);
    return { boxes, routes, back: new Set(items.filter((i) => i.back).map((i) => i.key)), skipped: skipped || model.skipped || 0 };
  }
  function bounds(boxes, routes) {
    const b = [Infinity, Infinity, -Infinity, -Infinity];
    const add = (x, y) => { b[0] = Math.min(b[0], x); b[1] = Math.min(b[1], y); b[2] = Math.max(b[2], x); b[3] = Math.max(b[3], y); };
    for (const { x, y, w, h } of boxes.values()) add(x, y), add(x + w, y + h);
    for (const { el, pts } of routes) {
      for (const q of pts) add(...q);
      if (!el.label) continue;
      const [x, y] = middle(pts), w = Math.max(...el.label.split('\n').map((t) => t.length)) * CH / 2;
      add(x - w, y - LINE / 2), add(x + w, y + LINE / 2);
    }
    return b;
  }

  function draw(source) {
    if (source.length > MAX_SOURCE) return { error: loc('Sơ đồ quá dài: tối đa {0} ký tự.', MAX_SOURCE) };
    try {
      const { boxes, routes, back, skipped } = layout(source);
      if (!boxes.size) return { error: loc('Sơ đồ chưa có gì để vẽ.') };
      const { s, used } = canvas(), [x0, y0, x1, y1] = bounds(boxes, routes), w = Math.ceil(x1 - x0 + PAD * 2), h = Math.ceil(y1 - y0 + PAD * 2);
      const names = [...boxes.values()].map((el) => str(el.title) || str(el.text)).filter(Boolean).join(', ').replace(/\s+/g, ' ');
      const svg = s('svg', { viewBox: `${x0 - PAD} ${y0 - PAD} ${w} ${h}`, width: w, height: h, role: 'img', 'aria-label': loc('Sơ đồ: {0}', names.slice(0, 500)) });
      const under = s('g', {}, svg), arrows = s('g', {}, svg), over = s('g', {}, svg), labels = s('g', {}, svg);
      for (const [key, el] of boxes) DRAW[el.type]?.(s, back.has(key) || el.type === 'lifeline' ? under : over, el);
      for (const { el, pts } of routes) arrow(s, arrows, labels, el, pts);
      return { node: svg, size: used(), note: skipped ? loc('Đã bỏ qua {0} dòng chưa hỗ trợ.', skipped) : '' };
    } catch (err) {
      return { error: String(err?.message || err) };
    }
  }

  window.DocDiagram = { draw };
})();
