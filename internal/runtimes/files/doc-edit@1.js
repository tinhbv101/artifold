(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const TEXT = new Set(['heading', 'paragraph', 'bullet', 'number', 'check', 'quote', 'code']);
  const LISTS = new Set(['bullet', 'number', 'check']);
  const MARKS = ['b', 'i', 'c'];
  const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);
  const str = (v) => (typeof v === 'string' ? v : '');
  const isText = (type) => TEXT.has(type);

  function validHref(h) {
    if (typeof h !== 'string' || !h || h.length > 2000 || /[\s"<>]/.test(h)) return false;
    return /^(https?:\/\/|mailto:)/i.test(h);
  }

  const SID = /^[A-Za-z0-9_.~:@+-]{1,40}$/;
  function cleanRun(r) {
    if (!isObj(r) || typeof r.t !== 'string' || r.t === '') return null;
    const out = { t: r.t };
    for (const m of MARKS) if (r[m] === 1) out[m] = 1;
    if (validHref(r.a)) out.a = r.a;
    if (typeof r.s === 'string' && SID.test(r.s) && (r.k === '+' || r.k === '-')) {
      Object.assign(out, { s: r.s, k: r.k });
      if (Number.isInteger(r.u)) out.u = r.u;
      if (typeof r.n === 'string') out.n = r.n;
      if (Number.isInteger(r.w)) out.w = r.w;
    }
    return out;
  }
  const sameMarks = (a, b) => MARKS.every((m) => (a[m] === 1) === (b[m] === 1)) && (a.a || '') === (b.a || '') &&
    (a.s || '') === (b.s || '') && (a.k || '') === (b.k || '');

  function normalize(runs) {
    const out = [];
    for (const r0 of Array.isArray(runs) ? runs : []) {
      const r = cleanRun(r0);
      if (!r) continue;
      const last = out[out.length - 1];
      if (last && sameMarks(last, r)) last.t += r.t;
      else out.push(r);
    }
    return out;
  }
  const runsText = (runs) => normalize(runs).map((r) => r.t).join('');
  const lengthOf = (runs) => runsText(runs).length;

  function sliceRuns(runs, start, end = Infinity) {
    const out = [];
    let at = 0;
    for (const r of normalize(runs)) {
      const a = Math.max(start, at), b = Math.min(end, at + r.t.length);
      if (a < b) out.push({ ...r, t: r.t.slice(a - at, b - at) });
      at += r.t.length;
    }
    return out;
  }
  const concatRuns = (...parts) => normalize(parts.flat());

  const MERGE_STEPS = 500000, ZWJ = 0x200D;
  const MARK_KEYS = ['b', 'i', 'c', 'a'], NOTE_KEYS = ['s', 'k', 'u', 'n', 'w'];
  const clings = (c) => (c >= 0x300 && c <= 0x36F) || (c >= 0x1AB0 && c <= 0x1AFF) || (c >= 0x1DC0 && c <= 0x1DFF) || (c >= 0x20D0 && c <= 0x20FF) ||
    (c >= 0xFE00 && c <= 0xFE0F) || (c >= 0xFE20 && c <= 0xFE2F) || c === ZWJ || (c >= 0x1F3FB && c <= 0x1F3FF) || (c >= 0xE0020 && c <= 0xE007F);
  const sameNote = (a, b) => (a.s || '') === (b.s || '') && (a.k || '') === (b.k || '');

  function atomsOf(runs) {
    const out = [];
    for (const { t, ...f } of normalize(runs)) {
      let cur = '', joined = false;
      for (const ch of t) {
        const c = ch.codePointAt(0);
        if (cur && !joined && !clings(c)) {
          out.push({ t: cur, f });
          cur = '';
        }
        cur += ch;
        joined = c === ZWJ;
      }
      out.push({ t: cur, f });
    }
    const digit = (x) => x !== undefined && /^[0-9]/.test(x.t);
    out.forEach((x, i) => { x.word = wordy(x.t.codePointAt(0)) || (INNER.has(x.t) && digit(out[i - 1]) && digit(out[i + 1])); });
    return out;
  }
  const runsOf = (atoms) => normalize(atoms.map((a) => ({ t: a.t, ...a.f })));

  function matchAtoms(a, b, left) {
    const m = new Array(a.length).fill(-1), same = (p, q) => p.t === q.t && sameMarks(p.f, q.f);
    let lo = 0, x = a.length, y = b.length;
    while (lo < x && lo < y && same(a[lo], b[lo])) m[lo] = lo++;
    while (x > lo && y > lo && same(a[x - 1], b[y - 1])) m[--x] = --y;
    if (x > lo && y > lo) shortestEdit(a.slice(lo, x), b.slice(lo, y), m, lo, left);
    return m;
  }

  function shortestEdit(a, b, m, lo, left) {
    const n = a.length, w = b.length, off = n + w + 1, v = new Int32Array(2 * off + 1), trace = [];
    const down = (u, mid, d, k) => k === -d || (k !== d && u[mid + k - 1] < u[mid + k + 1]);
    for (let d = 0; ; d++) {
      trace.push(v.slice(off - d - 1, off + d + 2));
      for (let k = -d; k <= d; k += 2) {
        let x = down(v, off, d, k) ? v[off + k + 1] : v[off + k - 1] + 1;
        for (left.n--; x < n && x - k < w && a[x].t === b[x - k].t; x++) left.n--;
        v[off + k] = x;
        if (left.n <= 0) {
          left.n = 0;
          return;
        }
        if (x < n || x - k < w) continue;
        for (let y = x - k; d >= 0; d--) {
          const u = trace[d], at = x - y, isDown = down(u, d + 1, d, at), px = isDown ? u[d + at + 2] : u[d + at] + 1;
          while (x > px) m[lo + --x] = lo + --y;
          if (isDown) y--;
          else x--;
        }
        return;
      }
    }
  }

  const wordy = (c) => (c >= 0x30 && c <= 0x39) || (c >= 0x41 && c <= 0x5A) || c === 0x5F || (c >= 0x61 && c <= 0x7A) || (c >= 0xAC00 && c <= 0xD7A3) ||
    (c >= 0xC0 && c <= 0x1FFF && c !== 0xD7 && c !== 0xF7 && !(c >= 0xE00 && c <= 0xEFF) && !(c >= 0x1000 && c <= 0x109F) && !(c >= 0x1780 && c <= 0x17FF));
  const isWord = (a) => a.word === true, INNER = new Set(['.', ',', '/', ':', '-']);

  function tokensOf(atoms) {
    const out = [];
    for (let i = 0, j; i < atoms.length; i = j) {
      const word = isWord(atoms[i]);
      for (j = i + 1; word && j < atoms.length && isWord(atoms[j]) && sameNote(atoms[i].f, atoms[j].f);) j++;
      out.push({ t: atoms.slice(i, j).map((a) => a.t).join('\u0000'), f: atoms[i].f, at: i, end: j, word });
    }
    return out;
  }

  function matchTokens(a, b, left) {
    const m = new Array(a.length).fill(-1), at = (ts) => ts.flatMap((t, i) => (t.word ? [i] : [])), wa = at(a), wb = at(b);
    let x = 0, y = 0;
    const fill = (i, j) => matchAtoms(a.slice(x, i), b.slice(y, j), left).forEach((k, n) => { if (k >= 0) m[x + n] = y + k; });
    matchAtoms(wa.map((i) => a[i]), wb.map((i) => b[i]), left).forEach((k, n) => {
      if (k < 0) return;
      fill(wa[n], wb[k]);
      m[wa[n]] = wb[k];
      x = wa[n] + 1;
      y = wb[k] + 1;
    });
    fill(a.length, b.length);
    return m;
  }

  function matchWords(a, b, left) {
    const ta = tokensOf(a), tb = tokensOf(b), m = new Array(a.length).fill(-1), hunks = [];
    const from = (ts, i, atoms) => (i < ts.length ? ts[i].at : atoms.length);
    let x = 0, y = 0;
    [...matchTokens(ta, tb, left), tb.length].forEach((j, i) => {
      if (j < 0) return;
      if (i > x || j > y) {
        const h = { a0: from(ta, x, a), a1: from(ta, i, a), b0: from(tb, y, b), b1: from(tb, j, b), tok: i === x + 1 ? x : -1 };
        alignHunk(a, b, h, m, left);
        h.whole = j === y + 1 ? tb[y].word : h.gap === h.a1 ? tb[y].word : h.gap === h.a0 && tb[j - 1].word;
        const last = hunks[hunks.length - 1];
        if (h.unit && last?.unit && !a.slice(last.a1, h.a0).some(isWord)) {
          m.fill(-1, last.a1, h.a0);
          Object.assign(last, { a1: h.a1, b1: h.b1, tok: -1 });
        } else hunks.push(h);
      }
      if (i < ta.length) for (let k = 0; k < ta[i].end - ta[i].at; k++) m[ta[i].at + k] = tb[j].at + k;
      x = i + 1;
      y = j + 1;
    });
    return { m, hunks };
  }

  function alignHunk(a, b, h, m, left) {
    const n = h.a1 - h.a0, w = h.b1 - h.b0;
    if (!n || !w) return;
    const all = [...a.slice(h.a0, h.a1), ...b.slice(h.b0, h.b1)];
    if (!all.every((x) => sameNote(x.f, all[0].f))) {
      const at = matchAtoms(all.slice(0, n), all.slice(n), left), kept = at.filter((j) => j >= 0).length;
      h.unit = kept < Math.min(n, w);
      if (!h.unit) at.forEach((j, i) => { if (j >= 0) m[h.a0 + i] = h.b0 + j; });
      return;
    }
    let p = 0, e = 0;
    while (p < n && p < w && all[p].t === all[n + p].t) p++;
    while (e < n - p && e < w - p && all[n - 1 - e].t === all[n + w - 1 - e].t) e++;
    const mid = n > w ? all.slice(p, n - e) : all.slice(n + p, n + w - e), inWords = p > 0 && e > 0 && isWord(all[p - 1]) && isWord(all[n - e]);
    if ((p + e < n && p + e < w) || (inWords && mid.some(isWord) && !mid.every(isWord))) {
      h.unit = true;
      return;
    }
    for (let i = 0; i < p; i++) m[h.a0 + i] = h.b0 + i;
    for (let i = 1; i <= e; i++) m[h.a1 - i] = h.b1 - i;
    if (p + e < w) h.gap = h.a0 + p;
  }

  function keepWords(base, o, c, ours, cur) {
    const retyped = (h) => h.b1 - h.b0 > 2 * (h.a1 - h.a0);
    const struck = (f) => Boolean(f.s) && f.k === '-', out = [];
    const gone = (side, atoms, h) => side.m.slice(h.a0, h.a1).every((j, i) => j < 0 || (struck(atoms[j].f) && !struck(base[h.a0 + i].f)));
    const text = (atoms, h) => atoms.slice(h.b0, h.b1).map((x) => x.t).join('');
    for (const [side, other, mine, theirs] of [[o, c, ours, cur], [c, o, cur, ours]]) {
      for (const h of side.hunks) {
        if (h.gap === undefined || !h.whole) continue;
        const rival = other.hunks.find((r) => r.gap !== undefined && r.a0 === h.a0 && r.a1 === h.a1 && r.whole && (r.gap === h.gap || retyped(r) || retyped(h)));
        if (gone(other, theirs, h) || (rival && text(mine, h) !== text(theirs, rival))) out.push([side, h]);
      }
    }
    for (const h of o.hunks) {
      const r = h.tok >= 0 && c.hunks.find((x) => x.tok === h.tok);
      if (r && base.slice(h.a0, h.a1).some((x) => /^[0-9]/.test(x.t)) && h.b1 > h.b0 && r.b1 > r.b0 && text(ours, h) !== text(cur, r)) out.push([o, h], [c, r]);
    }
    for (const [side, h] of out) {
      side.m.fill(-1, h.a0, h.a1);
      h.unit = true;
    }
  }

  function weave(mo, mc, no, nc) {
    const out = [];
    let po = 0, pc = 0;
    for (let i = 0; i <= mo.length; i++) {
      const s = i < mo.length ? { b: i, o: mo[i], c: mc[i] } : { b: i, o: no, c: nc };
      for (; po < s.o; po++) out.push({ b: -1, o: po, c: -1 });
      for (; pc < s.c; pc++) out.push({ b: -1, o: -1, c: pc });
      if (i < mo.length) {
        out.push(s);
        po = Math.max(po, s.o + 1);
        pc = Math.max(pc, s.c + 1);
      }
    }
    return out;
  }

  function mergeMark(b, o, c) {
    const f = { ...c }, take = (keys) => {
      for (const k of keys) {
        if (o[k] === undefined) delete f[k];
        else f[k] = o[k];
      }
    };
    take(MARK_KEYS.filter((k) => o[k] !== b[k]));
    if (!sameNote(o, b) && sameNote(c, b)) take(NOTE_KEYS);
    return f;
  }

  const sameRuns = (a, b) => {
    const x = normalize(a), y = normalize(b);
    return x.length === y.length && x.every((r, i) => r.t === y[i].t && sameMarks(r, y[i]));
  };

  const noteOf = ({ s, k, u, n, w } = {}) => (s && k === '+' ? { s, k, ...(u === undefined ? {} : { u }), ...(n === undefined ? {} : { n }), ...(w === undefined ? {} : { w }) } : {});

  function holds(big, small) {
    const key = (x) => x.t + '\u0000' + (x.f.s || '') + '\u0000' + (x.f.k || ''), a = tokensOf(big), b = tokensOf(small);
    if (!b.some((x) => x.word)) return a.length === b.length && b.every((x, i) => key(x) === key(a[i])) ? 0 : -1;
    const at = a.findIndex((_, i) => i + b.length <= a.length && b.every((x, j) => key(x) === key(a[i + j])));
    return at < 0 ? -1 : a[at].at;
  }

  function placeInserts(added) {
    const o = added.filter((x) => x.o >= 0), c = added.filter((x) => x.c >= 0);
    if (!o.length || !c.length) return added;
    const inC = holds(c.map((x) => x.a), o.map((x) => x.a));
    if (inC >= 0) return c.map((x, i) => (i >= inC && i < inC + o.length ? { ...x, o: o[i - inC].o } : x));
    const inO = holds(o.map((x) => x.a), c.map((x) => x.a));
    if (inO >= 0) return o.map((x, i) => (i >= inO && i < inO + c.length ? { ...x, c: c[i - inO].c } : x));
    return added;
  }

  function spaced(items, ours, cur) {
    const wordAt = (atoms) => {
      let n = 0;
      return atoms.map((x) => (isWord(x) ? n : n++));
    };
    const wo = wordAt(ours), wc = wordAt(cur), together = (at, i, j) => i >= 0 && j >= 0 && at[i] === at[j];
    const out = [], added = (x) => (x.b < 0 && x.o >= 0 && x.c < 0 ? x.a.f : null);
    items.forEach((q, i) => {
      const p = items[i - 1];
      if (p && isWord(p.a) && isWord(q.a) && !(p.tok >= 0 && p.tok === q.tok) &&
        !together(wo, p.o, q.o) && !together(wc, p.c, q.c)) out.push({ t: ' ', f: noteOf(added(p) || added(q) || undefined) });
      out.push(q.a);
    });
    return out;
  }

  function tokenIds(n, atoms, side) {
    const base = new Array(n).fill(-1), added = [];
    tokensOf(atoms).forEach((t, i) => base.fill(i, t.at, t.end));
    for (const h of side.hunks) if (h.gap !== undefined && !h.unit && h.tok >= 0) for (let j = h.b0; j < h.b1; j++) added[j] = h.tok;
    return { base, added };
  }

  function weaveAtoms(b, ours, cur, o, c) {
    keepWords(b, o, c, ours, cur);
    const to = tokenIds(b.length, b, o), tc = tokenIds(b.length, b, c), items = [];
    let added = [];
    const flush = (next) => {
      const last = items.length ? items[items.length - 1].tok : -1, side = (x) => (x.tok < 0 ? 1 : x.tok === last ? 0 : x.tok === next ? 2 : 1);
      items.push(...placeInserts([0, 1, 2].flatMap((n) => added.filter((x) => side(x) === n))));
      added = [];
    };
    for (const s of weave(o.m, c.m, ours.length, cur.length)) {
      if (s.b < 0) added.push({ ...s, a: s.o >= 0 ? ours[s.o] : cur[s.c], tok: (s.o >= 0 ? to.added[s.o] : tc.added[s.c]) ?? -1 });
      else if (s.o >= 0 && s.c >= 0) {
        flush(to.base[s.b]);
        items.push({ ...s, a: { ...cur[s.c], f: mergeMark(b[s.b].f, ours[s.o].f, cur[s.c].f) }, tok: to.base[s.b] });
      }
    }
    flush();
    return runsOf(spaced(items, ours, cur));
  }

  function mergeRuns(base, ours, cur, left = { n: MERGE_STEPS }) {
    if (sameRuns(base, cur)) return normalize(ours);
    if (sameRuns(base, ours) || sameRuns(ours, cur)) return normalize(cur);
    const b = atomsOf(base), o = atomsOf(ours), c = atomsOf(cur);
    return weaveAtoms(b, o, c, matchWords(b, o, left), matchWords(b, c, left));
  }

  function mergeCost(base, ours) {
    const left = { n: MERGE_STEPS };
    matchWords(atomsOf(base), atomsOf(ours), left);
    return MERGE_STEPS - left.n;
  }

  function restoreRuns(ours, cur, left = { n: MERGE_STEPS }) {
    const o = atomsOf(ours), c = atomsOf(cur), { m } = matchWords(o, c, left), ws = tokensOf(o).filter((t) => t.word);
    if (sameRuns(ours, cur) || (ws.length && ws.every((t) => m[t.at] >= 0))) return normalize(cur);
    return mergeRuns(runsOf(o.filter((_, i) => m[i] >= 0)), ours, cur, left);
  }

  const rowsOf = (v) => (Array.isArray(v) ? v.map((r) => (Array.isArray(r) ? r : [])) : []);
  const widthOf = (rows) => Math.max(0, ...rows.map((r) => r.length));
  function lineKey(cells) {
    const texts = cells.map((c) => normalize(c).map((r) => r.t + '\u0001').join(''));
    while (texts.length && !texts[texts.length - 1]) texts.pop();
    return texts.map((t) => t + '\u0000').join('');
  }
  function matchLines(a, b) {
    const m = new Array(a.length).fill(-1);
    let lo = 0, x = a.length, y = b.length;
    if (x !== y) {
      while (lo < x && lo < y && a[lo] === b[lo]) m[lo] = lo++;
      while (x > lo && y > lo && a[x - 1] === b[y - 1]) m[--x] = --y;
    }
    for (; lo < x && lo < y; lo++) m[lo] = lo;
    return m;
  }
  function matchTable(base0, side0) {
    const base = rowsOf(base0), side = rowsOf(side0), rows = matchLines(base.map(lineKey), side.map(lineKey));
    const colKeys = (pick, n) => Array.from({ length: n }, (_, j) => lineKey(rows.flatMap((k, i) => (k >= 0 ? [pick(i, k)[j]] : []))));
    return { rows, cols: matchLines(colKeys((i) => base[i], widthOf(base)), colKeys((_, k) => side[k], widthOf(side))) };
  }
  function mergeRows(base0, ours0, cur0, left = { n: MERGE_STEPS }) {
    const base = rowsOf(base0), ours = rowsOf(ours0), cur = rowsOf(cur0), mo = matchTable(base, ours), mc = matchTable(base, cur);
    const rows = weave(mo.rows, mc.rows, ours.length, cur.length), cols = weave(mo.cols, mc.cols, widthOf(ours), widthOf(cur));
    const gone = (s) => s.b >= 0 && (s.o < 0 || s.c < 0), usedCol = cols.map((c) => !gone(c));
    const kept = rows.map((r) => ({ r, line: cols.map((c) => mergeRuns(base[r.b]?.[c.b], ours[r.o]?.[c.o], cur[r.c]?.[c.c], left)) }))
      .filter(({ r, line }) => {
        line.forEach((cell, j) => { if (cell.length) usedCol[j] = true; });
        return !gone(r) || line.some((cell) => cell.length);
      });
    const out = kept.map(({ line }) => line.filter((_, j) => usedCol[j])).filter((line) => line.length);
    return !out.length && ours.length ? [[[]]] : out;
  }

  function restoreRows(ours0, cur0, left = { n: MERGE_STEPS }) {
    const ours = rowsOf(ours0), cur = rowsOf(cur0), flat = (rows) => rows.flatMap((r) => r.flatMap((c) => [...atomsOf(c), { t: '\n', f: {} }]));
    const o = flat(ours), { m } = matchWords(o, flat(cur), left), ws = tokensOf(o).filter((t) => t.word);
    const back = ws.length ? 2 * ws.filter((t) => m[t.at] >= 0).length >= ws.length : cur.length >= ours.length && widthOf(cur) >= widthOf(ours);
    return back ? mergeRows(cur, cur, cur, left) : mergeRows([], ours, cur, left);
  }

  function mergeField(field, base, ours, cur) {
    if (field === 'rows') return base === null ? restoreRows(ours, cur) : mergeRows(base, ours, cur);
    if (field === 'runs') return base === null ? restoreRuns(ours, cur) : mergeRuns(base, ours, cur);
    return ours;
  }

  const points = (runs) => [...runsText(runs)].length;
  function splitRuns(base, cur, offset) {
    const b = atomsOf(base), c = atomsOf(cur), { m, hunks } = matchWords(b, c, { n: MERGE_STEPS });
    let i = 0;
    for (let n = 0; i < b.length && n < offset; i++) n += [...b[i].t].length;
    const at = hunks.find((h) => h.a0 === i && h.a1 > i)?.b0 ?? m.slice(i).find((j) => j >= 0) ?? c.length;
    return [runsOf(c.slice(0, at)), runsOf(c.slice(at))];
  }

  function placeAfter(blocks, id, at) {
    const from = blocks[id].at, next = Object.entries(blocks).filter(([k, b]) => b.at > from || (b.at === from && k > id)).map(([, b]) => b.at).sort()[0] || '';
    if (at > from && (!next || at < next)) return at;
    try {
      return window.SheetEngine.keyBetween(from, next);
    } catch (_) {
      return at;
    }
  }

  const glues = (a, b) => {
    const x = atomsOf(a), y = atomsOf(b);
    return x.length > 0 && y.length > 0 && isWord(x[x.length - 1]) && isWord(y[0]);
  };
  const joinTexts = (a, b, apart) => concatRuns(normalize(a), apart && glues(a, b) ? [{ t: ' ' }] : [], normalize(b));

  const MAX_MOVES = 100, MAX_FAMILY = 8;
  function standing(moves, known) {
    const out = [], touches = (m) => (p) => [p.id, p.to].some((id) => id === m.id || id === m.to);
    for (const m of moves) {
      const k = out.findLastIndex(touches(m)), p = out[k];
      if (p && !p.done && !m.done && known(p) === known(m) && p.op !== m.op && p.id === m.to && p.to === m.id) out.splice(k, 1);
      else out.push(m);
    }
    return out;
  }
  function lead(o, id, moves, log, own) {
    const place = (m) => log.filter((k) => m.named && k.seq > m.made && k.seq <= o.seen)
      .reduce((at, k) => (k.id === at ? k.to : at), m.named || (m.op === 'join' ? m.to : m.id));
    const ids = [id], mine = (m) => Boolean(own.tab) && m.tab === own.tab && m.num <= own.num;
    let before = [], tail = [];
    for (const m of moves.slice().reverse()) {
      const at = ids.indexOf(m.op === 'join' ? place(m) : m.to);
      if (at >= 0 && mine(m)) ids.splice(at + 1, 0, ...(m.op === 'join' ? [m.id] : m.rest || []).filter((k) => !ids.includes(k)));
    }
    const held = new Set(ids), known = (m) => mine(m) && held.has(place(m));
    for (const m of moves) {
      const from = ids.indexOf(m.id), to = ids.indexOf(m.to);
      if (m.done) continue;
      if (m.op === 'split') {
        if (from >= 0 && to < 0 && !known(m)) ids.splice(from + 1, 0, m.to);
        else if (from >= 0 && known(m)) {
          if (from === ids.length - 1) tail = [];
          ids.splice(from + 1, Infinity, ...ids.slice(from + 1).filter((k) => held.has(k)));
        }
      } else if (from >= 0 && to >= 0) ids.splice(from, 1);
      else if (from >= 0) {
        ids[from] = m.to;
        if (from === 0) before = concatRuns(normalize(m.head), before);
      } else if (to >= 0 && to === ids.length - 1 && !known(m)) tail = concatRuns(tail, normalize(m.tail));
    }
    return { ids, before, tail };
  }

  function beside(before, base, ours, tail) {
    const gap = (a, b, was) => (glues(a, b) && !was ? [{ t: ' ' }] : []);
    if (!ours.length) return concatRuns(before, tail);
    return concatRuns(before, gap(before, ours, glues(before, base)), ours, gap(ours, tail, glues(base, tail)), tail);
  }

  function follow(blocks, o, log) {
    const textOf = (id) => (isObj(blocks[id]) && isText(blocks[id].type) ? normalize(blocks[id].runs) : null);
    const moves = log.moves.filter((m) => m.coll === o.coll && !m.bare), last = (id) => moves.findLast((m) => !m.done && (m.op === 'join' ? m.id : m.to) === id), into = log.into || ((id) => (last(id)?.op === 'join' ? last(id).to : null));
    const own = { tab: (o.op_id || '').split('.')[0] || log.tab, num: o.own ?? Infinity }, same = { ops: [o] };
    const home = (id) => {
      for (let n = 0; id && n < MAX_FAMILY; n++) {
        if (isObj(blocks[id])) return textOf(id) ? id : null;
        id = into(id);
      }
      return null;
    };
    const family = (id) => {
      const at = home(id), later = o.seen == null ? [] : moves.filter((m) => m.seq > o.seen), since = standing(later, (m) => m.tab === own.tab && m.num <= own.num), many = (o.own == null ? later : since).length > MAX_MOVES, gone = many && later.some((m) => m.id === id || m.to === id);
      if (gone && (!at || at === id)) return { all: [], lost: gone };
      let t = { ids: at ? [at] : [], before: [], tail: [] };
      const led = lead(o, id, many ? [] : since, moves, own);
      if (at ? led.ids.includes(at) : led.ids.length > 1) t = led;
      if (t.ids.length === 1 && t.ids[0] === id && !t.before.length && !t.tail.length) return { all: [] };
      if (t.ids.length > MAX_FAMILY) return { all: [], lost: true };
      return { ...t, all: t.ids.filter(textOf).map((k) => ({ id: k, runs: textOf(k) })) };
    };
    if (o.op === 'set') {
      const at = isObj(o.base) && Object.hasOwn(o.base, 'runs') && !blocks[o.id] && home(o.id);
      return at && sameRuns(restoreRuns(o.data.runs, textOf(at)), textOf(at)) ? { ops: [] } : same;
    }
    if (o.op === 'join') {
      const { all, lost } = family(o.to), i = all.findIndex((b) => b.id === o.id), src = blocks[o.id], prior = i > 0 ? all.slice(0, i) : all;
      const above = isObj(src) ? prior.filter(({ id }) => blocks[id].at < src.at || (blocks[id].at === src.at && id < o.id)) : [];
      return all.length ? { ops: [{ ...o, to: (above.length ? above : prior).at(-1).id }], named: o.to } : { ...same, lost };
    }
    if (!o.base?.runs) return same;
    const { all, before, tail, lost } = family(o.id);
    if (!all.length) return { ...same, lost };
    const whole = concatRuns(...all.map((b) => b.runs)), base = concatRuns(before, normalize(o.base.runs), tail);
    const ends = all.map((_, i) => points(concatRuns(...all.slice(0, i + 1).map((b) => b.runs))));
    if (o.op === 'split') {
      const at = points(splitRuns(base, whole, Math.min(points(before) + o.offset, points(base) - points(tail)))[0]), i = ends.findIndex((e) => at <= e);
      return { ops: [{ ...o, id: all[i].id, base: { runs: all[i].runs }, offset: at - (i ? ends[i - 1] : 0) }], rest: all.slice(i + 1).map((b) => b.id), named: o.id };
    }
    if (o.settles && !whole.some((r) => r.s === o.settles)) return { ops: null };
    const { runs, ...rest } = o.fields || {}, merged = mergeRuns(base, beside(before, o.base.runs, normalize(runs), tail), whole), moved = !isObj(blocks[o.id]);
    const cuts = [...ends.slice(0, -1).map((e) => lengthOf(splitRuns(whole, merged, e)[0])), Infinity];
    const ops = all.flatMap((b, i) => {
      const part = sliceRuns(merged, i ? cuts[i - 1] : 0, cuts[i]);
      if (o.op === 'delete' && !part.length && !moved) return [{ op: 'delete', coll: o.coll, id: b.id }];
      return sameRuns(part, b.runs) ? [] : [{ op: 'patch', coll: o.coll, id: b.id, fields: { runs: part } }];
    });
    if (!moved && Object.keys(rest).length) ops.push({ op: 'patch', coll: o.coll, id: o.id, fields: rest });
    return { ops };
  }

  function around(id, moves) {
    const ids = [id], within = { [id]: id };
    for (const m of moves || []) {
      const split = m.op === 'split', host = split ? m.id : m.to, other = split ? m.to : m.id, at = ids.indexOf(host), has = ids.includes(other);
      if (m.coll !== 'blocks' || (at < 0 && (split || !has))) continue;
      if (at < 0) {
        ids.splice(ids.indexOf(other), 0, host);
        within[host] = host;
      } else if (!has) {
        let end = at + 1;
        while (within[ids[end]] === host) end++;
        ids.splice(end, 0, other);
      }
      for (const k of ids) if (k === other || (!split && within[k] === other)) within[k] = m.to;
    }
    return ids;
  }

  function heldBack(held, id, at, ops, told) {
    const open = held?.id === id ? held : null, block = at.was?.[id] || open?.was[id], moves = [...(open?.moves || []), ...told];
    if (!isText(block?.type)) return null;
    if (around(id, moves).length > 1) return { id, ...at, ...open, moves };
    return ops.some((o) => o.coll === 'blocks' && o.id === id) ? { id } : null;
  }
  function carried(was, now, moves, id, offset, after) {
    const ids = around(id, moves), parts = (blocks) => ids.filter((k) => isText(blocks?.[k]?.type)).map((k) => ({ id: k, runs: normalize(blocks[k].runs) }));
    const old = parts(was), next = parts(now), i = old.findIndex((b) => b.id === id), textOf = (list) => concatRuns(...list.map((b) => b.runs));
    if (i < 0 || !next.length) return null;
    let at = movedOffset(textOf(old), textOf(next), lengthOf(textOf(old.slice(0, i))) + offset, after), k = 0;
    for (; k < next.length - 1; k++) {
      const n = lengthOf(next[k].runs);
      if (at < n || (at === n && offset > 0)) break;
      at -= n;
    }
    return { id: next[k].id, offset: at };
  }

  const opNumber = (o) => (o.op_id ? parseInt(o.op_id.split('.')[1], 36) : Infinity);
  function expandOp(blocks, o, log) {
    let note = () => {};
    if (log && o.coll === 'blocks' && isObj(blocks)) {
      const was = o, { ops, rest, named } = follow(blocks, o, log);
      if (ops?.length !== 1 || !(ops[0].to || ops[0].settles)) return ops;
      [o] = ops;
      note = (text) => log.moves.push({ op: o.op, coll: o.coll, id: o.id, to: o.to, seq: Infinity, tab: log.tab, num: opNumber(o), rest, named, made: was.seen ?? 0, bare: !normalize(text).length && !rest?.length });
    }
    const has = (id) => isObj(blocks?.[id]), src = has(o.id) ? blocks[o.id] : null, to = has(o.to) ? blocks[o.to] : null;
    const patch = (id, runs) => ({ op: 'patch', coll: o.coll, id, fields: { runs } });
    if (!src || !isText(src.type)) return null;
    if (o.settles) return normalize(src.runs).some((r) => r.s === o.settles) ? [o] : null;
    if (o.id === o.to || (to && !isText(to.type))) return null;
    if (o.op === 'join' && !to) return null;
    if (o.op === 'join') return note(src.runs), [patch(o.to, joinTexts(to.runs, src.runs, o.apart)), { op: 'delete', coll: o.coll, id: o.id }];
    if (to) return [];
    const [head, tail] = splitRuns(o.base?.runs, src.runs, o.offset);
    note(tail);
    return [patch(o.id, head), { op: 'set', coll: o.coll, id: o.to, data: { ...o.data, at: placeAfter(blocks, o.id, o.data.at), ...(tail.length ? { runs: tail } : {}) } }];
  }

  function undoOp(blocks, o) {
    if (o.op === 'split') return { op: 'join', coll: o.coll, id: o.to, to: o.id, ...(glues(...splitRuns(o.base.runs, o.base.runs, o.offset)) ? {} : { apart: 1 }) };
    const { runs, ...data } = blocks[o.id], into = normalize(blocks[o.to].runs);
    return { op: 'split', coll: o.coll, id: o.to, to: o.id, data, offset: points(into), base: { runs: concatRuns(into, normalize(runs)) } };
  }
  Object.assign(mergeField, { expand: expandOp, undo: undoOp });

  const startsOf = (atoms) => atoms.reduce((out, x) => (out.push(out[out.length - 1] + x.t.length), out), [0]);
  function keptSpans(from, to) {
    const a = atomsOf(from), b = atomsOf(to), { m } = matchWords(a, b, { n: MERGE_STEPS }), into = startsOf(b);
    const at = new Map(startsOf(a).map((n, i) => [n, i]));
    return (start, end) => {
      const i = at.get(start), k = at.get(end);
      if (i === undefined || k === undefined) return null;
      const first = i < a.length ? m[i] : b.length;
      if (i === k) {
        const opens = (x, y) => x && y && !isWord(x) && isWord(y), after = !i ? 0 : m[i - 1] >= 0 ? m[i - 1] + 1 : -1;
        const p = [after, first].find((n) => n >= 0 && !opens(a[i], b[n]) && !opens(a[i - 1], b[n - 1]));
        return p === undefined ? null : [into[p], into[p]];
      }
      for (let j = i; j < k; j++) if (m[j] < 0 || m[j] !== first + j - i) return null;
      return [into[first], into[first + k - i]];
    };
  }
  function movedOffset(from, to, offset, after) {
    const a = atomsOf([{ t: runsText(from) }]), b = atomsOf([{ t: runsText(to) }]), { m, hunks } = matchWords(a, b, { n: MERGE_STEPS });
    const inWord = (atoms, k) => k > 0 && k < atoms.length && isWord(atoms[k - 1]) && isWord(atoms[k]);
    let i = startsOf(a).findIndex((s) => s >= offset);
    if (i < 0) i = a.length;
    const h = hunks.find((x) => x.a1 > x.a0 && x.a0 <= i && i <= x.a1);
    let j = after ? (i < a.length ? m[i] : b.length) : i > 0 ? m[i - 1] + 1 : 0;
    if (h) {
      const x = a.slice(h.a0, h.a1), y = b.slice(h.b0, h.b1), same = (p, q) => p !== undefined && p.t === q?.t;
      let p = 0, e = 0;
      while (same(x[p], y[p])) p++;
      while (e < Math.min(x.length, y.length) - p && same(x[x.length - 1 - e], y[y.length - 1 - e])) e++;
      const lead = i - h.a0, rest = h.a1 - i;
      j = !rest ? h.b1 : lead && (rest <= e && (after || lead > p)) ? h.b1 - rest : lead <= p ? h.b0 + lead : h.b1 - e;
    }
    if (!inWord(a, i)) while (inWord(b, j)) j += after ? -1 : 1;
    return startsOf(b)[j];
  }

  function insertText(runs, offset, text, marks) {
    const before = sliceRuns(runs, 0, offset), after = sliceRuns(runs, offset);
    const near = marks || before[before.length - 1] || {};
    const run = { t: text };
    for (const m of ['b', 'i']) if (near[m] === 1) run[m] = 1;
    return concatRuns(before, [run], after);
  }

  function hasMark(runs, start, end, mark) {
    const mid = sliceRuns(runs, start, end);
    return mid.length > 0 && mid.every((r) => (mark === 'a' ? Boolean(r.a) : r[mark] === 1));
  }

  function toggleMark(runs, start, end, mark) {
    if (start >= end) return normalize(runs);
    const on = !hasMark(runs, start, end, mark);
    const mid = sliceRuns(runs, start, end).map((r) => {
      const c = { ...r };
      if (on) c[mark] = 1;
      else delete c[mark];
      return c;
    });
    return concatRuns(sliceRuns(runs, 0, start), mid, sliceRuns(runs, end));
  }

  function setLink(runs, start, end, href) {
    if (start >= end) return normalize(runs);
    const ok = validHref(href);
    const mid = sliceRuns(runs, start, end).map((r) => {
      const c = { ...r };
      if (ok) c.a = href;
      else delete c.a;
      return c;
    });
    return concatRuns(sliceRuns(runs, 0, start), mid, sliceRuns(runs, end));
  }

  function linkQuery(text, caret) {
    const before = String(text).slice(0, caret), start = before.lastIndexOf('[[');
    if (start < 0) return null;
    const q = before.slice(start + 2);
    return q.length > 80 || /[\]\n]/.test(q) ? null : { start, q };
  }

  function pageLink(runs, start, end, title, href) {
    const out = concatRuns(sliceRuns(runs, 0, start), [{ t: title, a: href }], [{ t: ' ' }], sliceRuns(runs, end));
    return { runs: out, caret: start + title.length + 1 };
  }

  function ordered(state) {
    const recs = isObj(state) && isObj(state.blocks) ? state.blocks : {};
    return Object.keys(recs).filter((id) => isObj(recs[id]) && typeof recs[id].at === 'string')
      .map((id) => ({ ...recs[id], id, ...(isObj(recs[id].poll) ? { type: 'poll' } : {}) }))
      .sort((a, b) => (a.at < b.at ? -1 : a.at > b.at ? 1 : a.id < b.id ? -1 : a.id > b.id ? 1 : 0));
  }

  function placeOps(blocks, index, data, id, keys) {
    const a = index > 0 ? blocks[index - 1].at : '', b = index < blocks.length ? blocks[index].at : '';
    try {
      return [{ op: 'set', coll: 'blocks', id, data: { ...data, at: keys.keyBetween(a, b) } }];
    } catch (_) {
      const ks = keys.rekey(blocks.length + 1), ops = [];
      blocks.forEach((blk, j) => ops.push({ op: 'patch', coll: 'blocks', id: blk.id, fields: { at: ks[j >= index ? j + 1 : j] } }));
      ops.push({ op: 'set', coll: 'blocks', id, data: { ...data, at: ks[index] } });
      return ops;
    }
  }

  function blockData(type, runs, extra = {}) {
    const d = { type, ...extra };
    const r = normalize(runs);
    if (isText(type) && r.length) d.runs = r;
    if (type === 'heading' && !(d.level >= 1 && d.level <= 3)) d.level = 1;
    return d;
  }

  const FACTS = ['who', 'due', 'status', 'newer'];
  const isDecision = (b) => b.type === 'quote' && b.tone === 'decision';
  const hasFacts = (b) => FACTS.some((k) => b[k]);
  function retype(blk, type, extra = {}) {
    const { runs: _, ...fields } = blockData(type, [], extra);
    const next = isDecision({ type, ...extra });
    if (isDecision(blk) !== next || (!next && (blk.status || blk.newer))) for (const k of FACTS) if (blk[k] != null) fields[k] = null;
    for (const k of ['level', 'checked', 'tone', 'lang', 'fold']) if (blk[k] !== undefined && fields[k] === undefined && !(k === 'fold' && type === 'heading' && blk.type === 'heading')) fields[k] = null;
    return { op: 'patch', coll: 'blocks', id: blk.id, fields };
  }

  function moveOps(blocks, index, id, keys) {
    const ops = placeOps(blocks, index, {}, id, keys), { data } = ops.pop();
    return [...ops, { op: 'patch', coll: 'blocks', id, fields: { at: data.at } }];
  }

  function withBase(ops, state) {
    return ops.map((o) => {
      const rec = isObj(state?.blocks) && Object.hasOwn(state.blocks, o.id) ? state.blocks[o.id] : null;
      if (o.coll !== 'blocks' || o.base || (o.op !== 'patch' && o.op !== 'delete') || !isObj(rec)) return o;
      const fields = o.op === 'delete' ? (rec.type === 'table' ? ['rows'] : isText(rec.type) && !rec.poll ? ['runs'] : [])
        : ['runs', 'rows'].filter((k) => Object.hasOwn(o.fields, k));
      if (!fields.length) return o;
      return { ...o, base: Object.fromEntries(fields.map((k) => [k, k === 'runs' ? normalize(rec.runs) : rowsOf(rec.rows)])) };
    });
  }

  function lostBlocks(ops, atOf) {
    const by = new Map(), place = (id) => atOf(id) || '';
    for (const o of ops) by.set(o.id, [...(by.get(o.id) || []), o]);
    return [...by].sort(([a], [b]) => (place(a) < place(b) ? -1 : place(a) > place(b) ? 1 : 0));
  }
  function backAt(blocks, at, after) {
    const last = blocks.findIndex((b) => b.id === after), i = blocks.findIndex((b, k) => k > last && b.at > at);
    return i < 0 ? blocks.length : i;
  }
  function typedText(ops) {
    const field = Object.hasOwn(ops[0].fields, 'rows') ? 'rows' : 'runs';
    const value = ops.reduce((cur, o) => mergeField(field, o.base[field], o.fields[field], cur), []);
    return (field === 'rows' ? value.some((r) => r.some((c) => c.length)) : value.length) ? { [field]: value } : null;
  }

  function changeEnd(from, to) {
    const a = runsText(from), b = runsText(to);
    let n = 0;
    while (n < a.length && n < b.length && a[a.length - 1 - n] === b[b.length - 1 - n]) n++;
    let p = 0;
    while (p < a.length && p < b.length && a[p] === b[p]) p++;
    return Math.max(p, b.length - n);
  }
  function changeAt(from, to) {
    if (isText(to?.type)) return { offset: changeEnd(from?.runs, to.runs) };
    const a = rowsOf(from?.rows), b = rowsOf(to?.rows);
    for (let i = 0; i < b.length; i++) {
      const j = b[i].findIndex((c, k) => !sameRuns(a[i]?.[k], c));
      if (j >= 0) return { cell: [i, j], offset: changeEnd(a[i]?.[j], b[i][j]) };
    }
    return {};
  }

  const copied = (log) => (log ? { ...log, moves: log.moves.slice() } : null);
  const HISTORY_MAX = 200, TYPING_MS = 1000;
  function createHistory(o) {
    const past = [], future = [];
    const typed = (ops) => (ops.length === 1 && ops[0].op === 'patch' && Object.keys(ops[0].fields).length === 1 && isObj(ops[0].base) ? ops[0] : null);
    const changes = (from, to) => {
      const out = [], text = { runs: normalize, rows: rowsOf };
      for (const id of Object.keys({ ...from.blocks, ...to.blocks })) {
        const a = from.blocks?.[id], b = to.blocks?.[id];
        if (JSON.stringify(a) === JSON.stringify(b)) continue;
        if (!b) out.push({ op: 'delete', coll: 'blocks', id });
        else if (!a) out.push({ op: 'set', coll: 'blocks', id, data: b, base: Object.fromEntries(Object.keys(text).filter((k) => k in b).map((k) => [k, null])) });
        else {
          const keys = Object.keys({ ...a, ...b }).filter((k) => JSON.stringify(a[k]) !== JSON.stringify(b[k]));
          out.push({ op: 'patch', coll: 'blocks', id, fields: Object.fromEntries(keys.map((k) => [k, text[k] ? text[k](b[k]) : b[k] ?? null])) });
        }
      }
      return withBase(out, from);
    };
    const effect = (st, x, log) => {
      const L = window.Live, was = st.blocks || {}, move = x.to ? follow(was, x, log || { moves: [] }).ops?.[0] : null;
      const r = L.applyOps(st, [x], mergeField, mergeField.expand, log);
      if (r.skipped.length) return null;
      if (JSON.stringify(was) === JSON.stringify(r.state.blocks)) return { state: st, ops: [], back: [] };
      return { state: r.state, ops: move ? [move] : changes(st, r.state), back: move ? [undoOp(was, move)] : changes(r.state, st) };
    };
    const inverse = (ops, before) => {
      const f = o.frame?.() || {}, out = [], log = copied(f.log);
      let st = before;
      ops.forEach((x, i) => {
        const e = x.coll === 'blocks' && effect(st, x, log);
        if (!e) return;
        out.unshift(...e.back.map((b) => ({ ...b, seen: f.seq, own: f.own + i + 1 })));
        st = e.state;
      });
      return out;
    };
    function record(ops, before) {
      const back = inverse(ops, before);
      if (!back.length) return;
      const last = past[past.length - 1], now = o.now(), x = typed(back), y = last?.ops && typed(last.ops);
      future.length = 0;
      const field = x && Object.keys(x.fields)[0];
      if (y && x && y.id === x.id && now - last.t < TYPING_MS && y.base[field] && JSON.stringify(y.base[field]) === JSON.stringify(x.fields[field])) {
        last.ops = [{ ...x, fields: y.fields }];
        last.t = now;
        return;
      }
      keep({ ops: back, t: now });
    }
    function keep(entry) {
      past.push(entry);
      if (past.length > HISTORY_MAX) past.shift();
    }
    const before = (was, now) => {
      const list = ordered(was), i = list.findIndex((b) => !now.blocks?.[b.id]), b = i < 0 ? null : list.slice(0, i).findLast((x) => isText(x.type) && now.blocks[x.id]) || ordered(now).find((x) => isText(x.type));
      return b ? { id: b.id, offset: i && lengthOf(b.runs) } : null;
    };
    function step(from, to) {
      if (!from.length) return false;
      const entry = from.pop();
      if (entry.change) return turn(entry.change, to);
      const state = o.state(), f = o.frame?.() || {}, ops = [], back = [], all = copied(f.log);
      let next = state, gone = true;
      for (const x of entry.ops) {
        const e = effect(next, x, all);
        if (!e) continue;
        gone = false;
        ops.push(...e.ops.map(({ seen, own, ...op }) => ({ ...op, undo: 1 })));
        back.unshift(...e.back.map((b) => ({ ...b, seen: f.seq, own: f.own + ops.length })));
        next = e.state;
      }
      if (gone) {
        o.failed?.();
        return false;
      }
      if (!ops.length) return true;
      to.push({ ops: back, t: -Infinity });
      const at = Object.keys(next.blocks || {}).filter((id) => JSON.stringify(state.blocks?.[id]) !== JSON.stringify(next.blocks[id]));
      const id = ops.flatMap((x) => (x.to ? [x.id, x.to] : [x.id])).filter((k) => at.includes(k)).pop() ?? at.pop();
      o.apply(ops, id ? { id, ...changeAt(state.blocks?.[id], next.blocks[id]) } : before(state, next));
      return true;
    }
    function turn(change, to) {
      const { ops, back } = change.turn();
      if (ops.length) to.push({ change: back }), o.apply(ops);
      return ops.length > 0;
    }
    return {
      record,
      add(change) {
        future.length = 0;
        keep({ change });
      },
      drop(change) {
        for (const list of [past, future]) {
          const i = list.findIndex((e) => e.change === change);
          if (i >= 0) list.splice(i, 1);
        }
      },
      get top() { return past.at(-1)?.change || null; },
      undo: () => step(past, future),
      redo: () => step(future, past),
      clear() { past.length = future.length = 0; },
    };
  }

  function splitOps(blocks, i, type, runs, offset, to, keys) {
    const ops = placeOps(blocks, i + 1, blockData(type, []), to, keys), { data } = ops.pop();
    return [...ops, { op: 'split', coll: 'blocks', id: blocks[i].id, to, data, offset: points(sliceRuns(runs, 0, offset)), base: { runs } }];
  }

  function split(blocks, id, offset, newId, keys) {
    const i = blocks.findIndex((b) => b.id === id);
    if (i < 0) return null;
    const blk = blocks[i], runs = normalize(blk.runs);
    if (LISTS.has(blk.type) && runs.length === 0) return { ops: [retype(blk, 'paragraph')], focus: { id, offset: 0 } };
    const type = LISTS.has(blk.type) ? blk.type : 'paragraph';
    return { ops: splitOps(blocks, i, type, runs, offset, newId, keys), focus: { id: newId, offset: 0 } };
  }

  function merge(blocks, id) {
    const i = blocks.findIndex((b) => b.id === id);
    if (i < 0) return null;
    const blk = blocks[i];
    const prev = blocks[i - 1];
    if (prev && isText(blk.type) && hasFacts(blk) && isText(prev.type) && !hasFacts(prev) && !lengthOf(prev.runs)) {
      const back = blk.type === 'paragraph' && prev.type === 'check' ? [retype(blk, 'check')] : [];
      return { ops: [{ op: 'delete', coll: 'blocks', id: prev.id }, ...back], focus: { id, offset: 0 } };
    }
    if (blk.type !== 'paragraph' && isText(blk.type)) return { ops: [retype(blk, 'paragraph')], focus: { id, offset: 0 } };
    if (!prev || prev.type === 'poll') return null;
    if (!isText(prev.type)) return { ops: [{ op: 'delete', coll: 'blocks', id: prev.id }], focus: { id, offset: 0 } };
    const len = lengthOf(prev.runs);
    return {
      ops: [{ op: 'join', coll: 'blocks', id, to: prev.id, ...(glues(prev.runs, blk.runs) ? {} : { apart: 1 }) }],
      focus: { id: prev.id, offset: len },
    };
  }

  const SHORTCUTS = [
    [/^### /, 'heading', { level: 3 }], [/^## /, 'heading', { level: 2 }], [/^# /, 'heading', { level: 1 }],
    [/^\[[xX]\] /, 'check', { checked: 1 }], [/^\[ ?\] /, 'check', {}], [/^[-*] /, 'bullet', {}],
    [/^1[.)] /, 'number', {}], [/^> /, 'quote', {}], [/^```/, 'code', {}],
  ];
  function shortcut(blk) {
    if (!blk || blk.type !== 'paragraph') return null;
    const text = runsText(blk.runs);
    for (const [re, type, extra] of SHORTCUTS) {
      const m = re.exec(text);
      if (!m) continue;
      const op = retype(blk, type, extra);
      return { ...op, fields: { ...op.fields, runs: sliceRuns(blk.runs, m[0].length) } };
    }
    return null;
  }

  function pasteOps(blocks, id, start, end, text, newId, keys) {
    const i = blocks.findIndex((b) => b.id === id);
    if (i < 0) return null;
    const blk = blocks[i], runs = normalize(blk.runs);
    const clean = String(text).replace(/\r\n?/g, '\n').replace(/[\u0000-\u0008\u000b\u000c\u000e-\u001f]/g, '');
    const before = sliceRuns(runs, 0, start), after = sliceRuns(runs, end);
    const lines = blk.type === 'code' ? [clean] : clean.split('\n');
    if (lines.length === 1) {
      const next = insertText(concatRuns(before, after), start, lines[0]);
      return { ops: [{ op: 'patch', coll: 'blocks', id, fields: { runs: next } }], focus: { id, offset: start + lines[0].length } };
    }
    const type = LISTS.has(blk.type) ? blk.type : 'paragraph', last = newId(), tail = lines[lines.length - 1], whole = concatRuns(before, after);
    const put = (to, from, next) => ({ op: 'patch', coll: 'blocks', id: to, fields: { runs: next }, base: { runs: from } });
    const ops = end > start ? [put(id, runs, whole)] : [], placed = splitOps(blocks, i, type, whole, start, last, keys);
    ops.push(...placed);
    if (lines[0]) ops.push(put(id, before, concatRuns(before, [{ t: lines[0] }])));
    let list = applyKeys(blocks, placed.slice(0, -1));
    list.splice(i + 1, 0, { ...placed[placed.length - 1].data, id: last });
    lines.slice(1, -1).forEach((line, k) => {
      const nid = newId(), more = placeOps(list, i + 1 + k, blockData(type, line ? [{ t: line }] : []), nid, keys);
      ops.push(...more);
      list = applyKeys(list, more);
      list.splice(i + 1 + k, 0, { ...more[more.length - 1].data, id: nid });
    });
    if (tail) ops.push(put(last, after, concatRuns([{ t: tail }], after)));
    return { ops, focus: { id: last, offset: tail.length } };
  }

  function applyKeys(list, ops) {
    const keyOf = new Map(ops.filter((o) => o.op === 'patch').map((o) => [o.id, o.fields.at]));
    return list.map((b) => (keyOf.has(b.id) ? { ...b, at: keyOf.get(b.id) } : b));
  }

  function domToRuns(node) {
    const out = [];
    const walk = (n, marks) => {
      if (n.nodeType === 3) {
        if (n.nodeValue) out.push({ t: n.nodeValue, ...marks });
        return;
      }
      if (n.nodeType !== 1) return;
      const tag = String(n.nodeName).toUpperCase();
      if (tag === 'SCRIPT' || tag === 'STYLE' || (n.getAttribute && n.getAttribute('data-skip') !== null)) return;
      if (tag === 'BR') return void out.push({ t: '\n', ...marks });
      const m = { ...marks };
      if (tag === 'B' || tag === 'STRONG') m.b = 1;
      if (tag === 'I' || tag === 'EM') m.i = 1;
      if (tag === 'CODE') m.c = 1;
      if (tag === 'A') {
        const h = n.getAttribute ? n.getAttribute('href') : '';
        if (validHref(h)) m.a = h;
      }
      if ((tag === 'INS' || tag === 'DEL') && n.getAttribute) Object.assign(m, { s: n.getAttribute('data-s'), k: n.getAttribute('data-k') });
      if ((tag === 'DIV' || tag === 'P') && out.length && !out[out.length - 1].t.endsWith('\n')) out.push({ t: '\n' });
      for (const c of Array.from(n.childNodes || [])) walk(c, m);
    };
    for (const c of Array.from(node.childNodes || [])) walk(c, {});
    return normalize(out);
  }

  function changedIds(prev, next, focusId) {
    const p = isObj(prev?.blocks) ? prev.blocks : {}, n = isObj(next?.blocks) ? next.blocks : {};
    const ids = new Set([...Object.keys(p), ...Object.keys(n)]), out = [];
    for (const id of ids) if (id !== focusId && JSON.stringify(p[id]) !== JSON.stringify(n[id])) out.push(id);
    return out;
  }

  function createSession(o) {
    const pending = new Map(), timers = new Map();
    let composing = false;
    const same = (a, b) => JSON.stringify(normalize(a)) === JSON.stringify(normalize(b));
    function take(id) {
      const p = pending.get(id);
      o.clearTimeout(timers.get(id));
      timers.delete(id);
      pending.delete(id);
      return p;
    }
    function flush(id) {
      const ids = id ? [id] : [...pending.keys()];
      for (const k of ids) {
        if (!pending.has(k)) continue;
        const { runs, base } = take(k);
        o.send([{ op: 'patch', coll: 'blocks', id: k, fields: { runs }, base: { runs: base } }]);
      }
    }
    function input(id, isComposing, forward) {
      if (composing || isComposing) return false;
      const open = pending.get(id), was = open ? open.runs : o.current(id), sg = o.suggest?.();
      let runs = normalize(o.read(id));
      if (sg) {
        const r = suggestEdit(was, runsText(runs), { ...sg, forward });
        runs = r.runs;
        o.repaint(id, runs, r.caret);
      }
      if (same(runs, was)) return false;
      pending.set(id, { runs, base: open ? open.base : normalize(was) });
      o.clearTimeout(timers.get(id));
      timers.set(id, o.setTimeout(() => flush(id), o.delay ?? 300));
      return true;
    }
    return {
      input, flush, take,
      compositionStart() { composing = true; },
      compositionEnd(id) { composing = false; return id ? input(id, false) : false; },
      get composing() { return composing; },
      pendingRuns: (id) => pending.get(id)?.runs,
      blocksKey: (e) => !(composing || e.isComposing || e.keyCode === 229),
    };
  }

  const unmark = (r) => {
    const { s: _s, k: _k, u: _u, n: _n, w: _w, ...rest } = r;
    return rest;
  };
  function settle(runs, sid, keep) {
    const hit = (r) => r.s && (sid == null || r.s === sid);
    return normalize(normalize(runs).flatMap((r) => (!hit(r) ? [r] : r.k === keep ? [unmark(r)] : [])));
  }
  const accept = (runs, sid) => settle(runs, sid, '+');
  const reject = (runs, sid) => settle(runs, sid, '-');
  const baseRuns = (runs) => reject(runs);

  function suggestEdit(runs, text, o) {
    const old = normalize(runs), full = old.map((r) => r.t).join(''), next = String(text);
    const mine = (r) => Boolean(r.s) && (r.u == null || r.u === o.uid);
    let p = 0;
    while (p < full.length && p < next.length && full[p] === next[p]) p++;
    let e = 0;
    while (e < full.length - p && e < next.length - p && full[full.length - 1 - e] === next[next.length - 1 - e]) e++;
    const end = full.length - e, typed = next.slice(p, next.length - e);
    const kept = sliceRuns(old, p, end).flatMap((r) => {
      if (r.s && r.k === '+' && mine(r)) return [];
      return r.s ? [r] : [{ ...r, s: o.sid, k: '-' }];
    });
    const before = sliceRuns(old, 0, p), after = sliceRuns(old, end), near = before[before.length - 1] || after[0] || {};
    const ins = typed ? [{ t: typed, ...(near.b === 1 ? { b: 1 } : {}), ...(near.i === 1 ? { i: 1 } : {}), s: o.sid, k: '+' }] : [];
    const parts = [...before, ...kept, ...ins, ...after];
    parts.forEach((r, i) => {
      if (r.s !== o.sid) return;
      const n = [parts[i - 1], parts[i + 1]].find((x) => x && x.s !== o.sid && x.k === r.k && mine(x));
      if (n) parts[i] = { ...r, s: n.s };
    });
    const keptLen = kept.reduce((a, r) => a + r.t.length, 0);
    const caret = typed ? p + keptLen + typed.length : o.forward ? p + keptLen : p;
    return { runs: normalize(parts), caret };
  }

  function suggestions(blocks) {
    const out = [], at = new Map();
    for (const b of blocks) {
      for (const r of normalize(b.runs)) {
        if (!r.s) continue;
        if (!at.has(r.s)) {
          at.set(r.s, out.length);
          out.push({ id: r.s, block: b.id, inserted: '', deleted: '', by: str(r.n), uid: r.u ?? null, at: r.w ?? null });
        }
        const x = out[at.get(r.s)];
        if (r.k === '+') x.inserted += r.t;
        else x.deleted += r.t;
      }
    }
    return out.map((x) => ({ ...x, kind: !x.inserted ? 'delete' : !x.deleted ? 'insert' : 'replace' }));
  }
  function settleOps(blocks, sid, ok) {
    return blocks.flatMap((b) => {
      let runs = normalize(b.runs);
      return [...new Set(runs.flatMap((r) => (r.s && (sid == null || r.s === sid) ? [r.s] : [])))].map((s) => {
        const base = runs;
        runs = (ok ? accept : reject)(runs, s);
        return { op: 'patch', coll: 'blocks', id: b.id, fields: { runs }, base: { runs: base }, settles: s };
      });
    });
  }
  const tocItems = (blocks) => blocks.filter((b) => b.type === 'heading')
    .map((b) => ({ id: b.id, level: Math.max(1, Math.min(3, b.level || 1)), text: runsText(baseRuns(b.runs)) }));

  function foldsOver(blocks) {
    const open = [];
    return new Map(blocks.map((b) => {
      if (b.type === 'heading') while (open.length && open.at(-1).level >= b.level) open.pop();
      const over = open.map((x) => x.id);
      if (b.type === 'heading' && b.fold) open.push(b);
      return [b.id, over];
    }));
  }

  function runView(r) {
    if (!r?.s) return null;
    const when = Number.isInteger(r.w) ? ' · ' + new Date(r.w * 1000).toLocaleString('vi-VN') : '';
    return { tag: r.k === '+' ? 'ins' : 'del', label: loc(`{0} đề xuất {1}{2}`, str(r.n) || loc('Ai đó'), r.k === '+' ? loc('thêm') : loc('xoá'), when) };
  }

  const esc = (s) => String(s).replace(/[\\*_`[\]]/g, (c) => '\\' + c);
  const codeSpan = (s) => (s.includes('`') ? '`` ' + s + ' ``' : '`' + s + '`');
  function inlineMd(runs) {
    let out = '', b = false, i = false;
    for (const r of baseRuns(runs)) {
      const rb = r.b === 1, ri = r.i === 1;
      if (i && !ri) out += '*', i = false;
      if (b && !rb) out += '**', b = false;
      if (rb && !b) out += '**', b = true;
      if (ri && !i) out += '*', i = true;
      let body = r.c === 1 ? codeSpan(r.t) : esc(r.t);
      if (r.a) body = '[' + body + '](' + r.a + ')';
      out += body;
    }
    return out + (i ? '*' : '') + (b ? '**' : '');
  }
  function tableMd(rows) {
    const cols = Math.max(0, ...rows.map((r) => (Array.isArray(r) ? r.length : 0)));
    const line = (cells) => '| ' + cells.join(' | ') + ' |';
    const out = [];
    rows.forEach((r, k) => {
      out.push(line(Array.from({ length: cols }, (_, j) => inlineMd(Array.isArray(r) ? r[j] : []).replace(/\|/g, '\\|').replace(/\n/g, ' '))));
      if (k === 0) out.push(line(Array(cols).fill('---')));
    });
    return out.join('\n');
  }
  const CALLOUT = { note: 'NOTE', tip: 'TIP', warning: 'WARNING', danger: 'CAUTION', decision: 'DECISION' };
  function headingMd(b, text) {
    const plain = text.replace(/<!-- fold:(open|closed) -->[\s\u0085]*$/, '\\$&');
    return '#'.repeat(Math.max(1, Math.min(3, b.level || 1))) + ' ' + (b.fold ? `${plain.replace(/\n/g, ' ')} <!-- fold:${b.fold} -->`.trimStart() : plain);
  }
  const BLANK = String.raw`\s\p{Z}\u0085\u200B-\u200D\u2060`, STOP = '@()（）,;，；、', LEADS = String.raw`*_~+#>\-`;
  const BLANK_CH = new RegExp(`[${BLANK}]`, 'u'), LEAD_CH = new RegExp(`[${BLANK}${LEADS}]`, 'u');
  const FACT = new RegExp(String.raw`^(?:@+[^${BLANK}${STOP}][^()（）]*|[^${BLANK}${STOP}\\${LEADS}][^${BLANK}${STOP}]*@[^${BLANK}${STOP}]+|\d{4}-\d\d-\d\d|proposed|decided|replaced(?: by [^${BLANK}]+)?)$`, 'iu');
  function cutEnds(s, start, end = start) {
    let i = 0, j = s.length;
    while (i < j && start?.test(s[i])) i++;
    while (j > i && end?.test(s[j - 1])) j--;
    return s.slice(i, j);
  }
  function escapeFacts(text) {
    const words = cutEnds(text, LEAD_CH, null), line = cutEnds(words.split('\n', 1)[0], null, LEAD_CH), closed = /[)）]$/.test(line);
    const parts = (closed ? line.slice(0, -1) : line).split(/[,;，；、]/).slice(0, closed ? 1 : undefined);
    return /^[(（]/.test(words) || parts.every((p) => FACT.test(cutEnds(p, BLANK_CH))) ? text.slice(0, text.length - words.length) + '\\' + words : text;
  }
  function decisionMd(b, text, people) {
    const [page, block] = str(b.newer).split('#'), plain = escapeFacts(text);
    const facts = [b.who && '@' + taskToken(b.who, people), b.due, b.status, block && `replaced by ${page && '/a/' + page}#block=${block}`].filter(Boolean);
    return facts.length ? `(${facts.join(', ')})${plain && '\n' + plain}` : plain;
  }
  const quoteMd = (b, text) => '> ' + (CALLOUT[b.tone] ? `[!${CALLOUT[b.tone]}]${text && '\n' + text}` : text).replace(/\n/g, '\n> ');
  function codeMd(b) {
    const code = runsText(baseRuns(b.runs)), runs = code.match(/`+/g) || [];
    const fence = '`'.repeat(runs.reduce((n, r) => Math.max(n, r.length + 1), 3));
    return fence + str(b.lang) + '\n' + code + '\n' + fence;
  }
  function taskToken(who, people) {
    const token = str(people.find((p) => p.id === who)?.token).replace(/^@/, '');
    return token && !/[(), ~]/.test(token) ? token : '~' + who;
  }
  function checkMd(b, text, people) {
    const plain = text.replace(/\(@[^()]*\)[\t\n\f\r \p{Z}\u0085]*$/u, '\\$&');
    if (!b.who && !b.due) return plain;
    return `${plain.replace(/\n/g, ' ')} (@${b.who ? taskToken(b.who, people) : ''}${b.due ? ', ' + b.due : ''})`.replace(/^ +/, '');
  }
  function pollMd(p) {
    const at = p.close > 0 ? 'closes=' + new Date(p.close * 1000).toISOString().replace('.000Z', 'Z') : '';
    const head = ['[!POLL', p.multi === 1 && 'multiple', p.anon === 1 && 'anonymous', p.show && 'results=' + p.show, p.public === 1 && 'public', at].filter(Boolean).join(' ') + ']';
    return [head, esc(str(p.q)).replace(/^[-+]/, '\\$&'), ...(Array.isArray(p.choices) ? p.choices : []).map((c) => '- ' + esc(str(c.t)))].map((l) => '> ' + l).join('\n');
  }
  function blockMd(b, n, people) {
    if (isObj(b.poll)) return pollMd(b.poll);
    const text = inlineMd(b.runs);
    switch (b.type) {
      case 'heading': return headingMd(b, text);
      case 'bullet': return '- ' + text;
      case 'number': return n + '. ' + text;
      case 'check': return (b.checked === 1 ? '- [x] ' : '- [ ] ') + checkMd(b, text, people);
      case 'quote': return quoteMd(b, isDecision(b) ? decisionMd(b, text, people) : text);
      case 'code': return codeMd(b);
      case 'table': return tableMd(Array.isArray(b.rows) ? b.rows : []);
      case 'image': return '![' + esc(str(b.alt)) + '](' + str(b.src) + ')';
      case 'divider': return '---';
      case 'embed': if (b.block === '') return loc('Không hiển thị được khối dùng chung này.');
        return b.block ? loc('[Khối dùng chung](/a/') + str(b.page) + '#block=' + str(b.block) + ')' : loc('[Trang nhúng](/a/') + str(b.page) + ')';
      case 'toc': return '[TOC]';
    }
    if (/^[#>\-+|]/.test(text)) return '\\' + text;
    return text.replace(/^(\d+)([.)])/, '$1\\$2');
  }
  function toMarkdown(blocks, people = []) {
    let out = '', n = 0;
    blocks.forEach((b, k) => {
      const prev = k > 0 ? blocks[k - 1].type : '';
      if (k > 0) out += prev === b.type && LISTS.has(prev) ? '\n' : '\n\n';
      n = prev === 'number' ? n + 1 : 1;
      out += blockMd(b, n, people);
    });
    return out ? out + '\n' : '';
  }

  function aiInput(blocks, ids) {
    const want = new Set(ids);
    return blocks.filter((b) => want.has(b.id) && isText(b.type)).map((b) => runsText(b.runs)).join('\n\n');
  }

  function withPlaced(list, ops) {
    const out = list.map((b) => ({ ...b }));
    for (const o of ops) {
      if (o.op === 'set') out.push({ ...o.data, id: o.id });
      else Object.assign(out.find((b) => b.id === o.id) || {}, o.fields);
    }
    return out.sort((a, b) => (a.at < b.at ? -1 : a.at > b.at ? 1 : a.id < b.id ? -1 : a.id > b.id ? 1 : 0));
  }

  function aiOps(blocks, ids, mode, text, newId, keys) {
    const want = new Set(ids);
    const sel = blocks.filter((b) => want.has(b.id) && isText(b.type));
    const clean = String(text).replace(/\r\n?/g, '\n').replace(/[\u0000-\u0008\u000b\u000c\u000e-\u001f]/g, '').trim();
    if (!sel.length || !clean) return [];
    const first = sel[0], keep = mode !== 'continue';
    const parts = keep && first.type === 'code' ? [clean] : clean.split(/\n+/).map((s) => s.trim()).filter(Boolean);
    const ops = [];
    let list = blocks, anchor = sel[sel.length - 1], type = 'paragraph';
    if (keep) {
      ops.push({ op: 'patch', coll: 'blocks', id: first.id, fields: { runs: [{ t: parts.shift() }] } });
      const drop = new Set(sel.slice(1).map((b) => b.id));
      for (const id of drop) ops.push({ op: 'delete', coll: 'blocks', id });
      list = blocks.filter((b) => !drop.has(b.id));
      anchor = first;
      type = LISTS.has(first.type) ? first.type : 'paragraph';
    }
    let at = list.findIndex((b) => b.id === anchor.id) + 1;
    for (const p of parts) {
      const placed = placeOps(list, at++, blockData(type, [{ t: p }]), newId(), keys);
      ops.push(...placed);
      list = withPlaced(list, placed);
    }
    return ops;
  }

  window.DocEdit = {
    aiInput, aiOps,
    isText, validHref, normalize, runsText, lengthOf, sliceRuns, concatRuns, insertText, hasMark, toggleMark, setLink,
    mergeRuns, mergeCost, mergeRows, mergeField, splitRuns, restoreRuns, matchTable, keptSpans, movedOffset, carried, heldBack, around, follow, sameRuns, withBase, typedText, moveOps, createHistory,
    accept, reject, baseRuns, suggestEdit, runView, suggestions, settleOps, tocItems, foldsOver,
    linkQuery, pageLink, ordered, placeOps, lostBlocks, backAt, blockData, retype, isDecision, hasFacts, split, merge, shortcut, pasteOps, domToRuns, changedIds, createSession, toMarkdown,
  };
})();
