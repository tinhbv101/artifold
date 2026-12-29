(() => {
  if (window.top === window) return;
  const own = location.pathname.split('/').slice(0, 3).join('/') + '/';
  addEventListener('click', (e) => {
    const a = e.composedPath().find((n) => n.localName === 'a' && (n.hasAttribute('href') || n.hasAttribute('xlink:href')));
    if (e.defaultPrevented || !a || a.hasAttribute('target') || a.hasAttribute('download')) return;
    let to;
    try { to = new URL(a.getAttribute('href') ?? a.getAttribute('xlink:href'), document.baseURI); } catch { return; }
    if (!/^https?:$/.test(to.protocol) || (to.origin === location.origin && to.pathname.startsWith(own))) return;
    a.setAttribute('target', '_blank');
  });
})();
