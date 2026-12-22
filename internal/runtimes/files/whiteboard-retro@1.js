(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const STICKY = 160, MIN_BOX = 20, GAP = 16, PAD = 24, MAX_VOTES = 20, MAX_MIN = 120, DEFAULT_MIN = 5;
  const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);
  const count = (v) => (Number.isInteger(v) && v > 0 ? v : 0);
  const rectOf = (a, b) => ({ x: Math.min(a.x, b.x), y: Math.min(a.y, b.y), w: Math.abs(a.x - b.x), h: Math.abs(a.y - b.y) });
  const clock = (ms) => {
    const s = Math.ceil(Math.max(0, ms) / 1000);
    return String(Math.floor(s / 60)).padStart(2, '0') + ':' + String(s % 60).padStart(2, '0');
  };

  window.Whiteboard.register((api) => {
    const { h, num, clamp } = api;
    let final = false, open = false;
    const retro = () => (isObj(api.state.retro?.board) ? api.state.retro.board : {});
    const votes = () => (isObj(api.state.votes) ? api.state.votes : {});
    const myId = () => (api.me?.id > 0 ? 'u' + api.me.id : null);
    const member = () => api.me?.id > 0 && !final;
    const hiddenFor = (el) => isObj(el) && el.hidden !== undefined && !(api.me?.id > 0 && el.hidden === api.me.id);

    function button(parent, text, label, cls = '') {
      const b = h('button', cls, parent);
      b.type = 'button';
      b.textContent = text;
      b.setAttribute('aria-label', label);
      b.addEventListener('click', (e) => {
        e.stopPropagation?.();
        b.blur();
      });
      return b;
    }
    const on = (b, fn) => b.addEventListener('click', fn);

    function writeRetro(fields) {
      if (!api.canEdit()) return;
      if (isObj(api.state.retro?.board)) return api.edit([{ op: 'patch', coll: 'retro', id: 'board', fields }]);
      const data = Object.fromEntries(Object.entries(fields).filter(([, v]) => v !== null));
      api.edit([{ op: 'set', coll: 'retro', id: 'board', data }]);
    }

    function myVotes() {
      const r = retro(), v = votes()[myId()];
      return isObj(v) && v.round === r.round && isObj(v.items) ? v.items : {};
    }
    function totals() {
      const r = retro(), out = {};
      for (const v of Object.values(votes())) {
        if (!isObj(v) || v.round !== r.round || !isObj(v.items)) continue;
        for (const [id, n] of Object.entries(v.items)) out[id] = (out[id] || 0) + count(n);
      }
      return out;
    }
    const used = () => Object.values(myVotes()).reduce((a, n) => a + count(n), 0);
    const voting = () => retro().open === 1 && typeof retro().round === 'string' && api.canEdit() && Boolean(myId());

    function vote(id, delta) {
      const r = retro(), items = { ...myVotes() }, next = count(items[id]) + delta;
      if (!voting() || next < 0) return;
      if (delta > 0 && used() >= count(r.votes)) return api.toast(loc(`Bạn đã dùng hết {0} phiếu`, count(r.votes)));
      if (next) items[id] = next;
      else delete items[id];
      api.edit([{ op: 'set', coll: 'votes', id: myId(), data: { round: r.round, items } }]);
    }

    const voteBtn = api.addTool({
      id: 'vote', label: loc('Bỏ phiếu'), glyph: '●',
      gesture(p0, e0) {
        return {
          end(moved) {
            if (moved) return;
            const id = api.hitTest(p0.x, p0.y), el = id ? api.elements[id] : null;
            if (el && el.type !== 'arrow') vote(id, e0?.shiftKey || e0?.altKey ? -1 : 1);
          },
        };
      },
    });

    api.addTool({
      id: 'sticky', label: loc('Ghi chú'), glyph: '▤',
      gesture(p0) {
        return {
          move(p) { api.marquee(rectOf(p0, p)); },
          end(moved, p) {
            api.marquee(null);
            const r = rectOf(p0, p || p0), big = moved && r.w >= MIN_BOX && r.h >= MIN_BOX;
            const el = {
              type: 'shape', kind: 'rounded', color: 'yellow',
              x: Math.round(big ? r.x : p0.x - STICKY / 2), y: Math.round(big ? r.y : p0.y - STICKY / 2),
              w: Math.round(big ? r.w : STICKY), h: Math.round(big ? r.h : STICKY),
            };
            if (retro().hide === 1 && api.me?.id > 0) el.hidden = api.me.id;
            const before = api.state, { id, ops } = api.create(el);
            api.setTool('select');
            api.select([id]);
            api.startEdit(id, before, ops);
          },
          cancel() { api.marquee(null); },
        };
      },
    });

    api.addDecorator((n, el) => {
      if (!isObj(el) || el.hidden === undefined) return;
      n.classList.add(hiddenFor(el) ? 'wb-retro-blur' : 'wb-retro-mine');
      if (hiddenFor(el)) n.setAttribute('aria-label', loc('Ghi chú đang viết ẩn'));
    });
    api.on('editor', ({ id, ta }) => {
      const locked = hiddenFor(api.elements[id]);
      ta.readOnly = locked;
      ta.classList.toggle('wb-retro-blur', locked);
    });

    function group() {
      const els = api.elements, ids = api.selection.filter((id) => isObj(els[id]) && els[id].type !== 'arrow' && els[id].type !== 'container' && !els[id].locked);
      if (!ids.length || !api.canEdit()) return;
      const boxes = new Map(ids.map((id) => [id, api.box(id)]));
      ids.sort((a, b) => boxes.get(a).y - boxes.get(b).y || boxes.get(a).x - boxes.get(b).x);
      const cols = Math.ceil(Math.sqrt(ids.length)), rows = Math.ceil(ids.length / cols);
      const cw = Math.max(...ids.map((id) => boxes.get(id).w)), ch = Math.max(...ids.map((id) => boxes.get(id).h));
      const ox = Math.min(...ids.map((id) => boxes.get(id).x)), oy = Math.min(...ids.map((id) => boxes.get(id).y));
      const before = api.state, ops = [];
      ids.forEach((id, i) => {
        const b = boxes.get(id), x = ox + PAD + (i % cols) * (cw + GAP), y = oy + PAD + Math.floor(i / cols) * (ch + GAP);
        ops.push(...api.moveOps([id], x - b.x, y - b.y));
      });
      const sid = api.newId(), sec = { type: 'container', text: loc('Nhóm'), x: ox, y: oy, w: 2 * PAD + cols * cw + (cols - 1) * GAP, h: 2 * PAD + rows * ch + (rows - 1) * GAP };
      ops.push({ op: 'set', coll: 'elements', id: sid, data: sec });
      api.edit([...ops, api.orderOp([], [sid])]);
      api.commit(before, ops);
      api.select([sid]);
    }

    const btn = button(api.root, 'Retro', 'Retro', 'wb-ui wb-retro-btn');
    btn.dataset.glyph = '◎';
    api.addMore(btn);
    const panel = h('aside', 'wb-ui wb-retro-panel', api.root);
    panel.setAttribute('aria-label', loc('Công cụ retro'));
    api.sheetGrip(panel, () => toggle(false));
    const sec = (title) => {
      const s = h('section', 'wb-retro-sec', panel);
      h('h3', '', s).textContent = title;
      return s;
    };
    const vs = sec(loc('Bỏ phiếu')), voteInfo = h('p', 'wb-retro-info', vs), voteRow = h('div', 'wb-retro-row', vs);
    const nIn = h('input', 'wb-retro-n', voteRow);
    Object.assign(nIn, { type: 'number', min: 1, max: MAX_VOTES, value: '3' });
    nIn.setAttribute('aria-label', loc('Số phiếu mỗi người'));
    const startVote = button(voteRow, loc('Bắt đầu'), loc('Bắt đầu bỏ phiếu'));
    const endVote = button(voteRow, loc('Công bố'), loc('Kết thúc và công bố kết quả'));
    const ts = sec(loc('Hẹn giờ')), timerRow = h('div', 'wb-retro-row', ts);
    const minIn = h('input', 'wb-retro-min', timerRow);
    Object.assign(minIn, { type: 'number', min: 1, max: MAX_MIN, value: String(DEFAULT_MIN) });
    minIn.setAttribute('aria-label', loc('Số phút'));
    const startT = button(timerRow, loc('Chạy'), loc('Bắt đầu hẹn giờ')), pauseT = button(timerRow, loc('Dừng'), loc('Tạm dừng hẹn giờ'));
    const resetT = button(timerRow, loc('Đặt lại'), loc('Đặt lại hẹn giờ'));
    const hs = sec(loc('Viết ẩn')), hideRow = h('div', 'wb-retro-row', hs);
    const hideT = button(hideRow, loc('Bật viết ẩn'), loc('Bật viết ẩn')), revealH = button(hideRow, loc('Hiện ghi chú ẩn'), loc('Hiện ghi chú ẩn'));
    const gs = sec(loc('Gom nhóm'));
    const groupB = button(gs, loc('Gom nhóm'), loc('Gom nhóm'));
    const closeB = button(panel, '×', loc('Đóng retro'), 'wb-retro-close');
    const timerEl = h('div', 'wb-ui wb-retro-timer', api.root);
    timerEl.setAttribute('role', 'timer');
    const badges = h('div', 'wb-retro-votes', api.world);

    const selPanel = h('div', 'wb-retro-sel');
    const groupSel = button(selPanel, loc('Gom nhóm'), loc('Gom nhóm các phần tử đã chọn'));
    api.addPanel(selPanel, (ids, tool) => tool === 'select' && ids.length > 1);

    function toggle(want = !open) {
      open = want && member() && api.canEdit();
      paint();
    }
    const remaining = (r) => (r.run === 1 ? num(r.ends, 0) - api.serverNow() : num(r.left, num(r.dur, 0)));
    const durOf = () => clamp(Math.round(num(Number(minIn.value), DEFAULT_MIN)), 1, MAX_MIN) * 60000;

    on(btn, () => toggle());
    on(closeB, () => toggle(false));
    on(startVote, () => {
      const n = clamp(Math.round(num(Number(nIn.value), 3)), 1, MAX_VOTES);
      writeRetro({ round: 'r' + Date.now().toString(36), votes: n, open: 1, revealed: null });
      api.setTool('vote');
    });
    on(endVote, () => {
      writeRetro({ open: null, revealed: 1 });
      if (api.tool === 'vote') api.setTool('select');
    });
    on(startT, () => {
      const r = retro(), dur = durOf();
      writeRetro({ dur, left: dur === r.dur && num(r.left, 0) > 0 ? r.left : dur, run: 1 });
    });
    on(pauseT, () => writeRetro({ run: null, left: Math.max(0, Math.round(remaining(retro()))) }));
    on(resetT, () => writeRetro({ run: null, left: durOf() }));
    on(hideT, () => writeRetro({ hide: retro().hide === 1 ? null : 1 }));
    on(revealH, () => {
      const ids = Object.entries(api.elements).filter(([, el]) => isObj(el) && el.hidden !== undefined).map(([id]) => id);
      if (ids.length) api.edit(ids.map((id) => api.patchOp(id, { hidden: null })));
    });
    on(groupB, group);
    on(groupSel, group);

    function paintTimer() {
      const r = retro(), has = num(r.dur, 0) > 0 && member();
      timerEl.hidden = !has;
      if (!has) return;
      const left = remaining(r);
      timerEl.textContent = (r.run === 1 && left <= 0 ? loc('Hết giờ · ') : '⏱ ') + clock(left);
      timerEl.classList.toggle('wb-retro-done', r.run === 1 && left <= 0);
      timerEl.classList.toggle('wb-retro-paused', r.run !== 1);
    }

    function paintBadges() {
      const r = retro(), shown = r.revealed === 1 ? totals() : member() ? myVotes() : {};
      badges.replaceChildren();
      for (const [id, n] of Object.entries(shown)) {
        const b = count(n) && api.elements[id] ? api.box(id) : null;
        if (!b) continue;
        const d = h('div', 'wb-retro-badge' + (r.revealed === 1 ? '' : ' wb-retro-mine'), badges);
        d.dataset.id = id;
        d.textContent = String(n);
        d.setAttribute('aria-label', loc(`{0} phiếu`, n));
        d.style.left = b.x + b.w + 'px';
        d.style.top = b.y + 'px';
      }
    }

    function paint() {
      const r = retro(), can = member() && api.canEdit(), openVote = r.open === 1;
      btn.hidden = !can;
      btn.setAttribute('aria-pressed', String(open));
      panel.hidden = !open;
      if (open) api.openSheet(panel, () => toggle(false));
      else api.closeSheet(panel);
      voteBtn.hidden = !(voting() && !final);
      if (api.tool === 'vote' && !voting()) api.setTool('select');
      voteInfo.textContent = openVote
        ? loc(`Đang bỏ phiếu · bạn còn {0}/{1} phiếu · Shift+bấm để rút phiếu`, Math.max(0, count(r.votes) - used()), count(r.votes))
        : r.revealed === 1 ? loc('Đã công bố kết quả') : loc('Chưa có vòng bỏ phiếu');
      endVote.hidden = !openVote;
      startVote.textContent = openVote || r.revealed === 1 ? loc('Vòng mới') : loc('Bắt đầu');
      startT.hidden = r.run === 1;
      pauseT.hidden = r.run !== 1;
      hideT.textContent = r.hide === 1 ? loc('Tắt viết ẩn') : loc('Bật viết ẩn');
      hideT.setAttribute('aria-pressed', String(r.hide === 1));
      const nHidden = Object.values(api.elements).filter((el) => isObj(el) && el.hidden !== undefined).length;
      revealH.disabled = !nHidden;
      revealH.textContent = nHidden ? loc(`Hiện ghi chú ẩn · {0}`, nHidden) : loc('Hiện ghi chú ẩn');
      groupB.disabled = api.selection.length < 2;
      paintTimer();
      paintBadges();
    }

    api.on('hello', ({ final: f }) => {
      final = Boolean(f);
      if (final) open = false;
      paint();
    });
    api.on('render', paint);
    api.on('select', paint);
    api.on('tool', () => { voteBtn.hidden = !(voting() && !final); });
    setInterval(() => { if (retro().run === 1) paintTimer(); }, 1000);
    paint();
  });
})();
