(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const SELF = document.currentScript?.src || '';
  const EMBEDDED = /^#embed(&|$)/.test(globalThis.location?.hash || '');
  const HTTP = /^https?:\/\/[^\s"<>]{1,1990}$/i;
  const W = 480, H = 320;

  const ready = window.PageEmbed ? Promise.resolve() : new Promise((resolve) => {
    if (!SELF) return;
    const s = document.createElement('script');
    s.src = new URL('page-embed@1.js', SELF).href;
    s.addEventListener('load', resolve);
    document.head.append(s);
  });

  window.Whiteboard.register((api) => {
    const { h, isObj, str } = api;
    let final = false;
    const frames = new Map();
    const member = () => Boolean(api.me && api.me.id > 0) && !final && !EMBEDDED;
    api.on('hello', (m) => {
      final = Boolean(m.final);
      api.root.classList.toggle('wb-embed-free', !api.canEdit());
    });
    api.on('select', (ids) => {
      for (const [id, n] of frames) n.classList.toggle('wb-embed-on', ids.length === 1 && ids[0] === id);
    });

    api.addRenderer('embed', {
      resizable: true,
      draw(n, el, id) {
        n.classList.add('wb-embed');
        if (id) frames.set(id, n);
        n.style.width = api.num(el.w, W) + 'px';
        n.style.height = api.num(el.h, H) + 'px';
        const box = h('div', 'wb-embed-box', n);
        const page = str(el.page), opts = { page, member: member() };
        ready.then(() => window.PageEmbed?.mount(box, opts));
      },
    });

    api.addDecorator((n, el) => {
      if (!isObj(el) || !HTTP.test(str(el.link))) return;
      const a = h('a', 'wb-link wb-ui', n);
      a.href = el.link;
      a.target = '_blank';
      a.rel = 'noopener noreferrer';
      a.textContent = '↗';
      a.setAttribute('aria-label', loc('Mở trang liên kết'));
      a.title = loc('Mở trang liên kết');
    });

    function pick(x, y, label, onPick) {
      ready.then(() => window.PageEmbed?.picker({ x, y, input: true, label, onPick }));
    }

    const panel = h('div', 'wb-linkp');
    panel.setAttribute('role', 'toolbar');
    panel.setAttribute('aria-label', loc('Liên kết'));
    const linkBtn = h('button', 'wb-pb', panel);
    linkBtn.type = 'button';
    linkBtn.textContent = '🔗';
    linkBtn.title = loc('Liên kết trang');
    linkBtn.setAttribute('aria-label', loc('Liên kết trang'));
    const unlinkBtn = h('button', 'wb-pb', panel);
    unlinkBtn.type = 'button';
    unlinkBtn.textContent = '⊘';
    unlinkBtn.title = loc('Bỏ liên kết');
    unlinkBtn.setAttribute('aria-label', loc('Bỏ liên kết'));
    const target = () => {
      const [id] = api.selection;
      const el = api.selection.length === 1 ? api.elements[id] : null;
      return isObj(el) && el.type !== 'arrow' && el.type !== 'embed' ? id : null;
    };
    const setLink = (id, link) => {
      if (!isObj(api.elements[id])) return;
      const before = api.state, ops = [api.patchOp(id, { link })];
      api.edit(ops);
      api.commit(before, ops);
    };
    linkBtn.addEventListener('click', () => {
      linkBtn.blur();
      const id = target(), r = linkBtn.getBoundingClientRect();
      if (id) pick(r.left, r.bottom + 4, loc('Liên kết trang'), (it) => setLink(id, it.url));
    });
    unlinkBtn.addEventListener('click', () => {
      unlinkBtn.blur();
      const id = target();
      if (id) setLink(id, null);
    });
    api.addPanel(panel, (ids, tool) => {
      const id = tool === 'select' && !api.editing ? target() : null;
      unlinkBtn.hidden = !id || !str(api.elements[id]?.link);
      return Boolean(id);
    });

    api.addTool({
      id: 'embed', label: loc('Nhúng trang'), glyph: '⧉',
      gesture(p0, e) {
        return {
          end() {
            api.setTool('select');
            pick(e.clientX, e.clientY, loc('Nhúng trang'), (it) => {
              const before = api.state;
              const { id, ops } = api.create({ type: 'embed', x: Math.round(p0.x), y: Math.round(p0.y), w: W, h: H, page: it.id });
              api.commit(before, ops);
              api.select([id]);
            });
          },
        };
      },
    });
  });
})();
