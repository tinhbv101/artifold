const ahead = 12 - new Date().getUTCHours();
const zone = ahead === 0 ? 'Etc/GMT' : `Etc/GMT${ahead > 0 ? '-' : '+'}${Math.abs(ahead)}`;
const today = new Date(Date.now() + ahead * 3600_000).toISOString().slice(0, 10);
const phone = { phone: true, dark: true, width: 390, height: 844 };
const fits = (page) => page.eval(() => document.documentElement.scrollWidth <= innerWidth);
const text = (page) => page.until('there is no main part', () => page.eval(() => document.readyState === 'complete' && document.querySelector('main')?.textContent));
const field = (n) => ({ css: `label:nth-of-type(${n}) > textarea[name=answers]` });

async function asked(t, who, id) {
  for (let i = 0; i < 100; i++) {
    if ((await t.api(who, 'GET', `/daily-reports/${id}`)).day) return;
    await new Promise((ok) => { setTimeout(ok, 400); });
  }
  throw new Error('nobody was asked within 40 s');
}

export default [
  {
    name: 'Daily report: create it, get asked, answer with the keyboard in two tabs, keep a document, unseen by others',
    people: { an: 'An', binh: 'Bình', chi: 'Chi', dung: 'Dung', khach: { name: 'Khách Ngoài', guest: true } },
    async run(t) {
      const an = await t.open('an', '/daily-reports');
      await an.click('Báo cáo mới');
      await an.at(/daily-reports\/new/);
      await an.fill('Tên báo cáo', 'Họp <b>nhanh</b>');
      await an.fill('Câu hỏi 1', 'Hôm qua làm gì?');
      await an.fill('Câu hỏi 2', 'Hôm nay làm gì?');
      await an.set({ css: 'input[name=time]' }, '12:00');
      await an.fill('Múi giờ', zone);
      for (const d of ['sat', 'sun']) await an.click({ css: `label:has(input[name=weekdays][value=${d}])` });
      await an.click({ css: 'label', name: new RegExp(`^Bình.*${t.email('binh')}`) });
      await an.click({ css: 'label', name: new RegExp(`^Chi.*${t.email('chi')}`) });
      await an.click('Tạo báo cáo');
      await an.at(/daily-reports\/[A-Z0-9]+$/);
      await an.see('Họp <b>nhanh</b>', { css: 'h1' });
      const path = await an.eval(() => location.pathname);
      const id = path.split('/').pop();
      await asked(t, 'an', id);

      const binh = await t.open('binh', '/activity');
      await binh.click(/Đến lúc trả lời “Họp <b>nhanh<\/b>”/);
      await binh.at(new RegExp(`${path}\\?day=${today}`));
      const other = await t.open('binh', path);
      await binh.eval(() => document.querySelector('textarea[name=answers]').focus());
      await binh.type('**Xong** bản nháp');
      await binh.press('Tab');
      await binh.type('Gửi duyệt');
      await binh.press('Tab');
      await binh.press('Enter');
      await binh.see('**Xong** bản nháp', { css: 'dd' });

      await other.set(field(1), 'Từ tab cũ');
      await other.click('Lưu câu trả lời');
      await other.see('đã được đổi ở nơi khác', { css: '[role=alert]' });
      await other.see('**Xong** bản nháp', { css: 'dd' });
      t.equal(await other.eval(() => document.querySelector('textarea[name=answers]').value), 'Từ tab cũ');
      await other.click('Lưu câu trả lời');
      await other.see('Từ tab cũ', { css: 'dd' });

      await an.goto(path);
      const seen = await text(an);
      t.equal([seen.includes('Từ tab cũ'), /Chưa trả lời:\s*Chi/.test(seen)], [true, true]);
      await an.click('Tạo tài liệu từ cả tuần');
      await an.at(/\/a\/[^/]+/);
      const page = await an.eval(() => location.pathname.split('/')[2]);
      for (const who of ['binh', 'dung']) {
        const reader = await t.open(who, `/a/${page}`);
        t.equal((await text(reader)).includes('Từ tab cũ'), false);
      }

      for (const who of ['dung', 'khach']) {
        const stranger = await t.open(who, path);
        t.equal((await text(stranger)).includes('Họp'), false);
        await stranger.goto('/daily-reports');
        t.equal((await text(stranger)).includes('Họp'), false);
      }
    },
  },
  {
    name: 'Daily report: on a phone in the dark, a wrong form keeps what was typed, questions wait a day and stopping asks first',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const an = await t.open('an', '/daily-reports/new', phone);
      await an.fill('Tên báo cáo', 'Đầu ngày');
      await an.set({ css: 'input[name=time]' }, '12:00');
      await an.fill('Múi giờ', zone);
      await an.fill('Câu hỏi 1', 'Có gì vướng?');
      t.equal(await fits(an), true);
      await an.click('Tạo báo cáo');
      await an.see('hãy chọn từ 1 đến 200 người', { css: '[role=alert]' });
      await an.value('Câu hỏi 1', 'Có gì vướng?');
      for (const d of ['sat', 'sun']) await an.click({ css: `label:has(input[name=weekdays][value=${d}])` });
      await an.click({ css: 'label', name: new RegExp(`^Bình.*${t.email('binh')}`) });
      await an.click('Tạo báo cáo');
      await an.see('Đầu ngày', { css: 'h1' });
      const path = await an.eval(() => location.pathname);
      await asked(t, 'an', path.split('/').pop());

      await an.click('Sửa báo cáo');
      await an.at(/\/edit$/);
      t.equal(await fits(an), true);
      await an.fill('Câu hỏi 1', 'Cần ai giúp?');
      await an.click('Lưu');
      await an.see('Cần ai giúp?', { css: 'dd' });
      t.equal(await fits(an), true);

      const binh = await t.open('binh', path, phone);
      await binh.see('Có gì vướng?');
      await binh.set(field(1), `Dòng rất dài ${'khôngdấucách'.repeat(20)}`);
      await binh.click('Lưu câu trả lời');
      await binh.see(/Dòng rất dài/, { css: 'dd' });
      t.equal(await fits(binh), true);
      await binh.hasNot('Dừng báo cáo');

      await an.click('Dừng báo cáo');
      await an.click({ css: 'dialog button', name: 'Dừng báo cáo' });
      await an.see('Đã dừng');
      await an.hasNot('Dừng báo cáo');
    },
  },
];
