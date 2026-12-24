import { day, vnDate } from '../dates.mjs';

const doc = (id) => `/a/${id}`;

export default [
  {
    name: 'Whiteboard: draw a note and a shape, undo, and find the rest in a new tab',
    people: { an: 'An' },
    async run(t) {
      const id = await t.page('an', 'retro', 'Bảng vẽ');
      const an = await t.open('an', doc(id)), board = an.frame('Bảng vẽ');
      await board.click('Ghi chú');
      await an.clickAt(await board.spot(500, 440));
      await an.type('Ghi chú mới tinh');
      await an.press('Escape');
      await board.see('Ghi chú mới tinh');
      await board.click('Hình');
      await an.clickAt(await board.spot(800, 440));
      await an.press('Enter');
      await an.type('Khối thử');
      await an.press('Escape');
      await board.see('Khối thử');
      await board.click('Hoàn tác');
      await board.gone('Khối thử');
      const again = await t.open('an', doc(id)), copy = again.frame('Bảng vẽ');
      await copy.see('Ghi chú mới tinh');
      await copy.gone('Khối thử');
    },
  },
  {
    name: 'Sheet: typed cells, a formula, a chart and an XLSX download',
    people: { an: 'An' },
    async run(t) {
      const id = await t.page('an', 'ngan-sach', 'Doanh số');
      const an = await t.open('an', doc(id)), sheet = an.frame('Doanh số');
      await sheet.click('Thêm trang tính');
      const cell = async (at, options) => an.clickAt(await sheet.spot(48 + (at.charCodeAt(0) - 65) * 100 + 40, (await sheet.eval(() => document.querySelector('.sh-cells').getBoundingClientRect().top)) + at.slice(1) * 24 - 12), options);
      for (const [at, text] of [['A1', 'Tháng'], ['B1', 'Bán'], ['A2', 'Một'], ['B2', '12'], ['A3', 'Hai'], ['B3', '30'], ['B4', '=SUM(B2:B3)']]) {
        await cell(at);
        await an.type(`${text}\n`);
      }
      await sheet.see(/\b42\b/);
      await cell('A1');
      await cell('B3', { shift: true });
      await sheet.click('Chèn');
      await sheet.click('Thêm biểu đồ từ vùng chọn');
      await sheet.click('Thêm biểu đồ');
      await sheet.has({ css: 'svg .sx-bar' });
      await an.click('Tải về');
      const file = await an.download(() => an.click('Tải .xlsx'));
      t.equal(file.data.subarray(0, 2).toString(), 'PK');
    },
  },
  {
    name: 'Design: text is edited on the artboard and downloaded as HTML',
    people: { an: 'An' },
    async run(t) {
      const id = await t.page('an', 'landing-page', 'Trang giới thiệu');
      const an = await t.open('an', doc(id)), design = an.frame('Trang giới thiệu');
      await design.click('Mở lớn');
      await design.click('Sửa chữ (T)');
      const art = design.frame('Trang chủ');
      await art.until('text mode never starts', async () => {
        await art.hover('Xem giới thiệu');
        return art.count('[data-dz-tx]');
      });
      await art.click('Xem giới thiệu');
      await an.command('selectAll');
      await an.type('Xem thử ngay');
      await an.press('Enter');
      await art.see('Xem thử ngay');
      const file = await an.download(() => design.click('Tải artboard dạng .html'));
      t.equal(file.data.includes('Xem thử ngay'), true);
      const again = await t.open('an', doc(id));
      await again.frame('Trang giới thiệu').frame('Trang chủ').see('Xem thử ngay');
    },
  },
  {
    name: 'Document: typing makes blocks, is kept, and leaving at once warns',
    people: { an: 'An' },
    async run(t) {
      const id = await t.page('an', 'tai-lieu-trong', 'Ghi chép');
      const an = await t.open('an', doc(id)), d = an.frame('Ghi chép');
      await d.click({ css: '.dc-text' });
      await an.command('selectAll');
      await an.type('Kế hoạch tuần\nMục tiêu chính\n- Gọi khách hàng\nGửi báo giá\n');
      await d.see('Gọi khách hàng');
      await an.type('Hẹn lại');
      await an.reload();
      t.equal(an.dialogs.length, 1);
      await d.click({ css: '.dc-text' });
      await an.command('selectAll');
      await an.type('Kế hoạch tháng');
      const again = await t.open('an', doc(id)), copy = again.frame('Ghi chép');
      await copy.see('Kế hoạch tháng');
    },
  },
  {
    name: 'Task board: a card is added, given a due date and moved to done',
    people: { an: 'An' },
    async run(t) {
      const id = await t.page('an', 'bang-viec', 'Việc nhóm');
      const an = await t.open('an', doc(id)), board = an.frame('Việc nhóm');
      await board.click({ css: '.tk-add', name: '+ Thêm thẻ' });
      await an.type('Đặt phòng họp');
      await an.press('Enter');
      await an.press('Escape');
      await board.click({ css: '.tk-card', name: /Đặt phòng họp/ });
      await board.set('Hạn chót', day(3));
      await board.click('Đóng');
      await board.see(vnDate(day(3)));
      const from = await board.point({ css: '.tk-card:not(.tk-ghost)', name: /Đặt phòng họp/ }), to = await board.point({ css: '.tk-card', name: /Vẽ bản phác/ });
      await an.drag(from, to);
      await board.has({ css: '.tk-col:nth-child(2) .tk-card', name: /Đặt phòng họp/ });
      await board.click({ css: '.tk-card', name: /Đặt phòng họp/ });
      await board.set('Chuyển sang cột', 'Xong');
      await board.click('Đóng');
      await board.has({ css: '.tk-colfin .tk-card', name: /Đặt phòng họp/ });
      await an.reload();
      await board.has({ css: '.tk-colfin .tk-card', name: /Đặt phòng họp/ });
    },
  },
  {
    name: 'Form: answers from a member and a visitor land in the answer sheet',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.page('an', 'bieu-mau-khao-sat', 'Khảo sát');
      await t.share('an', id, 'binh', 'viewer');
      const an = await t.open('an', doc(id)), form = an.frame('Khảo sát');
      await form.click(/Nhận câu trả lời qua liên kết công khai/);
      const link = await t.publicLink('an', id);
      const answer = async (page, name, part) => {
        const paper = page.frame('Khảo sát');
        await paper.click('Gửi');
        await paper.see('Câu có dấu * là bắt buộc');
        await paper.fill(/^Họ và tên/, name);
        await paper.click(part);
        await paper.click('Gửi');
        await paper.see('Cảm ơn bạn! Câu trả lời đã được ghi nhận.');
      };
      await answer(await t.open('binh', doc(id)), 'Trần Bình', 'Kỹ thuật');
      await answer(await t.visitor(link), 'Khách lạ', 'Vận hành');
      await form.see('2 câu trả lời');
      await form.click('Mở bảng câu trả lời');
      await an.until('the answer sheet never opens', () => an.eval((from) => location.pathname !== from, doc(id)));
      const sheet = an.frame();
      await sheet.see('Trần Bình');
      await sheet.see('Khách lạ');
    },
  },
  {
    name: 'Database: a property, a row, a filter and a personal view kept after a reload',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.page('an', 'co-so-du-lieu', 'Dự án');
      await t.share('an', id, 'binh');
      const an = await t.open('an', doc(id)), db = an.frame('Dự án');
      await db.click('Thêm thuộc tính');
      await db.fill('Tên thuộc tính', 'Khách hàng');
      await db.click('Thêm');
      await db.has('Sửa thuộc tính Khách hàng');
      await db.click('+ Dòng mới');
      await db.fill('Tên dòng', 'Ký hợp đồng');
      await db.click('Đóng');
      await db.see('Ký hợp đồng');
      await db.click('Thêm chế độ xem');
      await db.fill('Tên chế độ xem', 'Chỉ hợp đồng');
      await db.click('Chỉ mình tôi thấy');
      await db.click('Tạo');
      await db.click(/^Bộ lọc, sắp xếp/);
      await db.fill('Giá trị lọc', 'hợp đồng');
      await db.click('Thêm lọc');
      await db.gone('Thiết kế trang chủ', { css: '.db-main-area' });
      await db.see('Ký hợp đồng', { css: '.db-main-area' });
      await an.reload();
      await db.click(/^Chỉ hợp đồng/);
      await db.see('Ký hợp đồng', { css: '.db-main-area' });
      await db.gone('Thiết kế trang chủ', { css: '.db-main-area' });
      const binh = await t.open('binh', doc(id)), his = binh.frame('Dự án');
      await his.see('Thiết kế trang chủ');
      await his.see('Ký hợp đồng');
      await his.gone('Chỉ hợp đồng');
    },
  },
  {
    name: 'Dashboard: a card is bound to a sheet and follows its numbers live',
    people: { an: 'An' },
    async run(t) {
      const sheet = await t.page('an', 'ngan-sach', 'Nguồn số liệu');
      await t.tool('an', 'sheet_write', { id: sheet, ops: [{ add_tab: 'Bán' }, { tab: 'Bán', set: 'A1', inputs: [['Tháng', 'Bán'], ['Một', 1200], ['Hai', 300]] }] });
      const id = await t.page('an', 'bang-dieu-khien', 'Tổng quan');
      const an = await t.open('an', doc(id)), dash = an.frame('Tổng quan');
      await dash.click('Sửa thẻ Tổng doanh thu');
      await dash.click('Tìm trang nguồn');
      await an.type('Nguồn số');
      await dash.click(/^Nguồn số liệu/);
      await dash.fill('Vùng (A1:C10 hoặc Trang!A1:C10)', 'Bán!B2:B3');
      await dash.click('Lưu');
      await dash.see('1.500');
      await t.tool('an', 'sheet_write', { id: sheet, ops: [{ tab: 'Bán', set: 'B3', input: 800 }] });
      await dash.see('2.000');
    },
  },
];
