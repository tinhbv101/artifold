const fits = (page) => page.eval(() => document.documentElement.scrollWidth <= innerWidth);
const bar = { css: '#path-bar' };
const steps = { css: 'ol[aria-label="Các bước"]' };
const shown = (page, css) => page.eval((q) => Boolean(document.querySelector(q)?.getClientRects().length), css);

export default [
  {
    name: 'Reading path: a new colleague reads along on a phone, without learning the name of a page they cannot open',
    people: { an: 'An', binh: 'Bình', chi: 'Chi', khach: { name: 'Khách Ngoài', guest: true } },
    async run(t) {
      const talk = await t.page('an', 'tai-lieu-trong', 'Nội quy'), shut = await t.page('an', 'tai-lieu-trong', 'Lương kín'), last = await t.page('an', 'tai-lieu-trong', 'Cách làm việc');
      await t.tool('an', 'doc_write', { id: talk, ops: [{ markdown: { text: '# Một\n\nchữ một\n\n# Hai\n\nchữ hai', mode: 'replace' } }] });
      for (const id of [talk, last]) await t.share('an', id, 'binh', 'viewer');

      const an = await t.open('an', '/paths');
      await an.click({ css: 'main a', name: 'Tạo lộ trình' });
      await an.fill({ css: 'input[name=title]' }, 'Người <b>mới</b>');
      for (const id of [shut, last, talk]) {
        await an.fill({ css: 'input[name=add_link]' }, `/a/${id}`);
        await an.click('Thêm bước');
        await an.until('the step is in the list', () => an.eval((v) => Boolean(document.querySelector(`input[name=step][value="p:${v}"]`)), id));
      }
      await an.click({ css: 'button', name: 'Chuyển bước 3 lên' });
      await an.until('the talk is second', () => an.eval((id) => document.querySelectorAll('input[name=step]')[1].value === `p:${id}`, talk));
      await an.click({ css: 'button', name: 'Chuyển bước 2 lên' });
      await an.until('the talk is first', () => an.eval((id) => document.querySelectorAll('input[name=step]')[0].value === `p:${id}`, talk));
      await an.click({ css: 'form button.btn-primary', name: 'Lưu' });
      await an.see('Người <b>mới</b>', { css: 'h1' });
      const path = await an.eval(() => location.pathname);
      await an.click({ css: 'label', name: new RegExp(t.email('binh')) });
      await an.click({ css: 'button', name: 'Giao' });
      await an.see('Lương kín', { css: 'form.border-clay' });
      await an.click('Vẫn giao');
      await an.see('0/2 bước', { css: 'main' });

      const binh = await t.open('binh', '/my-work', { phone: true, width: 390, height: 844 });
      await binh.click({ css: 'main a', name: /Người <b>mới<\/b>/ });
      await binh.see('Bạn chưa mở được trang này', steps);
      t.equal(await binh.eval(() => document.documentElement.innerHTML.includes('Lương kín')), false);
      t.equal(await fits(binh), true);
      await binh.click({ css: 'main a', name: 'Nội quy' });
      await binh.see('1/3', bar);
      t.equal(await fits(binh), true);
      const doc = binh.frame('Nội quy');
      await doc.see('chữ một');
      await binh.click({ css: '#path-bar button', name: 'Đã đọc' });
      await binh.has({ css: '#path-bar button[aria-pressed=true]' });
      await doc.see('chữ một');
      await doc.click({ css: 'button', name: 'Trình chiếu' });
      await doc.has({ css: '.dp-stage .dp-flow' });
      await binh.until('the bar is gone while presenting', async () => !(await shown(binh, '#path-bar')));
      await doc.click({ css: '.dp-bar button', name: 'Thoát trình chiếu' });
      await binh.until('the bar is back', () => shown(binh, '#path-bar'));
      await binh.click({ css: '#path-bar a', name: 'Trang tiếp: Cách làm việc' });
      await binh.see('3/3', bar);
      await binh.click({ css: '#path-bar button', name: 'Đã đọc' });
      await binh.has({ css: '#path-bar button[aria-pressed=true]' });
      await binh.goto(path);
      await binh.see('2/2 bước', { css: 'main' });
      await an.reload();
      await an.see('2/2 bước', { css: 'main' });

      const chi = await t.open('chi', path);
      await chi.see('Người <b>mới</b>', { css: 'h1' });
      t.equal(await chi.eval(() => ['Lương kín', 'Nội quy', 'Bình'].filter((x) => document.querySelector('main').innerHTML.includes(x))), []);

      await t.share('an', last, 'chi', 'viewer');
      await chi.goto(`/a/${last}`);
      t.equal(await shown(chi, '#path-bar'), false);
      const link = await t.publicLink('an', last);
      const visitor = await t.visitor(link);
      t.equal(await visitor.eval(() => document.documentElement.innerHTML.includes('path-bar')), false);
      const guest = await t.open('khach', '/');
      t.equal(await guest.eval(() => Boolean(document.querySelector('a[href="/paths"]'))), false);
    },
  },
];
