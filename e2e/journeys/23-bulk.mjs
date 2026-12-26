const pick = (id) => ({ css: `#pick-${id}` });
const titles = ['Báo cáo tháng 1', 'Báo cáo tháng 2', 'Báo cáo tháng 3', 'Báo cáo tháng 4'];

async function four(t) {
  const ids = [];
  for (const title of titles) ids.push(await t.page('an', 'tai-lieu-trong', title));
  return ids;
}

export default [
  {
    name: 'Several pages are tagged, shared with one notification, trashed and brought back',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const ids = await four(t);
      const an = await t.open('an', '/');
      await an.gone('Chưa chọn trang nào');
      await an.click('Chọn');
      await an.see('Chưa chọn trang nào');
      const shown = await an.eval(() => [...document.querySelectorAll('[data-pick]')].map((b) => b.value));
      await an.click(pick(shown[0]));
      await an.see('Đã chọn 1 trang');
      await an.click(pick(shown[2]), { shift: true });
      await an.see('Đã chọn 3 trang');
      await an.click('Chọn tất cả đang hiện');
      await an.see('Đã chọn 4 trang');

      await an.click({ css: '[data-bulk-op=tag]' });
      await an.fill({ css: '#bulk-tag [name=tag]' }, 'quý 4');
      await an.press('Enter');
      await an.see('Đã gắn thẻ cho 4 trang');
      t.equal(await an.eval(() => document.activeElement.matches('[data-bulk-result]')), true);

      await an.click(pick(ids[0]));
      await an.see('Đã chọn 3 trang');
      await an.click({ css: '[data-bulk-op=share]' });
      await an.fill({ css: '#bulk-share [name=email]' }, 'khong-co@example.test');
      await an.click({ css: '#bulk-share .btn-primary' });
      await an.see('chưa có trong danh sách thành viên', { css: '#bulk-share' });
      await an.fill({ css: '#bulk-share [name=email]' }, t.email('binh'));
      await an.click({ css: '#bulk-share .btn-primary' });
      await an.see('Đã chia sẻ 3 trang');
      const binh = await t.open('binh', '/activity');
      await binh.see('An đã chia sẻ 3 trang với bạn');

      await an.click({ css: '[data-bulk-op=trash]' });
      await an.see('Chuyển 3 trang vào thùng rác?');
      await an.click({ css: '#bulk-trash .btn-danger' });
      await an.see('Đã chuyển 3 trang vào thùng rác');
      await an.counts('.card-item', 1);
      await an.see('Chưa chọn trang nào');
      await an.click('Hoàn tác');
      await an.see('Đã khôi phục 3 trang');
      await an.counts('.card-item', 4);

      await an.click(pick(ids[2]));
      await an.see('Đã chọn 1 trang');
      await an.fill({ css: 'input[name=q]' }, 'tháng 1');
      await an.counts('.card-item', 1);
      await an.see('Chưa chọn trang nào');
      await an.click(pick(ids[0]));
      await an.press('Escape');
      await an.gone('Đã chọn 1 trang');
      t.equal(await an.eval(() => document.activeElement.matches('[data-bulk-toggle]')), true);
      await an.click(titles[0]);
      await an.at(`/a/${ids[0]}`);
    },
  },
  {
    name: 'Sharing several pages asks once about the subpages that open with them',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const [top, other, child] = await four(t);
      await t.tool('an', 'move', { id: child, parent_id: top });
      await t.tool('an', 'move', { id: child, inherit_access: true });
      const an = await t.open('an', '/');
      await an.click('Chọn');
      await an.click(pick(top));
      await an.click(pick(other));
      await an.click({ css: '[data-bulk-op=share]' });
      await an.fill({ css: '#bulk-share [name=email]' }, t.email('binh'));
      await an.click({ css: '#bulk-share .btn-primary' });
      await an.see('Chưa trang nào được chia sẻ', { css: '#bulk-ask' });
      await an.see(titles[2], { css: '#bulk-ask' });
      const binh = await t.open('binh', '/?tab=shared');
      await binh.gone(titles[1]);
      await an.click('Vẫn tiếp tục');
      await an.see('Đã chia sẻ 2 trang');
      await binh.reload();
      await binh.see(titles[1]);
    },
  },
  {
    name: 'Selecting pages works on a dark phone above the bottom bar',
    people: { an: 'An' },
    async run(t) {
      const ids = await four(t);
      const an = await t.open('an', '/', { phone: true, dark: true, width: 390, height: 844 });
      await an.click('Chọn');
      await an.click(pick(ids[3]));
      await an.click(pick(ids[0]));
      await an.see('Đã chọn 2 trang');
      const [bar, bottom, card, wide] = await an.eval(() => [
        document.getElementById('bulk').getBoundingClientRect().bottom, document.querySelector('.bottombar').getBoundingClientRect().top,
        getComputedStyle(document.getElementById('bulk')).backgroundColor, document.documentElement.scrollWidth]);
      t.equal(bar <= bottom, true);
      t.equal(card, 'rgb(28, 28, 31)');
      t.equal(wide, 390);
      await an.click({ css: '[data-bulk-op=trash]' });
      await an.click({ css: '#bulk-trash .btn-danger' });
      await an.see('Đã chuyển 2 trang vào thùng rác');
      await an.goto('/?tab=trash');
      await an.click('Chọn');
      await an.click('Chọn tất cả đang hiện');
      await an.click({ css: '[data-bulk-op=restore]' });
      await an.see('Đã khôi phục 2 trang');
    },
  },
  {
    name: 'A selection lasts through loading more pages and through both layouts',
    people: { an: 'An' },
    async run(t) {
      for (let i = 0; i < 62; i++) await t.page('an', 'tai-lieu-trong', `Trang ${i}`);
      const an = await t.open('an', '/');
      await an.click('Chọn');
      await an.click('Chọn tất cả đang hiện');
      await an.see('Đã chọn 60 trang');
      await an.click('Xem thêm trang');
      await an.counts('.card-item', 62);
      await an.see('Đã chọn 60 trang');
      await an.counts('[data-pick]:checked', 60);
      await an.eval(() => globalThis.htmx.trigger('#rows', 'refresh'));
      await an.counts('[data-pick]:checked', 60);
      await an.eval(() => scrollTo(0, 0));
      await an.click('Dạng danh sách');
      const [first] = await an.eval(() => [...document.querySelectorAll('[data-pick]')].map((b) => b.value));
      await an.click(pick(first));
      await an.see('Đã chọn 59 trang');
    },
  },
];
