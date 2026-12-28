import { day } from '../dates.mjs';

const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
const fits = (page) => page.eval(() => document.documentElement.scrollWidth <= innerWidth);
const text = (page) => page.until('there is no main part', () => page.eval(() => document.readyState === 'complete' && document.querySelector('main')?.textContent));
const start = (n, value) => [{ css: `input[name=starts]:nth-of-type(${n})` }, value];
const answers = (page) => page.eval(() => [...document.querySelectorAll('input[name^=slot-]:checked')].map((i) => i.value));

export default [
  {
    name: 'Meeting time: ask from the event form, answer with the keyboard, choose once, unseen by others',
    people: { an: 'An', binh: 'Bình', chi: 'Chi', dung: 'Dung', khach: { name: 'Khách Ngoài', guest: true } },
    async run(t) {
      const [first, second] = [day(14), day(15)];
      await t.tool('binh', 'event_write', { title: 'Khám răng kín', start: `${first}T09:00`, end: `${first}T10:00`, timezone: zone, private: true });
      const an = await t.open('an', '/calendar/events/new');
      await an.click('Hỏi giờ rảnh');
      await an.at(/calendar\/times\/new/);
      await an.fill('Tên sự kiện', 'Họp <b>quý</b>');
      await an.set(...start(1, `${first}T09:30`));
      await an.set(...start(2, `${second}T14:00`));
      await an.click({ css: 'label', name: new RegExp(`^Bình.*${t.email('binh')}`) });
      await an.click({ css: 'label', name: new RegExp(`^Chi.*${t.email('chi')}`) });
      await an.click('Sự kiện riêng tư');
      await an.click('Gửi câu hỏi');
      await an.at(/calendar\/times\/[^/]+$/);
      await an.see('Họp <b>quý</b>', { css: 'h1' });
      const path = await an.eval(() => location.pathname);

      const binh = await t.open('binh', '/activity');
      await binh.click(/hỏi bạn rảnh lúc nào cho “Họp <b>quý<\/b>”/);
      await binh.at(new RegExp(path));
      await binh.see('Bạn đã có việc lúc này');
      await binh.hasNot('Chọn giờ này và mời mọi người');
      await binh.eval(() => document.querySelector('input[name=slot-1]').focus());
      await binh.press('ArrowRight');
      await binh.press('Tab');
      await binh.press('Space');
      t.equal(await answers(binh), ['maybe', 'yes']);
      await binh.press('Tab');
      await binh.press('Enter');
      await binh.see('Bạn đã trả lời');
      t.equal(await answers(binh), ['maybe', 'yes']);

      const chi = await t.open('chi', path);
      t.equal((await text(chi)).includes('Bạn đã có việc'), false);
      await an.reload();
      const seen = await text(an);
      t.equal([seen.includes('Khám'), seen.includes('đã có việc'), seen.includes('1/2 người đã trả lời')], [false, false, true]);

      const dung = await t.open('dung', path);
      t.equal((await text(dung)).includes('Họp'), false);
      await dung.goto('/calendar/times');
      t.equal((await text(dung)).includes('Họp'), false);
      const khach = await t.open('khach', path);
      t.equal((await text(khach)).includes('Họp'), false);

      const other = await t.open('an', path);
      await other.click({ css: 'label:has(input[name=slot][value="1"])' });
      await an.click({ css: 'label:has(input[name=slot][value="2"])' });
      await an.click('Chọn giờ này và mời mọi người');
      await an.at(/calendar\/events\/[^/]+/);
      await other.click('Chọn giờ này và mời mọi người');
      await other.see('đã chọn một giờ khác', { css: '[role=alert]' });
      const events = (await t.api('binh', 'GET', `/events?from=${first}&to=${second}&timezone=${zone}&mine=true`)).items;
      t.equal(events.map((e) => [e.title, e.start.slice(0, 16)]), [['Khám răng kín', `${first}T09:00`], ['Họp <b>quý</b>', `${second}T14:00`]]);
      await chi.goto(path);
      await chi.click('Mở sự kiện');
      await chi.see('Họp <b>quý</b>', { css: 'h1' });
    },
  },
  {
    name: 'Meeting time: on a phone in the dark, a wrong form keeps what was typed, the grid fits and closing asks first',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const [first, second] = [day(10), day(11)];
      const an = await t.open('an', '/calendar/times/new', { phone: true, dark: true, width: 390, height: 844 });
      await an.value('Múi giờ', zone);
      await an.fill('Tên sự kiện', 'Bàn việc');
      await an.set(...start(1, `${first}T09:00`));
      await an.click({ css: 'label', name: new RegExp(`^Bình.*${t.email('binh')}`) });
      t.equal(await fits(an), true);
      await an.click('Gửi câu hỏi');
      await an.see('hãy đưa ra từ 2 đến 20 khung giờ', { css: '[role=alert]' });
      await an.value('Tên sự kiện', 'Bàn việc');
      await an.set(...start(2, `${second}T09:00`));
      await an.click('Gửi câu hỏi');
      await an.see('Bàn việc', { css: 'h1' });
      t.equal(await fits(an), true);
      const path = await an.eval(() => location.pathname);

      const binh = await t.open('binh', path, { phone: true, dark: true, width: 390, height: 844 });
      await binh.click({ css: 'label:has(input[name=slot-1][value=no])' });
      await binh.click({ css: 'label:has(input[name=slot-2][value=yes])' });
      t.equal(await fits(binh), true);
      await binh.click('Lưu câu trả lời');
      await binh.see('Bạn đã trả lời');

      await an.click('Đóng, không chọn giờ');
      await an.click({ css: 'dialog button', name: 'Đóng, không chọn giờ' });
      await an.see('Đã đóng');
      await an.hasNot('Chọn giờ này và mời mọi người');
      await binh.reload();
      await binh.hasNot('Lưu câu trả lời');
    },
  },
];
