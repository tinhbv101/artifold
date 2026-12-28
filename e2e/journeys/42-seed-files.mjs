const kinds = ['sheet', 'design', 'doc', 'tasks', 'form', 'db', 'board', 'dashboard'];

export default [
  {
    name: 'Public link: the file a live page started from cannot be fetched, by a visitor or a member',
    people: { an: 'An' },
    async run(t) {
      for (const kind of kinds) {
        const template = { sheet: 'ngan-sach', design: 'landing-page', doc: 'tai-lieu-trong', tasks: 'bang-viec', form: 'bieu-mau-khao-sat', db: 'co-so-du-lieu', board: 'retro', dashboard: 'bang-dieu-khien' }[kind];
        const id = await t.page('an', template, `Trang ${kind}`), visitor = await t.visitor(await t.publicLink('an', id));
        const shown = await visitor.until('there is no frame', () => visitor.eval(() => document.querySelector('iframe')?.src));
        const own = (await t.api('an', 'GET', `/pages/${id}/frame-url`)).url;
        for (const url of [shown, own]) {
          const page = new URL(url);
          t.equal([kind, (await fetch(page)).status, (await fetch(new URL(`${kind}.json`, page))).status], [kind, 200, 404]);
        }
        await visitor.close();
      }
    },
  },
  {
    name: 'Public link: a deleted sheet tab leaves an open visitor page and comes back with its cells on undo',
    people: { an: 'An' },
    async run(t) {
      const id = await t.page('an', 'ngan-sach', 'Sổ thu chi');
      const an = await t.open('an', `/a/${id}`), sheet = an.frame('Sổ thu chi');
      await sheet.click('Thêm trang tính');
      const [x, y] = await sheet.spot(88, (await sheet.eval(() => document.querySelector('.sh-cells').getBoundingClientRect().top)) + 12);
      await an.clickAt([x, y]);
      await an.type('Khoản nháp\n');
      const name = await sheet.eval(() => document.querySelector('.sh-tabs [aria-pressed="true"]').textContent);
      const path = await t.publicLink('an', id), seen = (await t.visitor(path)).frame('Sổ thu chi');
      await seen.click(name);
      await seen.see('Khoản nháp');
      await sheet.click(name, { button: 'right' });
      await sheet.click('Xoá trang tính');
      await seen.gone('Khoản nháp');
      await seen.gone(name);
      const after = (await t.visitor(path)).frame('Sổ thu chi');
      await after.has({ css: '.sh-tabs [aria-pressed="true"]' });
      await after.gone(name);
      await an.press('Control+z');
      await after.click(name);
      await after.see('Khoản nháp');
      await seen.click(name);
      await seen.see('Khoản nháp');
    },
  },
  {
    name: 'Public link: a deleted artboard leaves an open visitor page and comes back on undo',
    people: { an: 'An' },
    async run(t) {
      const id = await t.page('an', 'app-3-man-hinh', 'Bản vẽ');
      const { artboards: [first] } = await t.tool('an', 'design_read', { id });
      const an = await t.open('an', `/a/${id}`), design = an.frame('Bản vẽ');
      const path = await t.publicLink('an', id), seen = (await t.visitor(path)).frame('Bản vẽ');
      const names = () => [...document.querySelectorAll('.dz-name')].map((x) => x.textContent);
      const shows = (frame, on) => frame.until(on ? 'the artboard is missing' : 'the artboard is still there', async () => (await frame.eval(names)).includes(first.name) === on);
      await shows(seen, true);
      await design.click({ css: '.dz-name' });
      await an.press('Delete');
      await shows(seen, false);
      const after = (await t.visitor(path)).frame('Bản vẽ');
      await after.has({ css: '.dz-name' });
      await shows(after, false);
      await an.press('Control+z');
      await shows(seen, true);
      await shows(after, true);
    },
  },
];
