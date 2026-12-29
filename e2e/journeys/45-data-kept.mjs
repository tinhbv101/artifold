export default [
  {
    name: 'The owner deletes old versions of a page to get space back',
    people: { an: 'An' },
    async run(t) {
      const id = await t.html('an', 'Trang nhiều bản', 'Bản một');
      await t.html('an', 'Trang nhiều bản', 'Bản hai', { id, version: 1 });
      await t.html('an', 'Trang nhiều bản', 'Bản ba', { id, version: 2 });
      const an = await t.open('an', `/a/${id}`);
      await an.click({ css: '[hx-get$="/versions"]' });
      await an.see('Các bản cũ đang chiếm');
      await an.click('Xoá v1');
      await an.gone('v1', { css: '#versions-body' });
      await an.click('Xoá mọi bản cũ');
      await an.gone('v2', { css: '#versions-body' });
      await an.gone('Các bản cũ đang chiếm');
      await an.see('v3', { css: '#versions-body' });
    },
  },
  {
    name: 'Database: a semicolon CSV keeps phone numbers, grouped numbers and dates, and filters and search find them',
    people: { an: 'An' },
    async run(t) {
      const id = await t.blank('an', 'db', 'Khách hàng');
      const an = await t.open('an', `/a/${id}`), db = an.frame('Khách hàng');
      await db.see('Nhập CSV');
      const csv = ['Tên;Điện thoại;Doanh thu;Ngày hẹn;Hạng', 'Lan;0912345678;1.500;25/12/2026;Vàng', 'Hùng;0987654321;2.000;26/12/2026;Bạc', 'Mai;0900000001;3,5;27/12/2026;Vàng', 'Tú;0900000002;4;28/12/2026;Bạc'].join('\n');
      await db.upload({ css: 'input[type=file]' }, [t.file('khach.csv', csv)]);
      await db.see('Đã nhập 4 dòng.');
      for (const want of ['0912345678', '1500', '3,5', '25/12/2026']) await db.see(want);
      await db.fill('Tìm dòng', '0987');
      await db.gone('Lan', { css: 'table' });
      await db.see('Hùng', { css: 'table' });
      await db.fill('Tìm dòng', '');
      await db.click('Lọc & sắp xếp');
      await db.set('Thuộc tính lọc', 'Hạng');
      await db.set('Giá trị lọc', 'Vàng');
      await db.click('Thêm lọc');
      await db.gone('Hùng', { css: 'table' });
      await db.see('Mai', { css: 'table' });
    },
  },
];
