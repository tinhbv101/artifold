import { day } from '../dates.mjs';

export default [
  {
    name: 'A page is shared by email and the role decides who may edit',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.page('an', 'tai-lieu-trong', 'Quy trình');
      const binh = await t.open('binh', `/a/${id}`);
      await binh.see('Không tìm thấy');
      const an = await t.open('an', `/a/${id}`);
      await an.click('Chia sẻ');
      await an.fill('Email', t.email('binh'));
      await an.click('Mời');
      await an.has(`Quyền của ${t.email('binh')}`);
      await binh.goto('/?tab=shared');
      await binh.click('Quy trình');
      const his = binh.frame('Quy trình');
      await his.see('Chỉ đề xuất');
      await an.set(`Quyền của ${t.email('binh')}`, 'Người sửa');
      await binh.reload();
      await his.click({ css: '.dc-text' });
      await binh.command('selectAll');
      await binh.type('Bình sửa được rồi');
      await an.frame('Quy trình').see('Bình sửa được rồi');
      await an.click(`Gỡ ${t.email('binh')}`);
      await an.hasNot(`Quyền của ${t.email('binh')}`);
      await binh.goto(`/a/${id}`);
      await binh.see('Không tìm thấy');
    },
  },
  {
    name: 'A public link asks for its password and takes a visitor comment',
    people: { an: 'An' },
    async run(t) {
      const id = await t.html('an', 'Thông báo', '<h1>Họp toàn nhóm</h1>');
      const an = await t.open('an', `/a/${id}`);
      await an.click('Chia sẻ');
      await an.set({ css: 'select[name=on]' }, 'Người xem');
      await an.fill('Mật khẩu của liên kết', 'mat-khau-dai');
      await an.click(/^Cho khách bình luận/);
      await an.set('Ngày hết hạn của liên kết', day(7));
      await an.click('Lưu tuỳ chọn liên kết');
      await an.see('Bỏ mật khẩu');
      const link = new URL(await an.eval(() => document.querySelector('input[readonly]').value)).pathname;
      const visitor = await t.visitor(link);
      await visitor.see('Trang này cần mật khẩu');
      await visitor.fill('Mật khẩu', 'sai-mat-khau');
      await visitor.click('Mở trang');
      await visitor.see('Trang này cần mật khẩu');
      await visitor.see(/không đúng|Sai/i);
      await visitor.fill('Mật khẩu', 'mat-khau-dai');
      await visitor.click('Mở trang');
      const paper = visitor.frame('Thông báo');
      await paper.see('Họp toàn nhóm');
      await visitor.fill('Tên của bạn', 'Khách Lan');
      await visitor.fill({ css: 'textarea[name=body]' }, 'Cho mình hỏi giờ họp?');
      await visitor.click('Gửi bình luận');
      await visitor.see('Cho mình hỏi giờ họp?', { css: '#comments ul' });
      await an.reload();
      await an.click({ css: '[data-details-toggle]' });
      await an.see('Khách Lan', { css: '#comments' });
    },
  },
  {
    name: 'An expired public link shows nothing of the page',
    people: { an: 'An' },
    async run(t) {
      const id = await t.html('an', 'Bảng giá cũ', '<h1>Giá mật</h1>');
      const link = await t.publicLink('an', id);
      const visitor = await t.visitor(link);
      await visitor.frame('Bảng giá cũ').see('Giá mật');
      t.stack.expire(id);
      await visitor.goto(link);
      await visitor.see('Liên kết đã hết hạn');
      await visitor.gone('Bảng giá cũ');
      t.equal(await visitor.count('iframe'), 0);
    },
  },
  {
    name: 'An invited guest sees one page and can comment on it',
    people: { an: 'An', khach: { name: 'Khách Ngoài', guest: true } },
    async run(t) {
      const id = await t.page('an', 'bien-ban-hop', 'Hồ sơ dự án');
      await t.html('an', 'Chuyện nội bộ', '<p>Kín</p>');
      const an = await t.open('an', `/a/${id}`);
      await an.click('Thao tác khác');
      await an.click('Mời khách');
      await an.fill('Email của khách', t.email('khach'));
      await an.set('Quyền của khách', 'Xem và bình luận');
      await an.click('Mời');
      await an.has(`Thu hồi lời mời của ${t.email('khach')}`);
      const guest = await t.open('khach', '/');
      await guest.see('Hồ sơ dự án');
      await guest.gone('Chuyện nội bộ');
      await guest.hasNot('Trang mới');
      await guest.click('Hồ sơ dự án');
      await guest.frame('Hồ sơ dự án').see('Biên bản');
      await guest.click({ css: '[data-details-toggle]' });
      await guest.fill({ css: 'textarea[name=body]' }, 'Khách đã đọc');
      await guest.click({ css: '#comments button', name: 'Bình luận' });
      await guest.see('Khách đã đọc', { css: '#comments ul' });
      await an.click(`Thu hồi lời mời của ${t.email('khach')}`);
      await an.see('Chưa mời khách nào');
      await guest.goto(`/a/${id}`);
      await guest.gone('Hồ sơ dự án');
    },
  },
  {
    name: 'Dragging a page under a shared parent asks before more people can open it',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const parent = await t.html('an', 'Dự án chung', '<p>Cha</p>'), child = await t.html('an', 'Lương thưởng', '<p>Con</p>');
      await t.share('an', parent, 'binh', 'viewer');
      const first = await t.html('an', 'Trang riêng', '<p>Riêng</p>');
      await t.api('an', 'PUT', `/pages/${child}/parent`, { parent_id: first });
      await t.api('an', 'PUT', `/pages/${child}/inherit`, { inherit: true });
      const an = await t.open('an', '/');
      await an.click({ css: '[data-tree-toggle]' });
      const tree = (name) => ({ css: '.tree-link', name });
      const drop = async () => an.drag(await an.point(tree('Lương thưởng')), await an.point(tree('Dự án chung')));
      await drop();
      await an.see('Thay đổi này cho thêm 1 người quyền mở');
      await an.click({ css: 'dialog:modal button', name: 'Huỷ' });
      const binh = await t.open('binh', `/a/${child}`);
      await binh.see('Không tìm thấy');
      await drop();
      await an.click('Vẫn tiếp tục');
await an.see('Đã chuyển trang.');
      await binh.goto(`/a/${child}`);
      await binh.see('Lương thưởng', { css: 'h1' });
      await binh.click({ css: 'nav[aria-label="Đường dẫn trang"] a', name: 'Dự án chung' });
      await binh.see('Dự án chung', { css: 'h1' });
    },
  },
];
