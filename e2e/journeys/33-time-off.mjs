import { day, vnDate } from '../dates.mjs';

const plus = (iso, days) => {
  const d = new Date(`${iso}T00:00:00Z`);
  d.setUTCDate(d.getUTCDate() + days);
  return d.toISOString().slice(0, 10);
};
const fits = (page) => page.eval(() => document.documentElement.scrollWidth <= innerWidth);
const cell = (d) => ({ css: `[data-date="${d}"]` });
const row = (who) => ({ css: '.tk-check', name: new RegExp(`^.?.?${who}`) });

export default [
  {
    name: 'Time off: days away show on the calendar, lower the week and are hinted at in cards, documents and invitations, never to a guest',
    people: { an: 'An', binh: 'Bình', khach: { name: 'Khách Ngoài', guest: true } },
    async run(t) {
      const monday = plus((await t.api('an', 'GET', '/workload')).current_week, 7);
      const binh = await t.open('binh', '/');
      await binh.goto('/time-off');
      await binh.see('đừng ghi lý do');
      await binh.set('Từ ngày', monday);
      await binh.click('Lưu');
      await binh.see(vnDate(monday), { css: '#off-coming ~ ul' });

      const an = await t.open('an', `/calendar?date=${monday}&kind=away`);
      await an.see('Bình vắng', cell(monday));

      const board = await t.page('an', 'bang-viec', 'Ra mắt');
      await t.share('an', board, 'binh');
      const column = (await t.tool('an', 'tasks_read', { id: board })).columns[0].id;
      await t.tool('an', 'tasks_write', { id: board, ops: [{ add_card: { column, title: 'Gọi khách', due: monday, estimate: 4 } }] });
      await an.goto(`/a/${board}`);
      await an.click('Thao tác khác');
      await an.click('Mời khách');
      await an.fill('Email của khách', t.email('khach'));
      await an.click('Mời');
      await an.has(`Thu hồi lời mời của ${t.email('khach')}`);
      await an.goto(`/a/${board}`);
      const tasks = an.frame('Ra mắt');
      await tasks.click({ css: '.tk-card', name: /Gọi khách/ });
      await tasks.see('Vắng ngày hạn', { css: '.tk-panel' });
      t.equal(await tasks.count('.tk-away:not(:empty)'), 1);
      await tasks.click(row('Bình'));
      const card = async () => (await t.tool('an', 'tasks_read', { id: board })).columns.flatMap((c) => c.cards).find((c) => c.title === 'Gọi khách');
      await an.until('the card is given all the same', async () => (await card()).assignees?.length === 1);

      await an.goto('/workload');
      await an.see('còn 32 giờ vì vắng', { css: 'table' });

      const text = await t.page('an', 'tai-lieu-trong', 'Việc tuần này');
      await t.tool('an', 'doc_write', { id: text, ops: [{ markdown: { text: '- [ ] Viết báo cáo', mode: 'replace' } }] });
      await t.share('an', text, 'binh');
      await an.goto(`/a/${text}`);
      const doc = an.frame('Việc tuần này');
      await doc.click({ css: '.dc-check .dc-text' });
      await doc.click({ css: '.dc-check .dc-task' });
      await doc.set('Người làm', 'Bình');
      await doc.set('Hạn', monday);
      await doc.see('Vắng ngày hạn', { css: '.dc-tkdlg' });
      await doc.click('Lưu');
      await doc.see('vắng', { css: '.dc-check .dc-task' });

      await an.goto(`/calendar/events/new?date=${monday}`);
      await an.set('Bắt đầu', `${monday}T09:00`);
      await an.set('Kết thúc', `${monday}T10:00`);
      const label = { css: 'label:has(input[name=people]) .text-clay-ink' };
      await an.see('Vắng buổi sáng', label);
      await an.gone('Ngày vắng chỉ được kiểm tra cho lần đầu.');
      await an.set({ css: 'select[name=repeat]' }, 'Hằng tuần');
      await an.see('Ngày vắng chỉ được kiểm tra cho lần đầu.', { css: 'form [role=status]' });
      await an.set('Bắt đầu', `${plus(monday, 1)}T09:00`);
      await an.set('Kết thúc', `${plus(monday, 1)}T10:00`);
      await an.hasNot(label);

      const khach = await t.open('khach', `/calendar?date=${monday}&kind=away`);
      await khach.see('Lịch', { css: 'main' });
      t.equal(await khach.eval(() => /vắng/i.test(document.documentElement.outerHTML)), false);
      await khach.goto(`/a/${board}`);
      await khach.frame('Ra mắt').click({ css: '.tk-card', name: /Gọi khách/ });
      await khach.frame('Ra mắt').see('Bình', { css: '.tk-panel' });
      t.equal(await khach.frame('Ra mắt').count('.tk-away:not(:empty)'), 0);
      t.equal(await khach.eval(async (id) => (await fetch(`/a/${id}/away`)).status, board), 404);
    },
  },
  {
    name: 'Time off: on a phone in the dark, an administrator corrects the days and the person is told once; a holiday counts for all',
    people: { an: 'An' },
    async run(t) {
      const from = day(40), to = day(42);
      const an = await t.open('an', '/time-off', { phone: true, dark: true, width: 390, height: 844 });
      await an.set('Từ ngày', to);
      await an.set('Đến hết ngày', from);
      await an.set({ css: 'select[name=part]' }, 'Buổi chiều');
      await an.click('Lưu');
      await an.see('ngày cuối không được trước ngày đầu', { css: '[role=alert]' });
      await an.value('Từ ngày', to);
      await an.set('Từ ngày', from);
      await an.set('Đến hết ngày', to);
      await an.click('Lưu');
      await an.see(`${vnDate(from)} – ${vnDate(to)}`);
      await an.see('Buổi chiều', { css: '#off-coming ~ ul' });
      t.equal(await fits(an), true);

      const admin = await t.open('admin', `/time-off?person=${t.account('an').id}`);
      await admin.see('nhật ký quản trị');
      await admin.click({ css: '#off-coming ~ ul a' });
      await admin.set('Đến hết ngày', from);
      await admin.click('Lưu');
      await admin.see(vnDate(from), { css: '#off-coming ~ ul' });
      await admin.gone(vnDate(to));
      await an.goto('/activity');
      await an.see('đã sửa ngày vắng của bạn');
      t.equal((await t.api('an', 'GET', '/notifications')).items.map((n) => n.kind), ['automation']);
      await an.click(/đã sửa ngày vắng của bạn/);
      await an.at(/time-off/);
      await an.see(vnDate(from));

      await admin.fill('Tên ngày nghỉ', 'Lễ thử');
      await admin.set({ css: '#holidays input[name=from]' }, '2090-05-01');
      await admin.click('Thêm ngày nghỉ của đội');
      await admin.see('Lễ thử', { css: '#holidays' });
      await an.goto('/calendar?date=2090-05-01');
      await an.see('Nghỉ: Lễ thử', cell('2090-05-01'));
      t.equal(await fits(an), true);
      await admin.click('Xoá Lễ thử');
      await admin.gone('Lễ thử');
    },
  },
];
