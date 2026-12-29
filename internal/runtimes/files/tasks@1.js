(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const SELF = document.currentScript?.src || '';
  const T = window.TasksEdit, E = window.SheetEngine, C = window.DesignComments;
  const COLORS = { yellow: loc('Vàng'), peach: loc('Cam đào'), pink: loc('Hồng'), green: loc('Xanh lá'), blue: loc('Xanh dương'), purple: loc('Tím'), white: loc('Trắng') };
  const VIEWS = [['board', loc('Bảng')], ['list', loc('Danh sách')], ['cal', loc('Lịch')], ['time', loc('Dòng thời gian')]];
  const DUE = [['', loc('Mọi hạn')], ['overdue', loc('Quá hạn')], ['today', loc('Hôm nay')], ['week', loc('7 ngày tới')], ['none', loc('Chưa có hạn')]];
  const WEEKDAYS = ['T2', 'T3', 'T4', 'T5', 'T6', 'T7', 'CN'];
  const DUE_TEXT = { overdue: loc('Quá hạn'), today: loc('Hôm nay'), soon: loc('Sắp đến hạn') };
  const ID = /^[A-Za-z0-9_.~:@+-]{1,40}$/;
  const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);
  const list = (v) => (Array.isArray(v) ? v : []);
  const str = (v) => (typeof v === 'string' ? v : '');

  function h(tag, cls, parent, text) {
    const el = document.createElement(tag);
    if (cls) el.className = cls;
    if (text != null) el.textContent = text;
    if (parent) parent.append(el);
    return el;
  }
  function button(cls, parent, text, label) {
    const b = h('button', cls, parent, text);
    b.type = 'button';
    if (label) b.setAttribute('aria-label', label), b.title = label;
    return b;
  }
  function select(cls, parent, label, options, value) {
    const s = h('select', cls, parent);
    s.setAttribute('aria-label', label);
    for (const [v, t] of options) Object.assign(h('option', '', s, t), { value: v });
    s.value = value;
    return s;
  }
  function runsNode(parent, runs) {
    for (const r of list(runs)) {
      if (!isObj(r) || typeof r.t !== 'string') continue;
      let n = document.createTextNode(r.t);
      const wrap = (tag) => { const w = document.createElement(tag); w.append(n); n = w; };
      if (r.c) wrap('code');
      if (r.i) wrap('em');
      if (r.b) wrap('strong');
      if (r.a && T.validHref(r.a)) {
        const a = Object.assign(document.createElement('a'), { href: r.a, target: '_blank', rel: 'noopener noreferrer' });
        a.append(n);
        n = a;
      }
      parent.append(n);
    }
  }
  const initials = (name) => (str(name).trim().split(/\s+/).map((w) => w[0]).join('').slice(0, 2) || '?').toUpperCase();
  const fmtDate = (d) => (d ? d.split('-').reverse().join('/') : '');

  function init() {
    const root = document.getElementById('tasks');
    if (!root || !T || !E || !window.Live) return;
    root.classList.add('tk-on');
    const keys = { keyBetween: E.keyBetween, rekey: E.rekey };
    let state = {}, me = null, ready = false, final = false, people = [], away = { today: '', days: {} }, hours = null, view = 'board', idN = 0;
    let filter = { assignee: '', label: '', due: '' }, openId = null, tellAway = null, panelDirty = false, pressing = false, pressEnd = 0, drag = null, pendingRender = false, menuOpen = false;
    let wantCard = location.hash.startsWith('#card=') ? decodeURIComponent(location.hash.slice(6)) : null, wantThread = null;
    let forge = {}, forgeAsked = false, repaint = false;
    const drafts = new Map();
    const base = location.pathname.split('/').slice(0, 3).join('/');
    const now = new Date();
    let month = { y: now.getFullYear(), m: now.getMonth() + 1 };
    const prefix = Math.random().toString(36).slice(2, 8);
    const canEdit = () => Boolean(me?.canEdit && !final);
    const member = () => Boolean(me && me.id > 0 && !final);
    const canComment = () => canEdit() || (member() && Boolean(me.canComment));
    const newId = () => `${me?.client || prefix}:${prefix}${++idN}`.slice(0, 40).replace(/[^A-Za-z0-9_.~:@+-]/g, '');
    const cols = () => T.ordered(state);
    const card = (id) => (isObj(state.cards?.[id]) ? { ...state.cards[id], id } : null);
    const labels = () => Object.entries(isObj(state.labels) ? state.labels : {}).filter(([, l]) => isObj(l)).map(([id, l]) => ({ ...l, id }));
    const person = (id) => people.find((p) => p.id === id) || (me && me.id === id ? { id, name: me.name } : null);
    const today = () => T.localToday();

    const bar = h('div', 'tk-bar', root);
    const views = h('div', 'tk-views', bar);
    views.setAttribute('role', 'group');
    views.setAttribute('aria-label', loc('Chế độ xem'));
    const viewBtns = VIEWS.map(([v, t]) => {
      const b = button('tk-btn', views, t);
      b.dataset.view = v;
      b.addEventListener('click', () => { view = v; render(); });
      return b;
    });
    const filters = h('div', 'tk-filters', bar);
    const fWho = select('tk-sel', filters, loc('Lọc theo người phụ trách'), [['', loc('Mọi người')]], '');
    const fLabel = select('tk-sel', filters, loc('Lọc theo nhãn'), [['', loc('Mọi nhãn')]], '');
    const fDue = select('tk-sel', filters, loc('Lọc theo hạn'), DUE, '');
    const side = h('div', 'tk-side', bar);
    const statusEl = h('span', 'tk-status', side);
    const roEl = h('span', 'tk-status', side, loc('Chỉ xem'));
    const addColBtn = button('tk-btn tk-main', side, loc('+ Cột'), loc('Thêm cột'));
    statusEl.hidden = roEl.hidden = addColBtn.hidden = true;
    const main = h('main', 'tk-main-area', root);
    const panel = h('aside', 'tk-panel', root);
    panel.setAttribute('role', 'dialog');
    panel.setAttribute('aria-label', loc('Chi tiết việc'));
    panel.hidden = true;
    const toastEl = h('div', 'tk-toast', root);
    toastEl.setAttribute('role', 'status');
    toastEl.hidden = true;
    let toastT = 0;
    function toast(msg, ms = 4000) {
      toastEl.textContent = msg;
      toastEl.hidden = false;
      clearTimeout(toastT);
      toastT = setTimeout(() => { toastEl.hidden = true; }, ms);
    }

    function send(ops) {
      if (!canComment() || !ops.length) return Promise.resolve({ ok: false });
      const p = live.send(ops);
      p.then((r) => { if (!r.ok && r.error) toast(r.error); });
      state = live.state;
      render();
      return p;
    }
    const patch = (id, fields) => send([{ op: 'patch', coll: 'cards', id, fields }]);

    function readFilter() {
      const who = fWho.value;
      filter = { assignee: who === 'none' ? 'none' : who ? Number(who) : '', label: fLabel.value, due: fDue.value };
      render();
    }
    for (const s of [fWho, fLabel, fDue]) s.addEventListener('change', readFilter);
    function paintFilters() {
      const keep = (s, opts) => {
        const v = s.value;
        s.replaceChildren(...opts.map(([val, t]) => Object.assign(document.createElement('option'), { value: val, textContent: t })));
        s.value = opts.some(([val]) => val === v) ? v : '';
      };
      const who = [['', loc('Mọi người')]];
      if (me?.id > 0) who.push([String(me.id), loc('Việc của tôi')]);
      who.push(['none', loc('Chưa giao')]);
      for (const p of people) if (p.id !== me?.id) who.push([String(p.id), p.name]);
      keep(fWho, who);
      keep(fLabel, [['', loc('Mọi nhãn')], ...labels().map((l) => [l.id, l.name])]);
    }
    const shown = (col) => T.filterCards(col.cards, filter, today(), T.isDone(col));

    function render() {
      if (!ready) return;
      if (drag || menuOpen) { pendingRender = true; return; }
      paintFilters();
      viewBtns.forEach((b) => b.setAttribute('aria-pressed', String(b.dataset.view === view)));
      roEl.hidden = canEdit() || !me;
      roEl.textContent = me?.locked ? loc('Đã chốt') : loc('Chỉ xem');
      addColBtn.hidden = !canEdit() || view !== 'board';
      const sx = main.scrollLeft, focused = document.activeElement?.closest?.('[data-card]')?.dataset.card, menu = document.activeElement?.closest?.('.tk-colhead')?.parentElement.dataset.col;
      if (view !== 'time' || !main.contains(timeline?.root)) main.replaceChildren();
      main.className = 'tk-main-area tk-v-' + view;
      if (view === 'board') paintBoard();
      else if (view === 'list') paintList();
      else if (view === 'time') paintTime();
      else paintCal();
      main.scrollLeft = sx;
      if (focused) main.querySelector(`[data-card="${CSS.escape(focused)}"]`)?.focus();
      if (menu) main.querySelector(`[data-col="${CSS.escape(menu)}"] .tk-colhead .tk-ibtn`)?.focus();
      paintPanel(repaint);
      repaint = false;
    }

    function cardEl(c, parent, done) {
      const el = h('div', 'tk-card', parent);
      el.dataset.card = c.id;
      el.tabIndex = 0;
      el.setAttribute('role', 'button');
      const ls = list(c.labels).map((id) => state.labels?.[id]).filter(isObj);
      if (ls.length) {
        const row = h('div', 'tk-chips', el);
        for (const l of ls) h('span', 'tk-chip tk-c-' + l.color, row, l.name);
      }
      h('div', 'tk-title', el, c.title);
      const meta = h('div', 'tk-meta', el);
      const ds = T.dueState(c.due, today(), done);
      if (c.due) h('span', 'tk-due' + (ds ? ' tk-due-' + ds : ''), meta, fmtDate(c.due)).title = DUE_TEXT[ds] || loc('Hạn chót');
      if (c.estimate > 0) h('span', 'tk-count', meta, `⏱ ${c.estimate}`).title = loc('Ước lượng {0} giờ', c.estimate);
      const items = list(c.checklist);
      if (items.length) h('span', 'tk-count', meta, `☑ ${items.filter((i) => i.done === 1).length}/${items.length}`).title = loc('Danh sách kiểm');
      const nc = Object.values(isObj(state.comments) ? state.comments : {}).filter((m) => isObj(m) && m.card === c.id && m.gone !== 1).length;
      if (nc) h('span', 'tk-count', meta, `💬 ${nc}`).title = loc(`{0} bình luận`, nc);
      const pageLinks = list(c.links).filter((l) => isObj(l) && l.id);
      if (pageLinks.length) h('span', 'tk-count', meta, `🔗 ${pageLinks.length}`).title = loc('Liên kết trang');
      for (const fl of prLinks(c)) {
        const b = T.forgeBadge(forge[fl.url]);
        h('span', 'tk-pr tk-pr-' + (b.tone || 'none'), meta, fl.label + ' · ' + b.text).title = fl.url;
      }
      const who = h('span', 'tk-avatars', meta);
      for (const id of list(c.assignees)) h('span', 'tk-avatar', who, initials(person(id)?.name)).title = person(id)?.name || loc('Thành viên');
      el.setAttribute('aria-label', [c.title, c.due ? loc('hạn ') + fmtDate(c.due) : '', ...ls.map((l) => loc('nhãn ') + l.name)].filter(Boolean).join(', '));
      el.addEventListener('click', () => { if (!drag?.moved) openCard(c.id); });
      el.addEventListener('keydown', (e) => cardKey(e, c.id));
      if (canEdit()) {
        h('span', 'tk-grip', el, '⠿').setAttribute('aria-hidden', 'true');
        el.title = loc('Kéo để chuyển; Alt + mũi tên để chuyển bằng bàn phím');
        el.setAttribute('aria-keyshortcuts', 'Alt+ArrowUp Alt+ArrowDown Alt+ArrowLeft Alt+ArrowRight');
        el.addEventListener('pointerdown', (e) => startDrag(e, c.id, el));
      }
      return el;
    }

    function cardKey(e, id) {
      if (e.target !== e.currentTarget) return;
      if (e.key === 'Enter' || e.key === ' ') {
        e.preventDefault();
        openCard(id);
        return;
      }
      const dir = { ArrowUp: 'up', ArrowDown: 'down', ArrowLeft: 'left', ArrowRight: 'right' }[e.key];
      if (dir && e.altKey && canEdit() && view === 'board') {
        e.preventDefault();
        const ops = T.stepOps(cols(), id, dir, keys);
        if (ops.length) send(ops).then(() => main.querySelector(`[data-card="${CSS.escape(id)}"]`)?.focus());
        main.querySelector(`[data-card="${CSS.escape(id)}"]`)?.focus();
      }
    }

    function paintBoard() {
      const all = cols();
      if (!all.length) h('p', 'tk-empty', main, canEdit() ? loc('Bảng chưa có cột. Bấm “+ Cột” để bắt đầu.') : loc('Bảng chưa có cột.'));
      all.forEach((col, ci) => {
        const sec = h('section', 'tk-col' + (col.color ? ' tk-c-' + col.color : ''), main);
        sec.dataset.col = col.id;
        sec.setAttribute('aria-label', loc('Cột ') + col.title);
        const head = h('header', 'tk-colhead', sec);
        const title = h('h2', 'tk-coltitle', head, col.title);
        if (T.isDone(col)) sec.classList.add('tk-colfin');
        const cards = shown(col);
        h('span', 'tk-n', head, cards.length === col.cards.length ? String(cards.length) : `${cards.length}/${col.cards.length}`);
        if (canEdit()) columnTools(head, title, col, ci, all.length);
        const body = h('div', 'tk-cards', sec);
        for (const c of cards) cardEl(c, body, T.isDone(col));
        if (canEdit()) addCardBox(sec, col.id);
      });
      if (canEdit()) addColumnBox();
    }

    function columnTools(head, title, col, ci, n) {
      const opener = window.Live.icon(button('tk-ibtn', head, '', loc('Tuỳ chọn cột {0}', col.title)), 'more');
      const tools = window.Live.flyout(opener, head, 'tk-coltools');
      tools.addEventListener('beforetoggle', (e) => { menuOpen = e.newState === 'open'; });
      tools.addEventListener('toggle', (e) => { if (e.newState === 'closed' && pendingRender) pendingRender = false, render(); });
      const left = button('tk-mi', tools, loc('Chuyển cột sang trái')), right = button('tk-mi', tools, loc('Chuyển cột sang phải'));
      left.disabled = ci === 0;
      right.disabled = ci === n - 1;
      left.addEventListener('click', () => send(T.moveColumnOps(cols(), col.id, ci - 1, keys)));
      right.addEventListener('click', () => send(T.moveColumnOps(cols(), col.id, ci + 2, keys)));
      const colour = select('tk-sel tk-small', tools, loc('Màu cột'), [['', loc('Không màu')], ...Object.entries(COLORS)], col.color || '');
      colour.addEventListener('change', () => { tools.hidePopover(); send([{ op: 'patch', coll: 'columns', id: col.id, fields: { color: colour.value || null } }]); });
      button('tk-mi', tools, T.isDone(col) ? loc('Bỏ đánh dấu cột hoàn thành') : loc('Đánh dấu cột hoàn thành (không nhắc hạn)'))
        .addEventListener('click', () => send(T.doneOps(col)));
      button('tk-mi tk-del', tools, loc('Xoá cột')).addEventListener('click', () => {
        if (col.cards.length) return toast(loc('Cột còn thẻ — hãy chuyển hoặc xoá thẻ trước'));
        if (confirm(loc(`Xoá cột “{0}”?`, col.title))) send([{ op: 'delete', coll: 'columns', id: col.id }]);
      });
      title.tabIndex = 0;
      title.setAttribute('role', 'button');
      title.title = loc('Bấm để đổi tên');
      const rename = () => {
        const inp = h('input', 'tk-input');
        Object.assign(inp, { value: col.title, maxLength: 100 });
        inp.setAttribute('aria-label', loc('Tên cột'));
        title.replaceWith(inp);
        inp.focus();
        inp.select();
        let done = false;
        const save = (ok) => {
          if (done) return;
          done = true;
          const t = inp.value.trim();
          if (ok && t && t !== col.title) send([{ op: 'patch', coll: 'columns', id: col.id, fields: { title: t } }]);
          else render();
        };
        inp.addEventListener('keydown', (e) => { if (e.key === 'Enter') save(true); else if (e.key === 'Escape') save(false); });
        inp.addEventListener('blur', () => save(true));
      };
      title.addEventListener('click', rename);
      title.addEventListener('keydown', (e) => { if (e.key === 'Enter') rename(); });
    }

    function inlineAdd(parent, label, placeholder, onAdd) {
      const b = button('tk-add', parent, label);
      b.addEventListener('click', () => {
        const ta = h('textarea', 'tk-input tk-newcard');
        Object.assign(ta, { rows: 2, maxLength: 300, placeholder });
        ta.setAttribute('aria-label', placeholder);
        b.replaceWith(ta);
        ta.focus();
        const close = () => { if (ta.isConnected) ta.replaceWith(b); };
        ta.addEventListener('keydown', (e) => {
          if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) {
            e.preventDefault();
            const t = ta.value.trim();
            if (t) onAdd(t);
            ta.value = '';
          } else if (e.key === 'Escape') close(), b.focus();
        });
        ta.addEventListener('blur', () => setTimeout(close, 0));
      });
    }
    const addCardBox = (sec, colId) => inlineAdd(sec, loc('+ Thêm thẻ'), loc('Tên việc, Enter để thêm'), (t) => send(T.newCardOps(cols(), colId, newId(), t, keys)));
    function addColumnBox() {
      const wrap = h('div', 'tk-col tk-newcol', main);
      inlineAdd(wrap, loc('+ Thêm cột'), loc('Tên cột, Enter để thêm'), (t) => send(T.newColumnOps(cols(), newId(), t.slice(0, 100), keys)));
    }
    addColBtn.addEventListener('click', () => { main.querySelector('.tk-newcol .tk-add')?.click(); main.scrollLeft = main.scrollWidth; });

    function startDrag(e, id, el) {
      if (e.button !== 0 || drag || e.target.closest('input,textarea,select')) return;
      if (e.pointerType === 'touch' && !e.target.closest('.tk-grip')) return;
      drag = { id, el, x0: e.clientX, y0: e.clientY, moved: false, pid: e.pointerId, ghost: null, mark: null, target: null };
      if (e.pointerType === 'touch') e.preventDefault();
    }
    function dragTarget(x, y) {
      const col = document.elementsFromPoint(x, y).map((n) => n.closest?.('.tk-col[data-col]')).find(Boolean);
      if (!col) return null;
      const cardsEls = [...col.querySelectorAll('.tk-cards > .tk-card')];
      let slot = cardsEls.length, before = null;
      for (let i = 0; i < cardsEls.length; i++) {
        const r = cardsEls[i].getBoundingClientRect();
        if (y < r.top + r.height / 2) { slot = i; before = cardsEls[i]; break; }
      }
      const all = cols().find((c) => c.id === col.dataset.col);
      const visible = cardsEls.map((n) => n.dataset.card), real = list(all?.cards).map((c) => c.id);
      const realSlot = before ? real.indexOf(before.dataset.card) : visible.length ? real.indexOf(visible[visible.length - 1]) + 1 : real.length;
      return { col: col.dataset.col, slot: realSlot, list: col.querySelector('.tk-cards'), before };
    }
    addEventListener('pointermove', (e) => {
      if (!drag || e.pointerId !== drag.pid) return;
      if (!drag.moved) {
        if (Math.hypot(e.clientX - drag.x0, e.clientY - drag.y0) < 5) return;
        drag.moved = true;
        const r = drag.el.getBoundingClientRect();
        drag.dx = e.clientX - r.left;
        drag.dy = e.clientY - r.top;
        drag.ghost = drag.el.cloneNode(true);
        drag.ghost.classList.add('tk-ghost');
        drag.ghost.style.width = r.width + 'px';
        root.append(drag.ghost);
        drag.el.classList.add('tk-dragging');
        drag.mark = h('div', 'tk-drop');
      }
      e.preventDefault();
      drag.ghost.style.transform = `translate(${e.clientX - drag.dx}px, ${e.clientY - drag.dy}px)`;
      const mr = main.getBoundingClientRect();
      if (e.clientX > mr.right - 40) main.scrollLeft += 12;
      else if (e.clientX < mr.left + 40) main.scrollLeft -= 12;
      drag.target = dragTarget(e.clientX, e.clientY);
      if (drag.target) drag.target.list.insertBefore(drag.mark, drag.target.before);
      else drag.mark.remove();
    }, { passive: false });
    function endDrag(e, drop) {
      if (!drag || e.pointerId !== drag.pid) return;
      const d = drag;
      d.ghost?.remove();
      d.mark?.remove();
      d.el.classList.remove('tk-dragging');
      setTimeout(() => { if (drag === d) drag = null; if (pendingRender) pendingRender = false, render(); }, 0);
      if (drop && d.moved && d.target) send(T.moveCardOps(cols(), d.id, d.target.col, d.target.slot, keys));
    }
    addEventListener('pointerup', (e) => endDrag(e, true));
    addEventListener('pointercancel', (e) => endDrag(e, false));

    function paintList() {
      const rows = cols().flatMap((col) => shown(col).map((c) => ({ c, col })));
      if (!rows.length) return h('p', 'tk-empty', main, loc('Không có việc nào khớp bộ lọc.'));
      const table = h('table', 'tk-table', main);
      const hr = h('tr', '', h('thead', '', table));
      for (const t of [loc('Việc'), loc('Cột'), loc('Người phụ trách'), loc('Hạn'), loc('Nhãn'), loc('Kiểm')]) h('th', '', hr, t).scope = 'col';
      const tb = h('tbody', '', table);
      for (const { c, col } of rows) {
        const tr = h('tr', '', tb);
        const name = button('tk-link', h('td', '', tr), c.title);
        name.dataset.card = c.id;
        name.addEventListener('click', () => openCard(c.id));
        h('td', '', tr, col.title);
        h('td', '', tr, list(c.assignees).map((id) => person(id)?.name || loc('Thành viên')).join(', '));
        const ds = T.dueState(c.due, today(), T.isDone(col));
        h('td', ds ? 'tk-due-' + ds : '', tr, fmtDate(c.due));
        const lt = h('td', '', tr);
        for (const id of list(c.labels)) if (isObj(state.labels?.[id])) h('span', 'tk-chip tk-c-' + state.labels[id].color, lt, state.labels[id].name);
        const items = list(c.checklist);
        h('td', '', tr, items.length ? `${items.filter((i) => i.done === 1).length}/${items.length}` : '');
      }
    }

    function paintCal() {
      const head = h('div', 'tk-calhead', main);
      const prev = button('tk-ibtn', head, '‹', loc('Tháng trước'));
      h('h2', 'tk-month', head, loc(`Tháng {0}, {1}`, month.m, month.y));
      const next = button('tk-ibtn', head, '›', loc('Tháng sau'));
      const todayBtn = button('tk-btn', head, loc('Hôm nay'));
      const step = (n) => {
        const d = new Date(month.y, month.m - 1 + n, 1);
        month = { y: d.getFullYear(), m: d.getMonth() + 1 };
        render();
      };
      prev.addEventListener('click', () => step(-1));
      next.addEventListener('click', () => step(1));
      todayBtn.addEventListener('click', () => { month = { y: now.getFullYear(), m: now.getMonth() + 1 }; render(); });
      const cards = cols().flatMap((col) => shown(col));
      const grid = h('div', 'tk-cal', main);
      grid.setAttribute('role', 'grid');
      for (const w of WEEKDAYS) h('div', 'tk-wd', grid, w).setAttribute('role', 'columnheader');
      const t = today();
      for (const week of T.monthGrid(month.y, month.m, cards)) {
        for (const d of week) {
          const cell = h('div', 'tk-day' + (d.inMonth ? '' : ' tk-out') + (d.date === t ? ' tk-today' : ''), grid);
          cell.setAttribute('role', 'gridcell');
          cell.setAttribute('aria-label', fmtDate(d.date) + (d.cards.length ? loc(`, {0} việc`, d.cards.length) : ''));
          h('span', 'tk-dnum', cell, String(d.day));
          for (const c of d.cards) {
            const b = button('tk-calcard', cell, c.title);
            b.dataset.card = c.id;
            const l = state.labels?.[list(c.labels)[0]];
            if (isObj(l)) b.classList.add('tk-c-' + l.color);
            b.addEventListener('click', () => openCard(c.id));
          }
        }
      }
      const undated = cards.filter((c) => !c.due).length;
      if (undated) h('p', 'tk-note', main, loc(`{0} việc chưa có hạn chót không hiện trên lịch.`, undated));
    }

    let timeline = null;
    function paintTime() {
      if (!window.Timeline) return h('p', 'tk-empty', main, loc('Đang tải dòng thời gian…'));
      timeline ||= window.Timeline.mount(document.createElement('div'), {
        noun: loc('Việc'), canEdit, today, open: openCard, send, state: () => state,
        items: () => T.timelineItems(cols().flatMap((col) => shown(col))),
        opsFor: (id, d) => (card(id) ? [{ op: 'patch', coll: 'cards', id, fields: T.timelineFields(card(id), d.start, d.end) }] : []),
      });
      if (!main.contains(timeline.root)) main.append(timeline.root);
      timeline.render();
    }

    const prLinks = (c) => list(c?.links).filter((l) => isObj(l) && l.url).map((l) => T.forgeLink(l.url)).filter(Boolean);
    function loadForge(cardId) {
      if (!member()) return;
      const req = cardId ? fetch(base + '/_live/forge', { method: 'POST', body: JSON.stringify({ card: cardId }) }) : fetch(base + '/_live/forge');
      req.then((r) => (r.ok ? r.json() : null)).then((d) => {
        if (isObj(d) && isObj(d.statuses)) forge = d.statuses, render();
      }).catch(() => {});
    }

    function openCard(id) {
      if (!card(id)) return;
      if (prLinks(card(id)).length) loadForge(id);
      openId = id;
      panelDirty = true;
      paintPanel(true);
      panel.querySelector('.tk-ptitle')?.focus();
    }
    function closePanel() {
      const back = openId;
      openId = null;
      panel.hidden = true;
      panel.replaceChildren();
      if (back) main.querySelector(`[data-card="${CSS.escape(back)}"]`)?.focus();
    }
    panel.addEventListener('keydown', (e) => { if (e.key === 'Escape' && !e.defaultPrevented) closePanel(); });
    panel.addEventListener('focusout', () => setTimeout(() => { if (panelDirty && !pressing && !panel.contains(document.activeElement)) paintPanel(true); }, 0));
    const release = (ms) => {
      clearTimeout(pressEnd);
      pressEnd = setTimeout(() => { if (pressing) pressing = false, panelDirty && paintPanel(false); }, ms);
    };
    panel.addEventListener('pointerdown', (e) => {
      clearTimeout(pressEnd);
      pressing = Boolean(e.target.closest?.('button,a,label'));
    });
    addEventListener('click', () => release(0), true);
    for (const end of ['pointerup', 'pointercancel']) addEventListener(end, () => release(500));

    function field(parent, label) {
      const sec = h('section', 'tk-field', parent);
      h('h3', 'tk-flabel', sec, label);
      return sec;
    }

    function paintPanel(force) {
      if (!openId) return;
      const c = card(openId);
      if (!c) return closePanel();
      const active = panel.contains(document.activeElement) ? document.activeElement : null;
      if (!force && active && (active.tagName === 'TEXTAREA' || (active.tagName === 'INPUT' && active.type !== 'checkbox'))) { panelDirty = true; tellAway?.(c); return; }
      if (pressing && !force) return void (panelDirty = true);
      panelDirty = false;
      panel.hidden = false;
      const scroll = panel.scrollTop, fk = active?.dataset.f;
      panel.replaceChildren();
      const ro = !canEdit();
      const top = h('div', 'tk-phead', panel);
      const title = h(ro ? 'h2' : 'input', 'tk-ptitle', top);
      if (ro) title.textContent = c.title, title.tabIndex = -1;
      else {
        Object.assign(title, { value: c.title, maxLength: 300 });
        title.setAttribute('aria-label', loc('Tên việc'));
        title.addEventListener('change', () => { const t = title.value.trim(); if (t) patch(c.id, { title: t }); });
      }
      button('tk-ibtn', top, '×', loc('Đóng')).addEventListener('click', closePanel);
      const all = cols(), here = T.findCard(all, c.id)?.col;
      const colSel = select('tk-sel', field(panel, loc('Cột')), loc('Chuyển sang cột'), all.map((x) => [x.id, x.title]), here?.id || '');
      colSel.disabled = ro;
      colSel.addEventListener('change', () => { const to = all.find((x) => x.id === colSel.value); if (to) send(T.moveCardOps(all, c.id, to.id, to.cards.length, keys)); });
      paintAssignees(c, ro);
      const dueF = field(panel, loc('Hạn chót')), due = h('input', 'tk-input', dueF);
      Object.assign(due, { type: 'date', value: str(c.due), disabled: ro });
      due.setAttribute('aria-label', loc('Hạn chót'));
      due.addEventListener('change', () => patch(c.id, { due: due.value || null }));
      const ds = T.dueState(c.due, today(), here && T.isDone(here));
      if (ds) h('span', 'tk-due tk-due-' + ds, dueF, DUE_TEXT[ds]);
      window.TasksTimeline?.fields({ c, ro, today: today(), cards: cols().flatMap((x) => x.cards), field: (label) => field(panel, label), patch: (f) => patch(c.id, f), open: openCard });
      paintLabels(c, ro);
      const descF = field(panel, loc('Mô tả'));
      if (!ro) {
        const ta = h('textarea', 'tk-input tk-desc', descF);
        Object.assign(ta, { rows: 4, value: T.inlineMd(c.desc), placeholder: loc('**đậm**, *nghiêng*, `mã`, [liên kết](https://…)') });
        ta.setAttribute('aria-label', loc('Mô tả (Markdown trong dòng)'));
        ta.addEventListener('change', () => { const runs = T.parseInline(ta.value); patch(c.id, { desc: runs.length ? runs : null }); });
      }
      if (list(c.desc).length) runsNode(h('div', 'tk-descview', descF), c.desc);
      else if (ro) h('p', 'tk-note', descF, loc('Chưa có mô tả.'));
      paintChecklist(c, ro);
      paintLinks(c, ro);
      paintForge(c, ro);
      if (member()) paintComments(c);
      if (hours && (hours.edit || list(c.assignees).includes(me?.id))) {
        const log = button('tk-btn', panel, loc('Ghi giờ'));
        log.dataset.f = 'hours';
        log.addEventListener('click', () => window.parent.postMessage({ k: 'hours', id: c.id }, '*'));
      }
      if (!ro) {
        const del = button('tk-btn tk-danger', panel, loc('Xoá thẻ'));
        del.addEventListener('click', () => { if (confirm(loc(`Xoá thẻ “{0}”?`, c.title))) send(T.deleteCardOps(state, c.id)).then(closePanel); });
      }
      panel.scrollTop = scroll;
      if (fk) panel.querySelector(`[data-f="${CSS.escape(fk)}"]`)?.focus();
    }

    function paintAssignees(c, ro) {
      const f = field(panel, loc('Người phụ trách')), cur = list(c.assignees), notes = new Map();
      const ids = [...new Set([...cur, ...people.map((p) => p.id)])];
      if (!ids.length) h('p', 'tk-note', f, loc('Chưa có ai.'));
      for (const id of ids) {
        if (ro && !cur.includes(id)) continue;
        const row = h('label', 'tk-check', f), box = h('input', '', row);
        Object.assign(box, { type: 'checkbox', checked: cur.includes(id), disabled: ro });
        h('span', 'tk-avatar', row, initials(person(id)?.name));
        h('span', '', row, person(id)?.name || loc('Thành viên không còn quyền xem'));
        notes.set(id, h('span', 'tk-away', row));
        box.dataset.f = 'as:' + id;
        box.addEventListener('change', () => {
          const next = (box.checked ? [...cur, id] : cur.filter((x) => x !== id)).filter((x) => !people.length || people.some((p) => p.id === x));
          patch(c.id, { assignees: next.length ? next.slice(0, 10) : null });
        });
      }
      tellAway = (now) => notes.forEach((note, id) => { note.textContent = awayText(now, id); });
      tellAway(c);
    }
    function awayText(c, id) {
      const col = T.findCard(cols(), c.id)?.col;
      const gone = col && !T.isDone(col) && T.awayOn?.(away.days[id], c.start, c.due, away.today);
      return { whole: loc('Vắng ngày hạn'), morning: loc('Vắng buổi sáng ngày hạn'), afternoon: loc('Vắng buổi chiều ngày hạn'), all: loc('Vắng suốt thời gian làm') }[gone] || '';
    }

    function paintLabels(c, ro) {
      const f = field(panel, loc('Nhãn')), cur = list(c.labels), row = h('div', 'tk-chips', f);
      for (const l of labels()) {
        if (ro && !cur.includes(l.id)) continue;
        const on = cur.includes(l.id), b = button('tk-chip tk-toggle tk-c-' + l.color, row, l.name);
        b.setAttribute('aria-pressed', String(on));
        b.dataset.f = 'lb:' + l.id;
        b.disabled = ro;
        b.addEventListener('click', () => {
          const next = on ? cur.filter((x) => x !== l.id) : [...cur, l.id];
          patch(c.id, { labels: next.length ? next : null });
        });
        if (!ro) button('tk-x', row, '×', loc('Xoá nhãn ') + l.name).addEventListener('click', () => {
          if (!confirm(loc(`Xoá nhãn “{0}” khỏi bảng?`, l.name))) return;
          const ops = [{ op: 'delete', coll: 'labels', id: l.id }];
          for (const k of cols().flatMap((x) => x.cards)) if (list(k.labels).includes(l.id)) {
            const rest = k.labels.filter((x) => x !== l.id);
            ops.push({ op: 'patch', coll: 'cards', id: k.id, fields: { labels: rest.length ? rest : null } });
          }
          send(ops);
        });
      }
      if (ro) return;
      const add = h('div', 'tk-row', f), name = h('input', 'tk-input', add);
      Object.assign(name, { maxLength: 40, placeholder: loc('Nhãn mới') });
      name.setAttribute('aria-label', loc('Tên nhãn mới'));
      const colour = select('tk-sel', add, loc('Màu nhãn'), Object.entries(COLORS), 'blue');
      button('tk-btn', add, loc('Thêm nhãn')).addEventListener('click', () => {
        const n = name.value.trim();
        if (!n) return name.focus();
        const id = newId();
        send([{ op: 'set', coll: 'labels', id, data: { name: n, color: colour.value } }, { op: 'patch', coll: 'cards', id: c.id, fields: { labels: [...cur, id].slice(0, 10) } }]);
      });
    }

    function paintChecklist(c, ro) {
      const f = field(panel, loc('Danh sách kiểm')), items = list(c.checklist).filter(isObj);
      const save = (next) => patch(c.id, { checklist: next.length ? next : null });
      items.forEach((it, i) => {
        const row = h('div', 'tk-row', f), box = h('input', '', row);
        Object.assign(box, { type: 'checkbox', checked: it.done === 1, disabled: ro });
        box.setAttribute('aria-label', 'Xong: ' + it.t);
        box.dataset.f = 'ck:' + i;
        box.addEventListener('change', () => save(items.map((x, j) => (j === i ? (box.checked ? { t: x.t, done: 1 } : { t: x.t }) : x))));
        if (ro) return h('span', it.done === 1 ? 'tk-done' : '', row, it.t);
        const t = h('input', 'tk-input', row);
        Object.assign(t, { value: it.t, maxLength: 300 });
        t.setAttribute('aria-label', loc('Mục kiểm'));
        t.addEventListener('change', () => { const v = t.value.trim(); save(v ? items.map((x, j) => (j === i ? { ...x, t: v } : x)) : items.filter((_, j) => j !== i)); });
        button('tk-x', row, '×', loc('Xoá mục')).addEventListener('click', () => save(items.filter((_, j) => j !== i)));
      });
      if (ro || items.length >= 50) return;
      const add = h('input', 'tk-input', f);
      Object.assign(add, { maxLength: 300, placeholder: loc('+ Thêm mục, Enter để lưu') });
      add.setAttribute('aria-label', loc('Thêm mục kiểm'));
      add.addEventListener('keydown', (e) => {
        if (e.key !== 'Enter' || e.isComposing) return;
        const v = add.value.trim();
        if (v) save([...items, { t: v }]), add.value = '';
      });
    }

    function paintLinks(c, ro) {
      const f = field(panel, loc('Liên kết trang')), all = list(c.links).filter(isObj), links = all.filter((l) => l.id);
      links.forEach((l) => {
        const row = h('div', 'tk-row', f);
        button('tk-link', row, '↗ ' + l.title, loc('Mở trang ') + l.title).addEventListener('click', () => window.parent.postMessage({ k: 'open-page', id: l.id }, '*'));
        if (!ro) button('tk-x', row, '×', loc('Bỏ liên kết')).addEventListener('click', () => {
          const next = all.filter((x) => x !== l);
          patch(c.id, { links: next.length ? next : null });
        });
      });
      if (ro || all.length >= 20) return;
      const add = h('div', 'tk-row', f), url = h('input', 'tk-input', add), name = h('input', 'tk-input', add);
      Object.assign(url, { placeholder: loc('Dán liên kết trang Artifold') });
      Object.assign(name, { placeholder: loc('Tiêu đề'), maxLength: 200 });
      url.setAttribute('aria-label', loc('Liên kết trang'));
      name.setAttribute('aria-label', loc('Tiêu đề liên kết'));
      button('tk-btn', add, loc('Thêm')).addEventListener('click', () => {
        const id = T.pageId(url.value);
        if (!id) return toast(loc('Liên kết không chứa mã trang Artifold'));
        patch(c.id, { links: [...all, { id, title: (name.value.trim() || loc('Trang')).slice(0, 200) }] });
      });
    }

    function paintForge(c, ro) {
      const all = list(c.links).filter(isObj), prs = all.filter((l) => l.url);
      if (ro && !prs.length) return;
      const f = field(panel, 'Pull request / Merge request');
      for (const l of prs) {
        const fl = T.forgeLink(l.url);
        if (!fl) continue;
        const row = h('div', 'tk-row', f);
        const a = Object.assign(h('a', 'tk-link', row, '↗ ' + fl.label), { href: fl.url, target: '_blank', rel: 'noopener noreferrer' });
        a.setAttribute('aria-label', loc('Mở ') + fl.label + loc(' trong thẻ mới'));
        const b = T.forgeBadge(forge[fl.url]);
        h('span', 'tk-pr tk-pr-' + (b.tone || 'none'), row, b.text).title = forge[fl.url]?.error || forge[fl.url]?.title || '';
        if (!ro) button('tk-x', row, '×', loc('Bỏ liên kết ') + fl.label).addEventListener('click', () => {
          const next = all.filter((x) => x !== l);
          patch(c.id, { links: next.length ? next : null });
        });
      }
      if (!prs.length) h('p', 'tk-note', f, loc('Trạng thái đọc bằng khoá GitHub/GitLab trong Cài đặt của bạn.'));
      if (ro || all.length >= 20) return;
      const add = h('div', 'tk-row', f), url = h('input', 'tk-input', add);
      Object.assign(url, { placeholder: loc('Dán liên kết PR GitHub hoặc MR GitLab'), maxLength: 200 });
      url.setAttribute('aria-label', loc('Liên kết pull request hoặc merge request'));
      button('tk-btn', add, loc('Thêm')).addEventListener('click', () => {
        const fl = T.forgeLink(url.value);
        if (!fl) return toast(loc('Cần liên kết dạng https://github.com/…/pull/số hoặc https://…/-/merge_requests/số'));
        if (prs.some((l) => T.forgeLink(l.url)?.url === fl.url)) return toast(loc('Thẻ đã có liên kết này'));
        patch(c.id, { links: [...all, { url: fl.url }] }).then((r) => { if (r.ok) loadForge(c.id); });
      });
    }

    function threads(cardId) {
      const cs = isObj(state.comments) ? state.comments : {}, roots = [], replies = new Map();
      for (const [id, m] of Object.entries(cs)) {
        if (!isObj(m) || m.gone === 1 || typeof m.text !== 'string') continue;
        if (m.parent) replies.set(m.parent, [...(replies.get(m.parent) || []), { ...m, id }]);
        else if (m.card === cardId) roots.push({ ...m, id });
      }
      const byAt = (a, b) => (a.at ?? Infinity) - (b.at ?? Infinity) || (a.id < b.id ? -1 : 1);
      return roots.sort((a, b) => (a.resolved === 1) - (b.resolved === 1) || byAt(a, b)).map((r) => ({ ...r, replies: (replies.get(r.id) || []).sort(byAt) }));
    }
    function commentText(parent, text) {
      const p = h('p', 'tk-ctext', parent);
      for (const part of C?.mentionParts ? C.mentionParts(text, people) : [{ t: text }]) {
        if (part.m) h('span', 'tk-mention', p, part.t);
        else p.append(document.createTextNode(part.t));
      }
    }
    function composer(parent, key, label, onSend) {
      const wrap = h('div', 'tk-compose', parent), ta = h('textarea', 'tk-input', wrap), picks = h('ul', 'tk-picks', wrap);
      Object.assign(ta, { rows: 2, placeholder: label + loc(' — gõ @ để nhắc tên') });
      ta.setAttribute('aria-label', label);
      ta.value = drafts.get(key) || '';
      Object.assign(ta.dataset, { f: key, kept: '1' });
      picks.setAttribute('role', 'listbox');
      picks.setAttribute('aria-label', loc('Nhắc đến'));
      const pickList = () => {
        const at = C?.mentionAt && people.length ? C.mentionAt(ta.value, ta.selectionStart) : null;
        picks.replaceChildren(...(at ? C.matchPeople(people, at.q) : []).map((p) => {
          const li = h('li', 'tk-pick', null, p.name + ' · ' + p.token);
          li.setAttribute('role', 'option');
          li.addEventListener('pointerdown', (e) => {
            e.preventDefault();
            ta.value = ta.value.slice(0, at.start) + p.token + ' ' + ta.value.slice(ta.selectionStart);
            drafts.set(key, ta.value);
            picks.replaceChildren();
          });
          return li;
        }));
      };
      const submit = () => {
        const t = C?.cleanText ? C.cleanText(ta.value) : ta.value.trim();
        if (t) drafts.delete(key), onSend(t), ta.value = '';
      };
      ta.addEventListener('input', () => { drafts.set(key, ta.value); pickList(); });
      ta.addEventListener('keydown', (e) => {
        if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) e.preventDefault(), submit();
        else if (e.key === 'Escape' && picks.childElementCount) e.preventDefault(), picks.replaceChildren();
      });
      button('tk-btn tk-main', wrap, loc('Gửi')).addEventListener('click', submit);
      return ta;
    }
    function paintComments(c) {
      const f = field(panel, loc('Bình luận')), can = canComment();
      const add = (data) => send([{ op: 'set', coll: 'comments', id: newId(), data }]).then((r) => { if (r.ok) panelDirty = true; });
      for (const t of threads(c.id)) {
        const th = h('div', 'tk-thread' + (t.resolved === 1 ? ' tk-resolved' : ''), f);
        th.dataset.thread = t.id;
        for (const m of [t, ...t.replies]) {
          const item = h('div', 'tk-comment', th);
          h('div', 'tk-cmeta', item, (m.by || (m.guest === 1 ? loc('Khách') : loc('Bạn'))) + (m.at ? ' · ' + new Date(m.at * 1000).toLocaleString('vi-VN') : ''));
          commentText(item, m.text);
          C?.reactRow?.(item, m.re, me.id, can, (e) => send(C.reactOps(m.id, m.re, e, me.id)));
          if (can && m.uid === me.id) button('tk-x', item, '×', loc('Xoá bình luận')).addEventListener('click', () => send([{ op: 'patch', coll: 'comments', id: m.id, fields: { gone: 1 } }]));
        }
        const acts = h('div', 'tk-row', th);
        window.Remind?.button(acts, t.id, 'tk-btn');
        if (!can) continue;
        button('tk-btn', acts, t.resolved === 1 ? loc('Mở lại') : loc('Đã xong')).addEventListener('click', () => send([{ op: 'patch', coll: 'comments', id: t.id, fields: { resolved: t.resolved === 1 ? null : 1 } }]));
        if (t.resolved !== 1) composer(th, 'r:' + t.id, loc('Trả lời'), (text) => add({ card: c.id, parent: t.id, text }));
      }
      if (can) composer(f, 'n:' + c.id, loc('Bình luận mới'), (text) => add({ card: c.id, text }));
      else h('p', 'tk-note', f, loc('Cần quyền sửa để bình luận.'));
    }

    function goThread(id) {
      const m = isObj(state.comments) ? state.comments[id] : null;
      const cardId = m && (m.parent ? state.comments[m.parent]?.card : m.card);
      if (!cardId) return;
      openCard(cardId);
      panel.querySelector(`[data-thread="${CSS.escape(m.parent || id)}"]`)?.scrollIntoView({ block: 'center' });
    }
    function goWanted() {
      if (wantCard && card(wantCard)) openCard(wantCard), wantCard = null;
      if (wantThread && state.comments?.[wantThread]) goThread(wantThread), wantThread = null;
    }
    addEventListener('message', (e) => {
      if (e.source !== window.parent || window.parent === window || !isObj(e.data)) return;
      const m = e.data;
      if (m.k === 'people' && Array.isArray(m.list)) {
        people = m.list.filter((p) => isObj(p) && Number.isInteger(p.id) && p.id > 0 && typeof p.name === 'string' && typeof p.token === 'string');
        render();
      } else if (m.k === 'away' && isObj(m.days)) {
        away = { today: typeof m.today === 'string' ? m.today : today(), days: m.days };
        render();
      } else if (m.k === 'hours-ready') {
        hours = { edit: m.edit === true };
        render();
      } else if (m.k === 'open-card' && typeof m.id === 'string' && ID.test(m.id)) {
        wantCard = m.id;
        if (ready) goWanted();
      } else if (m.k === 'open-thread' && typeof m.id === 'string' && ID.test(m.id)) {
        wantThread = m.id;
        if (ready) goWanted();
      }
    });

    function setMe(next) {
      const could = canEdit();
      me = next;
      root.classList.toggle('tk-ro', !canEdit());
      if (could !== canEdit()) repaint = true;
    }
    function onHello(h0, st) {
      final = Boolean(h0.final);
      setMe(h0.me);
      root.classList.toggle('tk-final', final);
      state = st;
      ready = true;
      render();
      goWanted();
      if (!forgeAsked && Object.values(isObj(state.cards) ? state.cards : {}).some((c) => prLinks(c).length)) forgeAsked = true, loadForge();
    }
    const live = window.Live.connect({
      onHello,
      onBatch: (ops, st) => { state = st; render(); },
      onSettle: (refs, st) => { state = st; render(); },
      onStatus: (t) => { statusEl.textContent = t; statusEl.hidden = !t; },
      onNotice: toast,
      onGone: () => { setMe(live.me); state = live.state; render(); },
    });
    window.TasksUI = { get state() { return state; }, get me() { return me; }, live, openCard, render };
  }

  const dir = /^(.*\/)tasks@1\.js(?:[?#].*)?$/.exec(SELF)?.[1];
  if (dir && !window.Timeline) {
    for (const f of ['timeline@1.js', 'tasks-timeline@1.js']) {
      const js = document.createElement('script');
      js.src = dir + f;
      js.addEventListener('load', () => window.TasksUI?.render());
      document.head.append(js);
    }
    const css = Object.assign(document.createElement('link'), { rel: 'stylesheet', href: dir + 'timeline@1.css' });
    document.head.append(css);
  }
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', init);
  else init();
})();
