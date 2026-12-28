const fits = (page) => page.eval(() => document.documentElement.scrollWidth <= innerWidth);
const numbers = { css: 'article' };

export default [
  {
    name: 'Goals: a number from a sheet asks before it is shown, reaches the team without its source and stops with the binder',
    people: { an: 'An', binh: 'Bình', chi: 'Chi', khach: { name: 'Khách Ngoài', guest: true } },
    async run(t) {
      const sheet = await t.page('an', 'ngan-sach', 'Lương kín');
      await t.tool('an', 'sheet_write', { id: sheet, ops: [{ set: 'H30', input: 1500 }] });

      const an = await t.open('an', '/');
      await an.goto('/goals');
      await an.click({ css: 'main a', name: 'Thêm mục tiêu' });
      await an.fill({ css: 'input[name=title]' }, 'Bán <b>hàng</b>');
      await an.set({ css: 'select[name=owner]' }, `Bình (${t.email('binh')})`);
      await an.fill('Kết quả cần đạt', 'Doanh thu');
      await an.fill('Số cần đạt', '3000');
      await an.fill('Số hiện tại', '600');
      await an.click('Lưu');
      await an.see('Bán <b>hàng</b>', { css: 'h1' });
      await an.see('20%', numbers);
      const path = await an.eval(() => location.pathname);

      const binh = await t.open('binh', path);
      await binh.fill('Số hiện tại', '900');
      await binh.click('Lưu số của Doanh thu');
      await binh.see('30%', numbers);
      await binh.click('Có rủi ro');
      await binh.fill({ css: 'textarea[name=note]' }, 'Chậm hai ngày');
      await binh.click('Lưu tình hình');
      await binh.see('Chậm hai ngày', { css: 'ul.sheet' });

      await an.reload();
      await an.click({ css: 'article a', name: /^Lấy số từ trang/ });
      await an.gone('Cột số, viết đúng tên cột');
      await an.fill({ css: 'input[name=page]' }, `/a/${sheet}`);
      await an.fill({ css: 'input[name=cell]' }, 'H30');
      await an.click('Tiếp tục');
      await an.see('Lương kín', { css: '[role=alert]' });
      await an.see('Cả đội', { css: '[role=alert]' });
      await binh.reload();
      await binh.see('30%', numbers);
      await an.click('Đồng ý và lưu');
      await an.see('50%', numbers);
      await an.see('Lương kín', numbers);

      await binh.reload();
      await binh.see('50%', numbers);
      await binh.see('đọc bằng quyền của An', numbers);
      t.equal(await binh.eval(() => document.documentElement.innerHTML.includes('Lương kín')), false);
      await binh.click({ css: 'article a', name: 'Sửa Doanh thu' });
      await binh.fill('Kết quả cần đạt', 'Doanh số');
      await binh.click('Lưu');
      await binh.see('đọc bằng quyền của An', numbers);
      await binh.see('Doanh số', numbers);

      const id = path.split('/').pop();
      const seen = await t.tool('binh', 'goals', { id });
      t.equal([seen.items[0].results[0].value, seen.items[0].results[0].source === undefined], [1500, true]);

      await an.goto(`/a/${sheet}`);
      await t.tool('an', 'delete', { id: sheet });
      await binh.reload();
      await binh.see('đã dừng: An là người gắn', numbers);
      await binh.gone('50%');
      await binh.click('Ngừng lấy số');
      await binh.click({ css: 'dialog[open] button', name: 'Ngừng lấy số' });
      await binh.see('Chưa có số', numbers);

      const chi = await t.open('chi', '/goals');
      await chi.click({ css: 'main a', name: /Bán <b>hàng<\/b>/ });
      await chi.see('Chậm hai ngày');
      await chi.hasNot('Lưu tình hình');
    },
  },
  {
    name: 'Goals: on a phone in the dark, a wrong form keeps what was typed and the reminder is asked for',
    people: { an: 'An' },
    async run(t) {
      const an = await t.open('an', '/goals?mine=1', { phone: true, dark: true, width: 390, height: 844 });
      await an.see('Chưa có mục tiêu nào trong quý này.');
      t.equal(await fits(an), true);
      await an.click('Nhắc tôi hằng tuần');
      await an.has('Tắt nhắc hằng tuần');
      await an.click({ css: 'main a', name: 'Thêm mục tiêu' });
      await an.fill({ css: 'input[name=title]' }, 'Giảm lỗi');
      await an.fill('Kết quả cần đạt', 'Số lỗi còn mở');
      await an.fill('Số ban đầu', '50');
      await an.fill('Số cần đạt', '50');
      t.equal(await fits(an), true);
      await an.click('Lưu');
      await an.see('số cần đạt phải khác số ban đầu', { css: '[role=alert]' });
      await an.value('Kết quả cần đạt', 'Số lỗi còn mở');
      await an.fill('Số cần đạt', '10');
      await an.fill('Số hiện tại', '30');
      await an.click('Lưu');
      await an.see('50%', numbers);
      t.equal(await fits(an), true);
    },
  },
];
