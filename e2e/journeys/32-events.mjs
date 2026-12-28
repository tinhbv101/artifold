import { day, vnDate } from '../dates.mjs';

const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
const fits = (page) => page.eval(() => document.documentElement.scrollWidth <= innerWidth);
const cell = (d) => ({ css: `[data-date="${d}"]` });
const texts = (page) => page.eval(() => document.querySelector('main').textContent);

export default [
  {
    name: 'Events: make a weekly private meeting, answer it, move one, change the rest and cancel, unseen by others',
    people: { an: 'An', binh: 'Bình', chi: 'Chi', khach: { name: 'Khách Ngoài', guest: true } },
    async run(t) {
      const [first, second, third] = [day(14), day(21), day(28)], moved = day(22);
      const kin = await t.page('an', 'tai-lieu-trong', 'Biên bản kín');
      const an = await t.open('an', `/calendar?date=${first}`);
      await an.click('Sự kiện mới');
      await an.at(/calendar\/events\/new/);
      await an.fill('Tên sự kiện', 'Họp <b>tuần</b>');
      await an.gone('Vào các ngày');
      await an.set('Bắt đầu', `${first}T09:00`);
      await an.set('Kết thúc', `${first}T10:00`);
      await an.set({ css: 'select[name=repeat]' }, 'Hằng tuần');
      await an.see('Vào các ngày');
      await an.set('Số lần', '3');
      await an.fill('Địa điểm hoặc liên kết', 'https://meet.example.test/hop');
      await an.fill('Trang liên quan', `${t.stack.app}/a/${kin}`);
      await an.click('Riêng tư');
      await an.click({ css: 'label', name: new RegExp(`^Bình.*${t.email('binh')}`) });
      await an.click('Lưu');
      await an.at(/calendar\/events\/[^/]+\?day=/);
      await an.see('Họp <b>tuần</b>', { css: 'h1' });
      await an.see('Biên bản kín');
      const path = await an.eval(() => location.pathname);

      const binh = await t.open('binh', '/activity');
      await binh.click(/mời bạn dự “Họp <b>tuần<\/b>”/);
      await binh.at(new RegExp(path));
      await binh.gone('Biên bản kín');
      await binh.hasNot('Huỷ sự kiện');
      await binh.click('Đi');
      await binh.has({ css: 'button[aria-pressed=true]', name: 'Đi' });

      const chi = await t.open('chi', `/calendar?date=${first}`);
      await chi.has(cell(first));
      t.equal((await texts(chi)).includes('Họp'), false);
      t.equal((await t.api('chi', 'GET', `/events?from=${first}&to=${third}&timezone=${zone}`)).items, []);

      await an.goto(`${path}?day=${second}`);
      await an.click('Dời lần này');
      await an.value('Bắt đầu', `${second}T09:00`);
      await an.set('Bắt đầu', `${moved}T14:00`);
      await an.set('Kết thúc', `${moved}T15:00`);
      await an.click('Lưu');
      await an.see('Đã dời');
      await an.see(vnDate(moved));
      t.equal((await t.api('binh', 'GET', `/events?from=${first}&to=${third}&timezone=${zone}`)).items.map((e) => e.start.slice(0, 16)), [`${first}T09:00`, `${moved}T14:00`, `${third}T09:00`]);

      await an.goto(`${path}?day=${third}`);
      await an.click('Sửa từ đây trở đi');
      await an.fill('Tên sự kiện', 'Họp tháng');
      await an.click('Lưu');
      await an.see('Họp tháng', { css: 'h1' });
      await binh.goto(`/calendar?date=${third}`);
      await binh.see('Họp tháng', cell(third));

      await an.goto(`${path}?day=${first}`);
      await an.click('Huỷ sự kiện');
      await an.click('Lần này và mọi lần sau');
      await an.click({ css: 'dialog button', name: 'Huỷ sự kiện' });
      await an.at(/calendar(\?|$)/);
      t.equal((await t.api('binh', 'GET', `/events?from=${first}&to=${third}&timezone=${zone}`)).items.map((e) => e.title), ['Họp tháng']);
      await binh.goto('/activity');
      await binh.see('đã huỷ “Họp <b>tuần</b>”');

      await t.tool('an', 'event_write', { title: 'Cả đội nghỉ', start: first, end: first, all_day: true, timezone: zone });
      await chi.reload();
      await chi.see('Cả đội nghỉ', cell(first));
      const khach = await t.open('khach', `/calendar?date=${first}`);
      await khach.hasNot('Sự kiện mới');
      t.equal((await texts(khach)).includes('Cả đội nghỉ'), false);
    },
  },
  {
    name: 'Events: on a phone in the dark, a wrong form keeps what was typed and My work shows the event',
    people: { an: 'An' },
    async run(t) {
      const an = await t.open('an', '/calendar', { phone: true, dark: true, width: 390, height: 844 });
      const today = await an.eval(() => { const d = new Date(); return [d.getFullYear(), d.getMonth() + 1, d.getDate()].map((n) => String(n).padStart(2, '0')).join('-'); });
      await an.click('Sự kiện mới');
      await an.fill('Tên sự kiện', 'Ngày hội');
      await an.set({ css: 'select[name=when]' }, 'Cả ngày');
      await an.set('Ngày đầu', today);
      await an.set('Ngày cuối', '2000-01-01');
      t.equal(await fits(an), true);
      await an.click('Lưu');
      await an.see('giờ kết thúc phải sau giờ bắt đầu', { css: '[role=alert]' });
      await an.value('Tên sự kiện', 'Ngày hội');
      await an.set('Ngày cuối', today);
      await an.click('Lưu');
      await an.see('Ngày hội', { css: 'h1' });
      t.equal(await fits(an), true);
      await an.goto('/my-work');
      await an.see('Ngày hội');
      await an.click({ css: 'main a', name: /Ngày hội/ });
      await an.at(/calendar\/events\//);
    },
  },
];
