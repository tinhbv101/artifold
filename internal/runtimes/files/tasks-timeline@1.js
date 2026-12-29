(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const EVERY = [['', loc('Không lặp')], ['daily', loc('Hằng ngày')], ['weekly', loc('Hằng tuần')], ['monthly', loc('Hằng tháng')]];
  const UNIT = { daily: loc('ngày'), weekly: loc('tuần'), monthly: loc('tháng') };
  const WEEKDAYS = [['', loc('Cùng thứ')], ['1', loc('Thứ Hai')], ['2', loc('Thứ Ba')], ['3', loc('Thứ Tư')], ['4', loc('Thứ Năm')], ['5', loc('Thứ Sáu')], ['6', loc('Thứ Bảy')], ['7', loc('Chủ Nhật')]];
  const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);
  const list = (v) => (Array.isArray(v) ? v : []);
  const fmt = (d) => (d ? d.split('-').reverse().join('/') : '');

  function h(tag, cls, parent, text) {
    const el = document.createElement(tag);
    if (cls) el.className = cls;
    if (text != null) el.textContent = text;
    if (parent) parent.append(el);
    return el;
  }
  function control(tag, parent, label, key, attrs) {
    const el = Object.assign(h(tag, tag === 'select' ? 'tk-sel' : 'tk-input', parent), attrs);
    el.setAttribute('aria-label', label);
    el.dataset.f = key;
    return el;
  }
  function options(sel, opts, value) {
    for (const [v, t] of opts) Object.assign(h('option', '', sel, t), { value: v });
    sel.value = value;
    return sel;
  }

  function startField(x) {
    const { c, ro } = x, f = x.field(loc('Ngày bắt đầu'));
    const start = control('input', f, loc('Ngày bắt đầu'), 'tl:start', { type: 'date', value: c.start || '', disabled: ro });
    if (c.due) start.max = c.due;
    start.addEventListener('change', () => x.patch({ start: start.value || null }));
    const row = h('label', 'tk-check', f), box = control('input', row, loc('Đánh dấu là mốc'), 'tl:mile', { type: 'checkbox', checked: c.milestone === 1, disabled: ro });
    h('span', '', row, loc('Mốc (hiện hình thoi trên dòng thời gian)'));
    box.addEventListener('change', () => x.patch({ milestone: box.checked ? 1 : null }));
  }

  function estimateField(x) {
    const f = x.field(loc('Ước lượng (giờ)'));
    const hours = control('input', f, loc('Ước lượng (giờ)'), 'tl:est', { type: 'number', min: 0.25, max: 1000, step: 0.25, value: x.c.estimate || '', disabled: x.ro });
    hours.addEventListener('change', () => {
      if (hours.checkValidity()) x.patch({ estimate: Number(hours.value) || null });
      else hours.reportValidity();
    });
  }

  function depsField(x) {
    const { c, ro, cards } = x, f = x.field(loc('Phải xong trước'));
    const byId = new Map(cards.map((k) => [k.id, k])), deps = list(c.deps).filter((id) => byId.has(id));
    const chips = h('div', 'tk-chips', f);
    for (const id of deps) {
      const chip = h('span', 'tk-chip tk-dep', chips);
      const open = Object.assign(h('button', 'tk-link', chip, byId.get(id).title), { type: 'button' });
      open.addEventListener('click', () => x.open(id));
      if (ro) continue;
      const del = Object.assign(h('button', 'tk-x', chip, '×'), { type: 'button' });
      del.setAttribute('aria-label', loc('Bỏ phụ thuộc ') + byId.get(id).title);
      del.addEventListener('click', () => { const rest = deps.filter((d) => d !== id); x.patch({ deps: rest.length ? rest : null }); });
    }
    if (!deps.length) h('p', 'tk-note', f, ro ? loc('Không phụ thuộc việc nào.') : loc('Việc này bắt đầu được ngay.'));
    if (ro || deps.length >= 50) return;
    const free = cards.filter((k) => k.id !== c.id && !deps.includes(k.id));
    const add = options(control('select', f, loc('Thêm việc phải xong trước'), 'tl:dep', {}), [['', loc('+ Thêm việc phải xong trước')], ...free.map((k) => [k.id, k.title])], '');
    add.addEventListener('change', () => { if (add.value) x.patch({ deps: [...deps, add.value] }); });
  }

  function recurValue(every, n, wd, day, anchor) {
    if (!every) return null;
    const r = { every, interval: Math.max(1, Math.min(365, Math.round(Number(n) || 1))) };
    if (every === 'weekly' && wd) r.weekday = Number(wd);
    if (every === 'monthly' && day) r.day = Math.max(1, Math.min(31, Math.round(Number(day))));
    else if (every === 'monthly' && anchor) r.anchor = anchor;
    return r;
  }

  function recurField(x) {
    const { c, ro } = x, r = isObj(c.recur) ? c.recur : null, f = x.field(loc('Lặp lại'));
    const row = h('div', 'tk-row', f);
    const every = options(control('select', row, loc('Lặp lại'), 'tl:every', { disabled: ro }), EVERY, r?.every || '');
    const n = control('input', row, loc('Mỗi bao nhiêu ') + (UNIT[r?.every] || loc('kỳ')), 'tl:n', { type: 'number', min: 1, max: 365, value: r?.interval || 1, disabled: ro });
    n.hidden = !r;
    const wd = options(control('select', row, loc('Thứ trong tuần'), 'tl:wd', { disabled: ro }), WEEKDAYS, String(r?.weekday || ''));
    wd.hidden = r?.every !== 'weekly';
    const day = control('input', row, loc('Ngày trong tháng'), 'tl:day', { type: 'number', min: 1, max: 31, value: r?.day || '', placeholder: loc('Ngày'), disabled: ro });
    day.hidden = r?.every !== 'monthly';
    const save = () => x.patch({ recur: recurValue(every.value, n.value, wd.value, day.value, r?.anchor) });
    for (const el of [every, n, wd, day]) el.addEventListener('change', save);
    if (!r) return;
    const next = window.Timeline?.nextDate(c.due || c.start || x.today, r);
    h('p', 'tk-note', f, (next ? loc(`Lần tới: {0}. `, fmt(next)) : '') + loc('Khi thẻ vào cột hoàn thành, thẻ kế tiếp được tạo tự động.'));
  }

  function fields(x) {
    startField(x);
    estimateField(x);
    depsField(x);
    recurField(x);
  }

  window.TasksTimeline = { fields, recurValue };
})();
