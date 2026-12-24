export default [
  {
    name: 'A page asks people to confirm reading, says when it changed, and never confirms a replaced request',
    people: { an: 'An', binh: 'Bình', chi: 'Chi' },
    async run(t) {
      const id = await t.html('an', 'Nội quy phòng họp', '<p>Bản một</p>');
      for (const who of ['binh', 'chi']) await t.share('an', id, who, 'viewer');
      const panel = `/a/${id}#reads-panel`;
      const report = async (page) => {
        await page.goto('/activity');
        await page.goto(panel);
      };
      const ask = async (page) => {
        await page.goto('/activity');
        await page.goto(`/a/${id}`);
        await page.click('Thao tác khác');
        await page.click('Xác nhận đã đọc');
        await page.see('Nhờ xác nhận đã đọc');
        await page.click(/^Mọi thành viên mở được trang/);
        await page.click('Gửi yêu cầu');
        await page.see('0/2 người đã đọc.');
      };

      const an = await t.open('an', '/activity');
      await ask(an);

      const binh = await t.open('binh', '/activity');
      await binh.see(/cần đọc/i);
      await binh.goto(`/a/${id}`);
      await binh.see('nhờ bạn đọc trang này và xác nhận.');
      await binh.gone('0/2');
      await binh.click('Tôi đã đọc');
      await binh.see('Bạn đã xác nhận đã đọc');
      await binh.goto('/activity');
      await binh.gone(/cần đọc/i);

      const chi = await t.open('chi', `/a/${id}`);
      await chi.see('Tôi đã đọc');
      await t.html('an', 'Nội quy phòng họp', '<p>Bản hai</p>', { id, version: 1 });
      await report(an);
      await an.see('1/2 người đã đọc.');
      await an.see('Trang đã thay đổi sau khi gửi yêu cầu');
      await ask(an);

      await chi.click('Tôi đã đọc');
      await chi.see('nên xác nhận này chưa được ghi');
      await report(an);
      await an.see('0/2 người đã đọc.');
      await chi.goto(`/a/${id}`);
      await chi.click('Tôi đã đọc');
      await chi.see('Bạn đã xác nhận đã đọc');
      await report(an);
      await an.see('1/2 người đã đọc.');
      await an.click(/^Lượt 1/);
      await an.see(/Lượt 1\s+An gửi yêu cầu/);
    },
  },
];
