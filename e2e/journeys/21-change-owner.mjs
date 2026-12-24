const main = (page) => page.eval(() => document.querySelector('main').innerText);

export default [
  {
    name: 'An owner hands a page over: the public link stops, both people are told, and the open page follows',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.html('an', 'Lịch trực', '<h1>Trực tuần này</h1>');
      const an = await t.open('an', `/a/${id}`);
      await an.click('Chia sẻ');
      await an.set({ css: 'select[name=on]' }, 'Người xem');
      await an.has({ css: 'input[readonly]' });
      const link = new URL(await an.eval(() => document.querySelector('input[readonly]').value)).pathname;
      const visitor = await t.visitor(link);
      await visitor.frame('Lịch trực').see('Trực tuần này');

      await an.click('Chuyển chủ trang');
      await an.at(`/handover?page=${id}`);
      await an.fill('Email chủ mới', t.email('binh'));
      await an.set({ css: 'select[name=keep]' }, 'Xem');
      await an.click('Tiếp tục');
      await an.see(`Chủ mới: ${t.email('binh')}`);
      await an.see('liên kết công khai');
      await an.see('Chỉ chủ mới chuyển lại được');
      await an.click(/^Chuyển cho /);
      await an.at('/activity');
      await an.see('Trang “Lịch trực” của bạn đã được chuyển cho');
      await visitor.goto(link);
      await visitor.gone('Trực tuần này');

      const binh = await t.open('binh', '/activity');
      await binh.see('đã chuyển trang “Lịch trực” cho bạn');
      await binh.goto(`/a/${id}`);
      await binh.click('Chia sẻ');
      await binh.see('Chuyển chủ trang');
      await an.goto(`/a/${id}`);
      await an.gone('Không tìm thấy');
      await an.hasNot('Chia sẻ');
    },
  },
  {
    name: 'An administrator hands over all pages of a member and sees numbers, never titles',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.page('an', 'tai-lieu-trong', 'Bảng lương kín');
      const admin = await t.open('admin', '/admin/storage');
      await admin.click(`Chuyển trang của ${t.email('an')} cho người khác`);
      await admin.fill('Email chủ mới', t.email('binh'));
      await admin.set({ css: 'select[name=keep]' }, 'Không giữ');
      await admin.click('Tiếp tục');
      await admin.see(`Chủ mới: ${t.email('binh')}`);
      t.equal((await main(admin)).includes('Bảng lương kín'), false);
      await admin.click(/^Chuyển cho /);
      await admin.at('/admin/storage');
      const binh = await t.open('binh', '/?tab=mine');
      await binh.see('Bảng lương kín');
      const an = await t.open('an', `/a/${id}`);
      await an.see('Không tìm thấy');
    },
  },
];
