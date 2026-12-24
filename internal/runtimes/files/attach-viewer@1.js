(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  if (window.AttachViewer) return;
  const PDFJS = '_rt/pdfjs@6.5.438.mjs';
  const PDFJS_WORKER = '_rt/pdfjs-worker@6.5.438.mjs';
  const MIN_ZOOM = 0.25, MAX_ZOOM = 4, ZOOM_STEP = 1.25, MIN_PIN_PX = 8;

  const clamp01 = (v) => Math.min(1, Math.max(0, v));

  function normRect(a, b, w, h) {
    const x1 = clamp01(Math.min(a.x, b.x) / w), x2 = clamp01(Math.max(a.x, b.x) / w);
    const y1 = clamp01(Math.min(a.y, b.y) / h), y2 = clamp01(Math.max(a.y, b.y) / h);
    return { x: x1, y: y1, w: x2 - x1, h: y2 - y1 };
  }

  function nudgeRect(r, key, resize) {
    const d = { ArrowLeft: [-0.02, 0], ArrowRight: [0.02, 0], ArrowUp: [0, -0.02], ArrowDown: [0, 0.02] }[key];
    if (!d) return null;
    const clamp = (v, lo, hi) => Math.min(Math.max(v, lo), hi);
    return resize ? { ...r, w: clamp(r.w + d[0], 0.04, 1 - r.x), h: clamp(r.h + d[1], 0.04, 1 - r.y) }
      : { ...r, x: clamp(r.x + d[0], 0, 1 - r.w), y: clamp(r.y + d[1], 0, 1 - r.h) };
  }
  const toBox = (r, w, h) => ({ left: r.x * w, top: r.y * h, width: r.w * w, height: r.h * h });

  const tooSmall = (r, w, h) => r.w * w < MIN_PIN_PX || r.h * h < MIN_PIN_PX;

  function stepZoom(z, dir) {
    const next = dir > 0 ? z * ZOOM_STEP : z / ZOOM_STEP;
    return Math.round(Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, next)) * 1000) / 1000;
  }

  function threads(list) {
    const roots = new Map();
    for (const c of [...list].sort((a, b) => a.id - b.id)) {
      if (!c.parent) roots.set(c.id, { root: c, replies: [] });
      else roots.get(c.parent)?.replies.push(c);
    }
    return [...roots.values()];
  }

  function placeOf(hash) {
    const [, key, n] = /^#(page|comment)=(\d{1,9})$/.exec(hash || '') || [];
    return { page: key === 'page' ? Number(n) : 0, comment: key === 'comment' ? Number(n) : 0 };
  }

  window.AttachViewer = { placeOf, nudgeRect, normRect, toBox, tooSmall, stepZoom, threads };

  const el = (tag, attrs = {}, ...kids) => {
    const n = document.createElement(tag);
    for (const [k, v] of Object.entries(attrs)) {
      if (k === 'text') n.textContent = v;
      else if (k === 'style') n.style.cssText = v;
      else if (k.startsWith('on')) n.addEventListener(k.slice(2), v);
      else n.setAttribute(k, v);
    }
    for (const k of kids) if (k) n.append(k);
    return n;
  };

  async function api(path, body) {
    const r = await fetch(path, body === undefined ? {} : { method: 'POST', body: body === null ? '' : JSON.stringify(body) });
    if (!r.ok) {
      const j = await r.json().catch(() => ({}));
      throw new Error(j.error || loc('Không lưu được, thử lại sau.'));
    }
    return r.status === 204 ? null : r.json();
  }

  async function loadPdf() {
    const pdfjs = await import(new URL(PDFJS, location.href).href);
    pdfjs.GlobalWorkerOptions.workerSrc = new URL(PDFJS_WORKER, location.href).href;
    const doc = await pdfjs.getDocument({ url: new URL('raw', location.href).href, isEvalSupported: false, enableXfa: false, disableRange: true }).promise;
    return { pages: doc.numPages, async render(n, zoom, canvas, prev) {
      prev?.cancel();
      const page = await doc.getPage(n);
      const vp = page.getViewport({ scale: zoom });
      const ratio = window.devicePixelRatio || 1;
      canvas.width = Math.floor(vp.width * ratio);
      canvas.height = Math.floor(vp.height * ratio);
      canvas.style.width = `${vp.width}px`;
      canvas.style.height = `${vp.height}px`;
      const task = page.render({ canvas, canvasContext: canvas.getContext('2d'), viewport: vp, transform: ratio === 1 ? undefined : [ratio, 0, 0, ratio, 0, 0] });
      return task;
    } };
  }

  function start() {
    const b = document.body, isPdf = b.dataset.type === 'application/pdf', canComment = b.dataset.comments === '1';
    const place = placeOf(location.hash);
    const st = { page: 1, pages: 1, zoom: 1, pinMode: false, comments: [], active: 0, task: null, doc: null };
    const status = el('p', { class: 'av-status', role: 'status', 'aria-live': 'polite' });
    const pageLabel = el('span', { class: 'av-pageno' });
    const zoomLabel = el('span', { class: 'av-zoom' });
    const canvas = el('canvas', { class: 'av-canvas', 'aria-label': b.dataset.name });
    const img = el('img', { class: 'av-canvas', alt: b.dataset.name });
    const sheet = el('div', { class: 'av-sheet' }, isPdf ? canvas : img);
    const pins = el('div', { class: 'av-pins' });
    sheet.append(pins);
    const stage = el('div', { class: 'av-stage' }, sheet);
    const panel = el('aside', { class: 'av-panel', 'aria-label': loc('Bình luận') });
    const pinBtn = el('button', { type: 'button', class: 'av-btn', 'aria-pressed': 'false', text: loc('Ghim bình luận'), onclick: (e) => { setPin(!st.pinMode); if (st.pinMode && e.detail === 0) keyPin(); } });
    const btn = (text, label, fn) => el('button', { type: 'button', class: 'av-btn', 'aria-label': label, title: label, text, onclick: fn });
    const bar = el('header', { class: 'av-bar' },
      el('strong', { class: 'av-name', text: b.dataset.name }),
      isPdf ? btn('‹', loc('Trang trước'), () => go(st.page - 1)) : null, isPdf ? pageLabel : null, isPdf ? btn('›', loc('Trang sau'), () => go(st.page + 1)) : null,
      btn('−', loc('Thu nhỏ'), () => zoom(-1)), zoomLabel, btn('+', loc('Phóng to'), () => zoom(1)),
      canComment ? pinBtn : null,
      canComment ? btn(loc('Bình luận cả trang'), loc('Bình luận cho cả trang đang xem'), () => openPinForm({ x: 0, y: 0, w: 1, h: 1 })) : null,
      el('a', { class: 'av-btn', href: './', download: b.dataset.name, text: loc('Tải xuống') }));
    b.replaceChildren(bar, el('div', { class: 'av-main' }, stage, canComment ? panel : null), status);

    const size = () => ({ w: sheet.clientWidth, h: sheet.clientHeight });
    const say = (t) => { status.textContent = t; };

    function setPin(on) {
      st.pinMode = on;
      pinBtn.setAttribute('aria-pressed', String(on));
      sheet.classList.toggle('av-pinning', on);
      if (on) say(loc('Kéo chuột trên trang để chọn vùng cần bình luận.'));
    }

    function keyPin() {
      let rect = { x: 0.35, y: 0.35, w: 0.3, h: 0.3 };
      const ghost = el('div', { class: 'av-ghost av-ghost-key', tabindex: '0', role: 'application', 'aria-label': loc('Vùng cần bình luận. Phím mũi tên để dời, giữ Shift để đổi cỡ, Enter để viết, Escape để huỷ.') });
      const place = () => {
        const { w, h } = size(), box = toBox(rect, w, h);
        Object.assign(ghost.style, { left: `${box.left}px`, top: `${box.top}px`, width: `${box.width}px`, height: `${box.height}px` });
        ghost.scrollIntoView({ block: 'nearest' });
      };
      ghost.addEventListener('keydown', (e) => {
        const next = nudgeRect(rect, e.key, e.shiftKey);
        if (next) rect = next, place();
        else if (e.key === 'Enter') openPinForm(rect, ghost);
        else if (e.key === 'Escape') ghost.remove(), setPin(false), pinBtn.focus();
        else return;
        e.preventDefault();
        e.stopPropagation();
      });
      pins.append(ghost);
      place();
      ghost.focus();
      say(ghost.getAttribute('aria-label'));
    }

    async function draw() {
      pageLabel.textContent = loc('Trang {0} / {1}', st.page, st.pages);
      zoomLabel.textContent = `${Math.round(st.zoom * 100)}%`;
      if (isPdf && st.doc) {
        try {
          st.task = await st.doc.render(st.page, st.zoom, canvas, st.task);
          await st.task.promise;
        } catch (e) {
          if (e?.name !== 'RenderingCancelledException') say(loc('Không hiển thị được trang này.'));
          return;
        }
      } else if (!isPdf) {
        img.style.width = `${img.naturalWidth * st.zoom}px`;
      }
      drawPins();
    }

    function drawPins() {
      const { w, h } = size();
      pins.replaceChildren(...threads(st.comments).filter((t) => t.root.page === st.page).map((t) => {
        const box = toBox(t.root, w, h);
        return el('button', { type: 'button', class: `av-pin${t.root.id === st.active ? ' av-pin-active' : ''}`, 'aria-label': loc(`Bình luận của {0}`, t.root.author),
          style: `left:${box.left}px;top:${box.top}px;width:${box.width}px;height:${box.height}px`, onclick: () => focusThread(t.root.id) });
      }));
    }

    function go(n) {
      if (n < 1 || n > st.pages || n === st.page) return;
      st.page = n;
      draw();
    }

    function zoom(dir) {
      st.zoom = stepZoom(st.zoom, dir);
      draw();
    }

    function focusThread(id) {
      const c = st.comments.find((x) => x.id === id);
      if (!c) return;
      st.active = id;
      if (c.page !== st.page) go(c.page); else drawPins();
      renderPanel();
      panel.querySelector(`[data-thread="${id}"]`)?.scrollIntoView({ block: 'nearest' });
    }

    function form(label, onSubmit) {
      const ta = el('textarea', { class: 'av-input', rows: '2', maxlength: '2000', 'aria-label': label, placeholder: loc('Viết bình luận… gõ @tên để nhắc ai đó') });
      const submit = async () => {
        if (!ta.value.trim()) return;
        try {
          await onSubmit(ta.value);
          ta.value = '';
        } catch (err) {
          say(err.message);
        }
      };
      return el('div', { class: 'av-form', role: 'group', 'aria-label': label }, ta, el('button', { type: 'button', class: 'av-btn av-primary', text: loc('Gửi'), onclick: submit }));
    }

    function commentItem(c) {
      return el('li', { class: 'av-comment' },
        el('p', { class: 'av-meta', text: `${c.author} · ${new Date(c.created_at).toLocaleString('vi-VN')}` }),
        el('p', { class: 'av-body', text: c.body }),
        c.can_delete ? el('button', { type: 'button', class: 'av-link', text: loc('Xoá'), 'aria-label': loc(`Xoá bình luận của {0}`, c.author), onclick: () => remove(c.id) }) : null);
    }

    function renderPanel() {
      const ts = threads(st.comments);
      panel.replaceChildren(el('h2', { class: 'av-title', text: loc(`Bình luận · {0}`, ts.length) }),
        ...(ts.length ? [] : [el('p', { class: 'av-empty', text: loc('Chưa có bình luận. Bấm "Ghim bình luận" rồi kéo trên trang.') })]),
        ...ts.map((t) => el('section', { class: `av-thread${t.root.id === st.active ? ' av-thread-active' : ''}`, 'data-thread': t.root.id },
          el('button', { type: 'button', class: 'av-link', text: isPdf ? loc('Trang {0}', t.root.page) : loc('Trên ảnh'), onclick: () => focusThread(t.root.id) }),
          el('ul', {}, commentItem(t.root), ...t.replies.map(commentItem)),
          form(loc('Trả lời'), async (body) => { await add({ parent: t.root.id, body }); }))));
    }

    async function load() {
      const j = await api('comments');
      st.comments = j.comments;
      renderPanel();
      drawPins();
    }

    async function add(body) {
      const c = await api('comments', body);
      st.comments.push(c);
      st.active = c.parent || c.id;
      renderPanel();
      drawPins();
    }

    async function remove(id) {
      try {
        await api(`comments/${id}/delete`, null);
        await load();
      } catch (e) {
        say(e.message);
      }
    }

    let drag = null;
    sheet.addEventListener('pointerdown', (e) => {
      if (!st.pinMode || e.button !== 0 || e.target.closest('.av-pop')) return;
      const r = sheet.getBoundingClientRect();
      drag = { a: { x: e.clientX - r.left, y: e.clientY - r.top }, ghost: el('div', { class: 'av-ghost' }) };
      pins.append(drag.ghost);
      sheet.setPointerCapture(e.pointerId);
      e.preventDefault();
    });
    sheet.addEventListener('pointermove', (e) => {
      if (!drag) return;
      const r = sheet.getBoundingClientRect(), { w, h } = size();
      drag.rect = normRect(drag.a, { x: e.clientX - r.left, y: e.clientY - r.top }, w, h);
      const box = toBox(drag.rect, w, h);
      Object.assign(drag.ghost.style, { left: `${box.left}px`, top: `${box.top}px`, width: `${box.width}px`, height: `${box.height}px` });
    });
    sheet.addEventListener('pointerup', () => {
      if (!drag) return;
      const { rect, ghost } = drag, { w, h } = size();
      drag = null;
      if (!rect || tooSmall(rect, w, h)) {
        ghost.remove();
        say(loc('Vùng chọn quá nhỏ, hãy kéo rộng hơn.'));
        return;
      }
      openPinForm(rect, ghost);
    });

    function openPinForm(rect, ghost) {
      pins.querySelector('.av-pop')?.remove();
      const { w, h } = size();
      const f = form(loc('Bình luận cho vùng đã chọn'), async (body) => {
        await add({ page: st.page, ...rect, body });
        f.remove();
        setPin(false);
      });
      f.classList.add('av-pop');
      const box = toBox(rect, w, h);
      Object.assign(f.style, { left: `${box.left}px`, top: `${Math.min(box.top + box.height + 6, Math.max(0, h - 120))}px` });
      f.addEventListener('keydown', (e) => {
        if (e.key !== 'Escape') return;
        f.remove();
        ghost?.remove();
        setPin(false);
        pinBtn.focus();
      });
      pins.append(f);
      f.querySelector('textarea').focus();
    }
    document.addEventListener('keydown', (e) => {
      if (e.target.closest?.('textarea')) return;
      if (e.key === 'ArrowRight' || e.key === 'PageDown') go(st.page + 1);
      else if (e.key === 'ArrowLeft' || e.key === 'PageUp') go(st.page - 1);
      else if (e.key === 'Escape') setPin(false);
    });

    (async () => {
      try {
        if (isPdf) {
          say(loc('Đang mở PDF…'));
          st.doc = await loadPdf();
          st.pages = st.doc.pages;
          st.page = Math.min(Math.max(place.page, 1), st.pages);
        } else {
          await new Promise((ok, fail) => { img.onload = ok; img.onerror = fail; img.src = 'raw'; });
        }
        await draw();
        say('');
        b.dataset.ready = '1';
        if (canComment) await load();
        const wanted = st.comments.find((c) => c.id === place.comment);
        if (wanted) focusThread(wanted.parent || wanted.id);
      } catch {
        say(loc('Không mở được tệp này. Hãy tải xuống để xem.'));
      }
    })();
  }

  if (typeof document.querySelector !== 'function') return;
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', start);
  else start();
})();
