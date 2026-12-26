window.Whiteboard.register((api) => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const { root, h, str, isObj } = api;
  const STEP = 10, BIG = 50, PAN = 80, MARGIN = 40, ROW = 40;
  const ARROWS = { ArrowLeft: [-1, 0], ArrowRight: [1, 0], ArrowUp: [0, -1], ArrowDown: [0, 1] };

  root.tabIndex = 0;
  root.setAttribute('role', 'application');
  root.setAttribute('aria-label', loc('Bảng trắng'));
  const help = h('div', 'wb-sr', root), live = h('div', 'wb-sr wb-said', root);
  help.id = 'wb-keys-help';
  help.textContent = loc('Nhấn Enter để chọn khối đầu tiên. Dấu chấm và dấu phẩy chuyển sang khối sau và khối trước, giữ Shift để chọn thêm. Phím mũi tên di chuyển khối, Enter sửa chữ, Escape bỏ chọn.');
  live.setAttribute('role', 'status');
  root.setAttribute('aria-describedby', help.id);

  const reading = () => Object.entries(api.elements)
    .map(([id, el]) => ({ id, el, b: isObj(el) ? api.box(id) : null }))
    .filter((x) => x.b)
    .sort((p, q) => Math.round(p.b.y / ROW) - Math.round(q.b.y / ROW) || p.b.x - q.b.x);

  function reveal(b) {
    const v = api.view, r = root.getBoundingClientRect();
    const x = b.x * v.z + v.x, y = b.y * v.z + v.y, w = b.w * v.z, hh = b.h * v.z;
    const shift = (at, size, room) => (at < MARGIN || size > room - 2 * MARGIN ? MARGIN - at : at + size > room - MARGIN ? room - MARGIN - at - size : 0);
    const dx = shift(x, w, r.width), dy = shift(y, hh, r.height);
    if (dx || dy) api.setView({ x: v.x + dx, y: v.y + dy });
  }

  function walk(by, add) {
    const list = reading();
    if (!list.length) return;
    const last = api.selection.at(-1), i = list.findIndex((x) => x.id === last);
    const at = i < 0 ? (by < 0 ? list.length - 1 : 0) : (i + by + list.length) % list.length, x = list[at];
    api.select([x.id], add);
    reveal(x.b);
    live.textContent = loc('{0}, khối {1} trên {2}', str(x.el.text) || str(x.el.label) || str(x.el.title) || loc('Không có chữ'), at + 1, list.length);
  }

  function place() {
    const picked = api.selection.filter((id) => api.elements[id]?.type !== 'arrow');
    if (api.tool === 'arrow') {
      if (picked.length !== 2) return api.toast(loc('Chọn hai khối trước, rồi nhấn Enter để nối'));
      const before = api.state, { id, ops } = api.create({ type: 'arrow', from: picked[0], to: picked[1] });
      api.commit(before, ops);
      api.setTool('select');
      return api.select([id]);
    }
    const r = root.getBoundingClientRect();
    api.placeAt(api.toBoard(r.left + r.width / 2, r.top + r.height / 2));
  }

  function arrow([x, y], far) {
    const ids = api.selection;
    if (!ids.length || !api.canEdit()) {
      const v = api.view;
      return api.setView({ x: v.x - x * PAN, y: v.y - y * PAN });
    }
    const step = far ? BIG : STEP, ops = api.moveOps(ids, x * step, y * step);
    if (!ops.length) return;
    const before = api.state;
    api.edit(ops);
    api.commit(before, ops);
    const b = api.box(ids.at(-1));
    if (b) reveal(b);
  }

  root.addEventListener('keydown', (e) => {
    if (e.target !== root || e.ctrlKey || e.metaKey || e.altKey) return;
    if (ARROWS[e.key]) arrow(ARROWS[e.key], e.shiftKey);
    else if (e.key === '.' || e.key === '>') walk(1, e.key === '>');
    else if (e.key === ',' || e.key === '<') walk(-1, e.key === '<');
    else if (e.key !== 'Enter') return;
    else if ((api.canEdit() || api.tool === 'comment') && api.tool !== 'select') place();
    else if (api.selection.length === 1 && api.canEdit()) api.startEdit(api.selection[0]);
    else walk(1);
    e.preventDefault();
    e.stopPropagation();
  });
});
(() => {
  globalThis.document?.addEventListener?.('keydown', (e) => {
    const by = { ArrowDown: 1, ArrowUp: -1, Home: 'first', End: 'last' }[e.key], menu = by && e.target?.closest?.('[role=menu]');
    if (!menu) return;
    const items = [...menu.querySelectorAll('[role=menuitem]:not(:disabled)')], i = items.indexOf(e.target);
    (by === 'first' ? items[0] : by === 'last' ? items.at(-1) : items[(i + by + items.length) % items.length])?.focus();
    e.preventDefault();
  });
})();
