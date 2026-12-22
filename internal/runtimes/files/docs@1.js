// Artifold Docs runtime: ids and hover anchors on h2/h3, and a TOC in <nav data-toc>.
(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  // Diacritics stripped (đ has no decomposition); `used` keeps ids unique across the page.
  function slug(text, used) {
    const base = text.normalize('NFD').replace(/[̀-ͯ]/g, '').replace(/[đĐ]/g, 'd')
      .toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '') || 'muc';
    let id = base;
    for (let n = 2; used.has(id); n++) id = `${base}-${n}`;
    used.add(id);
    return id;
  }

  function link(href, text) {
    const a = document.createElement('a');
    a.href = href;
    a.textContent = text;
    return a;
  }

  function init() {
    const root = document.querySelector('article') || document.body;
    const heads = [...root.querySelectorAll('h2, h3')].filter((h) => !h.closest('nav[data-toc]'));
    const used = new Set([...document.querySelectorAll('[id]')].map((e) => e.id));
    const items = heads.map((h) => {
      const label = h.textContent.trim();
      if (!h.id) h.id = slug(label, used);
      const a = link('#' + h.id, '#');
      a.className = 'docs-anchor';
      a.setAttribute('aria-label', loc('Liên kết tới mục: ') + label);
      h.append(a);
      return { h, label };
    });

    const nav = document.querySelector('nav[data-toc]');
    if (!nav || !items.length) return;
    if (!nav.hasAttribute('aria-label')) nav.setAttribute('aria-label', loc('Mục lục'));
    const top = document.createElement('ol');
    let last = null, sub = null;
    for (const { h, label } of items) {
      const li = document.createElement('li');
      li.append(link('#' + h.id, label));
      if (h.tagName === 'H3' && last) {
        if (!sub) last.append(sub = document.createElement('ol'));
        sub.append(li);
      } else {
        top.append(li);
        last = li;
        sub = null;
      }
    }
    nav.append(top);
  }

  window.__docs = { _slug: slug };
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', init);
  else init();
})();
