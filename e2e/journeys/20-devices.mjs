const api = (t, token, path, method = 'GET') => fetch(`${t.stack.app}/api/v1${path}`, { method, headers: { Authorization: `Bearer ${token}` } });

const current = async (t, token) => (await (await api(t, token, '/sessions')).json()).sessions.find((s) => s.current).id;

const stream = async (t, token, page) => {
  const { url } = await (await api(t, token, `/pages/${page}/frame-url`)).json();
  const res = await fetch(new URL('_live/stream?since=0', url));
  t.equal(res.status, 200);
  const state = { open: true };
  (async () => { for await (const chunk of res.body) state.last = chunk.length; })().catch(() => {}).finally(() => { state.open = false; });
  return state;
};

export default [
  {
    name: 'Signed-in devices: one session is ended from another browser, then all others, and the API key stays',
    people: { an: 'An' },
    async run(t) {
      const id = t.account('an').id, [here, lost, tablet] = [1, 2, 3].map(() => t.stack.freshSession(id));
      const board = await t.blank('an', 'board', 'Bảng');
      const { key } = await t.api('an', 'POST', '/keys', { name: 'Máy chủ' });
      const lostRow = `form[action="/settings/devices/${await current(t, lost)}/end"]`;
      const live = { lost: await stream(t, lost, board), tablet: await stream(t, tablet, board) };

      const stranger = await t.open('an', `/a/${board}`, { session: lost });
      const an = await t.open('an', '/keys', { session: here });
      await an.click('Thiết bị đã đăng nhập');
      await an.at('/settings/devices');
      await an.see('Thiết bị này', { css: 'ul.sheet' });
      await an.see('không ảnh hưởng đến khoá API');

      await an.click({ css: `li:has(${lostRow}) button` });
      await an.see('Thiết bị đó bị đăng xuất ngay');
      await an.click({ css: `${lostRow} .btn-danger` });
      await an.hasNot({ css: lostRow });
      await an.until('the ended session keeps its live stream', () => !live.lost.open);
      t.equal([live.tablet.open, (await api(t, lost, '/pages')).status, (await api(t, tablet, '/pages')).status], [true, 401, 200]);
      await stranger.goto('/');
      await stranger.at(/^\/login/);

      await an.click('Kết thúc mọi phiên khác');
      await an.click('Kết thúc tất cả');
      await an.counts('ul.sheet > li', 1);
      await an.until('another session keeps its live stream', () => !live.tablet.open);
      t.equal([(await api(t, tablet, '/pages')).status, (await api(t, key, '/pages')).status, (await api(t, key, '/sessions')).status], [401, 200, 403]);
      await an.goto('/keys');
      await an.see('Máy chủ');
    },
  },
  {
    name: 'Signed-in devices: an administrator ends all sessions of a member without seeing them',
    people: { an: 'An' },
    async run(t) {
      const an = await t.open('an', '/');
      const admin = await t.open('admin', '/admin/whitelist');
      await admin.click(`Kết thúc mọi phiên của ${t.email('an')}`);
      await admin.see('Khoá API và passkey của họ vẫn dùng được.');
      await admin.click({ css: 'dialog[open] .btn-danger' });
      await an.until('the ended session still opens pages', async () => {
        await an.goto('/');
        return an.eval(() => location.pathname === '/login');
      });
      await admin.goto('/admin/audit');
      await admin.see('Kết thúc mọi phiên của một thành viên');
    },
  },
];
