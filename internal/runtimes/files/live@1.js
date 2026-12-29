// Artifold live sync core: the page's live records via <base>/_live/ (stream, ops, presence). Copied from whiteboard@1.js.
(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const FLUSH_MS = 100, PRESENCE_MS = 125, HEARTBEAT_MS = 10000, PUBLIC_TTL = 14 * 60000, MAX_RETRY = 5;

  const num = (v, d) => (Number.isFinite(v) ? v : d);
  const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);
  // Null-prototype copy, so an id or field named __proto__ stays an ordinary key.
  const dict = (src) => Object.assign(Object.create(null), src);
  const based = (o, k) => isObj(o.base) && Object.hasOwn(o.base, k);

  const moves = (o) => o.op === 'split' || o.op === 'join';
  const madeBy = (o) => (o.op === 'split' ? o.to : o.id);
  const told = new WeakMap();
  function toldOf(log, id) {
    let t = told.get(log);
    if (t?.moves !== log.moves || t.n !== log.moves.length) told.set(log, t = { moves: log.moves, n: log.moves.length, ids: new Set(log.moves.flatMap((m) => [m.id, m.to, m.named, ...(m.rest || [])])) });
    return t.ids.has(id);
  }
  const expands = (o, log) => moves(o) || o.settles || (log?.moves.length > 0 && isObj(o.base) && toldOf(log, o.id));
  const expanded = (state, ops, expand, skipped, log) => ops.flatMap((o) => {
    const list = expands(o, log) ? expand?.(state[o.coll], o, log) : [o];
    if (!list) skipped.push(madeBy(o));
    return list || [];
  });

  // Merge rules of internal/live/store.go; returns a new state ({coll: {id: data}}) and the skipped ids.
  function applyOps(state, ops, merge, expand = merge?.expand, log = null) {
    if (ops.length > 1 && ops.some((o) => expands(o, log))) {
      const skipped = [];
      for (let i = 0, end; i < ops.length; i = end) {
        end = i + 1;
        if (!expands(ops[i], log)) while (end < ops.length && !expands(ops[end], log)) end++;
        const r = applyOps(state, ops.slice(i, end), merge, expand, log);
        state = r.state;
        skipped.push(...r.skipped);
      }
      return { state, skipped };
    }
    const next = dict(state), copied = new Set(), skipped = [];
    for (const o of expanded(state, ops, expand, skipped, log)) {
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
      if (o.op === 'delete') {
        const kept = dict();
        if (merge && isObj(o.base)) for (const k of Object.keys(o.base)) kept[k] = merge(k, o.base[k], null, recs[o.id]?.[k]);
        if (Object.values(kept).some((v) => v.length)) recs[o.id] = dict({ ...recs[o.id], ...kept });
        else delete recs[o.id];
      } else if (o.op === 'set' && merge && isObj(o.base) && isObj(recs[o.id])) {
        const m = dict(recs[o.id]);
        for (const k of Object.keys(o.base)) m[k] = merge(k, null, o.data[k], m[k]);
        recs[o.id] = m;
      } else if (o.op === 'set') recs[o.id] = o.data;
      else if (o.op === 'patch') {
        const m = dict(recs[o.id]);
        for (const [k, v] of Object.entries(o.fields)) {
          if (merge && based(o, k)) m[k] = merge(k, o.base[k], v, m[k]);
          else if (v === null) delete m[k];
          else m[k] = v;
        }
        recs[o.id] = m;
      }
    }
    return { state: next, skipped };
  }

  // Ops that undo `ops` when applied after them; built against a running copy of `before`, then reversed.
  function invert(ops, before, merge) {
    let st = before;
    const out = [];
    for (const o of ops) {
      const cur = st[o.coll], had = Boolean(cur) && Object.hasOwn(cur, o.id), old = had ? cur[o.id] : undefined;
      const k = { coll: o.coll, id: o.id };
      if (moves(o)) {
        if (had && (o.op === 'split' || Object.hasOwn(cur, o.to))) out.push(merge.undo(cur, o));
      } else if (o.op === 'patch') {
        if (had && isObj(o.fields)) {
          const f = dict(), base = dict();
          for (const key of Object.keys(o.fields)) {
            if (based(o, key)) f[key] = o.base[key], base[key] = o.fields[key];
            else f[key] = isObj(old) && Object.hasOwn(old, key) ? old[key] : null;
          }
          out.push({ op: 'patch', ...k, fields: f, ...(isObj(o.base) ? { base } : {}) });
        }
      } else if (had) out.push({ op: 'set', ...k, data: old, ...(isObj(o.base) ? { base: Object.fromEntries(Object.keys(o.base).map((f) => [f, null])) } : {}) });
      else if (o.op === 'set') out.push({ op: 'delete', ...k });
      st = applyOps(st, [o], merge).state;
    }
    return out.reverse();
  }

  const MAX_OPS = 100, MAX_BYTES = 900000, LOG_MAX = 1000;
  const noop = () => {};
  const list = (v) => (Array.isArray(v) ? v : []);
  const opIds = (ops) => [...new Set(ops.map((o) => o.id))];
  const chance = (n) => Math.random().toString(36).slice(2, 2 + n);
  const newOpId = (tab, n) => tab + '.' + n.toString(36) + '.' + chance(10) + chance(10);
  const recKey = (o) => o.coll + '\n' + madeBy(o);
  const wireSize = (text) => text.length + 2 * text.replace(/[\0-\x7f]+/g, '').length;
  const continues = (prev, o) => Object.keys(o.fields).every((k) => {
    if (!based(o, k)) return !based(prev, k);
    return !Object.hasOwn(prev.fields, k) || (based(prev, k) && JSON.stringify(prev.fields[k]) === JSON.stringify(o.base[k]));
  });

  // Server skipped ids that a set in the same batch did not bring back.
  function netSkipped(ops, skipped) {
    const made = new Set(ops.filter((o) => o.op === 'set').map((o) => o.id));
    return [...new Set(skipped.filter((id) => !made.has(id)))];
  }

  // Local edits not yet confirmed by the stream: queued -> in flight (one batch) -> acked (until the stream reaches its seq).
  // Entries are {op, g, own}: g is the push that queued the op (take() keeps a push in one batch when it fits, so a
  // record and the cells that need it travel together), own is every push folded into it. A push is open until none of
  // its entries is queued or in flight. report(own, id) is told which pushes lost an op to a refusal or skip.
  function Outbox(server, seq = 0, merge = null, expand = merge?.expand) {
    const tab = chance(8), log = { tab, moves: [] };
    let count = 0;
    let queue = [], inflight = null, acked = [], gid = 0, lost = [], missed = [];
    const copied = (l) => ({ ...l, moves: l.moves.slice() });
    const opsOf = (es) => es.map((e) => e.op);
    const live = () => (inflight || []).concat(queue);
    const pendingOps = () => [...acked.flatMap((b) => b.ops), ...opsOf(live())];
    function prune() {
      const done = acked.filter((b) => b.seq <= seq);
      acked = acked.filter((b) => b.seq > seq);
      return opIds(done.flatMap((b) => b.ops));
    }
    function confirm(ids) {
      const known = new Set(ids), hit = (e) => e.op.op_id != null && known.has(e.op.op_id), done = live().filter(hit);
      if (!done.length) return [];
      if (inflight) inflight = inflight.filter((e) => !hit(e));
      queue = queue.filter((e) => !hit(e));
      return opIds(opsOf(done));
    }
    function collectLost(es, gone, out) {
      const by = new Map(), keep = [];
      for (const e of [...es, ...queue]) {
        const o = e.op, k = recKey(o), waiting = !es.includes(e);
        if (o.op !== 'patch' && o.op !== 'join') by.set(k, []);
        else if (isObj(o.base) && !o.settles && (!o.undo || by.get(k)?.length) && (waiting ? gone.has(o.id) && !by.get(k)?.reset : out(e))) {
          by.set(k, [...(by.get(k) || []), o]);
          if (waiting) continue;
        }
        if (waiting && o.op === 'set') by.set(k, Object.assign([], { reset: true }));
        if (waiting) keep.push(e);
      }
      queue = keep;
      lost.push(...[...by.values()].flat());
    }
    const has = (st, o) => Boolean(st[o.coll]) && Object.hasOwn(st[o.coll], o.id);
    // The entry without what names a record in gone: null when the record itself names one (e.g. its tab),
    // else with fields keyed by one (e.g. cells of a refused col) removed and gone ids taken out of arrays
    // (e.g. meta tabs); a patched array back to the server's value is dropped. lost collects the changed fields.
    function cut(e, gone, view, known) {
      const o = e.op;
      if (gone.has(o.id) || gone.has(o.to)) return null;
      const rec = o.op === 'set' ? o.data : o.op === 'patch' && has(view, o) ? view[o.coll][o.id] : null;
      if (isObj(rec) && Object.values(rec).some((v) => typeof v === 'string' && gone.has(v))) return null;
      const f = o.op === 'set' ? o.data : o.op === 'patch' ? o.fields : null;
      if (!isObj(f)) return e;
      const g = dict(), lost = new Set(e.lost);
      const was = has(known, o) && isObj(known[o.coll][o.id]) ? known[o.coll][o.id] : {};
      for (const [k, v] of Object.entries(f)) {
        if (gone.has(k)) {
          lost.add(k);
          continue;
        }
        const kept = Array.isArray(v) ? v.filter((x) => !gone.has(x)) : v;
        if (kept === v || kept.length === v.length) g[k] = v;
        else {
          lost.add(k);
          if (o.op === 'set' || JSON.stringify(kept) !== JSON.stringify(was[k])) g[k] = kept;
        }
      }
      if (lost.size === (e.lost?.size || 0)) return e;
      if (o.op === 'patch' && !Object.keys(g).length) return null;
      return { ...e, lost, op: o.op === 'set' ? { ...o, data: g } : { ...o, fields: g } };
    }
    // Pushes that wrote a field, for an op's own list when one of its fields is refused.
    const writers = (o, gid) => {
      const f = o.op === 'set' ? o.data : o.fields, by = dict();
      if (isObj(f)) for (const k of Object.keys(f)) by[k] = new Set([gid]);
      return by;
    };
    return {
      get seq() { return seq; },
      get pending() { return pendingOps().length; },
      get busy() { return inflight !== null; },
      unsentOps: () => opsOf(live()),
      view: () => applyOps(server, pendingOps(), merge, expand, copied(log)).state,
      get frame() {
        const all = copied(log);
        applyOps(server, pendingOps(), merge, expand, all);
        return { seq, own: count, log: all };
      },
      sent: () => live().filter((e) => e.sealed).map((e) => e.op.op_id).slice(0, MAX_OPS),
      confirm,
      mergeWith(fn) { merge = fn; },
      takeLost: () => lost.splice(0),
      takeSkipped: () => missed.splice(0),
      // Ids with ops not yet answered by the server.
      unsent: () => new Set(live().map((e) => e.op.id)),
      gone: (missing) => Object.entries(server).flatMap(([coll, recs]) => Object.keys(recs).map((id) => ({ op: 'delete', coll, id }))).filter(missing),
      // Pushes not yet answered by the server.
      open: () => new Set(live().flatMap((e) => [...e.own])),
      push(ops) {
        gid++;
        for (let o of ops) {
          const sealed = o.op_id != null;
          count++;
          if (merge && !sealed && (isObj(o.base) || o.op === 'set' || moves(o))) o = { ...o, op_id: newOpId(tab, count), ...(o.op === 'set' ? {} : { seen: o.seen ?? seq }) };
          let last = -1;
          for (let i = queue.length - 1; i >= 0; i--) if (queue[i].op.coll === o.coll && queue[i].op.id === o.id) { last = i; break; }
          const prev = queue[last]?.op;
          // Folding moves the op ahead of any later set, which may be the record its cell needs.
          // A guarded op (if_seq) must reach the server exactly as written, so nothing folds into or out of it.
          const settled = last >= 0 && !queue.slice(last + 1).some((q) => q.op.op === 'set' || moves(q.op)) && !o.settles && !prev.settles && !o.undo && !prev.undo && o.if_seq == null && prev.if_seq == null &&
            !sealed && !queue[last].sealed;
          let op = null;
          // Only queued ops merge; a patch folds into the queued patch or set of the same record.
          if (settled && o.op === 'patch' && isObj(o.fields) && prev?.op === 'patch' && continues(prev, o)) {
            op = { ...prev, fields: dict({ ...prev.fields, ...o.fields }) };
            if (isObj(o.base)) Object.assign(op, { base: { ...o.base, ...prev.base }, op_id: prev.op_id ?? o.op_id });
          }
          else if (settled && o.op === 'patch' && isObj(o.fields) && prev?.op === 'set' && isObj(prev.data) && !isObj(prev.base)) {
            op = { ...prev, data: applyOps({ c: { r: prev.data } }, [{ ...o, coll: 'c', id: 'r' }], merge).state.c.r };
          }
          if (op) {
            const by = dict(queue[last].by);
            for (const k of Object.keys(o.fields)) by[k] = new Set([...(by[k] || []), gid]);
            queue[last] = { ...queue[last], op, own: new Set([...queue[last].own, gid]), by };
          } else queue.push({ op: o, g: gid, own: new Set([gid]), by: writers(o, gid), ...(sealed ? { sealed } : {}) });
        }
        return gid;
      },
      take(max = MAX_OPS) {
        if (inflight || !queue.length) return null;
        // Whole pushes while they fit; a push larger than max is split.
        let n = 0;
        while (n < queue.length) {
          let end = n;
          while (end < queue.length && queue[end].g === queue[n].g) end++;
          if (end > max) break;
          n = end;
        }
        if (n === 0) n = Math.min(max, queue.length);
        const size = (text) => (merge ? wireSize(text) : text.length);
        while (n > 1 && size(JSON.stringify(opsOf(queue.slice(0, n)))) > MAX_BYTES) n = Math.ceil(n / 2);
        inflight = queue.splice(0, n).map((e) => (e.op.op_id != null ? { ...e, sealed: true } : e));
        return opsOf(inflight);
      },
      // 200 reply: skipped ids were not applied (deleted meanwhile), so they leave pending at once.
      ack(at, skipped = [], report = noop, repeated = {}, skippedOps = null) {
        const es = inflight || [], sk = new Set(netSkipped(opsOf(es), skipped)), exact = Array.isArray(skippedOps) ? new Set(skippedOps) : null;
        const old = (e) => e.op.op_id != null && Object.hasOwn(repeated, e.op.op_id);
        const out = (e) => !old(e) && (exact && e.op.op_id != null ? exact.has(e.op.op_id) : sk.has(madeBy(e.op)));
        inflight = null;
        const gone = es.filter(out), landed = es.filter((e) => !out(e));
        for (const e of gone) report(e.own, madeBy(e.op));
        missed.push(...opsOf(gone));
        for (const e of landed.filter(old)) acked.push({ seq: num(repeated[e.op.op_id], at), ops: [e.op] });
        const done = (e) => merge && (e.op.op === 'join' || e.op.op === 'delete');
        for (const { op: o } of gone) if (o.op === 'join' && o.op_id != null) log.moves.push({ op: 'join', coll: o.coll, id: o.id, to: o.to, named: o.to, made: o.seen, seq: at, tab, num: parseInt(o.op_id.split('.')[1], 36), done: true });
        acked.push({ seq: at, ops: opsOf(es.filter((e) => !old(e) && (!out(e) || done(e)))) });
        if (merge && gone.length) collectLost(es, new Set(gone.filter((e) => e.op.op !== 'join' && !e.op.settles).map((e) => madeBy(e.op))), out);
        return [...new Set([...skipped, ...prune()])];
      },
      // 409/413 with ids: the batch's ops for those ids roll back, the rest is resent; null refuses the whole batch.
      // A refused new record takes along every queued or in-flight op that needs it. Returns ids to re-render.
      refuse(ids, report = noop) {
        const batch = inflight || [], all = batch.concat(queue), bad = new Set(ids || batch.map((e) => madeBy(e.op)));
        inflight = null;
        // Records the server has, counting acked batches the stream has not echoed yet.
        const known = applyOps(server, acked.flatMap((b) => b.ops), merge, expand, copied(log)).state, view = applyOps(known, opsOf(all), merge, expand, copied(log)).state;
        const gone = new Set();
        const chains = new Map(), writes = (o, key) => Object.keys(o.fields).every(key);
        const follows = (o, prev) => Boolean(prev && o.undo && o.op === 'patch' && isObj(o.base) && isObj(prev.fields) && writes(o, (k) => Object.hasOwn(prev.fields, k)) && continues(prev, o));
        let cur = all.map((e, i) => {
          const o = e.op, key = recKey(o), chain = chains.get(key), next = follows(o, chain?.last);
          if (!next && !(i < batch.length && bad.has(madeBy(o)))) return e;
          const start = next ? chain.start : o.base;
          if (next && isObj(start) && writes(o, (k) => JSON.stringify(o.fields[k]) === JSON.stringify(start[k]))) chains.delete(key);
          else chains.set(key, { start, last: o });
          return null;
        });
        for (let grew = true; grew;) {
          grew = false;
          cur = cur.map((e) => e && cut(e, gone, view, known));
          cur.forEach((e, i) => {
            const o = all[i].op;
            const id = madeBy(o);
            if (!e && (o.op === 'set' || o.op === 'split') && !has(known, { coll: o.coll, id }) && !gone.has(id)) {
              gone.add(id);
              grew = true;
            }
          });
        }
        const out = new Set();
        all.forEach((e, i) => {
          if (cur[i] === e) return;
          out.add(e.op.id);
          if (e.op.to) out.add(e.op.to);
          // Stripped only: refuse the pushes that wrote what was removed (the op's pushes if none is known).
          const ws = cur[i] && [...cur[i].lost].flatMap((k) => [...(e.by?.[k] || [])]);
          report(ws?.length ? new Set(ws) : e.own, madeBy(e.op));
        });
        queue = cur.filter(Boolean).map(({ lost, ...e }) => e);
        return [...out];
      },
      // Edit rights lost: nothing unsent may stay on screen.
      dropAll(report = noop, keep = () => false) {
        const dropped = live().filter((e) => !keep(e.op));
        queue = live().filter((e) => keep(e.op));
        inflight = null;
        for (const e of dropped) report(e.own, e.op.id);
        return opIds(opsOf(dropped));
      },
      retry() {
        if (inflight) queue = inflight.concat(queue);
        inflight = null;
      },
      // A stream batch: returns ids of own batches it confirmed.
      remote(at, ops, ids = [], told = []) {
        log.moves = log.moves.concat(told.filter((m) => !m.bare)).slice(-LOG_MAX);
        server = applyOps(server, ops, merge, expand).state;
        seq = Math.max(seq, at);
        return [...new Set([...confirm(ids), ...prune()])];
      },
      reset(next, at, told = []) {
        log.moves = log.moves.concat(told.filter((m) => !m.bare)).slice(-LOG_MAX);
        server = next;
        seq = at;
        return prune();
      },
    };
  }

  // Stream records (snapshot or changes) as ops; a tombstone is a delete.
  const recordsToOps = (recs) => recs.map((r) =>
    (r.deleted ? { op: 'delete', coll: r.coll, id: r.id } : { op: 'set', coll: r.coll, id: r.id, data: r.data }));

  const conns = new Set();
  let build = null;

  // One live connection: stream with reconnects, paced op batches, presence. Callbacks are optional.
  function connect(opts = {}) {
    const on = (name) => (typeof opts[name] === 'function' ? opts[name] : noop);
    const onHello = on('onHello'), onBatch = on('onBatch'), onPresence = on('onPresence'), onGone = on('onGone');
    const merge = typeof opts.merge === 'function' ? opts.merge : null, onLost = on('onLost'), onBefore = on('onBefore');
    const onStatus = on('onStatus'), onSettle = on('onSettle'), onNotice = on('onNotice'), onLocking = on('onLocking');
    const base = opts.base ?? location.pathname.split('/').slice(0, 3).join('/'), loadedAt = Date.now();
    const route = opts.draft ? 'draft/' : '';
    let seq = 0, me = null, liveTok = opts.liveToken || null, es = null, live = false, retry = 0, batchN = 0, closed = false, view = null;
    let outbox = Outbox({}, 0, null, merge?.expand);
    // 'wait' while the reconnect a 403 triggered is pending, so its own hello doesn't re-arm a retry loop.
    let flushTimer = 0, lastFlush = 0, failures = 0, retried403 = false;
    let presBody = {}, lastSent = 0, presTimer = 0;
    const waiters = new Map(), colls = new Map();
    const state = () => view || (view = outbox.view());
    // The Outbox speaks in ids; callers get {coll, id}, from the colls of their own sends.
    const refsOf = (ids) => ids.flatMap((id) => [...(colls.get(id) || [])].map((coll) => ({ coll, id })));
    const changed = () => { view = null; };

    const guard = (e) => {
      if (!outbox.pending) return;
      e.preventDefault();
      e.returnValue = '';
    };
    if (typeof addEventListener === 'function') addEventListener('beforeunload', guard);

    // A send settles once none of its own ops is queued or in flight, whatever later edits wait.
    function wake() {
      const open = outbox.open();
      for (const [g, w] of waiters) {
        if (open.has(g)) continue;
        waiters.delete(g);
        const r = { ok: !w.refused.length, refused: w.refused, skipped: w.skipped, error: w.error };
        if (w.seq != null) r.seq = w.seq;
        w.resolve(r);
      }
    }
    // Outbox report callback: records which sends lost which ids.
    const blame = (field, error) => (own, id) => {
      for (const g of own) {
        const w = waiters.get(g);
        if (!w) continue;
        if (!w[field].includes(id)) w[field].push(id);
        if (error) w.error = error;
      }
    };

    function send(ops) {
      if (!Array.isArray(ops) || !ops.length) return Promise.resolve({ ok: true, refused: [], skipped: [] });
      if (closed || !(writer() || (me?.canComment && ops.every(isRemark)))) return Promise.resolve({ ok: false, refused: opIds(ops), skipped: [], error: me?.locked ? loc('Trang đã chốt nên không sửa được') : loc('Bạn không có quyền sửa') });
      for (const o of ops) {
        for (const id of o.to ? [o.id, o.to] : [o.id]) {
          if (!colls.has(id)) colls.set(id, new Set());
          colls.get(id).add(o.coll);
        }
      }
      const g = outbox.push(ops);
      changed();
      scheduleFlush();
      // A guarded send learns the seq its batch got, so its caller can guard the next write with it.
      const guarded = ops.some((o) => o.if_seq != null);
      return new Promise((resolve) => waiters.set(g, { refused: [], skipped: [], resolve, guarded }));
    }

    // Pending shrank: the caller shows server state again for those ids.
    function settle(ids) {
      changed();
      if (ids.length) onSettle(refsOf(ids), state());
      wake();
    }

    function scheduleFlush(delay) {
      if (flushTimer || outbox.busy) return;
      flushTimer = setTimeout(flush, delay ?? Math.max(0, FLUSH_MS - (Date.now() - lastFlush)));
    }
    // One batch in flight, at most every 100 ms (the server allows 20 per second).
    async function flush() {
      flushTimer = 0;
      if (!canPost()) return; // the next hello resumes
      const ops = outbox.take();
      if (!ops) return;
      lastFlush = Date.now();
      let r = null, body = {};
      try {
        // A hung request would block the outbox; a timeout turns it into a retry.
        r = await post(route + 'ops', { ops, client_batch_id: `${me.client}:${++batchN}` }, AbortSignal.timeout(15000));
        body = await r.json().catch(() => ({}));
      } catch (_) {
        r = null;
      }
      if (r?.ok) {
        failures = 0;
        const skipped = Array.isArray(body.skipped) ? body.skipped : [];
        const at = num(body.seq, 0), open0 = outbox.open(), waiting = new Set(outbox.unsentOps());
        let done = outbox.ack(at, skipped, blame('skipped'), isObj(body.repeated) ? body.repeated : {}, body.skipped_ops);
        const missed = outbox.takeSkipped();
        const open1 = outbox.open();
        if (opts.draft) {
          done = [...new Set([...done, ...outbox.remote(at, ops.filter((o) => !missed.includes(o) && waiting.has(o)))])];
          seq = Math.max(seq, at);
        }
        for (const g of open0) if (!open1.has(g) && waiters.get(g)?.guarded) waiters.get(g).seq = at;
        changed();
        const lost = outbox.takeLost(), saved = lost.length && onLost(lost) ? new Set(opIds(lost)) : new Set();
        settle(done);
        if (missed.some((o) => o.settles)) onNotice(loc('Đề xuất này vừa được người khác xử lý'));
        if (body.unfollowed?.length) onNotice(loc('Khối bạn sửa đã bị tách hoặc gộp nhiều lần, nên một phần chữ của bạn có thể nằm sai chỗ. Hãy xem lại.'));
        if (missed.some((o) => !o.settles && o.op !== 'join' && !(o.op === 'delete' && isObj(o.base)) && !saved.has(madeBy(o)))) onNotice(loc('Một số thay đổi không được lưu vì dữ liệu đã bị xoá'));
      } else if (!r || r.status === 429 || r.status >= 500) {
        // Rate limit, outage or server error: keep the edits and resend later.
        outbox.retry();
        failures++;
        if (failures >= 3 && r?.status !== 429) onNotice(loc('Chưa lưu được — đang thử lại'));
        return scheduleFlush(Math.min(10000, FLUSH_MS * 2 ** failures));
      } else if (r.status === 403 && !retried403 && es) {
        // Maybe a stale live token or a role change: reconnect for a fresh hello, then retry once.
        retried403 = 'wait';
        outbox.retry();
        es.close();
        es = null;
        open();
        return;
      } else if (r.status === 403) {
        // Stream already closed by the revoke, or a second 403: edit rights are gone.
        return revoke();
      } else if (r.status === 409 && body.locked === true) {
        lockPage({ ...me, canEdit: false, canSuggest: false, canComment: true, locked: true }, isRemark);
        es?.close();
        es = null;
        open();
        return;
      } else {
        const sets = opIds(ops.filter((o) => o.op === 'set'));
        // Too large: drop the new records and resend the plain edits once.
        const ids = r.status === 409 && Array.isArray(body.refused) && body.refused.length ? body.refused
          : r.status === 413 && sets.length && sets.length < opIds(ops).length ? sets : null;
        const msg = typeof body.error === 'string' && body.error ? body.error : '';
        settle(outbox.refuse(ids, blame('refused', msg)));
        onNotice(loc('Không lưu được thay đổi') + (msg ? ': ' + msg : ''));
      }
      if (r.ok) retried403 = false;
      scheduleFlush();
    }

    // Access gone without a view-only hello (403 on POST, or the stream refused): same as one.
    function revoke() {
      if (!writer() && !me?.canComment) return;
      lostRights({ ...me, canEdit: false, canSuggest: false, canComment: false }, true);
    }
    function lockPage(next, keep) {
      const wasEditor = writer();
      if (wasEditor) onLocking();
      const typed = wasEditor ? window.Unsent?.typing() ?? '' : '', view = state();
      me = next;
      outbox.retry();
      const ops = outbox.unsentOps().filter((o) => !keep(o)), ids = outbox.dropAll(blame('refused', loc('Trang đã chốt nên không sửa được')), keep);
      settle(ids);
      if (wasEditor || ids.length) onGone(refsOf(ids));
      if ((ops.length || typed) && !(window.Unsent ? window.Unsent.give({ ops, view, kept: state(), typed }) : false)) onNotice(loc('Trang đã chốt — các thay đổi cuối của bạn chưa được lưu'));
    }
    function lostRights(next, told = writer()) {
      if (writer()) onLocking();
      const had = outbox.pending, typed = writer() ? window.Unsent?.typing() ?? '' : '', view = state();
      me = next;
      outbox.retry();
      const ops = outbox.unsentOps(), ids = outbox.dropAll(blame('refused', loc('Bạn không còn quyền sửa')));
      settle(ids);
      if (told || ids.length) onGone(refsOf(ids));
      if ((ops.length || typed) && window.Unsent?.give({ ops, view, kept: state(), typed, rights: true })) return;
      if (had && ids.length) onNotice(loc('Bạn không còn quyền sửa — các thay đổi chưa lưu đã bị huỷ'));
    }

    // ---- presence ----
    // Only after this stream's hello, so the server knows me.client.
    const writer = () => Boolean(me?.canEdit || me?.canSuggest);
    const isRemark = (o) => o.coll === 'comments' && !(o.op === 'patch' && isObj(o.fields) && Object.hasOwn(o.fields, 'text'));
    const canSend = () => Boolean(writer() && liveTok && live && !closed);
    const canPost = () => canSend() || Boolean(me?.canComment && liveTok && live && !closed);
    const viewing = () => Boolean(me && !me.canEdit && liveTok && live && !closed && isObj(presBody?.view));
    function post(path, body, signal) {
      // A string body goes as text/plain, so the opaque-origin fetch needs no CORS preflight.
      return fetch(`/t/${liveTok}/_live/${path}`, { method: 'POST', body: JSON.stringify(body), signal });
    }
    function flushPresence() {
      presTimer = 0;
      if (opts.draft) return;
      if (viewing()) {
        lastSent = Date.now();
        return post('presence', { client: me.client, view: presBody.view }).catch(() => {});
      }
      if (!canSend()) return;
      lastSent = Date.now();
      // Presence is best-effort; a lost update is replaced by the next one or the heartbeat.
      post('presence', { ...presBody, client: me.client }).catch(() => {});
    }
    function presence(body) {
      if (isObj(body)) presBody = body;
      if (!(canSend() || viewing()) || presTimer) return;
      presTimer = setTimeout(flushPresence, Math.max(0, PRESENCE_MS - (Date.now() - lastSent)));
    }
    const heartbeat = setInterval(() => { if ((canSend() || viewing()) && Date.now() - lastSent > HEARTBEAT_MS - 500) flushPresence(); }, HEARTBEAT_MS);

    // ---- connection ----
    // A stream batch lands on the server copy; own pending edits are re-applied on top.
    // Returns {coll, id} of the batch's records and of own edits it confirmed (their view may change).
    function applyRemote(ops, at, ids, told) {
      const refs = refsOf(outbox.remote(at, ops, ids, told)), seen = new Set(refs.map((r) => r.coll + '\n' + r.id));
      changed();
      for (const o of ops) if (!seen.has(o.coll + '\n' + o.id)) seen.add(o.coll + '\n' + o.id), refs.push({ coll: o.coll, id: o.id });
      return refs;
    }

    function hello(h0) {
      const told = list(h0.moves), kept = new Set((h0.snapshot || []).map((r) => r.coll + '\n' + r.id));
      onBefore(h0.snapshot ? [...recordsToOps(h0.snapshot), ...outbox.gone((o) => !kept.has(o.coll + '\n' + o.id))] : recordsToOps(h0.changes || []), told);
      const next = opts.readOnly && isObj(h0.me) ? { ...h0.me, canEdit: false, canSuggest: false, canComment: false } : h0.me;
      const locking = Boolean(next?.locked && !next.canEdit && !next.canSuggest);
      const losing = !locking && writer() && !next?.canEdit && !next?.canSuggest;
      if (!locking && !losing) me = next;
      live = true;
      if (!opts.draft && !opts.readOnly && typeof parent !== 'undefined' && parent !== self) parent.postMessage({ k: 'lock', on: Boolean(h0.me?.locked) }, '*');
      if (h0.liveToken) liveTok = h0.liveToken;
      retry = 0;
      retried403 = retried403 === 'wait';
      outbox.mergeWith(h0.merge ? merge : null);
      if (Array.isArray(h0.applied)) outbox.confirm(h0.applied);
      if (h0.snapshot) {
        // Own unconfirmed edits survive a reconnect and are re-applied on the fresh snapshot.
        outbox.reset(applyOps({}, recordsToOps(h0.snapshot)).state, num(h0.seq, 0), told);
        changed();
      } else applyRemote(recordsToOps(h0.changes || []), num(h0.seq, 0), [], told);
      seq = num(h0.seq, 0);
      if (locking) lockPage(next, next.canComment ? isRemark : () => false);
      else if (losing || !writer()) lostRights(next);
      build ??= h0.build ?? null;
      onStatus(writer() && h0.build && h0.build !== build ? loc('Có bản mới, tải lại trang') : '');
      // Thumbnail render: the server ends the stream after this snapshot, so stop for good (no reconnect, no traffic).
      if (h0.final) {
        try { onHello(h0, state()); } finally { close(); }
        return;
      }
      onHello(h0, state());
      wake();
      // Back online: send pending edits now, not after the last failure's backoff.
      clearTimeout(flushTimer);
      flushTimer = 0;
      failures = 0;
      scheduleFlush(0);
      // Announce at once so others list this editor before the first heartbeat.
      presence();
    }

    const listen = (src, name, fn) => src.addEventListener(name, (e) => {
      let d;
      // The server only sends JSON; a garbled event is dropped and the next reconnect resyncs.
      try { d = JSON.parse(e.data); } catch (_) { return; }
      fn(d);
    });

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

    function open() {
      if (closed) return;
      onStatus(loc('Đang kết nối…'));
      live = false;
      const sent = outbox.sent(), query = [...(seq && !opts.draft ? ['since=' + seq] : []), ...(sent.length ? ['sent=' + encodeURIComponent(sent.join(','))] : [])];
      const url = (liveTok ? '/t/' + liveTok : base) + '/_live/' + route + 'stream' + (query.length ? '?' + query.join('&') : '');
      const src = es = new EventSource(url);
      listen(src, 'hello', hello);
      listen(src, 'batch', (b) => {
        if (!(b.seq > seq) || !Array.isArray(b.ops)) return;
        onBefore(b.ops, list(b.moves));
        const refs = applyRemote(b.ops, b.seq, list(b.op_ids), list(b.moves));
        seq = b.seq;
        onBatch(b.ops, state(), refs);
        wake();
      });
      listen(src, 'presence', (p) => {
        if (p?.client && p.client !== me?.client) onPresence(p);
      });
      for (const [name, fn] of Object.entries(isObj(opts.events) ? opts.events : {})) if (typeof fn === 'function') listen(src, name, fn);
      // EventSource would retry the first URL forever; reconnect by hand with the live token and since.
      src.onerror = async () => {
        src.close();
        if (es !== src) return;
        es = null;
        live = false;
        if (!liveTok && Date.now() - loadedAt > PUBLIC_TTL) return onStatus(loc('Mất kết nối · tải lại trang để xem tiếp'));
        onStatus(loc('Mất kết nối'));
        if (++retry >= MAX_RETRY && await refused(url)) {
          revoke();
          return onStatus(loc('Mất quyền truy cập hoặc phiên đã hết — tải lại trang'));
        }
        setTimeout(open, Math.min(30000, 1000 * 2 ** (retry - 1)) * (0.5 + Math.random() / 2));
      };
    }

    function close() {
      if (closed) return;
      closed = true;
      if (typeof removeEventListener === 'function') removeEventListener('beforeunload', guard);
      for (const w of waiters.values()) w.resolve({ ok: false, refused: [], skipped: [], closed: true });
      waiters.clear();
      live = false;
      es?.close();
      es = null;
      clearTimeout(flushTimer);
      clearTimeout(presTimer);
      clearInterval(heartbeat);
      conns.delete(api);
    }

    open();
    const api = {
      get me() { return me; },
      get state() { return state(); },
      get seq() { return seq; },
      get live() { return live; },
      get liveToken() { return liveTok; },
      get outbox() { return outbox; },
      send, presence, revoke, close,
      request: (path, body) => post(path, body ?? {}),
    };
    conns.add(api);
    return api;
  }

  const ICONS = {
    undo: 'M8 5 4 9l4 4M4 9h10a5.5 5.5 0 0 1 0 11h-3', redo: 'm16 5 4 4-4 4M20 9H10a5.5 5.5 0 0 0 0 11h3',
    link: 'M10 14a4 4 0 0 0 6 .5l3-3a4 4 0 0 0-6-6L12 7M14 10a4 4 0 0 0-6-.5l-3 3a4 4 0 0 0 6 6L12 17',
    table: 'M4 5h16v14H4zM4 10h16M4 14.5h16M10 5v14', image: 'M4 5h16v14H4zM4 16l5-5 4 4 3-3 4 4M15.5 8.5h.01', rule: 'M4 12h16M7 6h10M7 18h10',
    embed: 'M4 5h16v14H4zM4 9h16M8 13h8M8 16h5', toc: 'M4 6h.01M8 6h12M7 12h.01M11 12h9M7 18h.01M11 18h9', poll: 'M5 20V10M12 20V4M19 20v-7', search: 'M11 4.5a6.5 6.5 0 1 0 0 13 6.5 6.5 0 0 0 0-13M16 16l4 4',
    download: 'M12 4v11M7.5 10.5 12 15l4.5-4.5M5 20h14', left: 'M4 6h16M4 12h10M4 18h13', center: 'M4 6h16M7 12h10M5.5 18h13', right: 'M4 6h16M10 12h10M7 18h13',
    fill: 'M5 12l7-7 7 7-6 6a1.5 1.5 0 0 1-2 0zM5 12h14M9 2l3 3M20.5 16v4', erase: 'M9 19 4 14l9-9 6 6-8 8zM8 10l6 6M11 19h9', more: 'M6 12h.01M12 12h.01M18 12h.01', down: 'm7 10 5 5 5-5',
    full: 'M4 9V4h5M15 4h5v5M20 15v5h-5M9 20H4v-5', present: 'M3 4h18M5 4v11h14V4M12 15v3M8 21l4-3 4 3M10.5 7.5v4l3.5-2z',
    book: 'M12 6.5C9.5 4.7 6.5 4.5 4 5v13.5c2.5-.5 5.5-.3 8 1.5 2.5-1.8 5.5-2 8-1.5V5c-2.5-.5-5.5-.3-8 1.5zM12 6.5V20',
  };
  function icon(el, name) {
    const NS = 'http://www.w3.org/2000/svg', svg = document.createElementNS(NS, 'svg'), path = document.createElementNS(NS, 'path');
    const look = { viewBox: '0 0 24 24', width: 18, height: 18, fill: 'none', stroke: 'currentColor', 'stroke-width': name === 'more' ? 3 : 1.75, 'stroke-linecap': 'round', 'stroke-linejoin': 'round', 'aria-hidden': 'true' };
    for (const [k, v] of Object.entries(look)) svg.setAttribute(k, v);
    path.setAttribute('d', ICONS[name]);
    svg.append(path);
    svg.style.verticalAlign = 'middle';
    el.append(svg);
    return el;
  }
  function flyout(opener, parent, cls) {
    const box = document.createElement('div');
    box.className = cls;
    box.popover = 'auto';
    opener.popoverTargetElement = box;
    box.addEventListener('toggle', () => {
      if (!box.matches(':popover-open')) return;
      const at = opener.getBoundingClientRect(), size = box.getBoundingClientRect();
      box.style.left = Math.max(4, Math.min(at.left, innerWidth - size.width - 4)) + 'px';
      box.style.top = (at.bottom + size.height + 8 > innerHeight ? Math.max(4, at.top - size.height - 4) : at.bottom + 4) + 'px';
      box.querySelector('button:not(:disabled)')?.focus();
    });
    box.addEventListener('click', (e) => { if (e.target.closest('button')) box.hidePopover(); });
    parent.append(box);
    return box;
  }

  function importNotes(done) {
    return [done.max_rows > 0 && loc('Chỉ nhập {0} dòng đầu.', done.max_rows), done.max_cols > 0 && loc('Chỉ nhập {0} cột đầu.', done.max_cols),
      done.max_sheets > 0 && loc('Chỉ nhập {0} trang tính đầu.', done.max_sheets), done.unread > 0 && loc('{0} ô không đọc được nên để trống.', done.unread),
      done.long > 0 && loc('{0} ô quá dài nên bị cắt bớt.', done.long)]
      .filter(Boolean).map((text) => ' ' + text).join('');
  }

  window.Live = { icon, importNotes, flyout, connect, applyOps, invert, Outbox, netSkipped, recordsToOps, get connections() { return [...conns]; } };

  const liveDir = typeof document !== 'undefined' ? /^(.*\/)live@1\.js(?:[?#].*)?$/.exec(document.currentScript?.src || '')?.[1] : null;
  if (liveDir && typeof parent !== 'undefined' && parent !== self) {
    const js = document.createElement('script');
    js.src = liveDir + 'ai-bridge@1.js';
    const swap = document.createElement('script');
    swap.src = liveDir + 'theme-swap@1.js';
    const unsent = document.createElement('script');
    unsent.src = liveDir + 'unsent@1.js';
    const remind = document.createElement('script');
    remind.src = liveDir + 'remind@1.js';
    document.head.append(js, swap, unsent, remind);
  }

  if (typeof parent !== 'undefined' && parent !== self && typeof addEventListener === 'function') {
    addEventListener('keydown', (e) => {
      if (e.defaultPrevented || !(e.metaKey || e.ctrlKey) || e.altKey || e.shiftKey || String(e.key).toLowerCase() !== 'k') return;
      e.preventDefault();
      parent.postMessage({ k: 'quick-open' }, '*');
    });
  }
})();
(() => {
  globalThis.document?.addEventListener?.('keydown', (e) => {
    const by = { ArrowDown: 1, ArrowUp: -1, Home: 'first', End: 'last' }[e.key], menu = by && e.target?.closest?.('[role=menu]');
    if (!menu) return;
    const items = [...menu.querySelectorAll('[role=menuitem]:not(:disabled)')], i = items.indexOf(e.target);
    (by === 'first' ? items[0] : by === 'last' ? items.at(-1) : items[(i + by + items.length) % items.length])?.focus();
    e.preventDefault();
  });
})();
