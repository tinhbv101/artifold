import { day } from '../dates.mjs';
import { pdf } from '../pdf.mjs';

const soon = () => new Date(Date.now() + 1500).toISOString();
const open = async (t, who) => (await t.api(who, 'GET', '/reminders')).items;

const threads = {
  doc: async (t, id) => (await t.tool('an', 'doc_write', { id, ops: [{ comment: { block: (await t.tool('an', 'doc_read', { id })).blocks[0].id, text: 'xem đoạn này' } }] })).ids.at(-1),
  tasks: async (t, id) => {
    const board = await t.tool('an', 'tasks_read', { id });
    const [card] = (await t.tool('an', 'tasks_write', { id, ops: [{ add_card: { column: board.columns[0].id, title: 'Thẻ mới' } }] })).ids;
    return (await t.tool('an', 'tasks_write', { id, ops: [{ comment: { card, text: 'xem thẻ này' } }] })).ids.at(-1);
  },
  db: async (t, id) => {
    const [row] = (await t.tool('an', 'db_write', { id, ops: [{ add_row: { title: 'Dòng mới' } }] })).ids;
    return (await t.tool('an', 'db_write', { id, ops: [{ comment: { row, text: 'xem dòng này' } }] })).ids.at(-1);
  },
  design: async (t, id) => {
    const { artboards: [first] } = await t.tool('an', 'design_read', { id });
    return (await t.tool('an', 'design_write', { id, ops: [{ comment: { artboard: first.id, x: 0.5, y: 0.5, text: 'xem hình này' } }] })).ids.at(-1);
  },
  board: async (t, id) => {
    await t.tool('an', 'board_write', { id, ops: [{ op: 'set', coll: 'comments', id: 'c1', data: { x: 40, y: 40, text: 'xem bảng này' } }] });
    return 'c1';
  },
};

export default [
  {
    name: 'Remind me: a private reminder is set, changed, arrives once and opens the page',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.html('an', 'Kế hoạch quý', '<h1>Kế hoạch</h1>');
      await t.share('an', id, 'binh', 'viewer');
      const binh = await t.open('binh', `/a/${id}`);
      await binh.click('Thao tác khác');
      await binh.click('Nhắc tôi');
      await binh.see('Nhắc khi nào?');
      await binh.click(/^Sáng mai/);
      await binh.fill('Ghi chú (không bắt buộc)', 'hỏi lại An');
      await binh.click('Lưu');
      await binh.see('Sẽ nhắc bạn lúc');
      const [made] = await open(t, 'binh'), at = new Date(made.at);
      t.equal([at.getHours(), at.getMinutes(), at > new Date(), made.page_id, made.note], [9, 0, true, id, 'hỏi lại An']);

      await binh.goto('/activity#reminders');
      await binh.at(/^\/my-work\?kind=reminder/);
      await binh.see('hỏi lại An', { css: '#work' });
      await binh.click('Sửa lời nhắc về Kế hoạch quý');
      await binh.fill('Ghi chú (không bắt buộc)', 'hỏi An về ngân sách');
      await binh.click('Lưu');
      await binh.see('hỏi An về ngân sách', { css: '#work' });
      t.equal((await open(t, 'binh')).map((r) => [r.at, r.note]), [[made.at, 'hỏi An về ngân sách']]);

      await t.api('binh', 'PATCH', `/reminders/${made.id}`, { at: soon() });
      await binh.until('the reminder never arrives', async () => {
        await binh.goto('/activity');
        return (await binh.text('main')).includes('Lời nhắc của bạn: Kế hoạch quý');
      }, 25000);
      await binh.see('hỏi An về ngân sách');
      await binh.click(/^.*Lời nhắc của bạn: Kế hoạch quý/);
      await binh.at(`/a/${id}`);

      const an = await t.open('an', '/activity');
      await an.gone('ngân sách');
      await an.gone('Lời nhắc của bạn');
    },
  },
  {
    name: 'Remind me: after access ends only the own note is left',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.html('an', 'Bảng lương kín', '<p>x</p>');
      await t.share('an', id, 'binh', 'viewer');
      await t.api('binh', 'POST', `/pages/${id}/reminders`, { at: new Date(Date.now() + 3600000).toISOString(), note: 'đọc lại mục 2' });
      await t.api('an', 'DELETE', `/pages/${id}/shares/${t.email('binh')}`);
      const binh = await t.open('binh', '/my-work');
      await binh.see('đọc lại mục 2', { css: '#work' });
      await binh.see('Trang không còn mở được');
      await binh.gone('Bảng lương kín');
      await binh.click(/^Xoá lời nhắc/);
      await binh.hasNot({ css: '#work [data-remind]' });
      t.equal(await open(t, 'binh'), []);
    },
  },
  {
    name: 'Remind me: a reader sets one on a comment thread of every live page',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      for (const [kind, comment] of Object.entries(threads)) {
        const id = kind === 'doc' ? await t.page('an', 'bien-ban-hop', `Trang ${kind}`) : await t.blank('an', kind, `Trang ${kind}`);
        const thread = await comment(t, id);
        await t.share('an', id, 'binh', 'viewer');
        const binh = await t.open('binh', `/a/${id}#thread=${thread}`);
        await binh.frame(`Trang ${kind}`).click('Nhắc tôi');
        await binh.see('Nhắc khi nào?');
        await binh.click('Lưu');
        await binh.see('Sẽ nhắc bạn lúc');
        t.equal((await open(t, 'binh')).filter((r) => r.page_id === id).map((r) => r.ref), ['t' + thread]);
        await binh.close();
      }
    },
  },
  {
    name: 'Remind me: on a phone in the dark, for one comment, with a chosen day',
    people: { an: 'An' },
    async run(t) {
      const id = await t.html('an', 'Việc nhà', '<p>x</p>');
      const { id: comment } = await t.api('an', 'POST', `/pages/${id}/comments`, { body: 'mua thêm giấy' });
      const an = await t.open('an', `/a/${id}#comments`, { phone: true, dark: true, width: 390, height: 844 });
      await an.click({ css: `[data-ref="c${comment}"]` });
      await an.click('Chọn ngày và giờ');
      await an.set({ css: '#remind input[name=local]' }, `${day(30)}T07:30`);
      await an.click('Lưu');
      await an.see('Sẽ nhắc bạn lúc');
      const [r] = await open(t, 'an');
      t.equal([r.ref, new Date(r.at).getHours(), new Date(r.at).getMinutes()], [`c${comment}`, 7, 30]);
      await an.goto('/my-work');
      await an.has({ css: '#work li time' });
      t.equal(await an.eval(() => document.documentElement.scrollWidth <= innerWidth), true);
    },
  },
  {
    name: 'Remind me: on an attachment, and on a locked page',
    people: { an: 'An' },
    async run(t) {
      const id = await t.html('an', 'Hợp đồng', '<p>x</p>');
      const an = await t.open('an', `/a/${id}`);
      await an.upload({ css: '#attachments input[type=file]' }, [t.file('hop-dong.pdf', pdf('Hop dong mau'))]);
      await an.click({ css: '[data-details-toggle]' });
      await an.click('Tải lên');
      await an.click('Xem hop-dong.pdf');
      await an.click('Nhắc tôi');
      await an.click('Lưu');
      await an.see('Sẽ nhắc bạn lúc');
      await an.goto('/my-work');
      await an.click({ css: '#work li a' });
      await an.at(/\/attachments\/\d+/);
      await t.api('an', 'PUT', `/pages/${id}/lock`);
      await an.goto(`/a/${id}`);
      await an.see('Đã chốt');
      await an.click('Thao tác khác');
      await an.click('Nhắc tôi');
      await an.click('Lưu');
      await an.see('Sẽ nhắc bạn lúc');
      t.equal((await open(t, 'an')).map((r) => /^f\d+$/.test(r.ref ?? '')).sort(), [false, true]);
    },
  },
];
