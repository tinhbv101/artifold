import { pdf } from '../pdf.mjs';

const attach = async (page, t, name, body) => {
  await page.upload({ css: '#attachments input[type=file]' }, [t.file(name, body)]);
  if (await page.eval(() => document.documentElement.dataset.details !== 'open')) await page.click({ css: '[data-details-toggle]' });
  await page.click('Tải lên');
  await page.see(name, { css: '#attachments' });
};

const found = async (t, who, q, want) => {
  const get = async () => ((await t.api(who, 'GET', `/pages?tab=all&q=${encodeURIComponent(q)}`)).matches ?? []).length;
  let n;
  for (let i = 0; i < 100 && (n = await get()) !== want; i++) await new Promise((ok) => { setTimeout(ok, 200); });
  t.equal(n, want);
};

export default [
  {
    name: 'Search finds words in attachments and comments, and stops when access ends',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.html('an', 'Hồ sơ', '<p>Xem tệp</p>');
      await t.share('an', id, 'binh', 'viewer');
      const an = await t.open('an', `/a/${id}`);
      await attach(an, t, 'so-lieu.csv', 'hạng mục,số\nnghiệm thu <b>đợt</b> hai,12\n');
      await attach(an, t, 'ghi-chu.md', '# Ghi chú\nbàn giao kho lạnh\n');
      await found(t, 'binh', 'nghiem thu', 1);
      await found(t, 'binh', 'kho lạnh', 1);

      const binh = await t.open('binh', '/?tab=shared');
      await binh.fill({ css: 'input[name=q]' }, 'nghiem thu');
      await binh.see('Trong tệp và bình luận');
      await binh.see('so-lieu.csv', { css: '#rows section' });
      await binh.see('nghiệm thu <b>đợt</b> hai', { css: '#rows section' });
      await binh.has({ css: `#rows section a[href^="/a/${id}/attachments/"][href$="/download"]` });

      await an.goto('/');
      await an.press('Control+k');
      await an.fill({ css: '#quick-input' }, 'kho lạnh');
      await an.see('ghi-chu.md', { css: '#quick-list' });

      const board = await t.blank('an', 'board', 'Bảng họp');
      await t.tool('an', 'board_write', { id: board, ops: [{ op: 'set', coll: 'comments', id: 'c1', data: { x: 40, y: 40, text: 'dời lịch họp quý' } }] });
      await found(t, 'an', 'lịch họp quý', 1);
      await found(t, 'binh', 'lịch họp quý', 0);
      await an.goto('/?tab=mine&q=' + encodeURIComponent('lịch họp quý'));
      await an.click({ css: '#rows section li a' });
      await an.at(`/a/${board}`);
      await an.frame('Bảng họp').see('dời lịch họp quý');

      await t.api('an', 'DELETE', `/pages/${id}`);
      await found(t, 'binh', 'nghiem thu', 0);
      await found(t, 'an', 'nghiem thu', 0);
    },
  },
  {
    name: 'Search in files: without Chrome a PDF waits and the status page says so',
    people: { an: 'An' },
    async run(t) {
      const id = await t.html('an', 'Hợp đồng', '<p>x</p>');
      const an = await t.open('an', `/a/${id}`);
      await attach(an, t, 'hop-dong.pdf', pdf('Hop dong mau'));
      const admin = await t.open('admin', '/admin/status');
      await admin.see('Tìm trong tệp đính kèm');
      await admin.see('PDF đang chờ');
      await admin.see('Chưa đọc PDF');
      await found(t, 'an', 'Hop dong mau', 0);
    },
  },
];
