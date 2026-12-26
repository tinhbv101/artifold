(() => {
  const K = window.__wbCore;
  const SIZES = { small: 14, body: 16, large: 28, title: 48, huge: 96 };
  const LH = 1.35, CHAR = 0.55, MINZ = 0.1, MAXZ = 4, TITLE = 28, EDGE = 8, NEAR = 6, STUB = 24, STRAIGHT = 44;
  const GRIP_CLOSE_PX = 48;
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
  const TYPES = Object.create(null), SHAPES = Object.create(null), DECOR = [], HIT_FRAMES = [];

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

  const MAX_OPS = 100, MAX_BYTES = 900000, MAX_REBASES = 5;
  const opIds = (ops) => [...new Set(ops.map((o) => o.id))];

  function rebased(state, ops, guard) {
    let st = state;
    const out = [];
    for (const o of ops) {
      let op = o;
      if (o.rebase) {
        const fields = o.rebase(st[o.coll]?.[o.id]);
        if (!isObj(fields)) continue;
        op = guard ? { ...o, fields, if_seq: guard(o.id) } : { ...o, fields };
      }
      st = applyOps(st, [op]).state;
      out.push(op);
    }
    return { state: st, ops: out };
  }
  const wireOp = ({ rebase, group, tries, hold, ...o }) => o;

  // Local edits not yet confirmed by the stream: queued -> in flight (one batch) -> acked (until the stream reaches its seq).
  function Outbox(server, seq = 0) {
    let queue = [], inflight = null, acked = [];
    const touched = new Map();
    const sentOps = () => [...acked.flatMap((b) => b.ops), ...(inflight || [])];
    const pendingOps = () => (queue.some((o) => o.rebase) ? [...sentOps(), ...rebased(applyOps(server, sentOps()).state, queue).ops] : [...sentOps(), ...queue]);
    function guardSeq(id) {
      const on = acked.filter((b) => b.ops.some((o) => o.id === id));
      return on.every((b) => b.ops.every((o) => o.id !== id || o.if_seq != null)) ? Math.max(seq, ...on.map((b) => b.seq)) : seq;
    }
    const release = (ids) => { queue = queue.map((o) => (o.hold != null && (!ids || ids.has(o.hold)) ? { ...o, hold: null } : o)); };
    function prune() {
      const done = acked.filter((b) => b.seq <= seq);
      acked = acked.filter((b) => b.seq > seq);
      return opIds(done.flatMap((b) => b.ops));
    }
    return {
      get seq() { return seq; },
      get pending() { return sentOps().length + queue.length; },
      get busy() { return inflight !== null; },
      view: () => applyOps(server, pendingOps()).state,
      unsentOps: () => [...(inflight || []), ...queue],
      conflict(id) {
        const ops = inflight || [], hit = ops.find((o) => o.rebase && o.id === id);
        if (!hit || (hit.tries || 0) >= MAX_REBASES) return null;
        inflight = null;
        const hold = (touched.get(id) ?? -Infinity) > hit.if_seq ? null : id;
        queue = ops.map((o) => (o.rebase ? { ...o, tries: (o.tries || 0) + 1, hold } : o)).concat(queue);
        return opIds(ops);
      },
      push(ops) {
        for (const o of ops) {
          let last = -1;
          for (let i = queue.length - 1; i >= 0; i--) if (queue[i].coll === o.coll && queue[i].id === o.id) { last = i; break; }
          const prev = queue[last];
          // Only queued ops merge; a patch folds into the queued patch or set of the same record.
          if (prev?.op === 'patch' && (o.rebase || prev.rebase)) queue.push(o);
          else if (o.op === 'patch' && isObj(o.fields) && prev?.op === 'patch') queue[last] = { ...prev, fields: dict({ ...prev.fields, ...o.fields }) };
          else if (o.op === 'patch' && isObj(o.fields) && prev?.op === 'set' && isObj(prev.data)) {
            queue[last] = { ...prev, data: applyOps({ c: { r: prev.data } }, [{ op: 'patch', coll: 'c', id: 'r', fields: o.fields }]).state.c.r };
          } else queue.push(o);
        }
      },
      take(max = MAX_OPS) {
        if (inflight || !queue.length) return null;
        const blocked = new Set(), groups = new Set();
        const isBlocked = (o) => o.hold != null || blocked.has(o.id) || groups.has(o.group);
        const sameGroup = (i) => i > 0 && i < ready.length && ready[i].group != null && ready[i].group === ready[i - 1].group;
        for (let grew = true; grew;) {
          grew = false;
          for (const o of queue) {
            if (!isBlocked(o) || (blocked.has(o.id) && (o.group == null || groups.has(o.group)))) continue;
            blocked.add(o.id);
            if (o.group != null) groups.add(o.group);
            grew = true;
          }
        }
        const ready = queue.filter((o) => !isBlocked(o));
        let n = Math.min(max, ready.length);
        while (n > 1 && JSON.stringify(ready.slice(0, n).map(wireOp)).length > MAX_BYTES) n = Math.ceil(n / 2);
        while (sameGroup(n)) n--;
        if (!n) do n++; while (sameGroup(n));
        const pick = new Set(ready.slice(0, n));
        queue = queue.filter((o) => !pick.has(o));
        const ops = rebased(applyOps(server, sentOps()).state, [...pick], guardSeq).ops;
        inflight = ops.length ? ops : null;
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
        const named = (o) => Boolean(bad?.has(o.id)), groups = new Set();
        for (const o of [...ops.filter((x) => !bad || named(x)), ...queue.filter(named)]) if (o.group != null) groups.add(o.group);
        const gone = (o) => named(o) || groups.has(o.group);
        const keep = bad ? ops.filter((o) => !gone(o)) : [];
        const dropped = ops.filter((o) => !bad || gone(o)).concat(queue.filter(gone));
        queue = keep.concat(queue.filter((o) => !gone(o)));
        return opIds(dropped);
      },
      // Edit rights lost: nothing unsent may stay on screen.
      dropAll(keep = () => false) {
        const all = (inflight || []).concat(queue), dropped = all.filter((o) => !keep(o));
        inflight = null;
        queue = all.filter(keep);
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
        for (const o of ops) touched.set(o.id, at);
        release(new Set(ops.map((o) => o.id)));
        return prune();
      },
      reset(next, at) {
        server = next;
        seq = at;
        touched.clear();
        release(null);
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

  // Server skipped ids that a set in the same batch did not bring back.
  function netSkipped(ops, skipped) {
    const made = new Set(ops.filter((o) => o.op === 'set').map((o) => o.id));
    return [...new Set(skipped.filter((id) => !made.has(id)))];
  }
  Object.assign(K, { LH, MINZ, MAXZ, TITLE, EDGE, NEAR, STUB, STRAIGHT, GRIP_CLOSE_PX, FILLS, STROKES, HEX, IMG, KINDS, NORMAL, ROUTES,
    CURVE_STEPS, MAX_WAY, HEAD_KINDS, MSG, FLUSH_MS, MAX_PEN, PRESENCE_MS, HEARTBEAT_MS, PEER_TTL, PUBLIC_TTL, MAX_RETRY, TYPES, SHAPES,
    DECOR, HIT_FRAMES, num, isObj, str, clamp, dict, fontPx, colorOf, applyOps, invert, opIds, wireOp, Outbox, recordsToOps, zOrder,
    parseInline, layoutText, netSkipped });
})();
