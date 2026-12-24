(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const NS = 'http://www.w3.org/1998/Math/MathML';
  const MAX_SOURCE = 4000, MAX_NODES = 5000, MAX_DEPTH = 150;
  const TAGS = new Set(['math', 'mrow', 'mi', 'mo', 'mn', 'mtext', 'ms', 'mspace', 'msup', 'msub', 'msubsup', 'mover', 'munder', 'munderover', 'mfrac', 'msqrt', 'mroot',
    'mtable', 'mtr', 'mtd', 'mstyle', 'mpadded', 'mphantom', 'menclose']);
  const ATTRS = new Set(['accent', 'accentunder', 'columnalign', 'columnlines', 'rowlines', 'columnspacing', 'rowspacing', 'displaystyle', 'scriptlevel', 'fence', 'separator',
    'stretchy', 'symmetric', 'form', 'lspace', 'rspace', 'linethickness', 'mathvariant', 'mathcolor', 'mathbackground', 'mathsize', 'height', 'depth', 'width', 'voffset',
    'maxsize', 'minsize', 'notation', 'display', 'movablelimits', 'largeop']);
  const VALUE = /^[\w#%.+\- ]{0,200}$/;
  const DEFINES = /(?<!\\)(?:\\\\)*\\(?:(?:[gex]?def|let|futurelet|(?:re)?newcommand|providecommand|global|long)(?![A-Za-z@])|[A-Za-z]*@)/;
  const LATIN = /[\u00c0-\u00d6\u00d8-\u00f6\u00f8-\u024f\u1e00-\u1eff]/g, HELD = /[\u{F0000}-\u{F1EFF}]/gu;
  const hold = (s) => s.normalize('NFC').replace(LATIN, (c) => String.fromCodePoint(0xF0000 + c.charCodeAt(0)));
  const free = (s) => s.replace(HELD, (c) => String.fromCodePoint(c.codePointAt(0) - 0xF0000));
  const LETTERS = {
    'double-struck': [0x1D538, 0x1D552, { C: 'ℂ', H: 'ℍ', N: 'ℕ', P: 'ℙ', Q: 'ℚ', R: 'ℝ', Z: 'ℤ' }],
    script: [0x1D49C, 0x1D4B6, { B: 'ℬ', E: 'ℰ', F: 'ℱ', H: 'ℋ', I: 'ℐ', L: 'ℒ', M: 'ℳ', R: 'ℛ', e: 'ℯ', g: 'ℊ', o: 'ℴ' }],
    fraktur: [0x1D504, 0x1D51E, { C: 'ℭ', H: 'ℌ', I: 'ℑ', R: 'ℜ', Z: 'ℨ' }],
  };
  function lettered(text, variant) {
    const set = LETTERS[variant];
    if (!set) return text;
    return text.replace(/[A-Za-z]/g, (c) => set[2][c] || String.fromCodePoint(c <= 'Z' ? set[0] + c.charCodeAt(0) - 65 : set[1] + c.charCodeAt(0) - 97));
  }

  function builder() {
    let left = MAX_NODES, broken = false;
    const kids = (n) => (Array.isArray(n.children) ? n.children : []);
    function add(parent, n, depth, variant) {
      if (--left < 0 || depth > MAX_DEPTH) throw new Error(loc('Công thức quá lớn để hiển thị.'));
      if (typeof n.text === 'string') return void parent.append(document.createTextNode(lettered(free(n.text), variant)));
      if (typeof n.character === 'string') return void parent.append(document.createTextNode(n.character));
      if (n.type === 'annotation') return;
      if (n.type === 'semantics') return void kids(n).forEach((k) => add(parent, k, depth + 1, variant));
      const spacer = typeof n.width === 'number' && !n.type, el = document.createElementNS(NS, spacer ? 'mspace' : TAGS.has(n.type) ? n.type : 'mrow');
      if (n.attributes?.linebreak === 'newline') broken = true;
      const attrs = spacer ? { width: n.width.toFixed(4) + 'em' } : n.attributes || {};
      for (const [k, v] of Object.entries(attrs)) if (ATTRS.has(k) && VALUE.test(String(v))) el.setAttribute(k, v);
      parent.append(el);
      for (const k of kids(n)) add(el, k, depth + 1, attrs.mathvariant || variant);
      if (n.type === 'mtable') alignCells(el, String(attrs.columnalign || '').split(/\s+/));
    }
    return { add, used: () => MAX_NODES - left, dropsBreak: () => broken };
  }
  function alignCells(table, sides) {
    for (const row of table.children) [...row.children].forEach((cell, i) => {
      if (sides[i] === 'left' || sides[i] === 'right') cell.setAttribute('class', 'dm-' + sides[i]);
    });
  }

  function treeOf(source) {
    const root = window.katex.__renderToDomTree(hold(source), { output: 'mathml', displayMode: true, throwOnError: true, trust: false, strict: 'ignore', maxSize: 20, maxExpand: 2000 });
    const find = (n) => (n.type === 'math' ? n : (n.children || []).map(find).find(Boolean));
    const math = find(root);
    if (!math) throw new Error(loc('Công thức có lỗi.'));
    return math;
  }
  function problem(err) {
    if (!(err instanceof window.katex.ParseError)) return err instanceof RangeError ? loc('Công thức quá lớn để hiển thị.') : String(err?.message || err);
    return loc('Công thức có lỗi: {0}', free(String(err.rawMessage || err.message)));
  }

  function draw(source) {
    if (!source.trim()) return { error: loc('Gõ công thức LaTeX, ví dụ \\frac{a}{b}.') };
    if (source.length > MAX_SOURCE) return { error: loc('Công thức quá dài: tối đa {0} ký tự.', MAX_SOURCE) };
    if (DEFINES.test(source)) return { error: loc('Công thức không nhận lệnh tự định nghĩa như \\def hoặc \\newcommand.') };
    try {
      const holder = document.createElementNS(NS, 'mrow'), { add, used, dropsBreak } = builder();
      add(holder, treeOf(source), 0, '');
      const node = holder.firstChild;
      node.setAttribute('aria-label', loc('Công thức: {0}', source.trim().slice(0, 500)));
      return { node, size: used(), note: dropsBreak() ? loc('Dấu \\\\ chỉ xuống dòng khi nằm trong \\begin{aligned} … \\end{aligned}.') : '' };
    } catch (err) {
      return { error: problem(err) };
    }
  }

  window.DocMath = { draw };
})();
