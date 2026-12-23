export default [
  {
    name: 'Form approvals: the right people decide and the sender sees the result',
    people: { an: 'An', binh: 'Bình', chi: 'Chi', dung: 'Dung', em: 'Em' },
    async run(t) {
      const id = await t.page('an', 'bieu-mau-khao-sat', 'Đề nghị mua'), steps = `/a/${id}/approvals`;
      for (const who of ['binh', 'chi', 'dung', 'em']) await t.share('an', id, who, 'viewer');
      const an = await t.open('an', `/a/${id}`);
      await an.click('Thao tác khác');
      await an.click('Các bước duyệt');
      await an.at(steps);
      const step = async (n, name, who) => {
        await an.fill({ css: `input[name=name_${n}]` }, name);
        await an.click({ css: `input[name=approver_${n}][value="${t.account(who).id}"]` });
        await an.click('Lưu các bước');
        await an.until(`step ${n} is not saved`, () => an.eval((q) => Boolean(document.querySelector(q)), `input[name=saved_${n}]`));
      };
      await step(1, 'Trưởng nhóm', 'chi');
      await step(2, 'Kế toán', 'dung');

      const binh = await t.open('binh', `/a/${id}`);
      const send = async (name) => {
        await binh.goto(`/a/${id}`);
        const paper = binh.frame('Đề nghị mua');
        await paper.fill(/^Họ và tên/, name);
        await paper.click('Kỹ thuật');
        await paper.click('Gửi');
        await paper.see('Câu trả lời đang chờ duyệt.');
      };
      const open = async (page) => {
        await page.goto('/approvals');
        await page.click({ css: 'a.sheet-row', name: /Đề nghị mua/, nth: 0 });
        await page.at(/^\/approvals\/\d+$/);
        return page.eval(() => location.pathname);
      };
      const decide = async (page, choice, note) => {
        await page.fill('Ghi chú (không bắt buộc)', note);
        await page.click(choice);
        await page.see(note, { css: 'ol' });
      };

      await send('Máy in');
      const request = await open(binh);
      await binh.see('Đang chờ duyệt');
      await binh.see('Máy in', { css: 'dl' });
      t.equal(await binh.count('form[action$="/decide"]'), 0);

      const em = await t.open('em', '/approvals');
      await em.see('Không có yêu cầu nào chờ bạn duyệt.');
      await em.goto(request);
      await em.gone('Máy in');
      for (const who of ['em', 'dung', 'binh']) {
        await t.api(who, 'POST', `${request}/decide`, { step: 1, decision: 'approved', note: '' }).then(
          () => { throw new Error(`${who} decided step 1`); },
          (err) => { if (!/: 40[34] /.test(err.message)) throw err; });
      }
      t.equal((await t.api('chi', 'GET', request)).status, 'running');

      const chi = await t.open('chi', '/');
      await chi.click('1 yêu cầu chờ bạn duyệt');
      t.equal(await open(chi), request);
      await decide(chi, 'Duyệt yêu cầu', 'Đúng ngân sách nhóm');
      t.equal(await chi.count('form[action$="/decide"]'), 0);
      const dung = await t.open('dung');
      t.equal(await open(dung), request);
      await decide(dung, 'Duyệt yêu cầu', 'Đã giữ tiền');
      await binh.reload();
      await binh.see('Đã duyệt', { css: '.badge' });
      await binh.see('Đúng ngân sách nhóm');
      await binh.see('Đã giữ tiền');

      await send('Ghế mới');
      const refused = await open(chi);
      t.equal(refused === request, false);
      await decide(chi, 'Từ chối', 'Để quý sau');
      await binh.goto('/approvals');
      await binh.see('Bị từ chối', { css: '[aria-labelledby=approvals-mine]' });
      await binh.goto(refused);
      await binh.see('Để quý sau');
      await dung.goto('/approvals');
      await dung.see('Không có yêu cầu nào chờ bạn duyệt.');
    },
  },
];
