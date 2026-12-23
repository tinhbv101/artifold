const copies = (page) => page.eval(async () => {
  const out = [];
  for (const name of await caches.keys()) {
    if (name.startsWith('artifold-copies-')) out.push(...(await (await caches.open(name)).keys()).map((r) => new URL(r.url).pathname));
  }
  return out;
});
const keeps = (page, path) => page.until(`never keeps ${path}`, async () => (await copies(page)).includes(path), 20000);
const drops = (page, path) => page.until(`still keeps ${path}`, async () => !(await copies(page)).includes(path), 20000);
const ready = (page) => page.until('the worker never starts', () => page.eval(async () => (await navigator.serviceWorker.getRegistration())?.active?.state === 'activated'), 20000);

export default [
  {
    name: 'A document is read offline and its copies go away at sign-out',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.blank('an', 'doc', 'Kế hoạch');
      const shared = await t.blank('binh', 'doc', 'Của Bình');
      await t.share('binh', shared, 'an', 'viewer');
      const an = await t.open('an', `/a/${shared}`);
      await an.goto(`/a/${id}`);
      await an.goto('/');
      await ready(an);
      await keeps(an, `/offline/a/${id}`);
      await keeps(an, `/offline/a/${shared}`);

      await an.offline();
      await an.goto(`/a/${id}`);
      await an.see('Notes', { css: 'article' });
      await an.see('Bản lưu lúc');
      t.equal(await an.count('script, iframe, form'), 0);
      await an.goto('/');
      await an.see('Trang đọc khi mất mạng');
      await an.see('Kế hoạch', { css: '[data-offline-list]' });
      await an.offline(false);

      await t.api('binh', 'DELETE', `/pages/${shared}/shares/${encodeURIComponent(t.email('an'))}`);
      await an.goto('/');
      await drops(an, `/offline/a/${shared}`);
      await keeps(an, `/offline/a/${id}`);

      await an.click('Tài khoản');
      await an.click('Đăng xuất');
      await an.at(/^\/login/);
      await drops(an, `/offline/a/${id}`);
      t.equal(await copies(an), []);
    },
  },
];
