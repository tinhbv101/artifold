const PDF = '%PDF-1.7\nhồ sơ của Bình\n%%EOF';

const setUp = async (t, title, settings = {}) => {
  const id = await t.page('an', 'bieu-mau-khao-sat', title);
  const { fields } = await t.tool('an', 'form_read', { id });
  const { ids: [ask] } = await t.tool('an', 'form_write', { id, ops: [
    ...fields.map((f) => ({ delete_field: f.id })),
    { settings },
    { add_field: { type: 'choice', label: 'Có hồ sơ không?', options: ['Có', 'Không'], required: true } },
  ] });
  await t.tool('an', 'form_write', { id, ops: [
    { add_field: { type: 'text', label: 'Tên hồ sơ', required: true, show: { if: [{ q: ask, op: 'is', v: 'Có' }] } } },
    { add_field: { type: 'heading', label: 'Phần tệp', page: true } },
    { add_field: { type: 'file', label: 'Tệp hồ sơ', required: true, kinds: ['pdf'], show: { if: [{ q: ask, op: 'is', v: 'Có' }] } } },
    { add_field: { type: 'heading', label: 'Phần cuối', page: true } },
    { add_field: { type: 'text', label: 'Ghi chú thêm' } },
  ] });
  return id;
};

const sentFile = { css: 'a[href^="/form-files/"]' };

export default [
  {
    name: 'Form: conditions, pages with browser back, and a file only readers of the answers open',
    people: { an: 'An', binh: 'Bình', chi: 'Chi' },
    async run(t) {
      const id = await setUp(t, 'Nộp hồ sơ');
      await t.share('an', id, 'binh', 'viewer');
      const binh = await t.open('binh', `/a/${id}`, { width: 390, height: 800 });
      const paper = binh.frame('Nộp hồ sơ');
      await paper.gone('Tên hồ sơ');
      await paper.click('Không');
      await paper.see('Trang 1 / 2');
      await paper.click('Có');
      await paper.see('Trang 1 / 3');
      await paper.click('Tiếp tục');
      await paper.see('Câu này bắt buộc');
      await paper.fill(/^Tên hồ sơ/, 'Bằng lái');
      await paper.click('Tiếp tục');
      await paper.see('Trang 2 / 3');
      t.equal(await paper.eval(() => document.activeElement.textContent), 'Phần tệp');
      await binh.eval(() => history.back());
      await paper.see('Trang 1 / 3');
      await paper.value(/^Tên hồ sơ/, 'Bằng lái');
      await paper.click('Tiếp tục');
      await paper.upload({ css: 'input[type=file]' }, [t.file('sai.txt', 'không phải PDF')]);
      await paper.see('câu hỏi này không nhận loại tệp đó');
      await paper.click('Bỏ tệp sai.txt');
      await paper.upload({ css: 'input[type=file]' }, [t.file('ho-so.pdf', PDF)]);
      await paper.see('Đã tải lên');
      await paper.click('Tiếp tục');
      await paper.fill('Ghi chú thêm', 'xong');
      await paper.click('Gửi');
      await paper.see('Đã gửi');

      const list = `/a/${id}/form-files`;
      const an = await t.open('an', `/a/${id}`);
      await an.click('Thao tác khác');
      await an.click('Tệp của câu trả lời');
      await an.at(list);
      await an.see('ho-so.pdf');
      const href = await an.eval((q) => document.querySelector(q).getAttribute('href'), sentFile.css);
      const got = await an.download(() => an.click(sentFile));
      t.equal(got.name, 'ho-so.pdf');

      const chi = await t.open('chi', '/');
      for (const page of [binh, chi]) {
        await page.goto(list);
        await page.gone('ho-so.pdf');
        t.equal(await page.eval(async (path) => (await fetch(path, { redirect: 'manual' })).status, href), 404);
      }
    },
  },
  {
    name: 'Form: visitors send files only after the owner allows it',
    people: { an: 'An' },
    async run(t) {
      const id = await setUp(t, 'Hồ sơ khách', { public: true });
      const link = await t.publicLink('an', id);
      const first = await t.visitor(link);
      const paper = first.frame('Hồ sơ khách');
      await paper.click('Có');
      await paper.see('Trang 1 / 2');

      const an = await t.open('an', `/a/${id}`);
      await an.frame('Hồ sơ khách').click('Nhận tệp từ khách qua liên kết công khai');
      await paper.see('Trang 1 / 3');
      await paper.fill(/^Tên hồ sơ/, 'Hộ chiếu');
      await paper.click('Tiếp tục');
      await paper.upload({ css: 'input[type=file]' }, [t.file('ho-chieu.pdf', PDF)]);
      await paper.see('Đã tải lên');
      await paper.click('Tiếp tục');
      await paper.click('Gửi');
      await paper.see('Đã gửi');
      await an.goto(`/a/${id}/form-files`);
      await an.see('ho-chieu.pdf');
      await an.see('Khách');
    },
  },
];
