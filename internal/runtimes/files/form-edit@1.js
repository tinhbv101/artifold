(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);
  const byKey = (a, b) => (a.at < b.at ? -1 : a.at > b.at ? 1 : a.id < b.id ? -1 : a.id > b.id ? 1 : 0);
  const TYPES = [['text', loc('Trả lời ngắn')], ['longtext', loc('Đoạn văn')], ['number', loc('Số')], ['date', loc('Ngày')],
    ['choice', loc('Chọn một')], ['multi', loc('Chọn nhiều')], ['rating', loc('Chấm điểm 1–5')], ['file', loc('Nộp tệp')],
    ['heading', loc('Tiêu đề phần')], ['page', loc('Trang mới')]];
  const KINDS = [['pdf', 'PDF', '.pdf'], ['image', loc('Ảnh'), '.png,.jpg,.jpeg,.webp,.gif'], ['doc', loc('Word, Excel, PowerPoint'), '.docx,.xlsx,.pptx'],
    ['text', loc('Văn bản, CSV'), '.txt,.csv,.md'], ['zip', 'ZIP', '.zip']];
  const compared = [['is', loc('là')], ['not', loc('không là')]], given = ['set', loc('đã trả lời')];
  const words = [...compared, ['has', loc('chứa')], given], numbers = [...compared, ['gt', loc('lớn hơn')], ['lt', loc('nhỏ hơn')], given];
  const OPS = { text: words, longtext: words, number: numbers, rating: numbers, date: [...compared, ['gt', loc('sau ngày')], ['lt', loc('trước ngày')], given],
    choice: [...compared, given], multi: [['has', loc('chứa')], given], file: [given] };
  const LIMITS = { fields: 100, options: 50, option: 200, label: 300, help: 1000, answer: 5000, total: 30000, rating: 5, files: 5, fileBytes: 10 << 20, conditions: 5 };
  const hasOptions = (type) => type === 'choice' || type === 'multi';
  const kindOf = (f) => (f.type === 'heading' && f.page === 1 ? 'page' : f.type);
  const len = (s) => [...String(s)].length;

  function ordered(st) {
    const recs = isObj(st?.fields) ? Object.entries(st.fields).filter(([, d]) => isObj(d)) : [];
    return recs.map(([id, d]) => ({ ...d, id, at: String(d.at ?? '') })).sort(byKey);
  }
  const settings = (st) => (isObj(st?.settings?.form) ? st.settings.form : {});
  const sys = (st) => (isObj(st?.sys?.form) ? st.sys.form : {});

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
  const rekeyOps = (others) => others.map((o) => ({ op: 'patch', coll: 'fields', id: o.id, fields: { at: o.at } }));

  function addFieldOps(fields, type, index, id, keys) {
    const slot = Math.max(0, Math.min(fields.length, index));
    const { at, others } = slotKeys(fields, slot, keys);
    const page = type === 'page';
    const data = { at, type: page ? 'heading' : type, label: page ? loc('Trang mới') : type === 'heading' ? loc('Phần mới') : loc('Câu hỏi mới') };
    if (page) data.page = 1;
    if (hasOptions(type)) data.options = [loc('Lựa chọn 1')];
    return [...rekeyOps(others), { op: 'set', coll: 'fields', id, data }];
  }

  function moveFieldOps(fields, id, slot, keys) {
    const from = fields.findIndex((f) => f.id === id);
    if (from < 0) return [];
    const rest = fields.filter((f) => f.id !== id);
    const index = Math.max(0, Math.min(rest.length, from < slot ? slot - 1 : slot));
    if (index === from) return [];
    const { at, others } = slotKeys(rest, index, keys);
    return [...rekeyOps(others), { op: 'patch', coll: 'fields', id, fields: { at } }];
  }
  const stepFieldOps = (fields, id, dir, keys) => {
    const i = fields.findIndex((f) => f.id === id);
    return i < 0 ? [] : moveFieldOps(fields, id, dir === 'up' ? i - 1 : i + 2, keys);
  };

  function typeOps(field, type) {
    const page = type === 'page', f = { type: page ? 'heading' : type };
    if (hasOptions(type) && !hasOptions(field.type)) f.options = [loc('Lựa chọn 1')];
    if (!hasOptions(type) && field.options) f.options = null;
    if (f.type === 'heading' && field.required) f.required = null;
    if (page) f.page = 1;
    else if (field.page) f.page = null;
    if (page && field.show) f.show = null;
    if (type !== 'file' && field.kinds) f.kinds = null;
    return [{ op: 'patch', coll: 'fields', id: field.id, fields: f }];
  }

  function cleanOptions(list) {
    const out = [];
    for (const o of Array.isArray(list) ? list : []) {
      const t = String(o ?? '').trim().slice(0, LIMITS.option);
      if (t && !out.includes(t) && out.length < LIMITS.options) out.push(t);
    }
    return out;
  }

  function nextOption(options) {
    for (let n = options.length + 1; ; n++) if (!options.includes(loc('Lựa chọn ') + n)) return loc('Lựa chọn ') + n;
  }

  const blank = (v) => v == null || (typeof v === 'string' && !v.trim()) || (Array.isArray(v) && !v.length);
  const validDate = (s) => {
    if (!/^\d{4}-\d{2}-\d{2}$/.test(s)) return false;
    const [y, m, d] = s.split('-').map(Number), t = new Date(Date.UTC(y, m - 1, d));
    return t.getUTCFullYear() === y && t.getUTCMonth() === m - 1 && t.getUTCDate() === d;
  };

  function fits(c, src) {
    if (!isObj(c) || !src || !(OPS[src.type] || []).some(([op]) => op === c.op)) return false;
    if (c.op === 'set') return true;
    switch (src.type) {
      case 'number': case 'rating': return Number.isFinite(c.v);
      case 'date': return typeof c.v === 'string' && validDate(c.v);
      case 'choice': case 'multi': return (src.options || []).includes(c.v);
    }
    return typeof c.v === 'string' && Boolean(c.v.trim());
  }

  const lower = (c) => {
    const l = c.toLowerCase();
    return c === '\u0130' || [...l].length !== 1 ? c : l;
  };
  const fold = (s) => [...s.replace(/^[ \t\r\n\u00a0]+|[ \t\r\n\u00a0]+$/g, '')].map(lower).join('');

  function answerOf(f, v) {
    if (blank(v)) return null;
    switch (f.type) {
      case 'number': case 'rating': return Number.isFinite(v) ? v : null;
      case 'multi': case 'file': return Array.isArray(v) ? v : null;
    }
    if (typeof v !== 'string' || (f.type === 'date' && !validDate(v)) || (f.type === 'choice' && !(f.options || []).includes(v))) return null;
    return v;
  }

  function holds(c, src, v) {
    if (v == null || c.op === 'set') return v != null;
    if (Array.isArray(v)) return v.includes(c.v);
    const words = src.type === 'text' || src.type === 'longtext', got = words ? fold(v) : v, want = words ? fold(c.v) : c.v;
    switch (c.op) {
      case 'is': return got === want;
      case 'not': return got !== want;
      case 'has': return got.includes(want);
      case 'gt': return got > want;
    }
    return got < want;
  }

  function shown(fields, values, files) {
    const out = [], earlier = new Map(), answered = new Map();
    for (const f of fields) {
      const asked = (Array.isArray(f.show?.if) ? f.show.if : []).filter((c) => fits(c, earlier.get(c?.q)));
      const held = asked.filter((c) => holds(c, earlier.get(c.q), answered.get(c.q)));
      if ((f.type !== 'file' || files) && (!asked.length || held.length === asked.length || (f.show.any === 1 && held.length))) {
        out.push(f);
        answered.set(f.id, answerOf(f, values[f.id]));
      }
      earlier.set(f.id, f);
    }
    return out;
  }

  function pages(fields) {
    const out = [{ id: '', fields: [] }];
    for (const f of fields) {
      if (kindOf(f) === 'page') out.push({ id: f.id, fields: [] });
      out.at(-1).fields.push(f);
    }
    return out.length > 1 && !out[0].fields.length ? out.slice(1) : out;
  }

  const uses = (f, id) => Array.isArray(f.show?.if) && f.show.if.some((c) => c?.q === id);
  const dependents = (fields, id) => fields.filter((f) => uses(f, id));
  const renameOptionOps = (fields, id, from, to) => dependents(fields, id).filter((f) => f.show.if.some((c) => c.q === id && c.v === from))
    .map((f) => ({ op: 'patch', coll: 'fields', id: f.id, fields: { show: { ...f.show, if: f.show.if.map((c) => (c.q === id && c.v === from ? { ...c, v: to } : c)) } } }));

  function filesError(v) {
    if (!Array.isArray(v) || v.length > LIMITS.files) return loc(`Tối đa {0} tệp`, LIMITS.files);
    if (v.some((x) => x.error)) return loc('Có tệp chưa gửi được, hãy bỏ tệp đó hoặc chọn lại');
    return v.every((x) => x.id) ? '' : loc('Hãy đợi tệp gửi xong');
  }

  function answerError(f, v) {
    if (blank(v)) return f.required === 1 ? loc('Câu này bắt buộc') : '';
    switch (f.type) {
      case 'file': return filesError(v);
      case 'number': return Number.isFinite(v) ? '' : loc('Hãy nhập một số');
      case 'rating': return Number.isInteger(v) && v >= 1 && v <= LIMITS.rating ? '' : loc(`Chọn từ 1 đến {0}`, LIMITS.rating);
      case 'multi': return Array.isArray(v) && v.every((x) => (f.options || []).includes(x)) && new Set(v).size === v.length ? '' : loc('Lựa chọn không hợp lệ');
      case 'choice': return (f.options || []).includes(v) ? '' : loc('Lựa chọn không hợp lệ');
      case 'date': return validDate(v) ? '' : loc('Ngày phải có dạng YYYY-MM-DD');
    }
    if (typeof v !== 'string') return loc('Câu trả lời phải là chữ');
    return len(v) > LIMITS.answer ? loc(`Tối đa {0} ký tự`, LIMITS.answer) : '';
  }

  function validate(fields, values) {
    const errors = {};
    let total = 0;
    for (const f of fields) {
      if (f.type === 'heading') continue;
      const v = values[f.id], e = answerError(f, v);
      if (e) errors[f.id] = e;
      if (!e && !blank(v) && f.type !== 'file' && (typeof v === 'string' || Array.isArray(v))) total += len(Array.isArray(v) ? v.join(', ') : v);
    }
    if (!Object.keys(errors).length && total > LIMITS.total) errors[''] = loc(`Câu trả lời quá dài: tổng cộng tối đa {0} ký tự`, LIMITS.total);
    return errors;
  }

  function answers(fields, values) {
    const out = {};
    for (const f of fields) if (f.type !== 'heading' && !blank(values[f.id])) out[f.id] = f.type === 'file' ? values[f.id].map((x) => x.id) : values[f.id];
    return out;
  }

  window.FormEdit = { TYPES, LIMITS, KINDS, OPS, hasOptions, kindOf, fits, shown, pages, dependents, renameOptionOps, ordered, settings, sys, addFieldOps, moveFieldOps, stepFieldOps, typeOps,
    cleanOptions, nextOption, answerError, validate, answers };
})();
