(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const MAX_CHOICES = 10, MIN_CHOICES = 2, Q_MAX = 300, C_MAX = 200;
  const SOON_MS = 60, SPREAD_MS = 1500, AGAIN_MS = 1000, RETRY_MS = 10000, LONGEST_MS = 2 ** 31 - 1;
  const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);
  const list = (v) => (Array.isArray(v) ? v : []);
  const str = (v) => (typeof v === 'string' ? v : '');
  const oneLine = (s) => str(s).replace(/\s+/g, ' ').trim();
  const choicesOf = (p) => list(p?.choices).filter((c) => isObj(c) && str(c.id));
  let serial = 0;

  function timeText(sec) {
    return new Date(sec * 1000).toLocaleString(globalThis.TP_I18N ? 'en-GB' : 'vi-VN', { day: '2-digit', month: '2-digit', year: 'numeric', hour: '2-digit', minute: '2-digit', timeZoneName: 'short' });
  }
  const dayText = (sec) => new Date(sec * 1000).toLocaleDateString(globalThis.TP_I18N ? 'en-GB' : 'vi-VN', { day: '2-digit', month: '2-digit', year: 'numeric' });
  function localInput(sec) {
    const d = new Date(sec * 1000), two = (n) => String(n).padStart(2, '0');
    return `${String(d.getFullYear()).padStart(4, '0')}-${two(d.getMonth() + 1)}-${two(d.getDate())}T${two(d.getHours())}:${two(d.getMinutes())}`;
  }

  const sig = (p) => JSON.stringify([str(p?.q), choicesOf(p).map((c) => [c.id, str(c.t)]), p?.multi === 1, p?.anon === 1, str(p?.show), p?.public === 1, p?.close || 0]);

  function problem(p) {
    if (!p.q) return loc('Hãy viết câu hỏi.');
    if (p.choices.length < MIN_CHOICES) return loc('Bình chọn cần ít nhất {0} lựa chọn.', MIN_CHOICES);
    if (new Set(p.choices.map((c) => c.t.normalize('NFC').toLowerCase())).size < p.choices.length) return loc('Các lựa chọn phải khác nhau.');
    return '';
  }

  function create(o) {
    const { h, button } = o;
    const known = new Map(), picked = new Map(), asked = new Map(), timers = new Map();
    let mounts = [], dialog = null, fresh = false, closing = 0, want = null;

    const base = () => {
      const tok = o.token();
      return (tok ? '/t/' + tok : location.pathname.split('/').slice(0, 3).join('/')) + '/_live/polls';
    };
    const keyOf = (x) => x.source + '#' + x.id;
    const shown = () => (mounts = mounts.filter((x) => x.box.isConnected !== false));
    const resultOf = (x) => {
      const r = o.mode() === 'none' ? null : known.get(x.source)?.polls?.[x.id];
      return r && sig(r.poll) === sig(x.poll) ? r : null;
    };
    const serverNow = () => {
      const k = known.get('');
      return Math.floor(k?.now > 0 ? k.now + (Date.now() - k.at) / 1000 : Date.now() / 1000);
    };

    function soon(source, ms = SOON_MS) {
      clearTimeout(timers.get(source));
      timers.set(source, setTimeout(() => load(source), ms));
    }
    async function load(source) {
      if (o.mode() === 'none' || !shown().some((x) => x.source === source)) return;
      const mine = (asked.get(source) || 0) + 1;
      asked.set(source, mine);
      const asking = shown().filter((x) => x.source === source);
      let got = null;
      try {
        const r = await fetch(base() + (source ? '?source=' + encodeURIComponent(source) : ''));
        if (r.ok) got = await r.json();
        else if ([401, 403, 404].includes(r.status)) got = {};
      } catch (_) {
        got = null;
      }
      if (asked.get(source) !== mine) return;
      if (!got) return soon(source, RETRY_MS);
      known.set(source, { ...got, at: Date.now() });
      for (const x of asking) x.waiting = false;
      for (const x of shown().filter((x) => x.source === source)) {
        const now = got.polls?.[x.id]?.poll;
        if (o.mode() !== 'draft' && isObj(now) && sig(now) !== sig(x.poll)) x.poll = now, draw(x);
        else paint(x);
      }
      if (!source && o.mode() === 'live' && shown().some((x) => !x.source && isObj(o.block(x.id)?.poll) && sig(o.block(x.id).poll) !== sig(x.poll))) soon(source, AGAIN_MS);
      wakeAtClose();
    }
    const everySource = (ms) => { for (const s of new Set(shown().map((x) => x.source))) soon(s, ms); };
    function wakeAtClose() {
      clearTimeout(closing);
      const left = shown().flatMap((x) => {
        const { now, at } = known.get(x.source) || {}, end = x.poll.close;
        return resultOf(x)?.open && end > 0 && now > 0 ? [Math.max(0, (end - now) * 1000 - (Date.now() - at))] : [];
      });
      if (left.length) closing = setTimeout(() => everySource(Math.random() * SPREAD_MS), Math.min(LONGEST_MS, Math.min(...left) + 1000));
    }

    async function act(source, body) {
      let r = null;
      try {
        r = await fetch(base(), { method: 'POST', body: JSON.stringify({ ...body, source }) });
      } catch (_) {
        throw Object.assign(new Error(loc('Không gửi được. Hãy thử lại.')), { offline: true });
      }
      const out = await r.json().catch(() => ({}));
      if (!r.ok) throw new Error(str(out.error) || loc('Không gửi được. Hãy thử lại.'));
      return out;
    }

    function meta(poll, r) {
      const shows = { now: loc('kết quả hiện ngay'), closed: loc('kết quả hiện sau khi đóng') }[poll.show] || loc('kết quả hiện sau khi bạn bỏ phiếu');
      return [poll.multi === 1 ? loc('Chọn được nhiều') : loc('Chọn được một'), poll.anon === 1 ? loc('ẩn danh') : loc('hiện tên người chọn'), shows,
        poll.public === 1 && loc('người xem công khai cũng thấy'), r?.edited && loc('Đã sửa sau khi có phiếu'),
        r?.cleared > 0 && loc('Phiếu đã được xoá ngày {0}', dayText(r.cleared))].filter(Boolean).join(' · ');
    }
    function mount(box, b, source = '') {
      const x = { box, id: b.id, poll: isObj(b.poll) ? b.poll : {}, source, rows: [], waiting: true };
      box.setAttribute('role', 'group');
      mounts.push(x);
      fresh = true;
      draw(x);
      soon(source);
    }
    function stillThere(pick, poll) {
      if (str(pick.poll.q) !== str(poll.q)) return [];
      const words = new Map(choicesOf(poll).map((c) => [c.id, str(c.t)]));
      const ids = choicesOf(pick.poll).filter((c) => pick.ids.includes(c.id) && words.get(c.id) === str(c.t)).map((c) => c.id);
      return poll.multi === 1 || ids.length < 2 ? ids : [];
    }
    const wanted = (x) => Boolean(want?.pk.startsWith(keyOf(x) + '/')) && x.box.isConnected !== false && (want.within.isConnected === false || want.within.contains(x.box));
    function refocus(x) {
      if (!wanted(x)) return;
      const at = document.activeElement, n = [...x.box.querySelectorAll('input,button')].find((n) => n.dataset.pk === want.pk);
      if (at && at !== document.body && at.isConnected !== false) want = null;
      else if (n && !n.disabled && !n.hidden) want = null, n.focus();
      else if (!x.waiting) want = null;
    }
    function focus(pk, within) {
      want = { pk, within };
      const there = shown().filter(wanted);
      there.forEach(refocus);
      return there.length > 0;
    }
    function draw(x) {
      const { box, poll } = x, n = ++serial, pick = picked.get(keyOf(x));
      const held = box.contains(document.activeElement) && document.activeElement.dataset.pk;
      if (held) want = { pk: held, within: box };
      if (pick && sig(pick.poll) !== sig(poll)) {
        const named = pick.poll.anon === 1 && poll.anon !== 1, kept = named ? [] : stillThere(pick, poll);
        if (!named && (kept.length || !pick.ids.length)) picked.set(keyOf(x), { ...pick, poll, ids: kept });
        else picked.delete(keyOf(x));
        o.toast(named ? loc('Bình chọn này không còn ẩn danh nên lựa chọn chưa gửi của bạn đã được bỏ; hãy xem lại rồi chọn lại.') : kept.length ? loc('Bình chọn vừa thay đổi; hãy xem lại trước khi bỏ phiếu.') : loc('bình chọn vừa thay đổi; hãy xem lại rồi chọn lại'));
      }
      box.replaceChildren();
      x.rows = [];
      const q = h('div', 'dc-pollq', box, str(poll.q));
      q.id = 'pq' + n;
      box.setAttribute('aria-labelledby', q.id);
      x.meta = h('div', 'dc-pollmeta', box);
      const opts = h('div', 'dc-pollopts', box);
      opts.setAttribute('role', poll.multi === 1 ? 'group' : 'radiogroup');
      opts.setAttribute('aria-labelledby', q.id);
      for (const c of choicesOf(poll)) {
        const row = h('div', 'dc-pollopt', opts), label = h('label', '', row), input = h('input', '', label);
        Object.assign(input, { type: poll.multi === 1 ? 'checkbox' : 'radio', name: 'poll' + n, value: c.id });
        input.dataset.pk = `${keyOf(x)}/${c.id}`;
        h('span', 'dc-pollt', label, str(c.t));
        const count = h('span', 'dc-polln', row), bar = h('span', 'dc-pollbar', row), fill = h('span', '', bar), names = h('div', 'dc-pollnames', row);
        count.id = `pn${n}-${x.rows.length}`;
        bar.setAttribute('aria-hidden', 'true');
        input.setAttribute('aria-describedby', count.id);
        input.addEventListener('change', () => {
          picked.set(keyOf(x), { poll: x.poll, early: x.poll.multi === 1 && !resultOf(x) && picked.get(keyOf(x))?.early !== false, ids: x.rows.filter((r) => r.input.checked).map((r) => r.id) });
          for (const y of shown()) if (keyOf(y) === keyOf(x)) paint(y);
        });
        input.addEventListener('keydown', (e) => { if (e.key === 'Enter') e.preventDefault(), vote(x); });
        x.rows.push({ id: c.id, input, count, bar, fill, names });
      }
      const foot = h('div', 'dc-pollfoot', box);
      x.go = button('dc-tb dc-primary', foot, loc('Bỏ phiếu'));
      x.back = button('dc-tb', foot, loc('Rút phiếu'));
      x.go.dataset.pk = keyOf(x) + '/\0go';
      x.back.dataset.pk = keyOf(x) + '/\0back';
      x.go.addEventListener('click', () => vote(x));
      x.back.addEventListener('click', () => send(x, []));
      x.said = h('span', 'dc-pollsaid', foot);
      x.said.setAttribute('role', 'status');
      x.edit = button('dc-tb dc-polledit', foot, loc('Sửa bình chọn'));
      x.edit.dataset.pk = keyOf(x) + '/\0edit';
      x.edit.addEventListener('click', () => change(x.id));
      x.hint = h('p', 'dc-pollhint', box, loc('Không ai thấy tên bạn trong ứng dụng, kể cả tác giả. Người khác vẫn có thể đoán ra khi số phiếu đổi lúc bạn đang xem trang, và máy chủ có lưu ai chọn gì.') + ' ');
      x.hint.hidden = poll.anon !== 1;
      x.help = h('a', '', x.hint, loc('Tìm hiểu thêm'));
      x.help.target = '_blank';
      x.help.rel = 'noopener noreferrer';
      paint(x);
    }

    const votable = (x) => o.mode() === 'live' && Boolean(resultOf(x)?.can);
    function tickable(x) {
      const k = known.get(x.source);
      return votable(x) || (o.mode() === 'live' && x.waiting && !resultOf(x) && Boolean(!k || k.polls));
    }
    function choiceNow(x) {
      const there = new Set(x.rows.map((r) => r.id)), r = resultOf(x), mine = list(r?.mine), pick = r && !r.can ? null : picked.get(keyOf(x));
      const ids = !pick ? mine : pick.early && x.poll.multi === 1 ? [...new Set([...mine, ...pick.ids])] : pick.ids;
      return ids.filter((id) => there.has(id));
    }
    function paint(x) {
      const r = resultOf(x), can = votable(x), now = new Set(choiceNow(x)), mine = list(r?.mine), res = isObj(r?.result) ? r.result : null;
      const { close } = x.poll, over = r ? !r.open : close > 0 && Date.now() / 1000 >= close;
      x.meta.textContent = meta(x.poll, r) + (over ? ' · ' + loc('đã đóng') : close > 0 ? ' · ' + loc('đóng lúc {0}', timeText(close)) : '');
      x.box.classList.toggle('dc-pollover', over);
      const voters = Number(res?.voters) || 0;
      for (const row of x.rows) {
        const n = Number(res?.counts?.[row.id]) || 0, part = voters ? Math.round((n / voters) * 100) : 0, names = list(res?.names?.[row.id]);
        row.input.checked = now.has(row.id);
        row.input.disabled = !tickable(x);
        row.count.textContent = res ? loc('{0} phiếu · {1}%', n, part) : '';
        row.bar.hidden = !res;
        row.fill.style.width = part + '%';
        row.names.textContent = names.join(', ') + (n > names.length && names.length ? loc(' và {0} người khác', n - names.length) : '');
        row.names.hidden = !names.length;
      }
      x.edit.hidden = Boolean(x.source) || !o.canEdit();
      const help = str(known.get(x.source)?.help);
      x.help.hidden = !/^https?:/.test(help) || !r?.can;
      if (!x.help.hidden) x.help.href = help;
      const same = mine.length === now.size && mine.every((id) => now.has(id));
      x.go.hidden = !can;
      x.go.textContent = mine.length ? loc('Đổi phiếu') : loc('Bỏ phiếu');
      x.go.disabled = x.busy || same || !now.size;
      x.back.hidden = !can || !mine.length;
      x.back.disabled = Boolean(x.busy);
      const said = [mine.length ? loc('Bạn đã bỏ phiếu') : '', res ? loc('{0} người đã bỏ phiếu', voters) : '', o.mode() === 'draft' ? loc('Bỏ phiếu được sau khi bạn xuất bản bản nháp') : ''].filter(Boolean).join(' · ');
      if (x.said.textContent !== said) x.said.textContent = said;
      refocus(x);
    }

    function vote(x) {
      if (!votable(x) || x.go.disabled) return;
      return send(x, choiceNow(x));
    }
    async function send(x, choices) {
      if (x.busy) return;
      const sent = picked.get(keyOf(x));
      x.busy = true;
      paint(x);
      try {
        const r = await act(x.source, { act: 'vote', block: x.id, choices, poll: x.poll });
        asked.set(x.source, (asked.get(x.source) || 0) + 1);
        const was = known.get(x.source) || {};
        known.set(x.source, { ...was, polls: { ...was.polls, [x.id]: r } });
        if (picked.get(keyOf(x)) === sent) picked.delete(keyOf(x));
      } catch (err) {
        o.toast(err.message);
        soon(x.source);
      }
      x.busy = false;
      for (const y of shown()) if (keyOf(y) === keyOf(x)) y.busy = false, paint(y);
      if (!choices.length) x.rows[0]?.input.focus();
      else if (document.activeElement === x.go || !document.activeElement || document.activeElement === document.body) (x.rows.find((r) => r.input.checked)?.input || x.go).focus();
    }

    async function clear(id, saw, next) {
      const h = await act('', { act: 'held', block: id, ...(next ? { next } : {}) });
      if (next && (!h.held || h.fits)) return false;
      if (!h.held) return o.toast(loc('Bình chọn này chưa có phiếu.')), true;
      if (!confirm(next ? loc('Phiếu đã có không giữ được với thay đổi này. Xoá mọi phiếu và lưu?') : loc('Xoá mọi phiếu của bình chọn này? Không lấy lại được.'))) return true;
      await act('', { act: 'clear', block: id, round: h.round, poll: saw, ...(next ? { next } : {}) });
      o.toast(loc('Đã xoá mọi phiếu.'));
      everySource();
      return true;
    }
    async function free(id, next) {
      if (o.mode() !== 'live') return true;
      try {
        const h = await act('', { act: 'held', block: id, next });
        if (!h.held || h.fits) return true;
        if (!confirm(loc('Khối này từng là một bình chọn và còn giữ phiếu. Xoá mọi phiếu đó và lưu?'))) return false;
        await act('', { act: 'clear', block: id, round: h.round });
        return true;
      } catch (err) {
        if (!err.offline) o.toast(err.message);
        return Boolean(err.offline);
      }
    }
    async function change(id) {
      const was = o.block(id)?.poll;
      if (!was || !o.canEdit()) return;
      const poll = await ask(was, () => clear(id, was));
      if (!poll || !o.block(id)?.poll || !o.canEdit() || sig(poll) === sig(was)) return;
      try {
        if (o.mode() === 'live' && await clear(id, was, poll)) return;
      } catch (err) {
        if (!err.offline) return o.toast(err.message);
      }
      o.patch(id, { poll });
    }

    function ask(was, clear, seed = '') {
      dialog?.done(null);
      const from = document.activeElement;
      return new Promise((ok) => {
        const el = h('div', 'dc-tkdlg dc-polldlg', o.root), rows = [];
        const done = (v) => {
          if (dialog?.el !== el) return;
          dialog = null;
          el.remove();
          if (from?.isConnected) from.focus?.();
          ok(v);
        };
        dialog = { el, done };
        el.setAttribute('role', 'dialog');
        el.setAttribute('aria-modal', 'true');
        el.setAttribute('aria-label', loc('Bình chọn'));
        const field = (tag, label, parent = el) => {
          const wrap = h('label', 'dc-tkfield', parent);
          h('span', '', wrap, label);
          const c = h(tag, 'dc-type', wrap);
          c.setAttribute('aria-label', label);
          return c;
        };
        const tick = (label, on) => {
          const wrap = h('label', 'dc-polltick', el), c = h('input', '', wrap);
          Object.assign(c, { type: 'checkbox', checked: on });
          c.setAttribute('aria-label', label);
          h('span', '', wrap, label);
          return c;
        };
        const q = field('input', loc('Câu hỏi'));
        Object.assign(q, { type: 'text', maxLength: Q_MAX, value: str(was?.q) || oneLine(seed).slice(0, Q_MAX) });
        const box = h('div', 'dc-pollrows', el);
        box.setAttribute('role', 'group');
        box.setAttribute('aria-label', loc('Các lựa chọn'));
        const add = button('dc-tb', el, loc('+ Thêm lựa chọn'));
        const number = () => {
          rows.forEach((r, i) => {
            r.input.setAttribute('aria-label', loc('Lựa chọn {0}', i + 1));
            r.input.placeholder = loc('Lựa chọn {0}', i + 1);
            r.drop.setAttribute('aria-label', loc('Bỏ lựa chọn {0}', i + 1));
            r.drop.disabled = rows.length <= MIN_CHOICES;
          });
          add.disabled = rows.length >= MAX_CHOICES;
        };
        const put = (c) => {
          const row = h('div', 'dc-pollrow', box), input = h('input', 'dc-type', row), drop = button('dc-tb', row, '×'), r = { id: c.id, input, drop };
          Object.assign(input, { type: 'text', maxLength: C_MAX, value: str(c.t) });
          input.addEventListener('keydown', (e) => {
            if (e.key !== 'Enter' || e.isComposing) return;
            e.preventDefault();
            const next = rows[rows.indexOf(r) + 1];
            if (next) next.input.focus();
            else if (rows.length < MAX_CHOICES) put(blank()).input.focus();
          });
          drop.addEventListener('click', () => {
            const i = rows.indexOf(r);
            rows.splice(i, 1);
            row.remove();
            number();
            rows[Math.min(i, rows.length - 1)].input.focus();
          });
          rows.push(r);
          number();
          return r;
        };
        const blank = () => ({ id: 'c' + Math.random().toString(36).slice(2, 12), t: '' });
        const had = choicesOf(was);
        for (const c of had.length ? had : [blank(), blank()]) put(c);
        add.addEventListener('click', () => put(blank()).input.focus());
        const multi = tick(loc('Chọn được nhiều lựa chọn'), was?.multi === 1), anon = tick(loc('Ẩn danh: không hiện ai chọn gì'), was?.anon === 1);
        h('p', 'dc-pollhint', el, loc('Khi đã có phiếu, bạn chỉ sửa được chữ (người xem sẽ được báo), hiện kết quả muộn hơn, lùi giờ đóng hoặc đóng ngay. Nếu kết quả hiện ngay từ đầu, bạn cũng đặt được giờ đóng khi chưa có. Đóng rồi thì không mở lại được. Muốn đổi khác thì phải xoá mọi phiếu.'));
        const show = field('select', loc('Khi nào hiện kết quả'));
        for (const [v, t] of [['', loc('Sau khi người xem bỏ phiếu')], ['now', loc('Ngay từ đầu')], ['closed', loc('Sau khi đóng bình chọn')]]) h('option', '', show, t).value = v;
        show.value = str(was?.show);
        const pub = tick(loc('Người xem qua link công khai và site cũng thấy kết quả'), was?.public === 1);
        const end = field('input', loc('Tự đóng lúc (giờ của bạn, để trống nếu không)')), first = was?.close > 0 ? localInput(was.close) : '';
        Object.assign(end, { type: 'datetime-local', value: first });
        let closeNow = false;
        end.addEventListener('input', () => { closeNow = false; });
        button('dc-tb', el, loc('Đóng ngay')).addEventListener('click', () => { closeNow = true; end.value = localInput(serverNow()); });
        const err = h('p', 'dc-pollerr', el);
        err.setAttribute('role', 'alert');
        const save = () => {
          const at = closeNow ? serverNow() : end.value === first ? was?.close || 0 : end.value ? Math.floor(new Date(end.value).getTime() / 1000) : 0;
          const p = { q: oneLine(q.value), choices: rows.map((r) => ({ id: r.id, t: oneLine(r.input.value) })).filter((c) => c.t),
            ...(multi.checked ? { multi: 1 } : {}), ...(anon.checked ? { anon: 1 } : {}), ...(show.value ? { show: show.value } : {}), ...(pub.checked ? { public: 1 } : {}), ...(at > 0 ? { close: at } : {}) };
          const wrong = problem(p);
          if (!wrong) return done(p);
          err.textContent = wrong;
          (p.q ? rows.find((r) => !oneLine(r.input.value))?.input || rows[0].input : q).focus();
        };
        const acts = h('div', 'dc-tkacts', el);
        if (was && clear && o.mode() === 'live') {
          button('dc-tb dc-tkclear', acts, loc('Xoá mọi phiếu')).addEventListener('click', () => {
            clear().catch((e) => o.toast(e.message));
          });
        }
        button('dc-tb', acts, loc('Huỷ')).addEventListener('click', () => done(null));
        button('dc-tb dc-primary', acts, loc('Lưu')).addEventListener('click', save);
        el.addEventListener('keydown', (e) => {
          if (e.key === 'Escape') return e.preventDefault(), done(null);
          if (e.key !== 'Tab') return;
          const all = [...el.querySelectorAll('input,select,button')].filter((n) => !n.disabled), edge = e.shiftKey ? all[0] : all.at(-1);
          if (document.activeElement === edge) e.preventDefault(), (e.shiftKey ? all.at(-1) : all[0]).focus();
        });
        q.focus();
      });
    }

    document.addEventListener('visibilitychange', () => { if (!document.hidden) everySource(); });
    return {
      mount, free, focus, ask: (seed) => ask(null, null, seed),
      changed: () => everySource(Math.random() * SPREAD_MS),
      refetch: () => everySource(),
      paint: () => shown().forEach(paint),
      settle() {
        if (fresh) fresh = false, everySource();
      },
      clear() {
        known.clear();
        picked.clear();
        shown().forEach(paint);
      },
    };
  }

  window.DocPoll = { create, localInput };
})();
