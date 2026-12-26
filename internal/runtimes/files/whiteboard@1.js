// Artifold Whiteboard runtime: renders the page's live board in <div id="board"> and keeps it in sync via <base>/_live/.
(() => {
  const SELF = document.currentScript?.src || document.querySelector?.('script[src*="whiteboard@1.js"]')?.src || '';
  const plugins = [];
  window.__wbCore = { SELF, board: [], plugins };
  window.Whiteboard = { register: (fn) => plugins.push(fn) };
  if (typeof parent !== 'undefined' && parent !== self && typeof addEventListener === 'function') {
    addEventListener('keydown', (e) => {
      if (e.defaultPrevented || !(e.metaKey || e.ctrlKey) || e.altKey || e.shiftKey || String(e.key).toLowerCase() !== 'k') return;
      e.preventDefault();
      parent.postMessage({ k: 'quick-open' }, '*');
    });
  }
  const dir = /^(.*\/)whiteboard@1\.js(?:[?#].*)?$/.exec(SELF)?.[1];
  if (!dir) return;
  const at = document.currentScript?.src ? document.currentScript : document.querySelector('script[src*="whiteboard@1.js"]');
  if (typeof parent !== 'undefined' && parent !== self) {
    const ai = document.createElement('script');
    ai.src = dir + 'ai-bridge@1.js';
    const swap = document.createElement('script');
    swap.src = dir + 'theme-swap@1.js';
    const unsent = document.createElement('script');
    unsent.src = dir + 'unsent@1.js';
    const remind = document.createElement('script');
    remind.src = dir + 'remind@1.js';
    document.head.append(ai, swap, unsent, remind);
  }
  at.after(...['model', 'geometry', 'draw', 'board', 'ui', 'gestures', 'live'].map((part) => {
    const js = document.createElement('script');
    js.async = false;
    js.src = dir + `whiteboard-core-${part}@1.js`;
    return js;
  }));
})();
