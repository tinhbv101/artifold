window.Whiteboard.register((api) => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const MINI_W = 200, MINI_H = 140, MINI_PAD = 40;
  const LASER_MAX = 64, LASER_FADE_MS = 1000, LASER_STALE_MS = 1500, LASER_KEEP_MS = 500, LASER_RED = '#e5484d';
  const EXPORT_PAD = 24, EXPORT_SCALE = 2, EXPORT_MAX_PX = 16e6, SECTION_TITLE = 28;
  const JPEG_QUALITY = 0.92, PT_PER_PX = 0.75, PDF_MAX_PT = 14400;
  const HEX = /^#[0-9a-f]{6}$/i, FALLBACK_COLOR = '#7a6f63';
  const VARS = ['--wb-paper', '--wb-dot', '--wb-card', '--wb-ink', '--wb-muted', '--wb-line', '--wb-line-strong', '--wb-sel',
    '--wb-section', '--wb-clay', '--wb-lost', '--wb-tint', '--tp-min-l', '--wb-sans', '--wb-mono'];
  const { h, s, isObj, str } = api;
  let final = false;

  const union = (bs) => {
    const x = Math.min(...bs.map((b) => b.x)), y = Math.min(...bs.map((b) => b.y));
    return { x, y, w: Math.max(...bs.map((b) => b.x + b.w)) - x, h: Math.max(...bs.map((b) => b.y + b.h)) - y };
  };
  const rootSize = () => api.root.getBoundingClientRect();
  const plainKey = (e) => !e.metaKey && !e.ctrlKey && !e.altKey;

  const bar = h('div', 'wb-ui wb-nav', api.root);
  bar.setAttribute('role', 'toolbar');
  bar.setAttribute('aria-label', loc('Điều hướng'));
  function button(label, glyph, fn) {
    const b = h('button', '', bar);
    b.type = 'button';
    b.title = label;
    b.textContent = glyph;
    b.setAttribute('aria-label', label);
    b.addEventListener('click', () => {
      fn();
      b.blur();
    });
    return b;
  }

  const mini = h('div', 'wb-ui wb-minimap', api.root);
  const miniSvg = s('svg', { width: MINI_W, height: MINI_H }, mini);
  const miniEls = s('g', {}, miniSvg);
  const miniView = s('rect', { class: 'wb-mini-view' }, miniSvg);
  let miniOn = !matchMedia('(max-width: 819px)').matches, boxes = [], frozen = null;

  function viewRect() {
    const v = api.view, r = rootSize();
    return { x: -v.x / v.z, y: -v.y / v.z, w: r.width / v.z, h: r.height / v.z };
  }
  function miniFrame() {
    const u = union([...boxes, viewRect()]);
    const k = Math.min(MINI_W / (u.w + 2 * MINI_PAD), MINI_H / (u.h + 2 * MINI_PAD));
    return { k, ox: u.x + u.w / 2 - MINI_W / (2 * k), oy: u.y + u.h / 2 - MINI_H / (2 * k) };
  }
  let boxesDirty = true, boxFrame = 0;
  function drawBoxes() {
    boxesDirty = false;
    boxes = Object.keys(api.elements).map((id) => api.extent(id)).filter(Boolean);
    miniEls.replaceChildren(...boxes.map((b) => s('rect', { class: 'wb-mini-el', x: b.x, y: b.y, width: b.w, height: b.h })));
  }
  function drawMini() {
    mini.hidden = !miniOn || final;
    miniBtn.setAttribute('aria-pressed', String(miniOn));
    if (mini.hidden) return;
    if (boxesDirty) drawBoxes();
    const f = frozen || miniFrame(), v = viewRect();
    miniSvg.setAttribute('viewBox', `${f.ox} ${f.oy} ${MINI_W / f.k} ${MINI_H / f.k}`);
    for (const [k, val] of Object.entries({ x: v.x, y: v.y, width: v.w, height: v.h })) miniView.setAttribute(k, val);
  }
  function panTo(e) {
    const r = miniSvg.getBoundingClientRect(), z = api.view.z, size = rootSize();
    const bx = frozen.ox + (e.clientX - r.left) / frozen.k, by = frozen.oy + (e.clientY - r.top) / frozen.k;
    api.setView({ x: size.width / 2 - bx * z, y: size.height / 2 - by * z });
  }
  miniSvg.addEventListener('pointerdown', (e) => {
    e.preventDefault();
    miniSvg.setPointerCapture(e.pointerId);
    frozen = miniFrame();
    panTo(e);
  });
  miniSvg.addEventListener('pointermove', (e) => { if (frozen) panTo(e); });
  const endPan = () => {
    frozen = null;
    drawMini();
  };
  miniSvg.addEventListener('pointerup', endPan);
  miniSvg.addEventListener('pointercancel', endPan);
  const toggleMini = () => {
    miniOn = !miniOn;
    drawMini();
  };
  const miniBtn = button(loc('Bản đồ thu nhỏ'), '▦', toggleMini);
  api.addMore(miniBtn);

  const laserLayer = h('div', 'wb-laser', api.world);
  const pad = h('div', 'wb-ui wb-laser-pad', api.root);
  pad.hidden = true;
  const trails = new Map();
  let laserOn = false, mine = null, keepTimer = 0;

  function drawTrail(t) {
    const pts = t.pts.length === 1 ? [t.pts[0], t.pts[0]] : t.pts;
    const svg = s('svg', { class: 'wb-laser-svg' });
    s('polyline', { points: pts.map((p) => `${p.x},${p.y}`).join(' '), stroke: LASER_RED }, svg);
    const name = h('div', 'wb-laser-name');
    name.textContent = str(t.by?.name) || loc('Thành viên');
    name.style.background = HEX.test(t.by?.color) ? t.by.color : FALLBACK_COLOR;
    const last = t.pts.at(-1);
    name.style.left = last.x + 'px';
    name.style.top = last.y + 'px';
    t.node.replaceChildren(svg, name);
  }
  const paintTrails = () => laserLayer.replaceChildren(...[...trails.values()].map((t) => t.node));
  function showTrail(key, pts, by) {
    const t = trails.get(key) || { node: h('div', 'wb-laser-trail') };
    clearTimeout(t.timer);
    t.node.classList.remove('wb-laser-fade');
    Object.assign(t, { pts, by, fading: false, timer: setTimeout(() => fadeTrail(key), LASER_STALE_MS) });
    trails.set(key, t);
    drawTrail(t);
    paintTrails();
  }
  function fadeTrail(key) {
    const t = trails.get(key);
    if (!t || t.fading) return;
    clearTimeout(t.timer);
    t.fading = true;
    t.node.classList.add('wb-laser-fade');
    t.timer = setTimeout(() => dropTrail(key), LASER_FADE_MS);
  }
  function dropTrail(key) {
    clearTimeout(trails.get(key)?.timer);
    if (trails.delete(key)) paintTrails();
  }
  function cleanLaser(v) {
    if (!Array.isArray(v)) return null;
    const pts = v.slice(-LASER_MAX).filter((p) => isObj(p) && Number.isFinite(p.x) && Number.isFinite(p.y)).map((p) => ({ x: p.x, y: p.y }));
    return pts.length ? pts : null;
  }

  function sendLaser() {
    api.setPresence({ laser: mine });
    showTrail('', mine, api.me);
  }
  function addLaserPoint(e) {
    const p = api.toBoard(e.clientX, e.clientY), q = { x: Math.round(p.x), y: Math.round(p.y) }, last = mine.at(-1);
    if (last && Math.hypot(q.x - last.x, q.y - last.y) * api.view.z < 2) return;
    mine = [...mine, q].slice(-LASER_MAX);
    sendLaser();
  }
  function endLaser() {
    if (!mine) return;
    mine = null;
    clearInterval(keepTimer);
    api.setPresence({ laser: null });
    fadeTrail('');
  }
  pad.addEventListener('pointerdown', (e) => {
    e.preventDefault();
    pad.setPointerCapture(e.pointerId);
    mine = [];
    addLaserPoint(e);
    clearInterval(keepTimer);
    keepTimer = setInterval(sendLaser, LASER_KEEP_MS);
  });
  pad.addEventListener('pointermove', (e) => { if (mine) addLaserPoint(e); });
  pad.addEventListener('pointerup', endLaser);
  pad.addEventListener('pointercancel', endLaser);
  function setLaser(on) {
    laserOn = on;
    if (!on) endLaser();
    pad.hidden = !laserOn || final;
    laserBtn.setAttribute('aria-pressed', String(laserOn));
  }
  const laserBtn = button(loc('Bút laser'), '✦', () => setLaser(!laserOn));
  api.addMore(laserBtn);

  api.on('presence', (p) => {
    if (p.gone) return dropTrail(p.client);
    const pts = cleanLaser(p.laser);
    if (pts) showTrail(p.client, pts, p.by);
    else fadeTrail(p.client);
  });

  const ROTATES = new Set(['shape', 'text', 'image']);
  function turned(b, el) {
    const deg = api.isObj(el) && ROTATES.has(el.type) ? api.num(el.rotation, 0) : 0;
    if (!deg) return b;
    const t = (deg * Math.PI) / 180, c = Math.abs(Math.cos(t)), sn = Math.abs(Math.sin(t));
    const w = b.w * c + b.h * sn, h = b.w * sn + b.h * c;
    return { x: b.x + (b.w - w) / 2, y: b.y + (b.h - h) / 2, w, h };
  }
  const exportArea = (ids) => {
    const u = union(ids.map((id) => {
      const el = api.elements[id], box = api.box(id), x = api.extent(id), same = ['x', 'y', 'w', 'h'].every((k) => x[k] === box[k]);
      const b = same ? turned(box, el) : x, top = el?.type === 'container' ? b.y - SECTION_TITLE : b.y;
      return { x: b.x, y: top, w: b.w, h: b.y + b.h - top };
    }));
    const x = Math.floor(u.x - EXPORT_PAD), y = Math.floor(u.y - EXPORT_PAD);
    const w = Math.ceil(u.x + u.w + EXPORT_PAD) - x, hh = Math.ceil(u.y + u.h + EXPORT_PAD) - y;
    return { x, y, w, h: hh, scale: Math.min(EXPORT_SCALE, Math.sqrt(EXPORT_MAX_PX / (w * hh))) };
  };
  const xml = (t) => String(t).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
  async function sheetText(sheet) {
    try {
      return [...sheet.cssRules].map((r) => r.cssText).join('\n');
    } catch {
      if (!sheet.href) return '';
      try {
        const r = await fetch(sheet.href, { signal: AbortSignal.timeout(5000) });
        return r.ok ? await r.text() : '';
      } catch {
        return '';
      }
    }
  }
  const readableCss = async () => (await Promise.all([...(document.styleSheets || [])].map(sheetText))).join('\n');
  function svgDoc(nodes, a, cs, css, bg) {
    const ser = new window.XMLSerializer();
    const vars = VARS.map((n) => `${n}:${cs.getPropertyValue(n)}`).join(';');
    const style = `${vars};--wb-z:1;position:relative;width:${a.w}px;height:${a.h}px;overflow:hidden;font-family:${cs.fontFamily || 'sans-serif'};color:${cs.getPropertyValue('--wb-ink') || 'inherit'}`;
    return `<svg xmlns="http://www.w3.org/2000/svg" width="${a.w}" height="${a.h}" viewBox="0 0 ${a.w} ${a.h}">`
      + `<rect width="100%" height="100%" fill="${xml(bg)}"/>`
      + `<foreignObject x="0" y="0" width="${a.w}" height="${a.h}"><div xmlns="http://www.w3.org/1999/xhtml" class="tp-light" style="${xml(style)}">`
      + `<style>${xml(css)}</style><div class="wb-world" style="transform:translate(${-a.x}px,${-a.y}px)">`
      + nodes.map((n) => ser.serializeToString(n)).join('') + '</div></div></foreignObject></svg>';
  }
  const exportFailed = (what) => () => api.toast(loc(`Trình duyệt không xuất được {0}`, what));
  let pageTitle = '';
  const fileName = (ext) => ([pageTitle, str(api.state.meta?.board?.title)].map((t) => t.replace(/[\\/:*?"<>|\u0000-\u001f]/g, '').trim()).find(Boolean) || loc('Bảng trắng')) + '.' + ext;
  function download(blob, ext) {
    const url = URL.createObjectURL(blob), a = h('a', '', document.body);
    a.href = url;
    a.download = fileName(ext);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 10000);
  }
  async function boardSvg() {
    const want = new Set(api.selection);
    const nodes = [...(api.world.firstChild?.children || [])]
      .filter((n) => Object.hasOwn(api.elements, n.dataset?.id) && api.box(n.dataset.id) && (!want.size || want.has(n.dataset.id)));
    if (!nodes.length) {
      api.toast(loc('Bảng chưa có gì để xuất'));
      return null;
    }
    const a = exportArea(nodes.map((n) => n.dataset.id)), light = h('div', 'tp-light', api.root), cs = getComputedStyle(light);
    try {
      const bg = cs.getPropertyValue('--wb-paper').trim() || '#ffffff', css = await readableCss();
      return { a, bg, svg: svgDoc(nodes, a, cs, css, bg) };
    } finally {
      light.remove();
    }
  }
  function rasterise({ a, bg, svg }, type, quality, done, failed) {
    const img = new window.Image();
    img.onload = () => {
      try {
        const c = document.createElement('canvas'), w = Math.floor(a.w * a.scale), hh = Math.floor(a.h * a.scale), g = c.getContext('2d');
        c.width = w;
        c.height = hh;
        g.fillStyle = bg;
        g.fillRect(0, 0, w, hh);
        g.drawImage(img, 0, 0, w, hh);
        c.toBlob((blob) => (blob ? done(blob, w, hh) : failed()), type, quality);
      } catch {
        failed();
      }
    };
    img.onerror = failed;
    img.src = 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent(svg);
  }
  const exporter = (what, run) => async () => {
    const failed = exportFailed(what);
    try {
      const doc = await boardSvg();
      if (doc) await run(doc, failed);
    } catch {
      failed();
    }
  };
  const exportPng = exporter(loc('ảnh PNG'), (doc, failed) => rasterise(doc, 'image/png', undefined, (blob) => download(blob, 'png'), failed));
  const exportSvg = exporter('SVG', (doc) => download(new Blob([doc.svg], { type: 'image/svg+xml' }), 'svg'));
  const exportPdf = exporter('PDF', (doc, failed) => rasterise(doc, 'image/jpeg', JPEG_QUALITY, async (blob, w, hh) => {
    try {
      const k = Math.min(PT_PER_PX, PDF_MAX_PT / Math.max(doc.a.w, doc.a.h));
      const bytes = window.__wbExport.pdf(new Uint8Array(await blob.arrayBuffer()), w, hh, doc.a.w * k, doc.a.h * k);
      download(new Blob([bytes], { type: 'application/pdf' }), 'pdf');
    } catch {
      failed();
    }
  }, failed));

  const dlg = h('div', 'wb-ui wb-export-dialog', api.root);
  dlg.hidden = true;
  dlg.setAttribute('role', 'dialog');
  dlg.setAttribute('aria-label', loc('Mã Mermaid'));
  const dlgTop = h('div', 'wb-export-top', dlg);
  h('div', 'wb-export-title', dlgTop).textContent = loc('Mã Mermaid');
  const closeDlg = h('button', 'wb-export-close', dlgTop);
  closeDlg.type = 'button';
  closeDlg.textContent = '✕';
  closeDlg.setAttribute('aria-label', loc('Đóng hộp Mermaid'));
  const hideDlg = () => {
    dlg.hidden = true;
    exportBtn.focus();
  };
  closeDlg.addEventListener('click', hideDlg);
  const dlgText = h('textarea', 'wb-export-text', dlg);
  dlgText.readOnly = true;
  dlgText.spellcheck = false;
  dlgText.setAttribute('aria-label', loc('Mã Mermaid để chép'));
  dlg.addEventListener('keydown', (e) => { if (e.key === 'Escape') e.stopPropagation(), hideDlg(); });
  async function exportMermaid() {
    const out = window.__wbExport?.mermaid(api.elements, api.selection, api.box);
    if (!out) return api.toast(loc('Trình duyệt không xuất được Mermaid'));
    if (out.error) return api.toast(out.error);
    try {
      await window.navigator.clipboard.writeText(out.text);
      api.toast(loc('Đã chép Mermaid'));
    } catch {
      dlgText.value = out.text;
      dlg.hidden = false;
      dlgText.focus();
      dlgText.select();
    }
  }

  const menu = h('div', 'wb-ui wb-export-menu', api.root);
  menu.hidden = true;
  menu.setAttribute('role', 'menu');
  menu.setAttribute('aria-label', loc('Định dạng xuất'));
  for (const [label, glyph, fn] of [[loc('Xuất ảnh PNG'), 'PNG', exportPng], [loc('Xuất SVG'), 'SVG', exportSvg], [loc('Xuất PDF'), 'PDF', exportPdf], [loc('Chép Mermaid'), 'Mermaid', exportMermaid]]) {
    const b = h('button', '', menu);
    b.type = 'button';
    b.textContent = glyph;
    b.setAttribute('role', 'menuitem');
    b.setAttribute('aria-label', label);
    b.addEventListener('click', () => {
      menu.hidden = true;
      api.closeSheet(menu);
      b.blur();
      fn();
    });
  }
  const exportBtn = button(loc('Xuất bảng'), '⤓', () => {
    menu.hidden = !menu.hidden;
    exportBtn.setAttribute('aria-expanded', String(!menu.hidden));
    if (menu.hidden) api.closeSheet(menu);
    else {
      api.openSheet(menu, () => { menu.hidden = true; });
      if (exportBtn.matches?.(':focus-visible')) menu.children[0].focus();
    }
  });
  exportBtn.setAttribute('aria-haspopup', 'menu');
  api.addMore(exportBtn);

  api.addKey((e) => {
    if (!plainKey(e)) return false;
    if (e.shiftKey && e.code === 'Digit1') return api.fit(), true;
    const k = e.key.toLowerCase();
    if (k === 'm') return toggleMini(), true;
    if (k === 'k') return setLaser(!laserOn), true;
    if (e.key === 'Escape' && laserOn) return setLaser(false), true;
    if (e.key === 'Escape' && !menu.hidden) return (menu.hidden = true), exportBtn.focus(), true;
    return false;
  });
  api.on('tool', (t) => { if (laserOn && t !== 'select') setLaser(false); });
  api.on('render', () => {
    boxesDirty = true;
    if (!miniOn || final || boxFrame) return;
    boxFrame = requestAnimationFrame(() => {
      boxFrame = 0;
      drawMini();
    });
  });
  api.on('view', drawMini);
  api.on('hello', (e) => {
    final = Boolean(e.final);
    pageTitle = str(e.title);
    bar.hidden = laserLayer.hidden = final;
    if (final) menu.hidden = dlg.hidden = true;
    setLaser(laserOn && !final);
    boxesDirty = true;
    drawMini();
  });
  drawMini();
  setLaser(false);
});
