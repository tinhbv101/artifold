(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const D = window.DocEdit;
  const WIDE = { w: 1920, h: 1080, x: 160, y: 90, tall: 880 }, UPRIGHT = { w: 1080, h: 1920, x: 70, y: 90, tall: 1720 };
  const FIELDS = ['id', 'type', 'level', 'checked', 'tone', 'lang', 'src', 'alt', 'page', 'block', 'chart', 'poll', 'status'];
  const REMOTE = ['next', 'prev', 'first', 'last', 'exit'];
  const NOT_SHOWN = 'input:not(.dc-cbx),button,.dc-pollnames,.dc-pollfoot,.dc-pollhint,.dc-codehead';
  const GROW = 2.5, ROOM = 0.8, FULL_COLS = 6, MIN_CELL = 0.4, TAP = 10, IDLE_MS = 3000, ANSWER_MS = 2500, PRINT_WAIT_MS = 3000;
  const isText = (b) => D.isText(b.type);

  function compose(blocks) {
    const out = [];
    let num = 0, fresh = false;
    for (const b of blocks) {
      const runs = isText(b) ? D.baseRuns(b.runs) : null, starts = b.type === 'divider' || (b.type === 'heading' && b.level <= 2);
      const blank = b.type === 'divider' || (runs && !D.runsText(runs).trim());
      if (starts) fresh = true;
      num = b.type === 'number' ? num + 1 : 0;
      if (blank) continue;
      const clean = Object.fromEntries(FIELDS.filter((k) => b[k] !== undefined).map((k) => [k, b[k]]));
      if (runs) clean.runs = runs;
      if (b.type === 'quote' && b.tone === 'decision' && b.due) clean.due = b.due;
      if (b.type === 'table') clean.rows = (Array.isArray(b.rows) ? b.rows : []).map((r) => (Array.isArray(r) ? r : []).map((c) => D.baseRuns(c)));
      out.push({ id: b.id, b: clean, num, fresh });
      fresh = false;
    }
    return out;
  }

  const plain = ({ who: _who, newer: _newer, ...b }) => b;

  function anchorAt(spans, i) {
    const s = spans.find(([, first]) => first === i) || spans.find(([, first, last]) => first < i && i <= last);
    return s ? { id: s[0], part: i - s[1] } : null;
  }
  function placeOf(anchor, order, spans, was = 0) {
    if (!anchor) return 0;
    const at = new Map(spans.map((s) => [s[0], s])), i = order.indexOf(anchor.id);
    const near = [...order.slice(Math.max(i, 0)), ...order.slice(0, Math.max(i, 0)).reverse()].find((id) => at.has(id));
    if (near === undefined) return Math.min(was, Math.max(0, ...spans.map((s) => s[2])));
    const [, first, last] = at.get(near);
    return near === anchor.id ? Math.min(first + anchor.part, last) : first;
  }

  function actOf(e, base) {
    if (e.ctrlKey || e.metaKey || e.altKey) return null;
    return { ArrowDown: 'next', ArrowUp: 'prev', Escape: 'exit' }[e.key] || base(e);
  }

  function speaker(root, lang) {
    const q = (c) => root.querySelector('.' + c), two = (n) => String(n).padStart(2, '0');
    let began = Date.now();
    const tick = () => {
      const s = Math.max(0, Math.floor((Date.now() - began) / 1000)), hours = Math.floor(s / 3600);
      q('dp-clock').textContent = new Date().toLocaleTimeString(lang, { hour: '2-digit', minute: '2-digit' });
      q('dp-spent').textContent = (hours ? hours + ':' : '') + two(Math.floor(s / 60) % 60) + ':' + two(s % 60);
    };
    const fit = () => {
      for (const mini of root.querySelectorAll('.dp-mini')) {
        const canvas = mini.querySelector('.dp-canvas');
        if (canvas) canvas.style.transform = `scale(${Math.min(mini.clientWidth / canvas.dataset.w, mini.clientHeight / canvas.dataset.h)})`;
      }
    };
    const put = (mini, slide) => {
      if (!mini) return;
      if (typeof slide === 'string') mini.innerHTML = slide;
      else mini.replaceChildren(...(slide ? [slide] : []));
    };
    const timer = setInterval(tick, 1000);
    addEventListener('resize', fit);
    return {
      update(m) {
        began = m.began;
        q('dp-num').textContent = m.count;
        put(q('dp-now'), m.now);
        put(q('dp-next'), m.next);
        q('dp-end').hidden = Boolean(m.next);
        tick();
        fit();
      },
      fit,
      stop() { clearInterval(timer); removeEventListener('resize', fit); },
    };
  }

  function remote(boot) {
    const line = new MessageChannel(), view = boot.speaker(document.body, boot.lang);
    const look = document.head.appendChild(document.createElement('style'));
    document.title = boot.title;
    line.port1.onmessage = ({ data }) => {
      if (data.css === undefined) return view.update(data);
      look.textContent = data.css;
      view.fit();
    };
    document.addEventListener('keydown', (e) => {
      const act = (e.key === ' ' && e.target.closest('button')) ? null : boot.actOf(e, boot.base);
      if (!act || act === 'fullscreen') return;
      e.preventDefault();
      line.port1.postMessage(act);
    });
    document.addEventListener('click', (e) => {
      const act = e.target.closest('[data-go]')?.dataset.go;
      if (act) line.port1.postMessage(act);
    });
    opener.postMessage({ k: 'present', key: boot.key }, '*', [line.port2]);
  }

  function create(o) {
    const { h, button } = o, S = window.__slides, shown = new Map(), lang = globalThis.TP_I18N ? 'en-GB' : 'vi-VN';
    const shared = o.shared({ paintRuns: (el, runs) => o.paintRuns(el, D.baseRuns(runs)), task: null, painted: () => soon(), poll: o.poll, decision: (b, body) => o.decision?.(plain(b), body, true) });
    let box = null, stage, canvas, flow, bar, side = null, say, none, countEl, line, btn = {}, form = WIDE, scale = 1;
    let spans = [], order = [], anchor = null, at = 0, count = 0, began = 0, frame = null, idle = 0, wasFull = false, down = null, scrolled = 0;
    let codeUI = null, codeAsked = false, seen = null, sized = null, view = null, win = null, port = null, key = '', url = '', wait = 0, watch = 0, sentLook = '';
    const looks = new Map();

    function make({ b, num }) {
      const el = h('div', `dp-block dp-${b.type}`), n = { el };
      el.dataset.id = b.id;
      if (b.type === 'embed' || b.type === 'toc') {
        const body = h('div', 'dc-body', h('div', `ds-block dc-${b.type}`, el));
        if (b.type === 'toc') o.toc(body, goTo);
        else {
          const inner = h('div', 'dc-embed', body);
          if (b.block != null) shared.mount(inner, b);
          else if (o.member()) {
            inner.classList.add('pe-box');
            n.mount = () => { n.ready = o.embed(inner, b); };
          }
          else o.embed(inner, b);
        }
      } else shared.block(b, num, el, '');
      return n;
    }
    function sync() {
      const all = o.blocks(), items = compose(all), keep = new Set(items.map((x) => x.id)), toc = JSON.stringify(D.tocItems(all));
      for (const [id, n] of shown) if (!keep.has(id)) n.el.remove(), shown.delete(id);
      let cur = flow.firstChild;
      for (const it of items) {
        const mark = JSON.stringify([it.b, it.num, it.b.type === 'toc' ? toc : it.b.type === 'embed' && o.member()]);
        let n = shown.get(it.id);
        if (n?.mark !== mark) {
          const next = make(it);
          if (cur && cur === n?.el) cur = next.el;
          n?.el.replaceWith(next.el);
          shown.set(it.id, n = next);
        }
        Object.assign(n, { mark, fresh: it.fresh, title: it.b.type === 'heading' && it.b.level <= 2 ? D.runsText(it.b.runs) : '' });
        if (n.el === cur) cur = cur.nextSibling;
        else flow.insertBefore(n.el, cur);
      }
      colour();
    }
    async function colour() {
      const els = [...flow.querySelectorAll('.dc-code')];
      if (codeUI) return codeUI.sync(els, false);
      if (!els.length || codeAsked) return;
      codeAsked = true;
      try {
        await Promise.all(['text-marks@1.js', 'doc-code@1.js'].map(o.load));
        codeUI = window.DocCode.create({ h, button, toast: o.toast, load: o.load });
        if (box) colour(), soon();
      } catch (_) {
        codeAsked = false;
      }
    }

    function heads() {
      for (const table of flow.querySelectorAll('.dc-grid')) {
        const body = table.querySelector('tbody'), first = body?.firstChild, cols = Math.max(1, ...[...table.querySelectorAll('tr')].map((r) => r.children.length));
        table.style.fontSize = Math.max(MIN_CELL, Math.min(1, FULL_COLS / cols)) + 'em';
        if (table.querySelector('thead') || (body?.children.length || 0) < 2) continue;
        const thead = h('thead');
        thead.append(first);
        for (const th of first.children) th.setAttribute('scope', 'col');
        table.insertBefore(thead, body);
      }
    }
    function fit() {
      const wide = form.w - 2 * form.x, tall = form.tall * ROOM, put = (el, w, hh) => { if (w > 0 && hh > 0) el.style.width = Math.min(GROW, wide / w, tall / hh) * w + 'px'; };
      for (const img of flow.querySelectorAll('img')) put(img, img.naturalWidth, img.naturalHeight);
      for (const svg of flow.querySelectorAll('.dc-out svg')) put(svg, Number(svg.getAttribute('width')), Number(svg.getAttribute('height')));
      const maths = [...flow.querySelectorAll('.dc-out math')];
      for (const math of maths) math.style.fontSize = '';
      const sizes = maths.map((math) => Math.min(math.parentNode.clientWidth / math.scrollWidth, tall / math.getBoundingClientRect().height * scale));
      maths.forEach((math, i) => { if (sizes[i] < 1) math.style.fontSize = sizes[i] * 1.15 + 'em'; });
    }
    function breaks() {
      let any = false, carry = false;
      for (const { el, fresh } of [...order].map((id) => shown.get(id))) {
        const gone = Boolean(el.querySelector('.pe-box')?.hidden);
        el.classList.toggle('dp-gone', gone);
        carry ||= fresh;
        el.classList.toggle('dp-new', carry && any && !gone);
        if (!gone) any = true, carry = false;
      }
    }
    function layout() {
      frame = null;
      if (!box) return;
      const was = order;
      order = [...flow.children].map((el) => el.dataset.id);
      form = stage.clientWidth < stage.clientHeight ? UPRIGHT : WIDE;
      scale = Math.min(stage.clientWidth / form.w, stage.clientHeight / form.h) || 1;
      dress(canvas);
      canvas.style.transform = `translate(${(stage.clientWidth - form.w * scale) / 2}px,${(stage.clientHeight - form.h * scale) / 2}px) scale(${scale})`;
      breaks();
      heads();
      fit();
      const left = flow.getBoundingClientRect().left, column = (r) => Math.max(0, Math.floor((r.left - left) / scale / form.w + 0.1));
      spans = [];
      for (const id of order) {
        const rects = shown.get(id).el.getClientRects();
        if (rects.length) spans.push([id, column(rects[0]), column(rects[rects.length - 1])]);
      }
      count = spans.length ? Math.max(...spans.map((s) => s[2])) + 1 : 0;
      if (count) {
        at = placeOf(anchor, was, spans, at);
        if (!spans.some(([id]) => id === anchor?.id)) anchor = anchorAt(spans, at);
      }
      paint();
    }
    function dress(el) {
      Object.assign(el.dataset, { w: form.w, h: form.h });
      for (const [k, v] of Object.entries(form)) el.style.setProperty('--dp-' + k, v + 'px');
    }
    function soon() {
      if (!box || frame) return;
      const id = document.hidden ? setTimeout(layout) : requestAnimationFrame(layout), drop = document.hidden ? clearTimeout : cancelAnimationFrame;
      frame = () => { drop(id); frame = null; };
    }
    function settle() {
      if (frame) frame(), layout();
    }
    document.addEventListener('visibilitychange', () => { if (frame) frame(), soon(); });

    const titleNow = () => {
      const i = spans.findLastIndex(([id, first]) => first <= at && shown.get(id).title);
      return i < 0 ? '' : shown.get(spans[i][0]).title;
    };
    function paint() {
      flow.style.transform = `translateX(${-at * form.w}px)`;
      for (const [id, first, last] of spans) {
        const n = shown.get(id);
        n.el.inert = at < first || at > last;
        if (n.mount && first <= at + 1 && last >= at - 1) n.mount(), n.mount = null;
      }
      none.hidden = count > 0;
      countEl.textContent = count ? `${at + 1} / ${count}` : '0';
      line.style.width = (count ? (at + 1) / count * 100 : 0) + '%';
      for (const [b, off] of [[btn.prev, !count || at === 0], [btn.next, at >= count - 1]]) {
        if (off && b === document.activeElement) box.focus();
        b.disabled = off;
      }
      tell();
    }
    function go(i) {
      if (!count) return;
      at = Math.min(Math.max(i, 0), count - 1);
      anchor = anchorAt(spans, at);
      paint();
      say.textContent = [loc('Slide {0}', countEl.textContent), titleNow()].filter(Boolean).join(': ');
    }
    function goTo(id) {
      settle();
      const s = spans.find((x) => x[0] === id);
      if (s) go(s[1]);
      box.focus();
    }
    const move = (to) => () => { settle(); go(to()); };
    const ACTS = { next: move(() => at + 1), prev: move(() => at - 1), first: move(() => 0), last: move(() => count - 1), fullscreen, exit: close };

    function fullscreen() {
      const p = document.fullscreenElement ? document.exitFullscreen() : document.documentElement.requestFullscreen?.();
      p?.catch?.(() => {});
    }
    async function print() {
      for (const n of shown.values()) if (n.mount) n.mount(), n.mount = null;
      await Promise.race([Promise.all([...shown.values()].map((n) => n.ready)), new Promise((done) => setTimeout(done, PRINT_WAIT_MS))]);
      if (box) window.print();
    }

    function preview(i) {
      if (i >= count) return null;
      const end = spans.findLastIndex(([, first]) => first <= i), from = Math.max(0, spans.findLastIndex(([, first], k) => k <= end && (!k || spans[k - 1][2] < first)));
      const copy = h('div', 'dp-canvas'), inner = h('div', 'dp-flow', copy);
      dress(copy);
      copy.setAttribute('inert', '');
      for (const [id] of spans.slice(from, end + 1)) {
        const el = shown.get(id).el.cloneNode(true);
        for (const f of el.querySelectorAll('iframe')) f.replaceWith(h('div', 'pe-ph', null, loc('Trang nhúng')));
        for (const x of el.querySelectorAll(NOT_SHOWN)) x.remove();
        for (const x of el.querySelectorAll('.dc-cbx')) if (x.checked) x.setAttribute('checked', '');
        for (const x of el.querySelectorAll('[id]')) x.removeAttribute('id');
        el.removeAttribute('inert');
        inner.append(el);
      }
      inner.style.transform = `translateX(${-(i - spans[from][1]) * form.w}px)`;
      return copy;
    }
    function tell() {
      if (view) view.update({ began, count: countEl.textContent, next: preview(at + 1) });
      if (!port) return;
      port.postMessage({ began, count: countEl.textContent, now: preview(at)?.outerHTML || '', next: preview(at + 1)?.outerHTML || '' });
      const to = port;
      readLook().then((css) => {
        if (to !== port || !css || css === sentLook) return;
        port.postMessage({ css: sentLook = css });
      });
    }
    async function readText(href) {
      const r = await fetch(href);
      if (!r.ok) throw new Error(String(r.status));
      return r.text();
    }
    async function readLook() {
      const all = [...document.querySelectorAll('link[rel=stylesheet]')].map(({ href }) => {
        if (!looks.has(href)) looks.set(href, readText(href).catch(() => { looks.delete(href); return ''; }));
        return looks.get(href);
      });
      return (await Promise.all(all)).filter(Boolean).join('\n');
    }
    function speakerView(own) {
      const el = h('div', 'dp-view'), times = h('div', 'dp-times', el);
      for (const [cls, label] of [['dp-clock', loc('Giờ hiện tại')], ['dp-spent', loc('Thời gian đã trình chiếu')], ['dp-num', loc('Slide đang chiếu')]]) {
        const t = h('span', cls, times);
        t.setAttribute('role', 'group');
        t.setAttribute('aria-label', label);
        t.title = label;
      }
      if (own) {
        h('div', 'dp-label', el, loc('Slide đang chiếu'));
        h('div', 'dp-mini dp-now', el);
      }
      h('div', 'dp-label', el, loc('Slide tiếp theo'));
      h('p', 'dp-end', el, loc('Đây là slide cuối.'));
      h('div', 'dp-mini dp-next', el);
      if (own) {
        const acts = h('div', 'dp-acts', el);
        for (const [act, label] of [['prev', loc('Slide trước')], ['next', loc('Slide sau')], ['exit', loc('Thoát trình chiếu')]]) button('dc-tb', acts, label).dataset.go = act;
      }
      return el;
    }
    function openWindow() {
      key = [...crypto.getRandomValues(new Uint8Array(16))].map((n) => n.toString(16).padStart(2, '0')).join('');
      const boot = JSON.stringify({ key, lang, title: loc('Màn hình người nói') }).replace(/</g, '\\u003c');
      const code = `(${remote})({...${boot},base:${S._actionForKey},actOf:${actOf},speaker:${speaker}})`;
      const page = `<!doctype html><html lang="${lang.slice(0, 2)}"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title></title><body class="dp-own">${speakerView(true).outerHTML}<script>${code}</script>`;
      url = URL.createObjectURL(new Blob([page], { type: 'text/html;charset=utf-8' }));
      win = window.open(url, '_blank', 'popup,width=1000,height=720');
      if (!win) return openSide(true);
      wait = setTimeout(() => { if (!port) dropWindow(), openSide(true); }, ANSWER_MS);
      watch = setInterval(() => { if (win?.closed) closeSpeaker(); }, 1000);
    }
    function dropWindow() {
      clearTimeout(wait);
      clearInterval(watch);
      if (url) URL.revokeObjectURL(url);
      if (port) port.onmessage = null;
      win?.close();
      win = port = null;
      url = key = '';
    }
    function openSide(refused) {
      dropWindow();
      side = h('aside', 'dp-side');
      side.setAttribute('aria-label', loc('Màn hình người nói'));
      side.append(speakerView(false));
      if (refused) h('p', 'dp-note', side, loc('Trình duyệt không mở được cửa sổ riêng nên slide tiếp theo và đồng hồ hiện ở đây.')).setAttribute('role', 'status');
      stage.after(side);
      box.classList.add('dp-with-side');
      view = speaker(side, lang);
      btn.speaker.setAttribute('aria-pressed', 'true');
      layout();
    }
    function closeSpeaker() {
      dropWindow();
      view?.stop();
      side?.remove();
      view = side = null;
      box?.classList.remove('dp-with-side');
      btn.speaker?.setAttribute('aria-pressed', 'false');
      soon();
    }
    function toggleSpeaker() {
      if (win || side) return closeSpeaker();
      if (matchMedia('(pointer: coarse)').matches) return openSide(false);
      btn.speaker.setAttribute('aria-pressed', 'true');
      openWindow();
    }
    addEventListener('message', (e) => {
      if (!win || e.source !== win || e.data?.k !== 'present' || e.data.key !== key || !e.ports?.[0]) return;
      clearTimeout(wait);
      port = e.ports[0];
      sentLook = '';
      port.onmessage = ({ data }) => { if (REMOTE.includes(data)) ACTS[data](); };
      settle();
      tell();
    });

    function wake() {
      box.classList.remove('dp-idle');
      clearTimeout(idle);
      idle = setTimeout(() => box?.classList.add('dp-idle'), IDLE_MS);
    }
    addEventListener('keydown', (e) => {
      if (!box) return;
      e.stopPropagation();
      if ((e.ctrlKey || e.metaKey) && !e.altKey && String(e.key).toLowerCase() === 'p') return e.preventDefault(), print();
      const act = S._keyBlocked(e.key, e.target) ? null : actOf(e, S._actionForKey);
      if (!act) return;
      e.preventDefault();
      ACTS[act]();
    }, true);
    addEventListener('pagehide', () => dropWindow());

    function build() {
      box = h('div', 'dp', o.root);
      box.tabIndex = -1;
      box.setAttribute('role', 'dialog');
      box.setAttribute('aria-modal', 'true');
      box.setAttribute('aria-label', loc('Trình chiếu'));
      stage = h('div', 'dp-stage', box);
      canvas = h('div', 'dp-canvas', stage);
      flow = h('div', 'dp-flow', canvas);
      none = h('p', 'dp-none', stage, loc('Tài liệu chưa có nội dung để trình chiếu.'));
      say = h('div', 'dp-say', box);
      say.setAttribute('role', 'status');
      line = h('div', '', h('div', 'dp-line', box));
      line.parentNode.setAttribute('aria-hidden', 'true');
      bar = h('div', 'dp-bar', box);
      bar.setAttribute('role', 'toolbar');
      bar.setAttribute('aria-label', loc('Điều khiển trình chiếu'));
      const add = (name, text, label, fn) => {
        btn[name] = button('dc-tb', bar, text, label);
        btn[name].addEventListener('click', (e) => { fn(); if (e.detail) box?.focus(); });
      };
      add('prev', '‹', loc('Slide trước'), ACTS.prev);
      countEl = h('span', 'dp-count', bar);
      add('next', '›', loc('Slide sau'), ACTS.next);
      if (document.fullscreenEnabled) add('full', '', loc('Toàn màn hình (F)'), fullscreen), window.Live.icon(btn.full, 'full');
      add('speaker', loc('Người nói'), loc('Màn hình người nói'), toggleSpeaker);
      btn.speaker.setAttribute('aria-pressed', 'false');
      add('print', loc('In'), loc('In các slide'), print);
      add('exit', loc('Thoát'), loc('Thoát trình chiếu'), close);
      stage.addEventListener('pointerdown', (e) => { down = e.isPrimary && e.button === 0 && !e.target.closest('a,button,input,label,iframe') ? { x: e.clientX, y: e.clientY } : null; });
      stage.addEventListener('pointercancel', () => { down = null; });
      stage.addEventListener('pointerup', (e) => {
        if (!down || !e.isPrimary) return;
        const dx = e.clientX - down.x, dy = e.clientY - down.y, r = stage.getBoundingClientRect(), swipe = e.pointerType === 'mouse' ? 0 : S._swipeStep(dx, dy);
        down = null;
        if (swipe) ACTS[swipe > 0 ? 'next' : 'prev']();
        else if (Math.hypot(dx, dy) < TAP) ACTS[e.clientX - r.left < r.width / 2 ? 'prev' : 'next']();
      });
      for (const type of ['pointermove', 'pointerdown', 'focusin']) box.addEventListener(type, wake);
      flow.addEventListener('load', soon, true);
      seen = new MutationObserver(soon);
      seen.observe(flow, { childList: true, subtree: true, characterData: true, attributes: true, attributeFilter: ['hidden'] });
      sized = new ResizeObserver(soon);
      sized.observe(stage);
    }
    function open() {
      if (box) return;
      scrolled = globalThis.scrollY || 0;
      build();
      box.focus();
      o.root.classList.add('dp-on');
      began = Date.now();
      sync();
      anchor = null;
      layout();
      go(0);
      wake();
      wasFull = Boolean(document.fullscreenElement);
      if (!wasFull) fullscreen();
      tellApp(true);
    }
    function tellApp(on) {
      if (window.parent && window.parent !== window) window.parent.postMessage({ k: 'presenting', on }, '*');
    }
    function close() {
      if (!box) return;
      closeSpeaker();
      seen.disconnect();
      sized.disconnect();
      clearTimeout(idle);
      frame?.();
      if (document.fullscreenElement && !wasFull) fullscreen();
      box.remove();
      box = null;
      btn = {};
      shown.clear();
      shared.clear();
      shared.refetch();
      spans = order = [];
      codeUI?.sync([], false);
      o.root.classList.remove('dp-on');
      scrollTo(0, scrolled);
      o.closed();
      tellApp(false);
    }
    readLook();
    return { open, close, changed() { if (box) sync(), soon(); } };
  }

  window.DocPresent = { create, compose, anchorAt, placeOf, plain };
})();
