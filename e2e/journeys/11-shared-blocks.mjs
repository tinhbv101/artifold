export default [
  {
    name: 'Shared blocks: live for readers of the source, nothing for anyone else',
    people: { an: 'An', binh: 'Bình', chi: 'Chi' },
    async run(t) {
      const source = await t.page('an', 'tai-lieu-trong', 'Bảng giá gốc'), host = await t.page('an', 'tai-lieu-trong', 'Báo cáo tuần');
      const md = (id, text) => t.tool('an', 'doc_write', { id, ops: [{ markdown: { text, mode: 'replace' } }] });
      await md(source, '# Chung\n\nmở đầu\n\n## Giá bán\n\nmột trăm\n\n## Hết\n\nphần cuối');
      await md(host, 'Tuần này');
      await t.share('an', source, 'binh', 'viewer');
      for (const who of ['binh', 'chi']) await t.share('an', host, who);
      const blocks = async () => (await t.tool('an', 'doc_read', { id: source })).blocks;
      const find = async (text) => (await blocks()).find((b) => (b.text ?? '').includes(text)).id;

      const an = await t.open('an', `/a/${host}`), hers = an.frame('Báo cáo tuần');
      await hers.click({ css: '.dc-text' });
      await hers.click('Nhúng một trang khác');
      await hers.fill({ css: '.pe-pick input' }, 'Bảng giá');
      await hers.see('Bảng giá gốc', { css: '.pe-pick' });
      await an.press('Enter');
      await hers.see('Mục: Giá bán', { css: '.pe-pick' });
      await hers.fill({ css: '.pe-pick input' }, 'giá bán');
      await hers.gone('Cả trang', { css: '.pe-pick' });
      await an.press('Enter');
      const box = { css: '.dc-shared' };
      await hers.see('một trăm', box);
      await hers.see('Nguồn: Bảng giá gốc', box);
      await hers.gone('phần cuối', box);

      const binh = await t.open('binh', `/a/${host}`, { phone: true, width: 390, height: 844, dark: true }), his = binh.frame('Báo cáo tuần');
      const chi = await t.open('chi', `/a/${host}`), other = chi.frame('Báo cáo tuần');
      const link = await t.publicLink('an', host), visitor = await t.visitor(link), out = visitor.frame('Báo cáo tuần');
      await t.publicLink('an', source);
      await his.see('một trăm', box);
      t.equal(await his.eval(() => document.documentElement.scrollWidth <= innerWidth), true);
      t.equal(await his.eval(() => document.querySelectorAll('.dc-shared [contenteditable=true]').length), 0);
      for (const side of [other, out]) {
        await side.see('Không hiển thị được khối dùng chung này.', box);
        const html = await side.eval(() => document.documentElement.outerHTML);
        for (const secret of ['một trăm', 'Giá bán', 'Bảng giá gốc', source]) if (html.includes(secret)) throw new Error(`someone without access sees ${secret}`);
      }

      const price = await find('một trăm');
      await t.tool('an', 'doc_write', { id: source, ops: [{ update: { id: price, text: 'hai trăm' } }] });
      for (const side of [hers, his]) await side.see('hai trăm', box);

      await t.share('an', host, 'binh', 'viewer');
      await his.counts('.dc-del', 0);
      await his.see('hai trăm', box);

      await t.api('an', 'DELETE', `/pages/${source}/shares/${encodeURIComponent(t.email('binh'))}`);
      await his.see('Không hiển thị được khối dùng chung này.', box);
      await his.gone('hai trăm');
      await his.gone('Bảng giá gốc');
      await hers.see('hai trăm', box);

      await t.tool('an', 'doc_write', { id: source, ops: [{ delete: await find('Giá bán') }] });
      await hers.see('Khối nguồn đã bị xoá.', box);
      await hers.see('Nguồn: Bảng giá gốc', box);
      await hers.gone('hai trăm');
      await his.gone('Khối nguồn đã bị xoá.');
    },
  },
];
