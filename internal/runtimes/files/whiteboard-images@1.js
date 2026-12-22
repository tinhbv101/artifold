window.Whiteboard.register((api) => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const BUDGET = 200 * 1024 - 2048;
  const SIDES = [1600, 1280, 1024, 800, 640, 480, 320, 240, 160];
  const QUALITIES = [0.85, 0.7, 0.55, 0.4];
  const PNG_SIDE = 800, PLACE = 480, STEP = 24, MAX_FILES = 4, MAX_FILE_BYTES = 25 * 1024 * 1024;
  const ACCEPT = ['image/png', 'image/jpeg', 'image/webp', 'image/gif', 'image/svg+xml'];
  const KEEP = new Set(['image/png', 'image/jpeg', 'image/webp']);
  const TOO_BIG = loc('Ảnh quá lớn, không nén được xuống dưới 200 KB');

  const readUrl = (f) => new Promise((ok, fail) => {
    const r = new window.FileReader();
    r.onload = () => ok(String(r.result));
    r.onerror = fail;
    r.readAsDataURL(f);
  });
  const decode = (src) => new Promise((ok, fail) => {
    const img = new window.Image();
    img.onload = () => ok(img);
    img.onerror = fail;
    img.src = src;
  });

  function encoder(img) {
    return (w, h, mime, q) => {
      const c = document.createElement('canvas');
      c.width = w;
      c.height = h;
      const ctx = c.getContext('2d');
      if (mime === 'image/jpeg') {
        ctx.fillStyle = '#fff';
        ctx.fillRect(0, 0, w, h);
      }
      ctx.drawImage(img, 0, 0, w, h);
      return c.toDataURL(mime, q);
    };
  }

  function fit(nw, nh, alpha, encode) {
    const longest = Math.max(nw, nh);
    let webp = true, last = 0;
    for (const side of SIDES) {
      const s = Math.min(1, side / longest), w = Math.max(1, Math.round(nw * s)), h = Math.max(1, Math.round(nh * s));
      if (w === last) continue;
      last = w;
      if (alpha && Math.max(w, h) <= PNG_SIDE) {
        const png = encode(w, h, 'image/png');
        if (png.length <= BUDGET) return png;
      }
      for (const q of QUALITIES) {
        if (webp) {
          const u = encode(w, h, 'image/webp', q);
          if (!u.startsWith('data:image/webp')) webp = false;
          else if (u.length <= BUDGET) return u;
        }
        if (!webp) {
          const u = encode(w, h, 'image/jpeg', q);
          if (u.length <= BUDGET) return u;
        }
      }
    }
    return null;
  }

  async function prepare(f) {
    const src = await readUrl(f), img = await decode(src);
    const nw = img.naturalWidth || 300, nh = img.naturalHeight || 150;
    const fits = src.length <= BUDGET;
    if (fits && f.type === 'image/svg+xml') return { src, nw, nh };
    if (fits && KEEP.has(f.type) && Math.max(nw, nh) <= SIDES[0]) return { src, nw, nh };
    return { src: fit(nw, nh, f.type !== 'image/jpeg', encoder(img)), nw, nh };
  }

  function place(src, nw, nh, c) {
    const s = Math.min(1, PLACE / nw, PLACE / nh), w = Math.max(1, Math.round(nw * s)), h = Math.max(1, Math.round(nh * s));
    const before = api.state;
    const { id, ops } = api.create({ type: 'image', x: Math.round(c.x - w / 2), y: Math.round(c.y - h / 2), w, h, src });
    api.commit(before, ops);
    return id;
  }

  async function addFiles(files, c) {
    if (files.length > MAX_FILES) return api.toast(loc(`Mỗi lần chỉ thêm tối đa {0} ảnh`, MAX_FILES));
    const ids = [];
    let n = 0;
    for (const f of files) {
      if (!ACCEPT.includes(f.type)) {
        api.toast(loc('Chỉ nhận ảnh PNG, JPEG, WebP, GIF hoặc SVG'));
        continue;
      }
      if (f.size > MAX_FILE_BYTES) {
        api.toast(loc(`Ảnh quá lớn, tối đa {0} MB mỗi tệp`, MAX_FILE_BYTES >> 20));
        continue;
      }
      let r;
      try {
        r = await prepare(f);
      } catch {
        api.toast(loc('Không đọc được ảnh'));
        continue;
      }
      if (!r.src) {
        api.toast(TOO_BIG);
        continue;
      }
      if (!api.canEdit()) return;
      ids.push(place(r.src, r.nw, r.nh, { x: c.x + n * STEP, y: c.y + n * STEP }));
      n++;
    }
    if (ids.length) {
      api.setTool('select');
      api.select(ids);
    }
  }

  function centre() {
    const r = api.root.getBoundingClientRect();
    return api.toBoard(r.left + api.root.clientWidth / 2, r.top + api.root.clientHeight / 2);
  }

  const typing = (t) => Boolean(t?.closest?.('input, textarea, [contenteditable]'));
  document.addEventListener('paste', (e) => {
    if (!api.canEdit() || api.editing || typing(e.target)) return;
    const files = [...(e.clipboardData?.items || [])]
      .filter((i) => i.kind === 'file' && String(i.type).startsWith('image/'))
      .map((i) => i.getAsFile())
      .filter(Boolean);
    if (!files.length) return;
    e.preventDefault();
    addFiles(files, centre());
  });

  const hasFiles = (e) => [...(e.dataTransfer?.types || [])].includes('Files');
  api.root.addEventListener('dragover', (e) => {
    if (!api.canEdit() || !hasFiles(e)) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = 'copy';
  });
  api.root.addEventListener('drop', (e) => {
    if (!api.canEdit() || !hasFiles(e)) return;
    e.preventDefault();
    addFiles([...e.dataTransfer.files], api.toBoard(e.clientX, e.clientY));
  });

  const input = api.h('input', 'wb-img-input', api.root);
  input.type = 'file';
  input.accept = ACCEPT.join(',');
  input.multiple = true;
  input.hidden = true;
  input.tabIndex = -1;
  input.setAttribute('aria-hidden', 'true');
  input.addEventListener('change', () => {
    const files = [...(input.files || [])];
    input.value = '';
    if (files.length) addFiles(files, centre());
  });

  api.addTool({ id: 'image', label: loc('Ảnh'), glyph: '▣', mobile: 'more', gesture: () => ({}) });
  api.on('tool', (t) => {
    if (t !== 'image') return;
    if (api.canEdit()) input.click();
    api.setTool('select');
  });
});
