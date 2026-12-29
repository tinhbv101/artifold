(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const SELF = document.currentScript?.src || '';
  const B = window.DbEdit, E = window.SheetEngine;
  const WEEKDAYS = ['T2', 'T3', 'T4', 'T5', 'T6', 'T7', 'CN'];
  const ID = /^[A-Za-z0-9_.~:@+-]{1,40}$/;
  const TEXTISH = new Set(['title', 'text', 'number', 'date', 'url']);
  const PICKED = new Set(['select', 'multi', 'person', 'relation']);
  const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);
  const list = (v) => (Array.isArray(v) ? v : []);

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
  const fmtDate = (d) => (d ? d.split('-').reverse().join('/') : '');

  function init() {
    const root = document.getElementById('db');
    if (!root || !B || !E || !window.Live || !window.DbUI) return;
    root.classList.add('db-on');
    const keys = { keyBetween: E.keyBetween, rekey: E.rekey };
    const base = location.pathname.split('/').slice(0, 3).join('/');
    const prefix = Math.random().toString(36).slice(2, 8);
    let state = {}, me = null, final = false, ready = false, people = [], idN = 0, liveTok = null, selfPage = '';
    let viewId = null, personal = [], overrides = {}, month = null, focus = { r: 0, c: 0 }, editing = null, drag = null, pending = false, repaint = false, wanted = null;
    const refs = new Map(), loading = new Set();
    const canEdit = () => Boolean(me?.canEdit && !final);
    const member = () => Boolean(me && me.id > 0 && !final);
    const canComment = () => canEdit() || (member() && Boolean(me.canComment));
    const newId = () => `${me?.client || prefix}:${prefix}${++idN}`.slice(0, 40).replace(/[^A-Za-z0-9_.~:@+-]/g, '');
    const m = () => B.model(state);
    const cctx = () => ({ props: m().props, refs, people });

    const bar = h('div', 'db-bar', root);
    const tabs = h('div', 'db-tabs', bar);
    tabs.setAttribute('role', 'tablist');
    tabs.setAttribute('aria-label', loc('Chế độ xem'));
    const tools = h('div', 'db-tools', bar);
    const searchEl = h('input', 'db-input db-search', tools);
    Object.assign(searchEl, { type: 'search', placeholder: loc('Tìm trong bảng') });
    searchEl.setAttribute('aria-label', loc('Tìm dòng'));
    const viewBtn = button('db-btn', tools, loc('Lọc & sắp xếp'), loc('Bộ lọc, sắp xếp và cột hiện của chế độ xem này'));
    const propBtn = button('db-btn', tools, loc('+ Thuộc tính'), loc('Thêm thuộc tính'));
    const rowBtn = button('db-btn db-main', tools, loc('+ Dòng'), loc('Thêm dòng'));
    const importBtn = button('db-btn', tools, loc('Nhập CSV'), loc('Nhập dòng từ tệp CSV'));
    const picker = h('input', '', tools);
    Object.assign(picker, { type: 'file', accept: '.csv,text/csv', hidden: true });
    picker.setAttribute('aria-label', loc('Chọn tệp CSV'));
    const statusEl = h('span', 'db-status', tools);
    const roEl = h('span', 'db-status', tools, loc('Chỉ xem'));
    statusEl.hidden = roEl.hidden = true;
    const main = h('main', 'db-main-area', root);
    const panel = h('aside', 'db-panel', root);
    panel.setAttribute('role', 'dialog');
    panel.setAttribute('aria-label', loc('Chi tiết dòng'));
    panel.hidden = true;
    const toastEl = h('div', 'db-toast', root);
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

    function ask(msg) {
      if (window.parent === window) return Promise.resolve(null);
      const n = Math.random();
      return new Promise((resolve) => {
        const on = (e) => {
          if (e.source !== window.parent || !isObj(e.data) || e.data.k !== msg.k || e.data.n !== n) return;
          removeEventListener('message', on);
          resolve(e.data);
        };
        addEventListener('message', on);
        window.parent.postMessage({ ...msg, n }, '*');
        setTimeout(() => { removeEventListener('message', on); resolve(null); }, 4000);
      });
    }
    function savePersonal() {
      ask({ k: 'db-views', who: me?.id || 0, set: JSON.stringify({ personal, overrides }).slice(0, 50000) });
    }
    let viewsLoaded = false;
    function loadPersonal() {
      if (!me) return;
      ask({ k: 'db-views', who: me.id }).then((r) => {
        if (!r || viewsLoaded) return;
        viewsLoaded = true;
        try {
          const d = JSON.parse(r.views || 'null');
          if (!isObj(d)) return;
          personal = list(d.personal).filter((v) => isObj(v) && typeof v.id === 'string' && v.id.startsWith('me:'));
          overrides = isObj(d.overrides) ? d.overrides : {};
          render();
        } catch (_) {
          toast(loc('Không đọc được chế độ xem riêng đã lưu'));
        }
      });
    }

    function views() {
      return [...m().views.map((v) => ({ ...v, ...(overrides[v.id] || {}), mine: Boolean(overrides[v.id]) })), ...personal.map((v) => ({ ...v, personal: true }))];
    }
    function current() {
      const vs = views();
      return vs.find((v) => v.id === viewId) || vs[0] || { id: '', name: loc('Bảng'), type: 'table' };
    }
    function setView(patch) {
      const v = current();
      if (v.personal) {
        personal = personal.map((x) => (x.id === v.id ? { ...x, ...patch } : x));
        savePersonal();
      } else if (canEdit() && v.id) {
        const fields = {};
        for (const [k, val] of Object.entries(patch)) fields[k] = (Array.isArray(val) && !val.length) || val === '' ? null : val;
        send([{ op: 'patch', coll: 'views', id: v.id, fields }]);
      } else if (v.id) {
        overrides = { ...overrides, [v.id]: { ...(overrides[v.id] || {}), ...patch } };
        savePersonal();
      }
      render();
    }
    function addView(type, name, mine) {
      const id = mine || !canEdit() ? 'me:' + newId() : newId();
      if (id.startsWith('me:')) {
        personal = [...personal, { id, name, type }];
        savePersonal();
      } else {
        const vs = m().views, last = vs.length ? vs[vs.length - 1].at : '';
        send([{ op: 'set', coll: 'views', id, data: { name, type, at: keys.keyBetween(last, '') } }]);
      }
      viewId = id;
      render();
    }
    function removeView(v) {
      if (v.personal) personal = personal.filter((x) => x.id !== v.id), savePersonal();
      else if (v.mine && !canEdit()) delete overrides[v.id], savePersonal();
      else if (canEdit()) send([{ op: 'delete', coll: 'views', id: v.id }]);
      viewId = null;
      render();
    }

    function loadRefs() {
      for (const id of B.targets(m().props)) {
        if (refs.has(id) || loading.has(id)) continue;
        loading.add(id);
        const retry = () => setTimeout(() => { loading.delete(id); render(); }, 10000);
        fetch(`${liveTok ? '/t/' + liveTok : base}/_live/refs?page=${encodeURIComponent(id)}`).then(async (r) => {
          if (r.status === 403 || r.status === 404) refs.set(id, null);
          else if (!r.ok) return retry();
          else {
            const j = await r.json();
            refs.set(id, Array.isArray(j?.records) ? { ...B.refModel(j.records), title: String(j.title || '') } : null);
          }
          loading.delete(id);
          render();
        }).catch(retry);
      }
    }

    const app = {
      root, panel, keys, newId, send, toast, render: () => render(), m, cctx, canEdit, canComment, member, get selfPage() { return selfPage; },
      get me() { return me; }, get state() { return state; }, get people() { return people; }, get refs() { return refs; },
      current, setView, addView, removeView, views, openRow: (id) => ui.open(id), loadRefs,
      reloadRef: (id) => { refs.delete(id); loadRefs(); },
    };
    const ui = window.DbUI.create(app);

    function rowsOf(v) {
      return B.search(B.query(m().rows, v, m().props, cctx()), searchEl.value, v, m().props, cctx());
    }

    function render() {
      if (!ready) return;
      if (drag) return void (pending = true);
      if (selfPage) refs.set(selfPage, { props: m().props, rows: new Map(m().rows.map((r) => [r.id, r])), title: '' });
      loadRefs();
      const v = current();
      viewId = v.id;
      paintTabs(v);
      roEl.hidden = canEdit() || !me;
      roEl.textContent = me?.locked ? loc('Đã chốt') : loc('Chỉ xem');
      propBtn.hidden = rowBtn.hidden = importBtn.hidden = !canEdit();
      const keep = editing ? null : document.activeElement?.closest?.('[data-cell]')?.dataset.cell;
      const sx = main.scrollLeft, sy = main.scrollTop;
      if (!editing) {
        if (v.type !== 'timeline' || !main.contains(timeline?.root)) main.replaceChildren();
        main.className = 'db-main-area db-v-' + v.type;
        const rows = rowsOf(v);
        if (v.type === 'board') paintBoard(v, rows);
        else if (v.type === 'calendar') paintCalendar(v, rows);
        else if (v.type === 'gallery') paintGallery(v, rows);
        else if (v.type === 'timeline') paintTimeline(v);
        else paintTable(v, rows);
        main.scrollLeft = sx;
        main.scrollTop = sy;
        if (keep) main.querySelector(`[data-cell="${CSS.escape(keep)}"]`)?.focus();
      }
      ui.paint(repaint);
      repaint = false;
    }

    function paintTabs(v) {
      tabs.replaceChildren();
      for (const x of views()) {
        const t = button('db-tab', tabs, x.name + (x.personal ? loc(' · riêng') : x.mine ? ' *' : ''));
        t.setAttribute('role', 'tab');
        t.setAttribute('aria-selected', String(x.id === v.id));
        t.title = x.personal ? loc('Chế độ xem riêng của bạn') : x.mine ? loc('Bạn đã đổi bộ lọc cho riêng mình') : loc('Chế độ xem chung');
        t.addEventListener('click', () => { viewId = x.id; render(); });
      }
      button('db-tab db-newtab', tabs, '+', loc('Thêm chế độ xem')).addEventListener('click', (e) => ui.newView(e.currentTarget));
    }

    function chip(parent, o) {
      return h('span', 'db-chip db-c-' + (B.COLORS.includes(o.color) ? o.color : 'gray'), parent, o.name);
    }
    function valueNode(p, row, parent) {
      const c = B.cell(p, row, cctx());
      if (c.denied) return h('span', 'db-denied', parent, c.text);
      if (c.opts) return c.opts.forEach((o) => chip(parent, o));
      if (p.type === 'checkbox') {
        const box = h('input', 'db-check', parent);
        Object.assign(box, { type: 'checkbox', checked: Boolean(c.on), disabled: !canEdit(), tabIndex: -1 });
        box.setAttribute('aria-label', p.name);
        box.addEventListener('change', () => send([B.toggleOp(row, p)]));
        return box;
      }
      if (p.type === 'url' && /^https?:\/\//i.test(c.text)) {
        const a = Object.assign(h('a', 'db-url', parent, c.text), { href: c.text, target: '_blank', rel: 'noopener noreferrer' });
        a.tabIndex = -1;
        return a;
      }
      if (c.rows) return c.rows.forEach((r) => h('span', 'db-chip db-rel', parent, String(r.title || loc('Không tên'))));
      return parent.append(p.type === 'date' ? fmtDate(c.text) : c.text);
    }

    function paintTable(v, rows) {
      const cols = B.visible(v, m().props);
      const table = h('table', 'db-table', main);
      table.setAttribute('role', 'grid');
      table.setAttribute('aria-rowcount', String(rows.length + 1));
      const hr = h('tr', '', h('thead', '', table));
      cols.forEach((p) => {
        const th = h('th', 'db-th db-t-' + p.type, hr);
        th.scope = 'col';
        if (canEdit() && p.id !== 'title') button('db-thbtn', th, p.name, loc('Sửa thuộc tính ') + p.name).addEventListener('click', (e) => ui.editProp(p.id, e.currentTarget));
        else th.textContent = p.name;
      });
      const tb = h('tbody', '', table);
      rows.forEach((row, ri) => {
        const tr = h('tr', '', tb);
        tr.dataset.row = row.id;
        cols.forEach((p, ci) => {
          const td = h('td', 'db-td db-t-' + p.type, tr);
          td.setAttribute('role', 'gridcell');
          td.dataset.cell = ri + ':' + ci;
          td.tabIndex = ri === focus.r && ci === focus.c ? 0 : -1;
          if (p.id === 'title') {
            h('span', 'db-titletext', td, row.title || loc('Không tên'));
            button('db-open', td, '↗', loc('Mở dòng ') + (row.title || loc('Không tên'))).addEventListener('click', (e) => { e.stopPropagation(); ui.open(row.id); });
          } else valueNode(p, row, td);
          td.addEventListener('pointerdown', () => { focus = { r: ri, c: ci }; });
          td.addEventListener('dblclick', () => startEdit(row, p, td));
        });
      });
      if (!rows.length) h('p', 'db-empty', main, m().rows.length ? loc('Không có dòng nào khớp bộ lọc.') : loc('Chưa có dòng nào.'));
      if (canEdit()) button('db-add', main, loc('+ Dòng mới')).addEventListener('click', () => addRow());
      table.addEventListener('keydown', (e) => tableKey(e, rows, cols));
      table.addEventListener('focusin', (e) => {
        const at = e.target.closest?.('[data-cell]')?.dataset.cell;
        if (!at) return;
        const [r, c] = at.split(':').map(Number);
        focus = { r, c };
        table.querySelectorAll('[data-cell]').forEach((n) => { n.tabIndex = n === e.target ? 0 : -1; });
      });
    }

    function focusCell(r, c) {
      const el = main.querySelector(`[data-cell="${r}:${c}"]`);
      if (el) focus = { r, c }, el.focus();
    }
    function tableKey(e, rows, cols) {
      if (editing || !e.target.matches('[data-cell]')) return;
      const [r, c] = e.target.dataset.cell.split(':').map(Number), row = rows[r], p = cols[c];
      focus = { r, c };
      const move = { ArrowUp: [-1, 0], ArrowDown: [1, 0], ArrowLeft: [0, -1], ArrowRight: [0, 1], Home: [0, -c], End: [0, cols.length - 1 - c] }[e.key];
      if (move) {
        e.preventDefault();
        return focusCell(Math.max(0, Math.min(rows.length - 1, r + move[0])), Math.max(0, Math.min(cols.length - 1, c + move[1])));
      }
      if (!row || !p) return;
      if (e.key === 'Enter' && e.altKey) return e.preventDefault(), ui.open(row.id);
      if (e.key === 'Enter' || e.key === 'F2') return e.preventDefault(), startEdit(row, p, e.target);
      if (e.key === ' ' && p.type === 'checkbox' && canEdit()) return e.preventDefault(), send([B.toggleOp(row, p)]);
      if ((e.key === 'Delete' || e.key === 'Backspace') && canEdit() && TEXTISH.has(p.type) && p.id !== 'title') {
        e.preventDefault();
        return send(B.editOp(row, p, '').ops || []);
      }
      if (e.key.length === 1 && !e.ctrlKey && !e.metaKey && !e.altKey && TEXTISH.has(p.type) && canEdit()) e.preventDefault(), startEdit(row, p, e.target, e.key);
    }

    function startEdit(row, p, td, seed) {
      if (!canEdit()) return p.id === 'title' ? ui.open(row.id) : undefined;
      if (p.type === 'checkbox') return send([B.toggleOp(row, p)]);
      if (PICKED.has(p.type)) return ui.pick(row, p, td);
      if (!TEXTISH.has(p.type)) return;
      const inp = h('input', 'db-cellinput');
      const raw = p.id === 'title' ? row.title : row[p.id];
      Object.assign(inp, { value: seed ?? (raw == null ? '' : p.type === 'date' ? fmtDate(String(raw)) : p.type === 'number' ? B.numberText(raw) : String(raw)), maxLength: p.id === 'title' ? 500 : 2000 });
      if (p.type === 'number') inp.inputMode = 'decimal';
      inp.setAttribute('aria-label', p.name);
      editing = { row: row.id, prop: p.id };
      td.replaceChildren(inp);
      inp.focus();
      if (seed == null) inp.select();
      let done = false;
      const finish = (save, step) => {
        if (done) return;
        done = true;
        editing = null;
        const r = save ? B.editOp(row, p, inp.value) : { ok: true, ops: [] };
        if (!r.ok) toast(r.error);
        if (r.ops?.length) send(r.ops);
        else render();
        const [dr, dc] = step || [0, 0];
        focusCell(focus.r + dr, focus.c + dc);
      };
      inp.addEventListener('keydown', (e) => {
        e.stopPropagation();
        if (e.key === 'Enter' && !e.isComposing) e.preventDefault(), finish(true, [1, 0]);
        else if (e.key === 'Tab') e.preventDefault(), finish(true, [0, e.shiftKey ? -1 : 1]);
        else if (e.key === 'Escape') e.preventDefault(), finish(false);
      });
      inp.addEventListener('blur', () => finish(true));
    }

    function addRow(extra = {}) {
      const id = newId();
      send(B.newRowOps(m().rows, id, { title: '', ...extra }, keys));
      ui.open(id);
    }
    rowBtn.addEventListener('click', () => addRow());
    propBtn.addEventListener('click', (e) => ui.editProp(null, e.currentTarget));
    viewBtn.addEventListener('click', (e) => ui.editView(e.currentTarget));
    searchEl.addEventListener('input', () => render());
    importBtn.addEventListener('click', () => picker.click());
    picker.addEventListener('change', async () => {
      const f = picker.files?.[0];
      picker.value = '';
      if (!f) return;
      if (f.size > 5 << 20) return toast(loc('Tệp quá lớn (tối đa 5 MB)'));
      if (!liveTok) return toast(loc('Chưa kết nối máy chủ — thử lại sau'));
      toast(loc('Đang nhập tệp…'), 20000);
      try {
        const r = await fetch(`/t/${liveTok}/_live/import`, { method: 'POST', body: await f.arrayBuffer() }), j = await r.json();
        const left = r.ok ? window.Live.importNotes?.(j) ?? '' : '';
        toast(r.ok ? loc('Đã nhập {0} dòng.', j.rows || 0) + left : j.error || loc('Không nhập được tệp'), left ? 15000 : undefined);
      } catch (_) {
        toast(loc('Mất kết nối — chưa nhập được tệp'));
      }
    });

    function groupProp(v) {
      const props = m().props;
      return props.find((p) => p.id === v.group && p.type === 'select') || props.find((p) => p.type === 'select');
    }
    function cardEl(row, parent, v, opts = {}) {
      const el = h('div', 'db-card', parent);
      el.dataset.row = row.id;
      el.tabIndex = 0;
      el.setAttribute('role', 'button');
      el.setAttribute('aria-label', row.title || loc('Không tên'));
      if (opts.snippet) {
        const first = m().body.get(row.id)?.find((b) => list(b.runs).length);
        if (first) h('p', 'db-snippet', el, list(first.runs).map((r) => r.t).join('').slice(0, 160));
      }
      h('div', 'db-cardtitle', el, row.title || loc('Không tên'));
      const meta = h('div', 'db-meta', el);
      for (const p of B.visible(v, m().props).filter((x) => x.id !== 'title' && x.id !== opts.skip).slice(0, 4)) {
        const c = B.cell(p, row, cctx());
        if (!c.text && !c.on) continue;
        const line = h('span', 'db-metaitem', meta);
        line.title = p.name;
        valueNode(p, row, line);
      }
      el.addEventListener('click', () => { if (!drag?.moved) ui.open(row.id); });
      el.addEventListener('keydown', (e) => {
        if (e.target !== el) return;
        if (e.key === 'Enter' || e.key === ' ') return e.preventDefault(), ui.open(row.id);
        if (opts.onArrow && e.altKey && (e.key === 'ArrowLeft' || e.key === 'ArrowRight' || e.key === 'ArrowUp' || e.key === 'ArrowDown')) e.preventDefault(), opts.onArrow(e.key);
      });
      if (opts.drag && canEdit()) {
        h('span', 'db-grip', el, '⠿').setAttribute('aria-hidden', 'true');
        el.setAttribute('aria-keyshortcuts', 'Alt+ArrowLeft Alt+ArrowRight Alt+ArrowUp Alt+ArrowDown');
        el.addEventListener('pointerdown', (e) => startDrag(e, row.id, el));
      }
      return el;
    }

    function paintBoard(v, rows) {
      const p = groupProp(v);
      if (!p) return h('p', 'db-empty', main, canEdit() ? loc('Kanban cần một thuộc tính “Chọn một”. Thêm bằng nút “+ Thuộc tính”.') : loc('Chưa có thuộc tính để nhóm.'));
      const sorted = list(v.sorts).length > 0;
      const gs = B.groups(rows, p);
      gs.forEach((g, gi) => {
        const sec = h('section', 'db-col', main);
        sec.dataset.group = g.id;
        sec.setAttribute('aria-label', loc('Nhóm ') + g.name);
        const head = h('header', 'db-colhead', sec);
        chip(head, g);
        h('span', 'db-n', head, String(g.rows.length));
        const body = h('div', 'db-cards', sec);
        g.rows.forEach((row, i) => cardEl(row, body, v, {
          drag: true, skip: p.id,
          onArrow: (key) => {
            const to = key === 'ArrowLeft' ? gs[gi - 1] : key === 'ArrowRight' ? gs[gi + 1] : g;
            if (!to) return;
            const slot = to === g ? (key === 'ArrowUp' ? i - 1 : i + 2) : to.rows.length;
            if (slot < 0) return;
            send(B.moveOps(m().rows, to.rows, row.id, p, to.id, sorted ? null : slot, keys)).then(() => main.querySelector(`[data-row="${CSS.escape(row.id)}"]`)?.focus());
          },
        }));
        if (canEdit()) button('db-add', sec, loc('+ Thêm')).addEventListener('click', () => addRow(g.id ? { [p.id]: g.id } : {}));
      });
      main.dataset.prop = p.id;
    }

    function startDrag(e, id, el) {
      if (e.button !== 0 || drag || e.target.closest('input,select,a')) return;
      if (e.pointerType === 'touch' && !e.target.closest('.db-grip')) return;
      drag = { id, el, x0: e.clientX, y0: e.clientY, moved: false, pid: e.pointerId, ghost: null, mark: null, target: null };
      if (e.pointerType === 'touch') e.preventDefault();
    }
    function dropTarget(x, y) {
      const col = document.elementsFromPoint(x, y).map((n) => n.closest?.('.db-col[data-group]')).find(Boolean);
      if (!col) return null;
      const cards = [...col.querySelectorAll('.db-cards > .db-card')].filter((n) => n !== drag.el);
      let slot = cards.length, before = null;
      for (let i = 0; i < cards.length; i++) {
        const r = cards[i].getBoundingClientRect();
        if (y < r.top + r.height / 2) { slot = i; before = cards[i]; break; }
      }
      return { group: col.dataset.group, slot, list: col.querySelector('.db-cards'), before };
    }
    addEventListener('pointermove', (e) => {
      if (!drag || e.pointerId !== drag.pid) return;
      if (!drag.moved) {
        if (Math.hypot(e.clientX - drag.x0, e.clientY - drag.y0) < 5) return;
        drag.moved = true;
        const r = drag.el.getBoundingClientRect();
        Object.assign(drag, { dx: e.clientX - r.left, dy: e.clientY - r.top, ghost: drag.el.cloneNode(true), mark: h('div', 'db-drop') });
        drag.ghost.classList.add('db-ghost');
        drag.ghost.style.width = r.width + 'px';
        root.append(drag.ghost);
        drag.el.classList.add('db-dragging');
      }
      e.preventDefault();
      drag.ghost.style.transform = `translate(${e.clientX - drag.dx}px, ${e.clientY - drag.dy}px)`;
      drag.target = dropTarget(e.clientX, e.clientY);
      if (drag.target) drag.target.list.insertBefore(drag.mark, drag.target.before);
      else drag.mark.remove();
    }, { passive: false });
    function endDrag(e, drop) {
      if (!drag || e.pointerId !== drag.pid) return;
      const d = drag;
      d.ghost?.remove();
      d.mark?.remove();
      d.el.classList.remove('db-dragging');
      setTimeout(() => { if (drag === d) drag = null; if (pending) pending = false, render(); }, 0);
      if (!drop || !d.moved || !d.target) return;
      const v = current(), p = groupProp(v), g = B.groups(rowsOf(v), p).find((x) => x.id === d.target.group);
      const groupRows = g ? g.rows : [], from = groupRows.findIndex((r) => r.id === d.id);
      const slot = list(v.sorts).length ? null : d.target.slot + (from >= 0 && from <= d.target.slot ? 1 : 0);
      send(B.moveOps(m().rows, groupRows, d.id, p, d.target.group, slot, keys));
    }
    addEventListener('pointerup', (e) => endDrag(e, true));
    addEventListener('pointercancel', (e) => endDrag(e, false));

    function paintCalendar(v, rows) {
      const p = m().props.find((x) => x.id === v.date && x.type === 'date') || m().props.find((x) => x.type === 'date');
      if (!p) return h('p', 'db-empty', main, canEdit() ? loc('Lịch cần một thuộc tính “Ngày”. Thêm bằng nút “+ Thuộc tính”.') : loc('Chưa có thuộc tính ngày.'));
      const now = new Date();
      month ||= { y: now.getFullYear(), m: now.getMonth() + 1 };
      const head = h('div', 'db-calhead', main);
      const prev = button('db-ibtn', head, '‹', loc('Tháng trước'));
      h('h2', 'db-month', head, loc(`Tháng {0}, {1}`, month.m, month.y));
      const next = button('db-ibtn', head, '›', loc('Tháng sau'));
      const todayBtn = button('db-btn', head, loc('Hôm nay'));
      const step = (n) => { const d = new Date(month.y, month.m - 1 + n, 1); month = { y: d.getFullYear(), m: d.getMonth() + 1 }; render(); };
      prev.addEventListener('click', () => step(-1));
      next.addEventListener('click', () => step(1));
      todayBtn.addEventListener('click', () => { month = null; render(); });
      const grid = h('div', 'db-cal', main);
      grid.setAttribute('role', 'grid');
      for (const w of WEEKDAYS) h('div', 'db-wd', grid, w).setAttribute('role', 'columnheader');
      const today = `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, '0')}-${String(now.getDate()).padStart(2, '0')}`;
      for (const week of B.monthGrid(month.y, month.m, rows, p)) {
        for (const d of week) {
          const cell = h('div', 'db-day' + (d.inMonth ? '' : ' db-out') + (d.date === today ? ' db-today' : ''), grid);
          cell.setAttribute('role', 'gridcell');
          cell.setAttribute('aria-label', fmtDate(d.date) + (d.rows.length ? loc(`, {0} dòng`, d.rows.length) : ''));
          h('span', 'db-dnum', cell, String(d.day));
          for (const r of d.rows) {
            const b = button('db-calrow', cell, r.title || loc('Không tên'));
            b.addEventListener('click', () => ui.open(r.id));
          }
          if (canEdit()) button('db-dayadd', cell, '+', loc('Thêm dòng ngày ') + fmtDate(d.date)).addEventListener('click', () => addRow({ [p.id]: d.date }));
        }
      }
      const undated = rows.filter((r) => !r[p.id]).length;
      if (undated) h('p', 'db-note', main, loc(`{0} dòng chưa có {1} không hiện trên lịch.`, undated, p.name.toLocaleLowerCase('vi')));
    }

    let timeline = null;
    function paintTimeline(v) {
      if (!window.Timeline) return h('p', 'db-empty', main, loc('Đang tải dòng thời gian…'));
      if (!B.timelineProps(v, m().props, selfPage).start) return main.replaceChildren(), h('p', 'db-empty', main, canEdit() ? loc('Dòng thời gian cần một thuộc tính “Ngày”. Thêm bằng nút “+ Thuộc tính”.') : loc('Chưa có thuộc tính ngày.'));
      timeline ||= window.Timeline.mount(document.createElement('div'), {
        noun: loc('Dòng'), canEdit, send, state: () => state, open: (id) => ui.open(id),
        today: () => { const n = new Date(); return `${n.getFullYear()}-${String(n.getMonth() + 1).padStart(2, '0')}-${String(n.getDate()).padStart(2, '0')}`; },
        items: () => B.timelineItems(rowsOf(current()), current(), m().props, selfPage),
        opsFor: (id, d) => { const row = m().rows.find((r) => r.id === id); return row ? B.timelineOps(row, current(), m().props, selfPage, d.start, d.end) : []; },
      });
      if (!main.contains(timeline.root)) main.append(timeline.root);
      timeline.render();
    }

    function paintGallery(v, rows) {
      const grid = h('div', 'db-gallery', main);
      for (const r of rows) cardEl(r, grid, v, { snippet: true });
      if (!rows.length) h('p', 'db-empty', main, loc('Không có dòng nào.'));
      if (canEdit()) button('db-add', main, loc('+ Dòng mới')).addEventListener('click', () => addRow());
    }

    function goWanted() {
      if (!wanted) return;
      const { k, id } = wanted;
      wanted = null;
      if (k === 'open-card') return void ui.open(id);
      const c = isObj(state.comments) ? state.comments[id] : null;
      const root = c?.parent && isObj(state.comments[c.parent]) ? state.comments[c.parent] : c;
      if (root?.row) ui.open(root.row);
    }
    addEventListener('message', (e) => {
      if (e.source !== window.parent || window.parent === window || !isObj(e.data)) return;
      const d = e.data;
      if (d.k === 'people' && Array.isArray(d.list)) {
        people = d.list.filter((p) => isObj(p) && Number.isInteger(p.id) && p.id > 0 && typeof p.name === 'string');
        if (!viewsLoaded) loadPersonal();
        render();
      } else if ((d.k === 'open-card' || d.k === 'open-thread') && typeof d.id === 'string' && ID.test(d.id)) {
        wanted = d;
        if (ready) goWanted();
      }
    });

    function setMe(next) {
      const could = canEdit();
      me = next;
      root.classList.toggle('db-ro', !canEdit());
      if (could !== canEdit()) repaint = true;
    }
    function onHello(h0, st) {
      final = Boolean(h0.final);
      setMe(h0.me);
      if (h0.liveToken) liveTok = h0.liveToken;
      selfPage = B.pageId(h0.page) || B.pageId(location.pathname) || '';
      state = st;
      ready = true;
      if (!viewsLoaded) loadPersonal();
      render();
      const want = location.hash.startsWith('#card=') ? decodeURIComponent(location.hash.slice(6)) : null;
      if (want && m().alive.has(want)) ui.open(want);
      goWanted();
    }
    const live = window.Live.connect({
      onHello,
      onBatch: (ops, st) => { state = st; render(); },
      onSettle: (refsOut, st) => { state = st; render(); },
      onStatus: (t) => { statusEl.textContent = t; statusEl.hidden = !t; },
      onNotice: toast,
      onGone: () => { setMe(live.me); state = live.state; render(); },
    });
    window.DbApp = { get state() { return state; }, get me() { return me; }, live, app, ui, render };
  }

  const dir = /^(.*\/)db@1\.js(?:[?#].*)?$/.exec(SELF)?.[1];
  if (dir && !window.Timeline) {
    const js = document.createElement('script');
    js.src = dir + 'timeline@1.js';
    js.addEventListener('load', () => window.DbApp?.render());
    document.head.append(js);
    document.head.append(Object.assign(document.createElement('link'), { rel: 'stylesheet', href: dir + 'timeline@1.css' }));
  }
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', init);
  else init();
})();
