(() => {
  if (typeof parent === 'undefined' || parent === self || typeof addEventListener !== 'function') return;
  addEventListener('message', (e) => {
    const theme = e.source === parent && e.data?.k === 'theme' ? e.data.theme : null;
    if (theme !== 'dark' && theme !== 'light') return;
    for (const old of document.querySelectorAll('link[rel=stylesheet][href*="_rt/"]')) {
      if (old.dataset.leaving) continue;
      old.dataset.leaving = '1';
      const next = old.cloneNode();
      delete next.dataset.leaving;
      next.href = old.href.split('?')[0] + '?theme=' + theme;
      next.onload = () => old.remove();
      next.onerror = () => { next.remove(); delete old.dataset.leaving; };
      old.after(next);
    }
    for (const f of document.querySelectorAll('iframe')) f.contentWindow?.postMessage({ k: 'theme', theme }, '*');
  });
})();
