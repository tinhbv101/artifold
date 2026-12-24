const today = () => {
  const d = new Date(), two = (n) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())}`;
};

export default [
  {
    name: 'A page whose review day came says so to members until the person in charge confirms it',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.html('an', 'Quy trình nhập kho', '<p>Bước một</p>');
      await t.html('an', 'Trang không có ngày', '<p>Khác</p>');
      await t.share('an', id, 'binh', 'viewer');
      const an = await t.open('an', `/a/${id}`);
      await an.click('Thao tác khác');
      await an.click('Ngày xem lại');
      await an.see('Khi nào xem lại');
      await an.set({ css: 'select[name=person]' }, t.email('binh'));
      await an.click('Vào một ngày');
      await an.set({ css: 'input[name=day]' }, today());
      await an.click('Lưu');
      await an.see('Có thể đã cũ');
      await an.see('Người phụ trách: Bình');

      const binh = await t.open('binh', '/?tab=shared&outdated=1');
      await binh.see('Quy trình nhập kho');
      await binh.see('Có thể đã cũ', { css: '#rows' });
      const visitor = await t.visitor(await t.publicLink('an', id));
      await visitor.gone('Có thể đã cũ');
      t.equal((await t.tool('an', 'list', { outdated: true })).pages.map((p) => [p.id, p.outdated]), [[id, true]]);

      await binh.goto(`/a/${id}`);
      await binh.click('Có thể đã cũ');
      await binh.click('Nội dung vẫn đúng');
      await binh.gone('Có thể đã cũ');
      await binh.see('Chưa đặt ngày tiếp theo');
      t.equal((await t.tool('an', 'list', { outdated: true })).pages, []);
    },
  },
  {
    name: 'The broken links screen names my page in the trash and gives every other dead link one label',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const gone = await t.html('an', 'Trang đã bỏ', '<p>x</p>'), secret = await t.html('binh', 'Trang riêng của Bình', '<p>x</p>');
      const missing = '00000000-0000-4000-8000-000000000001';
      await t.html('an', 'Mục lục', [gone, secret, missing].map((id) => `<a href="/a/${id}">link</a>`).join(' '));
      await t.api('an', 'DELETE', `/pages/${gone}`);
      const an = await t.open('an', '/');
      await an.click('Cài đặt');
      await an.click('Liên kết hỏng');
      await an.until('the links are not read yet', async () => {
        await an.goto('/broken-links');
        return (await an.count('main .badge-clay')) === 3;
      }, 20000);
      await an.see('Trang đã bỏ');
      await an.see('Trong thùng rác');
      await an.see(secret);
      await an.see(missing);
      await an.gone('Trang riêng của Bình');
      t.equal((await an.text('main')).split('Không mở được').length, 3);
    },
  },
];
