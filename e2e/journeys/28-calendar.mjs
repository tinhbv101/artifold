const day = (n) => `2030-05-${String(n).padStart(2, '0')}`;
const fits = (page) => page.eval(() => document.documentElement.scrollWidth <= innerWidth);
const cell = (n) => ({ css: `[data-date="${day(n)}"]` });

async function board(t, title, cards) {
  const id = await t.page('an', 'bang-viec', title);
  const column = (await t.tool('an', 'tasks_read', { id })).columns[0].id;
  await t.tool('an', 'tasks_write', { id, ops: cards.map((c) => ({ add_card: { column, ...c } })) });
  return id;
}

export default [
  {
    name: 'Calendar: a month and a week by mouse and by keyboard, a full day, and filters kept in the address',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const open = await board(t, 'Ra mắt', [...[1, 2, 3, 4, 5].map((n) => ({ title: `Việc ${n}`, due: day(15) })), { title: 'Của Bình', due: day(16) }]);
      await board(t, 'Kế hoạch kín', [{ title: 'Việc kín', due: day(16) }]);
      await t.share('an', open, 'binh', 'viewer');
      const mine = (await t.tool('an', 'tasks_read', { id: open })).columns.flatMap((c) => c.cards).find((c) => c.title === 'Của Bình').id;
      await t.tool('an', 'tasks_write', { id: open, ops: [{ update_card: { id: mine, assignees: [t.email('binh')] } }] });

      const page = await t.open('binh', `/calendar?date=${day(15)}`);
      await page.has({ css: `[data-zone="${Intl.DateTimeFormat().resolvedOptions().timeZone}"]` });
      await page.gone('Chưa biết múi giờ');
      await page.see('Tháng 5, 2030');
      await page.see('Việc 1', cell(15));
      await page.gone('Việc 4', cell(15));
      t.equal(await page.eval(() => document.querySelector('main').textContent.includes('Việc kín')), false);
      t.equal(await fits(page), true);
      await page.click('+2 nữa');
      for (const n of [1, 2, 3, 4, 5]) await page.see(`Việc ${n}`, { css: '#day' });

      await page.goto(`/calendar?date=${day(15)}`);
      await page.eval((d) => document.querySelector(`[data-date="${d}"]`).focus(), day(15));
      await page.press('ArrowRight');
      t.equal(await page.eval(() => document.activeElement.dataset.date), day(16));
      await page.press('ArrowUp');
      t.equal(await page.eval(() => document.activeElement.dataset.date), day(9));
      await page.press('End');
      t.equal(await page.eval(() => document.activeElement.dataset.date), day(12));
      t.equal(await page.eval(() => document.querySelectorAll('[data-calendar] [tabindex="0"]').length), 1);
      await page.press('Enter');
      await page.see('Ngày này không có mục nào.', { css: '#day' });
      t.equal(await page.eval(() => document.activeElement.id), 'day');
      await page.click('Đóng');
      await page.until('focus does not go back to the day', () => page.eval((d) => document.activeElement.dataset?.date === d, day(12)));
      await page.press('PageDown');
      await page.see('Tháng 6, 2030');
      await page.until('focus is lost after the turn', () => page.eval(() => Boolean(document.activeElement.dataset.date)));
      await page.press('PageUp');
      await page.see('Tháng 5, 2030');

      await page.goto(`/calendar?date=${day(15)}`);
      await page.click('Chỉ của tôi');
      await page.click('Lọc');
      await page.see('Của Bình', cell(16));
      await page.gone('Việc 1', { css: '#grid' });
      await page.click({ css: 'main nav a', name: 'Tuần' });
      await page.at(/view=week/);
      await page.at(/mine=1/);
      t.equal(await page.eval(() => [...document.querySelectorAll('[data-date]')].map((c) => c.dataset.date).join()), [13, 14, 15, 16, 17, 18, 19].map(day).join());
      await page.click({ css: '#grid a', name: /Của Bình/ });
      await page.at(new RegExp(`/a/${open}`));
    },
  },
  {
    name: 'Calendar: on a phone in the dark it is a list of the days that hold something',
    people: { an: 'An' },
    async run(t) {
      const id = await board(t, 'Ra mắt', [{ title: 'Viết hướng dẫn', due: day(15) }, { title: 'Dựng máy chủ', due: day(20) }]);
      const an = await t.open('an', '/', { phone: true, dark: true, width: 390, height: 844 });
      await an.click({ css: '.bottombar [data-side-open]' });
      await an.click({ css: '#sidebar nav a', name: 'Lịch' });
      await an.at('/calendar');
      await an.goto(`/calendar?date=${day(15)}`);
      await an.see('Thứ Tư, 15/05/2030');
      await an.see('Thứ Hai, 20/05/2030');
      t.equal(await an.eval(() => [...document.querySelectorAll('[data-date]')].filter((c) => c.offsetHeight > 0).length), 2);
      t.equal(await fits(an), true);
      await an.click({ css: '#grid a', name: /Viết hướng dẫn/ });
      await an.at(new RegExp(`/a/${id}`));
    },
  },
];
