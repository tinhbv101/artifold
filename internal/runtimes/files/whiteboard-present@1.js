(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  window.Whiteboard.register((api) => {
    const { h, isObj, str, clamp, num } = api;
    const FRAME_TYPES = new Set(['container', 'frame']), MAX_FRAMES = 500, MOVE_MS = 450, FIT = 0.9;
    const MAX_NOTES = 200, MAX_GROUPS = 12, MAX_TITLE = 60, PAD = 24, GAP = 20, SEC_GAP = 80, PER_ROW = 4, TITLE_BAND = 28;
    let final = false, open = false, slides = [], at = -1, tween = 0;
    const started = new Set(), optedOut = new Set();

    const button = (parent, text, label, cls = '') => {
      const b = h('button', cls, parent);
      b.type = 'button';
      b.textContent = text;
      b.setAttribute('aria-label', label);
      return b;
    };
    const on = (b, fn) => b.addEventListener('click', () => {
      fn();
      b.blur?.();
    });
    const reduced = () => typeof matchMedia === 'function' && matchMedia('(prefers-reduced-motion: reduce)').matches;

    const btn = button(api.root, loc('Trình bày'), loc('Trình bày bảng'), 'wb-ui wb-present-btn');
    btn.setAttribute('aria-expanded', 'false');
    btn.dataset.glyph = '▶';
    api.addMore(btn);
    const panel = h('aside', 'wb-ui wb-present-panel', api.root);
    panel.setAttribute('aria-label', loc('Trình bày'));
    api.sheetGrip(panel, () => toggle(false));
    h('h3', '', panel).textContent = loc('Thứ tự trình bày');
    const empty = h('p', 'wb-present-empty', panel);
    empty.textContent = loc('Chưa có khung nào. Thêm khung (Section) để trình bày.');
    const list = h('ol', 'wb-present-list', panel);
    const startB = button(panel, loc('Bắt đầu'), loc('Bắt đầu trình bày'), 'wb-present-start');
    const closeB = button(panel, '×', loc('Đóng trình bày'), 'wb-present-close');

    const bar = h('div', 'wb-ui wb-present-bar', api.root);
    bar.setAttribute('role', 'toolbar');
    bar.setAttribute('aria-label', loc('Điều khiển trình bày'));
    const prevB = button(bar, '‹', loc('Khung trước'));
    const pos = h('span', 'wb-present-pos', bar);
    pos.setAttribute('aria-live', 'polite');
    const nextB = button(bar, '›', loc('Khung sau'));
    const stopB = button(bar, loc('Thoát'), loc('Thoát trình bày'), 'wb-present-stop');

    const join = h('div', 'wb-ui wb-present-join', api.root);
    join.setAttribute('role', 'status');
    const joinText = h('span', '', join);
    const joinB = button(join, loc('Theo dõi'), loc('Theo dõi người trình bày'));

    const frames = () => {
      const els = api.elements;
      return Object.keys(els).filter((id) => isObj(els[id]) && FRAME_TYPES.has(els[id].type));
    };
    const titleOf = (id) => str(api.elements[id]?.text).trim() || str(api.elements[id]?.title).trim() || loc('Khung');
    function ordered() {
      const ids = frames(), have = new Set(ids), saved = api.state.meta?.board?.present;
      const head = Array.isArray(saved) ? [...new Set(saved.filter((id) => typeof id === 'string' && have.has(id)))] : [];
      const used = new Set(head), box = (id) => api.box(id) || { x: 0, y: 0 };
      const rest = ids.filter((id) => !used.has(id)).sort((a, b) => box(a).y - box(b).y || box(a).x - box(b).x || (a < b ? -1 : 1));
      return [...head, ...rest].slice(0, MAX_FRAMES);
    }
    function saveOrder(ids) {
      if (!api.canEdit()) return;
      const meta = api.state.meta?.board;
      if (isObj(meta)) return api.edit([{ op: 'patch', coll: 'meta', id: 'board', fields: { present: ids } }]);
      const op = api.orderOp([]);
      api.edit([op.op === 'set' ? { ...op, data: { ...op.data, present: ids } } : { ...op, fields: { ...op.fields, present: ids } }]);
    }
    function move(i, d) {
      const ids = ordered(), j = i + d;
      if (j < 0 || j >= ids.length) return;
      [ids[i], ids[j]] = [ids[j], ids[i]];
      saveOrder(ids);
      paintList();
    }
    function paintList() {
      const ids = ordered(), edit = api.canEdit();
      list.replaceChildren();
      ids.forEach((id, i) => {
        const li = h('li', 'wb-present-item', list);
        li.dataset.id = id;
        const name = titleOf(id);
        h('span', 'wb-present-name', li).textContent = name;
        if (!edit) return;
        const up = button(li, '↑', loc(`Chuyển {0} lên`, name));
        const down = button(li, '↓', loc(`Chuyển {0} xuống`, name));
        up.disabled = i === 0;
        down.disabled = i === ids.length - 1;
        on(up, () => move(i, -1));
        on(down, () => move(i, 1));
      });
      empty.hidden = ids.length > 0;
      startB.disabled = !ids.length;
    }

    function fitView(id) {
      const b = api.extent(id) || api.box(id);
      if (!b) return null;
      const r = api.root.getBoundingClientRect(), w = Math.max(1, b.w), hh = Math.max(1, b.h);
      const z = clamp(Math.min(r.width / w, r.height / hh) * FIT, 0.1, 4);
      return { cx: b.x + w / 2, cy: b.y + hh / 2, z };
    }
    function glide(target) {
      if (tween) cancelAnimationFrame(tween);
      tween = 0;
      const r = api.root.getBoundingClientRect(), v = api.view;
      const put = (cx, cy, z) => api.setView({ x: r.width / 2 - cx * z, y: r.height / 2 - cy * z, z });
      if (reduced() || typeof requestAnimationFrame !== 'function') return put(target.cx, target.cy, target.z);
      const from = { cx: (r.width / 2 - v.x) / v.z, cy: (r.height / 2 - v.y) / v.z, z: v.z }, t0 = performance.now();
      const ease = (t) => (t < 0.5 ? 2 * t * t : 1 - (-2 * t + 2) ** 2 / 2);
      const step = () => {
        const t = clamp((performance.now() - t0) / MOVE_MS, 0, 1), e = ease(t);
        put(from.cx + (target.cx - from.cx) * e, from.cy + (target.cy - from.cy) * e, from.z * (target.z / from.z) ** e);
        tween = t < 1 ? requestAnimationFrame(step) : 0;
      };
      tween = requestAnimationFrame(step);
    }
    function go(i) {
      if (at < 0 || !slides.length) return;
      at = clamp(i, 0, slides.length - 1);
      const id = slides[at], target = fitView(id);
      if (target) glide(target);
      pos.textContent = `${at + 1}/${slides.length} · ${titleOf(id)}`;
      prevB.disabled = at === 0;
      nextB.disabled = at === slides.length - 1;
      api.follow?.present(id);
    }
    function start() {
      slides = ordered();
      if (!slides.length || final) return;
      at = 0;
      toggle(false);
      api.follow?.stop();
      api.root.classList.add('wb-presenting');
      if (!document.fullscreenElement) api.root.requestFullscreen?.().catch?.(() => {});
      paint();
      go(0);
    }
    function stop() {
      if (at < 0) return;
      at = -1;
      if (tween) cancelAnimationFrame(tween);
      tween = 0;
      api.root.classList.remove('wb-presenting');
      if (document.fullscreenElement) document.exitFullscreen?.().catch?.(() => {});
      api.follow?.present(null);
      paint();
    }
    function toggle(want = !open) {
      open = want && !final && Boolean(api.me);
      if (open) paintList();
      paint();
    }

    function presenterOf(p) {
      return p && !p.gone && isObj(p.view) && typeof p.view.artboard === 'string' && p.view.artboard ? p.client : null;
    }
    function paint() {
      const presenting = at >= 0;
      btn.hidden = final || !api.me || presenting;
      btn.setAttribute('aria-expanded', String(open));
      panel.hidden = !open || presenting;
      bar.hidden = !presenting;
      const lead = api.follow?.lead, waiting = [...optedOut].find((c) => c !== lead && api.peers.has(c));
      join.hidden = final || presenting || !waiting;
      if (waiting) joinText.textContent = loc(`{0} đang trình bày`, str(api.peers.get(waiting)?.by?.name) || loc('Thành viên'));
      join.dataset.client = waiting || '';
    }

    api.on('presence', (p) => {
      if (!p?.client || p.client === api.me?.client || !api.follow) return paint();
      const c = p.client;
      if (presenterOf(p)) {
        if (at < 0 && !optedOut.has(c) && api.follow.lead !== c) {
          if (started.has(c)) optedOut.add(c);
          else {
            started.add(c);
            api.follow.start(c);
          }
        }
      } else if (started.has(c) || optedOut.has(c)) {
        started.delete(c);
        optedOut.delete(c);
        if (api.follow.lead === c) api.follow.stop();
      }
      paint();
    });
    on(joinB, () => {
      const c = join.dataset.client;
      if (!c) return;
      optedOut.delete(c);
      started.add(c);
      api.follow?.start(c);
      paint();
    });
    on(btn, () => toggle());
    on(closeB, () => toggle(false));
    on(startB, start);
    on(prevB, () => go(at - 1));
    on(nextB, () => go(at + 1));
    on(stopB, stop);
    document.addEventListener('fullscreenchange', () => {
      if (!document.fullscreenElement && at >= 0) stop();
    });
    api.addKey((e) => {
      if (at < 0) return false;
      if (e.key === 'ArrowRight' || e.key === 'PageDown') go(at + 1);
      else if (e.key === 'ArrowLeft' || e.key === 'PageUp') go(at - 1);
      else if (e.key === 'Escape') stop();
      else return false;
      return true;
    });
    api.on('hello', ({ final: f }) => {
      final = Boolean(f);
      if (final) {
        open = false;
        stop();
      }
      started.clear();
      optedOut.clear();
      paint();
    });
    api.on('render', () => {
      if (open) paintList();
    });

    const selPanel = h('div', 'wb-cluster-sel');
    const clusterB = button(selPanel, loc('Gom nhóm bằng AI'), loc('Gom nhóm bằng AI'));
    const bridge = () => window.AIBridge;
    const notes = (ids) => ids.filter((id) => {
      const el = api.elements[id];
      return isObj(el) && el.type !== 'arrow' && !FRAME_TYPES.has(el.type) && !el.locked && str(el.text).trim();
    }).slice(0, MAX_NOTES);
    api.addPanel(selPanel, (ids, tool) => tool === 'select' && Boolean(bridge()?.on) && notes(ids).length > 1);

    const preview = h('div', 'wb-ui wb-cluster-preview', api.root);
    preview.setAttribute('role', 'dialog');
    preview.setAttribute('aria-label', loc('Gợi ý nhóm từ AI'));
    h('h3', '', preview).textContent = loc('Gợi ý nhóm từ AI');
    const groupsEl = h('div', 'wb-cluster-groups', preview);
    const actions = h('div', 'wb-cluster-actions', preview);
    const cancelB = button(actions, loc('Huỷ'), loc('Huỷ nhóm AI'));
    const applyB = button(actions, loc('Áp dụng'), loc('Áp dụng nhóm AI'), 'wb-cluster-apply');
    let pending = null, asking = false;

    function parseGroups(reply, n) {
      const text = String(bridge()?.stripFence ? bridge().stripFence(reply) : reply);
      const a = text.indexOf('{'), b = text.lastIndexOf('}');
      if (a < 0 || b <= a) return null;
      let data;
      try {
        data = JSON.parse(text.slice(a, b + 1));
      } catch {
        return null;
      }
      if (!isObj(data) || !Array.isArray(data.groups)) return null;
      const seen = new Set(), out = [];
      for (const g of data.groups.slice(0, MAX_GROUPS)) {
        if (!isObj(g) || !Array.isArray(g.items)) continue;
        const items = [];
        for (const x of g.items) {
          const i = Number(x);
          if (!Number.isInteger(i) || i < 1 || i > n || seen.has(i)) continue;
          seen.add(i);
          items.push(i - 1);
        }
        if (items.length) out.push({ title: str(g.title).trim().slice(0, MAX_TITLE) || loc(`Nhóm {0}`, out.length + 1), items });
      }
      return out.length ? out : null;
    }
    function showPreview(ids, groups) {
      pending = { ids, groups };
      groupsEl.replaceChildren();
      for (const g of groups) {
        const sec = h('section', 'wb-cluster-group', groupsEl);
        h('h4', '', sec).textContent = g.title;
        const ul = h('ul', '', sec);
        for (const i of g.items) h('li', '', ul).textContent = str(api.elements[ids[i]]?.text).trim().slice(0, 120);
      }
      preview.hidden = false;
      api.openSheet(preview, hidePreview);
    }
    function hidePreview() {
      pending = null;
      preview.hidden = true;
      api.closeSheet(preview);
    }
    async function cluster() {
      const B = bridge(), ids = notes(api.selection);
      if (asking || !B?.on || ids.length < 2 || !api.canEdit()) return;
      const input = ids.map((id, i) => `${i + 1}. ${str(api.elements[id].text).trim().replace(/\s+/g, ' ')}`).join('\n');
      asking = true;
      clusterB.disabled = true;
      try {
        const groups = parseGroups(await B.ask('cluster', input), ids.length);
        if (!groups) api.toast(loc('AI không trả về nhóm hợp lệ, hãy thử lại.'));
        else showPreview(ids, groups);
      } catch (err) {
        api.toast(String(err?.message || loc('Trợ lý AI đang lỗi, hãy thử lại.')));
      } finally {
        asking = false;
        clusterB.disabled = false;
      }
    }
    function applyGroups() {
      if (!pending || !api.canEdit()) return hidePreview();
      const { ids, groups } = pending, els = api.elements;
      const live = groups.map((g) => ({ ...g, ids: g.items.map((i) => ids[i]).filter((id) => isObj(els[id]) && api.box(id)) })).filter((g) => g.ids.length);
      hidePreview();
      if (!live.length) return;
      const all = live.flatMap((g) => g.ids), boxes = new Map(all.map((id) => [id, api.box(id)]));
      let x = Math.min(...all.map((id) => boxes.get(id).x)), y = Math.min(...all.map((id) => boxes.get(id).y));
      const x0 = x;
      let rowH = 0;
      const before = api.state, ops = [], secIds = [];
      live.forEach((g, k) => {
        if (k && k % PER_ROW === 0) {
          x = x0;
          y += rowH + SEC_GAP + TITLE_BAND;
          rowH = 0;
        }
        const cols = Math.ceil(Math.sqrt(g.ids.length)), rws = Math.ceil(g.ids.length / cols);
        const cw = Math.max(...g.ids.map((id) => boxes.get(id).w)), ch = Math.max(...g.ids.map((id) => boxes.get(id).h));
        g.ids.forEach((id, i) => {
          const b = boxes.get(id);
          ops.push(...api.moveOps([id], x + PAD + (i % cols) * (cw + GAP) - b.x, y + PAD + Math.floor(i / cols) * (ch + GAP) - b.y));
        });
        const w = 2 * PAD + cols * cw + (cols - 1) * GAP, hh = 2 * PAD + rws * ch + (rws - 1) * GAP, sid = api.newId();
        ops.push({ op: 'set', coll: 'elements', id: sid, data: { type: 'container', text: g.title, x: Math.round(x), y: Math.round(y), w: Math.round(w), h: Math.round(hh) } });
        secIds.push(sid);
        x += w + SEC_GAP;
        rowH = Math.max(rowH, hh);
      });
      api.edit([...ops, api.orderOp([], secIds)]);
      api.commit(before, ops);
      api.select(secIds);
    }
    on(clusterB, cluster);
    on(cancelB, hidePreview);
    on(applyB, applyGroups);
    preview.addEventListener('keydown', (e) => {
      if (e.key === 'Escape') hidePreview();
    });
    preview.hidden = true;
    paint();
  });
})();
