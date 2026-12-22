(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  if (window.AIBridge || typeof parent === 'undefined' || parent === self) return;
  const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);
  const wait = new Map(), subs = new Set();
  let on = false, n = 0;
  addEventListener('message', (e) => {
    if (e.source !== parent || !isObj(e.data)) return;
    const d = e.data;
    if (d.k === 'ai-ready') {
      on = d.on === true;
      for (const fn of subs) fn(on);
      return;
    }
    const w = typeof d.rid === 'string' ? wait.get(d.rid) : null;
    if (!w) return;
    if (d.k === 'ai-chunk') w.onText?.(String(d.text ?? ''));
    else if (d.k === 'ai-done') {
      wait.delete(d.rid);
      w.ok(String(d.text ?? ''));
    } else if (d.k === 'ai-error') {
      wait.delete(d.rid);
      w.fail(new Error(String(d.message || loc('Trợ lý AI đang lỗi, hãy thử lại.'))));
    }
  });
  const stripFence = (text) => {
    const t = String(text).trim();
    const m = /^```[A-Za-z0-9_-]*[ \t]*\n([\s\S]*?)\n?```$/.exec(t);
    return (m ? m[1] : t).trim();
  };
  window.AIBridge = {
    get on() { return on; },
    onChange(fn) {
      subs.add(fn);
      fn(on);
      return () => subs.delete(fn);
    },
    ask(task, input, { lang = '', onText } = {}) {
      return new Promise((ok, fail) => {
        const rid = 'r' + (++n);
        wait.set(rid, { ok, fail, onText });
        parent.postMessage({ k: 'ai-open', rid, task, input: String(input), lang }, '*');
      });
    },
    thread(text) {
      if (on && window.AIBridge.isAsk(text)) window.AIBridge.ask('ask', String(text)).catch(() => {});
    },
    isAsk: (text) => /^\s*@ai\s+\S/i.test(String(text)),
    stripFence,
    NO_KEY: loc('Bạn chưa thêm khoá AI nên AI không trả lời. Vào Cài đặt › Trợ lý AI để thêm khoá của bạn.'),
  };
  parent.postMessage({ k: 'ai-hello' }, '*');
})();
