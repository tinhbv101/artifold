export default [
  {
    name: 'Quiz: an editor sets the key, a member takes it, and long text is marked by hand',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.page('an', 'bieu-mau-khao-sat', 'Bài kiểm tra'), quiz = `/a/${id}/quiz`;
      const { ids } = await t.tool('an', 'form_write', { id, ops: [
        { add_field: { type: 'choice', label: 'Thủ đô?', options: ['Huế', 'Hà Nội'] } }, { add_field: { type: 'longtext', label: 'Kể thêm' } }] });
      const { fields } = await t.tool('an', 'form_read', { id });
      await t.tool('an', 'form_write', { id, ops: fields.filter((f) => !ids.includes(f.id)).map((f) => ({ delete_field: f.id })) });
      await t.share('an', id, 'binh', 'viewer');
      const [choice, long] = ids;

      const an = await t.open('an', `/a/${id}`);
      await an.click('Thao tác khác');
      await an.click('Chấm điểm');
      await an.at(quiz);
      await an.click('Chấm điểm câu trả lời');
      await an.fill('Điểm đạt (%)', '100');
      await an.fill('Số lượt làm bài', '2');
      await an.fill({ css: `input[name="points_${choice}"]` }, '1');
      await an.fill({ css: `input[name="points_${long}"]` }, '2');
      await an.click('Lưu cách chấm');
      await an.see('hãy chọn đáp án đúng');
      await an.click('Hà Nội');
      await an.click('Lưu cách chấm');
      await an.see('Chấm tay: 0 bài đang chờ');

      const binh = await t.open('binh', `/a/${id}`);
      const paper = binh.frame('Bài kiểm tra');
      await paper.see('Bạn còn 2/2 lượt làm bài.');
      await paper.click('Hà Nội');
      await paper.fill(/^Kể thêm/, 'Bài làm của Bình');
      await paper.click('Gửi');
      await paper.see('Chờ chấm.');
      await t.api('binh', 'GET', `/pages/${id}/quiz`).then(() => { throw new Error('a viewer read the key'); }, (err) => { if (!/: 403 /.test(err.message)) throw err; });

      await an.reload();
      await an.click('Chấm tay: 1 bài đang chờ');
      await an.see('Bài làm của Bình');
      await an.fill({ css: `input[name="got_${long}"]` }, '2');
      await an.click('Lưu điểm');
      await an.see('Không có bài nào chờ chấm.');
      await binh.reload();
      await binh.frame('Bài kiểm tra').see('Kết quả: Đạt');
      await binh.frame('Bài kiểm tra').see('Bạn còn 1/2 lượt làm bài.');

      await an.goto(`/a/${id}`);
      const edit = an.frame('Bài kiểm tra');
      await edit.fill({ css: `[data-k="${choice}:opt1"]` }, 'Thành phố Hà Nội');
      await edit.click({ css: `[data-k="${choice}:opt0"]` });
      await an.until('the key did not follow', async () => (await t.tool('an', 'quiz_read', { id })).key.questions[0].right[0] === 'Thành phố Hà Nội');
      t.equal((await t.tool('an', 'quiz_read', { id })).key.stale, []);
    },
  },
];
