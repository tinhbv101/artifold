(() => {
  const B = window.DbEdit;
  const COLOR_NAMES = { gray: 'Xám', yellow: 'Vàng', peach: 'Cam đào', pink: 'Hồng', green: 'Xanh lá', blue: 'Xanh dương', purple: 'Tím' };
  const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);
  const list = (v) => (Array.isArray(v) ? v : []);
  const fold = (s) => String(s || '').toLocaleLowerCase('vi');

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
    s.value = value ?? '';
    return s;
  }
  function input(parent, label, value, attrs = {}) {
    const i = h('input', 'db-input', parent);
    Object.assign(i, { value: value ?? '', ...attrs });
    i.setAttribute('aria-label', label);
    return i;
  }

  function create(app) {
    let openId = null, body = null, bodyRow = null, pop = null, dirty = false;
    const { panel } = app;

    function closePop() {
      if (!pop) return;
      const back = pop.back;
      pop.el.remove();
      pop = null;
      back?.focus?.();
    }
    function popover(anchor, label) {
      closePop();
      const el = h('div', 'db-pop', app.root);
      el.setAttribute('role', 'dialog');
      el.setAttribute('aria-label', label);
      const r = anchor?.getBoundingClientRect?.() || { left: 40, bottom: 60 };
      el.style.left = Math.max(8, Math.min(innerWidth - 340, r.left)) + 'px';
      el.style.top = Math.min(innerHeight - 120, r.bottom + 4) + 'px';
      el.addEventListener('keydown', (e) => { if (e.key === 'Escape') e.preventDefault(), e.stopPropagation(), closePop(); });
      pop = { el, back: anchor };
      setTimeout(() => el.querySelector('input,select,button')?.focus(), 0);
      return el;
    }
    addEventListener('pointerdown', (e) => { if (pop && !pop.el.contains(e.target)) closePop(); }, true);

    function pick(row, p, anchor) {
      const el = popover(anchor, 'Chọn ' + p.name);
      const q = input(el, 'Tìm', '', { placeholder: 'Tìm hoặc tạo…' });
      const ul = h('ul', 'db-picks', el);
      ul.setAttribute('role', 'listbox');
      ul.setAttribute('aria-multiselectable', String(p.type !== 'select'));
      const options = () => {
        if (p.type === 'person') return app.people.map((x) => ({ id: x.id, name: x.name }));
        if (p.type === 'relation') {
          const ref = app.refs.get(p.target);
          if (ref === null) return null;
          return [...(ref?.rows.values() || [])].map((r) => ({ id: r.id, name: r.title || 'Không tên' }));
        }
        return list(p.options).filter(isObj);
      };
      const paint = () => {
        const cur = app.m().rows.find((r) => r.id === row.id) || row, chosen = p.type === 'select' ? [cur[p.id]] : list(cur[p.id]);
        const opts = options();
        ul.replaceChildren();
        if (opts === null) return h('li', 'db-note', ul, B.NO_ACCESS);
        const shown = opts.filter((o) => fold(o.name).includes(fold(q.value.trim())));
        for (const o of shown) {
          const li = h('li', 'db-pick', ul);
          li.setAttribute('role', 'option');
          li.setAttribute('aria-selected', String(chosen.includes(o.id)));
          li.tabIndex = 0;
          if (o.color) h('span', 'db-chip db-c-' + o.color, li, o.name);
          else li.append((chosen.includes(o.id) ? '✓ ' : '') + o.name);
          const choose = () => { app.send([B.toggleOp(cur, p, o.id)]).then(paint); if (p.type === 'select') closePop(); };
          li.addEventListener('click', choose);
          li.addEventListener('keydown', (e) => { if (e.key === 'Enter' || e.key === ' ') e.preventDefault(), choose(); });
        }
        const name = q.value.trim();
        if ((p.type === 'select' || p.type === 'multi') && name && !opts.some((o) => fold(o.name) === fold(name)) && app.canEdit()) {
          const li = h('li', 'db-pick db-create', ul, `+ Tạo “${name}”`);
          li.tabIndex = 0;
          li.setAttribute('role', 'option');
          const make = () => {
            const added = B.addOptionOps(p, name, 'o' + app.newId().replace(/[^A-Za-z0-9]/g, '').slice(-12));
            const prop = { ...p, options: added.ops[0]?.fields.options || p.options };
            app.send([...added.ops, B.toggleOp(cur, prop, added.id)]);
            q.value = '';
            p = prop;
            paint();
          };
          li.addEventListener('click', make);
          li.addEventListener('keydown', (e) => { if (e.key === 'Enter') e.preventDefault(), make(); });
        }
        if (!ul.childElementCount) h('li', 'db-note', ul, 'Không có lựa chọn.');
      };
      q.addEventListener('input', paint);
      q.addEventListener('keydown', (e) => {
        if (e.key === 'Enter') e.preventDefault(), ul.querySelector('[role=option]')?.click();
        if (e.key === 'ArrowDown') e.preventDefault(), ul.querySelector('[role=option]')?.focus();
      });
      ul.addEventListener('keydown', (e) => {
        const items = [...ul.querySelectorAll('[role=option]')], i = items.indexOf(document.activeElement);
        if (e.key === 'ArrowDown') e.preventDefault(), items[Math.min(items.length - 1, i + 1)]?.focus();
        if (e.key === 'ArrowUp') e.preventDefault(), (i <= 0 ? q : items[i - 1]).focus();
      });
      paint();
    }

    function editProp(id, anchor) {
      const m = app.m(), old = id ? m.props.find((p) => p.id === id) : null;
      const el = popover(anchor, old ? 'Sửa thuộc tính' : 'Thuộc tính mới');
      const name = input(el, 'Tên thuộc tính', old?.name || '', { maxLength: 100, placeholder: 'Tên thuộc tính' });
      const type = select('db-sel', el, 'Loại thuộc tính', B.TYPES, old?.type || 'text');
      const extra = h('div', 'db-propextra', el);
      let options = list(old?.options).filter(isObj).map((o) => ({ ...o }));
      const paintExtra = () => {
        extra.replaceChildren();
        const t = type.value;
        if (t === 'select' || t === 'multi') {
          options.forEach((o, i) => {
            const row = h('div', 'db-row', extra);
            const n = input(row, 'Tên lựa chọn', o.name, { maxLength: 100 });
            n.addEventListener('change', () => { options[i] = { ...o, name: n.value.trim() || o.name }; });
            const c = select('db-sel db-small', row, 'Màu', Object.entries(COLOR_NAMES), o.color);
            c.addEventListener('change', () => { options[i] = { ...options[i], color: c.value }; });
            button('db-x', row, '×', 'Xoá lựa chọn ' + o.name).addEventListener('click', () => { options.splice(i, 1); paintExtra(); });
          });
          const add = input(extra, 'Thêm lựa chọn', '', { placeholder: '+ Lựa chọn, Enter để thêm', maxLength: 100 });
          add.addEventListener('keydown', (e) => {
            if (e.key !== 'Enter' || !add.value.trim()) return;
            e.preventDefault();
            options.push({ id: 'o' + app.newId().replace(/[^A-Za-z0-9]/g, '').slice(-12), name: add.value.trim(), color: B.COLORS[(options.length + 1) % B.COLORS.length] });
            paintExtra();
            extra.querySelector('input:last-of-type')?.focus();
          });
        } else if (t === 'relation') {
          const target = input(extra, 'Liên kết cơ sở dữ liệu đích', old?.target || '', { placeholder: 'Dán liên kết trang cơ sở dữ liệu' });
          target.dataset.f = 'target';
          h('p', 'db-note', extra, 'Chỉ liên kết tới cơ sở dữ liệu bạn xem được.');
        } else if (t === 'rollup') {
          const rels = app.m().props.filter((p) => p.type === 'relation');
          const rel = select('db-sel', extra, 'Thuộc tính quan hệ', rels.map((p) => [p.id, p.name]), old?.rollup?.rel || rels[0]?.id);
          const prop = select('db-sel', extra, 'Thuộc tính đích', [], '');
          const fn = select('db-sel', extra, 'Cách tính', B.FNS, old?.rollup?.fn || 'count');
          rel.dataset.f = 'rel';
          prop.dataset.f = 'prop';
          fn.dataset.f = 'fn';
          const fill = () => {
            const ref = app.refs.get(rels.find((p) => p.id === rel.value)?.target);
            prop.replaceChildren(...(ref?.props || []).map((p) => Object.assign(document.createElement('option'), { value: p.id, textContent: p.name })));
            prop.value = old?.rollup?.prop || prop.options[0]?.value || '';
          };
          rel.addEventListener('change', fill);
          fill();
          if (!rels.length) h('p', 'db-note', extra, 'Cần một thuộc tính quan hệ trước.');
        }
      };
      type.addEventListener('change', paintExtra);
      paintExtra();
      const acts = h('div', 'db-row', el);
      button('db-btn db-main', acts, old ? 'Lưu' : 'Thêm').addEventListener('click', () => {
        const n = name.value.trim(), t = type.value;
        if (!n) return name.focus();
        const data = { name: n, type: t };
        if (t === 'select' || t === 'multi') data.options = options.filter((o) => o.name);
        if (t === 'relation') {
          const pid = B.pageId(extra.querySelector('[data-f=target]').value);
          if (!pid) return app.toast('Liên kết không chứa mã trang');
          data.target = pid;
        }
        if (t === 'rollup') {
          const f = (k) => extra.querySelector(`[data-f=${k}]`)?.value;
          if (!f('rel') || !f('prop')) return app.toast('Chọn thuộc tính quan hệ và thuộc tính đích');
          data.rollup = { rel: f('rel'), prop: f('prop'), fn: f('fn') };
        }
        if (old) {
          const fields = { ...data };
          for (const k of ['options', 'target', 'rollup']) if (!(k in data)) fields[k] = null;
          app.send([{ op: 'patch', coll: 'props', id: old.id, fields }]).then((r) => { if (r.ok && data.target) app.reloadRef(data.target); });
        } else {
          const pid = app.newId();
          app.send(B.newPropOps(app.m().props, pid, n, t, data, app.keys));
        }
        closePop();
      });
      if (old) button('db-btn db-danger', acts, 'Xoá thuộc tính').addEventListener('click', () => {
        if (!confirm(`Xoá thuộc tính “${old.name}”? Giá trị trong các dòng sẽ bị ẩn.`)) return;
        app.send([{ op: 'delete', coll: 'props', id: old.id }]);
        closePop();
      });
    }

    function newView(anchor) {
      const el = popover(anchor, 'Chế độ xem mới');
      const name = input(el, 'Tên chế độ xem', '', { maxLength: 100, placeholder: 'Tên chế độ xem' });
      const type = select('db-sel', el, 'Kiểu', B.VIEW_TYPES, 'table');
      const row = h('label', 'db-check', el), mine = h('input', '', row);
      Object.assign(mine, { type: 'checkbox', checked: !app.canEdit(), disabled: !app.canEdit() });
      h('span', '', row, 'Chỉ mình tôi thấy');
      button('db-btn db-main', el, 'Tạo').addEventListener('click', () => {
        const label = B.VIEW_TYPES.find(([v]) => v === type.value)[1];
        app.addView(type.value, name.value.trim() || label, mine.checked);
        closePop();
      });
    }

    function editView(anchor) {
      const v = app.current(), props = app.m().props, all = [B.TITLE, ...props];
      const el = popover(anchor, 'Bộ lọc và sắp xếp');
      const shared = !v.personal && app.canEdit();
      h('p', 'db-note', el, v.personal ? 'Chế độ xem riêng của bạn.' : shared ? 'Thay đổi áp dụng cho mọi người.' : 'Thay đổi chỉ áp dụng cho bạn.');
      if (v.personal || shared) {
        const name = input(el, 'Tên chế độ xem', v.name, { maxLength: 100 });
        name.addEventListener('change', () => { if (name.value.trim()) app.setView({ name: name.value.trim() }); });
        const type = select('db-sel', el, 'Kiểu', B.VIEW_TYPES, v.type);
        type.addEventListener('change', () => { app.setView({ type: type.value }); editView(anchor); });
      }
      if (v.type === 'board') {
        const g = select('db-sel', el, 'Nhóm theo', props.filter((p) => p.type === 'select').map((p) => [p.id, 'Nhóm theo ' + p.name]), v.group || '');
        g.addEventListener('change', () => app.setView({ group: g.value }));
      }
      if (v.type === 'calendar') {
        const d = select('db-sel', el, 'Ngày theo', props.filter((p) => p.type === 'date').map((p) => [p.id, 'Ngày theo ' + p.name]), v.date || '');
        d.addEventListener('change', () => app.setView({ date: d.value }));
      }
      h('h3', 'db-flabel', el, 'Bộ lọc');
      const filters = list(v.filters).filter(isObj);
      filters.forEach((f, i) => {
        const row = h('div', 'db-row', el);
        const p = all.find((x) => x.id === f.prop);
        h('span', 'db-fdesc', row, `${p?.name || '?'} ${B.OPS.find(([o]) => o === f.op)?.[1] || f.op} ${p && (p.type === 'select' || p.type === 'multi') ? B.option(p, f.val)?.name || '' : f.val ?? ''}`);
        button('db-x', row, '×', 'Bỏ bộ lọc').addEventListener('click', () => { app.setView({ filters: filters.filter((_, j) => j !== i) }); editView(anchor); });
      });
      const fr = h('div', 'db-row', el);
      const fp = select('db-sel db-small', fr, 'Thuộc tính lọc', all.map((p) => [p.id, p.name]), 'title');
      const fo = select('db-sel db-small', fr, 'Phép lọc', B.OPS, 'contains');
      const fvHost = h('span', '', fr);
      let fv = null;
      const paintVal = () => {
        const p = all.find((x) => x.id === fp.value);
        fvHost.replaceChildren();
        fv = p && (p.type === 'select' || p.type === 'multi') ? select('db-sel db-small', fvHost, 'Giá trị lọc', list(p.options).map((o) => [o.id, o.name]), '')
          : input(fvHost, 'Giá trị lọc', '', { placeholder: 'Giá trị', type: p?.type === 'date' ? 'date' : 'text' });
      };
      fp.addEventListener('change', paintVal);
      paintVal();
      button('db-btn', fr, 'Thêm lọc').addEventListener('click', () => {
        const p = all.find((x) => x.id === fp.value), f = { prop: fp.value, op: fo.value };
        if (!['empty', 'notempty', 'checked', 'unchecked'].includes(fo.value)) f.val = p?.type === 'number' && fv.value !== '' ? Number(fv.value) : fv.value;
        app.setView({ filters: [...filters, f].slice(0, 20) });
        editView(anchor);
      });
      h('h3', 'db-flabel', el, 'Sắp xếp');
      const sorts = list(v.sorts).filter(isObj);
      sorts.forEach((s, i) => {
        const row = h('div', 'db-row', el);
        h('span', 'db-fdesc', row, `${all.find((x) => x.id === s.prop)?.name || '?'} ${s.dir === 'desc' ? '↓ giảm dần' : '↑ tăng dần'}`);
        button('db-x', row, '×', 'Bỏ sắp xếp').addEventListener('click', () => { app.setView({ sorts: sorts.filter((_, j) => j !== i) }); editView(anchor); });
      });
      const sr = h('div', 'db-row', el);
      const sp = select('db-sel db-small', sr, 'Sắp xếp theo', all.map((p) => [p.id, p.name]), 'title');
      const sd = select('db-sel db-small', sr, 'Chiều', [['asc', 'Tăng dần'], ['desc', 'Giảm dần']], 'asc');
      button('db-btn', sr, 'Thêm').addEventListener('click', () => { app.setView({ sorts: [...sorts, { prop: sp.value, dir: sd.value }].slice(0, 5) }); editView(anchor); });
      if (v.type !== 'calendar') {
        h('h3', 'db-flabel', el, 'Thuộc tính hiện');
        const shown = B.visible(v, props).map((p) => p.id);
        for (const p of props) {
          const row = h('label', 'db-check', el), box = h('input', '', row);
          Object.assign(box, { type: 'checkbox', checked: shown.includes(p.id) });
          h('span', '', row, p.name);
          box.addEventListener('change', () => {
            const next = props.map((x) => x.id).filter((x) => (x === p.id ? box.checked : shown.includes(x)));
            app.setView({ props: next.length === props.length ? [] : ['title', ...next] });
          });
        }
      }
      if (v.mine) button('db-btn', el, 'Về cài đặt chung').addEventListener('click', () => { app.removeView(v); closePop(); });
      else if (v.personal || (shared && app.views().filter((x) => !x.personal).length > 1)) {
        button('db-btn db-danger', el, 'Xoá chế độ xem').addEventListener('click', () => { if (confirm(`Xoá chế độ xem “${v.name}”?`)) app.removeView(v), closePop(); });
      }
    }

    function field(parent, label) {
      const sec = h('section', 'db-field', parent);
      h('h3', 'db-flabel', sec, label);
      return sec;
    }
    function valueField(sec, row, p, ro) {
      const c = B.cell(p, row, app.cctx());
      if (p.type === 'checkbox') {
        const box = h('input', 'db-check', sec);
        Object.assign(box, { type: 'checkbox', checked: Boolean(c.on), disabled: ro });
        box.setAttribute('aria-label', p.name);
        box.addEventListener('change', () => app.send([B.toggleOp(row, p)]));
        return;
      }
      if (['select', 'multi', 'person', 'relation'].includes(p.type)) {
        const wrap = h('div', 'db-chips', sec);
        if (c.denied) h('span', 'db-denied', wrap, c.text);
        for (const o of c.opts || []) h('span', 'db-chip db-c-' + o.color, wrap, o.name);
        for (const x of c.people || []) h('span', 'db-chip', wrap, x.name);
        for (const r of c.rows || []) h('span', 'db-chip db-rel', wrap, r.title || 'Không tên');
        if (!ro && !c.denied) button('db-btn db-small', wrap, 'Chọn', 'Chọn ' + p.name).addEventListener('click', (e) => pick(row, p, e.currentTarget));
        return;
      }
      if (p.type === 'rollup' || ro) return void h('div', c.denied ? 'db-denied' : 'db-val', sec, p.type === 'date' ? c.text.split('-').reverse().join('/') : c.text || '—');
      const inp = input(sec, p.name, row[p.id] ?? '', { type: p.type === 'date' ? 'date' : p.type === 'number' ? 'number' : p.type === 'url' ? 'url' : 'text', step: 'any' });
      inp.dataset.f = 'v:' + p.id;
      inp.addEventListener('change', () => {
        const r = B.editOp(row, p, inp.value);
        if (!r.ok) return app.toast(r.error);
        app.send(r.ops);
      });
    }

    function comments(row) {
      const sec = field(panel, 'Bình luận'), cs = isObj(app.state.comments) ? app.state.comments : {};
      const all = Object.entries(cs).filter(([, c]) => isObj(c) && c.gone !== 1 && typeof c.text === 'string').map(([id, c]) => ({ ...c, id }));
      const byAt = (a, b) => (a.at ?? Infinity) - (b.at ?? Infinity) || (a.id < b.id ? -1 : 1);
      for (const t of all.filter((c) => !c.parent && c.row === row.id).sort(byAt)) {
        const th = h('div', 'db-thread', sec);
        for (const c of [t, ...all.filter((x) => x.parent === t.id).sort(byAt)]) {
          h('div', 'db-cmeta', th, (c.by || 'Bạn') + (c.at ? ' · ' + new Date(c.at * 1000).toLocaleString('vi-VN') : ''));
          h('p', 'db-ctext', th, c.text);
        }
        if (app.canEdit()) composer(th, 'Trả lời', (text) => app.send([{ op: 'set', coll: 'comments', id: app.newId(), data: { row: row.id, parent: t.id, text } }]));
      }
      if (app.canEdit()) composer(sec, 'Bình luận mới', (text) => app.send([{ op: 'set', coll: 'comments', id: app.newId(), data: { row: row.id, text } }]));
      else h('p', 'db-note', sec, 'Cần quyền sửa để bình luận.');
    }
    function composer(parent, label, onSend) {
      const wrap = h('div', 'db-row', parent), ta = h('textarea', 'db-input', wrap);
      Object.assign(ta, { rows: 2, placeholder: label, maxLength: 4000 });
      ta.setAttribute('aria-label', label);
      const go = () => { const t = ta.value.trim(); if (t) onSend(t), ta.value = '', dirty = true; };
      ta.addEventListener('keydown', (e) => { if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) e.preventDefault(), go(); });
      button('db-btn', wrap, 'Gửi').addEventListener('click', go);
    }

    function open(id) {
      if (!app.m().alive.has(id)) return;
      openId = id;
      paint(true);
      panel.querySelector('.db-ptitle')?.focus();
    }
    function close() {
      const back = openId;
      body?.flush();
      openId = null;
      body = bodyRow = null;
      panel.hidden = true;
      panel.replaceChildren();
      if (back) app.root.querySelector(`[data-row="${CSS.escape(back)}"] .db-open, .db-card[data-row="${CSS.escape(back)}"]`)?.focus();
    }
    panel.addEventListener('keydown', (e) => { if (e.key === 'Escape' && !e.defaultPrevented && !pop) close(); });
    panel.addEventListener('focusout', () => setTimeout(() => { if (dirty && !panel.contains(document.activeElement)) paint(true); }, 0));

    function paint(force) {
      if (!openId) return;
      const row = app.m().rows.find((r) => r.id === openId);
      if (!row) return close();
      const active = panel.contains(document.activeElement) ? document.activeElement : null;
      const typing = active && (active.tagName === 'TEXTAREA' || (active.tagName === 'INPUT' && active.type !== 'checkbox'));
      const inBody = active && body?.el.contains(active);
      if (!force && (typing || inBody)) {
        if (inBody) body.render();
        dirty = true;
        return;
      }
      dirty = false;
      panel.hidden = false;
      const scroll = panel.scrollTop, fk = active?.dataset?.f;
      const keepBody = body && bodyRow === row.id ? body.el : null;
      panel.replaceChildren();
      const ro = !app.canEdit();
      const top = h('div', 'db-phead', panel);
      const title = h(ro ? 'h2' : 'input', 'db-ptitle', top);
      if (ro) title.textContent = row.title || 'Không tên', title.tabIndex = -1;
      else {
        Object.assign(title, { value: row.title || '', maxLength: 500, placeholder: 'Không tên' });
        title.setAttribute('aria-label', 'Tên dòng');
        title.dataset.f = 'title';
        title.addEventListener('change', () => app.send(B.editOp(row, B.TITLE, title.value).ops || []));
      }
      button('db-ibtn', top, '×', 'Đóng').addEventListener('click', close);
      const props = h('div', 'db-props', panel);
      for (const p of app.m().props) valueField(field(props, p.name), row, p, ro);
      const bodySec = field(panel, 'Nội dung');
      if (keepBody) bodySec.append(keepBody), body.render();
      else {
        bodyRow = row.id;
        body = window.DbBody.mount(bodySec, { row: row.id, blocks: () => app.m().body.get(row.id) || [], canEdit: app.canEdit, send: app.send, newId: app.newId, keys: app.keys });
      }
      if (app.member()) comments(row);
      if (!ro) button('db-btn db-danger', panel, 'Xoá dòng').addEventListener('click', () => {
        if (!confirm(`Xoá dòng “${row.title || 'Không tên'}”?`)) return;
        const blocks = (app.m().body.get(row.id) || []).map((b) => ({ op: 'delete', coll: 'body', id: b.id }));
        app.send([{ op: 'delete', coll: 'rows', id: row.id }, ...blocks].slice(0, 100)).then(close);
      });
      panel.scrollTop = scroll;
      if (fk) panel.querySelector(`[data-f="${CSS.escape(fk)}"]`)?.focus();
    }

    return { open, close, paint: () => paint(false), editProp, editView, newView, pick, get openId() { return openId; } };
  }

  window.DbUI = { create };
})();
