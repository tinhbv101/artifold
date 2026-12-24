export default [
  {
    name: 'A member asks for access, the owner decides, and nothing tells whether a page exists',
    people: { an: 'An', binh: 'Bình', chi: 'Chi' },
    async run(t) {
      const id = await t.page('an', 'tai-lieu-trong', 'Quy trình nghỉ phép');
      const missing = '/a/00000000-0000-4000-8000-000000000000';
      const ask = async (page, path, note) => {
        await page.goto(path);
        await page.see('Không tìm thấy');
        await page.gone('Quy trình nghỉ phép');
        await page.fill('Lời nhắn (không bắt buộc)', note);
        await page.click('Xin quyền xem');
        await page.at(`${path}?asked=1`);
        await page.see('Đã gửi.');
      };
      const main = (page) => page.eval(() => document.querySelector('main').innerText);

      const binh = await t.open('binh', missing);
      await ask(binh, missing, 'Cho mình xem nhé');
      const nothing = await main(binh);
      await ask(binh, `/a/${id}`, 'Bình cần <b>quy trình</b> này');
      t.equal(await main(binh), nothing);
      const chi = await t.open('chi', `/a/${id}`);
      await ask(chi, `/a/${id}`, 'Chi cũng cần');

      const an = await t.open('an', '/activity');
      await an.see(/người đang xin quyền/i);
      await an.see('Bình cần <b>quy trình</b> này');
      await an.click(/^Cho xem: Bình/);
      await an.gone('Bình cần <b>quy trình</b> này');
      await binh.goto(`/a/${id}`);
      await binh.gone('Không tìm thấy');
      await binh.has({ css: 'iframe' });

      await an.goto(`/a/${id}`);
      await an.click('Chia sẻ');
      await an.see('Chi cũng cần');
      await an.click(/^Từ chối: Chi/);
      await an.gone('Chi cũng cần');
      await chi.goto('/activity');
      await chi.gone('Quy trình nghỉ phép');
      await ask(chi, `/a/${id}`, 'Chi xin lại');
      await an.goto('/activity');
      await an.gone('Chi xin lại');
    },
  },
];
