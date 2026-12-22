// Artifold Slides runtime: <main class="deck"> with one <section> per slide, 1920×1080 scaled to fit.
(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const W = 1920, H = 1080, SWIPE = 50;

  // 1-based slide number from "#n", clamped to 1..count; anything else is slide 1.
  function slideFromHash(hash, count) {
    const n = /^#(\d+)$/.test(hash) ? Number(hash.slice(1)) : 1;
    return Math.min(Math.max(n, 1), Math.max(count, 1));
  }

  function actionForKey(e) {
    if (e.ctrlKey || e.metaKey || e.altKey) return null;
    switch (e.key) {
      case 'ArrowRight': case 'PageDown': return 'next';
      case 'ArrowLeft': case 'PageUp': return 'prev';
      case ' ': return e.shiftKey ? 'prev' : 'next';
      case 'Home': return 'first';
      case 'End': return 'last';
      case 'f': case 'F': return 'fullscreen';
      default: return null;
    }
  }

  // Horizontal swipe of at least SWIPE px: left goes forward.
  function swipeStep(dx, dy) {
    if (Math.abs(dx) < SWIPE || Math.abs(dx) <= Math.abs(dy)) return 0;
    return dx < 0 ? 1 : -1;
  }

  const FIELD = 'input,textarea,select,[contenteditable]:not([contenteditable="false"])';

  // Fields take every key; links and buttons only keep their own activation keys.
  function keyBlocked(key, target) {
    if (target?.closest?.(FIELD)) return true;
    return Boolean(target?.closest?.('a,button,summary')) && (key === ' ' || key === 'Enter');
  }

  function init() {
    const deck = document.querySelector('main.deck');
    const slides = deck ? [...deck.children].filter((el) => el.tagName === 'SECTION') : [];
    if (!slides.length) return;

    deck.classList.add('slides-on');
    if (!deck.hasAttribute('aria-label')) deck.setAttribute('aria-label', loc('Trình chiếu'));
    const counter = document.createElement('div');
    counter.className = 'slides-counter';
    counter.setAttribute('aria-live', 'polite');
    deck.append(counter);

    let cur = 0;
    function go(i) {
      cur = Math.min(Math.max(i, 0), slides.length - 1);
      slides.forEach((s, k) => s.classList.toggle('slides-current', k === cur));
      counter.textContent = `${cur + 1} / ${slides.length}`;
      // Opaque-origin sandbox may reject replaceState; navigation must keep working.
      try { history.replaceState(null, '', '#' + (cur + 1)); } catch (_) {}
    }

    function fit() {
      deck.style.setProperty('--slides-scale', Math.min(deck.clientWidth / W, deck.clientHeight / H));
    }

    function toggleFullscreen() {
      const p = document.fullscreenElement ? document.exitFullscreen() : deck.requestFullscreen?.();
      // Rejected when the embedding frame lacks allow="fullscreen".
      p?.catch?.(() => {});
    }

    const act = {
      next: () => go(cur + 1), prev: () => go(cur - 1),
      first: () => go(0), last: () => go(slides.length - 1), fullscreen: toggleFullscreen,
    };

    const interactive = 'a,button,input,select,textarea,label,summary,video,audio,iframe,[contenteditable]';
    document.addEventListener('keydown', (e) => {
      if (e.defaultPrevented || keyBlocked(e.key, e.target)) return;
      const a = actionForKey(e);
      if (!a) return;
      e.preventDefault();
      act[a]();
    });
    deck.addEventListener('click', (e) => {
      if (e.target.closest(interactive) || e.target === counter || getSelection().toString()) return;
      const r = deck.getBoundingClientRect();
      go(cur + (e.clientX - r.left < r.width / 2 ? -1 : 1));
    });
    let t0 = null;
    deck.addEventListener('touchstart', (e) => { t0 = e.touches.length === 1 ? e.touches[0] : null; }, { passive: true });
    deck.addEventListener('touchend', (e) => {
      if (!t0) return;
      const t = e.changedTouches[0], step = swipeStep(t.clientX - t0.clientX, t.clientY - t0.clientY);
      t0 = null;
      if (step) go(cur + step);
    }, { passive: true });
    addEventListener('hashchange', () => go(slideFromHash(location.hash, slides.length) - 1));
    addEventListener('resize', fit);
    document.addEventListener('fullscreenchange', fit);

    fit();
    go(slideFromHash(location.hash, slides.length) - 1);
  }

  window.__slides = { _slideFromHash: slideFromHash, _actionForKey: actionForKey, _swipeStep: swipeStep, _keyBlocked: keyBlocked };
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', init);
  else init();
})();
