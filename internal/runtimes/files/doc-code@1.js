(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const D = window.DocEdit;
  const LANGS = [['', loc('Chữ thường')], ['mermaid', loc('Sơ đồ (Mermaid)')], ['math', loc('Công thức (LaTeX)')], ['bash', 'Bash'], ['c', 'C'], ['cpp', 'C++'], ['csharp', 'C#'],
    ['css', 'CSS'], ['go', 'Go'], ['html', 'HTML, XML'], ['java', 'Java'], ['javascript', 'JavaScript'], ['json', 'JSON'], ['kotlin', 'Kotlin'], ['php', 'PHP'],
    ['python', 'Python'], ['ruby', 'Ruby'], ['rust', 'Rust'], ['sql', 'SQL'], ['swift', 'Swift'], ['typescript', 'TypeScript'], ['yaml', 'YAML']];
  const ALIAS = { sh: 'bash', shell: 'bash', zsh: 'bash', console: 'bash', 'c++': 'cpp', cc: 'cpp', h: 'c', cs: 'csharp', 'c#': 'csharp', golang: 'go', xml: 'html', svg: 'html', js: 'javascript',
    jsx: 'javascript', mjs: 'javascript', ts: 'typescript', tsx: 'typescript', kt: 'kotlin', py: 'python', rb: 'ruby', rs: 'rust', yml: 'yaml', jsonc: 'json' };
  const NAMES = new Map(LANGS), KINDS = ['comment', 'string', 'number', 'keyword', 'name'];
  const DRAWN = new Set(['mermaid', 'math']);
  const MAX_COLOURED = 20000, MAX_PAGE_COLOURED = 200000, MAX_DRAWN = 200, MAX_PAGE_NODES = 40000, SLICE_MS = 40, TYPING_MS = 300, COPIED_MS = 2000;
  const langOf = (lang) => (Object.hasOwn(ALIAS, lang) ? ALIAS[lang] : lang);

  const LINE = '//[^\\n]*', BLOCK = '/\\*[^]*?(?:\\*/|$)', HASH = '#[^\\n]*', DQ = '"(?:\\\\[^]|[^"\\\\\\n])*"?', SQ = "'(?:\\\\[^]|[^'\\\\\\n])*'?", BT = '`(?:\\\\[^]|[^`\\\\])*`?';
  const CHAR = "'(?:\\\\[^\\n']{1,10}|[^'\\\\\\n])'", TRIPLE = '"""[^]*?(?:"""|$)', TRIPLE1 = "'''[^]*?(?:'''|$)";
  const NUMBER = '(?:0[xXbBoO][\\da-fA-F_]+|\\d[\\d_]*(?:\\.\\d[\\d_]*)?(?:[eE][+-]?\\d+)?)[A-Za-z]{0,3}';
  const JS = 'async await break case catch class const continue debugger default delete do else export extends false finally for from function get if import in instanceof let new null of return set static super switch this throw true try typeof undefined var void while with yield';
  const C = 'auto break case char const continue default do double else enum extern float for goto if inline int long NULL register return short signed sizeof static struct switch typedef union unsigned void volatile while';
  const RULES = {
    bash: { comment: ['(?<![^\\s;])#[^\\n]*'], string: [DQ, "'[^']*'?"], name: ['\\$\\{?[\\w@#?*!-]+\\}?'], words: 'case do done elif else esac exit export fi for function if in local read return select set shift source then trap until while' },
    c: { comment: [LINE, BLOCK], string: [DQ, CHAR], name: ['#[ \\t]*[a-z]+'], words: C },
    cpp: { comment: [LINE, BLOCK], string: [DQ, CHAR], name: ['#[ \\t]*[a-z]+'], words: C + ' bool catch class constexpr delete explicit false final friend mutable namespace new noexcept nullptr operator override private protected public template this throw true try typename using virtual' },
    csharp: { comment: [LINE, BLOCK], string: [DQ, CHAR], words: 'abstract as async await base bool break byte case catch char class const continue decimal default delegate do double else enum event false finally float for foreach get if in int interface internal is long namespace new null object out override private protected public readonly record ref return sealed set short static string struct switch this throw true try typeof uint using var virtual void while yield' },
    css: { comment: [BLOCK], string: [DQ, SQ], keyword: ['@[\\w-]+', '![a-z]+'], name: ['--[\\w-]+', '[a-z-]+(?=:)'], number: ['#[\\da-fA-F]{3,8}(?![\\w-])', '-?\\d+(?:\\.\\d+)?(?:%|[a-z]{1,4})?'], word: '[A-Za-z_-][\\w-]*', words: '' },
    go: { comment: [LINE, BLOCK], string: [DQ, '`[^`]*`?', CHAR], words: 'any bool break byte case chan const continue default defer else error fallthrough false float32 float64 for func go goto if import int int32 int64 interface map nil package range return rune select string struct switch true type uint32 uint64 var' },
    html: { comment: ['<!--[^]*?(?:-->|$)'], string: ['(?<==)"[^"]*"?', "(?<==)'[^']*'?"], keyword: ['</?[A-Za-z][\\w:-]*', '/?>'], name: ['(?<![\\w:.-])[A-Za-z_:][\\w:.-]*(?==)', '&#?\\w{1,30};'], number: [], word: '[\\w-]+', words: '' },
    java: { comment: [LINE, BLOCK], string: [TRIPLE, DQ, CHAR], name: ['@\\w+'], words: 'abstract boolean break byte case catch char class const continue default do double else enum extends false final finally float for if implements import instanceof int interface long new null package private protected public record return sealed short static super switch synchronized this throw throws true try var void volatile while' },
    javascript: { comment: [LINE, BLOCK], string: [DQ, SQ, BT], words: JS },
    json: { comment: [LINE, BLOCK], name: ['"(?:\\\\[^]|[^"\\\\\\n])*"(?=[ \\t]{0,20}:)'], string: [DQ], words: 'true false null' },
    kotlin: { comment: [LINE, BLOCK], string: [TRIPLE, DQ, CHAR], name: ['@\\w+'], words: 'as break by class companion continue data do else enum false for fun if import in interface internal is lateinit null object open out override package private protected public return sealed super suspend this throw true try typealias val var when while' },
    mermaid: { comment: ['%%[^\\n]*'], string: ['"[^"\\n]*"?'], number: [], words: 'activate actor alt and autonumber class classDiagram deactivate direction else end erDiagram flowchart graph loop note opt over par participant rect sequenceDiagram subgraph BT LR RL TB TD Note' },
    php: { comment: [LINE, HASH, BLOCK], string: [DQ, SQ], name: ['\\$\\w+'], keyword: ['<\\?(?:php|=)?', '\\?>'], words: 'abstract array as break case catch class const continue declare default do echo else elseif enum extends false final finally fn for foreach function if implements include interface match namespace new null private protected public readonly require return static switch this throw trait true try use var while' },
    python: { comment: [HASH], string: ['[rbfuRBFU]{0,2}' + TRIPLE, '[rbfuRBFU]{0,2}' + TRIPLE1, '[rbfuRBFU]{0,2}' + DQ, '[rbfuRBFU]{0,2}' + SQ], name: ['@[\\w.]+'], words: 'and as assert async await break case class continue def del elif else except False finally for from global if import in is lambda match None nonlocal not or pass raise return self True try while with yield' },
    ruby: { comment: [HASH], string: [DQ, SQ], name: ['(?<!:):\\w+', '@{1,2}\\w+'], words: 'alias and begin break case class def do else elsif end ensure false for if in module next nil not or raise redo require rescue return self super then true unless until when while yield' },
    rust: { comment: [LINE, BLOCK], string: [DQ, CHAR], name: ['#!?\\[[^\\]\\n]*\\]?', "'[a-z_]+(?![a-z_'])"], words: 'as async await bool break const continue crate dyn else enum extern f32 f64 false fn for i32 i64 if impl in let loop match mod move mut pub ref return self Self static str String struct super trait true type u8 u32 u64 unsafe use usize where while' },
    sql: { comment: ['--[^\\n]*', BLOCK], string: ["'(?:''|[^'])*'?"], fold: true, words: 'add all alter and any as asc begin between by case cascade check column commit constraint create cross current default delete desc distinct drop else end exists false foreign from full function grant group having if in index inner insert into is join key left like limit not null offset on or order outer partition primary references returning right rollback select set table then true truncate union unique update using values view when where window with' },
    swift: { comment: [LINE, BLOCK], string: [TRIPLE, DQ], name: ['[@#]\\w+'], words: 'as associatedtype async await break case catch class continue default defer do else enum extension false fileprivate final for func guard if import in init inout internal is let nil open override private protocol public repeat return self Self static struct super switch throw throws true try var weak where while' },
    typescript: { comment: [LINE, BLOCK], string: [DQ, SQ, BT], name: ['@\\w+'], words: JS + ' abstract any as asserts boolean declare enum implements infer interface is keyof namespace never number object private protected public readonly satisfies string symbol type unknown' },
    yaml: { comment: ['(?<!\\S)#[^\\n]*'], string: [DQ, "'(?:''|[^'\\n])*'?"], name: ['(?<!\\S)[\\w./-]+(?=:(?:\\s|$))', '[&*!][\\w-]+'], word: '[\\w-]+', words: 'true false null yes no on off' },
  };
  const compiled = new Map();
  function rulesOf(lang) {
    if (!Object.hasOwn(RULES, lang)) return null;
    if (!compiled.has(lang)) {
      const r = RULES[lang], group = (name, list) => (list?.length ? [`(?<${name}>${list.join('|')})`] : []);
      const source = [...['comment', 'name', 'string', 'keyword'].flatMap((k) => group(k, r[k])), `(?<word>${r.word || '[\\p{L}_$][\\p{L}\\p{N}_$]*'})`, ...group('number', r.number || [NUMBER])].join('|');
      const numbers = r.word ? new RegExp(`^${NUMBER}$`) : null;
      compiled.set(lang, { re: new RegExp(source, 'gu'), words: new Set(r.words.split(' ')), fold: r.fold, numbers });
    }
    return compiled.get(lang);
  }

  function tokens(code, lang) {
    const r = rulesOf(langOf(lang)), out = [];
    if (!r || code.length > MAX_COLOURED) return out;
    for (const m of code.matchAll(r.re)) {
      const g = m.groups, end = m.index + m[0].length;
      if (g.word === undefined) out.push([KINDS.find((k) => g[k] !== undefined), m.index, end]);
      else if (r.words.has(r.fold ? g.word.toLowerCase() : g.word)) out.push(['keyword', m.index, end]);
      else if (r.numbers?.test(g.word)) out.push(['number', m.index, end]);
      else if (code[end] === '(') out.push(['name', m.index, end]);
    }
    return out;
  }

  const DRAWERS = {
    mermaid: { files: ['whiteboard-core-model@1.js', 'whiteboard-core-geometry@1.js', 'whiteboard-diagram-parse@1.js', 'whiteboard-mermaid@1.js', 'doc-diagram@1.js'], ui: () => window.DocDiagram,
      before() { window.Whiteboard ??= { register() {} }; window.__wbCore ??= {}; } },
    math: { files: ['katex@0.19.1.min.js', 'doc-math@1.js'], ui: () => window.DocMath, before() {} },
  };

  function create(o) {
    const { h, button } = o, views = new Map(), ready = new Map(), queue = new Set(), opened = new Map();
    let running = 0, coloured = 0;

    function drawer(lang) {
      if (!ready.has(lang)) {
        const d = DRAWERS[lang];
        d.before();
        ready.set(lang, { state: 'loading' });
        d.files.reduce((p, f) => p.then(() => o.load(f)), Promise.resolve()).then(() => 'ok', () => 'failed').then((state) => {
          ready.set(lang, { state });
          for (const v of views.values()) if (v.lang === lang) queue.add(v);
          pump();
        });
      }
      return ready.get(lang).state;
    }
    const sourceOf = (v) => D.runsText(D.baseRuns(D.domToRuns(v.tx)));

    function colour(v) {
      const M = window.TextMarks;
      if (!M?.on) return;
      const map = M.read(v.tx), size = map.text.length, was = v.mark, now = v.mark = { text: map.text, lang: v.lang, first: v.tx.firstChild, last: v.tx.lastChild };
      if (was && Object.keys(now).every((k) => was[k] === now[k])) return;
      coloured += size - (v.size || 0);
      v.size = size;
      const list = coloured > MAX_PAGE_COLOURED ? [] : tokens(map.text, v.lang);
      for (const k of KINDS) M.set(v.tx, 'dc-' + k, list.filter((t) => t[0] === k).map((t) => [t[1], t[2]]), map);
    }

    function outcome(v) {
      const state = drawer(v.lang), source = sourceOf(v);
      if (state === 'loading' || v.done === source) return null;
      if (state === 'failed') return { source, error: loc('Không tải được phần vẽ. Hãy tải lại trang.') };
      const others = [...views.values()].filter((x) => x !== v && x.drawn), room = MAX_PAGE_NODES - others.reduce((n, x) => n + x.drawn, 0);
      const full = { source, error: loc('Trang có quá nhiều sơ đồ và công thức nên khối này chỉ hiện mã nguồn.') };
      if (others.length >= MAX_DRAWN || room <= 0) return full;
      const r = DRAWERS[v.lang].ui().draw(source);
      return r.size > room ? full : { ...r, source };
    }
    function paint(v) {
      if (!DRAWN.has(v.lang)) return;
      const r = outcome(v);
      if (!r) return;
      v.done = r.source;
      v.drawn = r.node ? r.size : 0;
      v.out.replaceChildren(...(r.node ? [r.node] : []));
      if (r.error || r.note) h('p', 'dc-drawnote', v.out, r.error || r.note).setAttribute('role', 'status');
      v.el.classList.toggle('dc-drawbad', !r.node);
      showSource(v);
    }
    function pump() {
      clearTimeout(running);
      running = 0;
      const until = performance.now() + SLICE_MS;
      for (const v of queue) {
        if (performance.now() > until) return void (running = setTimeout(pump, 0));
        queue.delete(v);
        if (v.el.isConnected) paint(v);
      }
    }

    function showSource(v) {
      const shown = !DRAWN.has(v.lang) || !v.drawn || v.open || v.tx.contains(document.activeElement);
      v.el.classList.toggle('dc-nosource', !shown);
      if (!v.srcBtn) return;
      v.srcBtn.hidden = !v.drawn;
      v.srcBtn.setAttribute('aria-expanded', String(shown));
    }

    async function copy(v) {
      const text = sourceOf(v);
      try {
        await navigator.clipboard.writeText(text);
      } catch (_) {
        if (!copyOld(text)) return o.toast(loc('Trình duyệt không cho chép. Hãy chọn chữ rồi chép bằng tay.'));
      }
      v.copyBtn.textContent = loc('Đã chép');
      clearTimeout(v.copied);
      v.copied = setTimeout(() => { v.copyBtn.textContent = loc('Chép'); }, COPIED_MS);
    }
    function copyOld(text) {
      const ta = h('textarea', 'dc-copybox', document.body), had = document.activeElement;
      ta.value = text;
      ta.select();
      const ok = document.execCommand('copy');
      ta.remove();
      had?.focus?.({ preventScroll: true });
      return ok;
    }

    function head(v, edit) {
      v.head.replaceChildren();
      const known = NAMES.has(langOf(v.raw)), label = known ? NAMES.get(langOf(v.raw)) : v.raw;
      if (edit) {
        const sel = v.sel = h('select', 'dc-lang', v.head);
        sel.setAttribute('aria-label', loc('Ngôn ngữ của khối mã'));
        for (const [id, name] of known ? LANGS : [...LANGS, [v.raw, v.raw]]) h('option', '', sel, name).value = id;
        sel.value = known ? langOf(v.raw) : v.raw;
      } else if (v.raw) h('span', 'dc-langname', v.head, label);
      v.srcBtn = null;
      if (DRAWN.has(v.lang)) {
        v.srcBtn = button('dc-tb', v.head, loc('Mã nguồn'), loc('Hiện hoặc ẩn mã nguồn'));
        v.srcBtn.addEventListener('click', () => { v.open = !v.open; if (v.el.dataset.id) opened.set(v.el.dataset.id, v.open); showSource(v); });
      }
      v.copyBtn = button('dc-tb', v.head, loc('Chép'), loc('Chép mã'));
      v.copyBtn.addEventListener('click', () => copy(v));
    }

    function mount(el, tx, edit) {
      const v = { el, tx, open: (el.dataset.id && opened.get(el.dataset.id)) ?? edit, head: h('div', 'dc-codehead'), out: h('div', 'dc-out') };
      tx.parentNode.insertBefore(v.head, tx);
      tx.after(v.out);
      views.set(el, v);
      return v;
    }
    function sync(el, edit) {
      const tx = el.querySelector('.dc-text,.ds-text'), raw = el.dataset.lang || '';
      if (!tx) return;
      const v = views.get(el) || mount(el, tx, edit), key = `${raw}|${edit}`;
      if (v.key !== key) {
        const typing = v.sel && v.sel === document.activeElement;
        Object.assign(v, { key, raw, lang: langOf(raw), done: null, drawn: 0 });
        v.out.replaceChildren();
        head(v, edit);
        if (typing) v.sel.focus();
      }
      colour(v);
      if (DRAWN.has(v.lang)) queue.add(v);
      else el.classList.remove('dc-drawbad');
      showSource(v);
    }
    function forget() {
      for (const [el, v] of views) if (!el.isConnected) coloured -= v.size || 0, views.delete(el);
      window.TextMarks?.prune();
    }

    return {
      sync(els, edit) {
        forget();
        for (const el of els) sync(el, edit && !el.classList.contains('ds-block'));
        pump();
      },
      typed(el) {
        const v = views.get(el);
        if (!v) return;
        colour(v);
        v.open = true;
        clearTimeout(v.timer);
        if (DRAWN.has(v.lang)) v.timer = setTimeout(() => { queue.add(v); pump(); }, TYPING_MS);
      },
      openSource(el) {
        const v = views.get(el);
        if (v && !v.open) v.open = true, showSource(v);
      },
    };
  }

  window.DocCode = { create, tokens, langOf, LANGS };
})();
