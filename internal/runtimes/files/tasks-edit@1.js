(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);
  const byKey = (a, b) => (a.at < b.at ? -1 : a.at > b.at ? 1 : a.id < b.id ? -1 : a.id > b.id ? 1 : 0);
  const PAGE = /[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/;
  const PUNCT = '!"#$%&\'()*+,-./:;<=>?@[\\]^_`{|}~';

  function ordered(st) {
    const recs = (coll) => (isObj(st?.[coll]) ? Object.entries(st[coll]).filter(([, d]) => isObj(d)) : []);
    const cols = recs('columns').map(([id, d]) => ({ ...d, id, at: String(d.at ?? ''), cards: [] })).sort(byKey);
    const known = new Map(cols.map((c) => [c.id, c]));
    for (const [id, d] of recs('cards')) {
      const col = known.get(d.column) || cols[0];
      if (col) col.cards.push({ ...d, id, at: String(d.at ?? '') });
    }
    cols.forEach((c) => c.cards.sort(byKey));
    return cols;
  }

  function slotKeys(list, index, keys) {
    const a = index > 0 ? list[index - 1].at : '', b = index < list.length ? list[index].at : '';
    try {
      return { at: keys.keyBetween(a, b), others: [] };
    } catch (_) {
      const ks = keys.rekey(list.length + 1);
      const others = list.map((x, j) => ({ id: x.id, at: ks[j >= index ? j + 1 : j] })).filter((x, j) => x.at !== list[j].at);
      return { at: ks[index], others };
    }
  }

  function moveIn(list, id, slot, keys, coll, extra) {
    const from = list.findIndex((x) => x.id === id);
    const rest = from >= 0 ? list.filter((x) => x.id !== id) : list;
    const index = Math.max(0, Math.min(rest.length, from >= 0 && from < slot ? slot - 1 : slot));
    if (from === index && !extra) return [];
    const { at, others } = slotKeys(rest, index, keys);
    const ops = others.map((o) => ({ op: 'patch', coll, id: o.id, fields: { at: o.at } }));
    ops.push({ op: 'patch', coll, id, fields: { ...(extra || {}), at } });
    return ops;
  }

  function findCard(cols, id) {
    for (const c of cols) {
      const i = c.cards.findIndex((k) => k.id === id);
      if (i >= 0) return { col: c, index: i, card: c.cards[i] };
    }
    return null;
  }

  function moveCardOps(cols, id, toCol, slot, keys) {
    const src = findCard(cols, id), dest = cols.find((c) => c.id === toCol);
    if (!src || !dest) return [];
    const extra = src.card.column !== toCol ? { column: toCol } : null;
    const list = src.col === dest ? dest.cards : dest.cards.concat();
    return moveIn(list, id, slot, keys, 'cards', extra);
  }

  function stepOps(cols, id, dir, keys) {
    const src = findCard(cols, id);
    if (!src) return [];
    if (dir === 'up') return src.index > 0 ? moveCardOps(cols, id, src.col.id, src.index - 1, keys) : [];
    if (dir === 'down') return src.index < src.col.cards.length - 1 ? moveCardOps(cols, id, src.col.id, src.index + 2, keys) : [];
    const ci = cols.indexOf(src.col) + (dir === 'left' ? -1 : 1);
    if (ci < 0 || ci >= cols.length) return [];
    return moveCardOps(cols, id, cols[ci].id, Math.min(src.index, cols[ci].cards.length), keys);
  }

  const moveColumnOps = (cols, id, slot, keys) => moveIn(cols, id, slot, keys, 'columns', null);

  function newColumnOps(cols, id, title, keys) {
    const { at, others } = slotKeys(cols, cols.length, keys);
    return [...others.map((o) => ({ op: 'patch', coll: 'columns', id: o.id, fields: { at: o.at } })), { op: 'set', coll: 'columns', id, data: { at, title } }];
  }

  function newCardOps(cols, colId, id, title, keys) {
    const col = cols.find((c) => c.id === colId);
    if (!col) return [];
    const { at, others } = slotKeys(col.cards, col.cards.length, keys);
    return [...others.map((o) => ({ op: 'patch', coll: 'cards', id: o.id, fields: { at: o.at } })), { op: 'set', coll: 'cards', id, data: { column: colId, at, title } }];
  }

  const pad = (n) => String(n).padStart(2, '0');
  const ymd = (d) => `${d.getUTCFullYear()}-${pad(d.getUTCMonth() + 1)}-${pad(d.getUTCDate())}`;
  function addDays(date, n) {
    const [y, m, d] = String(date).split('-').map(Number);
    return ymd(new Date(Date.UTC(y, m - 1, d + n)));
  }
  const localToday = (now = new Date()) => `${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())}`;

  function monthGrid(year, month, cards) {
    const first = new Date(Date.UTC(year, month - 1, 1)), days = new Date(Date.UTC(year, month, 0)).getUTCDate();
    const offset = (first.getUTCDay() + 6) % 7, n = Math.ceil((offset + days) / 7) * 7;
    const byDay = new Map();
    for (const c of cards) if (typeof c.due === 'string') byDay.set(c.due, [...(byDay.get(c.due) || []), c]);
    const weeks = [];
    for (let i = 0; i < n; i++) {
      const d = new Date(Date.UTC(year, month - 1, 1 - offset + i)), date = ymd(d);
      if (i % 7 === 0) weeks.push([]);
      weeks[weeks.length - 1].push({ date, day: d.getUTCDate(), inMonth: d.getUTCMonth() === month - 1, cards: byDay.get(date) || [] });
    }
    return weeks;
  }

  function dueState(due, today, done) {
    if (done || typeof due !== 'string' || !due) return '';
    if (due < today) return 'overdue';
    if (due === today) return 'today';
    return due <= addDays(today, 3) ? 'soon' : '';
  }

  function filterCards(cards, f, today, done) {
    const list = (v) => (Array.isArray(v) ? v : []);
    return cards.filter((c) => {
      if (f.assignee === 'none' ? list(c.assignees).length : f.assignee && !list(c.assignees).includes(f.assignee)) return false;
      if (f.label && !list(c.labels).includes(f.label)) return false;
      const due = typeof c.due === 'string' ? c.due : '';
      switch (f.due) {
        case 'overdue': return !done && Boolean(due) && due < today;
        case 'today': return due === today;
        case 'week': return Boolean(due) && due >= today && due <= addDays(today, 6);
        case 'none': return !due;
      }
      return true;
    });
  }

  const validHref = (h) => typeof h === 'string' && h.length <= 2000 && !/[\s"<>]/.test(h) && /^(https?:\/\/|mailto:)/i.test(h);
  const sameMarks = (a, b) => a.b === b.b && a.i === b.i && a.c === b.c && a.a === b.a;
  function normalize(runs) {
    const out = [];
    for (const r of runs) {
      if (!r.t) continue;
      const last = out[out.length - 1];
      if (last && sameMarks(last, r)) last.t += r.t;
      else out.push({ ...r });
    }
    return out;
  }

  function closing(s, from, open, close) {
    let depth = 0;
    for (let k = from; k < s.length; k++) {
      if (s[k] === '\\') k++;
      else if (s[k] === open) depth++;
      else if (s[k] === close && depth-- === 0) return k;
    }
    return -1;
  }

  function parseInline(src) {
    const runs = [], st = { b: false, i: false };
    const add = (t, code, href) => {
      if (!t) return;
      const r = { t };
      if (st.b) r.b = 1;
      if (st.i) r.i = 1;
      if (code) r.c = 1;
      if (href) r.a = href;
      runs.push(r);
    };
    const parse = (s, href) => {
      let buf = '';
      const flush = () => { add(buf, false, href); buf = ''; };
      for (let k = 0; k < s.length;) {
        const c = s[k];
        if (c === '\\' && k + 1 < s.length && PUNCT.includes(s[k + 1])) {
          buf += s[k + 1];
          k += 2;
        } else if (c === '`') {
          let n = 1;
          while (s[k + n] === '`') n++;
          const end = s.indexOf('`'.repeat(n), k + n);
          if (end < 0) { buf += s.slice(k, k + n); k += n; continue; }
          flush();
          let code = s.slice(k + n, end);
          if (n > 1 && code.length >= 2 && code[0] === ' ' && code.endsWith(' ')) code = code.slice(1, -1);
          add(code, true, href);
          k = end + n;
        } else if (c === '*') {
          flush();
          if (s[k + 1] === '*') st.b = !st.b, k += 2;
          else st.i = !st.i, k++;
        } else if (c === '[' && !href) {
          const close = closing(s, k + 1, '[', ']');
          const paren = close >= 0 && s[close + 1] === '(' ? closing(s, close + 2, '(', ')') : -1;
          if (paren < 0) { buf += c; k++; continue; }
          flush();
          const link = s.slice(close + 2, paren).trim();
          parse(s.slice(k + 1, close), validHref(link) ? link : '');
          k = paren + 1;
        } else {
          buf += c;
          k++;
        }
      }
      flush();
    };
    parse(String(src || ''), '');
    return normalize(runs);
  }

  const esc = (s) => String(s).replace(/[\\*_`[\]]/g, (c) => '\\' + c);
  const codeSpan = (s) => (s.includes('`') ? '`` ' + s + ' ``' : '`' + s + '`');
  function inlineMd(runs) {
    let out = '', b = false, i = false;
    for (const r of normalize(Array.isArray(runs) ? runs.filter((x) => isObj(x) && typeof x.t === 'string') : [])) {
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

  const pageId = (text) => String(text || '').toLowerCase().match(PAGE)?.[0] || null;
  const isDone = (col) => (col.done === 0 || col.done === 1 ? col.done === 1 : String(col.title || '').trim().toLowerCase() === 'xong');
  const doneOps = (col) => [{ op: 'patch', coll: 'columns', id: col.id, fields: { done: isDone(col) ? 0 : 1 } }];

  const SEG = '[A-Za-z0-9_][A-Za-z0-9_.-]*';
  const GH_PATH = new RegExp('^/(' + SEG + '/' + SEG + ')/pull/([0-9]{1,9})$');
  const GL_PATH = new RegExp('^/((?:' + SEG + '/)+' + SEG + ')/-/merge_requests/([0-9]{1,9})$');
  function forgeLink(text) {
    let u;
    try { u = new URL(String(text || '').trim()); } catch (_) { return null; }
    if (u.protocol !== 'https:' || u.username || u.password || !u.host) return null;
    const host = u.host.toLowerCase(), path = u.pathname.replace(/\/$/, '');
    const m = (host === 'github.com' ? GH_PATH : GL_PATH).exec(path);
    if (!m || m[1].includes('..')) return null;
    return { url: 'https://' + host + path, label: m[1] + (host === 'github.com' ? '#' : '!') + m[2] };
  }
  const FORGE_STATE = { open: loc('Đang mở'), merged: loc('Đã gộp'), closed: loc('Đã đóng') };
  const FORGE_CI = { success: 'CI ✓', failure: 'CI ✗', pending: 'CI …' };
  function forgeBadge(st) {
    if (!isObj(st)) return { text: loc('Chưa có trạng thái'), tone: '' };
    if (st.error && !st.state) return { text: loc('Không đọc được'), tone: 'err' };
    const parts = [FORGE_STATE[st.state] || loc('Không rõ')];
    if (FORGE_CI[st.ci]) parts.push(FORGE_CI[st.ci]);
    if (st.approvals > 0) parts.push(st.approvals + loc(' duyệt'));
    const tone = st.state === 'merged' ? 'merged' : st.state === 'closed' ? 'closed' : st.ci === 'failure' ? 'fail' : 'open';
    return { text: parts.join(' · '), tone };
  }

  const strList = (v) => (Array.isArray(v) ? v.filter((x) => typeof x === 'string') : []);
  const dateOf = (v) => (typeof v === 'string' ? v : '');
  function timelineItems(cards) {
    return cards.map((c) => ({
      id: c.id, title: c.title, start: dateOf(c.start) || dateOf(c.due), end: dateOf(c.due) || dateOf(c.start), milestone: c.milestone === 1, deps: strList(c.deps),
    }));
  }
  function timelineFields(card, start, end) {
    const point = start === end;
    return { start: point ? (card.due ? null : start) : start, due: card.due || !point ? end : null };
  }
  function deleteCardOps(st, id) {
    const ops = [{ op: 'delete', coll: 'cards', id }];
    for (const [k, c] of Object.entries(isObj(st?.cards) ? st.cards : {})) {
      if (!isObj(c) || k === id || !strList(c.deps).includes(id)) continue;
      const rest = strList(c.deps).filter((d) => d !== id);
      ops.push({ op: 'patch', coll: 'cards', id: k, fields: { deps: rest.length ? rest : null } });
    }
    return ops;
  }

  const MAX_AWAY = 400, HALVES = ['', 'morning', 'afternoon', 'whole'];
  function awayOn(days, start, due, today) {
    if (!isObj(days) || !dateOf(due) || due < today) return '';
    if (HALVES[days[due]]) return HALVES[days[due]];
    if (!dateOf(start) || start > due) return '';
    const span = [];
    for (let d = start > today ? start : today; d <= due; d = addDays(d, 1)) if (span.push(d) > MAX_AWAY) return '';
    const work = span.filter((d) => new Date(d).getUTCDay() % 6 !== 0);
    return (work.length ? work : span).every((d) => days[d] === 3) ? 'all' : '';
  }

  window.TasksEdit = {
    awayOn,
    timelineItems, timelineFields, deleteCardOps,
    ordered, findCard, moveCardOps, stepOps, moveColumnOps, newColumnOps, newCardOps, monthGrid, dueState, filterCards,
    addDays, localToday, parseInline, inlineMd, validHref, pageId, isDone, doneOps, forgeLink, forgeBadge,
  };
})();
