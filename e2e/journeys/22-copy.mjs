const TITLE = 'Việc quý ba';
const day = (n) => new Date(Date.now() + n * 864e5).toISOString().slice(0, 10);
const fits = (at) => at.eval(() => document.documentElement.scrollWidth <= innerWidth);

export default [
  {
    name: 'Copying a task board from the page menu: the dialog says what stays, the copy is private and tells nobody',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.page('an', 'bang-viec', TITLE);
      await t.share('an', id, 'binh', 'viewer');
      const { columns } = await t.tool('an', 'tasks_read', { id });
      await t.tool('an', 'tasks_write', { id, ops: [{ add_card: { column: columns[0].id ?? columns[0].title, title: 'Soạn hợp đồng', assignees: [t.email('binh'), t.email('an')], due: day(9) } }] });

      const an = await t.open('an', `/a/${id}`), binh = await t.open('binh', `/a/${id}`);
      await binh.frame(TITLE).see('Soạn hợp đồng');
      await binh.click('Thao tác khác');
      await binh.click('Tạo bản sao');
      await binh.value('Tên bản sao', `Bản sao của ${TITLE}`);
      await binh.see('Tên người được giao');
      await binh.click('Giữ tên tôi ở những việc đang giao cho tôi');
      await binh.fill('Tên bản sao', 'Việc quý tư');
      await binh.click({ css: 'dialog[open] .btn-primary' });
      await binh.frame('Việc quý tư').see('Soạn hợp đồng');
      const copy = (await binh.eval(() => location.pathname)).slice(3);
      t.equal(copy === id, false);

      const { columns: copied } = await t.tool('binh', 'tasks_read', { id: copy });
      const card = JSON.stringify(copied);
      t.equal([card.includes(t.email('binh')), card.includes(t.email('an')), card.includes(day(9))], [true, false, true]);
      const res = await an.eval((p) => fetch(p).then((r) => r.status), `/a/${copy}`);
      t.equal(res, 404);
      await an.goto('/activity');
      await an.gone('Việc quý tư');
    },
  },
  {
    name: 'Copying from the page list by keyboard and on a dark phone',
    people: { an: 'An' },
    async run(t) {
      const other = await t.html('an', 'Trang khác', '<p>khác</p>'), id = await t.html('an', 'Bảng giá', '<p>giá tháng này</p>');
      const an = await t.open('an', '/');
      await an.eval(() => document.querySelector('[aria-label="Tạo bản sao của Trang khác"]').focus());
      await an.press('Enter');
      await an.value('Tên bản sao', 'Bản sao của Trang khác');
      await an.press('Escape');
      await an.until('the dialog stays open', () => an.eval(() => !document.querySelector('dialog[open]')));
      const left = await an.eval((to) => new Promise((done) => {
        document.addEventListener('htmx:beforeSend', () => done(document.querySelectorAll('#copy-body form').length), { once: true });
        document.querySelector(`button[hx-get="/a/${to}/copy"]`).click();
      }), id);
      t.equal(left, 0);
      await an.value('Tên bản sao', 'Bản sao của Bảng giá');
      t.equal(await an.eval(() => document.querySelector('#copy-body form').getAttribute('action')), `/a/${id}/copy`);
      t.equal(other === id, false);
      await an.eval(() => {
        const form = document.querySelector('#copy-body form');
        document.addEventListener('submit', (e) => { sessionStorage.sent = `${sessionStorage.sent ?? ''}${e.defaultPrevented ? 'held ' : 'sent '}`; });
        form.requestSubmit();
        form.requestSubmit();
      });
      await an.at(/\/a\//);
      t.equal(await an.eval(() => sessionStorage.sent), 'sent held ');
      await an.frame('Bản sao của Bảng giá').see('giá tháng này');
      await an.goto('/');
      t.equal(await an.eval(() => document.querySelectorAll('.card-title[title="Bản sao của Bảng giá"]').length), 1);

      const phone = await t.open('an', '/', { phone: true, dark: true, width: 390, height: 844 });
      await phone.click({ css: `button[hx-get="/a/${id}/copy"]` });
      await phone.has({ css: 'dialog[open] input[name=title]' });
      t.equal(await fits(phone), true);
    },
  },
];
