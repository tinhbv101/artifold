(() => {
  const loc = (s) => String(globalThis.TP_I18N?.[s] ?? s);
  let ready = false;
  const show = (b) => { b.style.display = ready ? '' : 'none'; };
  addEventListener('message', (e) => {
    if (e.source !== window.parent || window.parent === window || e.data?.k !== 'remind-ready') return;
    ready = true;
    document.querySelectorAll('[data-remind]').forEach(show);
  });
  function button(box, id, cls) {
    const b = document.createElement('button');
    b.type = 'button';
    b.className = cls;
    b.textContent = loc('Nhắc tôi');
    b.dataset.remind = '';
    show(b);
    b.addEventListener('click', (e) => {
      e.stopPropagation();
      window.parent.postMessage({ k: 'remind', id }, '*');
    });
    box.append(b);
    return b;
  }
  window.Remind = { button };
})();
