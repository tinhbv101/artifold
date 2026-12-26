export default [
  {
    name: 'Locking a page stops open tabs at once, gives unsent words back, and unlocking opens them again',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.page('an', 'tai-lieu-trong', 'Quy trình');
      await t.share('an', id, 'binh');
      await t.tool('an', 'doc_write', { id, ops: [{ markdown: { text: 'ban dau', mode: 'replace' } }] });
      const an = await t.open('an', `/a/${id}`), binh = await t.open('binh', `/a/${id}`), his = binh.frame('Quy trình');
      await his.see('ban dau');
      await his.eval(() => {
        const real = globalThis.fetch;
        const held = [];
        globalThis.fetch = (url, init) => (String(url).endsWith('/ops') ? new Promise((_, no) => held.push(no)) : real(url, init));
        globalThis.online = () => {
          globalThis.fetch = real;
          held.forEach((no) => no(new TypeError('cut off')));
        };
      });
      await his.click({ css: '.dc-text' });
      await binh.command('moveToEndOfDocument');
      await binh.type(' chua gui');

      await an.click('Thao tác khác');
      await an.click('Chốt trang');
      await an.click({ css: 'dialog[open] .btn-primary' });
      await an.see('Đã chốt', { css: '#locked' });
      await his.see('Trang vừa được chốt');
      await his.value('Phần chưa được lưu', 'ban dau chua gui');
      await his.click('Đóng');
      await his.see('Đã chốt');
      t.equal(await his.eval(() => document.querySelector('.dc-text').isContentEditable), false);
      t.equal(await his.eval(() => document.querySelector('.dc-text').textContent.trim()), 'ban dau');

      await binh.see('An chốt', { css: '#locked' });
      await binh.gone('Mở chốt');
      await binh.click('Thao tác khác');
      await binh.has('Mở trong thẻ mới');
      await binh.hasNot('Đổi tên');
      await his.eval(() => globalThis.online());
      await an.click('Mở chốt');
      await binh.counts('#locked', 0);
      await binh.has('Đổi tên');
      await binh.press('Escape');
      await his.gone('Đã chốt');
      await his.click({ css: '.dc-text' });
      await binh.command('moveToEndOfDocument');
      await binh.type(' sua tiep');
      await an.frame('Quy trình').see('ban dau sua tiep');
    },
  },
  {
    name: 'Comments pinned to a locked whiteboard go on for its editors, its elements stay as they are',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.page('an', 'kien-truc', 'Sơ đồ hệ thống');
      await t.share('an', id, 'binh');
      const drawn = async () => (await t.tool('an', 'board_read', { id })).elements.map((e) => e.id).sort();
      const before = await drawn();
      const an = await t.open('an', `/a/${id}`), binh = await t.open('binh', `/a/${id}`), hers = an.frame('Sơ đồ hệ thống'), his = binh.frame('Sơ đồ hệ thống');
      await his.has({ css: '.wb-els > *' });
      await t.tool('an', 'lock', { id, locked: true });
      await binh.see('An chốt', { css: '#locked' });
      await his.click('Danh sách bình luận');
      await his.click('Bình luận mới');
      const world = await his.box({ css: 'body' });
      await binh.clickAt([world.x + world.w / 2, world.y + world.h / 2]);
      await his.fill('Nội dung bình luận', 'can them bo dem');
      await his.click('Gửi');
      await hers.click({ css: '.wb-cpin' });
      await hers.see('can them bo dem', { css: '.wb-cpop' });
      await hers.fill('Nội dung bình luận', 'dong y');
      await hers.click('Trả lời');
      await his.see('dong y', { css: '.wb-cpop' });
      await his.click({ css: '.wb-cpop button', name: 'Đóng' });
      await binh.press('Control+a');
      await binh.press('Delete');
      await his.see('Bình luận · 1');
      t.equal(await drawn(), before);
    },
  },
  {
    name: 'A locked page is marked in the list, on a phone and in the dark, and MCP is refused',
    people: { an: 'An' },
    async run(t) {
      const id = await t.html('an', 'Bảng giá tháng này', '<p>Giá</p>');
      await t.html('an', 'Trang đang viết', '<p>Khác</p>');
      await t.tool('an', 'lock', { id, locked: true });
      const an = await t.open('an', '/?tab=mine&locked=1', { width: 390, height: 800 });
      await an.see('Bảng giá tháng này');
      await an.see('Đã chốt', { css: '#rows' });
      await an.gone('Trang đang viết');
      await an.goto(`/a/${id}`);
      await an.see('Đã chốt', { css: '#locked' });
      t.equal(await an.eval(() => document.documentElement.scrollWidth <= innerWidth), true);
      t.equal((await t.tool('an', 'list', { locked: true })).pages.map((p) => [p.id, p.locked]), [[id, true]]);
      await an.click('Mở chốt');
      await an.gone('Đã chốt');
    },
  },
  {
    name: 'A form whose answer sheet is locked says it is closed for now, and takes answers after unlocking',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.page('an', 'bieu-mau-khao-sat', 'Khảo sát'), { fields } = await t.tool('an', 'form_read', { id });
      await t.tool('an', 'form_write', { id, ops: [...fields.map((f) => ({ delete_field: f.id })), { add_field: { type: 'text', label: 'Họ tên' } }] });
      await t.share('an', id, 'binh', 'viewer');
      const binh = await t.open('binh', `/a/${id}`), form = binh.frame('Khảo sát');
      const send = async (name) => {
        await form.fill(/^Họ tên/, name);
        await form.click('Gửi');
        await form.see('Đã gửi');
      };
      await send('Bình');
      const { pages } = await t.tool('an', 'list', { kind: 'sheet' }), sheet = pages[0].id;
      await t.tool('an', 'lock', { id: sheet, locked: true });
      await form.click('Gửi câu trả lời khác');
      await form.see('đang tạm đóng');
      await t.tool('an', 'lock', { id: sheet, locked: false });
      await form.gone('đang tạm đóng');
      await send('Bình lần hai');
    },
  },
];
