import { mkdirSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';

const roomy = async (t, page, root) => {
  await page.has({ css: root });
  t.equal(await page.eval(() => [matchMedia('(pointer: coarse)').matches, document.documentElement.scrollWidth <= innerWidth]), [true, true]);
  t.equal(await page.eval((within) => [...document.querySelectorAll(within)].flatMap((area) => [...area.querySelectorAll('.btn, .btn-icon, .input, .select, .back-link, .check, .link-quiet, a.sheet-row, [role=alert] a, [role=status] a')])
    .filter((el) => el.checkVisibility() && el.getBoundingClientRect().height < 43.5).map((el) => `${location.pathname} ${el.innerText || el.getAttribute('aria-label') || el.name}`), root), []);
};

export default [
  {
    name: 'Side menu: on a short window the page tree keeps its place, and the team group stays folded',
    people: { an: 'An' },
    async run(t) {
      await t.html('an', 'Trang trong cây', '<p>Cây</p>');
      const an = await t.open('an', '/', { width: 1280, height: 600 });
      const team = { css: '#team-nav .side-link', name: 'Từ điển' }, shown = () => an.eval(() => [...document.querySelectorAll('#team-nav .side-link')].filter((a) => a.checkVisibility()).length);
      const foot = () => an.eval(() => document.querySelector('.side-foot').getBoundingClientRect().bottom <= innerHeight);
      t.equal([await shown() > 5, await foot()], [true, true]);
      await an.click(team);
      await an.at('/glossary');
      await an.until('the current item is in view', () => an.eval(() => { const a = document.querySelector('#team-nav [aria-current]').getBoundingClientRect(), nav = document.querySelector('#sidebar > nav').getBoundingClientRect(); return a.top >= nav.top && a.bottom <= nav.bottom; }));
      await an.click({ css: '[data-team-fold]' });
      t.equal(await shown(), 1);
      await an.goto('/');
      t.equal([await shown(), await an.eval(() => document.querySelector('[data-team-fold]').getAttribute('aria-expanded'))], [0, 'false']);
      await an.see('Trang trong cây', { css: '.page-tree' });
      await an.click({ css: '[data-side-fold]' });
      t.equal([await shown() > 5, await foot()], [true, true]);
    },
  },
  {
    name: 'Backup check: a damaged backup warns the administrators until a good one passes',
    people: { an: 'An' },
    async run(t) {
      const dir = join(t.stack.data, 'backups'), stamp = new Date().toISOString().replace(/[-:]/g, '').replace('T', '-').slice(0, 15);
      const damaged = 'Bản sao lưu mới nhất bị cắt cụt hoặc hỏng, không đọc hết được.';
      mkdirSync(dir, { recursive: true });
      writeFileSync(join(dir, `backup-${stamp}.tar.gz`), 'not an archive');
      const admin = await t.open('admin', '/admin/status');
      const check = async (result) => {
        await admin.click('Kiểm tra ngay');
        await admin.see(result, { css: '#backup-check', ms: 20000 });
        await admin.until('the check never ends', () => admin.eval(() => !document.querySelector('#backup-check button').disabled), 20000);
      };
      await check(damaged);
      await admin.goto('/');
      await admin.see(damaged, { css: 'main > [role=alert]' });
      const an = await t.open('an', '/');
      await an.see('Trang', { css: 'main' });
      t.equal(await an.count('main > [role=alert]'), 0);
      await admin.click('Xem tình trạng sao lưu');
      await admin.at('/admin/status');

      await new Promise((ok) => { setTimeout(ok, 1100); });
      t.stack.backup();
      await check('Khôi phục thử được');
      await admin.goto('/');
      await admin.see('Trang', { css: 'main' });
      t.equal(await admin.count('main > [role=alert]'), 0);
    },
  },
  {
    name: 'Public data: the question names a database linked to the one on the card',
    people: { an: 'An' },
    async run(t) {
      const people = await t.blank('an', 'db', 'Nhân sự'), jobs = await t.blank('an', 'db', 'Dự án');
      await t.tool('an', 'db_write', { id: jobs, ops: [{ add_prop: { name: 'Người', type: 'relation', target: people } }] });
      const id = await t.page('an', 'bang-dieu-khien', 'Tuần này');
      const { cards } = await t.tool('an', 'dashboard_read', { id });
      await t.tool('an', 'dashboard_write', { id, ops: [...cards.map((c) => ({ delete_card: c.id })), { add_card: { type: 'table', w: 6, h: 4, title: 'Việc', source: { page: jobs, kind: 'db' } } }] });
      const an = await t.open('an', `/a/${id}`), dash = an.frame('Tuần này');
      await dash.see('First');
      an.answer = false;
      await dash.click('Hiển thị dữ liệu công khai');
      await an.until('the page never asks', () => an.dialogs.some((q) => q.includes('“Dự án”') && q.includes('“Nhân sự”')));
      t.equal((await t.tool('an', 'dashboard_read', { id })).public_data, false);
      an.answer = true;
      await dash.click('Hiển thị dữ liệu công khai');
      await dash.until('the choice is not saved', async () => (await t.tool('an', 'dashboard_read', { id })).public_data);
      await an.click('Chia sẻ');
      await an.set({ css: '#share-body select[name=on]' }, 'Người xem');
      await an.see(/“Dự án”.*“Nhân sự”/s);
      await an.click('Vẫn tiếp tục');
      await an.see('Xem được mà không cần đăng nhập');
    },
  },
  {
    name: 'Page list: the next part is added with the keyboard and kept by a refresh',
    people: { an: 'An' },
    async run(t) {
      for (let i = 1; i <= 62; i++) await t.html('an', `Ghi chép ${String(i).padStart(2, '0')}`, 'x');
      const an = await t.open('an', '/'), more = { css: '#rows-more a', name: 'Xem thêm trang' };
      await an.counts('#rows .card-item', 60);
      await an.has(more);
      await an.eval(() => document.querySelector('#rows-more a').focus());
      await an.press('Enter');
      await an.counts('#rows .card-item', 62);
      await an.until('focus is not on the first new page', () => an.eval(() => document.activeElement === document.querySelectorAll('#rows .card-item .card-title')[60]));
      await an.hasNot(more);
      await an.at('/');
      await t.html('an', 'Trang vừa thêm', 'x');
      await an.eval(() => globalThis.htmx.trigger('#rows', 'refresh'));
      await an.see('Trang vừa thêm');
      t.equal(await an.count('#rows .card-item') >= 62, true);
      await an.fill({ css: 'input[type=search]' }, 'Ghi chép 07');
      await an.counts('#rows .card-item', 1);
    },
  },
  {
    name: 'Automations: only the fields an action uses are shown, and an edit keeps its target page',
    people: { an: 'An' },
    async run(t) {
      const id = await t.page('an', 'bang-viec', 'Việc chung'), an = await t.open('an', '/automations');
      await an.fill('Tên quy tắc', 'Báo việc');
      t.equal(await an.count('input[name=a0_webhook]:not([hidden])'), 0);
      await an.set({ css: 'select[name=trigger]' }, 'schedule');
      await an.set({ css: 'input[name=at]' }, '09:00');
      await an.set({ css: 'select[name=a0_type]' }, 'notify');
      await an.hasNot({ css: 'input[name=a0_column]' });
      await an.set({ css: 'select[name=a0_page]' }, id);
      await an.fill({ css: 'input[name=a0_users]' }, t.email('an'));
      await an.fill({ css: 'input[name=a0_text]' }, 'Xem bảng việc');
      await an.click('Tạo quy tắc');
      await an.see('Báo việc', { css: 'main' });
      await an.goto(await an.eval(() => document.querySelector('main a[href^="/automations/"]').getAttribute('href')));
      await an.fill('Tên quy tắc', 'Báo việc mỗi sáng');
      await an.value({ css: 'select[name=a0_page]' }, id);
      await an.eval(() => document.querySelector('[name=name]').form.requestSubmit());
      await an.see('Báo việc mỗi sáng', { css: 'main' });
      await an.goto(await an.eval(() => document.querySelector('main a[href^="/automations/"]').getAttribute('href')));
      await an.value({ css: 'select[name=a0_page]' }, id);
    },
  },
  {
    name: 'Task board: a column menu stays open while a teammate edits, then shows the edit',
    people: { an: 'An' },
    async run(t) {
      const id = await t.page('an', 'bang-viec', 'Việc chung'), an = await t.open('an', `/a/${id}`), board = an.frame('Việc chung');
      const { columns } = await t.tool('an', 'tasks_read', { id });
      await board.click(/^Tuỳ chọn cột Cần làm/);
      await board.has('Chuyển cột sang phải');
      await t.tool('an', 'tasks_write', { id, ops: [{ add_card: { column: columns[0].id ?? columns[0].title, title: 'Thẻ mới từ xa' } }] });
      await new Promise((ok) => setTimeout(ok, 1500));
      await board.has('Chuyển cột sang phải');
      await board.gone('Thẻ mới từ xa');
      await an.press('Escape');
      await board.see('Thẻ mới từ xa');
      await board.until('focus left the column', () => board.eval(() => document.activeElement.matches('.tk-colhead .tk-ibtn')));
    },
  },
  {
    name: 'A phone on its side reaches every entry of the menu',
    people: { an: 'An' },
    async run(t) {
      const an = await t.open('an', '/', { phone: true, width: 700, height: 340 });
      await an.click({ css: '.bottombar [data-side-open]' });
      await an.until('focus is not in the menu', () => an.eval(() => document.activeElement.matches('.side-x')));
      await an.click('Tài khoản');
      await an.click('Trợ giúp');
      await an.at('/help');
      await an.goto('/broken-links');
      t.equal(await an.eval(() => { const r = document.querySelector('.section-nav [aria-current=page]').getBoundingClientRect(); return r.left >= 0 && r.right <= innerWidth; }), true);
    },
  },
  {
    name: 'Phone: passkeys, approvals and saved copies are easy to tap and follow the dark mode',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.page('an', 'bieu-mau-khao-sat', 'Đề nghị'), note = await t.blank('an', 'doc', 'Ghi chép');
      await t.share('an', id, 'binh', 'viewer');
      const phone = { phone: true, width: 390, height: 844 };
      const an = await t.open('an', `/a/${id}/approvals`, { ...phone, session: t.stack.freshSession(t.account('an').id) });
      await an.fill({ css: 'input[name=name_1]' }, 'Trưởng nhóm');
      await an.click({ css: `input[name=approver_1][value="${t.account('an').id}"]` });
      await an.click('Lưu các bước');
      await an.has({ css: 'input[name=name_2]' });
      await roomy(t, an, 'main');
      const binh = await t.open('binh', `/a/${id}`, phone), paper = binh.frame('Đề nghị');
      await paper.fill(/^Họ và tên/, 'Máy in');
      await paper.click('Kỹ thuật');
      await paper.click('Gửi');
      await paper.see('Câu trả lời đang chờ duyệt.');
      for (const path of ['/approvals', '/settings/passkeys', '/offline']) {
        await an.goto(path);
        await roomy(t, an, 'main');
      }
      await an.goto('/approvals');
      await an.click({ css: 'a.sheet-row' });
      await an.at(/^\/approvals\/\d+$/);
      await roomy(t, an, 'main');
      await an.goto('/keys');
      await roomy(t, an, '[data-offline-settings], section[aria-labelledby=passkeys-title]');
      const admin = await t.open('admin', '/admin/status', phone);
      await roomy(t, admin, '#backup-check');

      const dark = await t.open('an', `/offline/a/${note}`, { ...phone, dark: true, session: t.stack.freshSession(t.account('an').id) });
      await dark.see('Notes');
      await roomy(t, dark, 'main');
      t.equal(await dark.eval(() => getComputedStyle(document.body).backgroundColor.match(/\d+/g).slice(0, 3).every((v) => v < 80)), true);
    },
  },
];
