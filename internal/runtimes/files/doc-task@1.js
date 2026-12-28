(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const D = window.DocEdit;
  const MAX_PEOPLE = 4, EDGE = 8;
  const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);
  const isDay = (v) => typeof v === 'string' && /^\d{4}-\d\d-\d\d$/.test(v) && !Number.isNaN(new Date(v).getTime()) && new Date(v).toISOString().startsWith(v);
  const isWho = (v) => Number.isSafeInteger(v) && v > 0;
  const hasTask = (b) => isWho(b?.who) || isDay(b?.due);

  function dayFrom(n) {
    const d = new Date();
    d.setDate(d.getDate() + n);
    return [d.getFullYear(), String(d.getMonth() + 1).padStart(2, '0'), String(d.getDate()).padStart(2, '0')].join('-');
  }
  function dayText(b) {
    const [y, m, d] = b.due.split('-'), today = dayFrom(0), late = b.due < today && b.checked !== 1;
    const near = { [today]: loc('Hôm nay'), [dayFrom(1)]: loc('Ngày mai') }[b.due];
    const text = near || `${d}/${m}` + (y === today.slice(0, 4) ? '' : '/' + y);
    return { late, text: late ? loc('Quá hạn {0}', text) : text };
  }
  const initials = (name) => {
    const w = name.trim().split(/\s+/);
    return [w[0], ...(w.length > 1 ? [w.at(-1)] : [])].map((x) => [...x][0] || '').join('').toUpperCase();
  };
  const awayText = (part) => ['', loc('Vắng buổi sáng ngày hạn'), loc('Vắng buổi chiều ngày hạn'), loc('Vắng ngày hạn')][part] || '';
  function nameOf(who, people, elsewhere) {
    const p = people?.find((x) => x.id === who);
    return p ? p.name : people && !elsewhere ? loc('Người không còn xem được trang') : loc('Đã giao');
  }

  function choices(text, caret, people) {
    const C = window.DesignComments, at = C?.mentionAt(text, caret);
    if (!at || !people?.length) return null;
    const items = C.matchPeople(people, at.q).slice(0, MAX_PEOPLE).flatMap((p) => [
      { title: loc('Giao việc cho {0}', p.name), who: p.id, name: p.name, give: true },
      { title: loc('Chỉ ghi tên {0}', p.name), who: p.id, name: p.name }]);
    return items.length ? { start: at.start, q: at.q, items } : null;
  }
  function choose(runs, { start, end }, it) {
    const put = it.give ? '' : `@${it.name} `;
    const out = D.concatRuns(D.sliceRuns(runs, 0, start), put ? [{ t: put }] : [], D.sliceRuns(runs, end));
    return { fields: { runs: out, ...(it.give ? { who: it.who } : {}) }, caret: start + put.length };
  }

  function copied(b, c) {
    const text = D.runsText(b?.runs);
    if (b?.type !== 'check' || !hasTask(b) || !text || !c || c.start !== 0 || c.end !== text.length) return null;
    return JSON.stringify({ t: text, who: b.who, due: b.due, checked: b.checked });
  }
  function pasted(raw, text, b, people, samePage) {
    let clip = null;
    try { clip = JSON.parse(raw); } catch { return null; }
    if (!isObj(clip) || clip.t !== text || !hasTask(clip) || !D.isText(b?.type) || b.type === 'code' || D.lengthOf(b.runs)) return null;
    const known = isWho(clip.who) && (samePage || Boolean(people?.some((p) => p.id === clip.who)));
    const { fields } = D.retype(b, 'check', clip.checked === 1 ? { checked: 1 } : {});
    Object.assign(fields, { runs: [{ t: text }] });
    for (const [k, v] of [['who', known ? clip.who : null], ['due', isDay(clip.due) ? clip.due : null]]) if (v || b[k] != null) fields[k] = v;
    return { fields, lost: isWho(clip.who) && !known };
  }

  function create(o) {
    const { h, button } = o;
    let dialog = null, openId = null, was = null, memory = null, tellAway = null;
    const awayOf = (who, due) => o.away?.(who, due) || 0;
    const chipOf = (id) => o.nodes.get(id)?.el.querySelector('.dc-task');

    function fill(chip, b, elsewhere) {
      const said = [];
      if (isWho(b.who)) {
        const name = nameOf(b.who, o.people(), elsewhere), who = h('span', 'dc-tkwho', chip);
        if (o.people()?.some((p) => p.id === b.who)) h('span', 'dc-tkini', who, initials(name)).setAttribute('aria-hidden', 'true');
        h('span', 'dc-tkname', who, name);
        said.push(name);
      }
      if (isDay(b.due)) {
        const day = dayText(b);
        h('span', 'dc-tkday', chip, day.text);
        chip.classList.toggle('dc-late', day.late);
        said.push(day.late ? day.text : loc('hạn {0}', day.text));
      }
      const away = elsewhere || b.checked === 1 ? '' : awayText(awayOf(b.who, b.due));
      if (away) {
        h('span', 'dc-tkaway', chip, loc('vắng'));
        said.push(away);
      }
      return said.join(', ');
    }
    function view(b, body) {
      if (hasTask(b)) fill(h('span', 'dc-task', body), b, true);
    }
    function chipFor(b) {
      const can = o.canEdit();
      if (b.type !== 'check' || !(can || hasTask(b))) return null;
      const chip = can ? button('dc-task', null, '') : h('span', 'dc-task');
      const said = fill(chip, b);
      if (!can) return chip;
      chip.dataset.act = 'task';
      chip.setAttribute('aria-haspopup', 'dialog');
      if (!said) {
        chip.classList.add('dc-tkadd');
        chip.textContent = loc('+ Giao việc');
      }
      const label = said ? loc('Giao việc: {0}', said) : loc('Giao việc');
      chip.setAttribute('aria-label', label);
      chip.title = label;
      return chip;
    }
    function paint() {
      const today = dayFrom(0), can = o.canEdit();
      for (const [id, n] of o.nodes) {
        const b = o.block(id);
        if (!b || !D.isText(b.type)) continue;
        const old = n.el.querySelector('.dc-task'), names = isWho(b.who) ? nameOf(b.who, o.people()) : '';
        const key = JSON.stringify([b.type, b.who, b.due, b.checked, names, today, can, awayOf(b.who, b.due)]);
        if (n.task === key) continue;
        n.task = key;
        const chip = n.el.querySelector('.dc-text') && chipFor(b), had = old && document.activeElement === old;
        old?.remove();
        if (!chip) continue;
        n.el.querySelector('.dc-body').append(chip);
        if (had) chip.focus();
      }
      if (openId && !(can && o.block(openId)?.type === 'check')) close();
      if (dialog) tellAway();
    }

    function close(back) {
      if (!dialog) return;
      const id = openId, el = dialog;
      dialog = openId = null;
      el.remove();
      if (back) chipOf(id)?.focus();
    }
    function save(who, due) {
      const fields = {};
      if (who !== (was.who ?? null)) fields.who = who;
      if (due !== (was.due ?? null)) fields.due = due;
      const id = openId;
      if (Object.keys(fields).length) o.patch(id, fields);
      close(true);
    }
    function open(id) {
      close();
      const b = o.block(id);
      if (b?.type !== 'check' || !o.canEdit()) return;
      was = { who: b.who, due: b.due };
      openId = id;
      const el = dialog = h('div', 'dc-tkdlg', o.root);
      el.setAttribute('role', 'dialog');
      el.setAttribute('aria-label', loc('Giao việc'));
      const field = (tag, cls, label) => {
        const wrap = h('label', 'dc-tkfield', el);
        h('span', '', wrap, label);
        const control = h(tag, cls, wrap);
        control.setAttribute('aria-label', label);
        return control;
      };
      const person = field('select', 'dc-type dc-tkperson', loc('Người làm')), people = o.people() || [];
      const option = (value, text) => { h('option', '', person, text).value = value; };
      option('', loc('Không giao cho ai'));
      for (const p of people) option(String(p.id), p.name);
      if (isWho(b.who) && !people.some((p) => p.id === b.who)) option(String(b.who), nameOf(b.who, o.people()));
      person.value = isWho(b.who) ? String(b.who) : '';
      const day = field('input', 'dc-type dc-tkdate', loc('Hạn'));
      day.type = 'date';
      day.value = isDay(b.due) ? b.due : '';
      const note = h('p', 'dc-tkaway', el);
      note.setAttribute('role', 'status');
      tellAway = () => { const text = awayText(awayOf(person.value, day.value)); if (note.textContent !== text) note.textContent = text; };
      tellAway();
      person.addEventListener('change', tellAway);
      day.addEventListener('input', tellAway);
      const acts = h('div', 'dc-tkacts', el);
      if (hasTask(b)) button('dc-tb dc-tkclear', acts, loc('Bỏ người và hạn')).addEventListener('click', () => save(null, null));
      button('dc-tb', acts, loc('Huỷ')).addEventListener('click', () => close(true));
      button('dc-tb dc-primary', acts, loc('Lưu')).addEventListener('click', () => save(person.value ? Number(person.value) : null, day.value || null));
      el.addEventListener('keydown', (e) => {
        if (e.key === 'Escape') e.preventDefault(), close(true);
        else if (e.key === 'Enter' && e.target === day) e.preventDefault(), save(person.value ? Number(person.value) : null, day.value || null);
      });
      el.addEventListener('focusout', (e) => { if (e.relatedTarget && dialog === el && !el.contains(e.relatedTarget)) close(); });
      const at = (chipOf(id) || o.nodes.get(id).el).getBoundingClientRect(), size = el.getBoundingClientRect();
      el.style.left = Math.max(EDGE, Math.min(at.right - size.width, innerWidth - size.width - EDGE)) + 'px';
      el.style.top = Math.max(EDGE, at.bottom + size.height + EDGE > innerHeight ? at.top - size.height - 4 : at.bottom + 4) + 'px';
      person.focus();
    }
    document.addEventListener('pointerdown', (e) => { if (dialog && !dialog.contains(e.target) && !e.target.closest?.('.dc-task')) close(); });

    function copy(e, id, c) {
      const b = o.block(id), raw = copied(b, c);
      if (!raw || !e.clipboardData) return false;
      e.preventDefault();
      memory = { raw, text: D.runsText(b.runs) };
      e.clipboardData.setData('text/plain', memory.text);
      const mark = h('span', '', null, memory.text);
      mark.setAttribute('data-doc-task', encodeURIComponent(raw));
      e.clipboardData.setData('text/html', mark.outerHTML);
      return true;
    }
    function marked(html) {
      const m = /data-doc-task="([^"]*)"/.exec(html);
      try { return m ? decodeURIComponent(m[1]) : ''; } catch { return ''; }
    }
    function paste(html, text, id) {
      const own = memory?.text === text, raw = marked(html) || (own ? memory.raw : '');
      return raw ? pasted(raw, text, o.block(id), o.people(), own && raw === memory.raw) : null;
    }
    return { paint, view, open, copy, paste, close, choices: (text, caret) => choices(text, caret, o.people()) };
  }

  window.DocTask = { create, choices, choose, copied, pasted, nameOf };
})();
