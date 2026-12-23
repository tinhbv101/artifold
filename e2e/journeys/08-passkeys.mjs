const authenticator = async (page) => {
  await page.send('WebAuthn.enable');
  return (await page.send('WebAuthn.addVirtualAuthenticator', {
    options: { protocol: 'ctap2', transport: 'internal', hasResidentKey: true, hasUserVerification: true, isUserVerified: true, automaticPresenceSimulation: true },
  })).authenticatorId;
};
const signOut = async (page) => {
  await page.click('Tài khoản');
  await page.click('Đăng xuất');
  await page.at(/^\/login/);
};

export default [
  {
    name: 'Passkey: added, used to sign in and removed, which ends the session it opened',
    people: { an: 'An' },
    async run(t) {
      const an = await t.open('an', '/settings/passkeys', { session: t.stack.freshSession(t.account('an').id) });
      const id = await authenticator(an);
      const whoami = async () => {
        const { cookies } = await an.send('Network.getCookies', { urls: [t.stack.app] });
        const token = cookies.find((c) => c.name === '__Host-tp_session').value;
        return async () => (await fetch(`${t.stack.app}/api/v1/pages`, { headers: { Authorization: `Bearer ${token}` } })).status;
      };
      await an.see('Bạn chưa có passkey nào.');
      await an.fill('Tên passkey', 'Máy của An');
      await an.click('Thêm passkey');
      await an.see('Máy của An', { css: 'ul.sheet' });
      await an.see('chưa dùng lần nào');
      await an.goto('/activity');
      await an.see('Máy của An');
      await signOut(an);

      await an.goto('/login?next=/settings/passkeys');
      await an.send('WebAuthn.setUserVerified', { authenticatorId: id, isUserVerified: false });
      await an.click('Đăng nhập bằng passkey');
      await an.see('Đã huỷ hoặc hết thời gian chờ passkey. Hãy thử lại.', { ms: 30000 });
      await an.send('WebAuthn.setUserVerified', { authenticatorId: id, isUserVerified: true });
      await an.click('Đăng nhập bằng passkey');
      await an.at('/settings/passkeys');
      await an.see('dùng lần cuối');
      const status = await whoami();
      t.equal(await status(), 200);

      await an.click('Gỡ passkey Máy của An');
      await an.see('kể cả phiên hiện tại nếu bạn đã đăng nhập bằng nó');
      await an.click('Gỡ');
      await an.at(/^\/login/);
      t.equal(await status(), 401);

      await an.click('Đăng nhập bằng passkey');
      await an.see('Không đăng nhập được bằng passkey này.');
      await an.goto('/');
      await an.at(/^\/login/);
    },
  },
];
