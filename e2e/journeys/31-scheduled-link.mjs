import { day } from '../dates.mjs';

const phone = { phone: true, dark: true, width: 360, height: 844 };
const local = (ms) => {
  const at = new Date(Date.now() + ms), two = (n) => String(n).padStart(2, '0');
  return `${at.getFullYear()}-${two(at.getMonth() + 1)}-${two(at.getDate())}T${two(at.getHours())}:${two(at.getMinutes())}`;
};
const DAY = 86400000;
const link = (t, id, body) => t.api('an', 'PATCH', `/pages/${id}/public-link`, body);
const soon = (ms) => new Date(Date.now() + ms).toISOString();
const wide = (page) => page.eval(() => document.documentElement.scrollWidth > innerWidth);

export default [
  {
    name: 'Scheduled link: visitors see only the time, then the page opens by itself',
    people: { an: 'An' },
    async run(t) {
      const id = await t.html('an', 'Ra mắt tháng tới', '<h1>Nội dung ra mắt</h1>');
      const path = await t.publicLink('an', id);
      const an = await t.open('an', `/a/${id}`, phone);
      await an.click('Chia sẻ');
      const when = local(DAY);
      await an.set('Giờ mở của liên kết', when);
      await an.click('Lưu tuỳ chọn liên kết');
      await an.see('Trước đó, khách chỉ thấy giờ mở.');
      await an.value('Giờ mở của liên kết', when);
      t.equal(await wide(an), false);
      t.equal(new Date((await t.api('an', 'GET', `/pages/${id}/public-link`)).opens_at).getTime(), new Date(when).getTime());

      const early = await t.visitor(path, phone);
      await early.see('Liên kết chưa mở');
      await early.see(when.slice(11));
      await early.gone('Ra mắt tháng tới');
      t.equal(await early.eval(() => /Ra mắt|og:/.test(document.documentElement.outerHTML)), false);
      t.equal(await wide(early), false);

      await link(t, id, { opens_at: soon(6000) });
      const visitor = await t.visitor(path);
      await visitor.see('Liên kết chưa mở');
      await visitor.frame('Ra mắt tháng tới').see('Nội dung ra mắt', { ms: 15000 });
      await visitor.gone('Liên kết chưa mở');
    },
  },
  {
    name: 'Scheduled link: the password is asked only once the link opens',
    people: { an: 'An' },
    async run(t) {
      const id = await t.html('an', 'Bảng giá mới', '<h1>Giá mới</h1>');
      const path = await t.publicLink('an', id);
      await link(t, id, { opens_at: soon(6000), password: 'mat-khau-thu' });
      const visitor = await t.visitor(path, { lang: 'en' });
      await visitor.see('This link is not open yet');
      await visitor.gone('password');
      await visitor.see('This page needs a password', { ms: 15000 });
      await visitor.fill({ css: 'input[name=password]' }, 'mat-khau-thu');
      await visitor.press('Enter');
      await visitor.frame('Bảng giá mới').see('Giá mới');
    },
  },
  {
    name: 'Scheduled link: a share dialog opened earlier keeps the time set elsewhere',
    people: { an: 'An' },
    async run(t) {
      const id = await t.html('an', 'Bản tin', '<h1>Bản tin</h1>');
      await t.publicLink('an', id);
      const options = () => t.api('an', 'GET', `/pages/${id}/public-link`);
      const an = await t.open('an', `/a/${id}`);
      await an.click('Chia sẻ');
      await an.has('Giờ mở của liên kết');
      await link(t, id, { opens_at: soon(DAY), expires: day(7) });
      const before = await options();
      await an.click(/^Cho khách bình luận/);
      await an.click('Lưu tuỳ chọn liên kết');
      await an.see('Trước đó, khách chỉ thấy giờ mở.');
      t.equal(await options(), { ...before, guest_comments: true });
      await an.set('Ngày hết hạn của liên kết', day(9));
      await an.click(/^Cho khách bình luận/);
      await an.click('Lưu tuỳ chọn liên kết');
      await an.until('the new day is stored', async () => (await options()).expires === day(9));
      t.equal(await options(), { ...before, expires: day(9), guest_comments: false });
    },
  },
  {
    name: 'QR code: shown in the share dialog, saved and printed with the title and link',
    people: { an: 'An' },
    async run(t) {
      const id = await t.html('an', 'Vé mời', '<h1>Vé</h1>');
      const path = await t.publicLink('an', id);
      const an = await t.open('an', `/a/${id}`, phone);
      await an.click('Chia sẻ');
      await an.click('Mã QR');
      await an.until('the code is drawn', () => an.eval(() => document.querySelector('#share-body img[src$="qr.svg"]')?.naturalWidth > 0));
      t.equal(await wide(an), false);
      const png = await an.download(() => an.click('Lưu PNG'));
      t.equal(png.data.subarray(1, 4).toString(), 'PNG');
      const sheet = await t.open('an', `/a/${id}/public/qr`, { dark: true });
      await sheet.see('Vé mời');
      await sheet.see(path);
      t.equal(await sheet.eval(() => getComputedStyle(document.body).backgroundColor), 'rgb(255, 255, 255)');
      t.equal(await sheet.count('header, nav, aside'), 0);
      await sheet.send('Emulation.setEmulatedMedia', { media: 'print' });
      t.equal(await sheet.eval(() => getComputedStyle(document.querySelector('[data-print]')).display), 'none');
    },
  },
];
