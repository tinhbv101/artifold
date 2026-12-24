(() => {
  const on = Boolean(globalThis.CSS?.highlights && globalThis.Highlight && globalThis.StaticRange);
  const owned = new Map();

  function read(root) {
    const parts = [];
    let text = '';
    const walk = (n) => {
      if (n.nodeType === 3) {
        if (n.nodeValue) parts.push({ node: n, from: text.length, to: text.length + n.nodeValue.length }), text += n.nodeValue;
        return;
      }
      if (n.nodeType !== 1) return;
      const tag = String(n.nodeName).toUpperCase();
      if (tag === 'SCRIPT' || tag === 'STYLE' || n.getAttribute('data-skip') !== null) return;
      if (tag === 'BR') return void (text += '\n');
      if ((tag === 'DIV' || tag === 'P') && text && !text.endsWith('\n')) text += '\n';
      for (const c of n.childNodes) walk(c);
    };
    for (const c of root.childNodes) walk(c);
    function at(offset, end) {
      let lo = 0, hi = parts.length;
      while (lo < hi) {
        const mid = (lo + hi) >> 1;
        if (end ? parts[mid].to < offset : parts[mid].to <= offset) lo = mid + 1;
        else hi = mid;
      }
      const p = parts[lo] || (end ? parts.at(-1) : null);
      return p ? [p.node, Math.min(Math.max(offset, p.from), p.to) - p.from] : null;
    }
    return { text, at };
  }

  function drop(name, ranges) {
    const mark = CSS.highlights.get(name);
    if (mark) for (const r of ranges) mark.delete(r);
  }
  function set(root, name, spans, map = read(root)) {
    if (!on) return;
    const mine = owned.get(root) || new Map();
    drop(name, mine.get(name) || []);
    const ranges = [];
    for (const [start, end] of spans) {
      const a = map.at(start), b = map.at(end, true);
      if (end > start && a && b) ranges.push(new StaticRange({ startContainer: a[0], startOffset: a[1], endContainer: b[0], endOffset: b[1] }));
    }
    mine.set(name, ranges);
    owned.set(root, mine);
    if (ranges.length && !CSS.highlights.has(name)) CSS.highlights.set(name, new Highlight());
    for (const r of ranges) CSS.highlights.get(name).add(r);
  }
  function clear(root, name) {
    const mine = owned.get(root);
    if (!mine) return;
    for (const [k, ranges] of [...mine]) if (!name || k === name) drop(k, ranges), mine.delete(k);
    if (!mine.size) owned.delete(root);
  }
  function prune() {
    for (const root of [...owned.keys()]) if (!root.isConnected) clear(root);
  }

  window.TextMarks = { on, read, set, clear, prune };
})();
