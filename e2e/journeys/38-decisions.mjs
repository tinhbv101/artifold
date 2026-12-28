const OLD = 'Chạy trên một máy', NEW = 'Đổi sang hai máy', SECRET = 'Kế hoạch kín', DAY = '2026-12-28';
const quote = (n, rest) => ({ css: `.dc-quote:nth-child(${n}) ${rest}` });
const facts = (n) => quote(n, '.dc-decfacts');
const narrow = (at) => at.eval(() => document.documentElement.scrollWidth <= innerWidth);

export default [
  {
    name: 'Decisions: write one, replace it by one in another document, and find both in the list',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.page('an', 'tai-lieu-trong', 'Họp hạ tầng'), far = await t.page('an', 'tai-lieu-trong', SECRET);
      await t.tool('an', 'doc_write', { id, ops: [{ markdown: { text: `> [!DECISION]\n> ${OLD}\n\n> [!DECISION]\n> (proposed)\n> Thuê thêm người`, mode: 'replace' } }] });
      await t.tool('an', 'doc_write', { id: far, ops: [{ markdown: { text: `> [!DECISION]\n> ${NEW}`, mode: 'replace' } }] });
      await t.share('an', id, 'binh', 'viewer');
      const link = await t.publicLink('an', id);

      const an = await t.open('an', `/a/${id}`), hers = an.frame('Họp hạ tầng');
      const binh = await t.open('binh', `/a/${id}`, { phone: true, width: 390, height: 844, dark: true }), his = binh.frame('Họp hạ tầng');
      const visitor = await t.visitor(link), out = visitor.frame('Họp hạ tầng');
      await hers.see('Đã quyết định', facts(1));
      await his.see('Đang đề xuất', facts(2));

      await hers.click(facts(1));
      await hers.set('Người quyết định', 'An');
      await hers.set('Ngày quyết định', DAY);
      await hers.set('Trạng thái', 'Đã thay thế');
      await hers.click('Chọn quyết định thay thế');
      await hers.fill('Tìm quyết định', 'doi sang');
      await hers.click({ css: '.pe-opt', name: `${NEW} · ${SECRET}` });
      await hers.see(NEW, { css: '.dc-decnow' });
      await hers.click('Lưu');
      await hers.see('28/12/2026', facts(1));
      await hers.see(NEW, quote(1, '.dc-declink'));
      await his.see('28/12/2026', facts(1));
      await his.see('An', quote(1, '.dc-decwho'));
      await out.see('28/12/2026', facts(1));
      for (const reader of [his, out]) t.equal(await reader.eval((words) => words.some((w) => document.body.innerText.includes(w)), [NEW, SECRET]), false);
      await out.hasNot({ css: '.dc-decwho' });
      await his.hasNot({ css: '.dc-declink' });
      t.equal([await narrow(his), await narrow(binh)], [true, true]);

      await an.goto('/');
      await an.click({ css: '#sidebar nav a', name: 'Quyết định' });
      await an.at('/decisions');
      await an.fill('Tìm quyết định', 'chay tren');
      await an.click('Lọc');
      await an.see(OLD, { css: '.sheet h2' });
      await an.see(NEW, { css: '.sheet .inline-link' });
      await an.counts('.sheet-row', 1);
      await an.click({ css: '.sheet h2 a', name: OLD });
      await an.at(`/a/${id}`);
      t.equal(await an.eval(() => /^#block=./.test(location.hash)), true);
      await an.frame('Họp hạ tầng').see(OLD, quote(1, '.dc-text'));

      await binh.goto('/decisions');
      await binh.counts('.sheet-row', 2);
      t.equal(await binh.eval((words) => words.some((w) => document.documentElement.innerHTML.includes(w)), [NEW, SECRET]), false);
      t.equal(await narrow(binh), true);
      await binh.goto('/decisions?status=proposed');
      await binh.see('Thuê thêm người');
      await binh.counts('.sheet-row', 1);
      const { items } = await t.api('binh', 'GET', '/decisions?q=hai');
      t.equal(items, []);
    },
  },
  {
    name: 'Decisions: typing, Enter, undo and Markdown keep the person, the day and the status',
    people: { an: 'An' },
    async run(t) {
      const id = await t.page('an', 'tai-lieu-trong', 'Ghi quyết định');
      const text = `> [!DECISION]\n> (@${t.email('an')}, ${DAY}, proposed)\n> Dùng một kho mã\n`;
      await t.tool('an', 'doc_write', { id, ops: [{ markdown: { text, mode: 'replace' } }] });
      const { markdown } = await t.tool('an', 'doc_read', { id });
      const read = async () => (await t.tool('an', 'doc_read', { id })).blocks.filter((b) => b.type === 'quote').map((b) => [b.tone, b.status, b.day, b.decided_by]);
      const whole = [['decision', 'proposed', DAY, t.email('an')]];
      t.equal(await read(), whole);
      const an = await t.open('an', `/a/${id}`), frame = an.frame('Ghi quyết định');
      await frame.see('An', quote(1, '.dc-decwho'));
      await frame.click(quote(1, '.dc-text'));
      await an.press('End');
      await an.type(' chung');
      await frame.until('the words are saved', async () => (await t.tool('an', 'doc_read', { id })).markdown.includes('kho mã chung'));
      t.equal(await read(), whole);
      await an.press('Home');
      await an.press('Enter');
      await frame.see('Dùng một kho mã chung', quote(2, '.dc-text'));
      await frame.see('28/12/2026', facts(2));
      await an.press('Backspace');
      await frame.see('28/12/2026', facts(1));
      t.equal(await read(), whole);
      await an.press('Backspace');
      await frame.see('không còn là quyết định', { css: '.dc-toast' });
      await frame.hasNot({ css: '.dc-dec' });
      await an.press('Control+z');
      await frame.see('28/12/2026', facts(1));
      await frame.until('the facts are saved again', async () => String(await read()) === String(whole));
      await t.tool('an', 'doc_write', { id, ops: [{ markdown: { text: markdown, mode: 'replace' } }] });
      t.equal((await t.tool('an', 'doc_read', { id })).markdown, markdown);
      await frame.see('Đang đề xuất', facts(1));
    },
  },
];
