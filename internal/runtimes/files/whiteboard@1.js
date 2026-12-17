// Artifold Whiteboard runtime: renders the page's live board in <div id="board"> and keeps it in sync via <base>/_live/.
(() => {
  const SIZES = { small: 14, body: 16, large: 28, title: 48, huge: 96 };
  const LH = 1.35, CHAR = 0.55, MINZ = 0.1, MAXZ = 4, TITLE = 28, EDGE = 8, NEAR = 6, STUB = 24, STRAIGHT = 44;
  const FILLS = { yellow: '#fbe7a1', peach: '#f9d5bd', pink: '#f5cfdc', green: '#d4e7cc', blue: '#cfe1f3', purple: '#e1d6f0', white: '#ffffff' };
  const STROKES = { ink: 'var(--wb-ink)', terracotta: '#b94e28', blue: '#3a6ea5', green: '#4f7f3a', purple: '#7051a6' };
  const HEX = /^#[0-9a-fA-F]{6}$/;
  // Same rule as the server validator; SVG goes in an <img> so its scripts never run.
  const IMG = /^data:image\/(svg\+xml|png|jpeg|webp)[;,]/;
  const KINDS = new Set(['rect', 'rounded', 'ellipse', 'diamond', 'pill']);
  const NORMAL = Object.assign(Object.create(null), { top: [0, -1], right: [1, 0], bottom: [0, 1], left: [-1, 0] });
  const ROUTES = new Set(['orthogonal', 'straight', 'curved']), CURVE_STEPS = 16, MAX_WAY = 50;
  const HEAD_KINDS = new Set(['none', 'arrow', 'open', 'triangle', 'diamond', 'diamond-open', 'circle', 'circle-open', 'crow-many', 'crow-one', 'crow-zero-many', 'crow-one-many', 'crow-zero-one', 'bar']);
  const MSG = Object.assign(Object.create(null), { sync: ['arrow', false], async: ['open', false], return: ['open', true], create: ['open', true] });
  const INLINE = /\*\*\*([^*\n]+)\*\*\*|\*\*([^*\n]+)\*\*|\*([^*\s][^*\n]*)\*|`([^`\n]+)`|\[([^\]\n]+)\]\((https?:\/\/[^)\s]+)\)/g;
  const FLUSH_MS = 100, MAX_PEN = 8000, PRESENCE_MS = 125, HEARTBEAT_MS = 10000, PEER_TTL = 30000, PUBLIC_TTL = 14 * 60000, MAX_RETRY = 5;
  const MODULES = ['shapes', 'lines', 'images', 'props', 'layout', 'nav', 'library', 'stencils', 'connectors', 'records', 'sequence', 'diagram-parse', 'mermaid'], MODULE_WAIT_MS = 2000;
  const SELF = document.currentScript?.src || document.querySelector?.('script[src*="whiteboard@1.js"]')?.src || '';
  const TYPES = Object.create(null), SHAPES = Object.create(null), DECOR = [], HIT_FRAMES = [], plugins = [];
  let pluginApi = null;

  const num = (v, d) => (Number.isFinite(v) ? v : d);
  const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);
  const str = (v) => (typeof v === 'string' ? v : typeof v === 'number' ? String(v) : '');
  const clamp = (v, lo, hi) => Math.min(Math.max(v, lo), hi);
  // Null-prototype copy, so an id or field named __proto__ stays an ordinary key.
  const dict = (src) => Object.assign(Object.create(null), src);
  const fontPx = (size, d) => (Number.isFinite(size) && size > 0 ? size : Object.hasOwn(SIZES, size) ? SIZES[size] : d);

  // Palette name or #rrggbb, else null: raw strings never reach style properties.
  function colorOf(c, kind) {
    if (typeof c !== 'string') return null;
    if (HEX.test(c)) return c;
    const map = kind === 'fill' ? FILLS : STROKES;
    return Object.hasOwn(map, c) ? map[c] : null;
  }

  // Merge rules of internal/live/store.go; returns a new state ({coll: {id: data}}) and the skipped ids.
  function applyOps(state, ops) {
    const next = dict(state), copied = new Set(), skipped = [];
    for (const o of ops) {
      const cur = next[o.coll];
      if ((o.op !== 'set' && !(cur && Object.hasOwn(cur, o.id))) || (o.op === 'patch' && !isObj(o.fields))) {
        skipped.push(o.id);
        continue;
      }
      if (!copied.has(o.coll)) {
        next[o.coll] = dict(cur);
        copied.add(o.coll);
      }
      const recs = next[o.coll];
      if (o.op === 'delete') delete recs[o.id];
      else if (o.op === 'set') recs[o.id] = o.data;
      else if (o.op === 'patch') {
        const m = dict(recs[o.id]);
        for (const [k, v] of Object.entries(o.fields)) {
          if (v === null) delete m[k];
          else m[k] = v;
        }
        recs[o.id] = m;
      }
    }
    return { state: next, skipped };
  }

  // Ops that undo `ops` when applied after them; built against a running copy of `before`, then reversed.
  function invert(ops, before) {
    let st = before;
    const out = [];
    for (const o of ops) {
      const cur = st[o.coll], had = Boolean(cur) && Object.hasOwn(cur, o.id), old = had ? cur[o.id] : undefined;
      const k = { coll: o.coll, id: o.id };
      if (o.op === 'patch') {
        if (had && isObj(o.fields)) {
          const f = dict();
          for (const key of Object.keys(o.fields)) f[key] = isObj(old) && Object.hasOwn(old, key) ? old[key] : null;
          out.push({ op: 'patch', ...k, fields: f });
        }
      } else if (had) out.push({ op: 'set', ...k, data: old });
      else if (o.op === 'set') out.push({ op: 'delete', ...k });
      st = applyOps(st, [o]).state;
    }
    return out.reverse();
  }

  const MAX_OPS = 100, MAX_BYTES = 900000;
  const opIds = (ops) => [...new Set(ops.map((o) => o.id))];

  // Local edits not yet confirmed by the stream: queued -> in flight (one batch) -> acked (until the stream reaches its seq).
  function Outbox(server, seq = 0) {
    let queue = [], inflight = null, acked = [];
    const pendingOps = () => [...acked.flatMap((b) => b.ops), ...(inflight || []), ...queue];
    function prune() {
      const done = acked.filter((b) => b.seq <= seq);
      acked = acked.filter((b) => b.seq > seq);
      return opIds(done.flatMap((b) => b.ops));
    }
    return {
      get seq() { return seq; },
      get pending() { return pendingOps().length; },
      get busy() { return inflight !== null; },
      view: () => applyOps(server, pendingOps()).state,
      push(ops) {
        for (const o of ops) {
          let last = -1;
          for (let i = queue.length - 1; i >= 0; i--) if (queue[i].coll === o.coll && queue[i].id === o.id) { last = i; break; }
          const prev = queue[last];
          // Only queued ops merge; a patch folds into the queued patch or set of the same record.
          if (o.op === 'patch' && isObj(o.fields) && prev?.op === 'patch') queue[last] = { ...prev, fields: dict({ ...prev.fields, ...o.fields }) };
          else if (o.op === 'patch' && isObj(o.fields) && prev?.op === 'set' && isObj(prev.data)) {
            queue[last] = { ...prev, data: applyOps({ c: { r: prev.data } }, [{ op: 'patch', coll: 'c', id: 'r', fields: o.fields }]).state.c.r };
          } else queue.push(o);
        }
      },
      take(max = MAX_OPS) {
        if (inflight || !queue.length) return null;
        let n = Math.min(max, queue.length);
        while (n > 1 && JSON.stringify(queue.slice(0, n)).length > MAX_BYTES) n = Math.ceil(n / 2);
        inflight = queue.splice(0, n);
        return inflight;
      },
      // 200 reply: skipped ids were not applied (deleted meanwhile), so they leave pending at once.
      ack(at, skipped = []) {
        const ops0 = inflight || [], sk = new Set(netSkipped(ops0, skipped)), ops = ops0.filter((o) => !sk.has(o.id));
        inflight = null;
        acked.push({ seq: at, ops });
        return [...new Set([...skipped, ...prune()])];
      },
      // 409 with ids: drop those ids and resend the rest; null drops the whole batch. Returns ids to re-render.
      refuse(ids) {
        const bad = ids ? new Set(ids) : null, ops = inflight || [];
        inflight = null;
        const keep = bad ? ops.filter((o) => !bad.has(o.id)) : [];
        const dropped = ops.filter((o) => !bad || bad.has(o.id)).concat(bad ? queue.filter((o) => bad.has(o.id)) : []);
        queue = keep.concat(bad ? queue.filter((o) => !bad.has(o.id)) : queue);
        return opIds(dropped);
      },
      // Edit rights lost: nothing unsent may stay on screen.
      dropAll() {
        const dropped = (inflight || []).concat(queue);
        inflight = null;
        queue = [];
        return opIds(dropped);
      },
      retry() {
        if (inflight) queue = inflight.concat(queue);
        inflight = null;
      },
      // A stream batch: returns ids of own batches it confirmed.
      remote(at, ops) {
        server = applyOps(server, ops).state;
        seq = Math.max(seq, at);
        return prune();
      },
      reset(next, at) {
        server = next;
        seq = at;
        return prune();
      },
    };
  }

  // Stream records (snapshot or changes) as ops; a tombstone is a delete.
  const recordsToOps = (recs) => recs.map((r) =>
    (r.deleted ? { op: 'delete', coll: r.coll, id: r.id } : { op: 'set', coll: r.coll, id: r.id, data: r.data }));

  // Ids back to front: meta.order first, then unlisted ids with sections lowest.
  function zOrder(state) {
    const els = state.elements || {}, order = state.meta?.board?.order, seen = new Set(), out = [];
    if (Array.isArray(order)) {
      for (const id of order) {
        if (typeof id === 'string' && Object.hasOwn(els, id) && !seen.has(id)) {
          seen.add(id);
          out.push(id);
        }
      }
    }
    const sec = (id) => (els[id]?.type === 'container' ? 0 : 1);
    const rest = Object.keys(els).filter((id) => !seen.has(id))
      .sort((a, b) => sec(a) - sec(b) || (a < b ? -1 : a > b ? 1 : 0));
    return out.concat(rest);
  }

  function parseInline(s) {
    s = String(s);
    const out = [];
    let last = 0;
    for (const m of s.matchAll(INLINE)) {
      if (m.index > last) out.push({ t: 'text', s: s.slice(last, m.index) });
      if (m[1] != null) out.push({ t: 'bi', s: m[1] });
      else if (m[2] != null) out.push({ t: 'b', s: m[2] });
      else if (m[3] != null) out.push({ t: 'i', s: m[3] });
      else if (m[4] != null) out.push({ t: 'code', s: m[4] });
      else out.push({ t: 'link', s: m[5], href: m[6] });
      last = m.index + m[0].length;
    }
    if (last < s.length) out.push({ t: 'text', s: s.slice(last) });
    return out;
  }

  // Rough size of rendered text, used until the DOM has measured it.
  function layoutText(text, size, wrap) {
    const px = fontPx(size, 16), cw = px * CHAR, W = num(wrap, 0) > 0 ? wrap : 0;
    let lines = 0, w = 0;
    for (const raw of str(text).split('\n')) {
      const s = parseInline(raw).map((t) => t.s).join('').normalize('NFC');
      lines++;
      if (!W) {
        w = Math.max(w, [...s].length * cw);
        continue;
      }
      let cur = 0;
      for (const word of s.split(' ')) {
        const ww = [...word].length * cw;
        if (cur && cur + cw + ww > W) {
          lines++;
          cur = 0;
        }
        cur += (cur ? cw : 0) + ww;
        while (cur > W) {
          lines++;
          cur -= W;
        }
      }
    }
    return { w: W || Math.ceil(w), h: Math.ceil(lines * px * LH), lines };
  }

  function tableParts(el) {
    const byAt = (o) => Object.entries(isObj(o) ? o : {}).filter(([, v]) => isObj(v))
      .sort(([, a], [, b]) => num(a.at, 0) - num(b.at, 0));
    return { cols: byAt(el.cols), rows: byAt(el.rows) };
  }

  function tableSize(el) {
    const { cols, rows } = tableParts(el);
    return { w: cols.reduce((n, [, c]) => n + num(c.w, 120), 0), h: rows.length * Math.ceil(fontPx(el.size, 14) * LH + 13) };
  }

  const DEFAULT_SIZE = { container: [400, 300], image: [160, 120] };
  // Drawn width and height; render and hit test share it.
  function dims(el) {
    const [dw, dh] = DEFAULT_SIZE[el.type === 'container' || el.type === 'image' ? el.type : ''] || [160, 80];
    return [Math.max(num(el.w, dw), 0), Math.max(num(el.h, dh), 0)];
  }

  function outerOf(el, b) {
    const k = isObj(el) && el.type === 'shape' && !KINDS.has(el.kind) && Object.hasOwn(SHAPES, el.kind) ? SHAPES[el.kind] : null;
    const o = (k?.outer && k.outer(el, b)) || b, deg = num(el?.rotation, 0);
    if (o === b || !deg) return o;
    const t = (deg * Math.PI) / 180, cx = b.x + b.w / 2, cy = b.y + b.h / 2, c = Math.cos(t), sn = Math.sin(t);
    const pts = [[o.x, o.y], [o.x + o.w, o.y], [o.x, o.y + o.h], [o.x + o.w, o.y + o.h]]
      .map(([x, y]) => [cx + (x - cx) * c - (y - cy) * sn, cy + (x - cx) * sn + (y - cy) * c]);
    const xs = pts.map((p) => p[0]), ys = pts.map((p) => p[1]), x = Math.min(...xs), y = Math.min(...ys);
    const r = (v) => Math.round(v * 1e6) / 1e6;
    return { x: r(x), y: r(y), w: r(Math.max(...xs) - x), h: r(Math.max(...ys) - y) };
  }

  // Box of a placed element in board px; measure(id, el) may supply the DOM size of text and tables.
  function boxOf(el, id, measure) {
    if (!isObj(el) || el.type === 'arrow') return null;
    const x = num(el.x, 0), y = num(el.y, 0);
    if (TYPES[el.type]?.box) return TYPES[el.type].box(el, id, measure);
    if (el.type === 'text' || el.type === 'table') {
      const m = measure?.(id, el) || (el.type === 'text' ? layoutText(el.text, el.size, el.wrap) : tableSize(el));
      return { x, y, w: m.w, h: m.h };
    }
    if (el.type === 'stroke') {
      const p = strokePoints(el);
      if (!p.length) return { x, y, w: 0, h: 0 };
      const xs = p.map((q) => q[0]), ys = p.map((q) => q[1]);
      const x0 = Math.min(...xs), y0 = Math.min(...ys);
      return { x: x0, y: y0, w: Math.max(...xs) - x0, h: Math.max(...ys) - y0 };
    }
    const [w, h] = dims(el);
    return { x, y, w, h };
  }

  // Absolute pen points.
  function strokePoints(el) {
    const p = Array.isArray(el.points) ? el.points : [], x = num(el.x, 0), y = num(el.y, 0), out = [];
    for (let i = 0; i + 1 < p.length; i += 2) if (Number.isFinite(p[i]) && Number.isFinite(p[i + 1])) out.push([x + p[i], y + p[i + 1]]);
    return out;
  }

  function anchor(b, side) {
    switch (side) {
      case 'top': return [b.x + b.w / 2, b.y];
      case 'bottom': return [b.x + b.w / 2, b.y + b.h];
      case 'left': return [b.x, b.y + b.h / 2];
      default: return [b.x + b.w, b.y + b.h / 2];
    }
  }

  // Right-angle route between two boxes; facing sides less than 44 px apart go straight.
  function routeArrow(fb, tb, fs, ts, fp, tp) {
    const dx = tb.x + tb.w / 2 - (fb.x + fb.w / 2), dy = tb.y + tb.h / 2 - (fb.y + fb.h / 2);
    const horiz = Math.abs(dx) >= Math.abs(dy);
    if (!NORMAL[fs]) fs = horiz ? (dx >= 0 ? 'right' : 'left') : (dy >= 0 ? 'bottom' : 'top');
    if (!NORMAL[ts]) ts = horiz ? (dx >= 0 ? 'left' : 'right') : (dy >= 0 ? 'top' : 'bottom');
    const p = fp || anchor(fb, fs), q = tp || anchor(tb, ts), [nx, ny] = NORMAL[fs], [mx, my] = NORMAL[ts];
    const fh = nx !== 0, th = mx !== 0;
    const a = [p[0] + nx * STUB, p[1] + ny * STUB], b = [q[0] + mx * STUB, q[1] + my * STUB];
    if (fh !== th) {
      const c = fh ? [q[0], p[1]] : [p[0], q[1]];
      if ((c[0] - p[0]) * nx + (c[1] - p[1]) * ny > 0 && (c[0] - q[0]) * mx + (c[1] - q[1]) * my > 0) return [p, c, q];
      return fh ? [p, a, [a[0], b[1]], b, q] : [p, a, [b[0], a[1]], b, q];
    }
    const along = fh ? 0 : 1, cross = 1 - along, dir = fh ? nx : ny;
    if (dir === -(fh ? mx : my) && (q[along] - p[along]) * dir > 0) {
      // Straight across a gap too short for legs, or when already aligned.
      if ((q[along] - p[along]) * dir < STRAIGHT || Math.abs(q[cross] - p[cross]) < 0.5) return [p, q];
      const m = (p[along] + q[along]) / 2;
      return fh ? [p, [m, p[1]], [m, q[1]], q] : [p, [p[0], m], [q[0], m], q];
    }
    if (dir === (fh ? mx : my)) {
      const e = dir > 0 ? Math.max(p[along], q[along]) + STUB : Math.min(p[along], q[along]) - STUB;
      return fh ? [p, [e, p[1]], [e, q[1]], q] : [p, [p[0], e], [q[0], e], q];
    }
    const m = (p[cross] + q[cross]) / 2;
    return fh ? [p, a, [a[0], m], [b[0], m], b, q] : [p, a, [m, a[1]], [m, b[1]], b, q];
  }

  function endBox(state, end, measure) {
    if (Array.isArray(end) && Number.isFinite(end[0]) && Number.isFinite(end[1])) return { x: end[0], y: end[1], w: 0, h: 0 };
    if (typeof end !== 'string') return null;
    const els = state.elements || {};
    return Object.hasOwn(els, end) ? boxOf(els[end], end, measure) : null;
  }

  function rowBoxOf(state, id, row) {
    const els = state.elements || {}, el = typeof id === 'string' && Object.hasOwn(els, id) ? els[id] : null;
    const rows = Number.isInteger(row) && isObj(el) ? TYPES[el.type]?.rows?.(el, id) : null;
    return Array.isArray(rows) && isObj(rows[row]) ? rows[row] : null;
  }

  function arrowPoints(state, el, measure) {
    const fr = rowBoxOf(state, el.from, el.fromRow), tr = rowBoxOf(state, el.to, el.toRow);
    const fb = fr ? { ...fr, row: true } : endBox(state, el.from, measure), tb = tr ? { ...tr, row: true } : endBox(state, el.to, measure);
    return fb && tb ? routeConnector(fb, tb, el) : null;
  }

  const centre = (b) => [b.x + b.w / 2, b.y + b.h / 2];

  function facing(from, to) {
    const dx = to[0] - from[0], dy = to[1] - from[1];
    return Math.abs(dx) >= Math.abs(dy) ? (dx >= 0 ? 'right' : 'left') : (dy >= 0 ? 'bottom' : 'top');
  }

  function fracPoint(b, at) {
    if (!Array.isArray(at) || !Number.isFinite(at[0]) || !Number.isFinite(at[1])) return null;
    return [b.x + clamp(at[0], 0, 1) * b.w, b.y + clamp(at[1], 0, 1) * b.h];
  }

  function edgeOf(b, p) {
    const d = { right: b.x + b.w - p[0], left: p[0] - b.x, bottom: b.y + b.h - p[1], top: p[1] - b.y };
    const side = Object.keys(d).reduce((a, k) => (d[k] < d[a] ? k : a));
    return d[side] <= 0.5 ? side : null;
  }

  function clipBox(b, to) {
    const [cx, cy] = centre(b), dx = to[0] - cx, dy = to[1] - cy;
    const s = Math.min(dx ? b.w / 2 / Math.abs(dx) : Infinity, dy ? b.h / 2 / Math.abs(dy) : Infinity, 1);
    return [cx + dx * s, cy + dy * s];
  }

  function wayPoints(points) {
    if (!Array.isArray(points)) return [];
    return points.slice(0, MAX_WAY).filter((q) => Array.isArray(q) && Number.isFinite(q[0]) && Number.isFinite(q[1])).map((q) => [q[0], q[1]]);
  }

  function connEnd(b, at, side, toward, sided) {
    const p = fracPoint(b, at);
    let s = NORMAL[side] ? side : null;
    if (!s && p) s = edgeOf(b, p) || facing(p, toward);
    if (!s && b.row) s = toward[0] >= b.x + b.w / 2 ? 'right' : 'left';
    if (!s && sided) s = facing(centre(b), toward);
    return { p: p || (s ? anchor(b, s) : clipBox(b, toward)), s };
  }

  function elbows(ctrl, fs, ts) {
    const out = [ctrl[0]];
    let horiz = NORMAL[fs][0] !== 0;
    for (let i = 1; i < ctrl.length; i++) {
      const a = out.at(-1), c = ctrl[i];
      if (a[0] !== c[0] && a[1] !== c[1]) {
        const first = i === ctrl.length - 1 ? NORMAL[ts][0] === 0 : horiz;
        out.push(first ? [c[0], a[1]] : [a[0], c[1]]);
        horiz = first;
      } else horiz = a[1] !== c[1];
      out.push(c);
    }
    return out;
  }

  function curve(ctrl, fs, ts) {
    const n = ctrl.length, tan = ctrl.map((c, i) => {
      if (i > 0 && i < n - 1) return [(ctrl[i + 1][0] - ctrl[i - 1][0]) / 2, (ctrl[i + 1][1] - ctrl[i - 1][1]) / 2];
      const o = ctrl[i ? i - 1 : 1], d = Math.hypot(o[0] - c[0], o[1] - c[1]), s = i ? ts : fs;
      if (s) return i ? [-NORMAL[s][0] * d, -NORMAL[s][1] * d] : [NORMAL[s][0] * d, NORMAL[s][1] * d];
      return i ? [c[0] - o[0], c[1] - o[1]] : [o[0] - c[0], o[1] - c[1]];
    });
    const out = [ctrl[0]];
    for (let i = 0; i < n - 1; i++) {
      const a = ctrl[i], d = ctrl[i + 1], b = [a[0] + tan[i][0] / 3, a[1] + tan[i][1] / 3], c = [d[0] - tan[i + 1][0] / 3, d[1] - tan[i + 1][1] / 3];
      for (let k = 1; k <= CURVE_STEPS; k++) {
        const t = k / CURVE_STEPS, u = 1 - t, w = [u * u * u, 3 * u * u * t, 3 * u * t * t, t * t * t];
        out.push([0, 1].map((j) => w[0] * a[j] + w[1] * b[j] + w[2] * c[j] + w[3] * d[j]));
      }
    }
    return out;
  }

  function routeConnector(fb, tb, el) {
    const way = wayPoints(el.points), route = ROUTES.has(el.route) ? el.route : 'orthogonal';
    const plain = route === 'orthogonal' && !way.length && !fracPoint(fb, el.fromAt) && !fracPoint(tb, el.toAt);
    if (plain) return routeArrow(fb, tb, el.fromSide || rowSide(fb, tb), el.toSide || rowSide(tb, fb));
    const sided = route !== 'straight';
    const f = connEnd(fb, el.fromAt, el.fromSide, way[0] || centre(tb), sided);
    const t = connEnd(tb, el.toAt, el.toSide, way.at(-1) || centre(fb), sided);
    if (route === 'orthogonal' && !way.length) return routeArrow(fb, tb, f.s, t.s, f.p, t.p);
    const ctrl = [f.p, ...way, t.p];
    if (route === 'orthogonal') return elbows(ctrl, f.s, t.s);
    return route === 'curved' ? curve(ctrl, f.s, t.s) : ctrl;
  }

  function rowSide(b, o) {
    return b.row ? (o.x + o.w / 2 >= b.x + b.w / 2 ? 'right' : 'left') : undefined;
  }

  function nearLine(pts, x, y, tol) {
    for (let i = 1; i < pts.length; i++) {
      const [ax, ay] = pts[i - 1], [bx, by] = pts[i], vx = bx - ax, vy = by - ay, len = vx * vx + vy * vy;
      const t = len ? clamp(((x - ax) * vx + (y - ay) * vy) / len, 0, 1) : 0;
      if (Math.hypot(x - ax - t * vx, y - ay - t * vy) <= tol) return true;
    }
    return pts.length === 1 && Math.hypot(x - pts[0][0], y - pts[0][1]) <= tol;
  }

  function hits(state, id, el, x, y, measure) {
    if (!isObj(el)) return false;
    for (const f of HIT_FRAMES) [x, y] = f(el, id, x, y, measure) || [x, y];
    if (TYPES[el.type]?.hit) return Boolean(TYPES[el.type].hit(el, x, y, id, measure));
    if (el.type === 'arrow') {
      const pts = arrowPoints(state, el, measure);
      return Boolean(pts) && nearLine(pts, x, y, NEAR);
    }
    if (el.type === 'stroke') return nearLine(strokePoints(el), x, y, Math.max(NEAR, num(el.width, 3) / 2 + 2));
    const b = boxOf(el, id, measure);
    const inside = x >= b.x && x <= b.x + b.w && y >= b.y && y <= b.y + b.h;
    const kind = el.type === 'shape' && !KINDS.has(el.kind) ? SHAPES[el.kind] : null;
    if (inside && kind?.hit) return Boolean(kind.hit(x - b.x, y - b.y, b.w, b.h, el));
    if (el.type !== 'container') return inside;
    // Sections are grabbed by their title or edge, so their empty inside still pans.
    const outer = x >= b.x - EDGE && x <= b.x + b.w + EDGE && y >= b.y - TITLE && y <= b.y + b.h + EDGE;
    const inner = x > b.x + EDGE && x < b.x + b.w - EDGE && y > b.y + EDGE && y < b.y + b.h - EDGE;
    return outer && !inner;
  }

  const inBox = (b, x, y) => Boolean(b) && x >= b.x && x <= b.x + b.w && y >= b.y && y <= b.y + b.h;

  // Topmost element at board point x,y, or null; `inner` also finds a section by its empty inside, below everything else.
  function hitTest(state, x, y, measure, inner) {
    const els = state.elements || {}, ids = zOrder(state);
    for (let i = ids.length - 1; i >= 0; i--) if (hits(state, ids[i], els[ids[i]], x, y, measure)) return ids[i];
    if (inner) for (let i = ids.length - 1; i >= 0; i--) if (els[ids[i]]?.type === 'container' && inBox(boxOf(els[ids[i]], ids[i]), x, y)) return ids[i];
    return null;
  }

  const pointIn = (b, e) => Array.isArray(e) && inBox(b, num(e[0], NaN), num(e[1], NaN));

  // Ids a move carries, each mapped to null (whole element) or the arrow point ends to shift.
  function moveSet(els, sel, measure) {
    const out = new Map();
    for (const id of sel) if (isObj(els[id]) && !els[id].locked) out.set(id, null);
    for (const sid of [...out.keys()]) {
      if (els[sid].type !== 'container' && !TYPES[els[sid].type]?.container) continue;
      const b = boxOf(els[sid], sid, measure);
      // A section carries what lies fully inside it, and arrow ends pinned to points inside it.
      for (const [cid, c] of Object.entries(els)) {
        if (!isObj(c) || c.locked || cid === sid || out.get(cid) === null) continue;
        if (c.type === 'arrow') {
          const ends = [...new Set([...(out.get(cid) || []), ...['from', 'to'].filter((k) => pointIn(b, c[k]))])];
          if (ends.length) out.set(cid, ends.length === 2 ? null : ends);
          continue;
        }
        const cb = boxOf(c, cid, measure);
        if (cb && cb.x >= b.x && cb.y >= b.y && cb.x + cb.w <= b.x + b.w && cb.y + cb.h <= b.y + b.h) out.set(cid, null);
      }
    }
    const whole = (e) => typeof e === 'string' && out.get(e) === null;
    for (const [cid, c] of Object.entries(els)) {
      if (c?.type === 'arrow' && !c.locked && Array.isArray(c.points) && !out.has(cid) && whole(c.from) && whole(c.to)) out.set(cid, null);
    }
    return out;
  }

  // Patch fields that move el by dx, dy; for arrows only the point ends listed in `ends` (all when null).
  function shifted(el, dx, dy, ends) {
    if (el.type !== 'arrow') return { x: num(el.x, 0) + dx, y: num(el.y, 0) + dy };
    const f = {};
    for (const k of ends || ['from', 'to']) if (Array.isArray(el[k])) f[k] = [num(el[k][0], 0) + dx, num(el[k][1], 0) + dy];
    if (!ends && Array.isArray(el.points)) f.points = wayPoints(el.points).map(([x, y]) => [x + dx, y + dy]);
    return Object.keys(f).length ? f : null;
  }

  // Copies of ids (back to front) as [newId, data]; arrows and groups inside the copy point at the copies.
  function dupEls(els, ids, newId, d) {
    const map = new Map(ids.filter((id) => isObj(els[id])).map((id) => [id, newId()])), gmap = new Map();
    return [...map].map(([id, nid]) => {
      const el = els[id], c = { ...el, ...shifted(el, d, d) };
      if (el.type === 'arrow') for (const k of ['from', 'to']) if (map.has(el[k])) c[k] = map.get(el[k]);
      if (Array.isArray(el.groups)) c.groups = el.groups.map((g) => (gmap.has(g) ? gmap : gmap.set(g, newId())).get(g));
      return [nid, c];
    });
  }

  // meta.order with `front` on top and `back` at the bottom; dead ids stay listed.
  function orderWith(state, front, back) {
    const moved = new Set([...front, ...back]), order = state.meta?.board?.order;
    const cur = Array.isArray(order) ? order.filter((x) => typeof x === 'string' && !moved.has(x)) : [], listed = new Set(cur);
    return [...back, ...cur, ...zOrder(state).filter((x) => !listed.has(x) && !moved.has(x)), ...front];
  }

  // Server skipped ids that a set in the same batch did not bring back.
  function netSkipped(ops, skipped) {
    const made = new Set(ops.filter((o) => o.op === 'set').map((o) => o.id));
    return [...new Set(skipped.filter((id) => !made.has(id)))];
  }

  // Screen top-left for a bar of bw x bh: above the selection, else below, else at the area top; null when off screen.
  function placeBar(sel, bw, bh, area, gap) {
    if (sel.x > area.x + area.w || sel.x + sel.w < area.x || sel.y > area.y + area.h || sel.y + sel.h < area.y) return null;
    const x = clamp(sel.x + sel.w / 2 - bw / 2, area.x, area.x + area.w - bw);
    if (sel.y - gap - bh >= area.y) return { x, y: sel.y - gap - bh };
    if (sel.y + sel.h + gap + bh <= area.y + area.h) return { x, y: sel.y + sel.h + gap };
    return { x, y: area.y };
  }

  // Viewport meta for a top-level board: reach under a notch, and no iOS zoom on focusing the <16px editor.
  function viewportContent(c) {
    return [c, !/viewport-fit/.test(c) && 'viewport-fit=cover', !/maximum-scale/.test(c) && 'maximum-scale=1'].filter(Boolean).join(', ');
  }

  // view: {x, y, z} maps board to screen as screen = board * z + (x, y), offset by the board's client rect {left, top}.
  function toBoard(view, clientX, clientY) {
    return { x: (clientX - (view.left || 0) - view.x) / view.z, y: (clientY - (view.top || 0) - view.y) / view.z };
  }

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
    shp.style.stroke = colorOf(el.stroke, 'stroke') || (el.hollow ? STROKES.ink : 'rgb(0 0 0 / .14)');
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
    const c = colorOf(el.color, 'stroke');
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
    if (typeof el.src !== 'string' || !IMG.test(el.src)) return drawUnknown(n, el, 'Ảnh không hỗ trợ');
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
    path.style.stroke = colorOf(el.color, 'stroke') || STROKES.ink;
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
    g.style.color = colorOf(el.color, 'stroke') || STROKES.ink;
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
    n.textContent = label || str(el.type).slice(0, 40) || 'Phần tử';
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

  function init() {
    const root = document.getElementById('board');
    if (!root) return;
    // Has no effect inside a frame; bars use env(safe-area-inset-*).
    const vp = document.querySelector('meta[name=viewport]');
    if (vp) vp.content = viewportContent(vp.content);
    root.classList.add('wb-on');
    root.setAttribute('aria-label', 'Bảng trắng');
    root.replaceChildren();
    const world = h('div', 'wb-world', root), elLayer = h('div', 'wb-els', world), selLayer = h('div', 'wb-sels', world);
    const tmpLayer = h('div', 'wb-tmp', world), marq = h('div', 'wb-marquee', world);
    marq.hidden = true;
    const cursorLayer = h('div', 'wb-cursors', root);
    const head = h('div', 'wb-ui wb-head', root), titleEl = h('div', 'wb-name', head), statusEl = h('div', 'wb-status', head);
    const roEl = h('div', 'wb-status wb-ro', head);
    roEl.textContent = 'Chỉ xem';
    roEl.hidden = true;
    const people = h('div', 'wb-ui wb-people', root);
    const zoomBar = h('div', 'wb-ui wb-zoom', root);
    const btn = (label, text, fn) => {
      const b = h('button', '', zoomBar);
      b.type = 'button';
      b.setAttribute('aria-label', label);
      b.title = label;
      b.textContent = text;
      b.addEventListener('click', fn);
      return b;
    };

    let state = {}, seq = 0, me = null, liveTok = null, es = null, live = false, retry = 0, fitted = false, frame = 0, movingTimer = 0;
    // Confirmed server state plus own pending edits; `state` is always outbox.view() or a local edit on top of it.
    let outbox = Outbox({});
    // touchUI: the last pointer was touch or pen, so the floating action bar is shown.
    let touchUI = matchMedia('(pointer:coarse)').matches, metaMissing = false, tool = 'select', gesture = null, spaceDown = false, editing = null, hoverId = null, idN = 0, batchN = 0;
    const view = { x: 0, y: 0, z: 1, left: 0, top: 0 };
    const nodes = new Map(), sizes = new Map(), peers = new Map(), selected = new Set(), undoStack = [], redoStack = [];
    const base = location.pathname.split('/').slice(0, 3).join('/'), loadedAt = Date.now();
    const measure = (id) => sizes.get(id) || null;
    const listeners = Object.create(null), pluginTools = new Map(), knobGestures = new WeakMap();
    const keyHooks = [], moveHooks = [], handleHooks = [], panels = [], pointHooks = [];
    let lastHello = null;
    function emit(name, arg) {
      if (name === 'hello') lastHello = arg;
      for (const f of listeners[name] || []) {
        try {
          f(arg);
        } catch (err) {
          report(err);
        }
      }
    }

    // ---- rendering ----
    function reorder() {
      const ids = zOrder(state), kids = elLayer.children;
      if (ids.length === kids.length && ids.every((id, i) => kids[i] === nodes.get(id))) return;
      for (const id of ids) elLayer.append(nodes.get(id));
    }

    function safePoints(el) {
      try {
        return arrowPoints(state, el, measure);
      } catch (err) {
        report(err);
        return null;
      }
    }

    function renderIds(ids) {
      const els = state.elements || {}, arrows = new Set();
      let selDirty = false;
      for (const id of ids) {
        const old = nodes.get(id);
        if (!Object.hasOwn(els, id)) {
          old?.remove();
          nodes.delete(id);
          sizes.delete(id);
          if (selected.delete(id)) selDirty = true;
          continue;
        }
        if (els[id]?.type === 'arrow') {
          arrows.add(id);
          continue;
        }
        const n = drawEl(id, els[id]);
        if (old) old.replaceWith(n);
        else elLayer.append(n);
        nodes.set(id, n);
      }
      if (editing && nodes.has(editing.id)) nodes.get(editing.id).classList.add('wb-editing');
      // One forced layout for all changed text and tables.
      for (const id of ids) {
        const t = els[id]?.type;
        if (t === 'text' || t === 'table') sizes.set(id, { w: nodes.get(id).offsetWidth, h: nodes.get(id).offsetHeight });
      }
      const changed = new Set(ids);
      for (const [id, el] of Object.entries(els)) {
        if (el?.type === 'arrow' && (changed.has(el.from) || changed.has(el.to))) arrows.add(id);
      }
      for (const id of arrows) {
        const n = drawEl(id, els[id], safePoints(els[id])), old = nodes.get(id);
        if (old) old.replaceWith(n);
        else elLayer.append(n);
        nodes.set(id, n);
        if (editing?.id === id) n.classList.add('wb-editing');
      }
      reorder();
      if (selDirty) selChanged();
      else renderSelections();
      if ([...changed].some((id) => selected.has(id))) refreshPanels();
      emit('render', [...changed]);
    }

    function renderAll() {
      elLayer.replaceChildren();
      nodes.clear();
      sizes.clear();
      renderIds(Object.keys(state.elements || {}));
    }

    function showTitle() {
      const t = str(state.meta?.board?.title);
      titleEl.textContent = t;
      titleEl.hidden = !t;
    }

    // A stream batch lands on the server copy; own pending edits are re-applied on top.
    function applyRemote(ops, at) {
      const ids = new Set(outbox.remote(at, ops));
      state = outbox.view();
      for (const o of ops) if (o.coll === 'elements') ids.add(o.id);
      renderIds(ids);
      showTitle();
      editGone();
    }
    function editGone() {
      if (!editing || Object.hasOwn(state.elements || {}, editing.id)) return;
      finishEdit();
      toast('Phần tử bạn đang sửa vừa bị người khác xoá');
    }

    // ---- view ----
    function paint() {
      frame = 0;
      world.style.transform = `translate(${view.x}px,${view.y}px) scale(${view.z})`;
      // Grid spacing doubles when zoomed out so dots never turn into a texture.
      let g = 24 * view.z;
      while (g < 12) g *= 2;
      root.style.backgroundSize = `${g}px ${g}px`;
      root.style.backgroundPosition = `${view.x}px ${view.y}px`;
      zoomPct.textContent = Math.round(view.z * 100) + '%';
      // Handles and outlines divide by this to stay the same size on screen.
      root.style.setProperty('--wb-z', view.z);
      renderCursors();
      placeActions();
      emit('view', { ...view });
    }
    function schedule() {
      frame ||= requestAnimationFrame(paint);
      // will-change only while moving, so text re-rasterizes sharp once still.
      root.classList.add('wb-moving');
      clearTimeout(movingTimer);
      movingTimer = setTimeout(() => root.classList.remove('wb-moving'), 200);
    }
    function zoomAt(cx, cy, factor) {
      const z = clamp(view.z * factor, MINZ, MAXZ), p = toBoard(view, cx, cy);
      view.x = cx - view.left - p.x * z;
      view.y = cy - view.top - p.y * z;
      view.z = z;
      schedule();
    }
    function fitOnce() {
      const r = root.getBoundingClientRect();
      if (fitted || !me || r.width < 160 || r.height < 160) return;
      fitted = true;
      fit();
    }
    function fit() {
      const r = root.getBoundingClientRect(), els = state.elements || {};
      let x0 = Infinity, y0 = Infinity, x1 = -Infinity, y1 = -Infinity;
      for (const [id, el] of Object.entries(els)) {
        const b = boxOf(el, id, measure) && outerOf(el, boxOf(el, id, measure));
        if (!b) continue;
        const top = el.type === 'container' ? b.y - TITLE : b.y;
        x0 = Math.min(x0, b.x); y0 = Math.min(y0, top); x1 = Math.max(x1, b.x + b.w); y1 = Math.max(y1, b.y + b.h);
      }
      if (x0 === Infinity) [x0, y0, x1, y1] = [0, 0, 0, 0];
      const pad = 56, z = clamp(Math.min((r.width - 2 * pad) / Math.max(x1 - x0, 1), (r.height - 2 * pad) / Math.max(y1 - y0, 1)), MINZ, 1);
      view.z = z;
      view.x = (r.width - (x1 - x0) * z) / 2 - x0 * z;
      view.y = (r.height - (y1 - y0) * z) / 2 - y0 * z;
      schedule();
    }

    btn('Thu nhỏ', '−', () => { const r = root.getBoundingClientRect(); zoomAt(r.left + r.width / 2, r.top + r.height / 2, 1 / 1.25); });
    const zoomPct = btn('Về 100%', '100%', () => { const r = root.getBoundingClientRect(); zoomAt(r.left + r.width / 2, r.top + r.height / 2, 1 / view.z); });
    zoomPct.classList.add('wb-pct');
    btn('Phóng to', '+', () => { const r = root.getBoundingClientRect(); zoomAt(r.left + r.width / 2, r.top + r.height / 2, 1.25); });
    btn('Vừa khung', '⤢', fit);

    // ---- local edits: apply at once, queue for the server, undo own ops ----
    const RESIZABLE = new Set(['shape', 'container', 'image', 'table']);
    const resizable = (el) => RESIZABLE.has(el?.type) || Boolean(TYPES[el?.type]?.resizable);
    const EDITABLE = { shape: 'text', text: 'text', container: 'text', arrow: 'label' };
    const boxed = (el) => isObj(el) && el.type !== 'arrow' && el.type !== 'stroke' && !TYPES[el.type]?.line;
    const elsNow = () => state.elements || {};
    const pOp = (id, fields) => ({ op: 'patch', coll: 'elements', id, fields });

    const toastEl = h('div', 'wb-ui wb-toast', root);
    toastEl.setAttribute('role', 'status');
    toastEl.hidden = true;
    let toastTimer = 0;
    function toast(msg) {
      toastEl.textContent = msg;
      toastEl.hidden = false;
      clearTimeout(toastTimer);
      toastTimer = setTimeout(() => { toastEl.hidden = true; }, 4000);
    }

    function withValidSides(ops) {
      const els = state.elements || {};
      return ops.map((o) => {
        const el = o.coll === 'elements' && o.op === 'patch' && isObj(o.fields) ? els[o.id] : null;
        if (!isObj(el) || el.type !== 'arrow') return o;
        const bad = ['fromSide', 'toSide'].filter((k) => Object.hasOwn(el, k) && !Object.hasOwn(o.fields, k) && !NORMAL[el[k]]);
        return bad.length ? { ...o, fields: { ...o.fields, ...Object.fromEntries(bad.map((k) => [k, null])) } } : o;
      });
    }

    function edit(input) {
      if (!input.length || !me?.canEdit) return;
      const ops = withValidSides(input);
      state = applyOps(state, ops).state;
      outbox.push(ops);
      renderIds(new Set(ops.filter((o) => o.coll === 'elements').map((o) => o.id)));
      if (ops.some((o) => o.coll === 'meta')) showTitle();
      scheduleFlush();
    }

    // Undo covers element ops only: meta.order keeps dead ids, so a restored element regains its place.
    function commit(before, ops) {
      const redo = ops.filter((o) => o.coll === 'elements');
      if (!redo.length || !me?.canEdit) return;
      undoStack.push({ undo: invert(redo, before), redo });
      if (undoStack.length > 100) undoStack.shift();
      redoStack.length = 0;
    }
    function undo(again) {
      const e = (again ? redoStack : undoStack).pop();
      if (!e) return;
      finishEdit();
      edit(again ? e.redo : e.undo);
      (again ? undoStack : redoStack).push(e);
    }

    function newId() {
      let id;
      do id = `${me.client}:${++idN}`; while (Object.hasOwn(elsNow(), id));
      return id;
    }

    // New elements go on top, sections to the back; dead ids stay listed.
    function orderOp(front, back = []) {
      const meta = state.meta?.board, order = orderWith(state, front, back);
      // A whole-record set could overwrite a meta someone else just created; only use it right after a hello said none exists.
      if (isObj(meta) || !metaMissing) return { op: 'patch', coll: 'meta', id: 'board', fields: { order } };
      metaMissing = false;
      return { op: 'set', coll: 'meta', id: 'board', data: { v: 1, order } };
    }

    function create(el, back) {
      const id = newId(), ops = [{ op: 'set', coll: 'elements', id, data: el }, back ? orderOp([], [id]) : orderOp([id])];
      edit(ops);
      return { id, ops };
    }

    function removeSelected() {
      const els = elsNow(), del = new Set([...selected].filter((id) => Object.hasOwn(els, id) && !els[id]?.locked));
      if (!del.size) return;
      for (const [id, el] of Object.entries(els)) if (el?.type === 'arrow' && !el.locked && (del.has(el.from) || del.has(el.to))) del.add(id);
      const before = state, ops = [...del].map((id) => ({ op: 'delete', coll: 'elements', id }));
      edit(ops);
      commit(before, ops);
    }

    // Copies go on top (sections to the back), offset so they don't hide the originals.
    function duplicate() {
      const copies = dupEls(elsNow(), zOrder(state).filter((id) => selected.has(id)), newId, 24);
      if (!copies.length) return;
      const before = state, ops = copies.map(([id, data]) => ({ op: 'set', coll: 'elements', id, data }));
      const sec = (want) => copies.filter(([, c]) => (c.type === 'container') === want).map(([id]) => id);
      edit([...ops, orderOp(sec(false), sec(true))]);
      commit(before, ops);
      select(copies.map(([id]) => id));
    }
    // Order is meta only, so this leaves no undo step.
    function toFront() {
      const ids = zOrder(state).filter((id) => selected.has(id));
      if (ids.length) edit([orderOp(ids)]);
    }

    // 'wait' while the reconnect a 403 triggered is pending, so its own hello doesn't re-arm a retry loop.
    let flushTimer = 0, lastFlush = 0, failures = 0, retried403 = false;
    addEventListener('beforeunload', (e) => {
      if (!outbox.pending) return;
      e.preventDefault();
      e.returnValue = '';
    });
    function scheduleFlush(delay) {
      if (flushTimer || outbox.busy) return;
      flushTimer = setTimeout(flush, delay ?? Math.max(0, FLUSH_MS - (Date.now() - lastFlush)));
    }
    // One batch in flight, at most every 100 ms (the server allows 20 per second).
    async function flush() {
      flushTimer = 0;
      if (!canSend()) return; // the next hello resumes
      const ops = outbox.take();
      if (!ops) return;
      lastFlush = Date.now();
      let r = null, body = {};
      try {
        // A hung request would block the outbox; a timeout turns it into a retry.
        r = await post('ops', { ops, client_batch_id: `${me.client}:${++batchN}` }, AbortSignal.timeout(15000));
        body = await r.json().catch(() => ({}));
      } catch (_) {
        r = null;
      }
      if (r?.ok) {
        failures = 0;
        const skipped = Array.isArray(body.skipped) ? body.skipped : [], gone = netSkipped(ops, skipped);
        settle(outbox.ack(num(body.seq, 0), skipped));
        if (gone.length) toast('Một số thay đổi không được lưu vì phần tử đã bị xoá');
      } else if (!r || r.status === 429 || r.status >= 500) {
        // Rate limit, outage or server error: keep the edits and resend later.
        outbox.retry();
        failures++;
        if (failures >= 3 && r?.status !== 429) toast('Chưa lưu được — đang thử lại');
        return scheduleFlush(Math.min(10000, FLUSH_MS * 2 ** failures));
      } else if (r.status === 403 && !retried403 && es) {
        // Maybe a stale live token or a role change: reconnect for a fresh hello, then retry once.
        retried403 = 'wait';
        outbox.retry();
        es.close();
        es = null;
        connect();
        return;
      } else if (r.status === 403) {
        // Stream already closed by the revoke, or a second 403: edit rights are gone.
        return revoke();
      } else {
        const sets = opIds(ops.filter((o) => o.op === 'set'));
        // Too large: drop the new records and resend the plain edits once.
        const ids = r.status === 409 && Array.isArray(body.refused) && body.refused.length ? body.refused
          : r.status === 413 && sets.length && sets.length < opIds(ops).length ? sets : null;
        settle(outbox.refuse(ids));
        // A dropped `set meta/board` must be sent again by the next create.
        if (!isObj(state.meta?.board)) metaMissing = true;
        toast('Không lưu được thay đổi' + (typeof body.error === 'string' && body.error ? ': ' + body.error : ''));
      }
      if (r.ok) retried403 = false;
      scheduleFlush();
    }
    // Pending shrank: show server state again for those ids.
    function settle(ids) {
      if (!ids.length) return;
      state = outbox.view();
      renderIds(new Set(ids));
      showTitle();
      if (editing && !Object.hasOwn(elsNow(), editing.id)) finishEdit();
    }

    // ---- selection ----
    function selChanged() {
      if (!selected.size) colorsOpen = false;
      renderSelections();
      updatePalette();
      queuePresence(lastCursor);
      refreshPanels();
      emit('select', [...selected]);
    }
    function select(ids, add) {
      if (!add) selected.clear();
      for (const id of ids) selected.add(id);
      selChanged();
    }
    // Elements sharing a group with any of ids select and move together.
    function withGroups(ids) {
      const els = elsNow(), gs = new Set(ids.flatMap((id) => (Array.isArray(els[id]?.groups) ? els[id].groups : [])));
      if (!gs.size) return ids;
      return [...new Set(ids.concat(Object.keys(els).filter((id) => Array.isArray(els[id]?.groups) && els[id].groups.some((g) => gs.has(g)))))];
    }
    function elExtent(id) {
      const b = elBox(id);
      return b && outerOf(elsNow()[id], b);
    }

    function elBox(id) {
      const el = elsNow()[id];
      if (!isObj(el)) return null;
      if (el.type !== 'arrow') return boxOf(el, id, measure);
      const pts = arrowPoints(state, el, measure);
      if (!pts) return null;
      const xs = pts.map((q) => q[0]), ys = pts.map((q) => q[1]), x = Math.min(...xs), y = Math.min(...ys);
      return { x, y, w: Math.max(...xs) - x, h: Math.max(...ys) - y };
    }

    // ---- toolbar, palette ----
    const tools = h('div', 'wb-ui wb-tools', root), toolBtns = new Map();
    tools.hidden = true;
    tools.setAttribute('role', 'toolbar');
    const tbtn = (label, text, fn) => {
      const b = h('button', '', tools);
      b.type = 'button';
      b.title = label;
      b.setAttribute('aria-label', label);
      b.textContent = text;
      // Blur so a later Space pans instead of pressing the button again.
      b.addEventListener('click', () => { b.blur(); fn(); });
      return b;
    };
    for (const [t, label, glyph] of [['select', 'Chọn', '↖'], ['block', 'Khối', '▭'], ['sticky', 'Ghi chú', '▤'], ['text', 'Chữ', 'T'],
      ['section', 'Khung', '⬚'], ['arrow', 'Mũi tên', '↗'], ['pen', 'Bút', '✎']]) toolBtns.set(t, tbtn(label, glyph, () => setTool(t)));
    const toolSep = h('span', 'wb-sep', tools);
    tbtn('Hoàn tác', '↶', () => undo(false));
    tbtn('Làm lại', '↷', () => undo(true));
    function setTool(t) {
      finishEdit();
      tool = t;
      hoverId = null;
      paintTool();
    }
    // A reconnect repaints the tool without touching an open editor.
    function paintTool() {
      for (const [k, b] of toolBtns) b.setAttribute('aria-pressed', String(k === tool));
      root.classList.toggle('wb-draw', tool !== 'select');
      renderSelections();
      refreshPanels();
      emit('tool', tool);
    }
    // Access gone without a view-only hello (403 on POST, or the stream refused): same as one.
    function revoke() {
      if (!me?.canEdit) return;
      me = { ...me, canEdit: false };
      tools.hidden = true;
      lostRights();
      paintTool();
      updatePalette();
    }
    function lostRights() {
      dropDrag();
      stopGesture();
      const had = outbox.pending;
      outbox.retry();
      const ids = outbox.dropAll();
      undoStack.length = redoStack.length = 0;
      if (editing) {
        editing.ta.remove();
        nodes.get(editing.id)?.classList.remove('wb-editing');
        editing = null;
      }
      tool = 'select';
      select([]);
      settle(ids);
      if (had && ids.length) toast('Bạn không còn quyền sửa — các thay đổi chưa lưu đã bị huỷ');
    }

    const FILL_NAMES = { yellow: 'Vàng', peach: 'Cam đào', pink: 'Hồng', green: 'Xanh lá', blue: 'Xanh dương', purple: 'Tím', white: 'Trắng' };
    const STROKE_NAMES = { ink: 'Mực', terracotta: 'Đất nung', blue: 'Xanh dương', green: 'Xanh lá', purple: 'Tím' };
    const colors = h('div', 'wb-ui wb-colors', root);
    colors.hidden = true;
    let colorMode = '', colorsOpen = false;
    const colorable = (el, mode) => isObj(el) && !el.locked && (TYPES[el.type]?.color === mode ||
      (mode === 'fill' ? el.type === 'shape' || el.type === 'container' : el.type === 'text' || el.type === 'arrow' || el.type === 'stroke'));
    // Fill swatches when blocks or sections are selected, else line colours for text, arrows and pen.
    function updatePalette() {
      const sel = [...selected].map((id) => elsNow()[id]);
      const mode = !me?.canEdit ? '' : sel.some((el) => colorable(el, 'fill')) ? 'fill' : sel.some((el) => colorable(el, 'stroke')) ? 'stroke' : '';
      // Touch shows the palette from the action bar's Màu button, keeping the small screen clear.
      colors.hidden = !mode || (touchUI && !colorsOpen);
      colorBtn.hidden = !mode;
      if (mode === colorMode) return;
      colorMode = mode;
      colors.replaceChildren();
      for (const [c, label] of Object.entries(mode === 'fill' ? FILL_NAMES : mode ? STROKE_NAMES : {})) {
        const b = h('button', 'wb-swatch', colors);
        b.type = 'button';
        b.title = label;
        b.setAttribute('aria-label', 'Màu ' + label.toLowerCase());
        b.style.background = colorOf(c, mode);
        b.addEventListener('click', () => {
          const before = state, ops = [...selected].filter((id) => colorable(elsNow()[id], mode)).map((id) => pOp(id, { color: c }));
          edit(ops);
          commit(before, ops);
        });
      }
    }

    const panelsEl = h('div', 'wb-ui wb-panels', root);
    function refreshPanels() {
      const ids = [...selected];
      for (const p of panels) p.node.hidden = !me?.canEdit || !p.update(ids, tool);
      panelsEl.hidden = !panels.some((p) => !p.node.hidden);
    }

    // ---- floating action bar (touch): no keyboard needed for delete, colour, duplicate, bring to front ----
    const actions = h('div', 'wb-ui wb-actions', root);
    actions.hidden = true;
    actions.setAttribute('role', 'toolbar');
    actions.setAttribute('aria-label', 'Thao tác với phần đã chọn');
    const abtn = (text, fn) => {
      const b = h('button', '', actions);
      b.type = 'button';
      b.textContent = text;
      b.addEventListener('click', fn);
      return b;
    };
    const colorBtn = abtn('Màu', () => {
      colorsOpen = !colorsOpen;
      updatePalette();
      placeActions();
    });
    abtn('Nhân bản', duplicate);
    abtn('Đưa lên trên', toFront);
    abtn('Xoá', removeSelected).classList.add('wb-danger');

    // At most once per frame, and only when the selection's screen box or the free area changed.
    let actFrame = 0, actKey = '';
    function placeActions() {
      actFrame ||= requestAnimationFrame(doPlaceActions);
    }
    function doPlaceActions() {
      actFrame = 0;
      let x0 = Infinity, y0 = Infinity, x1 = -Infinity, y1 = -Infinity;
      if (touchUI && me?.canEdit && tool === 'select' && !editing && !pointers.size) {
        for (const id of selected) {
          const b = elBox(id);
          if (!b) continue;
          x0 = Math.min(x0, b.x); y0 = Math.min(y0, b.y); x1 = Math.max(x1, b.x + b.w); y1 = Math.max(y1, b.y + b.h);
        }
      }
      if (x0 === Infinity) {
        actKey = '';
        return (actions.hidden = true);
      }
      // Free area: the visual viewport (keyboard excluded) minus the fixed bars at its top and bottom.
      const vv = window.visualViewport || { offsetLeft: 0, offsetTop: 0, width: innerWidth, height: innerHeight };
      const key = [x0, y0, x1, y1, view.x, view.y, view.z, vv.offsetLeft, vv.offsetTop, vv.width, vv.height, colors.hidden, colorBtn.hidden].join();
      if (key === actKey) return;
      actKey = key;
      actions.hidden = false;
      let top = vv.offsetTop + 8, bottom = vv.offsetTop + vv.height - 8;
      for (const n of [head, people, zoomBar, tools, colors, panelsEl]) {
        const r = n.getBoundingClientRect();
        if (!r.height) continue;
        if (r.top + r.height / 2 < vv.offsetTop + vv.height / 2) top = Math.max(top, r.bottom + 8);
        else bottom = Math.min(bottom, r.top - 8);
      }
      const z = view.z, ox = view.x + view.left, oy = view.y + view.top;
      // The gap clears the 44 px handles and connector dots.
      const p = placeBar({ x: x0 * z + ox, y: y0 * z + oy, w: (x1 - x0) * z, h: (y1 - y0) * z }, actions.offsetWidth, actions.offsetHeight,
        { x: vv.offsetLeft + 8, y: top, w: vv.width - 16, h: bottom - top }, 56);
      actions.hidden = !p;
      if (p) Object.assign(actions.style, { left: p.x - view.left + 'px', top: p.y - view.top + 'px' });
    }

    // ---- text editing in place ----
    function startEdit(id, before = state, created = null) {
      finishEdit();
      const el = elsNow()[id], field = EDITABLE[el?.type] || TYPES[el?.type]?.edit;
      if (!field || el.locked) return;
      const ta = h('textarea', 'wb-editor', world);
      const fromText = el.type === 'arrow' && !str(el.label) && Boolean(str(el.text));
      ta.value = fromText ? str(el.text) : str(el[field]);
      ta.maxLength = 4000;
      ta.rows = 1;
      ta.setAttribute('aria-label', 'Sửa chữ');
      editing = { id, field, ta, before, created };
      nodes.get(id)?.classList.add('wb-editing');
      placeEditor();
      // Typing is sent live; the outbox merges keystrokes into one patch per flush.
      ta.addEventListener('input', () => {
        edit([pOp(id, fromText ? { [field]: ta.value, text: null } : { [field]: ta.value })]);
        placeEditor();
        keepEditorVisible();
      });
      ta.addEventListener('keydown', (e) => {
        e.stopPropagation();
        // Vietnamese IMEs use Enter/Escape while composing.
        if (e.isComposing) return;
        if (e.key === 'Escape' || (e.key === 'Enter' && (e.metaKey || e.ctrlKey))) {
          e.preventDefault();
          finishEdit();
        }
      });
      ta.addEventListener('blur', () => finishEdit());
      renderSelections();
      ta.focus({ preventScroll: true });
      ta.setSelectionRange(ta.value.length, ta.value.length);
    }

    function placeEditor() {
      const ed = editing, el = elsNow()[ed?.id];
      if (!isObj(el)) return;
      const ta = ed.ta, st = ta.style, t = el.type;
      ta.className = 'wb-editor wb-ed-' + t;
      let b;
      if (t === 'arrow') {
        const pts = arrowPoints(state, el, measure), [mx, my] = pts ? pathMid(pts, labelT(el)) : [0, 0];
        b = { x: mx - 90, y: my - 12, w: 180, h: 0 };
      } else b = boxOf(el, ed.id, measure);
      Object.assign(st, {
        left: b.x + 'px', top: (t === 'container' ? b.y - TITLE - 2 : b.y) + 'px',
        fontSize: (t === 'shape' ? fontPx(el.size, 15) : t === 'text' ? fontPx(el.size, 16) : t === 'container' ? 16 : 13) + 'px',
        textAlign: t === 'shape' ? align(el.textAlign, 'center') : t === 'text' ? align(el.textAlign, 'left') : t === 'arrow' ? 'center' : 'left',
      });
      if (t === 'shape') {
        st.width = b.w + 'px';
        st.color = el.hollow ? 'var(--wb-ink)' : inkOn(colorOf(el.color, 'fill') || FILLS.green);
        // Centre vertically like the drawn label.
        st.height = 'auto';
        st.paddingTop = '8px';
        st.paddingTop = Math.max(8, (b.h - (ta.scrollHeight - 16)) / 2) + 'px';
        st.height = b.h + 'px';
        return emit('editor', { id: ed.id, ta, el });
      }
      const wrap = t === 'text' && num(el.wrap, 0) > 0;
      ta.wrap = t === 'text' && !wrap ? 'off' : 'soft';
      st.width = (wrap ? el.wrap : t === 'text' ? Math.max(b.w, 40) : b.w) + 'px';
      if (t === 'text') st.color = colorOf(el.color, 'stroke') || '';
      st.height = 'auto';
      st.height = ta.scrollHeight + 'px';
      if (t === 'text' && !wrap) st.width = Math.max(40, ta.scrollWidth + 2) + 'px';
      emit('editor', { id: ed.id, ta, el });
    }

    // The on-screen keyboard shrinks the visual viewport; pan so the editor stays above it.
    function keepEditorVisible() {
      const vv = window.visualViewport;
      if (!editing || !vv) return;
      const r = editing.ta.getBoundingClientRect(), dy = Math.min(r.bottom - (vv.offsetTop + vv.height - 12), r.top - (vv.offsetTop + 12));
      if (dy <= 0) return;
      view.y -= dy;
      schedule();
    }
    window.visualViewport?.addEventListener('resize', keepEditorVisible);
    window.visualViewport?.addEventListener('scroll', keepEditorVisible);

    function finishEdit() {
      const ed = editing;
      if (!ed) return;
      editing = null;
      ed.ta.remove();
      nodes.get(ed.id)?.classList.remove('wb-editing');
      renderSelections();
      const el = elsNow()[ed.id], val = ed.ta.value;
      if (!isObj(el)) return;
      // A new text left empty is removed and leaves no undo step.
      if (ed.created && el.type === 'text' && !val.trim()) return edit([{ op: 'delete', coll: 'elements', id: ed.id }]);
      if (ed.created || val !== str(ed.before.elements?.[ed.id]?.[ed.field])) commit(ed.before, [...(ed.created || []), pOp(ed.id, { [ed.field]: val })]);
    }

    // ---- pointer gestures: one pointer edits or pans, two pan + pinch ----
    const pointers = new Map();
    let pinch = null, dragOps = null, dragFrame = 0;
    const mid = () => {
      const [a, b] = [...pointers.values()];
      return { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2, d: Math.hypot(a.x - b.x, a.y - b.y) || 1 };
    };
    // Drags apply once per frame, from positions taken at the start, so remote re-renders cannot make them drift.
    function dragEdit(ops) {
      dragOps = ops;
      dragFrame ||= requestAnimationFrame(flushDrag);
    }
    function dropDrag() {
      cancelAnimationFrame(dragFrame);
      dragFrame = 0;
      dragOps = null;
    }
    function flushDrag() {
      cancelAnimationFrame(dragFrame);
      dragFrame = 0;
      const ops = dragOps;
      dragOps = null;
      if (ops) edit(ops);
    }
    const rectOf = (a, b) => ({ x: Math.min(a.x, b.x), y: Math.min(a.y, b.y), w: Math.abs(a.x - b.x), h: Math.abs(a.y - b.y) });
    function showMarq(r) {
      marq.hidden = !r;
      if (r) Object.assign(marq.style, { left: r.x + 'px', top: r.y + 'px', width: r.w + 'px', height: r.h + 'px' });
    }

    function panG() {
      const vx = view.x, vy = view.y;
      return {
        pan: true,
        move(p, e, g) {
          view.x = vx + e.clientX - g.sx;
          view.y = vy + e.clientY - g.sy;
          schedule();
        },
      };
    }

    function moveG(id, shift, p0) {
      const ids = withGroups([id]), wasSel = selected.has(id);
      if (shift && wasSel) {
        for (const x of ids) selected.delete(x);
        selChanged();
        return {};
      }
      if (!wasSel) select(ids, shift);
      const els = elsNow(), before = state, start = moveSet(els, selected, measure);
      const boxes = new Map([...start.keys()].map((eid) => [eid, elBox(eid)]));
      let last = [];
      return {
        move(p, e) {
          let dx = Math.round(p.x - p0.x), dy = Math.round(p.y - p0.y);
          for (const f of moveHooks) ({ dx, dy } = f({ dx, dy, ids: [...start.keys()], boxes, p, e }) || { dx, dy });
          last = [];
          for (const [eid, ends] of start) {
            const f = shifted(els[eid], dx, dy, ends);
            if (f) last.push(pOp(eid, f));
          }
          dragEdit(last);
        },
        end(moved, p, e) {
          flushDrag();
          emit('moveend', { moved });
          if (moved) commit(before, last);
          else if (!shift && selected.size > ids.length) select(ids);
          // A tap on what was already selected edits its text (touch has no double-click).
          else if (wasSel && e?.pointerType !== 'mouse') startEdit(id);
        },
        cancel() {
          dropDrag();
          emit('moveend', { moved: false });
          if (last.length) edit(invert(last, before));
        },
      };
    }

    function resizeG(id, hd, p0) {
      const el = elsNow()[id], b = boxOf(el, id, measure), before = state, MIN = 20;
      const keepPx = Boolean(TYPES[el?.type]?.keepAnchors), linked = Object.entries(elsNow()).filter(([, a]) => a?.type === 'arrow' && (a.from === id || a.to === id));
      const scaled = (nb) => linked.map(([aid, a]) => {
        const f = {}, loop = a.from === id && a.to === id && Array.isArray(a.points);
        if (loop) f.points = wayPoints(a.points).map(([x, y]) => (keepPx ? [Math.round(x + nb.x + nb.w / 2 - b.x - b.w / 2), y]
          : [Math.round(nb.x + ((x - b.x) * nb.w) / Math.max(b.w, 1)), Math.round(nb.y + ((y - b.y) * nb.h) / Math.max(b.h, 1))]));
        for (const [end, at] of keepPx ? [['from', 'fromAt'], ['to', 'toAt']] : []) {
          const v = a[at];
          if (a[end] === id && Array.isArray(v) && Number.isFinite(v[1])) f[at] = [v[0], clamp(Math.round(((b.y + v[1] * b.h - nb.y) / Math.max(nb.h, 1)) * 1e4) / 1e4, 0, 1)];
        }
        return Object.keys(f).length ? pOp(aid, f) : null;
      }).filter(Boolean);
      let last = [];
      return {
        move(p) {
          const dx = p.x - p0.x, dy = p.y - p0.y;
          let { x, y, w, h: hh } = b;
          if (hd[1] === 'e') w = Math.max(MIN, b.w + dx);
          else {
            w = Math.max(MIN, b.w - dx);
            x = b.x + b.w - w;
          }
          if (hd[0] === 's') hh = Math.max(MIN, b.h + dy);
          else {
            hh = Math.max(MIN, b.h - dy);
            y = b.y + b.h - hh;
          }
          [x, y, w, hh] = [x, y, w, hh].map(Math.round);
          let f = { x, y, w, h: hh };
          if (el.type === 'table') {
            // Tables size from their columns, so scale those.
            const k = w / Math.max(b.w, 1), cols = dict();
            for (const [cid, c] of Object.entries(isObj(el.cols) ? el.cols : {})) cols[cid] = isObj(c) ? { ...c, w: Math.max(30, Math.round(num(c.w, 120) * k)) } : c;
            f = { x, y, cols };
          }
          last = [pOp(id, f), ...scaled({ x, y, w, h: hh })];
          dragEdit(last);
        },
        end(moved) {
          flushDrag();
          if (moved) commit(before, last);
        },
        cancel() {
          dropDrag();
          if (last.length) edit(invert(last, before));
        },
      };
    }

    function marqueeG(p0, add) {
      return {
        move(p) { showMarq(rectOf(p0, p)); },
        end(moved, p) {
          showMarq(null);
          if (!moved) return;
          const r = rectOf(p0, p), ids = [];
          for (const id of Object.keys(elsNow())) {
            const b = elBox(id);
            if (b && b.x >= r.x && b.y >= r.y && b.x + b.w <= r.x + r.w && b.y + b.h <= r.y + r.h) ids.push(id);
          }
          select(ids, add);
        },
        cancel() { showMarq(null); },
      };
    }

    const PRESET = {
      block: [{ type: 'shape', kind: 'rounded', color: 'green' }, 160, 80],
      sticky: [{ type: 'shape', kind: 'rounded', color: 'yellow' }, 160, 160],
      section: [{ type: 'container', text: 'Khung mới' }, 400, 300],
      text: [{ type: 'text', text: '' }, 0, 20],
    };
    // Click places a default size; drag draws the box.
    function createG(kind, p0) {
      const [base, dw, dh] = PRESET[kind];
      return {
        move(p) { if (kind !== 'text') showMarq(rectOf(p0, p)); },
        end(moved, p) {
          showMarq(null);
          const r = rectOf(p0, p), big = moved && kind !== 'text' && r.w >= 20 && r.h >= 20;
          const el = { ...base, x: Math.round(big ? r.x : p0.x - dw / 2), y: Math.round(big ? r.y : p0.y - dh / 2) };
          if (kind !== 'text') Object.assign(el, { w: Math.round(big ? r.w : dw), h: Math.round(big ? r.h : dh) });
          const before = state, { id, ops } = create(el, kind === 'section');
          setTool('select');
          select([id]);
          if (kind === 'text' || kind === 'sticky') startEdit(id, before, ops);
          else commit(before, ops);
        },
        cancel() { showMarq(null); },
      };
    }

    function penG(p0) {
      const pts = [p0.x, p0.y];
      const draw = () => tmpLayer.replaceChildren(drawEl('', { type: 'stroke', x: 0, y: 0, points: pts, width: 3 }));
      draw();
      return {
        move(p) {
          const n = pts.length;
          if (n >= MAX_PEN || Math.hypot(p.x - pts[n - 2], p.y - pts[n - 1]) < 2 / view.z) return;
          pts.push(p.x, p.y);
          draw();
        },
        end() {
          tmpLayer.replaceChildren();
          if (pts.length < 4) return;
          const x = Math.floor(Math.min(...pts.filter((_, i) => i % 2 === 0))), y = Math.floor(Math.min(...pts.filter((_, i) => i % 2)));
          const points = pts.map((v, i) => Math.round((v - (i % 2 ? y : x)) * 10) / 10);
          const before = state, { ops } = create({ type: 'stroke', x, y, points, width: 3 });
          commit(before, ops);
        },
        cancel() { tmpLayer.replaceChildren(); },
      };
    }

    function arrowTarget(p, from) {
      const id = hitTest(state, p.x, p.y, measure, true);
      return id && id !== from && boxed(elsNow()[id]) ? id : [Math.round(p.x), Math.round(p.y)];
    }
    function targetAt(x, y, skip) {
      const els = elsNow(), ids = zOrder(state).filter((id) => id !== skip && boxed(els[id]));
      return ids.findLast((id) => hits(state, id, els[id], x, y, measure)) || ids.findLast((id) => inBox(boxOf(els[id], id, measure), x, y)) || null;
    }
    function arrowG(fromId, side, p0) {
      const from = fromId || [Math.round(p0.x), Math.round(p0.y)];
      const make = (p) => {
        const a = { type: 'arrow', from, to: arrowTarget(p, fromId) };
        if (side) a.fromSide = side;
        return a;
      };
      return {
        move(p) {
          const a = make(p);
          tmpLayer.replaceChildren(drawEl('', a, arrowPoints(state, a, measure)));
        },
        end(moved, p) {
          tmpLayer.replaceChildren();
          if (!moved) return;
          const before = state, { id, ops } = create(make(p));
          commit(before, ops);
          setTool('select');
          select([id]);
        },
        cancel() { tmpLayer.replaceChildren(); },
      };
    }

    function gesturePt(e) {
      let p = toBoard(view, e.clientX, e.clientY);
      if (tool !== 'select') for (const f of pointHooks) p = f(p, tool, e) || p;
      return p;
    }
    function startGesture(e, p) {
      if (!me?.canEdit || spaceDown || e.button === 1) return panG();
      if (pluginTools.has(tool)) return pluginTools.get(tool).gesture(p, e) || {};
      if (tool === 'pen') return penG(p);
      if (tool !== 'select' && tool !== 'arrow') return createG(tool, p);
      const k = e.target.closest('.wb-handle, .wb-dot');
      if (knobGestures.has(k)) return knobGestures.get(k)(p, e) || {};
      if (k?.dataset.handle) return resizeG(k.dataset.id, k.dataset.handle, p);
      if (k) return arrowG(k.dataset.id, k.dataset.side, p);
      const id = hitTest(state, p.x, p.y, measure);
      if (tool === 'arrow') return arrowG(id && boxed(elsNow()[id]) ? id : null, null, p);
      if (id) return moveG(id, e.shiftKey, p);
      if (e.shiftKey) return marqueeG(p, true);
      const sec = hitTest(state, p.x, p.y, measure, true), g = panG();
      // A click without drag selects the section around it, or clears the selection on bare board.
      g.end = (moved) => { if (!moved) select(sec ? withGroups([sec]) : []); };
      g.cancel = () => {};
      // Touch has no shift: a still long-press on empty space starts a marquee.
      if (e.pointerType !== 'mouse') {
        setTimeout(() => {
          if (gesture !== g || g.moved) return;
          gesture = Object.assign(marqueeG(p, false), { sx: g.sx, sy: g.sy, moved: false });
          root.classList.remove('wb-panning');
          showMarq(rectOf(p, p));
        }, 500);
      }
      return g;
    }

    function stopGesture() {
      const g = gesture;
      gesture = null;
      if (g?.cancel) g.cancel();
      else g?.end?.(true);
    }

    function resetPointers() {
      stopGesture();
      pinch = null;
      pointers.clear();
      root.classList.remove('wb-panning');
    }
    let downKnob = null;
    root.addEventListener('pointerdown', (e) => {
      downKnob = e.target.closest('.wb-handle');
      // A new primary pointer means earlier ones ended without an up event (ghosts).
      if (e.isPrimary && pointers.size) resetPointers();
      const t = e.pointerType !== 'mouse';
      if (t !== touchUI) {
        // Hybrid devices: palette and bar follow the input in use.
        touchUI = t;
        updatePalette();
        placeActions();
      }
      if (e.target.closest('.wb-ui, a, .wb-editor') || pointers.size >= 2 || (e.pointerType === 'mouse' && e.button > 1)) return;
      // Touch and pen: no compatibility mousedown, which would blur an editor opened on pointerup.
      if (e.button === 1 || touchUI) e.preventDefault();
      finishEdit();
      hoverId = null;
      root.setPointerCapture(e.pointerId);
      pointers.set(e.pointerId, { x: e.clientX, y: e.clientY });
      if (pointers.size === 2) {
        stopGesture();
        pinch = mid();
      } else {
        gesture = Object.assign(startGesture(e, gesturePt(e)), { sx: e.clientX, sy: e.clientY, moved: false });
      }
      if (pinch || gesture?.pan) root.classList.add('wb-panning');
      placeActions();
    });
    root.addEventListener('pointermove', (e) => {
      sendCursor(e);
      const pt = pointers.get(e.pointerId);
      if (!pt) return hover(e);
      pt.x = e.clientX;
      pt.y = e.clientY;
      if (pointers.size === 1) {
        const g = gesture;
        // Fingers wobble: a bigger slop keeps taps as taps.
        if (!g?.move || (!g.moved && Math.hypot(e.clientX - g.sx, e.clientY - g.sy) < (e.pointerType === 'mouse' ? 3 : 8))) return;
        g.moved = true;
        return g.move(gesturePt(e), e, g);
      }
      const m = mid();
      view.x += m.x - pinch.x;
      view.y += m.y - pinch.y;
      zoomAt(m.x, m.y, m.d / pinch.d);
      pinch = m;
    });
    const up = (e) => {
      if (!pointers.delete(e.pointerId)) return;
      if (pinch) {
        pinch = null;
        // The finger still down keeps panning.
        const [rest] = pointers.values();
        if (rest) gesture = Object.assign(panG(), { sx: rest.x, sy: rest.y, moved: true });
      } else if (gesture) {
        const g = gesture, p = gesturePt(e);
        gesture = null;
        if (e.type === 'pointercancel' && g.cancel) g.cancel();
        else {
          // The browser may coalesce the last move away; the release point is final.
          if (g.moved && e.type === 'pointerup') g.move?.(p, e, g);
          g.end?.(g.moved, p, e);
        }
      }
      if (!pointers.size) {
        gesture = null;
        root.classList.remove('wb-panning');
        // A lifted finger leaves no cursor behind for others.
        if (e.pointerType !== 'mouse') queuePresence(null);
        placeActions();
      }
    };
    root.addEventListener('pointerup', up);
    root.addEventListener('pointercancel', up);
    root.addEventListener('lostpointercapture', up);
    root.addEventListener('pointerleave', (e) => { if (e.pointerType === 'mouse') queuePresence(null); });
    // Long-press on touch would open the context menu (and cancel the pointer) instead of a marquee.
    root.addEventListener('contextmenu', (e) => { if (touchUI && !e.target.closest('.wb-editor')) e.preventDefault(); });

    // Connector dots follow the hovered block, and stay while the pointer travels out to them.
    function hover(e) {
      if (e.pointerType !== 'mouse' || !me?.canEdit || tool !== 'select') return;
      const p = toBoard(view, e.clientX, e.clientY);
      let id = e.target.closest('.wb-dot, .wb-handle') ? hoverId : hitTest(state, p.x, p.y, measure);
      const b = !id && hoverId ? elBox(hoverId) : null, pad = 28 / view.z;
      if (b && inBox({ x: b.x - pad, y: b.y - pad, w: b.w + 2 * pad, h: b.h + 2 * pad }, p.x, p.y)) id = hoverId;
      if (id && !boxed(elsNow()[id])) id = null;
      if (id !== hoverId) {
        hoverId = id;
        renderSelections();
      }
    }

    root.addEventListener('dblclick', (e) => {
      if (!me?.canEdit || tool !== 'select' || editing || e.target.closest('.wb-ui, .wb-editor') || knobGestures.has(e.target.closest('.wb-handle')) || knobGestures.has(downKnob)) return;
      const p = toBoard(view, e.clientX, e.clientY), id = hitTest(state, p.x, p.y, measure, true);
      if (id) startEdit(id);
    });

    const typing = (t) => t instanceof Element && t.closest('textarea, input, select, [contenteditable]');
    document.addEventListener('keydown', (e) => {
      if (typing(e.target)) return;
      if (e.key === ' ') {
        e.preventDefault();
        spaceDown = true;
        root.classList.add('wb-space');
        return;
      }
      if (keyHooks.some((f) => f(e))) return e.preventDefault();
      if (!me?.canEdit) return;
      const mod = e.metaKey || e.ctrlKey, k = e.key.toLowerCase();
      const keyed = !mod && !e.altKey && [...pluginTools.values()].find((t) => t.key === k);
      if (keyed) return setTool(keyed.id);
      if (mod && (k === 'z' || k === 'y')) {
        e.preventDefault();
        undo(k === 'y' || e.shiftKey);
      } else if (e.key === 'Delete' || e.key === 'Backspace') {
        e.preventDefault();
        removeSelected();
      } else if (e.key === 'Escape') {
        if (tool !== 'select') setTool('select');
        else select([]);
      }
    });
    const spaceUp = () => {
      spaceDown = false;
      root.classList.remove('wb-space');
    };
    document.addEventListener('keyup', (e) => { if (e.key === ' ') spaceUp(); });
    addEventListener('blur', spaceUp);
    root.addEventListener('wheel', (e) => {
      e.preventDefault();
      const dy = e.deltaMode === 1 ? e.deltaY * 33 : e.deltaY;
      // Trackpad pinch arrives as ctrl+wheel; plain wheel and trackpad scroll pan.
      if (e.ctrlKey || e.metaKey) return zoomAt(e.clientX, e.clientY, Math.exp(-dy * (e.ctrlKey ? 0.01 : 0.002)));
      view.x -= e.deltaX;
      view.y -= e.deltaY;
      schedule();
    }, { passive: false });
    addEventListener('resize', () => {
      const r = root.getBoundingClientRect();
      view.left = r.left;
      view.top = r.top;
      fitOnce();
      schedule();
    });

    // ---- presence ----
    let lastCursor = null, lastSent = 0, presTimer = 0, presExtra = null;
    // Only after this stream's hello, so the server knows me.client.
    const canSend = () => Boolean(me?.canEdit && liveTok && live);
    const lasering = () => Boolean(me && !me.canEdit && liveTok && live && Array.isArray(presExtra?.laser));
    function post(path, body, signal) {
      // A string body goes as text/plain, so the opaque-origin fetch needs no CORS preflight.
      return fetch(`/t/${liveTok}/_live/${path}`, { method: 'POST', body: JSON.stringify(body), signal });
    }
    function flushPresence() {
      presTimer = 0;
      if (lasering()) {
        lastSent = Date.now();
        return post('presence', { client: me.client, laser: presExtra.laser }).catch(() => {});
      }
      if (!canSend()) return;
      lastSent = Date.now();
      // Presence is best-effort; a lost update is replaced by the next one or the heartbeat.
      // Bounded so a huge selection stays under the server's 64 KB presence body cap.
      post('presence', { ...presExtra, client: me.client, cursor: lastCursor, selection: [...selected].slice(0, 500) }).catch(() => {});
    }
    function queuePresence(cursor) {
      lastCursor = cursor;
      if (!(canSend() || lasering()) || presTimer) return;
      presTimer = setTimeout(flushPresence, Math.max(0, PRESENCE_MS - (Date.now() - lastSent)));
    }
    function sendCursor(e) {
      if (e.pointerType !== 'mouse' && !pointers.size) return;
      const p = toBoard(view, e.clientX, e.clientY);
      queuePresence({ x: Math.round(p.x), y: Math.round(p.y) });
    }
    setInterval(() => { if (canSend() && Date.now() - lastSent > HEARTBEAT_MS - 500) flushPresence(); }, HEARTBEAT_MS);

    const peerColor = (p) => (HEX.test(p.by?.color) ? p.by.color : '#7a6f63');
    const peerName = (p) => str(p.by?.name) || 'Thành viên';

    function renderCursors() {
      for (const [client, p] of peers) {
        let n = p.node;
        if (!n) {
          n = p.node = h('div', 'wb-cursor', cursorLayer);
          const g = s('svg', { width: 14, height: 18, viewBox: '0 0 14 18' }, n);
          s('path', { d: 'M1 1 L1 15 L5 11.5 L8 17 L10.5 16 L7.5 10.5 L12.5 10.5 Z', stroke: '#fff', 'stroke-width': 1.2 }, g);
          h('span', '', n);
          n.dataset.client = client;
        }
        n.style.color = n.lastChild.style.background = peerColor(p);
        n.lastChild.textContent = peerName(p);
        n.hidden = !p.cursor;
        if (p.cursor) n.style.transform = `translate(${num(p.cursor.x, 0) * view.z + view.x}px,${num(p.cursor.y, 0) * view.z + view.y}px)`;
      }
    }

    function outline(b, cls, color) {
      const n = h('div', cls, selLayer);
      Object.assign(n.style, { left: b.x + 'px', top: b.y + 'px', width: b.w + 'px', height: b.h + 'px' });
      if (color) n.style.outlineColor = color;
    }
    function knob(cls, x, y, data) {
      const n = h('div', cls, selLayer);
      n.style.left = x + 'px';
      n.style.top = y + 'px';
      Object.assign(n.dataset, data);
      return n;
    }
    function addKnob(x, y, gesture, cls) {
      const n = knob('wb-handle' + (cls ? ' ' + cls : ''), x, y, {});
      knobGestures.set(n, gesture);
      return n;
    }

    // Peer outlines, own outlines, then resize handles and connector dots.
    function renderSelections() {
      selLayer.replaceChildren();
      const els = state.elements || {};
      for (const p of peers.values()) {
        for (const id of p.sel) {
          const b = elBox(id);
          if (b) outline(b, 'wb-peer-sel', peerColor(p));
        }
      }
      for (const id of selected) {
        const b = id === editing?.id ? null : elBox(id);
        if (b) outline(b, 'wb-sel');
      }
      placeActions();
      if (!me?.canEdit || tool !== 'select' || editing) return;
      const one = selected.size === 1 ? [...selected][0] : null;
      for (const f of handleHooks) {
        try {
          f([...selected], addKnob);
        } catch (err) {
          report(err);
        }
      }
      if (one && resizable(els[one]) && !els[one].locked) {
        const b = elBox(one);
        for (const hd of ['nw', 'ne', 'sw', 'se']) knob('wb-handle wb-' + hd, b.x + (hd[1] === 'e' ? b.w : 0), b.y + (hd[0] === 's' ? b.h : 0), { handle: hd, id: one });
      }
      const dot = hoverId && Object.hasOwn(els, hoverId) ? hoverId : one;
      if (!dot || !boxed(els[dot])) return;
      const b = elBox(dot);
      for (const [side, [nx, ny]] of Object.entries(NORMAL)) {
        const [ax, ay] = anchor(b, side), n = knob('wb-dot', ax, ay, { side, id: dot });
        n.style.setProperty('--nx', nx);
        n.style.setProperty('--ny', ny);
      }
    }

    function renderPeople() {
      people.replaceChildren();
      const seen = new Set(), list = me ? [{ by: { name: me.name, color: me.color }, self: true }] : [];
      for (const [client, p] of peers) {
        const key = p.by?.id ? 'u' + p.by.id : client;
        if (seen.has(key) || (me && p.by?.id && p.by.id === me.id)) continue;
        seen.add(key);
        list.push(p);
      }
      for (const p of list.slice(0, 6)) {
        const a = h('div', 'wb-avatar', people), name = peerName(p);
        a.style.background = peerColor(p);
        a.textContent = ([...name.trim()][0] || '?').toUpperCase();
        a.title = p.self ? name + ' (bạn)' : name;
      }
      if (list.length > 6) h('div', 'wb-avatar wb-more', people).textContent = '+' + (list.length - 6);
    }

    function dropPeer(client) {
      peers.get(client)?.node?.remove();
      peers.delete(client);
    }

    function onPresence(p) {
      if (!p?.client || p.client === me?.client) return;
      if (p.gone) dropPeer(p.client);
      else {
        const old = peers.get(p.client);
        peers.set(p.client, { by: p.by, cursor: isObj(p.cursor) ? p.cursor : null, sel: Array.isArray(p.selection) ? p.selection : [], t: Date.now(), node: old?.node });
      }
      renderCursors();
      renderSelections();
      renderPeople();
      emit('presence', p);
    }

    // A presence may arrive after its client's gone, so silent peers expire.
    setInterval(() => {
      let n = 0;
      for (const [client, p] of peers) if (Date.now() - p.t > PEER_TTL) dropPeer(client), n++;
      if (n) {
        renderSelections();
        renderPeople();
      }
    }, 5000);

    // ---- connection ----
    function setStatus(text) {
      statusEl.textContent = text;
      statusEl.hidden = !text;
      statusEl.classList.toggle('wb-lost', text !== '' && text !== 'Đang kết nối…');
    }

    function onHello(h0) {
      if (h0.final) {
        // Thumbnail render: the server ends the stream after this snapshot; close first so nothing below can leave a reconnect.
        es?.close();
        es = null;
      }
      me = h0.me;
      live = true;
      if (h0.liveToken) liveTok = h0.liveToken;
      retry = 0;
      retried403 = retried403 === 'wait';
      for (const c of [...peers.keys()]) dropPeer(c);
      if (h0.snapshot) {
        // Own unconfirmed edits survive a reconnect and are re-applied on the fresh snapshot.
        outbox.reset(applyOps({}, recordsToOps(h0.snapshot)).state, num(h0.seq, 0));
        state = outbox.view();
        renderAll();
        showTitle();
        editGone();
      } else applyRemote(recordsToOps(h0.changes || []), num(h0.seq, 0));
      seq = h0.seq;
      roEl.hidden = Boolean(me?.canEdit);
      tools.hidden = !me?.canEdit;
      if (!me?.canEdit) lostRights();
      paintTool();
      updatePalette();
      metaMissing = !isObj(state.meta?.board);
      refreshPanels();
      if (h0.final) {
        live = false;
        // A screenshot shows the board only, not viewer chrome.
        roEl.hidden = people.hidden = zoomBar.hidden = panelsEl.hidden = true;
      } else {
        // Back online: send pending edits now, not after the last failure's backoff.
        clearTimeout(flushTimer);
        flushTimer = 0;
        failures = 0;
        scheduleFlush(0);
        // Announce at once so others list this editor before the first heartbeat.
        queuePresence(lastCursor);
      }
      setStatus('');
      renderPeople();
      renderSelections();
      fitOnce();
      emit('hello', { final: Boolean(h0.final), me });
    }

    let held = null;
    const listen = (src, name, fn) => src.addEventListener(name, (e) => {
      let d;
      // The server only sends JSON; a garbled event is dropped and the next reconnect resyncs.
      try { d = JSON.parse(e.data); } catch (_) { return; }
      if (!held) return fn(d);
      if (name === 'hello' && d.final && es === src) {
        src.close();
        es = null;
      }
      held.push(() => fn(d));
    });
    function loadModules() {
      const dir = /^(.*\/)whiteboard@1\.js(?:[?#].*)?$/.exec(SELF)?.[1];
      if (!dir) return;
      held = [];
      const tags = MODULES.flatMap((m) => {
        const js = h('script'), css = h('link');
        js.async = false;
        js.src = dir + `whiteboard-${m}@1.js`;
        css.rel = 'stylesheet';
        css.href = dir + `whiteboard-${m}@1.css`;
        return [css, js];
      });
      let left = tags.length;
      const timer = setTimeout(release, MODULE_WAIT_MS);
      for (const n of tags) {
        n.onload = n.onerror = () => { if (--left === 0) release(); };
        document.head.append(n);
      }
      function release() {
        clearTimeout(timer);
        const q = held;
        held = null;
        q?.forEach((f) => f());
      }
    }

    // EventSource hides the HTTP status; after repeated failures one fetch tells a refusal from a network outage.
    async function refused(url) {
      const ac = new AbortController();
      try {
        const r = await fetch(url, { signal: ac.signal });
        ac.abort();
        return r.status === 401 || r.status === 403 || r.status === 404;
      } catch (_) {
        return false; // offline or server down: keep retrying
      }
    }

    function connect() {
      setStatus('Đang kết nối…');
      live = false;
      const url = (liveTok ? '/t/' + liveTok : base) + '/_live/stream' + (seq ? '?since=' + seq : '');
      const src = es = new EventSource(url);
      listen(src, 'hello', onHello);
      listen(src, 'batch', (b) => {
        if (!(b.seq > seq) || !Array.isArray(b.ops)) return;
        applyRemote(b.ops, b.seq);
        seq = b.seq;
      });
      listen(src, 'presence', onPresence);
      // EventSource would retry the first URL forever; reconnect by hand with the live token and since.
      src.onerror = async () => {
        src.close();
        if (es !== src) return;
        es = null;
        live = false;
        if (!liveTok && Date.now() - loadedAt > PUBLIC_TTL) return setStatus('Mất kết nối · tải lại trang để xem tiếp');
        setStatus('Mất kết nối');
        if (++retry >= MAX_RETRY && await refused(url)) {
          revoke();
          return setStatus('Mất quyền truy cập hoặc phiên đã hết — tải lại trang');
        }
        setTimeout(connect, Math.min(30000, 1000 * 2 ** (retry - 1)) * (0.5 + Math.random() / 2));
      };
    }

    pluginApi = makeApi();
    for (const fn of plugins.splice(0)) runPlugin(fn);
    paint();
    loadModules();
    connect();

    function makeApi() {
      const on = (name, fn) => {
        (listeners[name] ||= []).push(fn);
        if (name === 'hello' && lastHello) fn(lastHello);
        return () => listeners[name].splice(listeners[name].indexOf(fn) >>> 0, 1);
      };
      const rerender = () => { if (Object.keys(elsNow()).length) renderAll(); };
      return {
        get state() { return state; },
        get elements() { return elsNow(); },
        get selection() { return [...selected]; },
        get view() { return { ...view }; },
        get me() { return me; },
        get tool() { return tool; },
        get editing() { return editing ? editing.id : null; },
        canEdit: () => Boolean(me?.canEdit),
        root, world, tmpLayer,
        toBoard: (clientX, clientY) => toBoard(view, clientX, clientY),
        box: elBox,
        extent: elExtent,
        hitTest: (x, y, inner) => hitTest(state, x, y, measure, inner),
        targetAt,
        arrowPoints: (el) => (isObj(el) && el.type === 'arrow' ? arrowPoints(state, el, measure) : null),
        pathAt: pathMid,
        rowBox: (id, row) => rowBoxOf(state, id, row),
        rowAt(id, x, y) {
          const el = elsNow()[id], rows = isObj(el) ? TYPES[el.type]?.rows?.(el, id) : null;
          return Array.isArray(rows) ? rows.findIndex((b) => inBox(b, x, y)) : -1;
        },
        drawEl: (el, id = '') => drawEl(id, el, el?.type === 'arrow' ? arrowPoints(state, el, measure) : undefined),
        tmp: (...ns) => tmpLayer.replaceChildren(...ns),
        marquee: showMarq,
        setView(v) {
          Object.assign(view, { x: num(v.x, view.x), y: num(v.y, view.y), z: clamp(num(v.z, view.z), MINZ, MAXZ) });
          schedule();
        },
        zoomAt, fit,
        edit, commit, create, newId, orderOp,
        patchOp: pOp,
        drag: dragEdit, flushDrag, dropDrag,
        select, setTool, toast, startEdit, finishEdit, removeSelected, duplicate,
        undo: () => undo(false), redo: () => undo(true),
        addTool(t) {
          const label = str(t.label), glyph = str(t.glyph);
          let b = toolBtns.get(t.id);
          if (b) Object.assign(b, { title: label, textContent: glyph }).setAttribute('aria-label', label);
          else {
            b = tbtn(label, glyph, () => setTool(t.id));
            tools.insertBefore(b, toolSep);
            toolBtns.set(t.id, b);
          }
          pluginTools.set(t.id, { id: t.id, gesture: t.gesture, key: t.key ? String(t.key).toLowerCase() : '' });
          paintTool();
          return b;
        },
        addRenderer(type, r) {
          TYPES[type] = r;
          rerender();
        },
        addShape(kind, k) {
          SHAPES[kind] = k;
          rerender();
        },
        addDecorator(fn) {
          DECOR.push(fn);
          rerender();
        },
        addHitFrame(fn) { HIT_FRAMES.push(fn); },
        addPanel(node, update) {
          node.hidden = true;
          panelsEl.append(node);
          panels.push({ node, update });
          refreshPanels();
        },
        addHandles(fn) { handleHooks.push(fn); },
        addKey(fn) { keyHooks.push(fn); },
        onMove(fn) { moveHooks.push(fn); },
        onPoint(fn) { pointHooks.push(fn); },
        moveOps(ids, dx, dy) {
          const els = elsNow(), out = [];
          for (const [id, ends] of moveSet(els, ids, measure)) {
            const f = shifted(els[id], dx, dy, ends);
            if (f) out.push(pOp(id, f));
          }
          return out;
        },
        on,
        setPresence(extra) {
          presExtra = isObj(extra) ? extra : null;
          queuePresence(lastCursor);
        },
        get peers() { return peers; },
        colorOf, fontPx, strokePoints, nearLine, dims, isObj, num, str, clamp, h, s, FILLS, STROKES,
      };
    }

    window.__wb.undoStack = undoStack;
    window.__wb.board = {
      get state() { return state; },
      get seq() { return seq; },
      get me() { return me; },
      get outbox() { return outbox; },
      get tool() { return tool; },
      get editing() { return editing ? editing.id : null; },
      view, nodes, sizes, peers, selected, undoStack, redoStack, fit, renderIds, renderSelections, queuePresence, post,
      // Editing entry points for Task 8 (touch) and browser tests.
      edit, commit, select, setTool, startEdit, finishEdit, removeSelected, toast,
      undo: () => undo(false), redo: () => undo(true),
    };
  }

  function runPlugin(fn) {
    try {
      fn(pluginApi);
    } catch (err) {
      if (typeof reportError !== 'function') throw err;
      reportError(err);
    }
  }
  window.Whiteboard = { register: (fn) => (pluginApi ? runPlugin(fn) : plugins.push(fn)) };

  window.__wb = { applyOps, invert, Outbox, netSkipped, viewportContent, moveSet, shifted, dupEls, orderWith, placeBar, layoutText, routeArrow, hitTest, toBoard, parseInline, colorOf, zOrder, boxOf, arrowPoints, recordsToOps, routeConnector };
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', init);
  else init();
})();
