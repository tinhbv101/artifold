export default [
  {
    name: 'Two people edit one document at the same time',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.page('an', 'tai-lieu-trong', 'Biên bản chung');
      await t.share('an', id, 'binh');
      const an = await t.open('an', `/a/${id}`), binh = await t.open('binh', `/a/${id}`);
      const hers = an.frame('Biên bản chung'), his = binh.frame('Biên bản chung');
      await hers.click({ css: '.dc-text' });
      await an.command('selectAll');
      await an.type('Tiêu đề của An');
      await his.see('Tiêu đề của An');
      await his.click({ css: '.dc-text', nth: 1 });
      await binh.command('selectAll');
      await Promise.all([an.type(' và cả nhóm'), binh.type('Đoạn này do Bình viết')]);
      for (const side of [hers, his]) {
        await side.see('Tiêu đề của An và cả nhóm');
        await side.see('Đoạn này do Bình viết');
      }
      await his.see('An đang sửa');
      await hers.see('Bình đang sửa');
    },
  },
  {
    name: 'Two people move notes on one whiteboard and see each other',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.page('an', 'retro', 'Bảng chung');
      await t.share('an', id, 'binh');
      const an = await t.open('an', `/a/${id}`), binh = await t.open('binh', `/a/${id}`);
      const hers = an.frame('Bảng chung'), his = binh.frame('Bảng chung');
      await his.see('Họp đứng ngắn gọn');
      await hers.click('Ghi chú');
      await an.clickAt(await hers.spot(500, 440));
      await an.type('Từ An');
      await an.press('Escape');
      await his.see('Từ An');
      await his.click('Ghi chú');
      await binh.clickAt(await his.spot(700, 440));
      await binh.type('Từ Bình');
      await binh.press('Escape');
      await hers.see('Từ Bình');
      const [x, y] = await hers.spot(500, 440);
      const before = await his.box({ css: '.wb-el, [data-id]', name: 'Từ An' });
      await an.drag([x, y], [x - 200, y]);
      await his.until('the note never moves for Bình', async () => Math.abs((await his.box({ css: '.wb-el, [data-id]', name: 'Từ An' })).x - before.x) > 100);
    },
  },
  {
    name: 'A mention in a comment arrives as a notification that can be snoozed',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.html('an', 'Kế hoạch quý', '<h1>Kế hoạch</h1>');
      await t.share('an', id, 'binh', 'viewer');
      const an = await t.open('an', `/a/${id}`), binh = await t.open('binh', '/');
      await an.click('Bình luận');
      await an.type('Nhờ @bin');
      await an.click(/^Bình · /);
      await an.type('xem giúp phần ngân sách');
      await an.click({ css: 'button', name: 'Bình luận' });
      await an.see('xem giúp phần ngân sách', { css: '#comments ul' });
      await binh.click(/^Hoạt động/);
      await binh.at('/activity');
      await binh.seeAfterReload('An nhắc bạn trong Kế hoạch quý');
      await binh.click(/An nhắc bạn trong/);
      await binh.at(/^\/a\//);
      await binh.see('xem giúp phần ngân sách', { css: '#comments' });
      await binh.fill({ css: 'textarea[name=body]' }, 'Đã xem, ổn rồi');
      await binh.click({ css: 'button', name: 'Bình luận' });
      await an.goto('/activity');
      await an.seeAfterReload('Bình bình luận trong');
      await binh.goto('/activity');
      await binh.click('Tuỳ chọn thông báo');
      await binh.click('Hoãn 1 giờ');
      await binh.see('Đã hoãn');
      await binh.gone('An nhắc bạn trong');
      await binh.click('Hiện lại ngay');
      await binh.see('An nhắc bạn trong');
      await binh.click('Góp ý của tôi');
      await binh.see('Kế hoạch quý');
    },
  },
  {
    name: 'A comment on a document block is answered and resolved',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.page('an', 'bien-ban-hop', 'Biên bản');
      await t.share('an', id, 'binh');
      const an = await t.open('an', `/a/${id}`), hers = an.frame('Biên bản');
      await hers.click({ css: '.dc-cbtn', nth: 1 });
      await hers.click({ css: 'textarea' });
      await an.type('Cần thêm số liệu @bin');
      await hers.click('Bình');
      await hers.click('Gửi');
      await hers.see('Cần thêm số liệu');
      const binh = await t.open('binh', '/activity');
      await binh.seeAfterReload('An nhắc bạn trong');
      await binh.click(/An nhắc bạn trong/);
      const his = binh.frame('Biên bản');
      await his.see('Cần thêm số liệu');
      await his.click({ css: 'textarea' });
      await binh.type('Mai mình bổ sung');
      await his.click('Gửi');
      await hers.see('Mai mình bổ sung');
      await hers.click('Đã xong');
      await his.has('Mở lại');
      await binh.goto(`/a/${id}?again`);
      await his.see('Biên bản họp');
      await his.gone('Cần thêm số liệu');
    },
  },
  {
    name: 'A review is requested and approved',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.html('an', 'Bài đăng', '<p>Nội dung</p>');
      await t.share('an', id, 'binh', 'viewer');
      const an = await t.open('an', `/a/${id}`);
      await an.click('Thao tác khác');
      await an.click('Duyệt');
      await an.click(/^Bình /);
      await an.fill('Lời nhắn cho người duyệt', 'Đọc giúp mình nhé');
      await an.click('Gửi yêu cầu');
      await an.see('Chưa phản hồi');
      const binh = await t.open('binh', '/activity');
      await binh.click(/An nhờ bạn duyệt/);
      await binh.see('Đọc giúp mình nhé');
      await binh.click('Thao tác khác');
      await binh.click('Duyệt');
      await binh.click({ css: 'label', name: 'Duyệt' });
      await binh.click('Gửi ý kiến');
      await binh.see('Đã duyệt', { css: '#review' });
      await an.reload();
      await an.has('Trạng thái duyệt: Đã duyệt');
    },
  },
];
