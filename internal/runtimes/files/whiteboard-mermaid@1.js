(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  if (!window.__wbDiagram) return;
  const { detect, parse, layered, layeredRoutes, tree, MAX_CHARS, MAX_NODES } = window.__wbDiagram;
  const GROUP_X = 24, GROUP_TOP = 44;
  const MAX_ITEMS = 50, MAX_BOARD = 2000, CH = 8, MAX_RECORD_BYTES = 200 << 10, MAX_PAGE_BYTES = 4 << 20;
  const utf8Bytes = (t) => t.length + (t.match(/[\u0080-\u07ff]/g)?.length || 0) + (t.match(/[\u0800-\uffff]/g)?.length || 0) * 2;
  const LIFE_W = 120, OBJ_HEAD = 40, ACTOR_HEAD = 64, SEQ_ROW = 40, SELF_DROP = 30, SELF_LOOP = 40, NOTE_W = 140;
  const REC_W = 220, REC_HEAD = 34, REC_STEREO = 16, REC_ROW = 26, REC_PAD = 8;
  const round4 = (v) => Math.round(v * 1e4) / 1e4;

  const recordHeight = (el) => REC_HEAD + (el.stereotype ? REC_STEREO : 0)
    + (Array.isArray(el.sections) ? el.sections : []).reduce((s, sec) => s + REC_PAD + (Array.isArray(sec) ? sec.length : 0) * REC_ROW, 0);

  const textSize = (text, cw = CH) => {
    const ls = String(text).split('\n');
    return { w: Math.max(...ls.map((l) => l.length)) * cw, h: ls.length * 20 };
  };

  const FLOW_SIZE = {
    'flow.process': [140, 70], rounded: [140, 70], 'flow.terminator': [140, 56], 'flow.decision': [140, 100], 'flow.database': [100, 110],
    'flow.connector': [50, 50], 'flow.data': [150, 70], 'flow.manual-input': [150, 70], 'flow.predefined': [150, 70], 'flow.preparation': [150, 70], 'flow.offpage': [110, 70],
  };

  function flowSize(kind, text) {
    const [bw, bh] = FLOW_SIZE[kind] || [140, 70], t = textSize(text);
    if (kind === 'flow.connector') {
      const d = Math.max(bw, t.w + 24, t.h + 24);
      return { w: d, h: d };
    }
    const k = kind === 'flow.decision' ? 1.6 : 1;
    return { w: Math.max(bw, Math.ceil(t.w * k + 40)), h: Math.max(bh, Math.ceil(t.h * k + 30)) };
  }

  function edgeEl(from, to, e) {
    const el = { type: 'arrow', from, to, headStart: e.start, headEnd: e.end };
    if (e.label) el.label = e.label;
    if (e.style === 'dashed' || e.dashed) el.lineStyle = 'dashed';
    if (e.style === 'thick') el.strokeWidth = 4;
    return el;
  }

  const withRoute = (el, r) => (r ? { ...el, fromSide: r.fromSide, toSide: r.toSide, ...(r.points.length ? { points: r.points } : {}) } : el);
  const flipped = (r) => ({ fromSide: r.toSide, toSide: r.fromSide, points: [...r.points].reverse() });
  const offset = (r, dx, dy) => ({ ...r, points: r.points.map(([x, y]) => [x + dx, y + dy]) });

  function compound(nodes, groups, edges, dir) {
    const parentOf = new Map([...groups.map((g) => ['g:' + g.id, g.parent ? 'g:' + g.parent : '']), ...nodes.map((n) => [n.id, n.group ? 'g:' + n.group : ''])]);
    const sizeOf = new Map(nodes.map((n) => [n.id, { w: n.w, h: n.h }])), rel = new Map(), levelRoutes = new Map();
    const lift = (key, level) => {
      for (let k = key; parentOf.has(k); k = parentOf.get(k)) if (parentOf.get(k) === level) return k;
      return null;
    };
    const lay = (level) => {
      const kids = [...parentOf.keys()].filter((k) => parentOf.get(k) === level && (!k.startsWith('g:') || lay(k)));
      if (!kids.length) return null;
      const lifted = edges.map(([a, b]) => [lift(a, level), lift(b, level)]);
      const { pos, routes } = layeredRoutes(kids.map((k) => ({ id: k, ...sizeOf.get(k) })), lifted, dir);
      rel.set(level, pos);
      levelRoutes.set(level, [...routes].filter(([e]) => lifted[e][0] === edges[e][0] && lifted[e][1] === edges[e][1]));
      const w = Math.max(...kids.map((k) => pos[k].x + sizeOf.get(k).w)), h = Math.max(...kids.map((k) => pos[k].y + sizeOf.get(k).h));
      if (level) sizeOf.set(level, { w: w + 2 * GROUP_X, h: h + GROUP_TOP + GROUP_X });
      return true;
    };
    lay('');
    const abs = Object.create(null), boxes = new Map(), routes = new Map();
    const put = (level, ox, oy) => {
      for (const [k, p] of Object.entries(rel.get(level) || {})) {
        abs[k] = { x: ox + p.x, y: oy + p.y };
        if (k.startsWith('g:')) {
          boxes.set(k, { ...abs[k], ...sizeOf.get(k) });
          put(k, abs[k].x + GROUP_X, abs[k].y + GROUP_TOP);
        }
      }
      for (const [e, r] of levelRoutes.get(level) || []) routes.set(e, offset(r, ox, oy));
    };
    put('', 0, 0);
    return { pos: abs, boxes, routes };
  }

  function buildFlow(m) {
    const groupIds = new Set(m.groups.map((g) => g.id)), shaped = new Set(m.nodes.filter((n) => n.shaped).map((n) => n.id));
    const asGroup = (id) => groupIds.has(id) && !shaped.has(id);
    const keyOf = (id) => (asGroup(id) ? 'g:' + id : 'n:' + id);
    const nodes = m.nodes.filter((n) => !asGroup(n.id)).map((n) => ({ id: 'n:' + n.id, n, group: n.group, ...flowSize(n.kind, n.text) }));
    const edges = m.edges.map((e) => [keyOf(e.from), keyOf(e.to)]), { pos, boxes, routes } = compound(nodes, m.groups, edges, m.dir);
    const items = nodes.map(({ id, n, w, h }) => ({ key: id, el: { type: 'shape', kind: n.kind, x: pos[id].x, y: pos[id].y, w, h, text: n.text } }));
    const containers = m.groups.filter((g) => boxes.has('g:' + g.id)).map((g) => ({ key: 'g:' + g.id, back: true, el: { type: 'container', ...boxes.get('g:' + g.id), text: g.title } }));
    const known = new Set([...items, ...containers].map((i) => i.key));
    const arrows = m.edges.map((e, i) => [e, i]).filter(([e]) => known.has(keyOf(e.from)) && known.has(keyOf(e.to)))
      .map(([e, i]) => ({ key: 'e:' + i, el: withRoute(edgeEl(keyOf(e.from), keyOf(e.to), e), routes.get(i)) }));
    return [...containers, ...items, ...arrows];
  }

  function seqColumns(m) {
    const idx = new Map(m.parts.map((p, i) => [p.id, i])), gaps = m.parts.map(() => 200), cx = new Map();
    for (const s of m.steps) {
      if (s.t !== 'msg') continue;
      const a = idx.get(s.from), b = idx.get(s.to), g = a === b ? a : Math.abs(a - b) === 1 ? Math.min(a, b) : -1;
      if (g >= 0) gaps[g] = Math.max(gaps[g], s.label.length * 7 + 60 + (a === b ? SELF_LOOP : 0));
    }
    let at = LIFE_W / 2;
    m.parts.forEach((p, i) => {
      cx.set(p.id, at);
      at += gaps[i];
    });
    return cx;
  }

  function seqNote(s, cx, y) {
    const xs = s.who.map((w) => cx.get(w)), lo = Math.min(...xs), hi = Math.max(...xs);
    const x = s.pos === 'right of' ? hi + 20 : s.pos === 'left of' ? lo - 20 - NOTE_W : lo - NOTE_W / 2;
    const w = s.pos === 'over' ? hi - lo + NOTE_W : NOTE_W;
    return { type: 'shape', kind: 'uml.note', x, y, w, h: 24 + s.text.split('\n').length * 18, text: s.text };
  }

  function seqWalk(m, cx) {
    const out = { msgs: [], notes: [], frames: [], acts: new Map(m.parts.map((p) => [p.id, []])) }, open = [], stacks = new Map(m.parts.map((p) => [p.id, []]));
    const touch = (ids) => open.forEach((f) => ids.forEach((id) => f.parts.add(id)));
    const closeAct = (who, y) => { if (stacks.get(who).length) out.acts.get(who).push([stacks.get(who).pop(), y]); };
    let y = ACTOR_HEAD + 30;
    const step = {
      msg: (s) => {
        touch([s.from, s.to]);
        if (s.act === '+') stacks.get(s.to).push(y);
        if (s.act === '-') closeAct(s.from, y);
        out.msgs.push({ s, y });
        y += SEQ_ROW + (s.from === s.to ? SELF_DROP : 0);
      },
      note: (s) => {
        touch(s.who);
        const el = seqNote(s, cx, y);
        out.notes.push(el);
        y += el.h + 16;
      },
      activate: (s) => stacks.get(s.who).push(y),
      deactivate: (s) => closeAct(s.who, y),
      frame: (s) => {
        open.push({ text: s.text, label: s.label, y, depth: open.length, parts: new Set(), dividers: [], guards: [] });
        y += 34;
      },
      split: (s) => {
        const f = open.at(-1);
        f.dividers.push(y - 8 - f.y);
        f.guards.push(s.label);
        y += 30;
      },
      end: () => {
        const f = open.pop();
        out.frames.push({ ...f, h: y - f.y });
        y += 16;
      },
    };
    for (const s of m.steps) step[s.t](s);
    while (open.length) step.end();
    for (const [id, st] of stacks) while (st.length) out.acts.get(id).push([st.pop(), y]);
    return { ...out, height: y + 30 };
  }

  function messageEl(s, y, H, cx) {
    const self = s.from === s.to, y2 = self ? y + SELF_DROP : y;
    const el = { type: 'arrow', from: 'p:' + s.from, to: 'p:' + s.to, fromAt: [0.5, round4(y / H)], toAt: [0.5, round4(y2 / H)], msg: s.msg, route: 'straight' };
    if (s.head) el.headEnd = s.head;
    if (s.label) el.label = s.label;
    if (self) el.points = [[cx.get(s.from) + SELF_LOOP, y], [cx.get(s.from) + SELF_LOOP, y2]];
    return el;
  }

  function frameEl(f, cx) {
    const xs = f.parts.size ? [...f.parts].map((p) => cx.get(p)) : [...cx.values()], inset = f.depth * 10;
    const x0 = Math.min(...xs) - 90 + inset, x1 = Math.max(...xs) + 90 - inset;
    const el = { type: 'frame', x: x0, y: f.y, w: x1 - x0, h: f.h, text: f.text };
    if (f.label) el.label = f.label;
    return f.dividers.length ? { ...el, dividers: f.dividers.slice(0, MAX_ITEMS), guards: f.guards.slice(0, MAX_ITEMS) } : el;
  }

  function buildSeq(m) {
    const cx = seqColumns(m), w = seqWalk(m, cx), H = w.height, items = [];
    for (const p of m.parts) {
      const head = p.kind === 'actor' ? ACTOR_HEAD : OBJ_HEAD;
      const el = { type: 'lifeline', x: cx.get(p.id) - LIFE_W / 2, y: 0, w: LIFE_W, h: H, text: p.text, kind: p.kind };
      const acts = w.acts.get(p.id).map(([a, b]) => [a - head, b - head]).sort((a, b) => a[0] - b[0]).slice(0, MAX_ITEMS);
      items.push({ key: 'p:' + p.id, el: acts.length ? { ...el, activations: acts } : el });
    }
    if (cx.size) w.frames.forEach((f, i) => items.push({ key: 'f:' + i, back: true, el: frameEl(f, cx) }));
    w.notes.forEach((el, i) => items.push({ key: 'note:' + i, el }));
    w.msgs.forEach(({ s, y }, i) => items.push({ key: 'm:' + i, el: messageEl(s, y, H, cx) }));
    return items;
  }

  const recordWidth = (title, rows) => Math.max(REC_W, Math.ceil(textSize(title, 9).w + 40), ...rows.map((r) => Math.ceil(textSize(r.text, 7.5).w + 70)));

  function buildRecords(recs, rels, dir) {
    const nodes = recs.map((r) => ({ id: r.key, w: r.el.w, h: recordHeight(r.el) }));
    const { pos, routes } = layeredRoutes(nodes, rels.map((r) => (r.up ? [r.to, r.from] : [r.from, r.to])), dir);
    const items = recs.map((r) => ({ key: r.key, el: { ...r.el, ...pos[r.key] } }));
    const routed = (r, i) => (routes.has(i) && r.up ? flipped(routes.get(i)) : routes.get(i));
    return [...items, ...rels.map((r, i) => ({ key: 'r:' + i, el: withRoute(edgeEl(r.from, r.to, r), routed(r, i)) }))];
  }

  function buildEr(m) {
    const recs = m.ents.map((e) => ({ key: 'e:' + e.id, el: { type: 'record', x: 0, y: 0, w: recordWidth(e.title, e.rows), title: e.title, sections: [e.rows] } }));
    return buildRecords(recs, m.rels.map((r) => ({ ...r, from: 'e:' + r.from, to: 'e:' + r.to })), 'LR');
  }

  function buildClass(m) {
    const recs = m.classes.map((c) => {
      const sections = c.methods.length ? [c.attrs, c.methods] : c.attrs.length ? [c.attrs] : [];
      const el = { type: 'record', x: 0, y: 0, w: recordWidth(c.title, [...c.attrs, ...c.methods]), title: c.title, sections };
      return { key: 'c:' + c.id, el: c.stereotype ? { ...el, stereotype: c.stereotype } : el };
    });
    return buildRecords(recs, m.rels.map((r) => ({ ...r, from: 'c:' + r.from, to: 'c:' + r.to })), 'TB');
  }

  function itemBox(el) {
    if (el.type !== 'arrow') return { x: el.x, y: el.y, w: el.w, h: el.type === 'record' ? recordHeight(el) : el.h };
    const p = Array.isArray(el.points) ? el.points : [];
    if (!p.length) return null;
    const xs = p.map((q) => q[0]), ys = p.map((q) => q[1]);
    return { x: Math.min(...xs), y: Math.min(...ys), w: Math.max(...xs) - Math.min(...xs), h: Math.max(...ys) - Math.min(...ys) };
  }

  function bounds(items) {
    const bs = items.map((i) => itemBox(i.el)).filter(Boolean);
    if (!bs.length) return { x: 0, y: 0, w: 0, h: 0 };
    const x = Math.min(...bs.map((b) => b.x)), y = Math.min(...bs.map((b) => b.y));
    return { x, y, w: Math.max(...bs.map((b) => b.x + b.w)) - x, h: Math.max(...bs.map((b) => b.y + b.h)) - y };
  }

  function shiftItems(items, dx, dy) {
    return items.map((i) => {
      const el = { ...i.el };
      if (Number.isFinite(el.x)) el.x = Math.round(el.x + dx);
      if (Number.isFinite(el.y)) el.y = Math.round(el.y + dy);
      if (el.type === 'arrow' && Array.isArray(el.points)) el.points = el.points.map(([x, y]) => [Math.round(x + dx), Math.round(y + dy)]);
      return { ...i, el };
    });
  }

  function build(m) {
    const items = { flowchart: buildFlow, sequence: buildSeq, er: buildEr, class: buildClass }[m.type](m), b = bounds(items);
    return { items: shiftItems(items, -b.x, -b.y), skipped: m.skipped };
  }

  const NOT_NODES = new Set(['arrow', 'line', 'stroke']), BLOCKS = new Set(['container', 'frame', 'lanes']);
  const within = (a, b) => a.x >= b.x && a.y >= b.y && a.x + a.w <= b.x + b.w && a.y + a.h <= b.y + b.h;
  const treeKind = (el) => el.type === 'shape' && (String(el.kind).startsWith('mind.') || el.kind === 'org.card');
  const isEl = (els, id) => Object.hasOwn(els, id) && els[id] !== null && typeof els[id] === 'object';

  function arrangeLifelines(els, ids, boxOf) {
    const lifes = ids.filter((id) => els[id].type === 'lifeline').map((id) => ({ id, b: boxOf(id) })).filter((l) => l.b).sort((a, b) => a.b.x - b.b.x);
    const step = Math.max(160, ...lifes.map((l) => l.b.w + 60)), out = Object.create(null), dx = new Map();
    lifes.forEach((l, i) => {
      const d = lifes[0].b.x + i * step - l.b.x;
      if (!d) return;
      dx.set(l.id, d);
      out[l.id] = { x: (Number.isFinite(els[l.id].x) ? els[l.id].x : 0) + d };
    });
    for (const [id, el] of Object.entries(els)) {
      if (el?.type !== 'arrow' || el.from !== el.to || !dx.has(el.from) || !Array.isArray(el.points)) continue;
      out[id] = { points: el.points.map((p) => (Array.isArray(p) ? [p[0] + dx.get(el.from), p[1]] : p)) };
    }
    return out;
  }

  function treeRoot(nodes, edges) {
    if (nodes.length < 2 || !nodes.every((n) => treeKind(n.el))) return null;
    const indeg = new Map(nodes.map((n) => [n.id, 0]));
    for (const [, b] of edges) indeg.set(b, indeg.get(b) + 1);
    const roots = nodes.filter((n) => !indeg.get(n.id));
    if (roots.length !== 1 || [...indeg.values()].some((d) => d > 1) || edges.length !== nodes.length - 1) return null;
    return roots[0];
  }

  function positionsFor(nodes, els, dir, lift) {
    const inSet = new Map(nodes.map((n) => [n.id, n]));
    const links = Object.entries(els).filter(([, e]) => e?.type === 'arrow').map(([id, e]) => ({ id, e, a: lift(e.from), b: lift(e.to) }))
      .filter((l) => inSet.has(l.a) && inSet.has(l.b) && l.a !== l.b);
    const direct = (l) => l.a === l.e.from && l.b === l.e.to;
    const sized = nodes.map((n) => ({ id: n.id, w: n.b.w, h: n.b.h })), root = treeRoot(nodes, links.map((l) => [l.a, l.b]));
    if (root) {
      const treeDir = String(root.el.kind).startsWith('mind.') ? 'LR' : 'TB', ax = treeDir === 'LR' ? 'y' : 'x';
      const sorted = [...links].sort((p, q) => inSet.get(p.b).b[ax] - inSet.get(q.b).b[ax]);
      const pos = tree(sized, sorted.map((l) => [l.a, l.b]), root.id, treeDir);
      const sides = treeDir === 'LR' ? { fromSide: 'right', toSide: 'left', points: [] } : { fromSide: 'bottom', toSide: 'top', points: [] };
      if (Object.keys(pos).length === nodes.length) return { pos, routes: new Map(links.filter(direct).map((l) => [l.id, sides])) };
    }
    const { pos, routes } = layeredRoutes(sized, links.map((l) => [l.a, l.b]), dir);
    return { pos, routes: new Map(links.map((l, i) => [l, routes.get(i)]).filter(([l, r]) => r && direct(l)).map(([l, r]) => [l.id, r])) };
  }

  function owners(els, chosen, boxOf) {
    const blocks = chosen.filter((id) => BLOCKS.has(els[id].type)).map((id) => ({ id, b: boxOf(id) })).filter((k) => k.b)
      .sort((p, q) => q.b.w * q.b.h - p.b.w * p.b.h);
    const owner = new Map();
    for (const [id, el] of Object.entries(els)) {
      if (!el || typeof el !== 'object' || el.locked || el.type === 'arrow') continue;
      const b = boxOf(id), k = b && blocks.find((x) => x.id !== id && within(b, x.b));
      if (k) owner.set(id, k.id);
    }
    return owner;
  }

  function arrowPatch(el, dOf, route) {
    const [df, dt] = [dOf(el.from), dOf(el.to)], same = df && dt && df[0] === dt[0] && df[1] === dt[1];
    const way = Array.isArray(el.points) ? el.points.filter(Array.isArray) : null, end = (k) => (Array.isArray(el[k]) ? el[k] : null);
    let f = {};
    if (route) {
      f = { fromSide: Number.isInteger(el.fromRow) ? null : route.fromSide, toSide: Number.isInteger(el.toRow) ? null : route.toSide, points: route.points.length ? route.points : null };
    } else if ((el.from === el.to || same) && df && way) f = { points: way.map(([x, y]) => [x + df[0], y + df[1]]) };
    else if (df || dt) f = { fromSide: null, toSide: null, points: null };
    for (const [k, d] of [['from', df], ['to', dt]]) if (end(k) && d) f[k] = [end(k)[0] + d[0], end(k)[1] + d[1]];
    return Object.fromEntries(Object.entries(f).filter(([k, v]) => JSON.stringify(v ?? null) !== JSON.stringify(el[k] ?? null)));
  }

  function arrange(els, ids, dir, boxOf) {
    const chosen = [...new Set(ids)].filter((id) => isEl(els, id) && !els[id].locked);
    if (chosen.filter((id) => els[id].type === 'lifeline').length >= 2) return arrangeLifelines(els, chosen, boxOf);
    const owner = owners(els, chosen, boxOf), lift = (id) => (typeof id === 'string' && owner.has(id) ? owner.get(id) : id);
    const nodes = chosen.filter((id) => !NOT_NODES.has(els[id].type) && !owner.has(id)).map((id) => ({ id, el: els[id], b: boxOf(id) })).filter((n) => n.b);
    if (nodes.length < 2) return {};
    const { pos, routes } = positionsFor(nodes, els, dir, lift), out = Object.create(null), delta = new Map();
    const ox = Math.min(...nodes.map((n) => n.b.x)) - Math.min(...nodes.map((n) => pos[n.id].x));
    const oy = Math.min(...nodes.map((n) => n.b.y)) - Math.min(...nodes.map((n) => pos[n.id].y));
    for (const n of nodes) {
      const dx = pos[n.id].x + ox - n.b.x, dy = pos[n.id].y + oy - n.b.y;
      if (dx || dy) delta.set(n.id, [dx, dy]);
    }
    for (const [id, k] of owner) if (delta.has(k)) delta.set(id, delta.get(k));
    for (const [id, [dx, dy]] of delta) out[id] = { x: (Number.isFinite(els[id].x) ? els[id].x : 0) + dx, y: (Number.isFinite(els[id].y) ? els[id].y : 0) + dy };
    const inBlock = (p) => [...delta.keys()].find((id) => BLOCKS.has(els[id].type) && !owner.has(id) && within({ x: p[0], y: p[1], w: 0, h: 0 }, boxOf(id)));
    const dOf = (end) => (typeof end === 'string' ? delta.get(end) : Array.isArray(end) ? delta.get(inBlock(end)) : undefined);
    for (const [id, e] of Object.entries(els)) {
      if (e?.type !== 'arrow' || e.locked) continue;
      const r = routes.get(id), f = arrowPatch(e, dOf, r && { ...r, points: r.points.map(([x, y]) => [x + ox, y + oy]) });
      if (Object.keys(f).length) out[id] = f;
    }
    return out;
  }

  window.__wbMermaid = { detect, parse, build, layered, tree, arrange, recordHeight, bounds, MAX_CHARS, MAX_NODES };

  window.Whiteboard.register((api) => {
    const { h } = api;
    const typing = (t) => Boolean(t?.closest?.('input, textarea, [contenteditable]'));

    function centre() {
      const r = api.root.getBoundingClientRect();
      return api.toBoard(r.left + api.root.clientWidth / 2, r.top + api.root.clientHeight / 2);
    }

    function importText(text) {
      try {
        return importParsed(text);
      } catch (err) {
        if (typeof reportError === 'function') reportError(err);
        api.toast(loc('Không tạo được sơ đồ từ đoạn Mermaid này.'));
        return false;
      }
    }

    function importParsed(text) {
      if (!api.canEdit()) return false;
      const m = parse(text);
      if (m.error) {
        api.toast(m.error);
        return false;
      }
      const { items, skipped } = build(m);
      if (Object.keys(api.elements).length + items.length > MAX_BOARD) {
        api.toast(loc(`Bảng sẽ vượt quá {0} phần tử; hãy dán sơ đồ nhỏ hơn.`, MAX_BOARD));
        return false;
      }
      const sizes = items.map((i) => utf8Bytes(JSON.stringify(i.el)));
      const held = Object.values(api.elements).reduce((n, el) => n + utf8Bytes(JSON.stringify(el)), 0);
      if (sizes.some((n) => n > MAX_RECORD_BYTES) || sizes.reduce((a, b) => a + b, held) > MAX_PAGE_BYTES) {
        api.toast(loc('Sơ đồ quá lớn để lưu trên bảng; hãy dán sơ đồ nhỏ hơn.'));
        return false;
      }
      if (!items.length) {
        api.toast(loc('Không có phần tử nào để tạo từ đoạn Mermaid này.'));
        return false;
      }
      const b = bounds(items), c = centre();
      const placed = shiftItems(items, c.x - b.w / 2, c.y - b.h / 2), ids = new Map(placed.map((i) => [i.key, api.newId()]));
      const ops = placed.map((i) => {
        const el = { ...i.el };
        if (el.type === 'arrow') for (const k of ['from', 'to']) el[k] = ids.get(el[k]);
        return { op: 'set', coll: 'elements', id: ids.get(i.key), data: el };
      });
      const idsOf = (back) => placed.filter((i) => Boolean(i.back) === back).map((i) => ids.get(i.key));
      const before = api.state;
      api.checkpoint?.();
      api.edit([...ops, api.orderOp(idsOf(false), idsOf(true))]);
      api.commit(before, ops);
      api.setTool('select');
      api.select([...ids.values()]);
      api.toast(skipped ? loc(`Đã tạo sơ đồ; bỏ qua {0} dòng Mermaid chưa hỗ trợ.`, skipped) : loc('Đã tạo sơ đồ từ Mermaid.'));
      return true;
    }

    document.addEventListener('paste', (e) => {
      if (!api.canEdit() || api.editing || typing(e.target)) return;
      if ([...(e.clipboardData?.items || [])].some((i) => i.kind === 'file')) return;
      const text = e.clipboardData?.getData?.('text/plain') || '';
      if (!detect(text)) return;
      e.preventDefault();
      importText(text);
    });

    const button = (parent, cls, text, label, fn) => {
      const b = h('button', cls, parent);
      b.type = 'button';
      b.textContent = text;
      b.setAttribute('aria-label', label);
      b.addEventListener('click', () => {
        b.blur();
        fn();
      });
      return b;
    };

    const dlg = h('div', 'wb-ui wb-mm-dialog', api.root);
    dlg.hidden = true;
    dlg.setAttribute('role', 'dialog');
    dlg.setAttribute('aria-label', loc('Hộp dán Mermaid'));
    const top = h('div', 'wb-mm-top', dlg);
    const title = h('div', 'wb-mm-title', top);
    title.textContent = loc('Dán sơ đồ Mermaid');
    const close = () => {
      if (dlg.contains?.(document.activeElement)) api.root.focus();
      dlg.hidden = true;
      api.closeSheet(dlg);
    };
    button(top, 'wb-mm-close', '✕', loc('Đóng hộp Mermaid'), close);
    const ta = h('textarea', 'wb-mm-text', dlg);
    ta.setAttribute('aria-label', loc('Mã Mermaid'));
    ta.placeholder = loc('flowchart TD\n  A[Bắt đầu] --> B{Đúng?}\n  B -->|Có| C[Xong]');
    ta.maxLength = MAX_CHARS;
    ta.spellcheck = false;
    const submit = () => { if (importText(ta.value)) close(); };
    dlg.addEventListener('keydown', (e) => { if (e.key === 'Escape') e.stopPropagation(), close(); });
    ta.addEventListener('keydown', (e) => {
      if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) submit();
    });
    const actions = h('div', 'wb-mm-actions', dlg);
    h('div', 'wb-mm-hint', actions).textContent = 'flowchart, sequenceDiagram, erDiagram, classDiagram';
    button(actions, 'wb-mm-go', loc('Tạo'), loc('Tạo sơ đồ'), submit);
    let aiBusy = false;
    const aiBtn = button(actions, 'wb-mm-go', loc('Vẽ bằng AI'), loc('Vẽ sơ đồ bằng AI từ mô tả'), async () => {
      const B = window.AIBridge;
      if (!B?.on) {
        api.toast(B?.NO_KEY || loc('Bạn chưa thêm khoá AI. Vào Cài đặt › Trợ lý AI để thêm khoá của bạn.'));
        return;
      }
      const prompt = ta.value.trim();
      if (!prompt) {
        api.toast(loc('Hãy mô tả sơ đồ bạn muốn vẽ.'));
        return;
      }
      if (aiBusy) return;
      aiBusy = aiBtn.disabled = true;
      aiBtn.textContent = loc('Đang vẽ…');
      try {
        const text = await B.ask('board', prompt);
        if (!detect(text)) api.toast(loc('AI không trả về sơ đồ Mermaid hợp lệ, hãy mô tả lại rõ hơn.'));
        else if (importText(text)) close();
      } catch (err) {
        api.toast(String(err?.message || err));
      } finally {
        aiBusy = aiBtn.disabled = false;
        aiBtn.textContent = loc('Vẽ bằng AI');
      }
    });

    const menu = h('div', 'wb-ui wb-mm-arrange', api.root);
    menu.hidden = true;
    menu.setAttribute('role', 'group');
    menu.setAttribute('aria-label', loc('Hướng sắp xếp'));
    const runArrange = (dir) => {
      menu.hidden = true;
      api.closeSheet(menu);
      if (!api.canEdit()) return;
      const sel = api.selection, ids = sel.length >= 2 ? sel : Object.keys(api.elements);
      let ops;
      try {
        ops = Object.entries(arrange(api.elements, ids, dir, api.box)).map(([id, f]) => api.patchOp(id, f));
      } catch (err) {
        if (typeof reportError === 'function') reportError(err);
        api.toast(loc('Không sắp xếp được các phần tử này.'));
        return;
      }
      if (!ops.length) {
        api.toast(loc('Không có gì để sắp xếp.'));
        return;
      }
      const before = api.state;
      api.edit(ops);
      api.commit(before, ops);
    };
    button(menu, 'wb-mm-dir', loc('↓ Từ trên xuống'), loc('Sắp xếp từ trên xuống'), () => runArrange('TB'));
    button(menu, 'wb-mm-dir', loc('→ Từ trái sang'), loc('Sắp xếp từ trái sang'), () => runArrange('LR'));

    api.addTool({ id: 'mermaid', label: loc('Dán Mermaid'), glyph: '⟨/⟩', mobile: 'more', gesture: () => ({}) });
    api.addTool({ id: 'arrange', label: loc('Sắp xếp'), glyph: '⊞', mobile: 'more', gesture: () => ({}) });
    api.addTool({ id: 'ai-draw', label: loc('Vẽ bằng AI'), glyph: '✦', mobile: 'more', gesture: () => ({}) });
    api.on('tool', (t) => {
      if (t !== 'mermaid' && t !== 'arrange' && t !== 'ai-draw') return;
      if (api.canEdit() && (t === 'mermaid' || t === 'ai-draw')) {
        const ai = t === 'ai-draw';
        title.textContent = ai ? loc('Vẽ sơ đồ bằng AI') : loc('Dán sơ đồ Mermaid');
        ta.placeholder = ai ? loc('Mô tả sơ đồ, ví dụ: quy trình duyệt đơn nghỉ phép có 3 cấp') : loc('flowchart TD\n  A[Bắt đầu] --> B{Đúng?}\n  B -->|Có| C[Xong]');
        menu.hidden = true;
        dlg.hidden = false;
        api.openSheet(dlg, close);
        ta.focus();
      }
      if (api.canEdit() && t === 'arrange') {
        dlg.hidden = true;
        menu.hidden = !menu.hidden;
        if (menu.hidden) api.closeSheet(menu);
        else api.openSheet(menu, () => { menu.hidden = true; });
      }
      api.setTool('select');
    });
    api.on('hello', ({ final }) => {
      if (!final && api.canEdit()) return;
      dlg.hidden = true;
      menu.hidden = true;
    });
  });
})();
