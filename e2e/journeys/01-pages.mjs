const openMenu = async (page, item) => {
  await page.click('Thao tác khác');
  await page.click(item);
};

export default [
  {
    name: 'Signing in is required and signing out ends the session',
    people: { an: 'An' },
    async run(t) {
      const id = await t.page('an', 'tai-lieu-trong', 'Trang riêng');
      const visitor = await t.visitor(`/a/${id}`);
      await visitor.at(/^\/login/);
      await visitor.has('Đăng nhập bằng Google');
      await visitor.gone('Trang riêng');
      const an = await t.open('an', '/');
      await an.see('Trang riêng');
      await an.click('Tài khoản');
      await an.see(t.email('an'));
      await an.click('Đăng xuất');
      await an.at(/^\/login/);
      await an.goto(`/a/${id}`);
      await an.at(/^\/login/);
    },
  },
  {
    name: 'A page is made from a template, renamed, trashed and restored',
    people: { an: 'An' },
    async run(t) {
      const an = await t.open('an', '/');
      await an.see('Đăng trang đầu tiên của bạn');
      await an.click('Trang mới');
      await an.click('Tạo trang từ mẫu Bảng việc');
      await an.at(/^\/a\/\w+/);
      await an.frame('Bảng việc').see('Cần làm');
      await openMenu(an, 'Đổi tên');
      await an.fill('Tiêu đề', 'Việc tháng này');
      await an.click('Lưu');
      await an.see('Việc tháng này', { css: 'h1' });
      await openMenu(an, 'Chuyển vào thùng rác');
      await an.click({ css: 'dialog:modal .btn-danger' });
      await an.at('/?tab=trash');
      await an.see('Việc tháng này');
      await an.click('Khôi phục');
      await an.at(/^\/a\//);
      await an.goto('/');
      await an.see('Việc tháng này');
    },
  },
  {
    name: 'An HTML page is uploaded, replaced, compared and rolled back',
    people: { an: 'An' },
    async run(t) {
      const v1 = t.file('v1/index.html', '<!doctype html><meta charset="utf-8"><h1>Báo cáo quý</h1>\n<p>Doanh thu tăng 10%.</p>\n');
      const v2 = t.file('v2/index.html', '<!doctype html><meta charset="utf-8"><h1>Báo cáo quý</h1>\n<p>Doanh thu tăng 15%.</p>\n');
      const an = await t.open('an', '/new');
      await an.fill('Tiêu đề', 'Báo cáo quý');
      await an.upload({ css: 'input[type=file][multiple]' }, [v1]);
      await an.click('Đăng');
      await an.at(/^\/a\/\w+/);
      await an.frame('Báo cáo quý').see('Doanh thu tăng 10%.');
      await openMenu(an, 'Tải lên phiên bản mới');
      await an.upload({ css: 'dialog[open] input[type=file][multiple]' }, [v2]);
      await an.click('Đăng');
      await an.frame('Báo cáo quý').see('Doanh thu tăng 15%.');
      await an.click('Lịch sử phiên bản');
      await an.click('So sánh');
      await an.see('Doanh thu tăng 10%.', { css: '#diff-result' });
      await an.see('Doanh thu tăng 15%.', { css: '#diff-result' });
      await an.click('Khôi phục');
      await an.frame('Báo cáo quý').see('Doanh thu tăng 10%.');
      await an.has(/^v3$/);
    },
  },
  {
    name: 'A page saved as a template asks for its placeholders',
    people: { an: 'An' },
    async run(t) {
      const id = await t.html('an', 'Thư mời', '<h1>Kính gửi {{khách mời}}</h1>');
      const an = await t.open('an', `/a/${id}`);
      await openMenu(an, 'Lưu làm mẫu');
      await an.fill('Tên mẫu', 'Mẫu thư mời');
      await an.click('Lưu mẫu');
      await an.see('Đã lưu mẫu “Mẫu thư mời”');
      await an.click({ css: 'dialog:modal a', name: 'Trang mới' });
      await an.click('Tạo trang từ mẫu Mẫu thư mời');
      await an.fill('Tiêu đề trang', 'Thư gửi Lan');
      await an.fill('khách mời', 'chị Lan');
      await an.click('Tạo trang');
      await an.at(/^\/a\/\w+/);
      await an.frame('Thư gửi Lan').see('Kính gửi chị Lan');
    },
  },
  {
    name: 'Search ignores accents and the quick switcher opens a page',
    people: { an: 'An' },
    async run(t) {
      await t.html('an', 'Sổ tay sức khoẻ', '<p>Uống đủ nước mỗi ngày.</p>');
      await t.html('an', 'Kế hoạch bán hàng', '<p>Mở thêm hai cửa hàng.</p>');
      const an = await t.open('an', '/');
      await an.fill('Tìm trang', 'suc khoe');
      await an.gone('Kế hoạch bán hàng', { css: '#rows' });
      await an.see('Sổ tay sức khoẻ', { css: '#rows' });
      await an.fill('Tìm trang', 'hai cua hang');
      await an.see('Kế hoạch bán hàng', { css: '#rows' });
      await an.gone('Sổ tay sức khoẻ', { css: '#rows' });
      await an.press('Control+k');
      await an.type('suc khoe');
      await an.see('Sổ tay sức khoẻ', { css: '#quick-list' });
      await an.gone('Kế hoạch bán hàng', { css: '#quick-list' });
      await an.press('Enter');
      await an.see('Sổ tay sức khoẻ', { css: 'h1' });
    },
  },
  {
    name: 'Tags, folders and saved views narrow the page list',
    people: { an: 'An' },
    async run(t) {
      const id = await t.html('an', 'Lịch nghỉ', '<p>Tết</p>');
      await t.html('an', 'Trang khác', '<p>Khác</p>');
      const an = await t.open('an', '/');
      await an.click('Thư mục mới');
      await an.fill('Tên thư mục', 'HR e2e');
      await an.click('Tạo');
      await an.has('Xoá thư mục HR e2e');
      await an.eval(() => [...document.querySelector('select[name=folder]').options].some((o) => o.text === 'HR e2e')).then((there) => t.equal(there, true));
      await an.goto(`/a/${id}`);
      await an.click({ css: '[data-details-toggle]' });
      await an.fill('Thẻ của trang, cách nhau bằng dấu phẩy', 'nghi-e2e');
      await an.click('Lưu thẻ');
      await an.has('#nghi-e2e');
      await an.set('Thư mục của trang', 'HR e2e');
      await an.click('Chuyển');
      await an.has('Thư mục: HR e2e');
      await an.click('#nghi-e2e');
      await an.see('Lịch nghỉ', { css: '#rows' });
      await an.gone('Trang khác', { css: '#rows' });
      await an.click('Lưu góc nhìn');
      await an.fill('Tên góc nhìn', 'Nghỉ phép');
      await an.click('Lưu');
      await an.has('Nghỉ phép');
      await an.goto('/');
      await an.see('Trang khác', { css: '#rows' });
      await an.click('Nghỉ phép');
      await an.see('Lịch nghỉ', { css: '#rows' });
      await an.gone('Trang khác', { css: '#rows' });
    },
  },
];
