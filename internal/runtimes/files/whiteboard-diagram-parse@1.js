(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const MAX_CHARS = 50000, MAX_NODES = 500, MAX_LINKS = 1500, MAX_TEXT = 2000, MAX_ROWS = 200, MAX_DEPTH = 50;
  const NODE_GAP = 50, RANK_GAP = 80, TREE_GAP = 30, DUMMY = 16, MAX_DUMMIES = 20000, MAX_WAY = 50;
  const maxOf = (list) => list.reduce((m, v) => (v > m ? v : m), -Infinity);
  const NAME = /^[\p{L}\p{N}_]+/u, ER_NAME = /^[\p{L}\p{N}_-]+/u;

  const ENTITY = { quot: '"', amp: '&', lt: '<', gt: '>', apos: "'", nbsp: '\u00a0' };
  const decode = (s) => s.replace(/#(\d{1,7}|[a-z]+);/g, (m, c) => {
    if (/^\d/.test(c)) return +c <= 0x10ffff ? String.fromCodePoint(+c) : m;
    return ENTITY[c] ?? m;
  });

  const clean = (t) => {
    let s = String(t ?? '').trim();
    if (s.length > 1 && s.startsWith('"') && s.endsWith('"')) s = s.slice(1, -1);
    if (s.length > 1 && s.startsWith('`') && s.endsWith('`')) s = s.slice(1, -1);
    return decode(s.replace(/<br\s?\/?>/gi, '\n')).trim().slice(0, MAX_TEXT);
  };

  function lines(text) {
    const out = [];
    let front = false;
    for (const [i, raw] of String(text).split(/\r?\n/).entries()) {
      const l = raw.trim();
      if (i === 0 && l === '---') front = true;
      else if (front) front = l !== '---';
      else if (l && !l.startsWith('%%') && !l.startsWith('```')) out.push(l);
    }
    return out;
  }

  function detect(text) {
    const first = lines(String(text ?? '').slice(0, MAX_CHARS + 1000))[0] || '';
    if (/^(flowchart|graph)(\s|;|$)/.test(first)) return 'flowchart';
    if (/^sequenceDiagram(\s|$)/.test(first)) return 'sequence';
    if (/^erDiagram(\s|$)/.test(first)) return 'er';
    if (/^classDiagram(-v2)?(\s|$)/.test(first)) return 'class';
    return null;
  }

  function parse(text) {
    const src = String(text ?? '');
    if (src.length > MAX_CHARS) return { error: loc('Đoạn Mermaid dài quá 50.000 ký tự.') };
    const kind = detect(src);
    if (!kind) return { error: loc('Không nhận ra sơ đồ Mermaid (cần flowchart, sequenceDiagram, erDiagram hoặc classDiagram).') };
    const m = { flowchart: parseFlow, sequence: parseSeq, er: parseEr, class: parseClass }[kind](lines(src));
    if (m.deep) return { error: loc(`Sơ đồ lồng nhóm quá {0} tầng.`, MAX_DEPTH) };
    if (m.count > MAX_NODES) return { error: loc(`Sơ đồ có hơn {0} nút, quá lớn để tạo.`, MAX_NODES) };
    if (m.over || m.links > MAX_LINKS) return { error: loc(`Sơ đồ có hơn {0} liên kết, quá lớn để tạo.`, MAX_LINKS) };
    return m;
  }

  function splitStatements(line) {
    const out = [];
    let depth = 0, quote = false, from = 0;
    for (let i = 0; i < line.length; i++) {
      const c = line[i];
      if (c === '"') quote = !quote;
      else if (quote) continue;
      else if ('[({'.includes(c)) depth++;
      else if (')]}'.includes(c)) depth = Math.max(0, depth - 1);
      else if (c === ';' && !depth) {
        out.push(line.slice(from, i).trim());
        from = i + 1;
      }
    }
    out.push(line.slice(from).trim());
    return out.filter(Boolean);
  }

  const SHAPES = [
    ['(((', ')))', 'flow.connector'], ['([', '])', 'flow.terminator'], ['[[', ']]', 'flow.predefined'], ['[(', ')]', 'flow.database'],
    ['((', '))', 'flow.connector'], ['{{', '}}', 'flow.preparation'], ['[/', '/]', 'flow.data'], ['[/', '\\]', 'flow.manual-input'],
    ['[\\', '\\]', 'flow.data'], ['[\\', '/]', 'flow.manual-input'], ['>', ']', 'flow.offpage'], ['[', ']', 'flow.process'],
    ['(', ')', 'rounded'], ['{', '}', 'flow.decision'],
  ];

  function closeAt(s, start, close) {
    let i = start;
    while (s[i] === ' ') i++;
    if (s[i] === '"') {
      const q = s.indexOf('"', i + 1);
      if (q < 0) return -1;
      let j = q + 1;
      while (s[j] === ' ') j++;
      return s.startsWith(close, j) ? j : -1;
    }
    return s.indexOf(close, start);
  }

  function readShape(s, i) {
    let best = null;
    for (const [open, close, kind] of SHAPES) {
      if (best && open.length < best.open.length) break;
      if (!s.startsWith(open, i)) continue;
      const at = closeAt(s, i + open.length, close);
      if (at >= 0 && (!best || at < best.at)) best = { open, close, kind, at };
    }
    if (!best) return null;
    return { kind: best.kind, text: clean(s.slice(i + best.open.length, best.at)), end: best.at + best.close.length };
  }

  const skipWs = (s, i) => {
    while (s[i] === ' ' || s[i] === '\t') i++;
    return i;
  };

  function readNode(s, i) {
    i = skipWs(s, i);
    const m = NAME.exec(s.slice(i, i + 200));
    if (!m) return null;
    let end = i + m[0].length;
    if (s.startsWith(':::', end)) end += 3 + (NAME.exec(s.slice(end + 3, end + 203))?.[0].length || 0);
    if (s.startsWith('@{', end)) return null;
    const shape = readShape(s, end);
    return shape ? { id: m[0], kind: shape.kind, text: shape.text, end: shape.end } : { id: m[0], end };
  }

  function readNodeList(s, i) {
    const byId = new Map();
    for (;;) {
      const n = readNode(s, i);
      if (!n) return null;
      if (!byId.has(n.id) || n.kind) byId.set(n.id, n);
      i = skipWs(s, n.end);
      if (s[i] !== '&') return { nodes: [...byId.values()], end: i };
      i++;
    }
  }

  const HEAD_OF = { '<': 'arrow', '>': 'arrow', o: 'circle', x: 'bar', '': 'none' };
  const PLAIN_LINK = /^([<ox]?)(-{2,}|={2,}|-\.+-)([>ox]?)/;

  function linkOf(start, body, end, label) {
    const style = body.includes('=') ? 'thick' : body.includes('.') ? 'dashed' : 'solid';
    return { start: HEAD_OF[start], end: HEAD_OF[end], style, label };
  }

  function readTextLink(s, i) {
    const m = /^([<ox]?)(--|==|-\.)\s/.exec(s.slice(i, i + 4));
    if (!m) return null;
    const closer = m[2] === '-.' ? '.-' : m[2], from = i + m[0].length, at = s.indexOf(closer, from);
    if (at < 0) return null;
    let j = at + closer.length;
    while (s[j] === closer.at(-1)) j++;
    const end = s[j] && 'ox>'.includes(s[j]) ? s[j] : '';
    if (!end && j - at < 3) return null;
    return { ...linkOf(m[1], m[2], end, clean(s.slice(from, at))), stop: j + end.length };
  }

  function readLink(s, i) {
    i = skipWs(s, i);
    const m = PLAIN_LINK.exec(s.slice(i, i + 4000));
    const link = m && (m[3] || m[2].length >= 3) ? { ...linkOf(m[1], m[2], m[3], ''), stop: i + m[0].length } : readTextLink(s, i);
    if (!link) return null;
    const j = skipWs(s, link.stop);
    if (s[j] !== '|') return link;
    const k = s.indexOf('|', j + 1);
    return k < 0 ? null : { ...link, label: clean(s.slice(j + 1, k)), stop: k + 1 };
  }

  function readChain(s, budget) {
    let left = readNodeList(s, 0);
    if (!left) return null;
    const nodes = [...left.nodes], edges = [];
    let i = left.end;
    while (skipWs(s, i) < s.length) {
      const link = readLink(s, i);
      const right = link && readNodeList(s, link.stop);
      if (!right) return null;
      nodes.push(...right.nodes);
      if (edges.length + left.nodes.length * right.nodes.length > budget) return { over: true };
      for (const a of left.nodes) for (const b of right.nodes) edges.push({ from: a.id, to: b.id, label: link.label, start: link.start, end: link.end, style: link.style });
      left = right;
      i = right.end;
    }
    return { nodes, edges };
  }

  function subgraphOf(rest, n) {
    const open = rest.indexOf('[');
    if (open > 0 && rest.endsWith(']')) return { id: rest.slice(0, open).trim(), title: clean(rest.slice(open + 1, -1)) };
    return { id: rest.startsWith('"') || !rest ? `#${n}` : rest, title: clean(rest) };
  }

  const FLOW_SKIP = /^(classDef|class|style|linkStyle|click|accTitle|accDescr)(\s|:|$)/;

  function parseFlow(ls) {
    const head = /^(flowchart|graph)\s?(TD|TB|LR|RL|BT)?\s?;?/.exec(ls[0]);
    const dir = { TD: 'TB', TB: 'TB', LR: 'LR', RL: 'RL', BT: 'BT' }[head[2]] || 'TB';
    const nodes = new Map(), edges = [], groups = [], stack = [];
    let skipped = 0;
    const touch = (n) => {
      if (!nodes.has(n.id)) nodes.set(n.id, { id: n.id, kind: 'flow.process', text: n.id, shaped: false, group: stack.at(-1)?.id });
      if (n.kind) Object.assign(nodes.get(n.id), { kind: n.kind, text: n.text, shaped: true });
    };
    for (const st of [ls[0].slice(head[0].length), ...ls.slice(1)].flatMap(splitStatements)) {
      if (st === 'end') {
        if (stack.length) stack.pop();
        else skipped++;
      } else if (/^subgraph(\s|$)/.test(st)) {
        if (stack.length >= MAX_DEPTH) return { deep: true };
        const g = { ...subgraphOf(st.slice(8).trim(), groups.length), parent: stack.at(-1)?.id, members: [] };
        groups.push(g);
        stack.push(g);
      } else if (/^direction\s/.test(st)) continue;
      else if (FLOW_SKIP.test(st)) skipped++;
      else {
        const chain = readChain(st, MAX_LINKS - edges.length);
        if (chain?.over) return { over: true };
        if (!chain) skipped++;
        else {
          chain.nodes.forEach(touch);
          edges.push(...chain.edges);
        }
      }
    }
    for (const n of nodes.values()) groups.find((g) => g.id === n.group)?.members.push(n.id);
    return { type: 'flowchart', dir, nodes: [...nodes.values()], edges, groups, skipped, count: nodes.size + groups.length, links: edges.length };
  }

  const SEQ_ARROWS = [['-->>', 'return', ''], ['->>', 'sync', ''], ['--x', 'return', 'bar'], ['-x', 'sync', 'bar'], ['--)', 'async', ''], ['-)', 'async', ''],
    ['-->', 'return', 'none'], ['->', 'sync', 'none']];
  const FRAME_OPEN = /^(alt|opt|loop|par|critical|break)(\s|$)/, FRAME_SPLIT = /^(else|and|option)(\s|$)/;

  function readMessage(line) {
    const colon = line.indexOf(':'), headPart = colon >= 0 ? line.slice(0, colon) : line, dash = headPart.indexOf('-');
    if (dash <= 0) return null;
    const tok = SEQ_ARROWS.find(([t]) => headPart.startsWith(t, dash));
    if (!tok) return null;
    let to = headPart.slice(dash + tok[0].length).trim(), act = '';
    if (to[0] === '+' || to[0] === '-') {
      act = to[0];
      to = to.slice(1).trim();
    }
    const from = headPart.slice(0, dash).trim();
    if (!/^\S+$/.test(from) || !/^\S+$/.test(to)) return null;
    return { t: 'msg', from, to, msg: tok[1], head: tok[2], act, label: colon >= 0 ? clean(line.slice(colon + 1)) : '' };
  }

  function readNote(line) {
    const colon = line.indexOf(':'), m = /^note\s+(left of|right of|over)\s/i.exec(line);
    if (!m || colon < 0) return null;
    const who = line.slice(m[0].length, colon).split(',').map((p) => p.trim()).filter(Boolean);
    return who.length ? { t: 'note', pos: m[1].toLowerCase(), who, text: clean(line.slice(colon + 1)) } : null;
  }

  function parseSeq(ls) {
    const parts = new Map(), steps = [], open = [];
    let skipped = 0;
    const part = (id, text, kind) => {
      if (!parts.has(id)) parts.set(id, { id, text: id.slice(0, MAX_TEXT), kind: 'object' });
      if (text !== undefined) Object.assign(parts.get(id), { text, kind });
    };
    for (const line of ls.slice(1)) {
      const decl = /^(participant|actor)\s+(\S+)(\s+as\s)?/.exec(line);
      const msg = !decl && readMessage(line), note = !decl && !msg && readNote(line);
      const words = line.split(/\s+/), word = words[0];
      if (decl) part(decl[2], clean(decl[3] ? line.slice(decl[0].length) : decl[2]), decl[1] === 'actor' ? 'actor' : 'object');
      else if (msg) {
        part(msg.from);
        part(msg.to);
        steps.push(msg);
      } else if (note) {
        note.who.forEach((w) => part(w));
        steps.push(note);
      } else if ((word === 'activate' || word === 'deactivate') && words.length === 2) {
        part(words[1]);
        steps.push({ t: word, who: words[1] });
      } else if (FRAME_OPEN.test(line)) {
        open.push('frame');
        steps.push({ t: 'frame', text: word, label: clean(line.slice(word.length)) });
      } else if (FRAME_SPLIT.test(line) && open.at(-1) === 'frame') steps.push({ t: 'split', label: clean(line.slice(word.length)) });
      else if (line === 'end' && open.length) {
        if (open.pop() === 'frame') steps.push({ t: 'end' });
      } else {
        if (/^(rect|box)(\s|$)/.test(line)) open.push('skip');
        skipped++;
      }
    }
    return { type: 'sequence', parts: [...parts.values()], steps, skipped, count: parts.size, links: steps.filter((x) => x.t === 'msg').length };
  }

  const ER_LEFT = { '|o': 'crow-zero-one', '||': 'crow-one', '}o': 'crow-zero-many', '}|': 'crow-one-many' };
  const ER_RIGHT = { 'o|': 'crow-zero-one', '||': 'crow-one', 'o{': 'crow-zero-many', '|{': 'crow-one-many' };
  const ER_REL = /^([\p{L}\p{N}_-]+)\s*(\|o|\|\||\}o|\}\|)(--|\.\.)(o\||\|\||o\{|\|\{)\s*([\p{L}\p{N}_-]+)\s*:(.*)$/u;

  function erRow(line) {
    const quote = line.indexOf('"'), t = (quote >= 0 ? line.slice(0, quote) : line).trim().split(/\s+/);
    if (t.length < 2) return null;
    const keys = new Set(t.slice(2).join(' ').toUpperCase().split(/[\s,]+/));
    const key = keys.has('PK') && keys.has('FK') ? 'pkfk' : keys.has('PK') ? 'pk' : keys.has('FK') ? 'fk' : '';
    const row = { text: clean(`${t[1]}: ${t[0]}`) };
    return key ? { ...row, key } : row;
  }

  function erHead(line) {
    const m = ER_NAME.exec(line);
    if (!m) return null;
    const rest = line.slice(m[0].length).trim();
    if (!rest) return { id: m[0] };
    if (rest.startsWith('[') && rest.endsWith(']')) return { id: m[0], title: clean(rest.slice(1, -1)) };
    return null;
  }

  function parseEr(ls) {
    const ents = new Map(), rels = [];
    let skipped = 0, cur = null;
    const ent = (id) => {
      if (!ents.has(id)) ents.set(id, { id, title: id.slice(0, MAX_TEXT), rows: [] });
      return ents.get(id);
    };
    for (const line of ls.slice(1)) {
      if (cur) {
        const row = line === '}' ? null : erRow(line);
        if (line === '}') cur = null;
        else if (row && cur.rows.length < MAX_ROWS) cur.rows.push(row);
        else skipped++;
        continue;
      }
      const rel = ER_REL.exec(line);
      const head = !rel && erHead(line.endsWith('{') ? line.slice(0, -1).trim() : line);
      if (rel) {
        ent(rel[1]);
        ent(rel[5]);
        rels.push({ from: rel[1], to: rel[5], start: ER_LEFT[rel[2]], end: ER_RIGHT[rel[4]], dashed: rel[3] === '..', label: clean(rel[6]) });
      } else if (head) {
        const e = ent(head.id);
        if (head.title) e.title = head.title;
        if (line.endsWith('{')) cur = e;
      } else skipped++;
    }
    return { type: 'er', ents: [...ents.values()], rels, skipped, count: ents.size, links: rels.length };
  }

  const CLASS_REL = /^([\p{L}\p{N}_~]+)\s*(?:"([^"]*)"\s*)?(<\||\*|o|<)?(--|\.\.)(\|>|\*|o|>)?\s*(?:"([^"]*)"\s*)?([\p{L}\p{N}_~]+)\s*(?::(.*))?$/u;
  const UML_LEFT = { '<|': 'triangle', '*': 'diamond', o: 'diamond-open', '<': 'open' };
  const UML_RIGHT = { '|>': 'triangle', '*': 'diamond', o: 'diamond-open', '>': 'open' };
  const PARENT_HEADS = new Set(['triangle', 'diamond', 'diamond-open']);
  const baseName = (n) => n.split('~')[0];

  function parseClass(ls) {
    const classes = new Map(), rels = [];
    let skipped = 0, cur = null;
    const cls = (raw) => {
      const id = baseName(raw);
      if (!classes.has(id)) classes.set(id, { id, title: id.slice(0, MAX_TEXT), stereotype: '', attrs: [], methods: [] });
      const c = classes.get(id), gen = raw.split('~')[1];
      if (gen) c.title = `${id}<${gen}>`.slice(0, MAX_TEXT);
      return c;
    };
    const member = (c, text) => {
      const t = clean(text);
      if (/^<<.+>>$/.test(t)) c.stereotype = `«${t.slice(2, -2).trim()}»`;
      else if (t && c.attrs.length + c.methods.length < MAX_ROWS) (t.includes('(') ? c.methods : c.attrs).push({ text: t });
    };
    for (const line of ls.slice(1)) {
      if (cur) {
        if (line === '}') cur = null;
        else member(cur, line);
        continue;
      }
      const rel = CLASS_REL.exec(line);
      const decl = /^class\s+([\p{L}\p{N}_~]+)/u.exec(line), stereo = /^<<([^>]+)>>\s*([\p{L}\p{N}_~]+)$/u.exec(line);
      const colon = !rel && /^([\p{L}\p{N}_~]+)\s?:(.*)$/u.exec(line);
      if (rel) {
        cls(rel[1]);
        cls(rel[7]);
        const start = UML_LEFT[rel[3]] || 'none', end = UML_RIGHT[rel[5]] || 'none';
        const label = [rel[2], clean(rel[8]), rel[6]].filter(Boolean).join(' ');
        rels.push({ from: baseName(rel[1]), to: baseName(rel[7]), start, end, dashed: rel[4] === '..', label, up: start === 'none' && PARENT_HEADS.has(end) });
      } else if (decl) {
        const c = cls(decl[1]);
        if (line.endsWith('{')) cur = c;
      } else if (stereo) member(cls(stereo[2]), `<<${stereo[1]}>>`);
      else if (colon) member(cls(colon[1]), colon[2]);
      else skipped++;
    }
    return { type: 'class', classes: [...classes.values()], rels, skipped, count: classes.size, links: rels.length };
  }

  function breakCycles(ids, edges) {
    const out = new Map(ids.map((i) => [i, []])), state = new Map(), dag = [];
    for (const [a, b, e] of edges) out.get(a).push([b, e]);
    for (const root of ids) {
      if (state.has(root)) continue;
      state.set(root, 1);
      const stack = [[root, 0]];
      while (stack.length) {
        const top = stack.at(-1), [v, i] = top, succ = out.get(v);
        if (i >= succ.length) {
          state.set(v, 2);
          stack.pop();
          continue;
        }
        top[1]++;
        const [w, e] = succ[i];
        dag.push(state.get(w) === 1 ? [w, v, e, true] : [v, w, e, false]);
        if (!state.has(w)) {
          state.set(w, 1);
          stack.push([w, 0]);
        }
      }
    }
    return dag;
  }

  function ranks(ids, dag) {
    const indeg = new Map(ids.map((i) => [i, 0])), succ = new Map(ids.map((i) => [i, []])), rank = new Map(ids.map((i) => [i, 0]));
    for (const [a, b] of dag) {
      indeg.set(b, indeg.get(b) + 1);
      succ.get(a).push(b);
    }
    const queue = ids.filter((i) => !indeg.get(i));
    for (let q = 0; q < queue.length; q++) {
      const v = queue[q];
      for (const w of succ.get(v)) {
        rank.set(w, Math.max(rank.get(w), rank.get(v) + 1));
        indeg.set(w, indeg.get(w) - 1);
        if (!indeg.get(w)) queue.push(w);
      }
    }
    return rank;
  }

  function orderLayers(ids, dag, rank) {
    const layers = [], preds = new Map(ids.map((i) => [i, []])), succs = new Map(ids.map((i) => [i, []])), pos = new Map();
    for (const id of ids) (layers[rank.get(id)] ||= []).push(id);
    for (const [a, b] of dag) {
      preds.get(b).push(a);
      succs.get(a).push(b);
    }
    layers.forEach((l) => l.forEach((id, i) => pos.set(id, i)));
    const sweep = (layer, near) => {
      const key = new Map(layer.map((id) => {
        const ns = near.get(id);
        return [id, ns.length ? ns.reduce((s, n) => s + pos.get(n), 0) / ns.length : pos.get(id)];
      }));
      layer.sort((a, b) => key.get(a) - key.get(b));
      layer.forEach((id, i) => pos.set(id, i));
    };
    for (let round = 0; round < 4; round++) {
      for (let r = 1; r < layers.length; r++) sweep(layers[r], preds);
      for (let r = layers.length - 2; r >= 0; r--) sweep(layers[r], succs);
    }
    return layers;
  }

  function place(layers, size, across) {
    const along = (id) => (across ? size.get(id).w : size.get(id).h), side = (id) => (across ? size.get(id).h : size.get(id).w);
    const spans = layers.map((l) => l.reduce((s, id) => s + side(id), 0) + NODE_GAP * (l.length - 1));
    const widest = maxOf(spans), pos = Object.create(null), bands = [];
    let depth = 0;
    for (const [r, layer] of layers.entries()) {
      const thick = maxOf(layer.map(along));
      let at = (widest - spans[r]) / 2;
      for (const id of layer) {
        const d = depth + (thick - along(id)) / 2;
        pos[id] = across ? { x: Math.round(d), y: Math.round(at) } : { x: Math.round(at), y: Math.round(d) };
        at += side(id) + NODE_GAP;
      }
      bands.push([depth, depth + thick]);
      depth += thick + RANK_GAP;
    }
    return { pos, bands };
  }

  function withDummies(dag, rank, size) {
    const links = [], chains = [];
    let budget = MAX_DUMMIES;
    for (const [a, b, e, rev] of dag) {
      const path = [a], span = rank.get(b) - rank.get(a) - 1, dummied = span <= budget;
      if (dummied) budget -= span;
      for (let r = rank.get(a) + 1; dummied && r < rank.get(b); r++) {
        const d = `\u0000${e}:${r}`;
        size.set(d, { w: DUMMY, h: DUMMY });
        rank.set(d, r);
        path.push(d);
      }
      path.push(b);
      for (let k = 1; k < path.length; k++) links.push([path[k - 1], path[k]]);
      chains.push({ e, rev, path });
    }
    return { links, chains };
  }

  function bendsOf(path, pos, size, rank, bands, across) {
    const u = (id) => (across ? pos[id].x : pos[id].y), len = (id) => (across ? size.get(id).w : size.get(id).h);
    const v = (id) => (across ? pos[id].y + size.get(id).h / 2 : pos[id].x + size.get(id).w / 2);
    const pt = (uu, vv) => (across ? [Math.round(uu), Math.round(vv)] : [Math.round(vv), Math.round(uu)]);
    if (path.length === 2 && rank.get(path[1]) - rank.get(path[0]) > 1) return [];
    if (path.length > 2) return path.slice(1, -1).flatMap((d) => [pt(bands[rank.get(d)][0] - RANK_GAP / 2, v(d)), pt(bands[rank.get(d)][1] + RANK_GAP / 2, v(d))]);
    const [a, b] = path, lo = bands[rank.get(a)][1], hi = bands[rank.get(b)][0], mid = (u(a) + len(a) + u(b)) / 2;
    if (Math.abs(v(a) - v(b)) < 0.5 || (mid >= lo && mid <= hi)) return [];
    return [pt((lo + hi) / 2, v(a)), pt((lo + hi) / 2, v(b))];
  }

  function simplify(points) {
    const out = [];
    for (const q of points) {
      const a = out.at(-2), b = out.at(-1);
      if (b && b[0] === q[0] && b[1] === q[1]) continue;
      if (a && (b[0] - a[0]) * (q[1] - b[1]) === (b[1] - a[1]) * (q[0] - b[0])) out.pop();
      out.push(q);
    }
    return out.length > MAX_WAY ? [] : out;
  }

  const FLIP = { top: 'bottom', bottom: 'top', left: 'right', right: 'left' };

  function layeredRoutes(nodes, edges, dir = 'TB') {
    const size = new Map(nodes.map((n) => [n.id, { w: n.w, h: n.h }])), ids = [...size.keys()];
    if (!ids.length) return { pos: {}, routes: new Map() };
    const across = dir === 'LR' || dir === 'RL', mirrored = dir === 'BT' || dir === 'RL';
    const dag = breakCycles(ids, edges.map(([a, b], e) => [a, b, e]).filter(([a, b]) => a !== b && size.has(a) && size.has(b)));
    const rank = ranks(ids, dag), { links, chains } = withDummies(dag, rank, size);
    const { pos, bands } = place(orderLayers([...size.keys()], links, rank), size, across);
    const ax = across ? 'x' : 'y', len = across ? 'w' : 'h', ix = across ? 0 : 1;
    const far = maxOf(Object.keys(pos).map((id) => pos[id][ax] + size.get(id)[len]));
    const fwd = across ? ['right', 'left'] : ['bottom', 'top'], routes = new Map();
    for (const { e, rev, path } of chains) {
      let points = bendsOf(path, pos, size, rank, bands, across);
      if (mirrored) points = points.map((q) => q.map((c, k) => (k === ix ? far - c : c)));
      const sides = (rev ? [fwd[1], fwd[0]] : fwd).map((sd) => (mirrored ? FLIP[sd] : sd));
      routes.set(e, { fromSide: sides[0], toSide: sides[1], points: simplify(rev ? points.reverse() : points) });
    }
    const out = Object.create(null);
    for (const id of ids) {
      const p = { ...pos[id] };
      if (mirrored) p[ax] = far - p[ax] - size.get(id)[len];
      out[id] = p;
    }
    return { pos: out, routes };
  }

  const layered = (nodes, edges, dir) => layeredRoutes(nodes, edges, dir).pos;

  function tree(nodes, edges, root, dir = 'TB') {
    const size = new Map(nodes.map((n) => [n.id, { w: n.w, h: n.h }])), kids = new Map(nodes.map((n) => [n.id, []])), seen = new Set([root]);
    for (const [a, b] of edges) {
      if (!size.has(a) || !size.has(b) || seen.has(b)) continue;
      seen.add(b);
      kids.get(a).push(b);
    }
    const vertical = dir !== 'LR', breadth = (id) => (vertical ? size.get(id).w : size.get(id).h), thick = (id) => (vertical ? size.get(id).h : size.get(id).w);
    const span = new Map(), levels = [], pos = Object.create(null);
    const inner = (id) => kids.get(id).reduce((s, k) => s + span.get(k), 0) + TREE_GAP * Math.max(0, kids.get(id).length - 1);
    const measure = (id, d) => {
      levels[d] = Math.max(levels[d] || 0, thick(id));
      kids.get(id).forEach((k) => measure(k, d + 1));
      span.set(id, Math.max(breadth(id), inner(id)));
    };
    measure(root, 0);
    const depthAt = levels.map((_, d) => levels.slice(0, d).reduce((s, v) => s + v + RANK_GAP, 0));
    const put = (id, start, d) => {
      const s = span.get(id), b = Math.round(start + (s - breadth(id)) / 2), t = Math.round(depthAt[d] + (levels[d] - thick(id)) / 2);
      pos[id] = vertical ? { x: b, y: t } : { x: t, y: b };
      let at = start + (s - inner(id)) / 2;
      for (const k of kids.get(id)) {
        put(k, at, d + 1);
        at += span.get(k) + TREE_GAP;
      }
    };
    put(root, 0, 0);
    return pos;
  }

  window.__wbDiagram = { detect, parse, layered, layeredRoutes, tree, MAX_CHARS, MAX_NODES };
})();
