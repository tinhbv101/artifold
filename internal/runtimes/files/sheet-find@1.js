(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const E = window.SheetEngine, X = window.SheetEdit, U = window.SheetUI, T = window.TextFind;
  const MAX_INPUT = 10000, POLL_MS = 50, SETTLE_MS = 8000;
  const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);
  const own = (o, k) => (isObj(o) && Object.hasOwn(o, k) ? o[k] : undefined);
  const isFormula = (v) => typeof v === 'string' && v.startsWith('=');
  const rankOf = (ax, id) => (ax?.rank.get(id) || 0) - 1;

  function inputOf(g, u, text) {
    if (text === '' && !u.formula) return { in: null };
    if (u.formula) {
      try {
        const v = isFormula(text) ? E.cellInput(g, u.tab, text) : null;
        return isFormula(v) ? { in: v } : { why: 'kind' };
      } catch (e) {
        return { why: e.kind === 'too_long' ? 'long' : 'kind' };
      }
    }
    if (typeof u.in === 'string') {
      const v = u.in.startsWith("'") || typeof E.parseInput(text) !== 'string' || /^[=']/.test(text) ? "'" + text : text;
      return [...v].length > MAX_INPUT ? { why: 'long' } : { in: v };
    }
    const shown = (v) => U.display(typeof v === 'number' ? { k: 'num', v } : { k: 'bool', v }, u.cell).text;
    const v = E.parseInput(text);
    return E.parseInput(u.text) === u.in && typeof v === typeof u.in && shown(v) === text ? { in: v } : { why: 'kind' };
  }
  function unitAt(S, tab, row, col, formulas) {
    const cell = own(own(S.state.rows, row), col), input = own(cell, 'in'), formula = isFormula(input) && formulas;
    const text = formula ? E.toA1Form(S.data, tab, input) : U.display(S.recalc?.values.get(E.cellKey(tab, row, col)), cell).text;
    return { key: `${row} ${col}`, id: row, tab, row, col, cell: cell ?? null, in: input ?? null, text, formula, result: !formula && (isFormula(input) || (input ?? null) === null) };
  }
  function spliced(text, spans, to) {
    let out = '', at = 0;
    for (const { start, end } of spans.slice().sort((a, b) => a.start - b.start)) out += text.slice(at, start) + to, at = end;
    return out + text.slice(at);
  }
  function plan(S, found, to, whyOf) {
    const left = new Map(), by = new Map(), fields = new Map();
    for (const m of found) by.set(m.unit.key, [...(by.get(m.unit.key) || []), m]);
    for (const list of by.values()) {
      const { unit: u } = list[0], now = unitAt(S, u.tab, u.row, u.col, u.formula), same = X.same(now.in, u.in) && now.text === u.text;
      const why = !same || S.data.rows.get(u.tab)?.rank.get(u.row) === undefined || S.data.cols.get(u.tab)?.rank.get(u.col) === undefined ? 'changed' : whyOf(now);
      const got = why ? { why } : inputOf(S.data, now, spliced(u.text, list, E.nfc(to)));
      if (got.why) {
        for (const m of list) left.set(m, got.why);
        continue;
      }
      const next = { ...now.cell, in: got.in };
      if (got.in === null) delete next.in;
      fields.set(u.row, { ...fields.get(u.row), [u.col]: Object.keys(next).length ? next : null });
    }
    return { left, ops: [...fields].map(([id, f]) => ({ op: 'patch', coll: 'rows', id, fields: f, if_seq: S.live.seq })) };
  }

  function create(S) {
    const cache = new WeakMap(), paint = T.marker();
    let picked = null, boxes = { state: null, list: [] }, mine = null, start = null;
    const seen = (tab) => S.grid.rows.get(tab) !== S.data.rows.get(tab);
    function locked(u) {
      if (boxes.state !== S.state || boxes.me !== S.me) boxes = { state: S.state, me: S.me, list: window.SheetExtras?.lockedBoxes(S.data, S.state, S.me) || [] };
      const r = rankOf(S.data.rows.get(u.tab), u.row), c = rankOf(S.data.cols.get(u.tab), u.col);
      return boxes.list.some((x) => x.tab === u.tab && window.SheetExtras.inBox(x.b, r, c));
    }
    const why = (u) => (seen(u.tab) ? 'view' : locked(u) ? 'locked' : u.result ? 'formula' : '');
    function pick() {
      if (!S.tab || !S.sel) return null;
      const b = S.box(), ids = (ax, from, to) => new Set(ax.ids.slice(from, to + 1));
      return { tab: S.tab, many: b.t < b.b || b.l < b.r, rows: ids(S.grid.rows.get(S.tab), b.t, b.b), cols: ids(S.grid.cols.get(S.tab), b.l, b.r) };
    }
    function repick() {
      const now = pick();
      if (now && (now.many || !picked)) picked = now;
    }
    const known = (rec, u) => {
      if (!cache.has(rec)) cache.set(rec, new Map());
      const mineOf = cache.get(rec), old = mineOf.get(u.col);
      if (old && old.text === u.text && old.formula === u.formula && old.tab === u.tab && old.in === u.in) return old;
      mineOf.set(u.col, u);
      return u;
    };
    function* units({ scope, formulas }) {
      const tabs = scope === 'all' ? S.grid.tabs.map((t) => t.id) : [scope === 'sel' ? picked?.tab : S.tab];
      for (const tab of tabs) {
        const rows = S.grid.rows.get(tab), cols = S.grid.cols.get(tab);
        if (!rows || !cols) continue;
        const colIds = scope === 'sel' ? cols.ids.filter((id) => picked.cols.has(id)) : cols.ids;
        for (const row of rows.ids) {
          if (scope === 'sel' && !picked.rows.has(row)) continue;
          const rec = S.state.rows[row];
          for (const col of colIds) {
            const u = unitAt(S, tab, row, col, formulas);
            if (u.text || start?.key === u.key) yield known(rec, u);
          }
          yield null;
        }
      }
    }
    const nameOf = (u) => {
      const at = E.colName(rankOf(S.data.cols.get(u.tab), u.col) + 1) + (rankOf(S.data.rows.get(u.tab), u.row) + 1);
      return S.data.tabs.length > 1 ? `${S.data.tabs.find((t) => t.id === u.tab)?.name} · ${at}` : at;
    };
    async function settled() {
      const until = Date.now() + SETTLE_MS;
      while (S.live.outbox.pending && Date.now() < until) await new Promise((ok) => setTimeout(ok, POLL_MS));
      return !S.live.outbox.pending;
    }
    async function replace(found, to) {
      if (!(await settled())) throw new Error(loc('Các thay đổi trước chưa lưu xong. Hãy thử lại sau.'));
      const { ops, left } = plan(S, found, to, why), lost = [], was = S.lastUndo;
      const grow = (m) => (left.has(m) ? 0 : to.length + m.start - m.end);
      if (!ops.length) return { left, grow };
      const sent = S.act(ops, { unit: loc('dòng'), lostOut: lost });
      const entry = S.lastUndo !== was ? S.lastUndo : null;
      if (entry) mine = entry;
      await sent;
      const gone = new Set(entry ? lost : ops.map((o) => o.id));
      for (const m of found) {
        const u = m.unit;
        if (!left.has(m) && gone.has(u.row)) left.set(m, X.same(unitAt(S, u.tab, u.row, u.col, u.formula).in, u.in) ? 'refused' : 'changed');
      }
      return { left, grow };
    }
    const ui = T.create({
      scopes: [['tab', loc('Trang tính này')], ['all', loc('Mọi trang tính')], ['sel', loc('Vùng đang chọn')]],
      scoped: (v) => v === 'sel' && repick(),
      units, why, replace,
      place: nameOf,
      start: () => start,
      go({ unit: u }) {
        if (S.tab !== u.tab) S.switchTab(u.tab);
        const r = rankOf(S.grid.rows.get(u.tab), u.row), c = rankOf(S.grid.cols.get(u.tab), u.col);
        if (S.tab === u.tab && r >= 0 && c >= 0) S.select(r, c);
      },
      canReplace: () => (!S.me?.canEdit || S.thumb ? null : seen(S.tab) ? loc('Hãy tắt chế độ xem đang lọc để thay thế.') : true),
      canUndo: () => Boolean(mine?.changes.length) && S.lastUndo === mine,
      undo() {
        const { ops, skipped } = X.revert(mine, S.state, 'undo');
        S.undoRedo('undo');
        return { done: ops.length > 0, left: skipped };
      },
      toast: S.toast,
      mark: (found, now, alive, breathe) => paint.show(found, now, (u) => (u.tab === S.tab ? S.cellNode(u.key) : null), alive, breathe),
      unmark: () => paint.clear(),
      leave() {
        picked = pick();
        start = S.sel ? { key: `${S.grid.rows.get(S.tab).ids[S.sel.r1]} ${S.grid.cols.get(S.tab).ids[S.sel.c1]}`, at: 0 } : null;
        return '';
      },
      back: () => S.focusGrid(),
    });
    S.root.append(ui.el);
    return ui;
  }

  window.SheetFind = { unitAt, inputOf, plan, create };
})();
