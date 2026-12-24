const plus = (iso, days) => {
  const d = new Date(`${iso}T00:00:00Z`);
  d.setUTCDate(d.getUTCDate() + days);
  return d.toISOString().slice(0, 10);
};

export default [
  {
    name: 'Workload: an estimate is typed on a card, hours are read by week, a limit is set, and nothing leaks from a closed board',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const next = plus((await t.api('an', 'GET', '/workload')).current_week, 7);
      const open = await t.page('an', 'bang-viec', 'Ra mắt'), closed = await t.page('an', 'bang-viec', 'Kế hoạch kín');
      await t.share('an', open, 'binh', 'viewer');
      const [an, binh] = ['an', 'binh'].map((who) => t.email(who));
      const add = async (id, ...cards) => {
        const column = (await t.tool('an', 'tasks_read', { id })).columns[0].id;
        await t.tool('an', 'tasks_write', { id, ops: cards.map((c) => ({ add_card: { column, ...c } })) });
      };
      await add(open,
        { title: 'Viết hướng dẫn', due: plus(next, 2), assignees: [an, binh] },
        { title: 'Dựng máy chủ', start: plus(next, 3), due: plus(next, 8), estimate: 40, assignees: [an] },
        { title: 'Chưa rõ hạn', estimate: 2, assignees: [binh] });
      await add(closed, { title: 'Việc kín', due: plus(next, 1), estimate: 30, assignees: [an] });

      const page = await t.open('an', `/a/${open}`), board = page.frame('Ra mắt');
      await board.click({ css: '.tk-card', name: /Viết hướng dẫn/ });
      await board.set({ css: '.tk-panel [data-f="tl:est"]' }, '5.5');
      const written = async () => (await t.tool('an', 'tasks_read', { id: open })).columns.flatMap((c) => c.cards).find((c) => c.title === 'Viết hướng dẫn');
      await page.until('the estimate is not saved', async () => (await written()).estimate === 5.5);

      const mine = await t.open('an', '/workload');
      await mine.see('chỉ tính các bảng việc bạn mở được');
      await mine.set({ css: '#my-hours' }, '50');
      await mine.click({ css: 'form:has(#my-hours) button' });
      await mine.see('50 giờ/tuần', { css: 'table' });
      const cell = { css: `table a[href*="week=${next}&who=${t.account('an').id}#"]` };
      await mine.see('52,75', cell);
      await mine.see('quá 2,75', cell);
      await mine.eval((css) => document.querySelector(css).focus(), cell.css);
      await mine.press('Enter');
      for (const title of ['Viết hướng dẫn', 'Dựng máy chủ', 'Việc kín']) await mine.see(title, { css: '#cards' });
      await mine.see('2,75 giờ', { css: '#cards' });
      await mine.has({ css: 'table a[aria-current="true"]' });

      await mine.set({ css: 'select[name="board"]' }, 'Kế hoạch kín');
      await mine.click('Lọc');
      await mine.see('30', cell);
      await mine.gone('Bình', { css: 'table' });

      const phone = await t.open('binh', '/workload', { phone: true, width: 390, height: 844 });
      await phone.see('An', { css: 'table' });
      await phone.see('Chưa rõ hạn');
      await phone.see('chưa có hạn chót');
      await phone.see('22,75', cell);
      await phone.gone('Kế hoạch kín');
      t.equal(await phone.eval(() => document.documentElement.scrollWidth <= innerWidth), true);
      t.equal(await phone.eval(() => document.documentElement.outerHTML.includes('Việc kín')), false);
      await phone.click(cell);
      await phone.click({ css: '#cards a', name: /Viết hướng dẫn/ });
      await phone.at(`/a/${open}`);
      await phone.frame('Ra mắt').see('Viết hướng dẫn', { css: '.tk-panel' });
    },
  },
];
