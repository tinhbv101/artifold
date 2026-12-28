const fits = (page) => page.eval(() => document.documentElement.scrollWidth <= innerWidth);
const dialog = { css: '#hours-body' };
const card = (title) => ({ css: '.tk-card', name: new RegExp(title) });

async function board(t, title, cards) {
  const id = await t.page('an', 'bang-viec', title);
  const column = (await t.tool('an', 'tasks_read', { id })).columns[0].id;
  await t.tool('an', 'tasks_write', { id, ops: cards.map((c) => ({ add_card: { column, title: c } })) });
  return id;
}

export default [
  {
    name: 'Time log: an editor logs hours on a locked board, the owner reads them by person and an administrator learns nothing',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await board(t, 'Dự án', ['Viết bài', 'Dịch bài']);
      await t.share('an', id, 'binh');
      await t.share('an', id, 'admin');
      const admin = await t.open('admin', '/workload');
      const nothing = async () => admin.eval(async (page) => {
        const read = async (path) => { const r = await fetch(path); return `${r.status} ${(await r.text()).includes('Gọi điện')}`; };
        return Promise.all([`/a/${page}/hours`, `/a/${page}/hours/card?card=x`, `/a/${page}`, '/hours', '/workload', '/admin/audit'].map(read));
      }, id);
      const before = await nothing();
      t.equal(before.slice(0, 2), ['404 false', '404 false']);

      const an = await t.open('an', '/');
      await t.tool('an', 'lock', { id, locked: true });

      const binh = await t.open('binh', `/a/${id}`);
      const tasks = binh.frame('Dự án');
      await tasks.click(card('Viết bài'));
      await tasks.click('Ghi giờ');
      await binh.see('Ghi giờ: Viết bài', dialog);
      await binh.fill({ css: '#hours-body input[data-hours-first]' }, '1,333');
      await binh.click({ css: '#hours-body form:last-of-type button' });
      await binh.see('tối đa hai chữ số thập phân', { css: '#hours-body [role=alert]' });
      await binh.fill({ css: '#hours-body input[data-hours-first]' }, '1,75');
      await binh.fill({ css: '#hours-body form:last-of-type input[name=note]' }, 'Gọi điện <b>khách</b>');
      await binh.click({ css: '#hours-body form:last-of-type button' });
      await binh.see('Bạn đã ghi 1,75 giờ cho thẻ này', dialog);
      await binh.see('Gọi điện <b>khách</b>', dialog);
      await binh.goto('/hours');
      await binh.see('Viết bài');
      await binh.see('1,75 giờ', { css: '.sheet' });
      await binh.goto('/workload');
      await binh.see('đã ghi 1,75', { css: 'table' });

      await an.goto(`/a/${id}`);
      await an.click('Thao tác khác');
      await an.click('Giờ đã ghi');
      await an.at(/\/hours$/);
      await an.see('Bình');
      await an.see('Gọi điện <b>khách</b>', { css: '.sheet' });
      await an.goto('/workload');
      await an.see('đã ghi 1,75', { css: 'table' });
      await an.goto('/hours');
      await an.see('Tuần này bạn chưa ghi giờ nào');

      t.equal(await nothing(), before);
      await admin.goto('/workload');
      await admin.gone('đã ghi 1,75');
      t.equal(await binh.eval(async (page) => (await fetch(`/a/${page}/hours`)).status, id), 404);
    },
  },
  {
    name: 'Time log: one clock over two tabs and a phone, and it can still be stopped after the page is gone',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await board(t, 'Chuyển nhà', ['Đóng thùng', 'Thuê xe']);
      await t.share('an', id, 'binh');
      const one = await t.open('binh', `/a/${id}`);
      const phone = await t.open('binh', `/a/${id}`, { phone: true, dark: true, width: 390, height: 844 });
      const start = async (page, title) => {
        await page.frame('Chuyển nhà').click(card(title));
        await page.frame('Chuyển nhà').click('Ghi giờ');
        await page.see(`Ghi giờ: ${title}`, dialog);
      };
      await start(one, 'Đóng thùng');
      await start(phone, 'Thuê xe');
      t.equal(await fits(phone), true);
      await one.click('Chạy đồng hồ');
      await one.see('Đã chạy 0 giờ', dialog);
      await phone.click('Chạy đồng hồ');
      await phone.see('đang chạy ở thẻ khác', { css: '#hours-body [role=alert]' });
      await one.click('Dừng và ghi giờ');
      await one.see('chạy chưa đến 15 phút', { css: '#hours-body [role=alert]' });
      await one.click('Bỏ đồng hồ');
      await one.click('Chạy đồng hồ');
      await one.see('Đã chạy 0 giờ', dialog);

      const an = await t.open('an', `/a/${id}`);
      t.equal(await an.eval(async (page) => /[Đđ]ồng hồ|Bình/.test(await (await fetch(`/a/${page}/hours`)).text()), id), false);
      await an.click('Thao tác khác');
      await an.click('Chuyển vào thùng rác');
      await an.click({ css: 'dialog[open] .btn-danger' });
      await an.at('/?tab=trash');

      await phone.goto('/hours');
      await phone.see('Đồng hồ đang chạy');
      await phone.see('Trang bạn không còn mở được');
      await phone.gone('Đóng thùng');
      t.equal(await fits(phone), true);
      await phone.fill({ css: 'form[action="/hours/clock/stop"] input[name=hours]' }, '2,5');
      await phone.press('Enter');
      await phone.see('2,5 giờ', { css: '.sheet' });
      await phone.gone('Đồng hồ đang chạy');
      await phone.gone('Chuyển nhà');
      t.equal((await t.api('binh', 'GET', '/hours')).total, 2.5);
    },
  },
];
