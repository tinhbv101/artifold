// Artifold Design editing: pure builders of canvas ops (move, rename, duplicate, delete, order, start) and undo. Loaded before design@1.js.
(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const MAX_NAME = 100, COPY = loc(' (bản sao)'), GAP = 80;
  const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);
  const own = (o, k) => (isObj(o) && Object.hasOwn(o, k) ? o[k] : undefined);
  const boardsOf = (st) => (isObj(own(st, 'artboards')) ? st.artboards : {});
  const live = (st, id) => isObj(own(boardsOf(st), id)) && boardsOf(st)[id].gone !== 1;
  const patch = (coll, id, fields) => ({ op: 'patch', coll, id, fields });

  // Order-insensitive deep equality: the server re-encodes records with sorted keys.
  function same(a, b) {
    if (a === b) return true;
    if (Array.isArray(a)) return Array.isArray(b) && a.length === b.length && a.every((v, i) => same(v, b[i]));
    if (!isObj(a) || !isObj(b)) return false;
    const ka = Object.keys(a), kb = Object.keys(b);
    return ka.length === kb.length && ka.every((k) => Object.hasOwn(b, k) && same(a[k], b[k]));
  }

  function freshId(st, client, n) {
    for (;;) {
      const id = `${client}:${++n}`;
      if (!Object.values(st || {}).some((recs) => isObj(recs) && Object.hasOwn(recs, id))) return [id, n];
    }
  }

  // Stored order (gone ids kept in place, duplicates dropped) plus live boards it does not list, in canvas order.
  function fullOrder(st) {
    const stored = own(own(own(st, 'meta'), 'design'), 'order'), recs = boardsOf(st);
    const out = [...new Set(Array.isArray(stored) ? stored.filter((id) => typeof id === 'string' && Object.hasOwn(recs, id)) : [])];
    const listed = new Set(out);
    const rest = Object.keys(recs).filter((id) => !listed.has(id) && live(st, id));
    rest.sort((a, b) => (Number.isFinite(recs[a].x) ? recs[a].x : 0) - (Number.isFinite(recs[b].x) ? recs[b].x : 0) || (a < b ? -1 : a > b ? 1 : 0));
    return out.concat(rest);
  }
  const orderOp = (st, order) => (isObj(own(own(st, 'meta'), 'design'))
    ? patch('meta', 'design', { order })
    : { op: 'set', coll: 'meta', id: 'design', data: { v: 1, title: '', order } });

  const moveOps = (st, moves) => moves.filter((m) => live(st, m.id))
    .map((m) => patch('artboards', m.id, { x: Math.round(m.x), y: Math.round(m.y) }));

  const cut = (s, n) => [...s].slice(0, n).join('');
  function renameOps(st, id, name) {
    const v = cut(String(name).trim(), MAX_NAME);
    return live(st, id) && v && v !== boardsOf(st)[id].name ? [patch('artboards', id, { name: v })] : [];
  }

  // A copy to the right of the source (never hidden behind it), right after it in order, in one batch with its HTML.
  function duplicateOps(st, id, newId) {
    if (!live(st, id)) return [];
    const { start, gone, ...src } = boardsOf(st)[id];
    const name = cut(typeof src.name === 'string' ? src.name : '', MAX_NAME - [...COPY].length) + COPY;
    const html = own(own(own(st, 'html'), id), 'html');
    const order = fullOrder(st);
    order.splice(order.indexOf(id) + 1, 0, newId);
    return [
      { op: 'set', coll: 'artboards', id: newId, data: { ...src, name, x: (src.x || 0) + (src.w || 0) + GAP } },
      { op: 'set', coll: 'html', id: newId, data: { html: typeof html === 'string' ? html : '' } },
      orderOp(st, order),
    ];
  }

  const deleteOps = (st, ids) => ids.filter((id) => live(st, id)).map((id) => patch('artboards', id, { gone: 1 }));

  // dir -1 is one step toward the front (and earlier when presenting), +1 one step back.
  function stepOps(st, id, dir) {
    const order = fullOrder(st), i = order.indexOf(id);
    if (i < 0 || !live(st, id)) return [];
    let j = i + dir;
    while (j >= 0 && j < order.length && !live(st, order[j])) j += dir;
    if (j < 0 || j >= order.length) return [];
    [order[i], order[j]] = [order[j], order[i]];
    return [orderOp(st, order)];
  }

  function startOps(st, id) {
    if (!live(st, id)) return [];
    const recs = boardsOf(st), others = Object.keys(recs).filter((k) => k !== id && own(recs[k], 'start') != null);
    if (recs[id].start === 1 && !others.length) return [];
    return [patch('artboards', id, { start: 1 }), ...others.map((k) => patch('artboards', k, { start: null }))];
  }

  // ---- undo ----
  const apply = (st, ops) => window.Live.applyOps(st, ops).state;
  // Per changed field: u is what undo writes, r what redo writes; a created artboard is undone softly (gone:1).
  function record(before, ops) {
    const after = apply(before, ops), by = new Map();
    const put = (coll, id, field, u, r) => {
      const k = coll + '\n' + id + '\n' + field;
      by.set(k, { coll, id, field, u: by.has(k) ? by.get(k).u : u, r });
    };
    for (const o of ops) {
      const b = own(own(before, o.coll), o.id), a = own(own(after, o.coll), o.id);
      if (o.op === 'patch' && isObj(o.fields)) for (const f of Object.keys(o.fields)) put(o.coll, o.id, f, own(b, f) ?? null, own(a, f) ?? null);
      else if (o.op === 'set' && o.coll === 'artboards' && b === undefined) put(o.coll, o.id, 'gone', 1, null);
    }
    return { changes: [...by.values()] };
  }
  // Writes back only records still wholly at this client's values: a half-undone move lands where nobody put it.
  function revert(entry, st, dir) {
    const undo = dir === 'undo', recs = new Map(), skipped = new Set(), key = (c) => c.coll + '\n' + c.id;
    for (const c of entry.changes) {
      const rec = own(own(st, c.coll), c.id);
      if (!isObj(rec) || !same(own(rec, c.field) ?? null, undo ? c.r : c.u)) skipped.add(key(c));
    }
    for (const c of entry.changes) {
      if (skipped.has(key(c))) continue;
      if (!recs.has(key(c))) recs.set(key(c), patch(c.coll, c.id, {}));
      recs.get(key(c)).fields[c.field] = undo ? c.u : c.r;
    }
    // Artboards first, so a restored order never names an artboard the server has not revived yet.
    const ops = [...recs.values()].sort((a, b) => (a.coll === 'meta') - (b.coll === 'meta'));
    return { ops, skipped: skipped.size };
  }
  const forget = (entry, ids) => {
    const gone = new Set(ids);
    return { ...entry, changes: entry.changes.filter((c) => !gone.has(c.id)) };
  };

  window.DesignEdit = { same, freshId, fullOrder, moveOps, renameOps, duplicateOps, deleteOps, stepOps, startOps, record, revert, forget };
})();
