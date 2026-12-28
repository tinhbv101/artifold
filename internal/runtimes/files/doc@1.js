(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const glide = () => (globalThis.matchMedia?.('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth');
  const D = window.DocEdit, E = window.SheetEngine, C = window.DesignComments;
  const keys = { keyBetween: E.keyBetween, rekey: E.rekey };
  const PEER_TTL = 30000, IMG_MAX = 200 * 1024, IMG_EDGE = 1600;
  const IMG_SRC = /^data:image\/(svg\+xml|png|jpeg|webp)[;,]/;
  const TYPES = [['paragraph', loc('Đoạn văn')], ['h1', loc('Tiêu đề 1')], ['h2', loc('Tiêu đề 2')], ['h3', loc('Tiêu đề 3')], ['bullet', loc('Danh sách')],
    ['number', loc('Danh sách số')], ['check', loc('Việc cần làm')], ['quote', loc('Trích dẫn')], ['code', loc('Mã')], ['poll', loc('Bình chọn')]];
  const LABEL = { heading: loc('Tiêu đề'), paragraph: loc('Đoạn văn'), bullet: loc('Mục danh sách'), number: loc('Mục danh sách số'), check: loc('Việc cần làm'), quote: loc('Trích dẫn'), code: loc('Khối mã'), poll: loc('Bình chọn') };
  const TONES = { note: ['i', loc('Ghi chú')], tip: ['★', loc('Mẹo')], warning: ['!', loc('Cảnh báo')], danger: ['✕', loc('Nguy hiểm')], decision: ['✓', loc('Quyết định')] };
  TYPES.splice(-2, 0, ...Object.entries(TONES).map(([k, [, label]]) => ['q-' + k, k === 'decision' ? label : loc('Khung: {0}', label)]));
  const FOLDS = [['', loc('Không thu gọn')], ['open', loc('Thu gọn được, lúc đầu mở')], ['closed', loc('Thu gọn được, lúc đầu đóng')]];
  const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);
  const str = (v) => (typeof v === 'string' ? v : '');
  const SELF = document.currentScript?.src || '';
  const EMBEDDED = /^#embed(&|$)/.test(globalThis.location?.hash || ''), ON_SLIDE = /^#embed&(.*&)?slides(&|$)/.test(globalThis.location?.hash || '');
  const FIND_FILES = ['text-marks@1.js', 'text-find@1.js', 'doc-find@1.js'], AHEAD_MS = 10 * 60000;
  const CHART_ID = /^[A-Za-z0-9_.~:@+-]{1,40}$/;

  function h(tag, cls, parent, text) {
    const el = document.createElement(tag);
    if (cls) el.className = cls;
    if (text != null) el.textContent = text;
    if (parent) parent.append(el);
    return el;
  }
  function button(cls, parent, text, label) {
    const b = h('button', cls, parent, text);
    b.type = 'button';
    if (label) b.setAttribute('aria-label', label), b.title = label;
    return b;
  }

  const toneOf = (b) => (b.type === 'quote' && Object.hasOwn(TONES, str(b.tone)) ? b.tone : '');
  function callout(b, el, body) {
    const tone = toneOf(b);
    if (!tone) return;
    el.classList.add('dc-callout', 'dc-tone-' + tone);
    const mark = h('div', 'dc-tone', body);
    h('span', 'dc-toneicon', mark, TONES[tone][0]).setAttribute('aria-hidden', 'true');
    h('span', '', mark, TONES[tone][1]);
  }
  const scripts = new Map();
  function loadScript(file) {
    if (!scripts.has(file)) {
      scripts.set(file, new Promise((ok, fail) => {
        const s = document.createElement('script');
        s.src = new URL(file, SELF).href;
        s.onload = ok;
        s.onerror = () => { scripts.delete(file); s.remove(); fail(new Error(file)); };
        document.head.append(s);
      }));
    }
    return scripts.get(file);
  }

  function runNode(r) {
    let n = document.createTextNode(r.t);
    const wrap = (tag) => { const w = document.createElement(tag); w.append(n); n = w; };
    if (r.c) wrap('code');
    if (r.i) wrap('em');
    if (r.b) wrap('strong');
    if (r.a && D.validHref(r.a)) {
      const a = document.createElement('a');
      a.href = r.a;
      a.target = '_blank';
      a.rel = 'noopener noreferrer';
      a.append(n);
      n = a;
    }
    const sg = D.runView(r);
    if (sg) {
      const w = document.createElement(sg.tag);
      w.className = 'dc-sg';
      w.dataset.s = r.s;
      w.dataset.k = r.k;
      w.title = sg.label;
      w.append(n);
      n = w;
    }
    return n;
  }
  const paintRuns = (el, runs) => el.replaceChildren(...D.normalize(ON_SLIDE ? D.baseRuns(runs) : runs).map(runNode));

  function offsetIn(el, node, off) {
    const r = document.createRange();
    r.selectNodeContents(el);
    r.setEnd(node, off);
    return r.toString().length;
  }
  function caretIn(el) {
    const s = getSelection();
    if (!s || !s.rangeCount) return null;
    const r = s.getRangeAt(0);
    if (!el.contains(r.startContainer) || !el.contains(r.endContainer)) return null;
    return { start: offsetIn(el, r.startContainer, r.startOffset), end: offsetIn(el, r.endContainer, r.endOffset) };
  }
  function pointAt(el, offset) {
    const w = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
    let left = offset, last = null;
    while (w.nextNode()) {
      last = w.currentNode;
      if (left <= last.length) return [last, left];
      left -= last.length;
    }
    return last ? [last, last.length] : [el, 0];
  }
  function repaint(el, runs) {
    const from = D.domToRuns(el), c = document.activeElement === el ? caretIn(el) : null, s = getSelection();
    const back = c && c.start < c.end && offsetIn(el, s.focusNode, s.focusOffset) === c.start;
    paintRuns(el, runs);
    if (!c) return;
    const end = D.movedOffset(from, runs, c.end), start = c.start === c.end ? end : Math.min(end, D.movedOffset(from, runs, c.start, true));
    const a = pointAt(el, start), z = pointAt(el, end);
    s.setBaseAndExtent(...(back ? [...z, ...a] : [...a, ...z]));
  }
  function select(el, start, end = start) {
    el.focus({ preventScroll: false });
    const r = document.createRange();
    r.setStart(...pointAt(el, start));
    r.setEnd(...pointAt(el, end));
    const s = getSelection();
    s.removeAllRanges();
    s.addRange(r);
  }

  function init() {
    const root = document.getElementById('doc');
    root?.classList.toggle('dc-plain', ON_SLIDE);
    if (!root || !D || !E) return;
    root.classList.add('dc-on');
    let state = {}, me = null, ready = false, final = false, focusId = null, idN = 0, panelBlock = null, people = [], peopleKnown = false, lastSel = null;
    let sgOn = false, sgOpen = false, forward = false, drafting = false, hasDraft = false, draftUI = null, lastSend = null, live = null;
    const prefix = Math.random().toString(36).slice(2, 8);
    let painting = false, moved = null, landing = null;
    const folds = new Map();
    let codeUI = null;
    const waiting = new Map(), removed = new Map(), tableTimers = new Map();
    const nodes = new Map(), peers = new Map(), drafts = new Map();
    const canEdit = () => Boolean(me?.canEdit && !final);
    const member = () => Boolean(me && me.id > 0 && !final);
    const canSuggest = () => Boolean(me?.canSuggest && !final);
    const canWrite = () => canEdit() || canSuggest();
    const moderates = () => canEdit() || Boolean(me?.locked && me.canDraft && canComment());
    const canComment = () => member() && (canWrite() || Boolean(me?.canComment)) && !drafting;
    const suggesting = () => !drafting && (canSuggest() || (canEdit() && sgOn));
    const newId = () => `${me?.client || prefix}:${prefix}${++idN}`.slice(0, 40).replace(/[^A-Za-z0-9_.~:@+-]/g, '');
    const blocks = () => D.ordered(state);
    const block = (id) => (isObj(state.blocks?.[id]) ? { ...state.blocks[id], id, ...(isObj(state.blocks[id].poll) ? { type: 'poll' } : {}) } : null);
    const cellEl = (id, i, j) => nodes.get(id)?.el.querySelectorAll('tr')[i]?.children[j] || null;
    const textEl = (id) => nodes.get(id)?.el.querySelector('.dc-text') || null;

    const bar = h('div', 'dc-bar', root);
    const tools = h('div', 'dc-tools', bar);
    tools.setAttribute('role', 'toolbar');
    tools.setAttribute('aria-label', loc('Định dạng'));
    const typeSel = h('select', 'dc-type', tools);
    typeSel.setAttribute('aria-label', loc('Loại khối'));
    for (const [v, t] of TYPES) Object.assign(h('option', '', typeSel, t), { value: v });
    const foldSel = h('select', 'dc-type dc-foldsel', tools);
    foldSel.setAttribute('aria-label', loc('Thu gọn mục'));
    for (const [v, t] of FOLDS) Object.assign(h('option', '', foldSel, t), { value: v });
    foldSel.hidden = true;
    const bBtn = button('dc-tb dc-b', tools, 'B', loc('Đậm (Ctrl+B)'));
    const iBtn = button('dc-tb dc-i', tools, 'I', loc('Nghiêng (Ctrl+I)'));
    const cBtn = button('dc-tb dc-c', tools, '</>', loc('Mã trong dòng (Ctrl+E)'));
    const tkBtn = button('dc-tb dc-tkbtn', tools, loc('Giao việc'), loc('Giao việc: chọn người làm và hạn'));
    tkBtn.hidden = true;
    const aBtn = window.Live.icon(button('dc-tb', tools, '', loc('Liên kết (Ctrl+K)')), 'link');
    const tBtn = window.Live.icon(button('dc-tb', tools, '', loc('Chèn bảng')), 'table');
    const imBtn = window.Live.icon(button('dc-tb', tools, '', loc('Chèn ảnh')), 'image');
    const hrBtn = window.Live.icon(button('dc-tb', tools, '', loc('Chèn đường kẻ')), 'rule');
    const emBtn = window.Live.icon(button('dc-tb', tools, '', loc('Nhúng một trang khác')), 'embed');
    const tocBtn = window.Live.icon(button('dc-tb', tools, '', loc('Chèn mục lục tự động từ các tiêu đề')), 'toc');
    const plBtn = window.Live.icon(button('dc-tb', tools, '', loc('Chèn bình chọn')), 'poll');
    const fileIn = h('input', '', tools);
    Object.assign(fileIn, { type: 'file', accept: 'image/png,image/jpeg,image/webp,image/gif,image/svg+xml', hidden: true });
    const side = h('div', 'dc-side', bar);
    const statusEl = h('span', 'dc-status', side);
    const roEl = h('span', 'dc-status', side, loc('Chỉ xem'));
    const sgBtn = button('dc-tb', side, loc('Đề xuất'), loc('Chế độ đề xuất: thay đổi thành đề xuất để người sửa duyệt'));
    const sgList = button('dc-tb', side, loc('Đề xuất (0)'), loc('Danh sách đề xuất'));
    sgBtn.setAttribute('aria-pressed', 'false');
    sgBtn.hidden = sgList.hidden = true;
    const deckBtn = window.Live.icon(button('dc-tb', side, '', loc('Trình chiếu')), 'present');
    deckBtn.hidden = true;
    const findBtn = window.Live.icon(button('dc-tb', side, '', loc('Tìm trong trang (Ctrl+F)')), 'search');
    findBtn.hidden = !SELF;
    const mdBtn = window.Live.icon(button('dc-tb', side, '', loc('Tải về dạng Markdown')), 'download');
    statusEl.hidden = roEl.hidden = true;
    const page = h('main', 'dc-page', root);
    const list = h('div', 'dc-blocks', page);
    const emptyBtn = button('dc-empty', page, loc('Bắt đầu viết'));
    emptyBtn.hidden = true;
    const panel = h('aside', 'dc-panel', root);
    panel.hidden = true;
    panel.setAttribute('aria-label', loc('Bình luận'));
    const sgPanel = h('aside', 'dc-panel', root);
    sgPanel.hidden = true;
    sgPanel.setAttribute('aria-label', loc('Đề xuất'));
    const toastEl = h('div', 'dc-toast', root);
    toastEl.setAttribute('role', 'status');
    toastEl.hidden = true;
    let toastT = 0;
    function toast(msg, ms = 4000) {
      toastEl.textContent = msg;
      toastEl.hidden = false;
      clearTimeout(toastT);
      toastT = setTimeout(() => { toastEl.hidden = true; }, ms);
    }
    function setStatus(t) {
      statusEl.textContent = t;
      statusEl.hidden = !t;
    }

    const history = D.createHistory({ state: () => live.state, now: () => Date.now(), frame: () => live.outbox.frame,
      apply: (ops, focus) => apply(ops, focus || here(), false),
      failed: () => toast(loc('Không thực hiện được bước này vì nội dung đó đã bị người khác xoá')) });
    function here() {
      const el = focusId && textEl(focusId), c = el && caretIn(el);
      return c && { id: focusId, start: c.start, end: c.end };
    }
    function send(list, track = true) {
      if (!(canWrite() || canComment()) || !list.length) return Promise.resolve({ ok: false });
      const ops = D.withBase(list, live.state);
      if (track) history.record(ops, live.state);
      const p = live.send(ops);
      lastSend = p;
      render(live.state);
      return p;
    }
    const session = D.createSession({
      read: (id) => (textEl(id) ? D.domToRuns(textEl(id)) : []),
      current: (id) => nodes.get(id)?.shown || block(id)?.runs || [],
      send: (ops) => {
        for (const o of ops) if (nodes.has(o.id)) nodes.get(o.id).shown = o.fields.runs;
        return send(ops.map((o) => (moved?.id === o.id ? { ...o, seen: moved.seq } : o)));
      },
      delay: 300, setTimeout: (f, ms) => setTimeout(f, ms), clearTimeout: (t) => clearTimeout(t),
      suggest: () => (suggesting() && me ? { uid: me.id, sid: newId() } : null),
      repaint: (id, runs, caret) => {
        const el = textEl(id);
        if (!el) return;
        paintRuns(el, runs);
        select(el, caret);
      },
    });
    function flushAll() {
      session.flush();
      for (const id of [...tableTimers.keys()]) flushTable(id);
    }
    const hasPending = (id) => session.pendingRuns(id) !== undefined || tableTimers.has(id);
    function flushEdit(id) {
      session.flush(id);
      flushTable(id);
    }
    function travel(redo) {
      if (session.composing || !canWrite()) return;
      flushAll();
      return redo ? history.redo() : history.undo();
    }
    function apply(ops, focus, track) {
      flushAll();
      if (!canWrite()) return;
      const ids = new Set(ops.map((o) => o.id));
      for (const id of ids) nodes.delete(id);
      focusId = null;
      send(ops, track);
      const shown = focus?.id || ops.find((o) => o.op === 'set')?.id;
      if (shown) reveal(shown, { source: Boolean(focus) });
      if (focus) {
        const el = focus.cell ? cellEl(focus.id, ...focus.cell) : textEl(focus.id);
        if (el) select(el, focus.offset ?? focus.start ?? 0, focus.end ?? focus.offset ?? focus.start ?? 0);
        else nodes.get(focus.id)?.el.querySelector('[contenteditable=true]')?.focus();
      }
    }

    const aiBtn = button('dc-tb', tools, 'AI', loc('Trợ lý AI cho các khối đã chọn'));
    const aiMenu = h('div', 'dc-ai-menu', bar);
    aiMenu.hidden = true;
    aiMenu.setAttribute('role', 'menu');
    aiMenu.setAttribute('aria-label', loc('Trợ lý AI'));
    const aiBox = h('div', 'dc-ai', root);
    aiBox.hidden = true;
    aiBox.setAttribute('role', 'dialog');
    aiBox.setAttribute('aria-label', loc('Gợi ý từ AI'));
    const aiText = h('div', 'dc-ai-text', aiBox);
    aiText.setAttribute('aria-live', 'polite');
    const aiActs = h('div', 'dc-ai-act', aiBox);
    const aiAccept = button('dc-tb', aiActs, loc('Áp dụng'), loc('Áp dụng gợi ý của AI'));
    const aiDiscard = button('dc-tb', aiActs, loc('Bỏ'), loc('Bỏ gợi ý của AI'));
    let aiPending = null, aiRun = 0;
    const AI_ACTIONS = [['continue', loc('Viết tiếp')], ['rewrite', loc('Viết lại')], ['shorten', loc('Rút gọn')],
      [loc('translate:tiếng Anh'), loc('Dịch sang tiếng Anh')], [loc('translate:tiếng Việt'), loc('Dịch sang tiếng Việt')]];
    for (const [act, label] of AI_ACTIONS) {
      const b = button('dc-ai-item', aiMenu, label);
      b.setAttribute('role', 'menuitem');
      b.addEventListener('pointerdown', (e) => e.preventDefault());
      b.addEventListener('click', () => aiAsk(act));
    }
    aiMenu.addEventListener('keydown', (e) => { if (e.key === 'Escape') aiMenu.hidden = true, aiBtn.focus(); });
    aiBtn.setAttribute('aria-haspopup', 'menu');
    aiBtn.addEventListener('pointerdown', (e) => e.preventDefault());
    aiBtn.addEventListener('click', () => {
      if (!window.AIBridge?.on) return toast(window.AIBridge?.NO_KEY || loc('Bạn chưa thêm khoá AI. Vào Cài đặt › Trợ lý AI để thêm khoá của bạn.'), 6000);
      aiMenu.hidden = !aiMenu.hidden;
      if (!aiMenu.hidden && aiBtn.matches?.(':focus-visible')) aiMenu.querySelector('button')?.focus();
      aiBtn.setAttribute('aria-expanded', String(!aiMenu.hidden));
    });
    function aiSelection() {
      const s = getSelection(), el = (n) => (n?.nodeType === 3 ? n.parentElement : n);
      const r = s && s.rangeCount ? s.getRangeAt(0) : null, bs = blocks();
      let a = r ? blockOf(el(r.startContainer)) : null, b = r ? blockOf(el(r.endContainer)) : null;
      a = a || b || lastSel?.id;
      b = b || a;
      const i = bs.findIndex((x) => x.id === a), j = bs.findIndex((x) => x.id === b);
      return i < 0 ? [] : bs.slice(Math.min(i, j < 0 ? i : j), Math.max(i, j) + 1).map((x) => x.id);
    }
    function aiClose() {
      aiRun++;
      aiPending = null;
      const inside = aiBox.contains(document.activeElement);
      aiBox.hidden = true;
      if (inside) aiBtn.focus();
    }
    function aiAsk(act) {
      aiMenu.hidden = true;
      aiBtn.setAttribute('aria-expanded', 'false');
      flushAll();
      const ids = aiSelection();
      for (const id of ids) reveal(id, { source: true });
      const asked = live.state, input = D.aiInput(blocks(), ids);
      if (!input.trim()) return toast(loc('Hãy đặt con trỏ hoặc chọn đoạn văn bản cần xử lý'));
      const [mode, lang] = act.split(':'), run = ++aiRun;
      aiPending = null;
      aiAccept.disabled = true;
      aiText.textContent = loc('Đang viết…');
      aiBox.hidden = false;
      window.AIBridge.ask(mode, input, { lang: lang || '', onText: (t) => { if (run === aiRun) aiText.textContent = t; } })
        .then((t) => {
          if (run !== aiRun) return;
          aiText.textContent = t;
          aiPending = { ids, mode, text: t, asked };
          aiAccept.disabled = !t.trim();
          aiAccept.focus();
        })
        .catch((err) => { if (run === aiRun) aiText.textContent = String(err?.message || err); });
    }
    aiAccept.addEventListener('click', () => {
      const p = aiPending;
      aiClose();
      if (!p || !canEdit()) return;
      flushAll();
      const ops = D.withBase(D.aiOps(blocks(), p.ids, p.mode, p.text, newId, keys), p.asked);
      if (!ops.length) return toast(loc('Các khối đã chọn không còn nữa'));
      apply(ops);
    });
    aiDiscard.addEventListener('click', aiClose);
    aiBox.addEventListener('keydown', (e) => { if (e.key === 'Escape') aiClose(); });

    function threads(blockId) {
      const cs = isObj(state.comments) ? state.comments : {}, roots = [], replies = new Map();
      for (const [id, c] of Object.entries(cs)) {
        if (!isObj(c) || c.gone === 1) continue;
        if (c.parent) replies.set(c.parent, [...(replies.get(c.parent) || []), { ...c, id }]);
        else if (!blockId || c.block === blockId) roots.push({ ...c, id });
      }
      const byAt = (a, b) => (a.at || 0) - (b.at || 0) || (a.id < b.id ? -1 : 1);
      return roots.sort((a, b) => (a.resolved === 1) - (b.resolved === 1) || byAt(a, b))
        .map((r) => ({ ...r, replies: (replies.get(r.id) || []).sort(byAt) }));
    }
    function openCounts() {
      const m = new Map();
      for (const t of threads()) if (t.resolved !== 1) m.set(t.block, (m.get(t.block) || 0) + 1);
      return m;
    }

    function build(b, num, open) {
      const el = h('div', `dc-block dc-${b.type}` + (b.type === 'heading' ? ` dc-h${b.level}` : ''));
      el.dataset.id = b.id;
      if (b.type === 'heading') el.id = 'h-' + b.id;
      const gut = h('div', 'dc-gut', el);
      if (member() && (canComment() || open)) {
        const cb = button('dc-cbtn', gut, open ? String(open) : '+', open ? loc(`{0} bình luận`, open) : loc('Bình luận khối này'));
        cb.dataset.act = 'comments';
        if (open) cb.classList.add('dc-has');
      }
      if (canEdit() && !D.isText(b.type)) button('dc-del', gut, '×', loc('Xoá khối')).dataset.act = 'delete';
      const body = h('div', 'dc-body', el);
      if (D.isText(b.type)) {
        callout(b, el, body);
        if (b.type === 'heading' && b.fold) {
          const arrow = button('dc-fold', body, '', loc('Đóng hoặc mở mục này'));
          arrow.dataset.act = 'fold';
          arrow.id = 'f-' + b.id;
          arrow.setAttribute('aria-labelledby', `f-${b.id} t-${b.id}`);
        }
        if (b.type === 'check') {
          const cbx = h('input', 'dc-cbx', body);
          Object.assign(cbx, { type: 'checkbox', checked: b.checked === 1, disabled: !canEdit() });
          cbx.setAttribute('aria-label', loc('Đánh dấu xong'));
        }
        if (b.type === 'number') h('span', 'dc-mark', body, num + '.');
        if (b.type === 'bullet') h('span', 'dc-mark', body, '•');
        const tx = h(b.type === 'code' ? 'pre' : 'div', 'dc-text', body);
        tx.id = 't-' + b.id;
        tx.contentEditable = canWrite() ? 'true' : 'false';
        tx.spellcheck = b.type !== 'code';
        tx.setAttribute('role', 'textbox');
        tx.setAttribute('aria-multiline', 'true');
        tx.setAttribute('aria-label', LABEL[b.type] + (b.type === 'heading' ? ` ${b.level}` : '') + (toneOf(b) ? `, ${TONES[b.tone][1]}` : ''));
        tx.dataset.ph = b.type === 'paragraph' ? loc('Gõ nội dung, hoặc # - 1. > ``` để đổi kiểu') : LABEL[b.type];
        paintRuns(tx, b.runs);
      } else if (b.type === 'divider') h('hr', '', body);
      else if (b.type === 'image') buildImage(b, body);
      else if (b.type === 'table') buildTable(b, body);
      else if (b.type === 'embed') buildEmbed(b, body);
      else if (b.type === 'toc') buildToc(body);
      else if (b.type === 'poll') buildPoll(b, body);
      h('div', 'dc-who', el);
      return el;
    }
    let pollUI = null;
    const pollsWaiting = [];
    function buildPoll(b, body, source = '') {
      const box = h('div', 'dc-pollbox', body);
      if (pollUI) return pollUI.mount(box, b, source);
      h('div', 'dc-pollq', box, str(b.poll.q));
      const ul = h('ul', '', box);
      for (const c of Array.isArray(b.poll.choices) ? b.poll.choices : []) h('li', '', ul, str(c?.t));
      pollsWaiting.push([box, b, source]);
      loadPoll();
    }
    function loadPoll() {
      if (!SELF || pollUI || scripts.has('doc-poll@1.js')) return scripts.get('doc-poll@1.js');
      return loadScript('doc-poll@1.js').then(() => {
        pollUI = window.DocPoll.create({ h, button, root, toast, block, token: () => live.liveToken, canEdit: canGive,
          mode: () => (drafting ? 'draft' : EMBEDDED ? 'view' : 'live'), patch: (id, fields) => { flushAll(); send([{ op: 'patch', coll: 'blocks', id, fields }]); } });
        for (const [box, b, source] of pollsWaiting.splice(0)) {
          if (!box.isConnected) continue;
          box.replaceChildren();
          pollUI.mount(box, b, source);
        }
      }, () => toast(loc('Không tải được phần bình chọn. Hãy tải lại trang.')));
    }
    async function askPoll(seed) {
      await loadPoll();
      return pollUI ? pollUI.ask(seed) : null;
    }
    function buildImage(b, body) {
      const img = h('img', 'dc-img', body);
      if (IMG_SRC.test(str(b.src))) img.src = b.src;
      img.alt = str(b.alt);
      if (canEdit()) {
        const alt = h('input', 'dc-alt', body);
        Object.assign(alt, { type: 'text', value: str(b.alt), placeholder: loc('Mô tả ảnh'), maxLength: 300 });
        alt.setAttribute('aria-label', loc('Mô tả ảnh'));
      } else if (b.alt) h('div', 'dc-cap', body, b.alt);
    }
    function goHeading(id) {
      reveal(id, { own: true });
      nodes.get(id)?.el.scrollIntoView({ block: 'start', behavior: glide() });
    }
    function buildToc(body, go = goHeading) {
      const nav = h('nav', 'dc-toc', body), items = D.tocItems(blocks());
      nav.setAttribute('aria-label', loc('Mục lục'));
      h('strong', '', nav, loc('Mục lục'));
      if (!items.length) return void h('p', 'dc-toc-empty', nav, loc('Thêm tiêu đề để mục lục tự hiện ra'));
      const ol = h('ol', '', nav);
      for (const it of items) {
        const a = h('a', '', h('li', 'dc-l' + it.level, ol), it.text || loc('Tiêu đề trống'));
        a.href = '#h-' + it.id;
        a.addEventListener('click', (e) => {
          e.preventDefault();
          go(it.id);
        });
      }
    }
    function buildEmbed(b, body) {
      const box = h('div', 'dc-embed', body);
      if (b.block != null) return shared ? shared.mount(box, b) : void h('p', 'ds-note', box, loc('Đang tải…'));
      if (window.PageEmbed) window.PageEmbed.mount(box, { page: b.page, chart: str(b.chart), member: member() && !EMBEDDED });
    }
    let shared = null;
    const sharers = [];
    function shareUI(own) {
      const ui = window.DocShared.create({ h, paintRuns, imgSrc: IMG_SRC, token: () => live.liveToken, unsent: () => live.outbox.unsent(),
        mode: () => (!member() || EMBEDDED ? 'none' : drafting ? 'draft' : 'live'), callout, poll: buildPoll, focusPoll: (pk, box) => pollUI.focus(pk, box), decision: viewDecision, ...own });
      sharers.push(ui);
      return ui;
    }
    function loadShared() {
      const s = document.createElement('script');
      s.src = new URL('doc-shared@1.js', SELF).href;
      s.addEventListener('load', () => {
        shared = shareUI({ task: (b, body) => (taskUI ? taskUI.view(b, body) : (b.who || b.due) && loadTask()), painted: () => { decorate(); findUI?.changed(); } });
        render(state, true);
      });
      document.head.append(s);
    }
    function loadEmbeds() {
      if (window.PageEmbed || !SELF) return;
      loadShared();
      const s = document.createElement('script');
      s.src = new URL('page-embed@1.js', SELF).href;
      s.addEventListener('load', () => render(state, true));
      document.head.append(s);
    }
    loadEmbeds();
    let pick = null;
    function closePick() {
      pick?.ui.close();
      pick = null;
    }
    function linkCheck(id) {
      const tx = textEl(id), c = tx && caretIn(tx);
      const text = c && c.start === c.end && window.PageEmbed && !EMBEDDED ? D.runsText(D.domToRuns(tx)) : null;
      const task = text !== null && canGive() && block(id)?.type === 'check' ? taskUI?.choices(text, c.start) : null;
      const q = text === null ? null : task || D.linkQuery(text, c.start);
      if (!q) return closePick();
      if (pick?.id !== id || Boolean(pick.items) !== Boolean(task)) {
        closePick();
        const r = tx.getBoundingClientRect(), range = { start: q.start, end: c.start };
        const ui = window.PageEmbed.picker({ x: r.left, y: r.bottom + 4, label: task ? loc('Giao việc') : loc('Liên kết trang'),
          ...(task ? { search: async () => pick?.items || [] } : {}), onPick: (it) => (task ? taskPicked : linkPicked)(id, it, range), onClose: () => { if (pick?.ui === ui) pick = null; } });
        pick = { id, ui, range };
      }
      if (task) pick.items = task.items;
      Object.assign(pick.range, { start: q.start, end: c.start });
      pick.ui.query(q.q);
    }
    function linkPicked(id, it, range) {
      session.flush(id);
      const b = block(id);
      if (!b) return;
      const r = D.pageLink(b.runs, range.start, range.end, it.title, it.url);
      apply([{ op: 'patch', coll: 'blocks', id, fields: { runs: r.runs } }], { id, offset: r.caret });
    }
    function taskPicked(id, it, range) {
      session.flush(id);
      const b = block(id), now = b && taskUI.choices(D.runsText(b.runs), range.end);
      if (!now?.items.some((x) => x.who === it.who)) return linkCheck(id);
      const r = window.DocTask.choose(b.runs, range, it);
      apply([{ op: 'patch', coll: 'blocks', id, fields: r.fields }], { id, offset: r.caret });
    }
    async function sharePicked(it) {
      const search = await shared.choices(it.id, (runs) => D.runsText(D.baseRuns(runs))).catch(() => null);
      if (!search) return insertBlock({ type: 'embed', page: it.id });
      const r = emBtn.getBoundingClientRect();
      window.PageEmbed.picker({ x: r.left, y: r.bottom + 4, input: true, label: loc('Chọn mục hoặc khối để dùng chung'), placeholder: loc('Tìm mục hoặc khối…'), search: async (q) => search(q),
        onPick: (b) => insertBlock({ type: 'embed', page: it.id, ...(b.id ? { block: b.id } : {}) }) });
    }
    function embedPicked(it) {
      if (it.kind === 'doc' && shared) return sharePicked(it);
      let chart = '';
      if (it.kind === 'sheet') {
        chart = (prompt(loc('Mã biểu đồ cần nhúng (để trống để nhúng cả bảng tính)'), '') || '').trim();
        if (chart && !CHART_ID.test(chart)) return toast(loc('Mã biểu đồ không hợp lệ'));
      }
      insertBlock({ type: 'embed', page: it.id, ...(chart ? { chart } : {}) });
    }
    function buildTable(b, body) {
      const wrap = h('div', 'dc-twrap', body), table = h('table', 'dc-grid', wrap), tb = h('tbody', '', table);
      const rows = Array.isArray(b.rows) ? b.rows : [];
      const cols = Math.max(1, ...rows.map((r) => (Array.isArray(r) ? r.length : 0)));
      rows.forEach((r, i) => {
        const tr = h('tr', '', tb);
        for (let j = 0; j < cols; j++) {
          const td = h(i === 0 ? 'th' : 'td', 'dc-cell', tr);
          td.contentEditable = canEdit() ? 'true' : 'false';
          td.setAttribute('aria-label', loc(`Ô hàng {0} cột {1}`, i + 1, j + 1));
          paintRuns(td, Array.isArray(r) ? r[j] : []);
        }
      });
      if (!canEdit()) return;
      const ctl = h('div', 'dc-tctl', body);
      for (const [act, t] of [['row+', loc('+ Hàng')], ['col+', loc('+ Cột')], ['row-', loc('− Hàng')], ['col-', loc('− Cột')]]) button('dc-tb', ctl, t).dataset.act = act;
    }

    function sameRows(a, b) {
      return a.length === b.length && a.every((r, i) => r.length === b[i].length && r.every((c, j) => D.sameRuns(c, b[i][j])));
    }
    function gridOf(rows) {
      const list = Array.isArray(rows) ? rows : [], cols = Math.max(1, ...list.map((r) => (Array.isArray(r) ? r.length : 0)));
      return list.map((r) => Array.from({ length: cols }, (_, j) => D.normalize(r[j])));
    }
    const drifted = (n, b) => (b.type === 'table' ? !sameRows(gridOf(n.shown), gridOf(b.rows)) : D.isText(b.type) && !D.sameRuns(n.shown, b.runs));
    function onBefore(ops, told) {
      const id = ready && focusId, held = () => D.heldBack(moved, id, { seq: live.outbox.seq, was: live.state.blocks }, ops, told);
      if (!id || !held()) return;
      session.flush(id);
      const next = held();
      if (next?.moves) moved = next;
    }
    function land() {
      const { id, was, moves } = moved, n = nodes.get(id), el = textEl(id), c = el && id === focusId ? caretIn(el) : null;
      moved = null;
      if (!c) return;
      const from = { ...was, [id]: { ...was[id], runs: D.domToRuns(el) } }, to = (offset, after) => D.carried(from, state.blocks, moves, id, offset, after);
      const end = to(c.end), start = c.start < c.end ? to(c.start, true) : end;
      if (!end) return;
      if (end.id !== id) {
        n.key = '';
        focusId = null;
      }
      landing = [end.id, start.id === end.id ? Math.min(start.offset, end.offset) : end.offset, end.offset];
    }
    function syncFocused(editKey) {
      let n = nodes.get(focusId);
      const b = n && block(focusId);
      if (!b || n.edit !== editKey || !drifted(n, b)) return;
      if (session.composing) {
        n.late = true;
        return;
      }
      if (hasPending(focusId)) {
        flushEdit(focusId);
        state = live.state;
        n = nodes.get(focusId);
        if (!n || !block(focusId) || !drifted(n, block(focusId))) return;
      }
      const now = block(focusId);
      if (now.type === 'table') syncTable(n, now, editKey);
      else {
        const el = textEl(focusId), was = D.domToRuns(el);
        repaint(el, now.runs);
        n.shown = D.normalize(now.runs);
        if (pick?.id === focusId) {
          const start = D.movedOffset(was, now.runs, pick.range.start, true);
          Object.assign(pick.range, { start, end: Math.max(start, D.movedOffset(was, now.runs, pick.range.end)) });
        }
      }
    }
    function syncTable(n, b, editKey) {
      const was = gridOf(n.shown), rows = gridOf(b.rows);
      if (was.length === rows.length && was[0]?.length === rows[0]?.length) {
        rows.forEach((r, i) => r.forEach((c, j) => { if (!D.sameRuns(was[i][j], c)) repaint(cellEl(b.id, i, j), c); }));
        n.shown = b.rows;
        return;
      }
      const cell = document.activeElement?.closest?.('.dc-cell'), tr = cell && n.el.contains(cell) ? cell.parentElement : null;
      const at = tr && { i: [...tr.parentElement.children].indexOf(tr), j: [...tr.children].indexOf(cell), c: caretIn(cell) };
      const el = build(b, 0, openCounts().get(b.id) || 0);
      painting = true;
      n.el.replaceWith(el);
      painting = false;
      nodes.set(b.id, { el, key: '', shown: b.rows, data: b, edit: editKey });
      if (!at?.c) return;
      const m = D.matchTable(was, rows), i = m.rows[at.i], j = m.cols[at.j];
      if (i >= 0 && j >= 0) select(cellEl(b.id, i, j), D.movedOffset(was[at.i]?.[at.j], rows[i][j], at.c.end));
      else focusId = null;
    }
    function onLost(ops) {
      if (!canEdit()) return false;
      let last = null;
      return D.lostBlocks(ops, (id) => wasOf(id).at).map(([id, list]) => {
        if (id !== focusId || !session.composing) {
          const back = revive(id, list, last);
          last = back || last;
          return Boolean(back);
        }
        waiting.set(id, [...(waiting.get(id) || []), ...list]);
        return true;
      }).every(Boolean);
    }
    const wasOf = (id) => nodes.get(id)?.data || removed.get(id) || { type: 'paragraph' };
    function revive(id, ops, after) {
      const n = nodes.get(id), was = wasOf(id), focused = id === focusId, p = session.take(id);
      const list = p ? [...ops, { fields: { runs: p.runs }, base: { runs: p.base } }] : ops.slice();
      if (tableTimers.has(id)) {
        clearTimeout(tableTimers.get(id));
        tableTimers.delete(id);
        list.push({ fields: { rows: readTable(id) }, base: { rows: gridOf(n.shown) } });
      }
      const typed = D.typedText(list), el = typed?.runs && focused ? textEl(id) : null, c = el && caretIn(el);
      const offset = c ? D.movedOffset(D.domToRuns(el), typed.runs, c.end) : null;
      nodes.delete(id);
      if (focused) focusId = null;
      if (!typed) {
        render(live.state);
        return null;
      }
      const bs = D.ordered(live.state), nid = newId();
      const { type, level, checked, tone, lang, fold, who, due, status, newer } = was;
      send(D.placeOps(bs, D.backAt(bs, was.at, after), { type, ...(level ? { level } : {}), ...(checked ? { checked } : {}), ...(tone ? { tone } : {}), ...(lang ? { lang } : {}), ...(fold ? { fold } : {}), ...(who ? { who } : {}), ...(due ? { due } : {}), ...(status ? { status } : {}), ...(newer ? { newer } : {}), ...typed }, nid, keys), false);
      if (offset !== null) reveal(nid, { source: true }), select(textEl(nid), offset);
      toast(loc('Khối bạn đang sửa vừa bị người khác xoá. Phần bạn vừa gõ được giữ lại trong một khối mới.'), 6000);
      return nid;
    }

    function render(next, force) {
      state = isObj(next) ? next : {};
      if (moved && !session.composing) land();
      const mode = `${canEdit()}|${member()}|${canWrite()}|${canComment()}`;
      if (focusId && !moved) syncFocused(mode);
      const counts = openCounts(), editKey = mode, all = blocks(), seen = new Set(all.map((b) => b.id));
      let ghost = null, dropped = false;
      painting = true;
      try {
        const tocKey = JSON.stringify(D.tocItems(all));
        for (const [id, n] of nodes) {
          if (seen.has(id)) continue;
          if (id === focusId && (session.composing || moved || hasPending(id) || live.outbox.unsent().has(id))) {
            ghost = n.el;
            continue;
          }
          if (id === focusId) {
            toast(loc('Khối bạn đang sửa vừa bị người khác xoá'));
            focusId = null;
            dropped = true;
          }
          removed.set(id, n.data);
          n.el.remove();
          nodes.delete(id);
        }
        let num = 0, cur = list.firstChild;
        for (const b of all) {
          if (cur && cur === ghost) cur = cur.nextSibling;
          num = b.type === 'number' ? num + 1 : 0;
          const key = JSON.stringify(b) + '|' + num + '|' + (counts.get(b.id) || 0) + '|' + editKey + (b.type === 'toc' ? tocKey : '');
          let n = nodes.get(b.id);
          const kept = n && b.id === focusId && n.edit === editKey;
          if (!n || (!kept && (force || n.key !== key))) {
            const el = build(b, num, counts.get(b.id) || 0), held = n?.el.contains(document.activeElement) ? document.activeElement.dataset.pk : null;
            if (n?.el === cur) cur = el;
            if (n?.el.isConnected) n.el.replaceWith(el);
            if (held) pollUI.focus(held, el);
            nodes.set(b.id, n = { el, key, shown: b.type === 'table' ? b.rows : D.normalize(b.runs), edit: editKey });
          } else if (n.key !== key) n.stale = key;
          n.data = b;
          while (kept && cur && n.el !== cur) {
            const nx = cur.nextSibling;
            list.append(cur);
            cur = nx;
          }
          if (n.el === cur) cur = cur.nextSibling;
          else list.insertBefore(n.el, cur);
        }
        while (cur) {
          const nx = cur.nextSibling;
          if (cur !== ghost) cur.remove();
          cur = nx;
        }
      } finally {
        painting = false;
      }
      decorate();
      paintTasks();
      paintDecisions();
      applyFolds();
      if (pick && !nodes.has(pick.id)) closePick();
      if (landing) {
        const [id, start, end] = landing, el = textEl(id);
        landing = null;
        if (el) reveal(id, { source: true }), select(el, start, end);
      }
      if (dropped) sendPresence();
      emptyBtn.hidden = !canEdit() || all.length > 0;
      paintWho();
      if (panelBlock) paintPanel();
      paintSuggest();
      findUI?.changed();
      paintDeck();
    }

    let deck = null;
    const canPresent = () => Boolean(SELF) && !EMBEDDED && !drafting && !final;
    function paintDeck() {
      deckBtn.hidden = !canPresent() || !blocks().length;
      if (canPresent()) deck?.changed();
      else deck?.close();
    }
    const styles = new Map();
    function loadStyle(file) {
      if (!styles.has(file)) styles.set(file, new Promise((ok, fail) => {
        const link = document.createElement('link');
        link.rel = 'stylesheet';
        link.href = new URL(file, SELF).href;
        link.onload = ok;
        link.onerror = () => { link.remove(); styles.delete(file); fail(new Error(file)); };
        document.head.append(link);
      }));
      return styles.get(file);
    }
    let deckReady = null;
    function loadDeck() {
      const files = ['slides@1.js', 'doc-present@1.js', ...(window.DocShared ? [] : ['doc-shared@1.js'])];
      return deckReady ??= Promise.all([loadStyle('doc-present@1.css'), loadDecision(), ...files.map(loadScript)]).then(() => {
        deck = window.DocPresent.create({ h, button, root, blocks, toast, paintRuns, shared: shareUI, poll: buildPoll, decision: viewDecision, embed: (box, b) => window.PageEmbed?.mount(box, { page: b.page, chart: str(b.chart), member: member(), slides: true }),
          member, toc: buildToc, load: loadScript, closed: () => deckBtn.focus() });
      }, () => { deckReady = null; });
    }
    if (SELF) setTimeout(() => { if (!EMBEDDED && !final) loadDeck(); }, AHEAD_MS);
    deckBtn.addEventListener('click', async () => {
      await loadDeck();
      if (!deck) toast(loc('Không tải được phần trình chiếu. Hãy tải lại trang.'));
      else if (canPresent()) deck.open();
    });

    let taskUI = null, awayDays = {};
    const canGive = () => canEdit() && !suggesting();
    function paintTasks() {
      if (!taskUI) return void (blocks().some((b) => b.type === 'check') && loadTask());
      const outer = painting;
      painting = true;
      try {
        taskUI.paint();
      } finally {
        painting = outer;
      }
    }
    function loadTask() {
      if (!SELF || scripts.has('doc-task@1.js')) return scripts.get('doc-task@1.js');
      return loadScript('doc-task@1.js').then(() => {
        taskUI = window.DocTask.create({ h, button, root, nodes, block, canEdit: canGive, people: () => (peopleKnown ? people : null), away: (who, due) => (canGive() && awayDays[who]?.[due]) || 0,
          patch: (id, fields) => { flushAll(); send([{ op: 'patch', coll: 'blocks', id, fields }]); } });
        render(state, true);
        syncTools();
      }, () => toast(loc('Không tải được phần giao việc. Hãy tải lại trang.')));
    }

    let decisionUI = null, decisionsShared = false;
    function paintDecisions() {
      if (!decisionUI) return void (blocks().some(D.isDecision) && loadDecision());
      const outer = painting;
      painting = true;
      try {
        decisionUI.paint();
      } finally {
        painting = outer;
      }
    }
    function viewDecision(b, body, unnamed) {
      if (decisionUI) return decisionUI.view(b, body, unnamed);
      if (!D.isDecision(b)) return;
      decisionsShared = true;
      loadDecision();
    }
    function loadDecision() {
      if (!SELF || scripts.has('doc-decision@1.js')) return scripts.get('doc-decision@1.js');
      return loadScript('doc-decision@1.js').then(() => {
        decisionUI = window.DocDecision.create({ h, button, root, nodes, block, blocks, canEdit: canGive, member: () => member() && !EMBEDDED, people: () => (peopleKnown ? people : null),
          changed: () => render(state, decisionsShared), go: (id) => { wantBlock = id; goBlock(); },
          patch: (id, fields) => { flushAll(); send([{ op: 'patch', coll: 'blocks', id, fields }]); } });
        render(state, decisionsShared);
      }, () => toast(loc('Không tải được phần quyết định. Hãy tải lại trang.')));
    }
    function retyped(was, op) {
      if (was.type === 'check' && (was.who || was.due) && op.fields?.type && D.isDecision(op.fields)) toast(loc('Dòng này thành quyết định nên người làm và hạn đã được bỏ. Nhấn Ctrl+Z để lấy lại.'), 6000);
      if (D.isDecision(was) && D.hasFacts(was) && op.fields?.type && !D.isDecision(op.fields)) toast(loc('Khối này không còn là quyết định nên người, ngày và trạng thái đã được bỏ. Nhấn Ctrl+Z để lấy lại.'), 6000);
    }

    function decorate() {
      const els = [...list.querySelectorAll('.dc-code')];
      if (!codeUI) return void (els.length && loadCode());
      for (const el of els) if (nodes.has(el.dataset.id)) el.dataset.lang = str(nodes.get(el.dataset.id).data.lang);
      const outer = painting;
      painting = true;
      try {
        codeUI.sync(els, canEdit() && !suggesting());
      } finally {
        painting = outer;
      }
    }
    function loadCode() {
      if (!SELF || scripts.has('doc-code@1.js')) return;
      Promise.all(['text-marks@1.js', 'doc-code@1.js'].map(loadScript)).then(() => {
        codeUI = window.DocCode.create({ h, button, toast, load: loadScript });
        decorate();
      }, () => toast(loc('Không tải được phần tô màu mã. Hãy tải lại trang.')));
    }

    let findUI = null, finding = null, findLost = false;
    const loadFind = () => (finding ??= FIND_FILES.reduce((p, f) => p.then(() => loadScript(f)), Promise.resolve()).then(() => {
      findUI = window.DocFind.create({
        root, nodes, history, blocks, textEl, cellEl, reveal, toast, canEdit, canWrite, suggesting, newId,
        state: () => state, live: () => live, flush: flushAll, undo: () => travel(false), focus: focusAt,
        unitNow: (u) => { const b = block(u.id); return D.runsText(u.cell ? b?.rows?.[u.cell[0]]?.[u.cell[1]] : b?.runs); },
        send(ops) {
          for (const o of ops) nodes.delete(o.id);
          focusId = null;
          return send(ops, false);
        },
        leave() {
          const el = document.activeElement, text = String(getSelection() || ''), at = here();
          flushAll();
          return { ...at, el, text: text.includes('\n') ? '' : text };
        },
        back: (was) => (was.id && textEl(was.id) ? focusAt(was.id, null, was.start, was.end) : (was.el?.isConnected ? was.el : findBtn).focus?.()),
      });
    }).catch(() => { finding = null; }));
    function focusAt(id, cell, start, end) {
      const el = cell ? cellEl(id, ...cell) : textEl(id);
      if (el) reveal(id, { source: true }), select(el, start, end);
    }
    async function openFind() {
      await loadFind();
      if (findUI) findUI.show();
      else findLost = true, toast(loc('Không tải được phần tìm kiếm. Hãy tải lại trang.'));
    }
    if (SELF) setTimeout(loadFind, AHEAD_MS);
    findBtn.addEventListener('pointerdown', (e) => e.preventDefault());
    findBtn.addEventListener('click', openFind);
    document.addEventListener('keydown', (e) => {
      if (!SELF || !ready || findLost || e.defaultPrevented || e.altKey || e.shiftKey || !(e.ctrlKey || e.metaKey) || String(e.key).toLowerCase() !== 'f') return;
      if (findUI?.open && findUI.el.contains(document.activeElement)) return;
      e.preventDefault();
      openFind();
    });

    const HIDDEN = 'onbeforematch' in document.head ? 'until-found' : '';
    const isShut = (id) => nodes.get(id)?.el.hasAttribute('hidden');
    function applyFolds() {
      const all = blocks();
      if (!folds.size && !all.some((b) => b.type === 'heading' && b.fold)) return;
      for (const b of all) {
        if (b.type !== 'heading' || !b.fold) folds.delete(b.id);
        else if (!folds.has(b.id)) folds.set(b.id, final || b.fold !== 'closed');
      }
      for (const [id, over] of D.foldsOver(all)) {
        const el = nodes.get(id)?.el;
        if (!el) continue;
        if (id !== focusId && over.some((x) => !folds.get(x))) el.setAttribute('hidden', HIDDEN);
        else el.removeAttribute('hidden');
        el.querySelector('.dc-fold')?.setAttribute('aria-expanded', String(folds.get(id) === true));
      }
    }
    function setFold(id, open) {
      folds.set(id, open);
      applyFolds();
    }
    function reveal(id, { own = false, source = false } = {}) {
      const shut = [...(D.foldsOver(blocks()).get(id) || []), ...(own ? [id] : [])].filter((x) => folds.get(x) === false);
      for (const x of shut) folds.set(x, true);
      if (shut.length) applyFolds();
      if (source && nodes.has(id)) codeUI?.openSource(nodes.get(id).el);
    }
    list.addEventListener('beforematch', (e) => {
      const id = blockOf(e.target);
      if (id) reveal(id);
    });

    function paintWho() {
      const by = new Map();
      for (const p of peers.values()) for (const id of p.sel) by.set(id, [...(by.get(id) || []), p.by]);
      for (const [id, n] of nodes) {
        const w = n.el.querySelector(':scope > .dc-who'), who = by.get(id) || [];
        w.replaceChildren(...who.map((p) => {
          const t = h('span', 'dc-tag', null, loc(`{0} đang sửa`, str(p?.name) || loc('Ai đó')));
          if (/^#[0-9a-fA-F]{6}$/.test(str(p?.color))) t.style.background = p.color;
          return t;
        }));
        n.el.classList.toggle('dc-busy', who.length > 0);
      }
    }
    function onPresence(p) {
      if (p.gone) peers.delete(p.client);
      else peers.set(p.client, { by: p.by, sel: Array.isArray(p.selection) ? p.selection.filter((s) => typeof s === 'string') : [], t: Date.now() });
      paintWho();
    }
    setInterval(() => {
      let n = 0;
      for (const [c, p] of peers) if (Date.now() - p.t > PEER_TTL) peers.delete(c), n++;
      if (n) paintWho();
    }, 10000);
    const sendPresence = () => { if (canEdit()) live.presence({ selection: focusId ? [focusId] : [] }); };

    function blockOf(node) {
      const el = node?.closest?.('.dc-block');
      return el && list.contains(el) ? el.dataset.id : null;
    }

    function readTable(id) {
      const el = nodes.get(id)?.el;
      if (!el) return null;
      return [...el.querySelectorAll('tr')].map((tr) => [...tr.children].map((td) => D.domToRuns(td)));
    }
    function tableInput(id) {
      clearTimeout(tableTimers.get(id));
      tableTimers.set(id, setTimeout(() => flushTable(id), 300));
    }
    function flushTable(id) {
      if (!tableTimers.has(id)) return;
      clearTimeout(tableTimers.get(id));
      tableTimers.delete(id);
      const rows = readTable(id), n = nodes.get(id);
      if (!rows) return;
      const base = { rows: gridOf(n.shown) };
      n.shown = rows;
      send([{ op: 'patch', coll: 'blocks', id, fields: { rows }, base }]);
    }
    function tableAct(id, act) {
      flushTable(id);
      const b = block(id), rows = (b?.rows || []).map((r) => r.slice());
      if (!b) return;
      const cols = Math.max(1, ...rows.map((r) => r.length));
      if (act === 'row+' && rows.length < 100) rows.push(Array.from({ length: cols }, () => []));
      if (act === 'col+' && cols < 20) rows.forEach((r) => { while (r.length <= cols) r.push([]); });
      if (act === 'row-' && rows.length > 1) rows.pop();
      if (act === 'col-' && cols > 1) rows.forEach((r) => r.splice(cols - 1));
      apply([{ op: 'patch', coll: 'blocks', id, fields: { rows } }]);
    }

    function insertBlock(data) {
      flushAll();
      const bs = blocks(), found = lastSel ? bs.findIndex((b) => b.id === lastSel.id) : -1, at = found < 0 ? bs.length : found + 1;
      const id = newId(), ops = D.placeOps(bs, at, data, id, keys);
      if (D.isText(data.type) && !data.poll) return apply(ops, { id, offset: 0 });
      if (at < bs.length) return apply(ops), nodes.get(id)?.el.querySelector('.dc-cell')?.focus();
      const after = newId(), next = D.ordered(window.Live.applyOps(state, ops).state);
      apply([...ops, ...D.placeOps(next, next.length, { type: 'paragraph' }, after, keys)], { id: after, offset: 0 });
    }

    function toggle(mark) {
      const id = focusId, el = textEl(id), c = el && caretIn(el);
      if (!c || c.start === c.end) return;
      session.flush(id);
      const runs = mark === 'a' ? linkRuns(id, c) : D.toggleMark(block(id)?.runs, c.start, c.end, mark);
      if (runs) apply([{ op: 'patch', coll: 'blocks', id, fields: { runs } }], { id, start: c.start, end: c.end });
    }
    function linkRuns(id, c) {
      const b = block(id), had = D.hasMark(b?.runs, c.start, c.end, 'a');
      const href = prompt(had ? loc('Địa chỉ liên kết (để trống để bỏ liên kết)') : loc('Địa chỉ liên kết (https://…)'), 'https://');
      if (href === null) return null;
      if (href.trim() && !D.validHref(href.trim())) return toast(loc('Liên kết chỉ nhận http, https hoặc mailto')), null;
      return D.setLink(b?.runs, c.start, c.end, href.trim());
    }

    function enter(id) {
      const el = textEl(id), c = caretIn(el), b = block(id);
      if (!c || !b) return;
      if (b.type === 'code') return void document.execCommand('insertText', false, '\n');
      session.flush(id);
      let runs = D.normalize(block(id).runs);
      if (c.start === c.end && c.start === 0 && runs.length && (D.isDecision(b) || (b.type === 'check' && (b.who || b.due)))) {
        const bs = blocks();
        return apply(D.placeOps(bs, bs.findIndex((x) => x.id === id), { type: b.type === 'check' ? 'check' : 'paragraph' }, newId(), keys), { id, offset: 0 });
      }
      const cut = c.end > c.start;
      if (cut) runs = D.concatRuns(D.sliceRuns(runs, 0, c.start), D.sliceRuns(runs, c.end));
      const bs = blocks().map((x) => (x.id === id ? { ...x, runs } : x));
      const r = D.split(bs, id, c.start, newId(), keys);
      if (r) apply([...(cut ? [{ op: 'patch', coll: 'blocks', id, fields: { runs } }] : []), ...r.ops], r.focus);
    }
    function backspace(id) {
      flushAll();
      const bs = blocks(), prev = bs[bs.findIndex((b) => b.id === id) - 1];
      const r = D.merge(bs, id), was = block(id);
      if (prev && isShut(prev.id) && r?.ops.some((o) => o.id === prev.id || o.to === prev.id)) return reveal(prev.id);
      if (!r) return;
      apply(r.ops, r.focus);
      retyped(was, r.ops[0]);
      if (r.ops[0].op === 'join' && (was.who || was.due)) toast(loc('Dòng vừa gộp không còn người làm và hạn của nó. Nhấn Ctrl+Z để lấy lại.'), 6000);
    }
    function deleteBeforeTask(id) {
      if (D.lengthOf(D.domToRuns(textEl(id)))) return false;
      flushAll();
      const bs = blocks(), next = bs[bs.findIndex((b) => b.id === id) + 1];
      if (!next || !D.hasFacts(next)) return false;
      const r = D.merge(bs, next.id);
      if (r?.ops[0].op !== 'delete') return false;
      if (isShut(next.id)) reveal(next.id);
      apply(r.ops, r.focus);
      return true;
    }
    function moveBlock(id, dir) {
      flushAll();
      const bs = blocks(), i = bs.findIndex((b) => b.id === id), j = i + dir;
      if (i < 0 || j < 0 || j >= bs.length) return;
      if (folds.get(id) === false && isShut(bs[i + 1]?.id)) return reveal(id, { own: true });
      const rest = bs.filter((b) => b.id !== id);
      const c = caretIn(textEl(id)) || { start: 0 };
      apply(D.moveOps(rest, j, id, keys), { id, offset: c.start });
    }
    function focusNear(id, dir) {
      const bs = blocks().filter((b) => D.isText(b.type) && !isShut(b.id));
      const i = bs.findIndex((b) => b.id === id), n = bs[i + dir];
      const el = n && textEl(n.id);
      if (el) reveal(n.id, { source: true }), select(el, dir < 0 ? D.lengthOf(n.runs) : 0);
      return Boolean(el);
    }

    list.addEventListener('keydown', (e) => {
      if (pick && session.blocksKey(e) && pick.ui.key(e)) return;
      const id = blockOf(e.target), tx = e.target.closest?.('.dc-text'), key = e.key.toLowerCase();
      if (id && e.target.closest?.('.dc-text, .dc-cell, .dc-pollbox') && (e.ctrlKey || e.metaKey) && !e.altKey && (key === 'z' || (key === 'y' && !e.shiftKey))) {
        e.preventDefault();
        return travel(key === 'y' || e.shiftKey);
      }
      if (id && e.key === 'Enter' && e.target.closest?.('.dc-cell')) return e.preventDefault();
      if (!id || !tx || !canWrite()) return;
      const mod = e.ctrlKey || e.metaKey, sg = suggesting();
      if (mod && !e.shiftKey && !e.altKey && ['b', 'i', 'e', 'k'].includes(e.key.toLowerCase())) {
        e.preventDefault();
        return sg ? undefined : toggle({ b: 'b', i: 'i', e: 'c', k: 'a' }[e.key.toLowerCase()]);
      }
      if (e.altKey && e.shiftKey && (e.key === 'ArrowUp' || e.key === 'ArrowDown')) {
        e.preventDefault();
        return sg ? undefined : moveBlock(id, e.key === 'ArrowUp' ? -1 : 1);
      }
      if (!session.blocksKey(e)) return;
      const c = caretIn(tx);
      if (e.key === 'Enter' && (e.shiftKey || sg)) {
        e.preventDefault();
        document.execCommand('insertText', false, '\n');
      } else if (e.key === 'Enter') {
        e.preventDefault();
        enter(id);
      } else if (e.key === 'Backspace' && c && c.start === 0 && c.end === 0) {
        e.preventDefault();
        if (!sg) backspace(id);
      } else if (e.key === 'Delete' && !sg && canEdit()) {
        if (deleteBeforeTask(id)) e.preventDefault();
      } else if (e.key === 'ArrowUp' && c && c.start === 0 && c.end === 0) {
        if (focusNear(id, -1)) e.preventDefault();
      } else if (e.key === 'ArrowDown' && c && c.start === D.lengthOf(D.domToRuns(tx)) && c.start === c.end) {
        if (focusNear(id, 1)) e.preventDefault();
      }
    });
    list.addEventListener('beforeinput', (e) => {
      const id = blockOf(e.target), tx = e.target.closest?.('.dc-text, .dc-cell');
      if (!id || !tx) return;
      if (e.inputType === 'historyUndo' || e.inputType === 'historyRedo') {
        e.preventDefault();
        return travel(e.inputType === 'historyRedo');
      }
      if (e.inputType === 'insertFromDrop' || e.inputType === 'insertFromPasteAsQuotation') return e.preventDefault();
      if (tx.classList.contains('dc-cell') && (e.inputType === 'insertParagraph' || e.inputType === 'insertLineBreak')) return e.preventDefault();
      if (!tx.classList.contains('dc-text') || e.isComposing || session.composing) return;
      const sg = suggesting();
      forward = /Forward$/.test(e.inputType);
      if (e.inputType === 'formatBold' || e.inputType === 'formatItalic') {
        e.preventDefault();
        return sg ? undefined : toggle(e.inputType === 'formatBold' ? 'b' : 'i');
      }
      if (e.inputType === 'insertParagraph') {
        e.preventDefault();
        return sg ? void document.execCommand('insertText', false, '\n') : enter(id);
      }
      if (e.inputType === 'insertLineBreak') {
        e.preventDefault();
        return void document.execCommand('insertText', false, '\n');
      }
      const c = caretIn(tx);
      if (e.inputType === 'deleteContentBackward' && c && c.start === 0 && c.end === 0) {
        e.preventDefault();
        if (!sg) backspace(id);
      }
      if (e.inputType === 'deleteContentForward' && !sg && deleteBeforeTask(id)) e.preventDefault();
    });
    list.addEventListener('compositionstart', () => session.compositionStart());
    list.addEventListener('compositionend', (e) => {
      const id = blockOf(e.target);
      if (!id) return void session.compositionEnd(null);
      if (e.target.closest?.('.dc-cell')) {
        session.compositionEnd(null);
        tableInput(id);
      } else if (session.compositionEnd(id) && !suggesting() && !waiting.has(id)) shortcutCheck(id);
      settleComposed(id);
      if (nodes.has(id)) codeUI?.typed(nodes.get(id).el);
      if (nodes.has(id) && !suggesting() && !e.target.closest?.('.dc-cell')) linkCheck(id);
    });
    function settleComposed(id) {
      const lost = waiting.get(id), n = nodes.get(id);
      waiting.delete(id);
      if (lost) return void revive(id, lost);
      if (!n?.late && !moved && block(id)) return;
      if (n) n.late = false;
      flushEdit(id);
      render(live.state);
    }
    function shortcutCheck(id) {
      const el = textEl(id);
      if (!el || !D.shortcut({ ...block(id), runs: D.domToRuns(el) })) return;
      flushEdit(id);
      const at = focusId || id, b = block(at), op = b && D.shortcut(b);
      if (op) apply([op], { id: at, offset: 0 });
    }
    list.addEventListener('input', (e) => {
      const id = blockOf(e.target);
      if (!id || !canWrite() || e.target.closest?.('.dc-pollbox')) return;
      if (e.target.closest?.('.dc-cell')) return void (canEdit() && !(session.composing || e.isComposing) && tableInput(id));
      if (e.target.classList?.contains('dc-alt')) return void (canEdit() && altInput(id, e.target));
      const sg = suggesting();
      if (session.input(id, e.isComposing, forward) && !sg) shortcutCheck(id);
      forward = false;
      if (nodes.has(id)) codeUI?.typed(nodes.get(id).el);
      if (!e.isComposing && !sg) linkCheck(id);
    });
    const altTimers = new Map();
    function altInput(id, inp) {
      clearTimeout(altTimers.get(id));
      altTimers.set(id, setTimeout(() => send([{ op: 'patch', coll: 'blocks', id, fields: { alt: inp.value.slice(0, 300) } }]), 400));
    }
    function pasteTask(id, html, text) {
      const task = taskUI?.paste(html, text, id) || decisionUI?.paste(html, text, id);
      if (!task) return false;
      if (task.lost) toast(task.fields.tone ? loc('Người quyết định không xem được trang này nên khối vừa dán không ghi tên.') : loc('Người được giao không xem được trang này nên dòng vừa dán không giao cho ai.'), 6000);
      apply([{ op: 'patch', coll: 'blocks', id, fields: task.fields }], { id, offset: text.length });
      return true;
    }
    for (const type of ['copy', 'cut']) {
      list.addEventListener(type, (e) => {
        const id = blockOf(e.target), tx = e.target.closest?.('.dc-text');
        if (!id || !tx || !canGive()) return;
        session.flush(id);
        const c = caretIn(tx), decided = Boolean(decisionUI?.copy(e, id, c));
        if (!(decided || taskUI?.copy(e, id, c)) || type === 'copy') return;
        apply([{ op: 'patch', coll: 'blocks', id, fields: { runs: [], who: null, due: null, ...(decided ? { status: null, newer: null } : {}) } }], { id, offset: 0 });
      });
    }
    list.addEventListener('paste', (e) => {
      const id = blockOf(e.target), tx = e.target.closest?.('.dc-text, .dc-cell, .dc-alt');
      if (!id || !tx || tx.classList.contains('dc-alt')) return;
      e.preventDefault();
      const text = e.clipboardData?.getData('text/plain') || '';
      if (!text || !canWrite()) return;
      if (suggesting()) return void (tx.classList.contains('dc-text') && document.execCommand('insertText', false, text));
      if (!canEdit()) return;
      if (tx.classList.contains('dc-text')) {
        const html = e.clipboardData.getData('text/html') || '';
        const load = !SELF ? null : !taskUI && html.includes('data-doc-task=') ? loadTask : !decisionUI && html.includes('data-doc-decision=') ? loadDecision : null;
        if (load) {
          const put = () => { if (!pasteTask(id, html, text)) document.execCommand('insertText', false, text); };
          return void load().then(put, put);
        }
        if (pasteTask(id, html, text)) return;
      }
      const b = block(id);
      if (tx.classList.contains('dc-cell') || b?.type === 'code' || !text.includes('\n')) {
        return void document.execCommand('insertText', false, tx.classList.contains('dc-cell') ? text.replace(/\s*\n\s*/g, ' ') : text);
      }
      session.flush(id);
      const c = caretIn(tx) || { start: 0, end: 0 }, r = D.pasteOps(blocks(), id, c.start, c.end, text, newId, keys);
      if (r) apply(r.ops, r.focus);
    });
    list.addEventListener('change', (e) => {
      const id = blockOf(e.target);
      if (id && e.target.classList.contains('dc-lang') && canEdit()) send([{ op: 'patch', coll: 'blocks', id, fields: { lang: e.target.value || null } }]);
      if (id && e.target.classList.contains('dc-cbx')) send([{ op: 'patch', coll: 'blocks', id, fields: { checked: e.target.checked ? 1 : null } }]);
    });
    list.addEventListener('click', (e) => {
      const act = e.target.closest?.('[data-act]')?.dataset.act, id = blockOf(e.target);
      if (!act || !id) {
        const a = e.target.closest?.('a[href]');
        if (a && canEdit() && (e.ctrlKey || e.metaKey)) open(a.href, '_blank', 'noopener');
        return;
      }
      if (act === 'comments') openPanel(id);
      else if (act === 'task') taskUI?.open(id);
      else if (act === 'decision') decisionUI?.open(id);
      else if (act === 'fold') setFold(id, !folds.get(id));
      else if (act === 'delete') apply([{ op: 'delete', coll: 'blocks', id }]);
      else tableAct(id, act);
    });
    list.addEventListener('focusin', (e) => {
      const id = blockOf(e.target);
      if (!id || id === focusId) return;
      if (block(id)?.poll) return lastSel = { id }, syncTools();
      focusId = id;
      sendPresence();
      syncTools();
    });
    list.addEventListener('focusout', (e) => {
      const id = blockOf(e.target);
      if (painting || !id || (e.relatedTarget && blockOf(e.relatedTarget) === id)) return;
      session.flush(id);
      flushTable(id);
      closePick();
      if (focusId === id) focusId = null;
      const n = nodes.get(id);
      if (n?.stale || !block(id)) render(live.state);
      else applyFolds();
      sendPresence();
    });
    document.addEventListener('selectionchange', () => {
      const s = getSelection(), id = s && s.rangeCount ? blockOf(s.anchorNode?.parentElement || s.anchorNode) : null;
      if (id) lastSel = { id };
      if (id) syncTools();
    });
    function syncTools() {
      const b = lastSel && block(lastSel.id);
      if (!b) return;
      typeSel.value = b.poll ? 'poll' : b.type === 'heading' ? 'h' + b.level : toneOf(b) ? 'q-' + b.tone : D.isText(b.type) ? b.type : 'paragraph';
      foldSel.hidden = b.type !== 'heading';
      foldSel.value = str(b.fold);
      tkBtn.hidden = b.type !== 'check';
      typeSel.disabled = !D.isText(b.type);
    }

    tkBtn.addEventListener('click', () => lastSel && taskUI?.open(lastSel.id));
    for (const b of [tkBtn, bBtn, iBtn, cBtn, aBtn, tBtn, imBtn, hrBtn, emBtn, tocBtn, plBtn, mdBtn, sgBtn]) b.addEventListener('pointerdown', (e) => e.preventDefault());
    tocBtn.addEventListener('click', () => insertBlock({ type: 'toc' }));
    plBtn.addEventListener('click', async () => {
      const at = lastSel, poll = await askPoll('');
      if (!poll || !canGive()) return;
      lastSel = at;
      insertBlock({ type: 'quote', poll });
    });
    async function turnIntoPoll(id) {
      const poll = await askPoll(D.runsText(D.baseRuns(block(id).runs))), clear = poll && await pollUI.free(id, poll), b = block(id);
      if (clear && canGive() && b && D.isText(b.type)) apply([{ ...D.retype(b, 'quote'), fields: { ...D.retype(b, 'quote').fields, ...(b.who ? { who: null } : {}), ...(b.due ? { due: null } : {}), poll } }]);
      syncTools();
    }
    sgBtn.addEventListener('click', () => {
      if (!canEdit()) return;
      session.flush();
      sgOn = !sgOn;
      syncMode();
    });
    sgList.addEventListener('click', () => (sgOpen ? closeSuggest() : openSuggest()));
    bBtn.addEventListener('click', () => toggle('b'));
    iBtn.addEventListener('click', () => toggle('i'));
    cBtn.addEventListener('click', () => toggle('c'));
    aBtn.addEventListener('click', () => toggle('a'));
    hrBtn.addEventListener('click', () => insertBlock({ type: 'divider' }));
    emBtn.addEventListener('click', () => {
      if (!window.PageEmbed) return toast(loc('Chưa tải xong, hãy thử lại'));
      const r = emBtn.getBoundingClientRect();
      window.PageEmbed.picker({ x: r.left, y: r.bottom + 4, input: true, label: loc('Nhúng trang'), onPick: embedPicked });
    });
    tBtn.addEventListener('click', () => insertBlock({ type: 'table', rows: [0, 1, 2].map(() => [[], [], []]) }));
    imBtn.addEventListener('click', () => fileIn.click());
    emptyBtn.addEventListener('click', () => { lastSel = null; insertBlock({ type: 'paragraph' }); });
    typeSel.addEventListener('change', () => {
      const b = lastSel && block(lastSel.id);
      if (!b || !D.isText(b.type)) return;
      const v = typeSel.value, tone = v.startsWith('q-') ? v.slice(2) : '', h1 = /^h([1-3])$/.exec(v);
      session.flush(b.id);
      if (v === 'poll') return void turnIntoPoll(b.id);
      const cur = block(b.id), extra = h1 ? { level: Number(h1[1]) } : tone ? { tone } : v === 'check' && cur.checked === 1 ? { checked: 1 } : {};
      const op = D.retype(cur, h1 ? 'heading' : tone ? 'quote' : v, extra);
      apply([op], { id: b.id, offset: D.lengthOf(cur.runs) });
      retyped(cur, op);
    });
    foldSel.addEventListener('change', () => {
      const b = lastSel && block(lastSel.id), fold = foldSel.value;
      if (b?.type !== 'heading') return;
      folds.set(b.id, fold !== 'closed');
      apply([{ op: 'patch', coll: 'blocks', id: b.id, fields: { fold: fold || null } }], { id: b.id, offset: D.lengthOf(b.runs) });
    });
    mdBtn.addEventListener('click', () => {
      session.flush();
      const a = document.createElement('a');
      a.href = URL.createObjectURL(new Blob([D.toMarkdown(blocks(), people)], { type: 'text/markdown;charset=utf-8' }));
      a.download = (document.title || 'tai-lieu').replace(/[\\/:*?"<>|]+/g, ' ').trim() + '.md';
      a.click();
      setTimeout(() => URL.revokeObjectURL(a.href), 10000);
    });
    fileIn.addEventListener('change', async () => {
      const f = fileIn.files?.[0];
      fileIn.value = '';
      if (!f) return;
      const src = await imageSrc(f).catch(() => '');
      if (!src) return toast(loc('Không đọc được ảnh hoặc ảnh quá lớn (tối đa 200 KB sau khi nén)'));
      insertBlock({ type: 'image', src, alt: f.name.replace(/\.[^.]+$/, '').slice(0, 300) });
    });
    function readURL(blob) {
      return new Promise((ok, fail) => {
        const r = new FileReader();
        r.onload = () => ok(String(r.result));
        r.onerror = fail;
        r.readAsDataURL(blob);
      });
    }
    async function imageSrc(f) {
      const raw = await readURL(f);
      if (raw.length <= IMG_MAX && IMG_SRC.test(raw)) return raw;
      if (f.type === 'image/svg+xml') return '';
      const img = new Image();
      await new Promise((ok, fail) => { img.onload = ok; img.onerror = fail; img.src = raw; });
      for (const edge of [IMG_EDGE, 1200, 800, 500]) {
        const k = Math.min(1, edge / Math.max(img.naturalWidth, img.naturalHeight));
        const cv = document.createElement('canvas');
        cv.width = Math.max(1, Math.round(img.naturalWidth * k));
        cv.height = Math.max(1, Math.round(img.naturalHeight * k));
        cv.getContext('2d').drawImage(img, 0, 0, cv.width, cv.height);
        for (const q of [0.85, 0.7, 0.5]) {
          const out = cv.toDataURL('image/jpeg', q);
          if (out.length <= IMG_MAX) return out;
        }
      }
      return '';
    }

    function syncMode() {
      const sg = suggesting();
      root.classList.toggle('dc-suggesting', sg);
      sgBtn.hidden = !canWrite() || drafting;
      root.classList.toggle('dc-drafting', drafting);
      pollUI?.paint();
      draftUI?.sync?.({ canEdit: Boolean(me?.canDraft) && !EMBEDDED, has: hasDraft, drafting });
      sgBtn.disabled = !canEdit();
      sgBtn.setAttribute('aria-pressed', String(sg));
      roEl.textContent = canSuggest() ? loc('Chỉ đề xuất') : me?.locked ? loc('Đã chốt') : loc('Chỉ xem');
      roEl.hidden = canEdit() || final;
      tools.hidden = !canEdit() || sg;
      if (codeUI) decorate();
      if (taskUI) paintTasks();
      findUI?.changed();
    }
    function openSuggest() {
      closePanel();
      sgOpen = true;
      sgPanel.hidden = false;
      root.classList.add('dc-paneled');
      paintSuggest();
    }
    function closeSuggest() {
      sgOpen = false;
      sgPanel.hidden = true;
      if (!panelBlock) root.classList.remove('dc-paneled');
    }
    function settle(sid, ok) {
      session.flush();
      const ops = D.settleOps(blocks(), sid, ok);
      if (!ops.length) return;
      if (ops.some((o) => o.id === focusId)) focusId = null;
      for (const o of ops) nodes.delete(o.id);
      send(ops, false);
    }
    const quoteOf = (t) => '“' + (t.length > 160 ? t.slice(0, 160) + '…' : t) + '”';
    function paintSuggest() {
      const list = D.suggestions(blocks());
      sgList.textContent = loc(`Đề xuất ({0})`, list.length);
      sgList.hidden = !list.length && !sgOpen;
      if (!sgOpen) return;
      sgPanel.replaceChildren();
      const head = h('div', 'dc-phead', sgPanel);
      h('strong', '', head, loc('Đề xuất'));
      button('dc-tb', head, '×', loc('Đóng danh sách đề xuất')).addEventListener('click', closeSuggest);
      if (canEdit() && list.length) {
        const all = h('div', 'dc-sgacts', sgPanel);
        button('dc-link', all, loc('Chấp nhận tất cả')).addEventListener('click', () => settle(null, true));
        button('dc-link', all, loc('Từ chối tất cả')).addEventListener('click', () => settle(null, false));
      }
      const box = h('div', 'dc-sgl', sgPanel);
      if (!list.length) h('p', 'dc-toc-empty', box, loc('Chưa có đề xuất nào.'));
      for (const sg of list) {
        const it = h('div', 'dc-sgi', box);
        h('div', 'dc-by', it, `${sg.by || loc('Ai đó')}${sg.at ? ' · ' + new Date(sg.at * 1000).toLocaleString('vi-VN') : ''}`);
        h('div', '', it, sg.kind === 'insert' ? loc('Thêm ') + quoteOf(sg.inserted) : sg.kind === 'delete' ? loc('Xoá ') + quoteOf(sg.deleted)
          : 'Thay ' + quoteOf(sg.deleted) + loc(' bằng ') + quoteOf(sg.inserted));
        const acts = h('div', 'dc-sgacts', it);
        button('dc-link', acts, loc('Xem')).addEventListener('click', () => {
          reveal(sg.block, { source: true });
          nodes.get(sg.block)?.el.scrollIntoView({ block: 'center', behavior: glide() });
        });
        if (canEdit()) {
          button('dc-link', acts, loc('Chấp nhận'), loc('Chấp nhận đề xuất của ') + (sg.by || loc('Ai đó'))).addEventListener('click', () => settle(sg.id, true));
          button('dc-link', acts, loc('Từ chối'), loc('Từ chối đề xuất của ') + (sg.by || loc('Ai đó'))).addEventListener('click', () => settle(sg.id, false));
        } else if (canSuggest() && (sg.uid === me.id || sg.uid == null)) {
          button('dc-link', acts, loc('Rút lại'), loc('Rút lại đề xuất của bạn')).addEventListener('click', () => settle(sg.id, false));
        }
      }
    }
    function openPanel(id) {
      closeSuggest();
      panelBlock = id;
      panel.hidden = false;
      root.classList.add('dc-paneled');
      paintPanel(true);
    }
    function closePanel() {
      panelBlock = null;
      panel.hidden = true;
      root.classList.remove('dc-paneled');
    }
    function mentionText(text) {
      const parts = C?.mentionParts ? C.mentionParts(text, people) : [{ t: text }];
      return parts.map((p) => (p.m ? h('span', 'dc-mention', null, p.t) : document.createTextNode(p.t)));
    }
    function composer(parent, key, label, onSend) {
      const box = h('div', 'dc-compose', parent), ta = h('textarea', 'dc-ta', box), picks = h('div', 'dc-picks', box);
      ta.placeholder = label;
      ta.setAttribute('aria-label', label);
      ta.maxLength = 4000;
      ta.value = drafts.get(key) || '';
      ta.dataset.key = key;
      ta.dataset.kept = '1';
      const go = button('dc-send', box, loc('Gửi'));
      const paintPicks = () => {
        const at = C?.mentionAt && people.length ? C.mentionAt(ta.value, ta.selectionStart) : null;
        picks.replaceChildren(...(at ? C.matchPeople(people, at.q) : []).map((p) => {
          const b = button('dc-pick', null, p.name);
          b.addEventListener('pointerdown', (e) => e.preventDefault());
          b.addEventListener('click', () => {
            ta.setRangeText(p.token + ' ', at.start, ta.selectionStart, 'end');
            drafts.set(key, ta.value);
            paintPicks();
            ta.focus();
          });
          return b;
        }));
      };
      ta.addEventListener('input', () => { drafts.set(key, ta.value); paintPicks(); });
      const submit = () => {
        const text = ta.value.trim();
        if (!text) return;
        if (window.AIBridge?.isAsk(text) && !window.AIBridge.on) toast(window.AIBridge.NO_KEY, 6000);
        onSend(text);
        window.AIBridge?.thread?.(text);
        drafts.delete(key);
        ta.value = '';
        paintPicks();
      };
      go.addEventListener('click', submit);
      ta.addEventListener('keydown', (e) => { if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) e.preventDefault(), submit(); });
      return ta;
    }
    function paintPanel(focus) {
      const b = block(panelBlock);
      if (!b) return closePanel();
      const keep = panel.contains(document.activeElement) ? document.activeElement.dataset?.key : null;
      panel.replaceChildren();
      const head = h('div', 'dc-phead', panel);
      h('strong', '', head, loc('Bình luận'));
      button('dc-tb', head, '×', loc('Đóng bình luận')).addEventListener('click', closePanel);
      const quote = D.isText(b.type) ? D.runsText(b.runs) : { poll: str(b.poll?.q), image: loc('Ảnh'), table: loc('Bảng'), divider: loc('Đường kẻ') }[b.type];
      h('div', 'dc-pquote', panel, (quote || '').slice(0, 120));
      for (const t of threads(b.id)) {
        const th = h('div', 'dc-thread' + (t.resolved === 1 ? ' dc-done' : ''), panel);
        th.dataset.thread = t.id;
        for (const c of [t, ...t.replies]) {
          const row = h('div', 'dc-com', th);
          h('div', 'dc-by', row, `${str(c.by) || loc('Khách')} · ${c.at ? new Date(c.at * 1000).toLocaleString('vi-VN') : ''}`);
          h('div', 'dc-ctext', row).append(...mentionText(str(c.text)));
          C?.reactRow?.(row, c.re, me?.id, canComment(), (e) => send(C.reactOps(c.id, c.re, e, me.id)));
          if (c.uid === me.id ? canComment() : moderates() && c.uid === 0 && c.guest !== 1) {
            const del = button('dc-link', row, loc('Xoá'));
            del.addEventListener('click', () => send([{ op: 'patch', coll: 'comments', id: c.id, fields: { gone: 1 } }]));
          }
        }
        window.Remind?.button(th, t.id, 'dc-link');
        if (!canComment()) continue;
        if (moderates() || t.uid === me.id) {
          const res = button('dc-link', th, t.resolved === 1 ? loc('Mở lại') : loc('Đã xong'));
          res.addEventListener('click', () => send([{ op: 'patch', coll: 'comments', id: t.id, fields: { resolved: t.resolved === 1 ? null : 1 } }]));
        }
        composer(th, 'r:' + t.id, loc('Trả lời…'), (text) => send([{ op: 'set', coll: 'comments', id: newId(), data: { block: b.id, parent: t.id, text } }]));
      }
      if (canComment()) composer(panel, 'n:' + b.id, loc('Viết bình luận… (@ để nhắc tên)'), (text) => send([{ op: 'set', coll: 'comments', id: newId(), data: { block: b.id, text } }]));
      const ta = keep ? panel.querySelector(`[data-key="${CSS.escape(keep)}"]`) : focus ? panel.querySelector('[data-key^="n:"]') : null;
      ta?.focus();
    }
    function goThread(id) {
      const c = isObj(state.comments) ? state.comments[id] : null;
      const blockId = c && (c.parent ? state.comments[c.parent]?.block : c.block);
      if (!blockId || !nodes.has(blockId)) return;
      openPanel(blockId);
      reveal(blockId);
      nodes.get(blockId).el.scrollIntoView({ block: 'center' });
    }
    let wantThread = null, wantBlock = null;
    function goBlock() {
      const n = wantBlock && nodes.get(wantBlock);
      if (!n) return;
      reveal(wantBlock, { own: true });
      wantBlock = null;
      n.el.scrollIntoView({ block: 'center' });
      n.el.classList.add('dc-flash');
      n.el.addEventListener('animationend', () => n.el.classList.remove('dc-flash'), { once: true });
    }
    addEventListener('message', (e) => {
      if (e.source !== window.parent || window.parent === window || !isObj(e.data)) return;
      if (e.data.k === 'people' && Array.isArray(e.data.list)) {
        people = e.data.list.filter((p) => isObj(p) && typeof p.name === 'string' && typeof p.token === 'string' && p.token.startsWith('@'));
        peopleKnown = true;
        if (ready) render(state, blocks().some((b) => b.type === 'embed' && b.block));
      } else if (e.data.k === 'open-thread' && typeof e.data.id === 'string') {
        wantThread = e.data.id;
        if (ready) goThread(wantThread);
      } else if (e.data.k === 'open-block' && typeof e.data.id === 'string') {
        wantBlock = e.data.id;
        if (ready) goBlock();
      } else if (e.data.k === 'glossary' && Array.isArray(e.data.terms)) gloss(e.data.on === true, e.data.terms);
      else if (e.data.k === 'glossary-close') glossUI?.dismiss();
      else if (e.data.k === 'away' && isObj(e.data.days)) {
        awayDays = e.data.days;
        if (ready && taskUI) paintTasks();
      }
    });

    let glossUI = null, glossed = null, glossLoading = false;
    function gloss(on, terms) {
      const same = JSON.stringify(glossed) === JSON.stringify([on, terms]);
      glossed = [on, terms];
      if (glossUI) return same ? undefined : glossUI.set(on, terms);
      if (!on || !SELF || EMBEDDED || glossLoading) return;
      glossLoading = true;
      Promise.all(['text-marks@1.js', 'doc-glossary@1.js'].map(loadScript)).then(() => {
        glossUI = window.DocGlossary.create({ h, button, root, side, list });
        glossUI.set(...glossed);
      }, () => { glossLoading = false; });
    }

    function loadDraftUI() {
      if (draftUI || EMBEDDED || !me?.canDraft || !SELF) return;
      draftUI = { loading: true };
      const mount = () => {
        draftUI = window.DocDraft.mount({ h, button, root, bar, side, toast, label: (t) => LABEL[t] || loc('Khối'),
          request: (path, body) => live.request(path, body),
          flush: async () => { flushAll(); await lastSend; },
          enter: () => connectLive(true), leave: () => connectLive(false),
          focus: (id) => { wantBlock = id; goBlock(); },
          nameOf: (who) => people.find((p) => p.id === who)?.name || loc('Người không còn xem được trang') });
        syncMode();
      };
      if (window.DocDraft) return mount();
      const js = document.createElement('script');
      js.src = SELF.replace(/doc@1\.js(?:[?#].*)?$/, 'doc-draft@1.js');
      js.onload = mount;
      js.onerror = () => { draftUI = null; js.remove(); };
      document.head.append(js);
    }
    function onHello(h0, st) {
      me = live.me;
      if (!drafting) hasDraft = Boolean(h0.draft);
      final = Boolean(h0.final);
      root.classList.toggle('dc-final', final);
      ready = true;
      peers.clear();
      syncMode();
      if (!session.composing) flushAll();
      render(live.state, true);
      for (const x of sharers) x.refetch();
      pollUI?.refetch();
      loadDraftUI();
      if (wantThread) goThread(wantThread);
      if (wantBlock) goBlock();
      sendPresence();
    }
    function connectLive(draft) {
      flushAll();
      history.clear();
      removed.clear();
      const liveToken = live?.liveToken;
      live?.close();
      drafting = draft;
      hasDraft = draft;
      ready = false;
      lastSend = null;
      closePanel();
      closeSuggest();
      nodes.clear();
      list.replaceChildren();
      live = window.Live.connect({
        readOnly: EMBEDDED,
        draft,
        liveToken,
        merge: D.mergeField,
        onLost,
        onBefore,
        onHello,
        onBatch: (ops, st) => (ready ? render(st) : null),
        onSettle: (refs, st) => {
          if (ready) render(st);
          for (const x of sharers) x.settle();
          pollUI?.settle();
        },
        events: { computed: () => sharers.forEach((x) => x.refetch()), polls: () => pollUI?.changed() },
        onPresence,
        onStatus: setStatus,
        onNotice: toast,
        onLocking: flushAll,
        onGone: () => {
          me = live.me;
          const typed = session.composing || [...nodes.keys()].some(hasPending);
          flushAll();
          syncMode();
          for (const x of sharers) x.clear();
          pollUI?.clear();
          render(live.state, true);
          for (const x of sharers) x.refetch();
          pollUI?.refetch();
          if (typed && !me?.locked) toast(loc('Bạn không còn quyền sửa — các thay đổi chưa lưu đã bị huỷ'));
        },
      });
      syncMode();
    }
    addEventListener('beforeunload', flushAll);
    connectLive(false);
    window.DocUI = { get state() { return state; }, get me() { return me; }, get live() { return live; }, nodes, session, peers, reveal };
  }

  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', init);
  else init();
})();
