(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const ACTOR_HEAD = 64, OBJ_HEAD = 40;
  const NOT_FLOW = new Set(['arrow', 'line', 'stroke', 'container', 'frame', 'lanes', 'image', 'lifeline', 'record']);
  const FLOW_SHAPES = {
    'flow.process': ['[', ']'], rect: ['[', ']'], rounded: ['(', ')'], 'flow.terminator': ['([', '])'], pill: ['([', '])'],
    'flow.decision': ['{', '}'], diamond: ['{', '}'], 'flow.database': ['[(', ')]'], 'flow.connector': ['((', '))'], ellipse: ['((', '))'],
    'flow.data': ['[/', '/]'], 'flow.manual-input': ['[/', '\\]'], 'flow.predefined': ['[[', ']]'], 'flow.preparation': ['{{', '}}'], 'flow.offpage': ['>', ']'],
  };
  const LEGACY_HEAD = { both: ['arrow', 'arrow'], none: ['none', 'none'] };
  const MSG_HEADS = { sync: 'arrow', async: 'open', return: 'open', create: 'open' };
  const FLOW_START = { arrow: '<', open: '<', triangle: '<', circle: 'o', 'circle-open': 'o', dot: 'o', bar: 'x' };
  const FLOW_END = { arrow: '>', open: '>', triangle: '>', circle: 'o', 'circle-open': 'o', dot: 'o', bar: 'x' };
  const ER_LEFT = { 'crow-zero-one': '|o', 'crow-one': '||', 'crow-zero-many': '}o', 'crow-one-many': '}|' };
  const ER_RIGHT = { 'crow-zero-one': 'o|', 'crow-one': '||', 'crow-zero-many': 'o{', 'crow-one-many': '|{' };
  const UML_LEFT = { triangle: '<|', diamond: '*', 'diamond-open': 'o', open: '<', arrow: '<' };
  const UML_RIGHT = { triangle: '|>', diamond: '*', 'diamond-open': 'o', open: '>', arrow: '>' };
  const FRAMES = new Set(['alt', 'opt', 'loop', 'par', 'critical', 'break']), SPLIT = { par: 'and', critical: 'option' };
  const KEYS = { pk: 'PK', fk: 'FK', pkfk: 'PK, FK' };
  const ER_NAME = /^[\p{L}\p{N}_-]+$/u, CLASS_NAME = /^[\p{L}\p{N}_]+$/u;
  const NOTHING = loc('Vùng chọn không có sơ đồ để xuất Mermaid.');

  const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);
  const str = (v) => (typeof v === 'string' ? v : '');
  const quoted = (t) => str(t).replace(/"/g, '#quot;').replace(/\r?\n/g, '<br/>');
  const seqText = (t) => quoted(str(t).replace(/;/g, '#59;'));
  const braced = (t) => quoted(t).replace(/\{/g, '#123;').replace(/\}/g, '#125;');
  const oneLine = (t) => str(t).replace(/\s*\r?\n\s*/g, ' ').trim();
  const dashed = (el) => Boolean(el.dash) || el.lineStyle === 'dashed' || el.lineStyle === 'dotted';
  const centre = (b) => [b.x + b.w / 2, b.y + b.h / 2];
  const within = (a, b) => a.x >= b.x && a.y >= b.y && a.x + a.w <= b.x + b.w && a.y + a.h <= b.y + b.h;
  const area = (b) => b.w * b.h;

  function headsOf(el) {
    const legacy = Array.isArray(el.heads) ? el.heads : LEGACY_HEAD[el.head] || ['none', 'arrow'];
    const msg = MSG_HEADS[el.msg];
    return [el.headStart, el.headEnd].map((v, i) => str(v) || (msg ? (i ? msg : 'none') : str(legacy[i]) || 'none'));
  }

  function uniqueNamer() {
    const used = new Set();
    return (base) => {
      let name = base;
      for (let n = 2; used.has(name.toLowerCase()); n++) name = `${base}_${n}`;
      used.add(name.toLowerCase());
      return name;
    };
  }

  function links(els, ids) {
    const set = new Set(ids);
    return Object.entries(els).filter(([, el]) => isObj(el) && el.type === 'arrow' && set.has(el.from) && set.has(el.to)).map(([id, el]) => ({ id, el }));
  }

  function flowLink(el) {
    let [s, e] = headsOf(el).map((h, i) => (i ? FLOW_END : FLOW_START)[h] || '');
    let swap = false;
    if (s && !e) [s, e, swap] = ['', FLOW_END[headsOf(el)[0]], true];
    const body = dashed(el) ? '-.-' : Number(el.strokeWidth) >= 4 ? (e ? '==' : '===') : e ? '--' : '---';
    const label = str(el.label) || str(el.text);
    return { arrow: s + body + e + (label ? `|"${quoted(label).replace(/\|/g, '#124;')}"|` : ''), swap };
  }

  function flowDirection(lks, boxOf) {
    let dx = 0, dy = 0;
    for (const { el } of lks) {
      const a = boxOf(el.from), b = boxOf(el.to);
      if (!a || !b) continue;
      const [ax, ay] = centre(a), [bx, by] = centre(b);
      dx += Math.abs(bx - ax);
      dy += Math.abs(by - ay);
    }
    return dx > dy ? 'LR' : 'TD';
  }

  function flowchart(els, chosen, boxOf) {
    const nodes = chosen.filter((id) => !NOT_FLOW.has(els[id].type)), groups = chosen.filter((id) => els[id].type === 'container');
    if (!nodes.length) return null;
    const names = new Map([...nodes.map((id, i) => [id, `n${i + 1}`]), ...groups.map((id, i) => [id, `g${i + 1}`])]);
    const gbox = new Map(groups.map((id) => [id, boxOf(id)]).filter(([, b]) => b));
    const parentOf = (id) => {
      const b = boxOf(id);
      const owners = b ? [...gbox].filter(([g, gb]) => g !== id && within(b, gb) && !(within(gb, b) && g > id)) : [];
      return owners.sort((p, q) => area(p[1]) - area(q[1]))[0]?.[0] || '';
    };
    const parent = new Map([...nodes, ...gbox.keys()].map((id) => [id, parentOf(id)]));
    const out = [];
    const write = (level, pad) => {
      for (const id of nodes) {
        if (parent.get(id) !== level) continue;
        const [open, close] = FLOW_SHAPES[els[id].kind] || FLOW_SHAPES['flow.process'];
        out.push(`${pad}${names.get(id)}${open}"${quoted(str(els[id].text) || str(els[id].title)) || ' '}"${close}`);
      }
      for (const g of gbox.keys()) {
        if (parent.get(g) !== level) continue;
        out.push(`${pad}subgraph ${names.get(g)}["${quoted(str(els[g].text) || str(els[g].title)) || ' '}"]`);
        write(g, pad + '  ');
        out.push(`${pad}end`);
      }
    };
    write('', '  ');
    const lks = links(els, [...nodes, ...gbox.keys()]);
    for (const { el } of lks) {
      const { arrow, swap } = flowLink(el), [a, b] = swap ? [el.to, el.from] : [el.from, el.to];
      out.push(`  ${names.get(a)} ${arrow} ${names.get(b)}`);
    }
    return { kind: 'flowchart', text: `flowchart ${flowDirection(lks, boxOf)}\n${out.join('\n')}\n` };
  }

  function seqNote(el, b, lifes, names) {
    if (!b || !lifes.length) return null;
    const xs = lifes.map((l) => ({ id: l.id, x: centre(l.b)[0] })), over = xs.filter((l) => l.x >= b.x && l.x <= b.x + b.w);
    const left = xs.filter((l) => l.x < b.x).at(-1), right = xs.find((l) => l.x > b.x + b.w);
    const where = over.length ? `over ${[...new Set([over[0], over.at(-1)].map((l) => names.get(l.id)))].join(',')}`
      : left ? `right of ${names.get(left.id)}` : `left of ${names.get(right.id)}`;
    return `Note ${where}: ${seqText(str(el.text))}`;
  }

  function sequence(els, chosen, boxOf) {
    const lifes = chosen.filter((id) => els[id].type === 'lifeline').map((id) => ({ id, b: boxOf(id) })).filter((l) => l.b).sort((p, q) => p.b.x - q.b.x);
    const names = new Map(lifes.map((l, i) => [l.id, `P${i + 1}`])), lb = new Map(lifes.map((l) => [l.id, l.b]));
    const out = lifes.map(({ id }) => `  ${els[id].kind === 'actor' ? 'actor' : 'participant'} ${names.get(id)} as ${seqText(str(els[id].text)) || names.get(id)}`);
    const events = [];
    for (const { id, b } of lifes) {
      const head = els[id].kind === 'actor' ? ACTOR_HEAD : OBJ_HEAD, acts = Array.isArray(els[id].activations) ? els[id].activations : [];
      for (const a of acts) {
        if (!Array.isArray(a) || !Number.isFinite(a[0]) || !Number.isFinite(a[1])) continue;
        events.push({ y: b.y + head + a[0], rank: 1, line: `activate ${names.get(id)}` });
        events.push({ y: b.y + head + a[1], rank: 0, line: `deactivate ${names.get(id)}` });
      }
    }
    for (const id of chosen.filter((x) => els[x].type === 'frame')) {
      const f = els[id], b = boxOf(id), t = str(f.text).trim().toLowerCase(), op = FRAMES.has(t) ? t : 'opt';
      if (!b) continue;
      const label = oneLine([FRAMES.has(t) ? '' : str(f.text), str(f.label)].filter(Boolean).join(' '));
      events.push({ y: b.y, rank: 4, line: `${op}${label ? ' ' + seqText(label) : ''}`, frame: true });
      const dividers = Array.isArray(f.dividers) ? f.dividers : [], guards = Array.isArray(f.guards) ? f.guards : [];
      dividers.forEach((d, i) => {
        if (Number.isFinite(d)) events.push({ y: b.y + d, rank: 3, line: `${SPLIT[op] || 'else'}${guards[i] ? ' ' + seqText(oneLine(guards[i])) : ''}`, frame: true });
      });
      events.push({ y: b.y + b.h, rank: 2, line: 'end', frame: true });
    }
    for (const id of chosen.filter((x) => els[x].type === 'shape' && els[x].kind === 'uml.note')) {
      const line = seqNote(els[id], boxOf(id), lifes, names);
      if (line) events.push({ y: boxOf(id).y, rank: 5, line });
    }
    for (const { el } of links(els, lifes.map((l) => l.id))) {
      const b = lb.get(el.from), at = Array.isArray(el.fromAt) && Number.isFinite(el.fromAt[1]) ? el.fromAt[1] : 0.5;
      const kind = el.msg || (dashed(el) ? 'return' : 'sync'), head = headsOf(el)[1];
      const tip = head === 'bar' ? 'x' : head === 'none' ? '>' : kind === 'async' ? ')' : '>>';
      const label = seqText(str(el.label) || str(el.text));
      events.push({ y: b.y + at * b.h, rank: 5, line: `${names.get(el.from)}${kind === 'return' || kind === 'create' ? '--' : '-'}${tip}${names.get(el.to)}:${label ? ' ' + label : ''}` });
    }
    if (!events.some((e) => !e.frame) && !lifes.length) return null;
    events.sort((p, q) => p.y - q.y || p.rank - q.rank);
    let depth = 1;
    for (const e of events) {
      if (e.line === 'end' || /^(else|and|option)\b/.test(e.line)) depth = Math.max(1, depth - 1);
      out.push('  '.repeat(depth) + e.line);
      if (e.frame && e.line !== 'end') depth++;
    }
    return { kind: 'sequence', text: `sequenceDiagram\n${out.join('\n')}\n` };
  }

  const rowsOf = (el) => (Array.isArray(el.sections) ? el.sections : []).filter(Array.isArray).flat().filter(isObj);
  const token = (t) => braced(oneLine(t).replace(/"/g, '').replace(/\s+/g, '_'));

  function erRow(row) {
    const text = oneLine(row.text), colon = text.indexOf(':');
    const name = token(colon >= 0 ? text.slice(0, colon) : text), type = token(colon >= 0 ? text.slice(colon + 1) : '') || 'string';
    return name ? `    ${type} ${name}${KEYS[row.key] ? ' ' + KEYS[row.key] : ''}` : null;
  }

  function er(els, recs) {
    const name = uniqueNamer(), out = [], names = new Map();
    recs.forEach((id, i) => {
      const title = oneLine(els[id].title), plainName = ER_NAME.test(title) ? title : '';
      const n = plainName && name(plainName) === plainName ? plainName : name(`E${i + 1}`);
      names.set(id, n);
      const head = n === title ? n : `${n}["${quoted(title)}"]`, rows = rowsOf(els[id]).map(erRow).filter(Boolean);
      out.push(rows.length ? `  ${head} {\n${rows.join('\n')}\n  }` : `  ${head}`);
    });
    for (const { el } of links(els, recs)) {
      const [s, e] = headsOf(el);
      out.push(`  ${names.get(el.from)} ${ER_LEFT[s] || '||'}${dashed(el) ? '..' : '--'}${ER_RIGHT[e] || '||'} ${names.get(el.to)} : "${quoted(oneLine(str(el.label) || str(el.text)))}"`);
    }
    return { kind: 'er', text: `erDiagram\n${out.join('\n')}\n` };
  }

  function className(title, name) {
    const t = oneLine(title), gen = /^([\p{L}\p{N}_]+)<([\p{L}\p{N}_, ]+)>$/u.exec(t);
    const base = gen ? gen[1] : t.replace(/[^\p{L}\p{N}_]/gu, '_') || 'C';
    const n = name(CLASS_NAME.test(base) ? base : 'C');
    return { id: n, decl: gen ? `${n}~${gen[2].replace(/\s+/g, '')}~` : n };
  }

  function uml(els, recs) {
    const name = uniqueNamer(), out = [], names = new Map();
    for (const id of recs) {
      const el = els[id], { id: n, decl } = className(el.title, name), stereo = oneLine(el.stereotype).replace(/^«|»$/g, '').replace(/^<<|>>$/g, '').trim();
      names.set(id, n);
      const body = [...(stereo ? [`<<${braced(stereo)}>>`] : []), ...rowsOf(el).map((r) => braced(oneLine(r.text))).filter(Boolean)];
      out.push(body.length ? `  class ${decl} {\n${body.map((b) => '    ' + b).join('\n')}\n  }` : `  class ${decl}`);
    }
    for (const { el } of links(els, recs)) {
      const [s, e] = headsOf(el), label = oneLine(str(el.label) || str(el.text));
      out.push(`  ${names.get(el.from)} ${UML_LEFT[s] || ''}${dashed(el) ? '..' : '--'}${UML_RIGHT[e] || ''} ${names.get(el.to)}${label ? ' : ' + quoted(label) : ''}`);
    }
    return { kind: 'class', text: `classDiagram\n${out.join('\n')}\n` };
  }

  function isEr(els, recs) {
    if (recs.some((id) => rowsOf(els[id]).some((r) => KEYS[r.key]))) return true;
    return links(els, recs).some(({ el }) => headsOf(el).some((h) => h.startsWith('crow-')));
  }

  function mermaid(els, ids, boxOf) {
    const all = isObj(els) ? els : {}, sel = (Array.isArray(ids) && ids.length ? ids : Object.keys(all));
    const chosen = [...new Set(sel)].filter((id) => Object.hasOwn(all, id) && isObj(all[id]) && all[id].type !== 'arrow');
    const has = (type) => chosen.some((id) => all[id].type === type);
    const recs = chosen.filter((id) => all[id].type === 'record');
    let out = null;
    if (has('lifeline')) out = sequence(all, chosen, boxOf);
    else if (recs.length) out = isEr(all, recs) ? er(all, recs) : uml(all, recs);
    else out = flowchart(all, chosen, boxOf);
    return out || { error: NOTHING };
  }

  function pdf(jpeg, pxW, pxH, ptW, ptH) {
    const enc = new TextEncoder(), parts = [], offsets = [];
    let size = 0;
    const put = (p) => {
      const b = typeof p === 'string' ? enc.encode(p) : p;
      parts.push(b);
      size += b.length;
    };
    const obj = (n, body) => {
      offsets[n] = size;
      put(`${n} 0 obj\n${body}\nendobj\n`);
    };
    const num = (v) => String(Math.round(v * 100) / 100);
    put('%PDF-1.4\n%\u00e2\u00e3\n');
    obj(1, '<< /Type /Catalog /Pages 2 0 R >>');
    obj(2, '<< /Type /Pages /Kids [3 0 R] /Count 1 >>');
    obj(3, `<< /Type /Page /Parent 2 0 R /MediaBox [0 0 ${num(ptW)} ${num(ptH)}] /Resources << /XObject << /Im0 4 0 R >> >> /Contents 5 0 R >>`);
    offsets[4] = size;
    put(`4 0 obj\n<< /Type /XObject /Subtype /Image /Width ${pxW} /Height ${pxH} /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode /Length ${jpeg.length} >>\nstream\n`);
    put(jpeg);
    put('\nendstream\nendobj\n');
    const draw = `q ${num(ptW)} 0 0 ${num(ptH)} 0 0 cm /Im0 Do Q`;
    obj(5, `<< /Length ${draw.length} >>\nstream\n${draw}\nendstream`);
    const xref = size;
    put(`xref\n0 6\n0000000000 65535 f \n${offsets.slice(1).map((o) => `${String(o).padStart(10, '0')} 00000 n \n`).join('')}`);
    put(`trailer\n<< /Size 6 /Root 1 0 R >>\nstartxref\n${xref}\n%%EOF\n`);
    const out = new Uint8Array(size);
    let at = 0;
    for (const p of parts) {
      out.set(p, at);
      at += p.length;
    }
    return out;
  }

  window.__wbExport = { mermaid, pdf };
})();
