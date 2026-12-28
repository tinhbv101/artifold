(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const F = window.FormEdit, E = window.SheetEngine;
  const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);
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

  function init() {
    const root = document.getElementById('form');
    if (!root || !F || !E || !window.Live) return;
    root.classList.add('fm-on');
    const keys = { keyBetween: E.keyBetween, rekey: E.rekey };
    let base = location.pathname.split('/').slice(0, 3).join('/');
    let tokenAsk = 0;
    const freshBase = () => new Promise((resolve) => {
      if (!window.parent || window.parent === window) return resolve(null);
      const n = ++tokenAsk;
      const done = (v) => { removeEventListener('message', onMsg); clearTimeout(timer); resolve(v); };
      const onMsg = (e) => {
        const d = e.data;
        if (e.source !== window.parent || !isObj(d) || d.k !== 'form-token' || d.n !== n) return;
        const m = typeof d.url === 'string' ? /^https?:\/\/[^/]+(\/t\/[A-Za-z0-9._~-]+)\//.exec(d.url) : null;
        done(m ? m[1] : null);
      };
      const timer = setTimeout(() => done(null), 8000);
      addEventListener('message', onMsg);
      window.parent.postMessage({ k: 'form-token', n }, '*');
    });
    const prefix = Math.random().toString(36).slice(2, 8);
    let state = {}, me = null, final = false, paused = false, liveTok = null, pageTitle = '', mode = 'edit', idN = 0;
    let page = '', fill = null, visit = '', fileN = 0;
    const drafts = {}, drawFiles = {};
    let values = {}, errors = {}, sent = null, sending = false, addType = 'text', approval = false, own = null, ownKey = '';
    const canEdit = () => Boolean(me?.canEdit && !final);
    const isPublic = () => Boolean(me && !(me.id > 0));
    const newId = () => `${me?.client || prefix}:${prefix}${++idN}`.slice(0, 40).replace(/[^A-Za-z0-9_.~:@+-]/g, '');

    const bar = h('div', 'fm-bar', root);
    const statusEl = h('span', 'fm-status', bar);
    statusEl.hidden = true;
    const main = h('div', 'fm-main', root);
    const toastEl = h('div', 'fm-toast', root);
    toastEl.setAttribute('role', 'status');
    toastEl.setAttribute('aria-live', 'polite');
    let toastTimer = 0;
    function toast(text) {
      toastEl.textContent = text;
      toastEl.hidden = !text;
      clearTimeout(toastTimer);
      if (text) toastTimer = setTimeout(() => { toastEl.hidden = true; }, 4000);
    }
    toastEl.hidden = true;

    const fields = () => F.ordered(state);
    const set = () => F.settings(state);
    const send = (ops) => {
      if (!ops.length) return;
      live.send(ops).then((r) => { if (r && !r.ok && r.error) toast(r.error); });
    };
    const patchSettings = (f) => send([state.settings?.form ? { op: 'patch', coll: 'settings', id: 'form', fields: f }
      : { op: 'set', coll: 'settings', id: 'form', data: Object.fromEntries(Object.entries(f).filter(([, v]) => v !== null)) }]);
    const patchField = (id, f) => send([{ op: 'patch', coll: 'fields', id, fields: f }]);

    function render() {
      const a = document.activeElement, keep = a && root.contains(a) && a.dataset.k
        ? { k: a.dataset.k, value: a.value, s: a.selectionStart, e: a.selectionEnd, text: /^(INPUT|TEXTAREA)$/.test(a.tagName) && !/^(checkbox|radio)$/.test(a.type) } : null;
      renderBar();
      fill = null;
      main.replaceChildren();
      if (canEdit() && mode === 'edit') renderEditor();
      else renderFill();
      if (!keep) return;
      const b = main.querySelector(`[data-k="${CSS.escape(keep.k)}"]`) || bar.querySelector(`[data-k="${CSS.escape(keep.k)}"]`);
      if (!b) return;
      if (keep.text) b.value = keep.value;
      b.focus();
      if (keep.text && keep.s != null) try { b.setSelectionRange(keep.s, keep.e); } catch (_) {}
    }

    function renderBar() {
      bar.querySelectorAll('.fm-tools').forEach((n) => n.remove());
      if (!canEdit()) return;
      const tools = h('div', 'fm-tools');
      bar.prepend(tools);
      const tabs = h('div', 'fm-tabs', tools);
      tabs.setAttribute('role', 'group');
      tabs.setAttribute('aria-label', loc('Chế độ'));
      for (const [m, t] of [['edit', loc('Soạn câu hỏi')], ['fill', loc('Xem trước')]]) {
        const b = button('fm-btn', tabs, t);
        b.setAttribute('aria-pressed', String(mode === m));
        b.addEventListener('click', () => { mode = m; render(); });
      }
      const s = set(), info = F.sys(state), count = Number.isInteger(info.count) ? info.count : 0;
      h('span', 'fm-count', tools, loc(`{0} câu trả lời`, count.toLocaleString('vi-VN')));
      if (info.sheet) {
        button('fm-btn', tools, loc('Mở bảng câu trả lời')).addEventListener('click', () => window.parent.postMessage({ k: 'open-page', id: info.sheet }, '*'));
      }
      if (!me?.owner) return;
      const pub = h('label', 'fm-check', tools);
      const box = h('input', '', pub);
      box.type = 'checkbox';
      box.checked = s.public === 1;
      box.dataset.k = 'set-public';
      const limited = info.steps > 0 || info.tries > 0;
      box.disabled = limited && s.public !== 1;
      box.addEventListener('change', () => patchSettings({ public: box.checked ? 1 : null }));
      pub.append(loc(' Nhận câu trả lời qua liên kết công khai'));
      if (box.disabled) h('span', '', pub, info.steps > 0 ? loc(' (tắt vì biểu mẫu có bước duyệt)') : loc(' (tắt vì biểu mẫu có giới hạn số lượt)'));
      const close = button('fm-btn' + (s.closed === 1 ? ' fm-main-btn' : ''), tools, s.closed === 1 ? loc('Mở lại biểu mẫu') : loc('Đóng biểu mẫu'));
      if (fields().some((f) => f.type === 'file')) {
        const lab = h('label', 'fm-check', tools), files = h('input', '', lab);
        files.type = 'checkbox';
        files.checked = s.files === 1;
        files.dataset.k = 'set-files';
        files.addEventListener('change', () => patchSettings({ files: files.checked ? 1 : null }));
        lab.append(loc(' Nhận tệp từ khách qua liên kết công khai'));
      }
      close.addEventListener('click', () => patchSettings({ closed: s.closed === 1 ? null : 1 }));
    }

    function textInput(parent, label, value, k, onSave, opts = {}) {
      const wrap = h('label', 'fm-elabel', parent);
      h('span', '', wrap, label);
      const el = h(opts.long ? 'textarea' : 'input', 'fm-input', wrap);
      if (!opts.long) el.type = 'text';
      else el.rows = 2;
      el.value = value;
      el.dataset.k = k;
      if (opts.max) el.maxLength = opts.max;
      if (opts.placeholder) el.placeholder = opts.placeholder;
      el.addEventListener('change', () => onSave(el.value));
      return el;
    }

    function renderEditor() {
      const s = set();
      const head = h('section', 'fm-card fm-head', main);
      head.setAttribute('aria-label', loc('Thông tin biểu mẫu'));
      textInput(head, loc('Tiêu đề'), str(s.title), 'set-title', (v) => patchSettings({ title: v.trim() ? v.trim() : null }), { max: 200, placeholder: pageTitle });
      textInput(head, loc('Mô tả'), str(s.description), 'set-desc', (v) => patchSettings({ description: v.trim() ? v : null }), { long: true, max: 2000 });
      textInput(head, loc('Lời cảm ơn sau khi gửi'), str(s.confirm), 'set-confirm', (v) => patchSettings({ confirm: v.trim() ? v.trim() : null }), { max: 500, placeholder: loc('Cảm ơn bạn! Câu trả lời đã được ghi nhận.') });
      const list = fields();
      if (!list.length) h('p', 'fm-note', main, loc('Chưa có câu hỏi nào. Thêm câu hỏi đầu tiên bên dưới.'));
      list.forEach((f, i) => renderFieldEditor(f, i, list));
      const add = h('div', 'fm-add', main);
      const sel = h('select', 'fm-sel', add);
      sel.setAttribute('aria-label', loc('Loại câu hỏi mới'));
      sel.dataset.k = 'add-type';
      for (const [v, t] of F.TYPES) Object.assign(h('option', '', sel, t), { value: v });
      sel.value = addType;
      sel.addEventListener('change', () => { addType = sel.value; });
      const btn = button('fm-btn fm-main-btn', add, loc('+ Thêm câu hỏi'));
      btn.disabled = list.length >= F.LIMITS.fields;
      btn.addEventListener('click', () => send(F.addFieldOps(fields(), addType, fields().length, newId(), keys)));
    }

    function renderFieldEditor(f, i, list) {
      const card = h('section', 'fm-card fm-field' + (f.type === 'heading' ? ' fm-is-heading' : ''), main);
      card.setAttribute('aria-label', loc(`Câu hỏi {0}`, i + 1));
      const top = h('div', 'fm-row', card);
      const sel = h('select', 'fm-sel', top);
      sel.setAttribute('aria-label', loc('Loại câu hỏi'));
      sel.dataset.k = f.id + ':type';
      for (const [v, t] of F.TYPES) Object.assign(h('option', '', sel, t), { value: v });
      const kind = F.kindOf(f);
      sel.value = kind;
      sel.addEventListener('change', () => send(F.typeOps(f, sel.value)));
      const acts = h('div', 'fm-acts', top);
      const up = button('fm-ibtn', acts, '↑', loc('Chuyển lên'));
      up.disabled = i === 0;
      up.dataset.k = f.id + ':up';
      up.addEventListener('click', () => send(F.stepFieldOps(fields(), f.id, 'up', keys)));
      const down = button('fm-ibtn', acts, '↓', loc('Chuyển xuống'));
      down.disabled = i === list.length - 1;
      down.dataset.k = f.id + ':down';
      down.addEventListener('click', () => send(F.stepFieldOps(fields(), f.id, 'down', keys)));
      button('fm-ibtn', acts, '✕', loc('Xoá câu hỏi')).addEventListener('click', () => {
        const used = F.dependents(list, f.id).length ? '\n' + loc('Có câu hỏi khác hiện theo câu này; chúng sẽ luôn hiện sau khi xoá.') : '';
        if (confirm(loc('Xoá câu hỏi này? Câu trả lời cũ vẫn còn trong bảng câu trả lời.') + used)) send([{ op: 'delete', coll: 'fields', id: f.id }]);
      });
      textInput(card, kind === 'page' ? loc('Tiêu đề trang') : f.type === 'heading' ? loc('Tiêu đề phần') : loc('Câu hỏi'), str(f.label), f.id + ':label', (v) => {
        if (v.trim()) patchField(f.id, { label: v.trim() });
        else toast(loc('Câu hỏi không được để trống')), render();
      }, { max: F.LIMITS.label });
      textInput(card, loc('Gợi ý (không bắt buộc)'), str(f.help), f.id + ':help', (v) => patchField(f.id, { help: v.trim() ? v.trim() : null }), { max: F.LIMITS.help });
      if (F.hasOptions(f.type)) renderOptions(card, f);
      if (f.type === 'file') renderKinds(card, f);
      if (kind !== 'page') renderConditions(card, f, list.slice(0, i).filter((x) => F.OPS[x.type]));
      if (f.type !== 'heading') {
        const req = h('label', 'fm-check', card);
        const box = h('input', '', req);
        box.type = 'checkbox';
        box.checked = f.required === 1;
        box.dataset.k = f.id + ':req';
        box.addEventListener('change', () => patchField(f.id, { required: box.checked ? 1 : null }));
        req.append(loc(' Bắt buộc'));
      }
    }

    function renderKinds(card, f) {
      const box = h('fieldset', 'fm-opts', card);
      h('legend', '', box, loc('Loại tệp được nhận'));
      const all = F.KINDS.map(([k]) => k), on = Array.isArray(f.kinds) ? f.kinds : all;
      for (const [k, name] of F.KINDS) {
        const lab = h('label', 'fm-check', box), inp = h('input', '', lab);
        inp.type = 'checkbox';
        inp.checked = on.includes(k);
        inp.dataset.k = `${f.id}:kind-${k}`;
        inp.addEventListener('change', () => {
          const next = all.filter((x) => (x === k ? inp.checked : on.includes(x)));
          if (!next.length) return toast(loc('Cần ít nhất một loại tệp')), render();
          patchField(f.id, { kinds: next.length === all.length ? null : next });
        });
        lab.append(' ' + name);
      }
      h('p', 'fm-note', box, loc(`Tối đa {0} tệp, mỗi tệp {1} MB.`, F.LIMITS.files, F.LIMITS.fileBytes >> 20));
    }

    function renderConditions(card, f, sources) {
      const saved = f.show || {}, draft = drafts[f.id], rows = draft?.if || saved.if || [], any = (draft || saved).any === 1;
      if (!rows.length && !sources.length) return;
      const box = h('fieldset', 'fm-opts fm-conds', card);
      h('legend', '', box, loc('Chỉ hiện khi'));
      const src = (c) => sources.find((x) => x.id === c.q);
      const save = (next, nextAny) => {
        const show = { ...(nextAny && next.length > 1 ? { any: 1 } : {}), if: next };
        if (next.every((c) => F.fits(c, src(c)))) {
          delete drafts[f.id];
          patchField(f.id, { show: next.length ? show : null });
        } else {
          drafts[f.id] = show;
          render();
        }
      };
      const fresh = (q) => {
        const x = sources.find((y) => y.id === q), [op] = F.OPS[x.type][0];
        return op === 'set' ? { q, op } : { q, op, ...(F.hasOptions(x.type) ? { v: x.options?.[0] } : {}) };
      };
      if (rows.length > 1) {
        const sel = select(box, loc('Cách ghép điều kiện'), f.id + ':cond-any', [['all', loc('Mọi điều kiện đều đúng')], ['any', loc('Một điều kiện đúng là đủ')]], any ? 'any' : 'all');
        sel.addEventListener('change', () => save(rows, sel.value === 'any'));
      }
      rows.forEach((c, j) => {
        const row = h('div', 'fm-row fm-cond', box), k = `${f.id}:cond${j}`, from = src(c);
        const put = (d) => save(rows.map((x, n) => (n === j ? d : x)), any);
        const qSel = select(row, loc('Câu hỏi của điều kiện {0}', j + 1), k + ':q',
          [...(from ? [] : [['', loc('Chọn câu hỏi')]]), ...sources.map((x) => [x.id, x.label])], from ? c.q : '');
        qSel.addEventListener('change', () => { if (qSel.value) put(fresh(qSel.value)); });
        if (from) renderComparison(row, c, from, k, j, put);
        button('fm-ibtn', row, '✕', loc(`Xoá điều kiện {0}`, j + 1)).addEventListener('click', () => save(rows.filter((_, n) => n !== j), any));
        row.lastChild.dataset.k = k + ':rm';
      });
      if (rows.some((c) => !F.fits(c, src(c)))) h('p', 'fm-error', box, loc('Điều kiện chưa đủ hoặc không còn khớp với câu hỏi phía trên nên chưa có tác dụng.'));
      const add = button('fm-btn', box, loc('+ Thêm điều kiện'));
      add.dataset.k = f.id + ':cond-add';
      add.disabled = !sources.length || rows.length >= F.LIMITS.conditions;
      add.addEventListener('click', () => save([...rows, fresh(sources.at(-1).id)], any));
    }

    function select(parent, label, k, choices, value) {
      const sel = h('select', 'fm-sel', parent);
      sel.setAttribute('aria-label', label);
      sel.dataset.k = k;
      for (const [v, t] of choices) Object.assign(h('option', '', sel, t), { value: v });
      sel.value = value;
      return sel;
    }

    function renderComparison(row, c, from, k, j, put) {
      const op = select(row, loc('So sánh của điều kiện {0}', j + 1), k + ':op', F.OPS[from.type], c.op);
      op.addEventListener('change', () => put(op.value === 'set' ? { q: c.q, op: 'set' } : { q: c.q, op: op.value, ...(c.v == null ? {} : { v: c.v }) }));
      if (c.op === 'set') return;
      const label = loc('Giá trị của điều kiện {0}', j + 1);
      if (F.hasOptions(from.type)) {
        const known = (from.options || []).includes(c.v);
        const sel = select(row, label, k + ':v', [...(known ? [] : [['', loc('Chọn')]]), ...(from.options || []).map((o) => [o, o])], known ? c.v : '');
        sel.addEventListener('change', () => put({ ...c, v: sel.value }));
        return;
      }
      const number = from.type === 'number' || from.type === 'rating', el = h('input', 'fm-input', row);
      el.type = number ? 'number' : from.type === 'date' ? 'date' : 'text';
      if (number) el.step = 'any';
      else el.maxLength = F.LIMITS.option;
      el.value = c.v == null ? '' : String(c.v);
      el.dataset.k = k + ':v';
      el.setAttribute('aria-label', label);
      el.addEventListener('change', () => put({ q: c.q, op: c.op, ...(el.value.trim() ? { v: number ? Number(el.value) : el.value.trim() } : {}) }));
    }

    function renderOptions(card, f) {
      const opts = Array.isArray(f.options) ? f.options : [];
      const box = h('fieldset', 'fm-opts', card);
      h('legend', '', box, loc('Lựa chọn'));
      const save = (next) => {
        const clean = F.cleanOptions(next);
        if (!clean.length) return toast(loc('Cần ít nhất một lựa chọn')), render();
        patchField(f.id, { options: clean });
      };
      opts.forEach((o, j) => {
        const row = h('div', 'fm-row', box);
        const el = h('input', 'fm-input', row);
        el.type = 'text';
        el.value = o;
        el.maxLength = F.LIMITS.option;
        el.dataset.k = `${f.id}:opt${j}`;
        el.setAttribute('aria-label', loc(`Lựa chọn {0}`, j + 1));
        el.addEventListener('change', () => {
          const next = opts.map((x, k) => (k === j ? el.value : x)), to = el.value.trim();
          if (to && !opts.includes(to)) send([{ op: 'patch', coll: 'fields', id: f.id, fields: { options: F.cleanOptions(next), renamed: [[o, to]] }, op_id: newId() }, ...F.renameOptionOps(fields(), f.id, o, to)]);
          else save(next);
        });
        const rm = button('fm-ibtn', row, '✕', loc(`Xoá lựa chọn {0}`, j + 1));
        rm.disabled = opts.length <= 1;
        rm.addEventListener('click', () => save(opts.filter((_, k) => k !== j)));
      });
      const add = button('fm-btn', box, loc('+ Thêm lựa chọn'));
      add.disabled = opts.length >= F.LIMITS.options;
      add.addEventListener('click', () => save([...opts, F.nextOption(opts)]));
    }

    async function askOwn() {
      const info = F.sys(state), key = info.quiz === 1 && !isPublic() && liveTok && !final ? `${set().closed}:${info.tries}` : '';
      if (key === ownKey) return;
      ownKey = key;
      if (!key) {
        own = null;
        return render();
      }
      const had = own;
      let got = null;
      try {
        const r = await fetch(`/t/${liveTok}/_live/form-result`);
        if (r.ok) got = await r.json();
      } catch (_) {
        got = null;
      }
      if (key !== ownKey || own !== had || !isObj(got)) return;
      own = got;
      render();
    }

    function renderOwn(parent) {
      if (!own?.on || (!own.status && !(own.tries > 0))) return;
      const box = h('div', 'fm-own', parent);
      const said = { passed: loc('Đạt'), failed: loc('Không đạt'), pending: loc('Chờ chấm. Mở lại trang này sau để xem kết quả.') }[own.status];
      if (said) h('p', 'fm-own-state', box, loc(`Kết quả: {0}`, said));
      if (own.passed && own.status !== 'passed') h('p', '', box, loc('Bạn đã đạt ở một lần làm trước.'));
      if (Number.isInteger(own.score)) h('p', '', box, loc(`Điểm: {0}/{1}`, own.score, own.max));
      if (own.tries > 0) h('p', '', box, own.left > 0 ? loc(`Bạn còn {0}/{1} lượt làm bài.`, own.left, own.tries) : loc(`Bạn đã dùng hết {0} lượt làm bài.`, own.tries));
      if (!Array.isArray(own.right) || !own.right.length) return;
      const list = h('ol', 'fm-right', box);
      const num = (n) => n.toLocaleString('vi-VN', { maximumFractionDigits: 12 });
      for (const q of own.right) {
        const li = h('li', '', list);
        h('p', 'fm-right-q', li, `${str(q.label)} (${q.got ?? '–'}/${q.max})`);
        h('p', '', li, loc(`Bạn trả lời: {0}`, str(q.yours) || '–'));
        const right = typeof q.number === 'number' ? num(q.number) + (q.tolerance > 0 ? ` (±${num(q.tolerance)})` : '') : (q.right || []).join(', ');
        h('p', '', li, loc(`Đáp án đúng: {0}`, right));
      }
    }

    function renderFill() {
      const s = set(), all = fields(), list = final ? all : F.shown(all, values, takesFiles());
      const wrap = h('div', 'fm-fill', main);
      h('h1', 'fm-title', wrap, str(s.title) || pageTitle || loc('Biểu mẫu'));
      if (s.description) h('p', 'fm-desc', wrap, s.description);
      if (canEdit()) h('p', 'fm-note', wrap, loc('Xem trước: câu trả lời gửi ở đây được ghi thật vào bảng câu trả lời.'));
      if (sent != null) {
        const done = h('div', 'fm-done', wrap);
        done.setAttribute('role', 'status');
        h('h2', '', done, loc('Đã gửi'));
        h('p', '', done, sent);
        if (approval) h('p', '', done, loc('Câu trả lời đang chờ duyệt. Theo dõi ở mục Duyệt, phần Yêu cầu của tôi.'));
        renderOwn(done);
        if (!final && own?.left !== 0) {
          const again = button('fm-btn', done, loc('Gửi câu trả lời khác'));
          again.dataset.k = 'again';
          again.addEventListener('click', () => { sent = null; values = {}; errors = {}; page = ''; render(); });
        }
        return;
      }
      if (paused) h('p', 'fm-closed fm-paused', wrap, loc('Biểu mẫu đang tạm đóng nên chưa nhận câu trả lời. Hãy quay lại sau.')).setAttribute('role', 'status');
      renderOwn(wrap);
      if (s.closed === 1) return void h('p', 'fm-closed', wrap, loc('Biểu mẫu đã đóng, không nhận thêm câu trả lời.'));
      if (isPublic() && s.public !== 1) return void h('p', 'fm-closed', wrap, loc('Biểu mẫu này chỉ nhận câu trả lời của thành viên đã đăng nhập.'));
      if (!all.length) return void h('p', 'fm-note', wrap, loc('Biểu mẫu chưa có câu hỏi.'));
      if (own?.left === 0) return;
      const readOnly = final || (!isPublic() && !liveTok);
      if (readOnly && !final) h('p', 'fm-closed', wrap, loc('Mở trang biểu mẫu để trả lời.'));
      const form = h('form', 'fm-form', wrap);
      form.noValidate = true;
      if (list.some((f) => f.required === 1)) h('p', 'fm-note', form, loc('Câu có dấu * là bắt buộc.'));
      if (F.sys(state).steps > 0) h('p', 'fm-note', form, loc('Câu trả lời sẽ được gửi đi duyệt.'));
      if (F.sys(state).quiz === 1) h('p', 'fm-note', form, loc('Câu trả lời sẽ được chấm điểm.'));
      const progress = h('p', 'fm-progress', form);
      progress.id = 'fm-progress';
      progress.tabIndex = -1;
      const nodes = new Map(all.map((f) => [f.id, renderQuestion(form, f)]));
      if (errors['']) h('p', 'fm-error', form, errors['']).setAttribute('role', 'alert');
      const nav = h('div', 'fm-nav', form);
      const back = button('fm-btn', nav, loc('Quay lại')), next = button('fm-btn fm-main-btn', nav, loc('Tiếp tục'));
      back.dataset.k = 'back';
      next.dataset.k = 'next';
      back.addEventListener('click', () => turn(-1));
      next.addEventListener('click', () => turn(1));
      const submit = h('button', 'fm-btn fm-main-btn fm-submit', nav, sending ? loc('Đang gửi…') : loc('Gửi'));
      submit.type = 'submit';
      submit.disabled = sending || readOnly || paused;
      form.addEventListener('submit', (e) => { e.preventDefault(); if (next.hidden) submitForm(); else turn(1); });
      fill = { nodes, progress, back, next, submit };
      refresh();
    }

    const takesFiles = () => !isPublic() || set().files === 1;
    const isPage = (f) => F.kindOf(f) === 'page';

    function book() {
      const all = fields(), list = F.shown(all, values, takesFiles()), on = new Set(list.map((f) => f.id)), pages = F.pages(all);
      const open = pages.filter((p) => {
        const asks = p.fields.filter((f) => f.type !== 'heading');
        return asks.length ? asks.some((f) => on.has(f.id)) : p.fields.some((f) => on.has(f.id));
      });
      const at = pages.findIndex((p) => p.id === page), before = open.filter((p) => pages.indexOf(p) <= at).length;
      return { list, on, open: open.length ? open : pages.slice(0, 1), at: Math.max(0, before - 1) };
    }

    function refresh() {
      if (!fill) return;
      const { on, open, at } = book(), here = new Set(open[at].fields.map((f) => f.id));
      for (const [id, el] of fill.nodes) el.hidden = !final && !(here.has(id) && on.has(id));
      const last = at === open.length - 1;
      fill.progress.hidden = final || open.length < 2;
      fill.progress.textContent = loc('Trang {0} / {1}', at + 1, open.length);
      fill.back.hidden = final || at === 0;
      fill.next.hidden = final || last;
      fill.submit.hidden = !final && !last;
    }

    function show(id) {
      page = id;
      render();
      const title = fill && fields().some((f) => f.id === id && isPage(f)) ? fill.nodes.get(id).firstChild : fill?.progress;
      title?.focus();
    }

    function turn(step) {
      const { list, open, at } = book(), to = open[at + step];
      if (!to) return;
      if (step > 0) {
        const here = new Set(open[at].fields.map((f) => f.id));
        errors = F.validate(list.filter((f) => here.has(f.id)), values);
        if (Object.keys(errors).length) return render(), focusFirstError();
      } else errors = {};
      try { globalThis.history?.pushState({ fmPage: to.id }, ''); } catch (_) {}
      show(to.id);
    }
    addEventListener('popstate', (e) => {
      if (!fill || final || sending) return;
      errors = {};
      show(str(e.state?.fmPage));
    });

    function renderQuestion(form, f) {
      const fid = 'fm-' + f.id.replace(/[^A-Za-z0-9_-]/g, '_');
      if (f.type === 'heading') {
        const sec = h('div', 'fm-section', form);
        const title = h('h2', '', sec, f.label);
        if (isPage(f)) {
          title.tabIndex = -1;
          title.setAttribute('aria-describedby', 'fm-progress');
        }
        if (f.help) h('p', 'fm-help', sec, f.help);
        return sec;
      }
      const group = f.type === 'choice' || f.type === 'multi' || f.type === 'rating';
      const q = h(group ? 'fieldset' : 'div', 'fm-q' + (errors[f.id] ? ' fm-bad' : ''), form);
      const lab = h(group ? 'legend' : 'label', 'fm-qlabel', q, f.label);
      if (!group) lab.htmlFor = fid;
      if (f.required === 1) {
        const star = h('span', 'fm-req', lab, ' *');
        star.setAttribute('aria-hidden', 'true');
      }
      const described = [];
      if (f.help) h('p', 'fm-help', q, f.help).id = fid + '-help', described.push(fid + '-help');
      const err = h('p', 'fm-error', null, errors[f.id] || '');
      err.id = fid + '-err';
      err.hidden = !errors[f.id];
      if (errors[f.id]) described.push(err.id);
      const mark = (el) => {
        if (described.length) el.setAttribute('aria-describedby', described.join(' '));
        if (errors[f.id]) el.setAttribute('aria-invalid', 'true');
        if (f.required === 1) el.setAttribute('aria-required', 'true');
        el.disabled = final;
      };
      const v = values[f.id];
      if (group) {
        if (described.length) q.setAttribute('aria-describedby', described.join(' '));
        const opts = f.type === 'rating' ? ['1', '2', '3', '4', '5'] : (Array.isArray(f.options) ? f.options : []);
        const row = h('div', f.type === 'rating' ? 'fm-rating' : 'fm-choices', q);
        opts.forEach((o, j) => {
          const l = h('label', 'fm-opt', row);
          const inp = h('input', '', l);
          inp.type = f.type === 'multi' ? 'checkbox' : 'radio';
          inp.name = fid;
          inp.value = o;
          inp.dataset.k = `${f.id}:${j}`;
          inp.checked = f.type === 'multi' ? Array.isArray(v) && v.includes(o) : f.type === 'rating' ? v === j + 1 : v === o;
          mark(inp);
          inp.addEventListener('change', () => {
            if (f.type === 'multi') values[f.id] = opts.filter((x, k) => (k === j ? inp.checked : Array.isArray(values[f.id]) && values[f.id].includes(x)));
            else values[f.id] = f.type === 'rating' ? j + 1 : o;
            clearError(f.id, q, err);
          });
          h('span', '', l, o);
        });
        q.append(err);
        return q;
      }
      if (f.type === 'file') {
        renderFiles(q, f, fid, mark, () => clearError(f.id, q, err));
        q.append(err);
        return q;
      }
      const el = h(f.type === 'longtext' ? 'textarea' : 'input', 'fm-input', q);
      el.id = fid;
      el.dataset.k = f.id;
      if (f.type === 'longtext') el.rows = 4;
      else el.type = f.type === 'number' ? 'number' : f.type === 'date' ? 'date' : 'text';
      if (f.type === 'number') el.step = 'any', el.inputMode = 'decimal';
      if (f.type === 'text' || f.type === 'longtext') el.maxLength = F.LIMITS.answer;
      el.value = v == null ? '' : String(v);
      mark(el);
      q.append(err);
      el.addEventListener('input', () => {
        if (f.type === 'number') values[f.id] = el.value === '' ? (el.validity?.badInput ? NaN : undefined) : Number(el.value);
        else values[f.id] = el.value;
        clearError(f.id, q, err);
      });
      return q;
    }

    const filesOf = (f) => (Array.isArray(values[f.id]) ? values[f.id] : []);

    function renderFiles(q, f, fid, mark, changed) {
      const kinds = F.KINDS.filter(([k]) => !Array.isArray(f.kinds) || f.kinds.includes(k));
      const pick = h('label', 'fm-btn fm-pick', q);
      h('span', '', pick, loc('Chọn tệp'));
      const inp = h('input', '', pick);
      inp.type = 'file';
      inp.multiple = true;
      inp.id = fid;
      inp.dataset.k = f.id;
      inp.accept = kinds.map(([, , ext]) => ext).join(',');
      mark(inp);
      if (!final && !isPublic() && !liveTok) inp.disabled = true;
      h('p', 'fm-help', q, loc(`{0}. Tối đa {1} tệp, mỗi tệp {2} MB.`, kinds.map(([, name]) => name).join(', '), F.LIMITS.files, F.LIMITS.fileBytes >> 20));
      const list = h('ul', 'fm-files', q);
      list.setAttribute('aria-live', 'polite');
      drawFiles[f.id] = () => {
        list.replaceChildren();
        for (const x of filesOf(f)) {
          const li = h('li', x.error ? 'fm-file-bad' : '', list);
          h('span', 'fm-file-name', li, x.name);
          h('span', 'fm-file-state', li, x.error || (x.id ? loc('Đã tải lên') : loc('Đang tải lên…')));
          const rm = button('fm-ibtn', li, '✕', loc(`Bỏ tệp {0}`, x.name));
          rm.dataset.k = `${f.id}:rm${x.n}`;
          rm.addEventListener('click', () => {
            values[f.id] = filesOf(f).filter((y) => y.n !== x.n);
            x.ctl?.abort();
            if (x.id) dropFile(x.id);
            drawFiles[f.id]();
            changed();
            inp.focus();
          });
        }
      };
      drawFiles[f.id]();
      inp.addEventListener('change', () => {
        const room = F.LIMITS.files - filesOf(f).length, picked = [...inp.files];
        if (picked.length > room) toast(loc(`Tối đa {0} tệp`, F.LIMITS.files));
        const added = picked.slice(0, Math.max(0, room)).map((file) => ({ n: ++fileN, name: file.name, ...problem(file), ctl: new AbortController(), file }));
        inp.value = '';
        values[f.id] = [...filesOf(f), ...added.map(({ file, ...x }) => x)];
        drawFiles[f.id]();
        changed();
        for (const x of added) if (!x.error) uploads = uploads.then(() => upload(f, x));
      });
    }

    const problem = (file) => (file.size > F.LIMITS.fileBytes ? { error: loc(`mỗi tệp tối đa {0} MB`, F.LIMITS.fileBytes >> 20) }
      : file.size === 0 ? { error: loc('tệp rỗng') } : {});

    const random = () => [...crypto.getRandomValues(new Uint8Array(16))].map((b) => b.toString(16).padStart(2, '0')).join('');
    function secret() {
      if (!visit) visit = random();
      return visit;
    }
    const withVisit = (body) => (isPublic() ? { ...body, visit: secret() } : body);

    async function post(route, make) {
      const go = () => fetch((liveTok ? '/t/' + liveTok : base) + '/_live/' + route, { method: 'POST', ...make() });
      const r = await go();
      if (r.status !== 403 || !isPublic()) return r;
      const fresh = await freshBase();
      if (!fresh) return r;
      base = fresh;
      return go();
    }

    const dropFile = (id) => post('form-file-drop', () => ({ body: JSON.stringify(withVisit({ id })) })).catch(() => {});

    let uploads = Promise.resolve();
    async function upload(f, x) {
      let got;
      try {
        const r = await post('form-file?field=' + encodeURIComponent(f.id), () => {
          const body = new FormData();
          if (isPublic()) body.append('visit', secret());
          body.append('file', x.file, x.name);
          return { body, signal: x.ctl.signal };
        });
        const body = await r.json().catch(() => ({}));
        got = r.status === 201 ? { id: str(body.id), name: str(body.name) || x.name } : { error: str(body.error) || loc('Không gửi được tệp, hãy thử lại') };
      } catch (_) {
        got = { error: loc('Không gửi được tệp, hãy thử lại') };
      }
      if (!filesOf(f).some((y) => y.n === x.n)) {
        if (got.id) dropFile(got.id);
        return;
      }
      values[f.id] = filesOf(f).map((y) => (y.n === x.n ? { ...y, ...got } : y));
      drawFiles[f.id]?.();
      refresh();
    }

    let dirtySent = false;
    function reportDirty() {
      const on = Object.values(values).some((v) => v !== undefined && v !== '' && !(Array.isArray(v) && !v.length));
      if (on === dirtySent || !window.parent || window.parent === window) return;
      dirtySent = on;
      window.parent.postMessage({ k: 'form-dirty', on }, '*');
    }
    function clearError(id, q, err) {
      reportDirty();
      refresh();
      if (!errors[id]) return;
      delete errors[id];
      q.classList.remove('fm-bad');
      err.hidden = true;
      q.querySelectorAll('[aria-invalid]').forEach((n) => n.removeAttribute('aria-invalid'));
    }

    function focusFirstError() {
      const bad = main.querySelector('[aria-invalid="true"]');
      if (bad) bad.focus();
      else main.querySelector('.fm-error:not([hidden])')?.scrollIntoView({ block: 'center' });
    }

    let attempt = { id: '', answers: '' };
    async function submitForm() {
      if (sending || final || (!isPublic() && !liveTok)) return;
      const { list } = book();
      errors = F.validate(list, values);
      if (Object.keys(errors).length) return showErrors();
      const answers = F.answers(list, values), filled = JSON.stringify(answers);
      if (attempt.answers !== filled) attempt = { id: random(), answers: filled };
      sending = true;
      render();
      let r = null, body = {};
      try {
        r = await post('form-submit', () => ({ body: JSON.stringify(withVisit({ id: attempt.id, answers })), signal: AbortSignal.timeout(20000) }));
        body = await r.json().catch(() => ({}));
      } catch (_) {
        r = null;
      }
      sending = false;
      if (r?.status === 201 || r?.status === 200) {
        attempt = { id: '', answers: '' };
        approval = Boolean(body.approval);
        if (isObj(body.quiz)) own = body.quiz;
        sent = str(body.confirm) || loc('Cảm ơn bạn! Câu trả lời đã được ghi nhận.');
        values = {};
        reportDirty();
        errors = {};
      } else if (r?.status === 400 && isObj(body.fields)) {
        errors = { ...body.fields };
        if (!Object.keys(errors).length) errors[''] = str(body.error) || loc('Câu trả lời không hợp lệ');
      } else {
        errors = { '': (r ? str(body.error) : '') || loc('Không gửi được — kiểm tra kết nối rồi thử lại') };
      }
      if (sent == null) return showErrors();
      render();
      main.querySelector('.fm-done')?.focus?.();
    }

    function showErrors() {
      const { on, open } = book(), first = open.find((p) => p.fields.some((f) => on.has(f.id) && errors[f.id]));
      if (first) page = first.id;
      else if (!errors['']) errors = { '': loc('Biểu mẫu vừa thay đổi. Hãy tải lại trang rồi gửi lại.') };
      render();
      focusFirstError();
    }

    function onHello(h0, st) {
      me = h0.me;
      final = Boolean(h0.final);
      paused = Boolean(h0.paused) && !final;
      if (h0.liveToken) liveTok = h0.liveToken;
      if (typeof h0.title === 'string') pageTitle = h0.title;
      root.classList.toggle('fm-final', final);
      state = st;
      render();
      askOwn();
    }
    const live = window.Live.connect({
      onHello,
      onBatch: (ops, st) => { state = st; render(); askOwn(); },
      onSettle: (refs, st) => { state = st; render(); },
      onStatus: (t) => { statusEl.textContent = t; statusEl.hidden = !t; },
      onNotice: toast,
      onGone: () => { me = live.me; state = live.state; render(); },
    });
    window.FormUI = { get state() { return state; }, get me() { return me; }, live };
  }

  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', init);
  else init();
})();
