export function locate(q) {
  const norm = (s) => String(s ?? '').replace(/\s+/g, ' ').trim();
  const shown = (el) => {
    const box = el.getBoundingClientRect(), style = getComputedStyle(el);
    return box.width > 0 && box.height > 0 && style.visibility !== 'hidden' && style.display !== 'none';
  };
  const byId = (ids) => norm(ids.split(/\s+/).map((id) => document.getElementById(id)?.textContent).join(' '));
  const names = (el) => [
    el.getAttribute('aria-label'), el.hasAttribute('aria-labelledby') && byId(el.getAttribute('aria-labelledby')),
    el.innerText ?? el.textContent, el.title, el.placeholder, el.type === 'submit' && el.value,
    ...[...(el.labels ?? [])].map((l) => l.innerText),
  ].map((s) => s ? norm(s) : '').filter(Boolean);
  const control = 'a,button,input,select,textarea,summary,label,option,[role],[tabindex],[contenteditable],[aria-label]';
  const matches = (el) => q.name === undefined || names(el).some((n) => q.re ? new RegExp(q.name, 'iu').test(n) : n === q.name);
  const modal = [...document.querySelectorAll('dialog:modal')].at(-1);
  const root = q.within ? [...document.querySelectorAll(q.within)].filter(shown)[0] : modal ?? document;
  if (!root) return { why: `nothing matches ${q.within}` };
  let found = [...root.querySelectorAll(q.css ?? control)].filter((el) => matches(el) && shown(el));
  found = found.filter((el) => !found.some((other) => other !== el && el.contains(other)));
  const el = found.at(q.nth ?? 0);
  if (!el) return { why: `not on screen (${found.length} matches)` };
  return { el };
}

export function aim(q, fx, fy, again) {
  const { el, why } = this.locate(q);
  if (!el) return { why };
  if (el.closest('.htmx-added')) return { why: 'htmx has not wired it yet' };
  let box = el.getBoundingClientRect();
  if (box.top < 0 || box.left < 0 || box.bottom > innerHeight || box.right > innerWidth) {
    el.scrollIntoView({ block: 'center', inline: 'nearest', behavior: 'instant' });
    box = el.getBoundingClientRect();
  }
  const lines = el.getClientRects();
  if (lines.length > 1) box = lines[0];
  const x = Math.min(Math.max(box.left + box.width * fx, 1), innerWidth - 1), y = Math.min(Math.max(box.top + box.height * fy, 1), innerHeight - 1);
  const top = document.elementFromPoint(x, y);
  const label = top?.closest('label');
  let clipped = false;
  for (let n = el; n.parentElement && getComputedStyle(n).position !== 'fixed'; n = n.parentElement) {
    const p = n.parentElement, r = p.getBoundingClientRect();
    if (p === top) break;
    clipped ||= getComputedStyle(p).overflow !== 'visible' && (x < r.left || x > r.right || y < r.top || y > r.bottom);
  }
  const covered = clipped || !(top && (el === top || el.contains(top) || top.contains(el) && !top.matches('dialog,body,html') || label && label.control === el || el.closest('label')?.contains(top)));
  if (covered && !again) {
    el.scrollIntoView({ block: 'center', inline: 'nearest', behavior: 'instant' });
    return this.aim(q, fx, fy, true);
  }
  const describe = (n) => n ? `<${n.tagName.toLowerCase()} class="${n.getAttribute('class') ?? ''}">` : 'nothing';
  return { x, y, box: [box.x, box.y, box.width, box.height], covered: covered && describe(top), disabled: el.disabled === true };
}

export function visibleText(css) {
  const roots = css ? [...document.querySelectorAll(css)] : [document.body];
  return roots.map((el) => el.innerText ?? el.textContent).join('\n').normalize('NFC');
}

export function setValue(q, value) {
  const { el, why } = this.locate(q);
  if (!el) return { why };
  if (el.closest('.htmx-added')) return { why: 'htmx has not wired it yet' };
  let next = value;
  if (el.tagName === 'SELECT') {
    const option = [...el.options].find((o) => o.text.trim() === value) ?? [...el.options].find((o) => o.value === value);
    if (!option) return { why: `no option ${value} among ${[...el.options].map((o) => o.text.trim()).join(', ')}` };
    next = option.value;
  }
  el.focus();
  Object.getOwnPropertyDescriptor(Object.getPrototypeOf(el), 'value').set.call(el, next);
  el.dispatchEvent(new Event('input', { bubbles: true }));
  el.dispatchEvent(new Event('change', { bubbles: true }));
  return { ok: true };
}
