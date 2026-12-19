(() => {
  const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);
  const byKey = (a, b) => (a.at < b.at ? -1 : a.at > b.at ? 1 : a.id < b.id ? -1 : a.id > b.id ? 1 : 0);
  const TYPES = [['text', 'Trả lời ngắn'], ['longtext', 'Đoạn văn'], ['number', 'Số'], ['date', 'Ngày'],
    ['choice', 'Chọn một'], ['multi', 'Chọn nhiều'], ['rating', 'Chấm điểm 1–5'], ['heading', 'Tiêu đề phần']];
  const LIMITS = { fields: 100, options: 50, option: 200, label: 300, help: 1000, answer: 5000, total: 30000, rating: 5 };
  const hasOptions = (type) => type === 'choice' || type === 'multi';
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
    const data = { at, type, label: type === 'heading' ? 'Phần mới' : 'Câu hỏi mới' };
    if (hasOptions(type)) data.options = ['Lựa chọn 1'];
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
    const f = { type };
    if (hasOptions(type) && !hasOptions(field.type)) f.options = ['Lựa chọn 1'];
    if (!hasOptions(type) && field.options) f.options = null;
    if (type === 'heading' && field.required) f.required = null;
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
    for (let n = options.length + 1; ; n++) if (!options.includes('Lựa chọn ' + n)) return 'Lựa chọn ' + n;
  }

  const blank = (v) => v == null || (typeof v === 'string' && !v.trim()) || (Array.isArray(v) && !v.length);
  const validDate = (s) => {
    if (!/^\d{4}-\d{2}-\d{2}$/.test(s)) return false;
    const [y, m, d] = s.split('-').map(Number), t = new Date(Date.UTC(y, m - 1, d));
    return t.getUTCFullYear() === y && t.getUTCMonth() === m - 1 && t.getUTCDate() === d;
  };

  function answerError(f, v) {
    if (blank(v)) return f.required === 1 ? 'Câu này bắt buộc' : '';
    switch (f.type) {
      case 'number': return Number.isFinite(v) ? '' : 'Hãy nhập một số';
      case 'rating': return Number.isInteger(v) && v >= 1 && v <= LIMITS.rating ? '' : `Chọn từ 1 đến ${LIMITS.rating}`;
      case 'multi': return Array.isArray(v) && v.every((x) => (f.options || []).includes(x)) && new Set(v).size === v.length ? '' : 'Lựa chọn không hợp lệ';
      case 'choice': return (f.options || []).includes(v) ? '' : 'Lựa chọn không hợp lệ';
      case 'date': return validDate(v) ? '' : 'Ngày phải có dạng YYYY-MM-DD';
    }
    if (typeof v !== 'string') return 'Câu trả lời phải là chữ';
    return len(v) > LIMITS.answer ? `Tối đa ${LIMITS.answer} ký tự` : '';
  }

  function validate(fields, values) {
    const errors = {};
    let total = 0;
    for (const f of fields) {
      if (f.type === 'heading') continue;
      const v = values[f.id], e = answerError(f, v);
      if (e) errors[f.id] = e;
      if (!e && !blank(v) && (typeof v === 'string' || Array.isArray(v))) total += len(Array.isArray(v) ? v.join(', ') : v);
    }
    if (!Object.keys(errors).length && total > LIMITS.total) errors[''] = `Câu trả lời quá dài: tổng cộng tối đa ${LIMITS.total} ký tự`;
    return errors;
  }

  function answers(fields, values) {
    const out = {};
    for (const f of fields) if (f.type !== 'heading' && !blank(values[f.id])) out[f.id] = values[f.id];
    return out;
  }

  window.FormEdit = { TYPES, LIMITS, hasOptions, ordered, settings, sys, addFieldOps, moveFieldOps, stepFieldOps, typeOps,
    cleanOptions, nextOption, answerError, validate, answers };
})();
