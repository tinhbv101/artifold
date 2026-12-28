import { vnDate } from '../dates.mjs';

const pad = (n) => String(n).padStart(2, '0');
const local = (offset) => {
  const d = new Date();
  d.setDate(d.getDate() + offset);
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
};
const cards = async (t, id, ops) => {
  const board = await t.tool('an', 'tasks_read', { id });
  await t.tool('an', 'tasks_write', { id, ops: ops.map((c) => ({ add_card: { column: board.columns[0].id, ...c } })) });
};
const columnOf = async (t, id, title) => (await t.tool('an', 'tasks_read', { id })).columns.find((c) => c.cards.some((k) => k.title === title)).title;
const fits = (page) => page.eval(() => document.documentElement.scrollWidth <= innerWidth);

export default [
  {
    name: 'My work: one list by day, a card is ticked and taken back with the keyboard, nothing leaks',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const open = await t.page('an', 'bang-viec', 'Ra mắt'), closed = await t.page('an', 'bang-viec', 'Kế hoạch kín');
      await t.share('an', open, 'binh', 'editor');
      const binh = t.email('binh');
      await cards(t, open, [{ title: 'Viết hướng dẫn', due: local(-2), assignees: [binh] }, { title: 'Dựng máy chủ', due: local(0), assignees: [binh] }, { title: 'Dọn kho', assignees: [binh] }, { title: 'Việc của An', due: local(0), assignees: [t.email('an')] }]);
      await cards(t, closed, [{ title: 'Việc kín', due: local(0), assignees: [t.email('an')] }]);
      const text = await t.page('an', 'bien-ban-hop', 'Biên bản họp');
      await t.share('an', text, 'binh', 'viewer');
      await t.api('an', 'POST', `/pages/${text}/review`, { reviewers: [binh] });

      const from = await columnOf(t, open, 'Viết hướng dẫn');
      const page = await t.open('binh', '/');
      await page.click({ css: '#sidebar nav a', name: 'Việc của tôi' });
      await page.at('/my-work');
      await page.see('Viết hướng dẫn', { css: 'section[aria-labelledby="group-overdue"]' });
      await page.see(vnDate(local(-2)), { css: 'section[aria-labelledby="group-overdue"]' });
      await page.see('Dựng máy chủ', { css: 'section[aria-labelledby="group-today"]' });
      await page.see('Dọn kho', { css: 'section[aria-labelledby="group-none"]' });
      await page.see('Biên bản họp', { css: 'section[aria-labelledby="group-none"]' });
      t.equal(await page.eval(() => ['Việc của An', 'Việc kín', 'Kế hoạch kín', 'múi giờ'].filter((s) => document.querySelector('main').textContent.includes(s))), []);

      await page.eval(() => document.querySelector('section[aria-labelledby="group-overdue"] [role="checkbox"]').focus());
      await page.press('Space');
      await page.see('Đã xong: Viết hướng dẫn');
      await page.hasNot({ css: 'section[aria-labelledby="group-overdue"]' });
      t.equal((await columnOf(t, open, 'Viết hướng dẫn')) === from, false);
      t.equal(await page.eval(() => document.activeElement.textContent.trim()), 'Hoàn tác');
      await page.press('Enter');
      await page.see('Đã hoàn tác.');
      await page.see('Viết hướng dẫn', { css: 'section[aria-labelledby="group-overdue"]' });
      t.equal(await columnOf(t, open, 'Viết hướng dẫn'), from);
      await page.until('the focus is back on the row', () => page.eval(() => document.activeElement.getAttribute('role') === 'checkbox'));

      await page.click({ css: '#work nav a', name: 'Trang cần duyệt' });
      await page.see('Biên bản họp', { css: '#work ul' });
      await page.gone('Dọn kho', { css: '#work' });

      await page.goto('/my-work');
      await t.api('an', 'PUT', `/pages/${open}/lock`);
      await page.click({ css: '[role="checkbox"]', name: /Dựng máy chủ/ });
      await page.see('chốt', { css: '.toasts' });
      await page.reload();
      await page.see('Dựng máy chủ', { css: '#work' });
      await page.hasNot({ css: '#work [role="checkbox"]' });
      await page.click({ css: '#work li a', name: 'Dựng máy chủ' });
      await page.at(`/a/${open}`);
    },
  },
  {
    name: 'My work: on a phone in the dark, a document task is ticked from the bottom bar',
    people: { an: 'An' },
    async run(t) {
      const id = await t.page('an', 'tai-lieu-trong', 'Sổ tay');
      await t.tool('an', 'doc_write', { id, ops: [{ markdown: { text: `- [ ] Gửi thư cho khách (@${t.email('an')}, ${local(1)})`, mode: 'replace' } }] });
      const [task] = (await t.tool('an', 'doc_read', { id })).blocks;
      t.equal([task.assignee, task.due], [t.email('an'), local(1)]);
      const an = await t.open('an', '/', { phone: true, dark: true, width: 390, height: 844 });
      t.equal(await an.eval(() => [...document.querySelectorAll('.bottombar > *')].map((a) => a.textContent.trim())), ['Trang chủ', 'Hoạt động', 'Trang mới', 'Việc của tôi', 'Menu']);
      await an.click({ css: '.bottombar a', name: 'Việc của tôi' });
      await an.see('Gửi thư cho khách', { css: '#work' });
      t.equal(await fits(an), true);
      await an.click({ css: '#work [role="checkbox"]' });
      await an.see('Đã xong: Gửi thư cho khách');
      await an.until('the task is not ticked', async () => (await t.tool('an', 'doc_read', { id })).blocks.find((b) => b.id === task.id).checked);
      await an.click('Hoàn tác');
      await an.see('Đã hoàn tác.');
      await an.click({ css: '#work li a', name: 'Gửi thư cho khách' });
      await an.at(`/a/${id}`);
      t.equal(await an.eval(() => location.hash.startsWith('#block=')), true);
    },
  },
  {
    name: 'My work: a long list opens step by step, and an undo leaves a card that somebody moved',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.page('an', 'bang-viec', 'Ra mắt');
      await t.share('an', id, 'binh', 'editor');
      const binh = [t.email('binh')];
      for (let i = 0; i < 210; i += 70) await cards(t, id, Array.from({ length: 70 }, (_, n) => ({ title: `Việc ${String(i + n).padStart(3, '0')}`, due: local(-1), assignees: binh })));
      const page = await t.open('binh', '/my-work');
      await page.see('Quá hạn · 210', { css: '#work' });
      await page.counts('#work [role="checkbox"]', 200);
      await page.click('Xem thêm');
      await page.at('/my-work?show=400');
      await page.counts('#work [role="checkbox"]', 210);
      await page.see('Việc 200', { css: '#more' });
      await page.gone('Xem thêm');

      await page.click({ css: '#work [role="checkbox"]', name: /Việc 000/ });
      await page.see('Đã xong: Việc 000');
      const { columns } = await t.tool('an', 'tasks_read', { id });
      const card = columns.flatMap((c) => c.cards).find((c) => c.title === 'Việc 000').id;
      await t.tool('an', 'tasks_write', { id, ops: [{ move_card: { id: card, column: columns[1].id } }] });
      await page.click('Hoàn tác');
      await page.see('Việc này đã được thay đổi sau khi bạn đánh dấu xong');
      t.equal(await columnOf(t, id, 'Việc 000'), columns[1].title);
    },
  },
];
