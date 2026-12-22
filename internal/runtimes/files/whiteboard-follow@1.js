(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  window.Whiteboard.register((api) => {
    const { h, isObj, num, clamp, str } = api;
    const MINZ = 0.1, MAXZ = 4, MAX_XY = 1e6, IDLE_MS = 500, EPS = 0.5;
    const views = new Map(), followers = new Set();
    let lead = null, expect = null, final = false, idleTimer = 0, lastKey = '', presenting = null;

    const bar = h('div', 'wb-ui wb-follow-bar', api.root);
    bar.setAttribute('role', 'status');
    const barText = h('span', '', bar);
    const stopBtn = h('button', 'wb-follow-stop', bar);
    stopBtn.type = 'button';
    stopBtn.textContent = loc('Dừng');
    stopBtn.setAttribute('aria-label', loc('Dừng theo dõi'));
    const pill = h('div', 'wb-ui wb-followed', api.root);
    pill.setAttribute('role', 'status');

    function myView() {
      const v = api.view, r = api.root.getBoundingClientRect();
      const out = {
        x: clamp(Math.round((r.width / 2 - v.x) / v.z), -MAX_XY, MAX_XY),
        y: clamp(Math.round((r.height / 2 - v.y) / v.z), -MAX_XY, MAX_XY),
        z: Math.round(v.z * 1000) / 1000,
      };
      if (lead) out.follow = lead;
      if (presenting) out.artboard = presenting;
      return out;
    }
    function send() {
      clearTimeout(idleTimer);
      idleTimer = 0;
      const v = myView(), key = JSON.stringify(v);
      if (final || !api.me || key === lastKey) return;
      lastKey = key;
      api.setPresence({ view: v });
    }
    function sendSoon() {
      if (lead || followers.size) return send();
      if (!idleTimer) idleTimer = setTimeout(send, IDLE_MS);
    }

    function apply(v) {
      const r = api.root.getBoundingClientRect(), z = clamp(num(v.z, 1), MINZ, MAXZ);
      expect = { x: r.width / 2 - num(v.x, 0) * z, y: r.height / 2 - num(v.y, 0) * z, z };
      api.setView(expect);
    }
    function follow(client) {
      if (final || client === lead) return stop();
      lead = client;
      const v = views.get(client);
      if (v) apply(v);
      paint();
      send();
    }
    function stop() {
      if (!lead) return;
      lead = expect = null;
      paint();
      send();
    }

    function paint() {
      for (const c of followers) if (!api.peers.has(c)) followers.delete(c);
      bar.hidden = final || !lead;
      if (lead) barText.textContent = loc(`Đang theo dõi {0} · Esc để dừng`, str(api.peers.get(lead)?.by?.name) || loc('thành viên'));
      pill.hidden = final || !followers.size;
      pill.textContent = followers.size > 1 ? loc(`Bạn đang được theo dõi · {0}`, followers.size) : loc('Bạn đang được theo dõi');
    }

    api.follow = {
      get lead() { return lead; },
      start(client) { if (client !== lead) follow(client); },
      stop,
      present(id) {
        presenting = id || null;
        send();
      },
    };
    api.on('avatar', follow);
    api.on('presence', (p) => {
      if (!p?.client) return;
      const v = !p.gone && isObj(p.view) ? p.view : null;
      if (v) views.set(p.client, v);
      else views.delete(p.client);
      if (v && v.follow === api.me?.client) followers.add(p.client);
      else followers.delete(p.client);
      if (p.client === lead) {
        if (p.gone) return stop();
        if (v) apply(v);
      }
      paint();
    });
    api.on('view', (v) => {
      if (lead && expect && (Math.abs(v.x - expect.x) > EPS || Math.abs(v.y - expect.y) > EPS || Math.abs(v.z - expect.z) > 1e-6)) stop();
      sendSoon();
    });
    api.on('hello', ({ final: f }) => {
      final = Boolean(f);
      lastKey = '';
      followers.clear();
      views.clear();
      lead = expect = null;
      paint();
      send();
    });
    api.addKey((e) => {
      if (e.key !== 'Escape' || !lead) return false;
      stop();
      return true;
    });
    stopBtn.addEventListener('click', () => {
      stop();
      stopBtn.blur();
    });
    setInterval(() => {
      if (lead && !api.peers.has(lead)) stop();
      else paint();
    }, 5000);
    paint();
  });
})();
