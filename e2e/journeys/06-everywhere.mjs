const VIETNAMESE = /[ăâđêôơưàảãáạằẳẵắặầẩẫấậèẻẽéẹềểễếệìỉĩíịòỏõóọồổỗốộờởỡớợùủũúụừửữứựỳỷỹýỵ]/i;
const PLAIN = /\b(Khung|Trang|Xem|Xong|Sao|Thao|Ghim|Nhanh|Trong|Khi|Sau|Cho|Theo|Bao|Ghi)\b/;

async function vietnamese(scope, where) {
  const words = await scope.until(`${where} is empty`, () => scope.eval(() => {
    const out = new Set([document.title]);
    for (const el of document.querySelectorAll('body *')) {
      if (el.closest('script,style,[data-user-text],.tree-link')) continue;
      for (const a of ['aria-label', 'title', 'placeholder', 'alt', 'data-label']) if (el.getAttribute(a)) out.add(el.getAttribute(a));
      for (const n of el.childNodes) if (n.nodeType === 3 && n.data.trim()) out.add(n.data.trim());
    }
    return [...out];
  }));
  return words.filter((w) => (VIETNAMESE.test(w) || PLAIN.test(w)) && w !== 'Tiếng Việt').map((w) => `${where}: ${w}`);
}

export default [
  {
    name: 'English: the app, every kind of page and the dialogs hold no Vietnamese',
    people: { an: 'Ann' },
    async run(t) {
      const left = [], an = await t.open('an', '/keys');
      await an.set({ css: 'select[name=lang]' }, 'English');
      await an.click({ within: 'form[action="/settings/lang"]', name: 'Lưu' });
      await an.see('Settings', { css: 'h1' });
      for (const path of ['/', '/?tab=shared', '/?tab=team', '/?tab=trash', '/new', '/activity', '/activity/threads', '/keys', '/settings/ai', '/settings/webhooks', '/settings/forges', '/automations', '/sites', '/help']) {
        await an.goto(path);
        if (path === '/new') await an.eval(() => document.querySelectorAll('.cards').forEach((c) => c.remove()));
        left.push(...await vietnamese(an, path));
      }
      for (const kind of ['board', 'sheet', 'design', 'doc', 'tasks', 'form', 'db', 'dashboard']) {
        const id = await t.blank('an', kind, `My ${kind}`);
        if (kind === 'db') await t.tool('an', 'db_write', { id, ops: [{ update_view: { id: 'v1', name: 'Table' } }] });
        await an.goto(`/a/${id}`);
        const frame = an.frame(`My ${kind}`);
        await frame.has({ css: 'button' });
        left.push(...await vietnamese(an, `the ${kind} view page`));
        left.push(...await vietnamese(frame, `the ${kind} page`));
      }
      await an.click('Share');
      await an.see(/People with access/i);
      left.push(...await vietnamese(an, 'the share dialog'));
      const survey = await t.blank('an', 'form', 'My survey');
      await an.goto(`/a/${survey}`);
      const paper = an.frame('My survey');
      await paper.click('+ Add question');
      await paper.fill('Question', 'Your name');
      await paper.click('Required');
      await paper.click('Preview');
      await paper.click('Send');
      left.push(...await vietnamese(paper, 'the refused form'));
      t.equal(left, []);
    },
  },
  {
    name: 'Dark mode is saved for the member and reaches the page inside',
    people: { an: 'An' },
    async run(t) {
      const id = await t.page('an', 'bien-ban-hop', 'Họp tối');
      const an = await t.open('an', `/a/${id}`), doc = an.frame('Họp tối');
      const shade = (scope) => scope.eval(() => {
        const [r, g, b] = getComputedStyle(document.body).backgroundColor.match(/\d+/g).map(Number);
        return r + g + b < 200 ? 'dark' : 'light';
      });
      t.equal([await shade(an), await shade(doc)], ['light', 'light']);
      await an.click('Tài khoản');
      await an.click('Đổi giao diện sáng hoặc tối');
      await an.until('the app stays light', async () => await shade(an) === 'dark');
      await doc.until('the document stays light', async () => await shade(doc) === 'dark');
      const phone = await t.open('an', `/a/${id}`, { phone: true, width: 390, height: 844 });
      const again = phone.frame('Họp tối');
      await again.see('Biên bản họp');
      t.equal([await shade(phone), await shade(again)], ['dark', 'dark']);
    },
  },
  {
    name: 'Phone: a page is opened, a card added and nothing runs off the side',
    people: { an: 'An' },
    async run(t) {
      const id = await t.page('an', 'bang-viec', 'Việc trên đường');
      const an = await t.open('an', '/', { phone: true, width: 390, height: 844 });
      const fits = async (scope) => t.equal(await scope.eval(() => document.documentElement.scrollWidth <= innerWidth), true);
      await fits(an);
      await an.click('Việc trên đường');
      const board = an.frame('Việc trên đường');
      await board.click({ css: '.tk-add', name: '+ Thêm thẻ' });
      await an.type('Gọi lại khách');
      await an.press('Enter');
      await board.see('Gọi lại khách');
      await board.click({ css: '.tk-card', name: /Gọi lại khách/ });
      await board.fill('Tên việc', 'Gọi lại chị Lan');
      await board.click({ css: '.tk-phead button', name: 'Đóng' });
      await board.hasNot({ css: '.tk-ptitle' });
      await board.has({ css: '.tk-card', name: /Gọi lại chị Lan/ });
      await fits(board);
      await an.click('Hiện trang đầy đủ');
      await an.click('Thao tác khác');
      await an.click('Đổi tên');
      await an.fill('Tiêu đề', 'Việc hôm nay');
      await an.click('Lưu');
      await an.see('Việc hôm nay');
      await fits(an);
      t.equal((await t.api('an', 'GET', `/pages/${id}`)).title, 'Việc hôm nay');
    },
  },
  {
    name: 'Pages link to and embed each other in documents, boards and cards',
    people: { an: 'An' },
    async run(t) {
      const target = await t.html('an', 'Bảng giá', '<h1>Giá mới từ tháng này</h1>');
      const id = await t.page('an', 'tai-lieu-trong', 'Tổng hợp');
      const an = await t.open('an', `/a/${id}`), doc = an.frame('Tổng hợp');
      await doc.click({ css: '.dc-text', nth: 1 });
      await an.command('selectAll');
      await an.type('Xem [[bang gia');
      await doc.click({ css: '.pe-opt', name: 'Bảng giá' });
      await doc.has({ css: '.dc-text a', name: /Bảng giá/ });
      await doc.click('Nhúng một trang khác');
      await doc.has('Tìm trang');
      await an.type('bang gia');
      await doc.click({ css: '.pe-opt', name: 'Bảng giá' });
      await doc.frame('Trang nhúng').see('Giá mới từ tháng này');
      const board = await t.page('an', 'retro', 'Bảng nhúng');
      await an.goto(`/a/${board}`);
      const b = an.frame('Bảng nhúng');
      await b.click('Nhúng trang');
      await an.clickAt(await b.spot(200, 420));
      await b.has('Tìm trang');
      await an.type('bang gia');
      await b.click({ css: '.pe-opt', name: 'Bảng giá' });
      await b.frame('Trang nhúng').see('Giá mới từ tháng này');
      const tasks = await t.page('an', 'bang-viec', 'Việc có liên kết');
      await an.goto(`/a/${tasks}`);
      const k = an.frame('Việc có liên kết');
      await k.click({ css: '.tk-card', name: /Lên kế hoạch tuần/ });
      await k.fill('Liên kết trang', `${t.stack.app}/a/${target}`);
      await k.click({ within: '.tk-row:has([aria-label="Liên kết trang"])', name: 'Thêm' });
      await k.click(/^Mở trang /);
      await an.at(`/a/${target}`);
      await an.click({ css: '[data-details-toggle]' });
      await an.seeAfterReload('Được nhắc đến ở');
      await an.see('Tổng hợp', { css: '#details' });
    },
  },
  {
    name: 'Markdown is imported and published as a public site with search',
    people: { an: 'An' },
    async run(t) {
      const an = await t.open('an', '/');
      await an.click('Nhập trang từ tệp');
      await an.upload({ css: '#import-file' }, [t.file('so-tay.md', '# Sổ tay nhân viên\n\nGiờ làm việc từ **8 giờ**.\n')]);
      await an.click({ css: '[data-import-submit]' });
      await an.click({ css: '#import-created a' });
      await an.frame().see('Giờ làm việc từ 8 giờ.');
      await an.goto('/sites');
      await an.fill('Tên trang web', 'Sổ tay e2e');
      await an.fill({ css: 'input[name=slug]' }, 'so-tay-e2e');
      await an.click('Tạo trang web');
      await an.set('Chọn trang để thêm', 'so-tay');
      await an.click('Thêm trang');
      await an.click('Lưu');
      await an.click('Xuất bản');
      await an.see('Đã xuất bản');
      const visitor = await t.visitor('/s/so-tay-e2e/');
      await visitor.see('Sổ tay e2e');
      await visitor.frame().see('Giờ làm việc từ 8 giờ.');
    },
  },
  {
    name: 'A read-only API key reads through the API and cannot write',
    people: { an: 'An' },
    async run(t) {
      const id = await t.html('an', 'Dữ liệu API', '<p>x</p>');
      const an = await t.open('an', '/keys');
      await an.fill('Tên khoá', 'chi-doc');
      await an.set('Quyền của khoá', 'Chỉ đọc (API GET, công cụ đọc của MCP)');
      await an.click('Tạo khoá');
      await an.see('Đã tạo khoá “chi-doc”');
      const key = await an.eval(() => /\bart_\S+|\btp_\S+/.exec(document.body.innerText)?.[0]);
      const call = (method, path) => fetch(`${t.stack.app}/api/v1${path}`, { method, headers: { Authorization: `Bearer ${key}` } }).then((r) => r.status);
      t.equal([await call('GET', `/pages/${id}`), await call('DELETE', `/pages/${id}`)], [200, 403]);
      await an.goto('/docs/api');
      await an.see('/api/v1/pages');
    },
  },
  {
    name: 'A dashboard card says who has to choose its source again',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const sheet = await t.page('an', 'ngan-sach', 'Sổ quỹ');
      await t.tool('an', 'sheet_write', { id: sheet, ops: [{ add_tab: 'Quỹ' }, { tab: 'Quỹ', set: 'A1', input: 731 }] });
      const id = await t.page('an', 'bang-dieu-khien', 'Báo cáo');
      await t.share('an', id, 'binh');
      await t.share('an', sheet, 'binh', 'viewer');
      const card = (await t.tool('binh', 'dashboard_read', { id })).cards.find((c) => c.title === 'Tổng doanh thu').id;
      await t.tool('binh', 'dashboard_write', { id, ops: [{ update_card: { id: card, source: { page: sheet, kind: 'sheet', range: 'Quỹ!A1', agg: 'sum' } } }] });
      const an = await t.open('an', `/a/${id}`), dash = an.frame('Báo cáo');
      await dash.see('731');
      await t.api('an', 'DELETE', `/pages/${sheet}/shares/${encodeURIComponent(t.email('binh'))}`);
      await an.reload();
      await dash.see('Bình đã chọn nguồn này nhưng không còn xem được nó');
      await dash.click('Hiển thị dữ liệu công khai');
      const visitor = await t.visitor(await t.publicLink('an', id)), open = visitor.frame('Báo cáo');
      await dash.click('Sửa thẻ Tổng doanh thu');
      await dash.fill('Tiêu đề', 'Quỹ chung');
      await dash.click('Lưu');
      await open.see('Quỹ chung');
      await open.see('Không có quyền');
      await open.gone('731');
      await dash.see('Bình đã chọn nguồn này nhưng không còn xem được nó');
      await dash.click('Sửa thẻ Quỹ chung');
      an.answer = false;
      await dash.click('Dùng nguồn này bằng quyền của tôi');
      await an.until('she is never asked about public data', () => an.dialogs.some((q) => q.includes('liên kết công khai')));
      an.answer = true;
      await open.gone('731');
      await dash.click('Dùng nguồn này bằng quyền của tôi');
      await dash.see('731');
      await open.see('731');
      await an.click('Chia sẻ');
      const link = { css: '#share-body select[name=on]' };
      await an.set(link, 'Tắt');
      await an.see('Đang tắt. Chỉ thành viên đã đăng nhập');
      await an.set(link, 'Người xem');
      await an.see('số liệu lấy từ: “Sổ quỹ”');
      await an.click('Huỷ');
      await an.see('Đang tắt. Chỉ thành viên đã đăng nhập');
      await an.set(link, 'Người xem');
      await an.click('Vẫn tiếp tục');
      await an.see('Xem được mà không cần đăng nhập');
    },
  },
];
