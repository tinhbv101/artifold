import { day } from '../dates.mjs';

const TEXT = '- [ ] Gọi khách\n- [ ] Viết báo cáo\n- [x] Đặt phòng';
const short = (iso) => iso.split('-').slice(1).reverse().join('/');
const line = (n, rest) => ({ css: `.dc-check:nth-child(${n}) ${rest}` });
const chip = (n) => line(n, '.dc-task');
const about = async (t, who) => (await t.api(who, 'GET', '/notifications')).items.filter((n) => n.kind === 'assign');

export default [
  {
    name: 'Document tasks: give a line, see it, do it, keep it private',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.page('an', 'tai-lieu-trong', 'Việc tuần này');
      await t.tool('an', 'doc_write', { id, ops: [{ markdown: { text: TEXT, mode: 'replace' } }] });
      await t.share('an', id, 'binh');
      const link = await t.publicLink('an', id), later = day(5), past = day(-3);

      const an = await t.open('an', `/a/${id}`), hers = an.frame('Việc tuần này');
      const binh = await t.open('binh', `/a/${id}`, { phone: true, width: 390, height: 844, dark: true }), his = binh.frame('Việc tuần này');
      const visitor = await t.visitor(link), out = visitor.frame('Việc tuần này');

      await hers.click(line(1, '.dc-text'));
      await hers.click(chip(1));
      await hers.set('Người làm', 'Bình');
      await hers.set('Hạn', later);
      await hers.click('Lưu');
      await hers.see('Bình', { css: '.dc-check:nth-child(1) .dc-task' });
      await his.see(short(later), { css: '.dc-check:nth-child(1) .dc-task' });
      await his.see('Bình', { css: '.dc-check:nth-child(1) .dc-tkname' });
      await out.see(short(later), { css: '.dc-check:nth-child(1) .dc-task' });
      t.equal(await out.eval(() => document.body.innerText.includes('Bình')), false);
      await out.hasNot({ css: '.dc-tkwho' });
      await binh.until('one notification', async () => (await about(t, 'binh')).length === 1);

      await his.click(line(2, '.dc-text'));
      await his.click('Giao việc: chọn người làm và hạn');
      await his.set('Người làm', 'An');
      await his.set('Hạn', past);
      t.equal(await his.eval(() => { const r = document.querySelector('.dc-tkdlg').getBoundingClientRect(); return r.left >= 0 && r.right <= innerWidth && r.bottom <= innerHeight; }), true);
      await his.click('Lưu');
      await hers.see('Quá hạn ' + short(past), { css: '.dc-check:nth-child(2) .dc-late' });
      t.equal(await his.eval(() => document.documentElement.scrollWidth <= innerWidth), true);
      await his.click(line(2, '.dc-cbx'));
      await hers.hasNot({ css: '.dc-late' });

      await hers.click(line(3, '.dc-text'));
      await an.press('End');
      await an.type(' @bi');
      await hers.click('Giao việc cho Bình');
      await his.see('Bình', { css: '.dc-check:nth-child(3) .dc-task' });

      const { markdown, blocks } = await t.tool('an', 'doc_read', { id });
      t.equal(markdown.trim().split('\n').map((l) => /\(@.*\)$/.test(l)), [true, true, true]);
      t.equal(blocks.map((b) => [b.assignee ?? '', b.due ?? '']), [[t.email('binh'), later], [t.email('an'), past], [t.email('binh'), '']]);
      await t.tool('an', 'doc_write', { id, ops: [{ markdown: { text: markdown, mode: 'replace' } }] });
      t.equal((await t.tool('an', 'doc_read', { id })).markdown, markdown);
      t.equal((await about(t, 'binh')).length, 1);
      t.equal(await about(t, 'an').then((l) => l.length), 1);

      await t.api('an', 'DELETE', `/pages/${id}/shares/${t.email('binh')}`);
      const again = await t.open('an', `/a/${id}`);
      await again.frame('Việc tuần này').see('Người không còn xem được trang', { css: '.dc-check:nth-child(1) .dc-task' });
    },
  },
  {
    name: 'Document tasks: a line pasted into another page, a shared task and a narrow window',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const from = await t.page('an', 'tai-lieu-trong', 'Nguồn'), to = await t.page('an', 'tai-lieu-trong', 'Đích'), later = day(5);
      await t.share('an', from, 'binh');
      await t.tool('an', 'doc_write', { id: from, ops: [{ markdown: { text: `- [ ] Gọi khách (@${t.email('binh')}, ${later})`, mode: 'replace' } }] });
      const an = await t.open('an', `/a/${from}`, { width: 600, height: 700 }), source = an.frame('Nguồn');
      await source.see('Bình', { css: '.dc-tkname' });
      await source.click(line(1, '.dc-text'));
      await source.has('Giao việc: chọn người làm và hạn');
      await an.command('selectAll');
      await an.command('copy');

      await an.goto(`/a/${to}`);
      const target = an.frame('Đích');
      await target.click({ css: '.dc-block:last-child .dc-text' });
      await an.press('End');
      await an.press('Enter');
      await an.command('paste');
      await target.see('Người được giao không xem được trang này');
      await target.see(short(later), { css: '.dc-task' });
      const pasted = async () => (await t.tool('an', 'doc_read', { id: to })).blocks.find((b) => b.text === 'Gọi khách');
      await target.until('the pasted line is saved', async () => Boolean(await pasted()));
      const { type, assignee, due } = await pasted();
      t.equal([type, assignee ?? '', due], ['check', '', later]);

      const host = await t.page('an', 'tai-lieu-trong', 'Nơi dùng chung');
      await t.tool('an', 'doc_write', { id: host, ops: [{ markdown: { text: 'Chào', mode: 'replace' } }] });
      await t.share('an', host, 'binh');
      const page = await t.open('an', `/a/${host}`), shown = page.frame('Nơi dùng chung');
      await shown.click({ css: '.dc-text' });
      await shown.click('Nhúng một trang khác');
      await shown.fill({ css: '.pe-pick input' }, 'Nguồn');
      await shown.see('Nguồn', { css: '.pe-pick' });
      await page.press('Enter');
      await shown.see('Gọi khách', { css: '.pe-pick' });
      await shown.fill({ css: '.pe-pick input' }, 'Gọi');
      await shown.gone('Cả trang', { css: '.pe-pick' });
      await page.press('Enter');
      await shown.see('Bình', { css: '.dc-shared .dc-tkname' });
      await page.reload();
      await shown.see('Bình', { css: '.dc-shared .dc-tkname' });
      await shown.see(short(later), { css: '.dc-shared .dc-task' });
    },
  },
  {
    name: 'Document tasks: keyboard only, undo, cut and paste',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.page('an', 'tai-lieu-trong', 'Bàn phím');
      await t.tool('an', 'doc_write', { id, ops: [{ markdown: { text: '- [ ] Gọi khách\n- [ ] Viết', mode: 'replace' } }] });
      await t.share('an', id, 'binh');
      const saved = async () => (await t.tool('an', 'doc_read', { id })).blocks.map((b) => [b.type, b.text ?? '', b.assignee ?? '', b.due ?? '']);
      const binh = t.email('binh'), an = await t.open('an', `/a/${id}`), doc = an.frame('Bàn phím');
      const becomes = (what, want) => doc.until(what, async () => JSON.stringify(await saved()) === JSON.stringify(want));

      await doc.click(line(1, '.dc-text'));
      await an.press('Tab');
      await doc.until('the button has the focus', () => doc.eval(() => document.activeElement.matches('.dc-task')));
      await an.press('Enter');
      await doc.has({ css: '.dc-tkdlg' });
      await an.press('Escape');
      await doc.hasNot({ css: '.dc-tkdlg' });
      t.equal(await doc.eval(() => document.activeElement.matches('.dc-task')), true);
      await an.press('Enter');
      await doc.set('Người làm', 'Bình');
      await doc.click('Lưu');
      await becomes('the task is saved', [['check', 'Gọi khách', binh, ''], ['check', 'Viết', '', '']]);

      await doc.click(line(1, '.dc-text'));
      await an.command('selectAll');
      await an.command('cut');
      await becomes('the cut takes the person along', [['check', '', '', ''], ['check', 'Viết', '', '']]);
      await doc.click(line(2, '.dc-text'));
      await an.press('End');
      await an.press('Enter');
      await an.command('paste');
      await becomes('the paste brings the person back', [['check', '', '', ''], ['check', 'Viết', '', ''], ['check', 'Gọi khách', binh, '']]);

      await doc.set('Loại khối', 'Đoạn văn');
      await becomes('a paragraph', [['check', '', '', ''], ['check', 'Viết', '', ''], ['paragraph', 'Gọi khách', '', '']]);
      await an.press('Control+z');
      await becomes('undo', [['check', '', '', ''], ['check', 'Viết', '', ''], ['check', 'Gọi khách', binh, '']]);

      const before = [['check', '', '', ''], ['check', 'Viết', '', ''], ['check', 'Gọi khách', binh, '']], between = [...before.slice(0, 2), ['check', '', '', ''], before[2]];
      await doc.click(line(3, '.dc-text'));
      await an.press('Home');
      await an.press('Enter');
      await becomes('an empty line above the task', between);
      await an.press('Backspace');
      await becomes('Backspace takes the empty line away', before);
      await an.press('Enter');
      await becomes('an empty line again', between);
      await doc.click(line(3, '.dc-text'));
      await an.press('Delete');
      await becomes('Delete takes the empty line away', before);
    },
  },
];
