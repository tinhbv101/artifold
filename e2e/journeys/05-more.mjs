import { day, vnDate } from '../dates.mjs';
import { pdf } from '../pdf.mjs';
import { png } from '../png.mjs';

const PNG = png(300, 200);

async function addKey(t, page) {
  const within = '#ai-keys li:last-child';
  await page.fill({ within, name: 'Khoá API' }, 'khoa-thu-nghiem');
  await page.fill({ within, name: 'Mô hình mặc định' }, 'gia-lap');
  await page.fill({ within, name: /^Địa chỉ máy chủ/ }, t.ai.url);
  await page.click({ within, name: 'Lưu' });
  await page.has({ within, name: 'Xoá khoá' });
}

export default [
  {
    name: 'History brings back a page as it was before a mistake',
    people: { an: 'An' },
    async run(t) {
      const id = await t.page('an', 'ngan-sach', 'Ngân sách');
      const an = await t.open('an', `/a/${id}`), sheet = an.frame('Ngân sách');
      await sheet.see('Lương nhân viên');
      await t.tool('an', 'sheet_write', { id, ops: [{ clear: 'A1:C12' }] });
      await sheet.gone('Lương nhân viên');
      await an.click('Lịch sử bản lưu');
      await an.click('Xem trước');
      await an.frame('Xem trước bản lưu').see('Lương nhân viên');
      await an.click('Khôi phục');
      t.equal(an.dialogs.length, 1);
      await an.click('Đóng');
      await sheet.see('Lương nhân viên');
    },
  },
  {
    name: 'A private draft stays hidden and asks which side to keep on a conflict',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.page('an', 'tai-lieu-trong', 'Chính sách');
      await t.share('an', id, 'binh');
      const an = await t.open('an', `/a/${id}`), binh = await t.open('binh', `/a/${id}`);
      const hers = an.frame('Chính sách'), his = binh.frame('Chính sách');
      await hers.click(/^Sửa trong bản nháp riêng/);
      await hers.see('Chỉ bạn thấy bản này');
      await hers.click({ css: '.dc-text' });
      await an.command('selectAll');
      await an.type('Bản của An');
      await his.click({ css: '.dc-text' });
      await binh.command('selectAll');
      await binh.type('Bản của Bình');
      const other = await t.open('an', `/a/${id}`), common = other.frame('Chính sách');
      await common.see('Bản của Bình');
      await common.gone('Bản của An');
      await hers.click(/^Đưa các thay đổi/);
      await hers.see('Có 1 khối bị sửa ở cả hai nơi');
      await hers.see('Bản của Bình', { css: '.dc-cfdlg' });
      await hers.click('Giữ bản nháp của bạn');
      await hers.click({ css: '.dc-cfdlg button', name: 'Xuất bản' });
      await hers.see('Đã xuất bản bản nháp');
      await his.click({ css: '.dc-text', nth: 1 });
      await his.see('Bản của An');
      await his.gone('Bản của Bình');
    },
  },
  {
    name: 'A PDF and a picture are attached and regions of them discussed',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.html('an', 'Hợp đồng', '<p>Xem tệp đính kèm</p>');
      await t.share('an', id, 'binh', 'viewer');
      const an = await t.open('an', `/a/${id}`);
      await an.upload({ css: '#attachments input[type=file]' }, [t.file('hop-dong.pdf', pdf('Hop dong mau'))]);
      await an.click({ css: '[data-details-toggle]' });
      await an.click('Tải lên');
      await an.click('Xem hop-dong.pdf');
      const viewer = an.frame('hop-dong.pdf');
      await viewer.see('Trang 1 / 1');
      await viewer.until('the PDF page stays blank', () => viewer.eval(() => {
        const c = document.querySelector('canvas'), { data } = c.getContext('2d').getImageData(0, 0, c.width, c.height);
        return data.some((v, i) => i % 4 < 3 && v < 120 && data[i | 3] === 255);
      }));
      await viewer.click('Ghim bình luận');
      await an.drag(await viewer.spot(260, 200), await viewer.spot(460, 300));
      await an.type(`Sửa điều này nhé @binh.${t.slug}`);
      await viewer.click({ css: '.av-pop button', name: 'Gửi' });
      await viewer.see('Sửa điều này nhé', { css: '.av-panel' });
      await viewer.has('Bình luận của An');
      const binh = await t.open('binh', '/activity');
      await binh.seeAfterReload('An nhắc bạn trong');
      await binh.click(/An nhắc bạn trong/);
      const his = binh.frame('hop-dong.pdf');
      await his.see('Sửa điều này nhé');
      await his.fill('Trả lời', 'Đã sửa');
      await his.click({ css: '.av-thread button', name: 'Gửi' });
      await his.see('Đã sửa', { css: '.av-thread' });
      await an.goto(`/a/${id}`);
      await an.upload({ css: '#attachments input[type=file]' }, [t.file('anh.png', PNG)]);
      await an.click('Tải lên');
      await an.click('Xem anh.png');
      const photo = an.frame('anh.png');
      await photo.until('the picture never shows', () => photo.eval(() => document.querySelector('img.av-canvas')?.naturalWidth === 300));
      await photo.click('Ghim bình luận');
      const { x, y } = await photo.box({ css: 'img.av-canvas' });
      await an.drag([x + 40, y + 40], [x + 200, y + 140]);
      await an.type('Cắt bớt chỗ này');
      await photo.click({ css: '.av-pop button', name: 'Gửi' });
      await photo.see('Cắt bớt chỗ này', { css: '.av-panel' });
    },
  },
  {
    name: 'Timeline: a bar is dragged, undone and moved with the keyboard',
    people: { an: 'An' },
    async run(t) {
      const id = await t.page('an', 'bang-viec', 'Ra mắt');
      const column = (await t.tool('an', 'tasks_read', { id })).columns[0].id;
      await t.tool('an', 'tasks_write', { id, ops: [
        { add_card: { column, title: 'Thiết kế', start: day(1), due: day(4) } },
        { add_card: { column, title: 'Lập trình', start: day(5), due: day(8), deps: ['Thiết kế'] } },
      ] });
      const an = await t.open('an', `/a/${id}`), board = an.frame('Ra mắt');
      await board.click('Dòng thời gian');
      await board.counts('.tl-link', 1);
      const bar = (from, to) => ({ css: '.tl-item', name: `Lập trình, ${vnDate(day(from))} → ${vnDate(day(to))}` });
      const [x, y] = await board.point(bar(5, 8));
      await an.drag([x, y], [x + 24, y]);
      await board.has(bar(7, 10));
      const edge = await board.box(bar(7, 10));
      await an.drag([edge.x + edge.w - 2, y], [edge.x + edge.w + 10, y]);
      await board.has(bar(7, 11));
      const again = await t.open('an', `/a/${id}`), copy = again.frame('Ra mắt');
      await copy.click('Dòng thời gian');
      await copy.has(bar(7, 11));
      await an.press('Control+z');
      await board.has(bar(7, 10));
      await an.press('ArrowRight');
      await board.has(bar(8, 11));
      await an.press('ArrowRight');
      await board.has(bar(9, 12));
      await copy.has(bar(9, 12));
    },
  },
  {
    name: 'AI: a key is added, a page is summarised, a diagram drawn, text rewritten and a formula made',
    people: { an: 'An' },
    async run(t) {
      const an = await t.open('an', '/settings/ai');
      await addKey(t, an);
      await an.click(/^Kiểm tra khoá/);
      const board = await t.page('an', 'retro', 'Quy trình đơn hàng');
      await an.goto(`/a/${board}`);
      await an.click('Tóm tắt AI');
      await an.see('Ý chính thứ hai', { css: '#ai-panel' });
      await an.click({ css: '[data-ai-close]' });
      const b = an.frame('Quy trình đơn hàng');
      await b.click({ css: '.wb-tools button', name: 'Vẽ bằng AI' });
      await b.fill(/^Mô tả sơ đồ, ví dụ/, 'Các bước xử lý đơn hàng');
      await b.click('Vẽ sơ đồ bằng AI từ mô tả');
      await an.see('Các bước xử lý đơn hàng', { css: '#ai-ask' });
      await an.click({ css: '#ai-ask button', name: 'Gửi' });
      for (const step of ['Nhận đơn', 'Kiểm tra', 'Giao hàng']) await b.see(step);
      const text = await t.page('an', 'tai-lieu-trong', 'Nháp thư');
      await an.goto(`/a/${text}`);
      const d = an.frame('Nháp thư');
      await d.click({ css: '.dc-text', nth: 1 });
      await d.click('Trợ lý AI cho các khối đã chọn');
      await d.click('Viết lại');
      await an.click({ css: '#ai-ask button', name: 'Gửi' });
      await d.see('Câu này đã được trợ lý viết lại.');
      await d.click('Áp dụng gợi ý của AI');
      await d.see('Câu này đã được trợ lý viết lại.', { css: '.dc-text' });
      const table = await t.page('an', 'ngan-sach', 'Chi phí');
      await an.goto(`/a/${table}`);
      const s = an.frame('Chi phí');
      await s.click('Thêm trang tính');
      await s.click('Chèn');
      await s.click('Tạo công thức bằng AI từ mô tả');
      await s.fill('Mô tả công thức cần tính', 'Tổng cột B');
      await s.click('Tạo công thức');
      await an.click({ css: '#ai-ask button', name: 'Gửi' });
      await s.see('Đã chèn =SUM(B2:B4)');
      t.equal(t.ai.seen.every((r) => r.auth === 'Bearer khoa-thu-nghiem'), true);
    },
  },
  {
    name: 'AI: search by meaning and Ask answer from the pages with sources',
    people: { an: 'An' },
    async run(t) {
      await t.html('an', 'Chính sách nghỉ phép', '<p>Nhân viên được nghỉ mười hai ngày mỗi năm.</p>');
      await t.html('an', 'Thực đơn', '<p>Phở, bún chả, cơm tấm.</p>');
      const an = await t.open('an', '/settings/ai');
      await addKey(t, an);
      await an.fill(/^Mô hình nhúng/, 'nhung-gia-lap');
      await an.click('Bật và lập chỉ mục');
      await an.see(/Đã lập chỉ mục 2\/2 trang/, { ms: 20000 });
      await an.press('Control+k');
      await an.click('Hỏi');
      await an.fill('Câu hỏi', 'nhân viên được nghỉ mấy ngày mỗi năm');
      await an.click({ css: '#ask-send' });
      await an.see('Trợ lý giả trả lời từ các trang của bạn.', { css: '#ask-answer' });
      await an.click({ css: '#ask-sources a', name: /Chính sách nghỉ phép/ });
      await an.see('Chính sách nghỉ phép', { css: 'h1' });
    },
  },
  {
    name: 'The tour shows once and help finds an article without accents',
    people: { an: { name: 'An', fresh: true } },
    async run(t) {
      const an = await t.open('an', '/');
      await an.see('Hướng dẫn nhanh');
      await an.click('Tiếp');
      await an.see('Tạo trang đầu tiên');
      await an.click('Bỏ qua');
      await an.gone('Hướng dẫn nhanh');
      await an.reload();
      await an.see('Trang của bạn');
      await an.gone('Hướng dẫn nhanh');
      const id = await t.page('an', 'retro', 'Bảng');
      await an.goto(`/a/${id}`);
      await an.see('Vẽ lên bảng');
      for (const label of ['Hình', 'Ghi chú', 'Chữ', 'Mũi tên']) await an.frame('Bảng').has(label);
      await an.goto('/help');
      await an.fill('Tìm trong trợ giúp', 'thung rac');
      await an.press('Enter');
      await an.click({ css: 'main a', name: /^Ghim, đổi tên và thùng rác/ });
      await an.at('/help/trash');
      await an.see('Khôi phục');
    },
  },
];
