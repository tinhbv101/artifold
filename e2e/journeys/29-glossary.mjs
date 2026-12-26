const TITLE = 'Quy trình kho';
const TEXT = '# KPI trong tiêu đề\n\nMỗi tháng chốt KPI rồi xem lại kpi.\n\nMã `KPI` không tính.\n\nGọi OKR là mục tiêu.';
const marked = (frame) => frame.eval(() => [...(CSS.highlights.get('dc-term') ?? [])].map((r) => r.startContainer.nodeValue.slice(r.startOffset, r.endOffset)));
const spot = (frame, word) => frame.eval((w) => {
  const r = [...CSS.highlights.get('dc-term')].find((m) => m.startContainer.nodeValue.slice(m.startOffset, m.endOffset) === w), range = document.createRange();
  range.setStart(r.startContainer, r.startOffset);
  range.setEnd(r.endContainer, r.endOffset);
  const b = range.getBoundingClientRect();
  return [b.x + b.width / 2, b.y + b.height / 2];
}, word);
const on = async (page, frame, word) => page.eval(([x, y]) => { const f = document.querySelector('iframe').getBoundingClientRect(); return [f.x + x, f.y + y]; }, await spot(frame, word));
const card = { css: '.dc-glcard' };
const shut = (frame) => frame.until('the explanation stays open', () => frame.eval(() => document.querySelector('.dc-glcard').hidden));
const fits = (at) => at.eval(() => document.documentElement.scrollWidth <= innerWidth);

export default [
  {
    name: 'Glossary: add a term, read it in a document by mouse and by keyboard, and never find it in the text',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.page('an', 'tai-lieu-trong', TITLE);
      await t.tool('an', 'doc_write', { id, ops: [{ markdown: { text: TEXT, mode: 'replace' } }] });
      await t.share('an', id, 'binh', 'viewer');
      const link = await t.publicLink('an', id), { markdown } = await t.tool('an', 'doc_read', { id });

      const an = await t.open('an', '/');
      await an.click({ css: '#sidebar nav a', name: 'Từ điển' });
      await an.at('/glossary');
      await an.see('Chưa có thuật ngữ nào.');
      await an.click('Thêm thuật ngữ');
      await an.fill('Thuật ngữ', 'KPI');
      await an.fill('Giải thích', '<b>Chỉ số</b> đo kết quả');
      await an.fill('Cách viết khác (không bắt buộc)', 'chỉ số chính');
      await an.fill('Trang nói rõ hơn (không bắt buộc)', `${t.stack.app}/a/${id}`);
      await an.click('Lưu');
      await an.see('<b>Chỉ số</b> đo kết quả', { css: '.sheet' });
      await an.goto('/glossary/form?term=chỉ số Chính');
      await an.fill('Giải thích', 'trùng');
      await an.click('Lưu');
      await an.see('đã có trong từ điển', { css: '[role=alert]' });
      await an.click('Xem “KPI”');
      await an.at(/q=KPI/);
      await an.click('Sửa thuật ngữ KPI');
      await an.fill('Giải thích', 'chữ gõ từ biểu mẫu cũ');
      const { terms } = await t.tool('an', 'glossary', { query: 'KPI' });
      await t.tool('an', 'glossary_write', { id: terms[0].id, spellings: ['chỉ số chính', 'chỉ tiêu'] });
      await an.click('Lưu');
      await an.see('vừa được người khác sửa', { css: '[role=alert]' });
      await an.see('chữ gõ từ biểu mẫu cũ');
      await an.value('Giải thích', '<b>Chỉ số</b> đo kết quả');
      await an.value('Cách viết khác (không bắt buộc)', 'chỉ số chính\nchỉ tiêu');

      await an.goto(`/a/${id}`);
      const hers = an.frame(TITLE);
      await hers.until('KPI is not underlined once', async () => String(await marked(hers)) === 'KPI');
      await an.moveTo(await on(an, hers, 'KPI'));
      await hers.see('<b>Chỉ số</b> đo kết quả', card);
      await an.press('Escape');
      await shut(hers);

      await hers.eval(() => {
        const text = [...document.querySelectorAll('.dc-text')].find((e) => e.textContent.startsWith('Mỗi tháng'));
        text.focus();
        getSelection().collapse(text.firstChild, 0);
      });
      for (let i = 0; i < 'Mỗi tháng chốt K'.length; i++) await an.press('ArrowRight');
      await hers.see('đo kết quả', card);
      t.equal(await hers.eval(() => {
        const c = document.querySelector('.dc-glcard').getBoundingClientRect(), r = getSelection().getRangeAt(0).getBoundingClientRect();
        return r.bottom <= c.top || r.top >= c.bottom;
      }), true);
      await an.type('P');
      await shut(hers);
      await hers.until('the changed word keeps its underline', async () => !(await marked(hers)).length);
      await an.press('Backspace');
      await hers.until('the first place is not found again', async () => String(await marked(hers)) === 'KPI');
      await an.press('End');
      await an.type(' chỉ số chính');
      await hers.see('kpi. chỉ số chính');
      t.equal(await marked(hers), ['KPI']);
      t.equal(await hers.eval(() => [...document.querySelectorAll('.dc-text')].find((e) => e.textContent.startsWith('Mỗi tháng')).childNodes.length), 1);

      await hers.click('Thuật ngữ trong trang này');
      await hers.see('KPI', { css: '.dc-gllist' });
      await hers.gone('OKR', { css: '.dc-gllist' });
      await an.press('Escape');
      t.equal(await hers.eval(() => document.activeElement.getAttribute('aria-label')), 'Thuật ngữ trong trang này');
      await hers.click('Gọi OKR là mục tiêu.');
      await an.press('Home');
      for (let i = 0; i < 3; i++) await an.press('Shift+ArrowRight');
      await hers.click('Thuật ngữ trong trang này');
      await hers.click('Thêm “Gọi” vào từ điển');
      await an.at(/\/glossary\/form/);
      await an.value('Thuật ngữ', 'Gọi');

      await an.until('the document changed', async () => (await t.tool('an', 'doc_read', { id })).markdown === markdown.replace('kpi.', 'kpi. chỉ số chính'));
      const visitor = await t.visitor(link), out = visitor.frame(TITLE);
      await out.see('Mỗi tháng chốt KPI');
      t.equal(await out.eval(() => [CSS.highlights.has('dc-term'), Boolean(document.querySelector('.dc-glcard')), [...document.scripts].some((s) => s.src.includes('doc-glossary'))]), [false, false, false]);
    },
  },
  {
    name: 'Glossary: on a phone in the dark, a reader taps a word, opens the page and switches underlines off',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.page('an', 'tai-lieu-trong', TITLE), more = await t.page('an', 'tai-lieu-trong', 'Về SLA');
      await t.tool('an', 'doc_write', { id, ops: [{ markdown: { text: TEXT.replaceAll('KPI', 'SLA').replaceAll('kpi', 'sla').replace('OKR', 'NPS'), mode: 'replace' } }] });
      await t.share('an', id, 'binh', 'viewer');
      await t.share('an', more, 'binh', 'viewer');
      const secret = await t.page('an', 'tai-lieu-trong', 'Trang kín');
      await t.tool('an', 'glossary_write', { term: 'SLA', meaning: 'Đo kết quả', page_id: more });
      await t.tool('an', 'glossary_write', { term: 'NPS', meaning: 'Mục tiêu', page_id: secret });
      const binh = await t.open('binh', `/a/${id}`, { phone: true, dark: true, width: 390, height: 844 }), his = binh.frame(TITLE);
      await his.until('the terms are not underlined', async () => String(await marked(his)) === 'SLA,NPS');
      await binh.clickAt(await on(binh, his, 'NPS'));
      await his.see('Mục tiêu', card);
      t.equal(await his.eval(() => document.querySelector('.dc-glcard button')), null);
      t.equal(await his.eval(() => { const r = document.querySelector('.dc-glcard').getBoundingClientRect(); return r.left >= 0 && r.right <= innerWidth && r.bottom <= innerHeight; }), true);
      await his.click('Thuật ngữ trong trang này');
      await shut(his);
      await his.see('Đo kết quả', { css: '.dc-gllist' });
      t.equal(await his.eval(() => { const r = document.querySelector('.dc-gllist').getBoundingClientRect(); return r.left >= 0 && r.right <= innerWidth && r.bottom <= innerHeight; }), true);
      await his.click('Mở trang Về SLA');
      await binh.at(`/a/${more}`);

      await binh.goto('/');
      await binh.click({ css: '.bottombar [data-side-open]' });
      await binh.click({ css: '#sidebar nav a', name: 'Từ điển' });
      await binh.see('Mục tiêu', { css: '.sheet' });
      await binh.hasNot({ css: '.sheet-row button' });
      t.equal(await fits(binh), true);
      await binh.click('Gạch chân thuật ngữ khi tôi đọc tài liệu');
      await binh.click({ css: 'form[action="/settings/glossary"] button' });
      await binh.at('/glossary');
      await binh.goto(`/a/${id}`);
      await his.see('Mỗi tháng chốt SLA');
      await his.hasNot('Thuật ngữ trong trang này');
      t.equal(await his.eval(() => CSS.highlights.has('dc-term')), false);
    },
  },
];
