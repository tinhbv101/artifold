const plain = (v) => JSON.parse(JSON.stringify(v));
const SEAM = 500;

export class DocServer {
  constructor({ D, L }, blocks) {
    Object.assign(this, { D, L, state: { blocks }, seq: 1, ids: new Map(), moves: [], dead: new Map() });
  }
  since(seq) { return this.moves.filter((m) => m.seq > seq).slice(-101); }
  seam(runs, end) {
    const { D } = this, n = D.lengthOf(runs);
    return D.normalize((end ? D.sliceRuns(runs, Math.max(0, n - SEAM)) : D.sliceRuns(runs, 0, SEAM)).map(({ t, s, k }) => (s ? { t, s, k } : { t })));
  }
  move(o, was, now, rest, named) {
    const { D } = this, [tab, num] = (o.op_id || '').split('.'), text = (b) => D.normalize(b?.runs);
    if (o.op === 'join' ? now === was : was[o.to] || !now[o.to]) return null;
    const m = { op: o.op, coll: o.coll, id: o.id, to: o.to, seq: this.seq + 1, tab, num: parseInt(num, 36) || 0, ...(rest?.length ? { rest } : {}), ...(named && named !== (o.op === 'join' ? o.to : o.id) ? { named, made: o.seen } : {}) };
    if (!text(o.op === 'join' ? was[o.id] : now[o.to]).length && !rest?.length) return { ...m, bare: true };
    if (o.op === 'split') return m;
    const own = D.lengthOf(was[o.to].runs), all = now[o.to].runs, added = D.lengthOf(was[o.id].runs);
    return { ...m, head: this.seam(D.sliceRuns(all, 0, D.lengthOf(all) - added), true), tail: this.seam(D.sliceRuns(all, own), false) };
  }
  apply(who, ops) {
    const { D, L } = this, before = this.state.blocks, fresh = [], quiet = [], repeated = {}, skipped = [], skippedOps = [], unfollowed = [], told = [];
    let applied = false;
    for (const o of ops) {
      if (o.op_id && this.ids.has(who + o.op_id)) {
        repeated[o.op_id] = this.ids.get(who + o.op_id);
        continue;
      }
      const was = this.state.blocks, log = { moves: this.moves.slice(-101).concat(told.filter((m) => !m.bare)), into: (id) => this.dead.get(id) };
      const { ops: list, lost, rest, named } = o.coll === 'blocks' ? D.follow(was, o, log) : { ops: [o] }, r = list && L.applyOps(this.state, list, D.mergeField);
      if (!list || r.skipped.length) {
        skipped.push(o.op === 'split' ? o.to : o.id);
        if (o.op === 'join' && o.op_id && !was[o.id] && this.dead.has(o.id)) {
          const [tab, num] = o.op_id.split('.');
          told.push({ op: 'join', coll: o.coll, id: o.id, to: list?.[0].to ?? o.to, ...(list?.[0].to && list[0].to !== o.to ? { named: o.to, made: o.seen } : {}), seq: this.seq + 1, tab, num: parseInt(num, 36) || 0, done: true });
        }
        if (o.op_id) skippedOps.push(o.op_id);
        continue;
      }
      this.state = plain(r.state);
      const acts = list.some((x) => x.op !== 'split' || !was[x.to]);
      applied ||= acts;
      if (lost) unfollowed.push(o.op_id);
      for (const id of Object.keys(this.state.blocks)) this.dead.delete(id);
      for (const p of list.filter((x) => x.to)) {
        const m = this.move({ ...p, op_id: o.op_id }, was, r.state.blocks, rest, named);
        if (!m) continue;
        told.push(m);
        if (m.op === 'join' && !m.bare) this.dead.set(m.id, m.to);
      }
      if (o.op_id) (acts ? fresh : quiet).push(o.op_id);
    }
    const now = this.state.blocks;
    for (const id of quiet) this.ids.set(who + id, this.seq);
    const touched = [...new Set([...Object.keys(before), ...Object.keys(now)])].filter((id) => before[id] !== now[id] && JSON.stringify(before[id]) !== JSON.stringify(now[id]));
    let batch = null;
    if (applied) {
      this.seq++;
      for (const id of fresh) this.ids.set(who + id, this.seq);
      for (const m of told) if (m.op === 'join' && !m.done && this.dead.get(m.id) !== m.to && !told.some((k) => k.op === 'split' && k.to === m.id && k.id === m.to)) Object.assign(m, { bare: true, head: undefined, tail: undefined });
      this.moves.push(...told.filter((m) => !m.bare));
      batch = plain({ seq: this.seq, op_ids: fresh, moves: told, ops: touched.map((id) => (now[id] ? { op: 'set', coll: 'blocks', id, data: now[id] } : { op: 'delete', coll: 'blocks', id })) });
    }
    if (!batch) this.moves.push(...told.filter((m) => m.done).map((m) => ({ ...m, seq: this.seq })));
    const reply = { seq: this.seq, skipped, skipped_ops: skippedOps, ...(unfollowed.length ? { unfollowed } : {}), ...(Object.keys(repeated).length ? { repeated } : {}) };
    return { reply, batch, changed: Object.fromEntries(touched.map((id) => [id, now[id] ?? null])) };
  }
}
