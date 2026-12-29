(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);
  const own = (o, k) => (isObj(o) && Object.hasOwn(o, k) ? o[k] : undefined);
  const TEXTS = new Set(['t', 'text', 'title', 'name', 'label', 'help', 'description', 'desc', 'confirm', 'note', 'runs', 'rows', 'cells', 'checklist', 'options', 'links', 'url', 'link', 'href', 'alt', 'caption',
    'html', 'css', 'code', 'formula', 'range', 'ref', 'expr', 'fields', 'lanes', 'cond', 'due', 'start', 'estimate']);
  const ROW_KEYS = new Set(['tab', 'at', 'h', 'gone']), CHOICES = new Set(['select', 'multi', 'person', 'checkbox', 'relation', 'rollup']);
  const plain = (html) => html.replace(/<(script|style)\b[\s\S]*?<\/\1\s*>/gi, ' ').replace(/<br\s*\/?>|<\/(p|div|li|h[1-6]|tr|section)>/gi, '\n').replace(/<[^>]*>/g, ' ')
    .replace(/&nbsp;/g, ' ').replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&quot;/g, '"').replace(/&#39;/g, "'").replace(/&amp;/g, '&').replace(/[ \t]+/g, ' ').replace(/ *\n\s*/g, '\n').trim();

  const runsText = (v) => (Array.isArray(v) ? v.map((r) => (isObj(r) ? r.t ?? '' : r)).join('') : '');
  function textOf(v, key) {
    if (typeof v === 'string') return key === 'html' ? plain(v) : v;
    if (typeof v === 'number') return String(v);
    if (key === 'runs' || (key === 'desc' && Array.isArray(v))) return runsText(v);
    if (key === 'rows' && Array.isArray(v)) return v.map((row) => (Array.isArray(row) ? row.map(runsText).join('\t') : '')).join('\n');
    if (Array.isArray(v)) return v.map((x) => textOf(x, key)).filter((s) => s.trim()).join('\n');
    return isObj(v) ? Object.keys(v).filter((k) => TEXTS.has(k)).map((k) => textOf(v[k], k)).filter((s) => s.trim()).join('\n') : '';
  }

  const placed = (recs, tab) => Object.keys(recs || {}).filter((id) => recs[id]?.tab === tab).sort((a, b) => (recs[a].at < recs[b].at ? -1 : recs[a].at > recs[b].at ? 1 : 0));
  function letters(n) {
    let s = '';
    for (let i = n + 1; i > 0; i = Math.floor((i - 1) / 26)) s = String.fromCharCode(65 + ((i - 1) % 26)) + s;
    return s;
  }
  function cellText(o, key, v, view) {
    const prop = own(own(view, 'props'), key), row = own(own(view, 'rows'), o.id);
    if (prop) return CHOICES.has(prop.type) || v === null ? '' : `${prop.name}: ${v}`;
    const input = isObj(v) ? v.in : v;
    if (input == null || input === '') return '';
    const cols = own(view, 'cols'), tab = own(row, 'tab'), c = cols ? placed(cols, tab).indexOf(key) : -1, r = cols ? placed(view.rows, tab).indexOf(o.id) : -1;
    return (c >= 0 && r >= 0 ? `${letters(c)}${r + 1}: ` : '') + input;
  }

  const fieldsOf = (o) => (o.op === 'set' ? o.data : o.op === 'patch' ? o.fields : null);
  function opText(o, view) {
    const f = fieldsOf(o);
    if (!isObj(f)) return '';
    const cells = o.coll === 'rows';
    return Object.keys(f).filter((k) => (cells ? !ROW_KEYS.has(k) : TEXTS.has(k))).map((k) => (cells && k !== 'title' ? cellText(o, k, f[k], view) : textOf(f[k], k))).filter((s) => s.trim()).join('\n');
  }
  const holds = (o, kept) => {
    const rec = own(own(kept, o.coll), o.id), f = fieldsOf(o);
    if (o.op === 'delete') return rec === undefined;
    return isObj(rec) && isObj(f) && Object.keys(f).every((k) => JSON.stringify(rec[k] ?? null) === JSON.stringify(f[k]));
  };

  const says = (v, key, text) => textOf(v, key).trim() === text || (key === 'html' && textOf(v, key).includes(text)) ||
    (Array.isArray(v) ? runsText(v).trim() === text || v.some((x) => says(x, key, text)) : isObj(v) && Object.keys(v).some((k) => says(v[k], k, text)));
  const said = (state, text) => Object.values(state || {}).some((recs) => Object.values(recs || {}).some((r) => says(r, '', text)));

  function collect({ ops, view, kept, typed = '' }) {
    const left = ops.filter((o) => !holds(o, kept)), last = new Map();
    let other = 0;
    for (const o of left) {
      const text = opText(o, view), key = o.coll + '\n' + o.id + '\n' + Object.keys(fieldsOf(o) || {}).sort();
      if (text) last.delete(key), last.set(key, text);
      else other++;
    }
    const texts = [...last.values()], own = typed.trim();
    if (own && !texts.some((t) => t.includes(own)) && !said(kept, own)) texts.push(own);
    return { text: texts.join('\n\n'), other };
  }
  function typing(root = globalThis.document) {
    const n = root?.activeElement;
    if (!n || n.readOnly || n.disabled || n.dataset?.kept) return '';
    if (n.isContentEditable) return String(n.innerText ?? n.textContent ?? '');
    return n.tagName === 'TEXTAREA' || (n.tagName === 'INPUT' && ['', 'text', 'url', 'number', 'date', 'email'].includes(n.type || '')) ? String(n.value || '') : '';
  }

  const STYLE = 'box-sizing:border-box;width:min(560px,calc(100vw - 24px));max-height:calc(100dvh - 24px);overflow:auto;margin:auto;padding:20px;border:1px solid var(--tp-line,#ddd);border-radius:14px;background:var(--tp-card,Canvas);color:var(--tp-ink,CanvasText);font:14px/1.5 var(--tp-sans,system-ui,sans-serif)';
  const BUTTON = 'min-height:44px;padding:0 16px;border:1px solid var(--tp-control,#888);border-radius:10px;background:transparent;color:inherit;font:inherit;cursor:pointer';
  let box = null;
  function make(tag, style, parent, text) {
    const n = document.createElement(tag);
    if (style) n.style.cssText = style;
    if (text) n.textContent = text;
    parent?.append(n);
    return n;
  }
  function give(lost) {
    const { text, other } = collect(lost);
    if (!text) return other === 0;
    if (box) box.area.value += '\n\n' + text;
    else {
      const dlg = make('dialog', STYLE, document.body), title = make('h2', 'margin:0 0 8px;font-size:18px;line-height:1.3', dlg, lost.rights ? loc('Bạn không còn sửa được trang này') : loc('Trang vừa được chốt'));
      title.id = 'tp-unsent';
      dlg.setAttribute('aria-labelledby', title.id);
      make('p', 'margin:0 0 12px', dlg, loc('Phần bạn vừa sửa chưa được lưu. Hãy sao chép những gì bạn cần giữ.'));
      const area = make('textarea', 'box-sizing:border-box;display:block;width:100%;min-height:180px;padding:10px;border:1px solid var(--tp-control,#888);border-radius:10px;background:var(--tp-paper,Canvas);color:inherit;font:16px/1.5 var(--tp-sans,system-ui,sans-serif);resize:vertical', dlg);
      area.readOnly = true;
      area.setAttribute('aria-label', loc('Phần chưa được lưu'));
      area.value = text;
      const rest = make('p', 'margin:8px 0 0;color:var(--tp-muted,inherit)', dlg), bar = make('div', 'display:flex;justify-content:flex-end;gap:8px;margin-top:16px', dlg);
      const shut = make('button', BUTTON, bar, loc('Đóng')), copy = make('button', BUTTON + ';font-weight:600', bar, loc('Sao chép'));
      shut.type = copy.type = 'button';
      shut.addEventListener('click', () => dlg.close());
      copy.addEventListener('click', async () => {
        area.select();
        const ok = await Promise.resolve(globalThis.navigator?.clipboard?.writeText(area.value)).then(() => Boolean(globalThis.navigator?.clipboard), () => false);
        if (ok || document.execCommand('copy')) copy.textContent = loc('Đã sao chép');
      });
      for (const type of ['keydown', 'keyup', 'pointerdown', 'copy', 'paste', 'wheel']) dlg.addEventListener(type, (e) => e.stopPropagation());
      dlg.addEventListener('close', () => { dlg.remove(); box = null; });
      box = { area, rest, others: 0 };
      dlg.showModal();
      copy.focus();
    }
    box.others += other;
    box.rest.hidden = !box.others;
    if (box.others) box.rest.textContent = loc('{0} thay đổi khác không có chữ, như di chuyển hoặc xoá, cũng chưa được lưu.', box.others);
    return true;
  }

  window.Unsent = { collect, typing, give };
})();
