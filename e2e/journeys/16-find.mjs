const TEXT = `# Bảng giá

Giá **cũ** của năm nay, giá cũ của năm ngoái

## Phụ lục <!-- fold:closed -->

Mã hàng cũ, ma trận

| Hàng | Giá |
| --- | --- |
| Áo cũ | 12 |`;

const FIND = { css: '.tf-q' }, COUNT = { css: '.tf-count' }, SAID = { css: '.tf-said' };
const painted = (frame, name) => frame.eval((n) => CSS.highlights?.get(n)?.size ?? 0, name);
const active = (frame) => frame.eval(() => document.activeElement?.className ?? '');

export default [
  {
    name: 'Find and replace in a document: accents, folded sections, suggestions, one undo, readers',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.page('an', 'tai-lieu-trong', 'Bảng giá');
      await t.tool('an', 'doc_write', { id, ops: [{ markdown: { text: TEXT, mode: 'replace' } }] });
      await t.share('an', id, 'binh', 'viewer');
      const link = await t.publicLink('an', id);
      const an = await t.open('an', `/a/${id}`), hers = an.frame('Bảng giá');
      const visitor = await t.visitor(link), out = visitor.frame('Bảng giá');
      const binh = await t.open('binh', `/a/${id}`, { phone: true, width: 390, height: 844 }), his = binh.frame('Bảng giá');

      await hers.click({ css: '.dc-paragraph .dc-text' });
      await an.press('Control+f');
      await hers.fill(FIND, 'ma');
      await hers.see('1 trong 2 chỗ', COUNT);
      await hers.see('Mã hàng');
      await hers.until('matches are marked', async () => await painted(hers, 'tp-find') + await painted(hers, 'tp-find-now') === 2);
      await an.press('Enter');
      await hers.see('2 trong 2 chỗ', COUNT);
      await an.press('Shift+Enter');
      await hers.see('1 trong 2 chỗ', COUNT);
      await an.press('Escape');
      await hers.until('the text has the focus again', async () => /dc-text/.test(await active(hers)));
      t.equal(await painted(hers, 'tp-find'), 0);

      await his.click('Tìm trong trang (Ctrl+F)');
      await his.fill(FIND, 'cũ');
      await his.see('trong 6 chỗ', COUNT);
      t.equal(await his.eval(() => document.documentElement.scrollWidth <= innerWidth), true);
      await his.click('Đóng tìm kiếm (Esc)');
      await his.click('Đóng hoặc mở mục này');
      await his.see('Mã hàng cũ');
      await out.click('Tìm trong trang (Ctrl+F)');
      await out.fill(FIND, 'cu');
      await out.see('trong 6 chỗ', COUNT);
      await out.counts('.tf-swap:not([hidden])', 0);

      await an.press('Control+f');
      await hers.fill(FIND, 'cũ');
      await hers.click('Thay thế');
      await hers.fill({ css: '.tf-to' }, 'mới');
      await hers.counts('.tf-item', 4);
      await hers.click({ css: '.tf-item:nth-child(2) input' });
      await hers.click('Thay tất cả (3)');
      await hers.see('Đã thay 3 chỗ.', SAID);
      await his.see('Mã hàng mới');
      const { markdown } = await t.tool('an', 'doc_read', { id });
      for (const want of ['**mới** của năm nay, giá cũ của năm ngoái', 'Mã hàng mới, ma trận', 'Áo mới']) if (!markdown.includes(want)) throw new Error(`Markdown lacks ${want}: ${markdown}`);
      await hers.click('Hoàn tác');
      await his.see('Mã hàng cũ');
      await his.see('Áo cũ');
      await an.press('Escape');

      await hers.click('Đề xuất');
      await an.press('Control+f');
      await hers.fill(FIND, 'trận');
      await hers.see('trận', { css: '.tf-item mark' });
      await hers.fill({ css: '.tf-to' }, 'mãng');
      await hers.click('Thay tất cả (1)');
      await hers.see('Đề xuất (1)');
      await his.see('mãng');
    },
  },
  {
    name: 'Find and replace in a sheet: what the person sees, formulas on request, one undo',
    people: { an: 'An' },
    async run(t) {
      const id = await t.page('an', 'ngan-sach', 'Kho');
      await t.tool('an', 'sheet_write', { id, ops: [{ add_tab: 'Kho' }, { tab: 'Kho', set: 'A1', inputs: [['Áo cũ', 12], ['Quần cũ', 30], ['Cộng', '=SUM(B1:B2)']] }] });
      const an = await t.open('an', `/a/${id}`), sheet = an.frame('Kho');
      await sheet.click('Kho');
      await sheet.see('Quần cũ');
      const input = async (at) => JSON.stringify((await t.tool('an', 'sheet_read', { id, tab: 'Kho', range: at })));

      await sheet.click('Tìm trong bảng tính (Ctrl+F)');
      await sheet.fill(FIND, 'cũ');
      await sheet.see('trong 2 chỗ', COUNT);
      await sheet.click('Thay thế');
      await sheet.fill({ css: '.tf-to' }, 'mới');
      await sheet.click('Thay tất cả (2)');
      await sheet.see('Đã thay 2 chỗ.', SAID);
      if (!(await input('A1:A2')).includes('Quần mới')) throw new Error('the sheet was not replaced');
      await sheet.fill(FIND, '12');
      await sheet.fill({ css: '.tf-to' }, '13');
      await sheet.click('Thay tất cả (1)');
      await sheet.see(/\b43\b/);
      await sheet.click('Hoàn tác');
      await sheet.see(/\b42\b/);
      await an.press('Escape');
      await sheet.until('the grid has the focus again', async () => /sh-ed/.test(await active(sheet)));
    },
  },
];
