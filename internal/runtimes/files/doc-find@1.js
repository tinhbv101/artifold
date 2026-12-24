(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const D = window.DocEdit, T = window.TextFind;
  const STEP_WORDS = 300, STEP_COST = 40000;
  const MAX_TEXT = 20000, MAX_RUNS = 2000, MAX_BYTES = 250000;
  const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);
  const rowsOf = (v) => (Array.isArray(v) ? v.map((r) => (Array.isArray(r) ? r : [])) : []);
  const widthOf = (rows) => Math.max(0, ...rows.map((r) => r.length));
  const shapeOf = (rows) => `${rows.length}x${widthOf(rows)}`;
  const overlaps = (from, to, start, end) => from < end && to > start;

  function cutter(runs) {
    const ends = [];
    for (const r of runs) ends.push((ends.at(-1) || 0) + r.t.length);
    return (start, end) => {
      let lo = 0, hi = runs.length;
      while (lo < hi) {
        const mid = (lo + hi) >> 1;
        if (ends[mid] > start) hi = mid;
        else lo = mid + 1;
      }
      const out = [];
      for (let at = lo ? ends[lo - 1] : 0; lo < runs.length && at < end; at = ends[lo++]) out.push({ ...runs[lo], t: runs[lo].t.slice(Math.max(0, start - at), end - at) });
      return start < end ? out : [];
    };
  }
  function unit(key, id, runs0, more) {
    const runs = D.normalize(runs0), struck = (r) => r.k === '-';
    return { key, id, runs, raw: runs.map((r) => r.t).join(''), text: runs.map((r) => (struck(r) ? '\0'.repeat(r.t.length) : r.t)).join(''), ...more };
  }
  function* unitsOf(b) {
    if (D.isText(b.type)) yield unit(b.id, b.id, b.runs, { type: b.type });
    if (b.type !== 'table') return;
    const rows = rowsOf(b.rows), shape = shapeOf(rows);
    for (const [i, r] of rows.entries()) for (const [j, c] of r.entries()) if (c?.length) yield unit(`${b.id} ${i} ${j}`, b.id, c, { cell: [i, j], shape });
  }
  function pending(u, start, end) {
    let at = 0;
    return (u.runs || []).some((r) => {
      const from = at;
      at += r.t.length;
      return Boolean(r.s) && overlaps(from, at, start, end);
    });
  }

  const cellAt = (p) => (p.cell ? p.cell.join(' ') : '');
  const inOrder = (a, b) => (a.cell ? a.cell[0] - b.cell[0] || a.cell[1] - b.cell[1] : 0) || a.start - b.start;
  function grouped(list, keyOf) {
    const by = new Map();
    for (const x of list) {
      if (!by.has(keyOf(x))) by.set(keyOf(x), []);
      by.get(keyOf(x)).push(x);
    }
    return by;
  }
  function put(rec, places) {
    const table = rec.type === 'table', rows = table ? rowsOf(rec.rows).map((r) => r.slice()) : null, back = [], by = grouped(places, cellAt);
    let runs = null;
    for (const list of by.values()) {
      const { cell } = list[0], was = D.normalize(cell ? rows[cell[0]][cell[1]] : rec.runs), cut = cutter(was), parts = [];
      let at = 0, shift = 0;
      for (const p of list) {
        const size = D.lengthOf(p.runs);
        parts.push(...cut(at, p.start), ...p.runs);
        back.push({ cell, start: p.start + shift, end: p.start + shift + size, runs: cut(p.start, p.end) });
        shift += size - (p.end - p.start);
        at = p.end;
      }
      const next = D.concatRuns(parts, cut(at, Infinity));
      if (cell) rows[cell[0]][cell[1]] = next;
      else runs = next;
    }
    return { field: table ? 'rows' : 'runs', value: table ? rows : runs, back };
  }
  const wordsIn = (runs) => (D.runsText(runs).match(/[\p{L}\p{N}_]+|[^\p{L}\p{N}_]/gu) || []).length;
  function stepsOf(id, rec, places) {
    const { field, value } = put(rec, []), steps = [], runsAt = (v, cell) => (cell ? v[cell[0]][cell[1]] : v);
    const cost = (a, b, list) => [...grouped(list, cellAt).values()].reduce((sum, [{ cell }]) => sum + D.mergeCost(runsAt(a, cell), runsAt(b, cell)), 0);
    let was = field === 'rows' ? value : D.normalize(rec.runs), most = Infinity;
    for (let from = 0, n; from < places.length; from += n) {
      let words = 0;
      for (n = 0; from + n < places.length && n < most && (!n || words < STEP_WORDS); n++) words += wordsIn(places[from + n].runs) + wordsIn(places[from + n].old);
      let next = put(rec, places.slice(0, from + n)).value;
      while (n > 1 && cost(was, next, places.slice(from, from + n)) > STEP_COST) {
        most = n = Math.ceil(n / 2);
        next = put(rec, places.slice(0, from + n)).value;
      }
      steps.push({ op: { op: 'patch', coll: 'blocks', id, undo: 1, fields: { [field]: next }, base: { [field]: was } }, places: places.slice(from, from + n) });
      was = next;
    }
    return steps;
  }
  const changeOf = (id, r) => ({ id, field: r.field, base: r.value, places: r.back });
  const bytes = (text) => text.length + 2 * text.replace(/[\0-\x7f]+/g, '').length;
  const fits = (rec, r) => {
    const texts = r.field === 'rows' ? r.value.flat() : [r.value];
    return texts.every((runs) => runs.length <= MAX_RUNS && [...D.runsText(runs)].length <= MAX_TEXT) && bytes(JSON.stringify({ ...rec, [r.field]: r.value })) <= MAX_BYTES;
  };

  function newRuns(old, to, suggest) {
    const { t: was = '', s, k, u, n, w, ...marks } = old[0] || {};
    if (!suggest) return to ? [{ t: to, ...marks }] : [];
    const sid = suggest();
    return [...old.map((r) => ({ ...r, s: sid, k: '-' })), ...(to ? [{ t: to, ...marks, s: sid, k: '+' }] : [])];
  }
  function placer(blocks, q, cells) {
    const seen = new Map();
    const look = (u) => {
      const rec = blocks[u.id], [i, j] = u.cell || [];
      if (!isObj(rec) || (u.cell ? rec.type !== 'table' || shapeOf(rowsOf(rec.rows)) !== u.shape : !D.isText(rec.type))) return null;
      const now = unit(u.key, u.id, u.cell ? rec.rows[i][j] : rec.runs);
      return now.text === u.text ? { now } : { now, span: D.keptSpans([{ t: u.text }], [{ t: now.text }]), hits: new Set([...T.find(now.text, q)].map(String)) };
    };
    return ({ unit: u, start, end }) => {
      if (!seen.has(u)) {
        const got = look(u);
        seen.set(u, got && { ...got, cut: cutter(got.now.runs) });
      }
      const got = seen.get(u), to = got && (got.span ? got.span(start, end) : [start, end]);
      if (!to || (got.span && !got.hits.has(String(to)))) return { why: 'changed' };
      if (pending(got.now, ...to)) return { why: 'pending' };
      if (u.cell && !cells) return { why: 'table' };
      return { cell: u.cell, start: to[0], end: to[1], old: got.cut(...to) };
    };
  }
  function plan(blocks, found, to, { q, cells = false, suggest = null }) {
    const left = new Map(), placed = [], place = placer(blocks, q, cells);
    for (const m of found) {
      const p = place(m);
      if (p.why) left.set(m, p.why);
      else if (D.runsText(p.old) !== to) placed.push({ ...p, m, runs: newRuns(p.old, to, suggest) });
    }
    const steps = [], changes = [];
    for (const [id, places] of grouped(placed, (p) => p.m.unit.id)) {
      places.sort(inOrder);
      const r = put(blocks[id], places);
      if (!fits(blocks[id], r)) for (const p of places) left.set(p.m, 'long');
      else steps.push(...stepsOf(id, blocks[id], places)), changes.push(changeOf(id, r));
    }
    const without = (lost) => [...grouped(steps.filter((s) => !lost.has(s.op)), (s) => s.op.id)].map(([id, list]) => changeOf(id, put(blocks[id], list.flatMap((s) => s.places))));
    return { steps, ops: steps.map((s) => s.op), changes, left, without };
  }

  function findText(list, blocks, ids) {
    const old = ids.flatMap((id) => list.filter((c) => c.id === id)), now = ids.filter((id) => D.isText(blocks[id]?.type)).map((id) => ({ id, runs: D.normalize(blocks[id].runs), size: D.lengthOf(blocks[id].runs) }));
    if (!now.length) return [];
    const from = D.concatRuns(...old.map((c) => c.base)), to = D.concatRuns(...now.map((b) => b.runs));
    const span = D.sameRuns(from, to) ? (a, b) => [a, b] : D.keptSpans(from, to);
    const cutFrom = cutter(from), cutTo = cutter(to);
    let at = 0;
    return old.flatMap((c) => {
      const lead = at;
      at += D.lengthOf(c.base);
      return c.places.flatMap((p) => {
        const got = span(lead + p.start, lead + p.end);
        if (!got || !D.sameRuns(cutTo(...got), cutFrom(lead + p.start, lead + p.end))) return [];
        let [start, end] = got, i = 0;
        for (; i < now.length - 1 && start >= now[i].size; i++) start -= now[i].size, end -= now[i].size;
        return end > now[i].size ? [] : [{ id: now[i].id, start, end, runs: p.runs, old: cutTo(...got) }];
      });
    });
  }
  function findCells(c, rec) {
    if (rec?.type !== 'table') return [];
    const base = rowsOf(c.base), rows = rowsOf(rec.rows), m = D.matchTable(base, rows), spans = new Map();
    return c.places.flatMap((p) => {
      const [i, j] = p.cell, cell = [m.rows[i], m.cols[j]], was = base[i][j], now = rows[cell[0]]?.[cell[1]], key = cellAt(p);
      if (!now) return [];
      if (!spans.has(key)) spans.set(key, { span: D.sameRuns(was, now) ? (a, b) => [a, b] : D.keptSpans(was, now), cutFrom: cutter(D.normalize(was)), cutTo: cutter(D.normalize(now)) });
      const { span, cutFrom, cutTo } = spans.get(key), got = span(p.start, p.end);
      return got && D.sameRuns(cutTo(...got), cutFrom(p.start, p.end)) ? [{ id: c.id, cell, start: got[0], end: got[1], runs: p.runs, old: cutTo(...got) }] : [];
    });
  }
  function change(list, o) {
    const { seq: seen = 0, own = 0 } = o.frame() || {};
    let changes = list;
    return {
      get empty() { return !changes.length; },
      keep(landed) { changes = landed; },
      turn() {
        const blocks = o.blocks() || {}, { log } = o.frame() || {}, moves = (log?.moves || []).filter((m) => m.coll === 'blocks' && (m.tab === log.tab ? m.num > own : m.seq > seen));
        const targets = [], done = new Set(), runs = changes.filter((c) => c.field === 'runs');
        const moved = new Set(moves.flatMap((m) => [m.id, m.to]));
        for (const c of changes) {
          if (done.has(c.id)) continue;
          if (c.field === 'rows') targets.push(...findCells(c, blocks[c.id]));
          else {
            const ids = moved.has(c.id) ? D.around(c.id, moves) : [c.id], mates = ids.length > 1 ? runs.filter((x) => ids.includes(x.id)) : [c];
            mates.forEach((x) => done.add(x.id));
            targets.push(...findText(mates, blocks, ids));
          }
        }
        const ops = [], back = [];
        let n = 0;
        for (const [id, all] of grouped(targets, (t) => t.id)) {
          const places = [];
          for (const t of all.sort(inOrder)) {
            const last = places.at(-1);
            if (!last || cellAt(last) !== cellAt(t) || t.start >= last.end) places.push(t);
          }
          n += places.length;
          ops.push(...stepsOf(id, blocks[id], places).map((s) => s.op));
          back.push(changeOf(id, put(blocks[id], places)));
        }
        const missing = changes.reduce((sum, c) => sum + c.places.length, 0) - n;
        if (missing) o.left(missing);
        return { ops, back: change(back, o) };
      },
    };
  }

  function create(api) {
    const { root } = api, cache = new WeakMap(), sources = new WeakMap(), paint = T.marker();
    let was = null, went = null, mine = null, missed = 0;
    const map = () => api.state().blocks || {};
    const elOf = (u) => u.el || (u.cell ? api.cellEl(u.id, ...u.cell) : api.textEl(u.id));
    const known = (rec, b) => {
      if (!cache.has(rec)) cache.set(rec, [...unitsOf(b)]);
      return cache.get(rec);
    };
    function* sharedUnits(id) {
      const box = api.nodes.get(id)?.el;
      for (const [n, el] of [...(box?.querySelectorAll('.ds-text,.ds-cell') || [])].entries()) {
        const { text } = window.TextMarks.read(el);
        if (sources.get(el)?.raw !== text) sources.set(el, { key: `${id} s${n}`, id, el, raw: text, text, shared: true });
        yield sources.get(el);
      }
    }
    function* units() {
      const recs = map();
      for (const b of api.blocks()) {
        if (b.type === 'embed') yield* sharedUnits(b.id);
        else yield* known(recs[b.id], b);
        yield null;
      }
    }
    function show(m) {
      const u = m.unit;
      api.reveal(u.id, { source: true });
      const el = elOf(u);
      if (!el) return;
      went = m;
      el.scrollIntoView({ block: 'nearest', inline: 'nearest' });
      const text = window.TextMarks.read(el), a = text.at(m.start), b = text.at(m.end, true);
      if (!a || !b) return;
      const r = document.createRange();
      r.setStart(...a);
      r.setEnd(...b);
      const box = r.getBoundingClientRect?.(), top = ui.el.getBoundingClientRect().bottom + 8;
      if (box && (box.top < top || box.bottom > innerHeight - 40)) scrollBy({ top: (box.top + box.bottom) / 2 - (top + innerHeight) / 2, behavior: 'auto' });
    }
    async function replace(found, to, q) {
      api.flush();
      const suggest = api.suggesting() ? api.newId : null, { steps, changes, left, without } = plan(map(), found, to, { q, suggest, cells: api.canEdit() && !suggest });
      const grow = (m) => (left.has(m) ? 0 : to.length + (suggest ? 0 : m.start - m.end));
      if (!steps.length) return { left, grow };
      const ch = change(changes, { blocks: map, frame: () => api.live().outbox.frame,
        left: (n) => { missed = n; api.toast(loc('{0} chỗ không quay lại được vì đã bị người khác sửa.', n), 6000); } });
      api.history.add(ch);
      mine = ch;
      const rounds = [], nth = new Map(), lost = new Set();
      for (const s of steps) {
        const n = nth.get(s.op.id) || 0;
        nth.set(s.op.id, n + 1);
        (rounds[n] ??= []).push(s);
      }
      const results = await Promise.all(rounds.map((round) => api.send(round.map((s) => s.op))));
      results.forEach((r, n) => {
        for (const { op, places } of rounds[n]) {
          const why = r.skipped?.includes(op.id) ? 'changed' : r.refused?.includes(op.id) || (!r.ok && !r.refused?.length) ? 'refused' : '';
          if (!why) continue;
          lost.add(op);
          for (const p of places) left.set(p.m, why);
        }
      });
      if (lost.size) {
        ch.keep(without(lost));
        if (ch.empty) api.history.drop(ch);
      }
      return { left, grow, error: results.find((r) => r.error)?.error };
    }
    const ui = T.create({
      units, go: show,
      start: () => (was?.id ? { id: was.id, at: was.start } : null),
      place: (u) => (u.type === 'heading' ? loc('Tiêu đề') : u.type === 'code' ? loc('Khối mã') : u.cell || (u.shared && u.el.classList.contains('ds-cell')) ? loc('Bảng') : ''),
      why: (u, start, end) => (u.shared ? 'shared' : pending(u, start, end) ? 'pending' : u.cell && (!api.canEdit() || api.suggesting()) ? 'table' : ''),
      canReplace: () => (api.canWrite() ? true : null),
      replace,
      canUndo: () => Boolean(mine) && api.history.top === mine && api.canWrite(),
      undo() {
        missed = 0;
        return { done: api.undo(), left: missed };
      },
      toast: api.toast,
      mark: (found, now, alive, breathe) => paint.show(found, now, elOf, alive, breathe),
      unmark: () => paint.clear(),
      leave() {
        was = api.leave();
        went = null;
        return was.text || '';
      },
      back() {
        const m = went && api.canWrite() && !went.unit.shared && (!went.unit.cell || api.canEdit()) ? went : null, u = m && api.unitNow(m.unit);
        if (m && u === m.unit.raw) api.focus(m.unit.id, m.unit.cell, m.start, m.end);
        else api.back(was);
      },
    });
    root.append(ui.el);
    return ui;
  }

  window.DocFind = { unitsOf, pending, plan, change, create };
})();
