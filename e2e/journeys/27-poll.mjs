const opt = (n) => ({ css: `.dc-pollopt:nth-child(${n})` });
const pick = (n) => ({ css: `.dc-pollopt:nth-child(${n}) label` });
const MD = '> [!POLL results=now]\n> Ăn trưa ở đâu?\n> - Phở\n> - Bún';
const fits = () => document.documentElement.scrollWidth <= innerWidth;

export default [
  {
    name: 'Polls: write one, vote from a phone, change it, withdraw it, see results live',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.page('an', 'tai-lieu-trong', 'Ăn trưa');
      await t.share('an', id, 'binh', 'viewer');
      const an = await t.open('an', `/a/${id}`), hers = an.frame('Ăn trưa');
      await hers.click({ css: '.dc-text' });
      await hers.click('Chèn bình chọn');
      await hers.set('Câu hỏi', 'Ăn trưa ở đâu?');
      await hers.set('Lựa chọn 1', 'Phở');
      await hers.set('Lựa chọn 2', 'Bún chả');
      await hers.click('Lưu');
      await hers.see('Ăn trưa ở đâu?', { css: '.dc-pollq' });

      const binh = await t.open('binh', `/a/${id}`, { phone: true, width: 390, height: 844, dark: true }), his = binh.frame('Ăn trưa');
      await his.see('Ăn trưa ở đâu?', { css: '.dc-pollq' });
      await his.until('the choices open', () => his.eval(() => !document.querySelector('.dc-pollopt input').disabled));
      t.equal(await his.eval(() => /\d+ phiếu/.test(document.querySelector('.dc-pollbox').textContent)), false);
      await his.click(pick(2));
      await his.click('Bỏ phiếu');
      await his.see('1 phiếu · 100%', opt(2));
      await his.see('Bình', { css: '.dc-pollnames' });
      t.equal(await his.eval(fits), true);
      await hers.until('An may vote', () => hers.eval(() => !document.querySelector('.dc-pollopt input').disabled));
      t.equal(await hers.eval(() => /\d+ phiếu/.test(document.querySelector('.dc-pollbox').textContent)), false);

      await hers.eval(() => document.querySelector('.dc-pollopt input').focus());
      await an.press('ArrowDown');
      await an.press('Enter');
      await hers.see('2 phiếu · 100%', opt(2));
      await his.see('2 phiếu · 100%', opt(2));
      await his.click(pick(1));
      await his.click('Đổi phiếu');
      await his.see('1 phiếu · 50%', opt(1));
      await hers.see('1 phiếu · 50%', opt(1));
      await his.click('Rút phiếu');
      await his.gone('phiếu ·', { css: '.dc-pollbox' });
      await hers.see('1 phiếu · 100%', opt(2));
      await an.reload();
      await hers.see('Bạn đã bỏ phiếu', { css: '.dc-pollsaid' });
      await hers.hover({ css: '.dc-pollq' });
      await hers.click({ css: '.dc-block:has(.dc-pollbox) .dc-del' });
      await his.hasNot({ css: '.dc-pollbox' });
      await hers.click({ css: '.dc-text' });
      await an.press('Control+z');
      await hers.see('1 phiếu · 100%', opt(2));
      await his.has({ css: '.dc-pollbox' });
    },
  },
  {
    name: 'Polls: new choices ask before clearing, new words do not, closing stops votes, the public only looks',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.page('an', 'tai-lieu-trong', 'Bình chọn nhóm');
      await t.tool('an', 'doc_write', { id, ops: [{ markdown: { text: MD, mode: 'replace' } }] });
      await t.share('an', id, 'binh');
      const link = await t.publicLink('an', id);
      const an = await t.open('an', `/a/${id}`), hers = an.frame('Bình chọn nhóm');
      const binh = await t.open('binh', `/a/${id}`), his = binh.frame('Bình chọn nhóm');
      const visitor = await t.visitor(link), out = visitor.frame('Bình chọn nhóm');
      await his.see('0 phiếu · 0%', opt(1));
      await his.click(pick(1));
      await his.click('Bỏ phiếu');
      await hers.see('1 phiếu · 100%', opt(1));
      await hers.see('Bình', { css: '.dc-pollnames' });
      await out.see('Ăn trưa ở đâu?', { css: '.dc-pollq' });
      t.equal(await out.eval(() => [/\d+ phiếu|Bình/.test(document.querySelector('.dc-pollbox').textContent), document.querySelector('.dc-pollopt input').disabled]), [false, true]);

      await hers.click('Sửa bình chọn');
      await hers.set('Lựa chọn 1', 'Phở bò');
      await hers.click('Lưu');
      await his.see('Phở bò', opt(1));
      await his.see('1 phiếu · 100%', opt(1));
      await his.see('Đã sửa sau khi có phiếu', { css: '.dc-pollmeta' });
      const asked = an.dialogs.length;
      await hers.click('Sửa bình chọn');
      await hers.click('+ Thêm lựa chọn');
      await hers.set('Lựa chọn 3', 'Cơm');
      await hers.click('Lưu');
      await his.see('Cơm', opt(3));
      await his.see('0 phiếu · 0%', opt(1));
      t.equal(an.dialogs.length, asked + 1);
      await his.gone('Đã sửa sau khi có phiếu', { css: '.dc-pollmeta' });
      await his.see('Phiếu đã được xoá ngày', { css: '.dc-pollmeta' });

      await hers.click('Sửa bình chọn');
      await hers.click('Đóng ngay');
      await hers.click('Lưu');
      await his.see('đã đóng', { css: '.dc-pollmeta' });
      await his.until('no more votes', () => his.eval(() => document.querySelector('.dc-pollopt input').disabled));

      const { markdown } = await t.tool('an', 'doc_read', { id });
      t.equal(/^> \[!POLL results=now closes=.*Z\]\n> Ăn trưa ở đâu\?\n> - Phở bò\n> - Bún\n> - Cơm\n$/.test(markdown), true);
    },
  },
  {
    name: 'Polls: an anonymous poll and its copy inside another page',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const from = await t.page('an', 'tai-lieu-trong', 'Nguồn bình chọn'), host = await t.page('an', 'tai-lieu-trong', 'Nơi nhúng');
      await t.tool('an', 'doc_write', { id: from, ops: [{ markdown: { text: MD.replace('results=now', 'multiple anonymous results=now'), mode: 'replace' } }] });
      for (const id of [from, host]) await t.share('an', id, 'binh');
      const block = (await t.tool('an', 'doc_read', { id: from })).blocks.find((b) => b.poll);
      const an = await t.open('an', `/a/${host}`), page = an.frame('Nơi nhúng');
      await page.click({ css: '.dc-text' });
      await page.click('Nhúng một trang khác');
      await page.fill({ css: '.pe-pick input' }, 'Nguồn bình chọn');
      await page.see('Nguồn bình chọn', { css: '.pe-pick' });
      await an.press('Enter');
      await page.see('Ăn trưa ở đâu?', { css: '.pe-pick' });
      await page.fill({ css: '.pe-pick input' }, 'Ăn trưa');
      await page.gone('Cả trang', { css: '.pe-pick' });
      await an.press('Enter');
      await page.see('0 phiếu · 0%', { css: '.dc-shared .dc-pollopt:nth-child(1)' });

      const binh = await t.open('binh', `/a/${host}`), his = binh.frame('Nơi nhúng');
      await his.see('Ăn trưa ở đâu?', { css: '.dc-shared .dc-pollq' });
      await his.see('vẫn có thể đoán ra', { css: '.dc-shared .dc-pollhint' });
      await his.click(pick(1));
      await his.click(pick(2));
      await his.click('Bỏ phiếu');
      await his.see('1 phiếu · 100%', opt(1));
      await page.see('1 phiếu · 100%', opt(2));
      t.equal(await page.eval(() => document.querySelector('.dc-pollbox').textContent.includes('Bình,')), false);
      const poll = (await t.tool('an', 'doc_read', { id: from })).blocks.find((b) => b.id === block.id);
      t.equal(JSON.stringify(poll).includes('Bình'), false);
      const source = await t.open('an', `/a/${from}`);
      await source.frame('Nguồn bình chọn').see('1 phiếu · 100%', opt(1));
      t.equal(await source.frame('Nguồn bình chọn').eval(() => document.querySelector('.dc-pollnames').textContent), '');
    },
  },
];
