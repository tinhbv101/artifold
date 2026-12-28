(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const TEXT_TYPES = new Set(['heading', 'paragraph', 'bullet', 'number', 'check', 'quote', 'code']);
  const KIND_TEXT = {
    edit: loc('Bạn và người khác cùng sửa khối này'),
    deleted_in_draft: loc('Bạn đã xoá khối này nhưng người khác vừa sửa nó'),
    deleted_in_doc: loc('Người khác đã xoá khối này nhưng bạn đã sửa nó'),
    votes: loc('Đã có phiếu nên không đổi được như trong bản nháp'),
  };

  function choices(c) {
    if (c.kind === 'votes') return [['theirs', loc('Giữ bản chung hiện tại')]];
    const out = c.kind === 'deleted_in_draft' ? [['ours', loc('Xoá khối')], ['theirs', loc('Giữ bản người khác vừa sửa')]]
      : c.kind === 'deleted_in_doc' ? [['ours', loc('Khôi phục bản của bạn')], ['theirs', loc('Để khối bị xoá')]]
        : [['ours', loc('Giữ bản nháp của bạn')], ['theirs', loc('Giữ bản chung hiện tại')]];
    if (TEXT_TYPES.has(c.type)) out.push(['text', loc('Sửa tay')]);
    return out;
  }

  function picks(list) {
    const out = {};
    for (const c of list) {
      if (c.pick === 'ours' || c.pick === 'theirs') out[c.id] = { pick: c.pick };
      else if (c.pick === 'text') out[c.id] = { text: String(c.text ?? '') };
    }
    return out;
  }

  const notice = (dropped) => loc('Đã xuất bản bản nháp') + (dropped?.length ? loc(` · đã bỏ đề xuất đang chờ trên {0} khối bạn sửa`, dropped.length) : '');

  async function reply(r) {
    const body = await r.json().catch(() => ({}));
    return { ok: r.ok, status: r.status, body: body && typeof body === 'object' ? body : {} };
  }

  const TONE = { note: loc('Ghi chú'), tip: loc('Mẹo'), warning: loc('Cảnh báo'), danger: loc('Nguy hiểm'), decision: loc('Quyết định') };
  const STATUS = { '': loc('Đã quyết định'), proposed: loc('Đang đề xuất'), decided: loc('Đã quyết định'), replaced: loc('Đã thay thế') };
  const FOLD = { '': loc('Không thu gọn'), open: loc('Thu gọn được, lúc đầu mở'), closed: loc('Thu gọn được, lúc đầu đóng') };
  function styleText(style, nameOf, type) {
    const { tone, lang, fold, who, due, status, newer, poll } = style || {}, decided = type === 'quote';
    const named = (t) => (decided ? loc('Người quyết định: {0}', t) : loc('Người làm: {0}', t)), dated = (t) => (decided ? loc('Ngày: {0}', t) : loc('Hạn: {0}', t));
    return [tone === '' ? loc('Trích dẫn') : tone && loc('Khung: {0}', TONE[tone] || tone),
      lang !== undefined && loc('Ngôn ngữ: {0}', lang || loc('Chữ thường')), FOLD[fold],
      who !== undefined && named(who ? nameOf(Number(who)) : loc('không có')), due !== undefined && dated(due || loc('không có')),
      status !== undefined && loc('Trạng thái: {0}', STATUS[status] || status), newer !== undefined && loc('Quyết định thay thế: {0}', newer ? loc('có') : loc('không có')), poll !== undefined && (poll ? loc('Bình chọn') : loc('Không phải bình chọn'))].filter(Boolean).join(' · ');
  }

  function mount(o) {
    const { h, button } = o;
    const startBtn = button('dc-tb', o.side, loc('Bản nháp riêng'), loc('Sửa trong bản nháp riêng: chỉ bạn thấy cho tới khi xuất bản'));
    startBtn.hidden = true;
    const bar = h('div', 'dc-draftbar', o.bar);
    bar.hidden = true;
    bar.setAttribute('role', 'region');
    bar.setAttribute('aria-label', loc('Bản nháp riêng'));
    h('strong', '', bar, loc('Bản nháp riêng'));
    h('span', 'dc-draftnote', bar, loc('Chỉ bạn thấy bản này. Mọi người vẫn xem bản chung cho tới khi bạn xuất bản.'));
    const pubBtn = button('dc-tb dc-primary', bar, loc('Xuất bản'), loc('Đưa các thay đổi trong bản nháp vào tài liệu chung'));
    const dropBtn = button('dc-tb', bar, loc('Bỏ bản nháp'), loc('Xoá bản nháp và mọi thay đổi trong đó'));
    const backBtn = button('dc-tb', bar, loc('Về bản chung'), loc('Xem bản chung; bản nháp vẫn được giữ'));
    let dialog = null, busy = false;

    async function act(fn) {
      if (busy) return;
      busy = true;
      try {
        await fn();
      } catch (_) {
        o.toast(loc('Không kết nối được — hãy thử lại'));
      } finally {
        busy = false;
      }
    }

    startBtn.addEventListener('click', () => act(async () => {
      await o.flush();
      const r = await reply(await o.request('draft/start'));
      if (!r.ok) return o.toast(r.body.error || loc('Không mở được bản nháp'));
      o.enter();
    }));
    backBtn.addEventListener('click', () => act(async () => {
      await o.flush();
      o.leave();
    }));
    dropBtn.addEventListener('click', () => act(async () => {
      if (!confirm(loc('Bỏ bản nháp? Mọi thay đổi trong bản nháp sẽ mất.'))) return;
      await o.flush();
      const r = await reply(await o.request('draft/discard'));
      if (!r.ok && r.status !== 404) return o.toast(r.body.error || loc('Không bỏ được bản nháp'));
      o.toast(loc('Đã bỏ bản nháp'));
      o.leave();
    }));
    pubBtn.addEventListener('click', () => act(() => publish({})));

    async function publish(chosen) {
      await o.flush();
      const r = await reply(await o.request('draft/publish', { picks: chosen }));
      if (r.ok) {
        closeDialog();
        o.toast(notice(r.body.dropped), 6000);
        return o.leave();
      }
      if (r.status === 409 && Array.isArray(r.body.conflicts)) return openDialog(r.body.conflicts, chosen);
      o.toast(r.body.error || loc('Không xuất bản được bản nháp'));
    }

    let back = null;
    function closeDialog() {
      if (!dialog) return;
      dialog.remove();
      dialog = null;
      back?.focus?.();
    }
    function trap(e) {
      if (e.key !== 'Tab') return;
      const items = [...dialog.querySelectorAll('button,input,textarea')].filter((n) => !n.hidden && !n.disabled);
      const edge = e.shiftKey ? items[0] : items.at(-1);
      if (dialog.contains(document.activeElement) && document.activeElement !== edge) return;
      e.preventDefault();
      (e.shiftKey ? items.at(-1) : items[0])?.focus();
    }

    function side(parent, title, text, style, type) {
      const col = h('div', 'dc-cfside', parent);
      h('div', 'dc-by', col, title);
      h('div', 'dc-cftext', col, text || loc('(trống)'));
      if (styleText(style, o.nameOf, type)) h('div', 'dc-by', col, styleText(style, o.nameOf, type));
    }

    function openDialog(conflicts, chosen) {
      closeDialog();
      back = document.activeElement;
      dialog = h('div', 'dc-cfdlg', o.root);
      dialog.setAttribute('role', 'dialog');
      dialog.setAttribute('aria-modal', 'true');
      dialog.setAttribute('aria-label', loc('Chọn bản giữ lại'));
      h('strong', '', dialog, conflicts.every((c) => c.kind === 'votes') ? loc('Có {0} bình chọn đã có phiếu', conflicts.length) : loc(`Có {0} khối bị sửa ở cả hai nơi`, conflicts.length));
      h('p', 'dc-draftnote', dialog, loc('Chọn bản giữ lại cho từng khối rồi xuất bản.'));
      const state = conflicts.map((c) => ({ id: c.id, pick: '', text: c.ours || c.theirs || '' }));
      const list = h('div', 'dc-cflist', dialog);
      conflicts.forEach((c, i) => {
        const it = h('fieldset', 'dc-cfi', list);
        h('legend', '', it, `${o.label(c.type)} — ${KIND_TEXT[c.kind] || ''}`);
        const sides = h('div', 'dc-cfsides', it);
        side(sides, loc('Bản nháp của bạn'), c.kind === 'deleted_in_draft' ? loc('(đã xoá)') : c.ours, (c.kind === 'edit' || c.kind === 'votes') && c.ours_style, c.type);
        side(sides, loc('Bản chung hiện tại'), c.kind === 'deleted_in_doc' || (c.kind === 'votes' && !c.theirs) ? loc('(đã xoá)') : c.theirs, (c.kind === 'edit' || c.kind === 'votes') && c.theirs_style, c.type);
        const area = h('textarea', 'dc-cfedit', null);
        area.value = state[i].text;
        area.setAttribute('aria-label', loc('Nội dung sửa tay'));
        area.hidden = true;
        area.addEventListener('input', () => { state[i].text = area.value; });
        for (const [v, t] of choices(c)) {
          const lab = h('label', 'dc-cfopt', it);
          const rb = h('input', '', lab);
          Object.assign(rb, { type: 'radio', name: 'dc-cf-' + i, value: v });
          lab.append(document.createTextNode(' ' + t));
          rb.addEventListener('change', () => {
            state[i].pick = v;
            area.hidden = v !== 'text';
            if (v === 'text') area.focus();
          });
        }
        it.append(area);
        const look = button('dc-link', it, loc('Xem trong bản nháp'));
        look.addEventListener('click', () => {
          closeDialog();
          o.focus(c.id);
        });
      });
      const acts = h('div', 'dc-sgacts', dialog);
      const go = button('dc-tb dc-primary', acts, loc('Xuất bản'));
      button('dc-tb', acts, loc('Huỷ')).addEventListener('click', closeDialog);
      go.addEventListener('click', () => {
        if (state.some((s) => !s.pick)) return o.toast(loc('Hãy chọn bản giữ lại cho mọi khối'));
        act(() => publish({ ...chosen, ...picks(state) }));
      });
      dialog.addEventListener('keydown', (e) => { if (e.key === 'Escape') closeDialog(); else trap(e); });
      dialog.querySelector('input')?.focus();
    }

    return {
      sync({ canEdit, has, drafting }) {
        startBtn.hidden = drafting || !canEdit;
        startBtn.textContent = has ? loc('Mở bản nháp riêng') : loc('Bản nháp riêng');
        bar.hidden = !drafting;
        if (!drafting) closeDialog();
      },
    };
  }

  window.DocDraft = { mount, picks, choices, notice, styleText };
})();
