export default [
  {
    name: 'An administrator sets a default quota and one of their own, and a member is told before it is full',
    people: { an: 'An' },
    async run(t) {
      await t.html('an', 'Trang lớn', 'x'.repeat(900 << 10));
      const admin = await t.open('admin', '/admin/storage');
      await admin.fill('Hạn mức mặc định (MB)', '1');
      await admin.click({ css: 'form[action="/admin/storage/default"] button' });
      await admin.see('Sắp đầy: 87%');
      await admin.see('(theo mặc định)');
      const an = await t.open('an', '/');
      await an.see('Bạn sắp dùng hết dung lượng');
      await t.html('an', 'Trang nhỏ', 'x'.repeat(120 << 10));
      let refused = '';
      try { await t.html('an', 'Trang nữa', 'x'.repeat(100 << 10)); } catch (err) { refused = String(err); }
      t.equal(/dung lượng/.test(refused), true);
      await an.goto('/keys');
      await an.see('Bạn sắp dùng hết dung lượng');
      await admin.goto('/admin/storage');
      await admin.fill(`Hạn mức MB của ${t.email('an')}`, '5');
      await admin.click(`Lưu hạn mức của ${t.email('an')}`);
      await admin.see('hạn mức 5.0 MB');
      await an.goto('/');
      await an.gone('Bạn sắp dùng hết dung lượng');
      await admin.fill('Hạn mức mặc định (MB)', '0');
      await admin.click({ css: 'form[action="/admin/storage/default"] button' });
      await admin.see('Không giới hạn (theo mặc định)');
    },
  },
  {
    name: 'A page that would go over the quota stays in the trash and its owner is told why',
    people: { an: 'An' },
    async run(t) {
      const id = await t.html('an', 'Trang cũ', 'x'.repeat(700 << 10));
      const admin = await t.open('admin', '/admin/storage');
      await admin.fill(`Hạn mức MB của ${t.email('an')}`, '1');
      await admin.click(`Lưu hạn mức của ${t.email('an')}`);
      await admin.see('hạn mức 1.0 MB');
      await t.tool('an', 'delete', { id });
      await t.html('an', 'Trang mới', 'x'.repeat(700 << 10));
      const an = await t.open('an', `/a/${id}`);
      await an.click('Khôi phục');
      await an.see('Khôi phục trang này sẽ vượt dung lượng được cấp');
      await an.goto('/?tab=trash');
      await an.see('Trang cũ');
    },
  },
];
