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
      .map((id) => ({ ...recs[id], id }))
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

  function retype(blk, type, extra = {}) {
    const d = blockData(type, blk.runs, extra);
    return { op: 'set', coll: 'blocks', id: blk.id, data: { ...d, at: blk.at } };
  }

  function split(blocks, id, offset, newId, keys) {
    const i = blocks.findIndex((b) => b.id === id);
    if (i < 0) return null;
    const blk = blocks[i], runs = normalize(blk.runs);
    if (LISTS.has(blk.type) && runs.length === 0) return { ops: [retype(blk, 'paragraph')], focus: { id, offset: 0 } };
    const type = LISTS.has(blk.type) ? blk.type : 'paragraph';
    const head = sliceRuns(runs, 0, offset), tail = sliceRuns(runs, offset);
    const ops = [{ op: 'patch', coll: 'blocks', id, fields: { runs: head } }];
    ops.push(...placeOps(blocks, i + 1, blockData(type, tail), newId, keys));
    return { ops, focus: { id: newId, offset: 0 } };
  }

  function merge(blocks, id) {
    const i = blocks.findIndex((b) => b.id === id);
    if (i < 0) return null;
    const blk = blocks[i];
    if (blk.type !== 'paragraph' && isText(blk.type)) return { ops: [retype(blk, 'paragraph')], focus: { id, offset: 0 } };
    const prev = blocks[i - 1];
    if (!prev) return null;
    if (!isText(prev.type)) return { ops: [{ op: 'delete', coll: 'blocks', id: prev.id }], focus: { id, offset: 0 } };
    const len = lengthOf(prev.runs);
    return {
      ops: [{ op: 'patch', coll: 'blocks', id: prev.id, fields: { runs: concatRuns(normalize(prev.runs), normalize(blk.runs)) } },
        { op: 'delete', coll: 'blocks', id }],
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
      if (m) return { op: 'set', coll: 'blocks', id: blk.id, data: { ...blockData(type, sliceRuns(blk.runs, m[0].length), extra), at: blk.at } };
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
    const ops = [{ op: 'patch', coll: 'blocks', id, fields: { runs: concatRuns(before, lines[0] ? [{ t: lines[0] }] : []) } }];
    const type = LISTS.has(blk.type) ? blk.type : 'paragraph';
    let list = blocks.slice(), at = i, last = id;
    lines.slice(1).forEach((line, k) => {
      const nid = newId(), isLast = k === lines.length - 2;
      const r = concatRuns(line ? [{ t: line }] : [], isLast ? after : []);
      const placed = placeOps(list, at + 1, blockData(type, r), nid, keys);
      ops.push(...placed);
      const made = placed[placed.length - 1].data;
      list = applyKeys(list, placed);
      list.splice(at + 1, 0, { ...made, id: nid });
      at++;
      last = nid;
    });
    return { ops, focus: { id: last, offset: lines[lines.length - 1].length } };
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
    function flush(id) {
      const ids = id ? [id] : [...pending.keys()];
      for (const k of ids) {
        if (!pending.has(k)) continue;
        o.clearTimeout(timers.get(k));
        timers.delete(k);
        const runs = pending.get(k);
        pending.delete(k);
        o.send([{ op: 'patch', coll: 'blocks', id: k, fields: { runs } }]);
      }
    }
    function input(id, isComposing, forward) {
      if (composing || isComposing) return false;
      const was = pending.has(id) ? pending.get(id) : o.current(id), sg = o.suggest?.();
      let runs = normalize(o.read(id));
      if (sg) {
        const r = suggestEdit(was, runsText(runs), { ...sg, forward });
        runs = r.runs;
        o.repaint(id, runs, r.caret);
      }
      if (same(runs, was)) return false;
      pending.set(id, runs);
      o.clearTimeout(timers.get(id));
      timers.set(id, o.setTimeout(() => flush(id), o.delay ?? 300));
      return true;
    }
    return {
      input, flush,
      compositionStart() { composing = true; },
      compositionEnd(id) { composing = false; return id ? input(id, false) : false; },
      get composing() { return composing; },
      pendingRuns: (id) => pending.get(id),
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
    return blocks.filter((b) => normalize(b.runs).some((r) => r.s && (sid == null || r.s === sid)))
      .map((b) => ({ op: 'patch', coll: 'blocks', id: b.id, fields: { runs: (ok ? accept : reject)(b.runs, sid) } }));
  }
  const tocItems = (blocks) => blocks.filter((b) => b.type === 'heading')
    .map((b) => ({ id: b.id, level: Math.max(1, Math.min(3, b.level || 1)), text: runsText(baseRuns(b.runs)) }));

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
  function blockMd(b, n) {
    const text = inlineMd(b.runs);
    switch (b.type) {
      case 'heading': return '#'.repeat(Math.max(1, Math.min(3, b.level || 1))) + ' ' + text;
      case 'bullet': return '- ' + text;
      case 'number': return n + '. ' + text;
      case 'check': return (b.checked === 1 ? '- [x] ' : '- [ ] ') + text;
      case 'quote': return '> ' + text.replace(/\n/g, '\n> ');
      case 'code': return '```\n' + runsText(baseRuns(b.runs)) + '\n```';
      case 'table': return tableMd(Array.isArray(b.rows) ? b.rows : []);
      case 'image': return '![' + esc(str(b.alt)) + '](' + str(b.src) + ')';
      case 'divider': return '---';
      case 'embed': return loc('[Trang nhúng](/a/') + str(b.page) + ')';
      case 'toc': return '[TOC]';
    }
    if (/^[#>\-+|]/.test(text)) return '\\' + text;
    return text.replace(/^(\d+)([.)])/, '$1\\$2');
  }
  function toMarkdown(blocks) {
    let out = '', n = 0;
    blocks.forEach((b, k) => {
      const prev = k > 0 ? blocks[k - 1].type : '';
      if (k > 0) out += prev === b.type && LISTS.has(prev) ? '\n' : '\n\n';
      n = prev === 'number' ? n + 1 : 1;
      out += blockMd(b, n);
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
    accept, reject, baseRuns, suggestEdit, runView, suggestions, settleOps, tocItems,
    linkQuery, pageLink, ordered, placeOps, blockData, retype, split, merge, shortcut, pasteOps, domToRuns, changedIds, createSession, toMarkdown,
  };
})();
