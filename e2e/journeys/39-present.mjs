const LONG = 'Câu này nằm trong một đoạn rất dài để không vừa một slide. '.repeat(60).trim();
const ROWS = Array.from({ length: 40 }, (_, i) => `| Hàng ${i + 1} | giá ${i + 1} |`).join('\n');
const CODE = Array.from({ length: 60 }, (_, i) => `dòng mã ${i + 1}`).join('\n');
const TEXT = `# Mở đầu

Lời chào

## Phụ lục <!-- fold:closed -->

chữ trong phụ lục

- [ ] Gọi khách

---

${LONG}

## Bảng giá

| Tên | Giá |
| --- | --- |
${ROWS}

## Mã

\`\`\`
${CODE}
\`\`\`

## Hình

\`\`\`mermaid
flowchart TD
${Array.from({ length: 14 }, (_, i) => `N${i}[Bước ${i}]-->N${i + 1}[Bước ${i + 1}]`).join('\n')}
\`\`\`

\`\`\`math
${Array.from({ length: 40 }, (_, i) => `x_{${i}}`).join('+')}
\`\`\`

## Kết`;

const bar = (name) => ({ css: '.dp-bar button', name });
const count = (frame) => frame.eval(() => document.querySelector('.dp-count')?.textContent);
const onSlide = (frame) => frame.eval(() => {
  const s = document.querySelector('.dp-stage').getBoundingClientRect(), c = document.querySelector('.dp-stage .dp-canvas').getBoundingClientRect(), out = [];
  const walk = document.createTreeWalker(document.querySelector('.dp-stage .dp-flow'), NodeFilter.SHOW_TEXT);
  while (walk.nextNode()) {
    const r = document.createRange();
    r.selectNodeContents(walk.currentNode);
    if ([...r.getClientRects()].some((b) => b.width && b.left >= c.left && b.right <= c.right + 1 && b.top >= s.top)) out.push(walk.currentNode.nodeValue);
  }
  return out.join(' ');
});
const cut = (frame) => frame.eval(() => {
  const c = document.querySelector('.dp-stage .dp-canvas').getBoundingClientRect(), bad = [];
  const look = (what, b) => {
    if (!b.width || !b.height || b.left >= c.right || b.right <= c.left) return;
    if (b.left < c.left - 1 || b.right > c.right + 1 || b.top < c.top - 1 || b.bottom > c.bottom + 1) bad.push(`${what} ${[b.left, b.top, b.right, b.bottom].map(Math.round)}`);
  };
  const walk = document.createTreeWalker(document.querySelector('.dp-stage .dp-flow'), NodeFilter.SHOW_TEXT);
  while (walk.nextNode()) {
    const r = document.createRange();
    r.selectNodeContents(walk.currentNode);
    for (const b of r.getClientRects()) look(walk.currentNode.nodeValue.slice(0, 20), b);
  }
  for (const el of document.querySelectorAll('.dp-stage .dp-flow :is(img,svg,math,iframe)')) look(el.nodeName, el.getBoundingClientRect());
  return bad;
});
const start = async (frame) => {
  await frame.click('Trình chiếu');
  await frame.until('the slides open', () => count(frame));
  await frame.until('the slides fill the screen', () => frame.eval(() => !document.fullscreenEnabled || Boolean(document.fullscreenElement)));
};
const total = async (frame) => Number((await count(frame)).split(' / ')[1]);
const settled = (frame) => frame.until('the drawings are on the slides', () => frame.eval(() => document.querySelectorAll('.dp-stage .dc-out svg, .dp-stage .dc-out math').length === 2));

async function readAll(t, page, frame) {
  const all = [];
  await page.press('Home');
  for (let i = 1, n = await total(frame); i <= n; i++) {
    await frame.until(`slide ${i}`, async () => (await count(frame)) === `${i} / ${n}`);
    t.equal(await cut(frame), []);
    const words = await onSlide(frame);
    if (!words.trim() && !await frame.eval(() => document.querySelector('.dp-stage svg'))) throw new Error(`slide ${i} of ${n} is empty`);
    all.push(words);
    await page.press('ArrowRight');
  }
  return all;
}

export default [
  {
    name: 'Present: every word of a long document is on a slide, by keyboard, and nothing is written',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.page('an', 'tai-lieu-trong', 'Buổi nói');
      await t.tool('an', 'doc_write', { id, ops: [{ markdown: { text: TEXT, mode: 'replace' } }] });
      await t.share('an', id, 'binh', 'editor');
      const { markdown } = await t.tool('an', 'doc_read', { id });
      const an = await t.open('an', `/a/${id}`), hers = an.frame('Buổi nói');
      await hers.see('Lời chào');
      t.equal(await hers.eval(() => [...document.querySelectorAll('script,link')].filter((s) => /present|slides@/.test(s.src || s.href)).length), 0);
      await start(hers);
      await settled(hers);
      t.equal(await hers.eval(() => Boolean(document.fullscreenElement)), true);
      const all = await readAll(t, an, hers), text = all.join(' ');
      for (const want of ['Lời chào', 'chữ trong phụ lục', 'Gọi khách', ...Array.from({ length: 40 }, (_, i) => `giá ${i + 1} `), 'dòng mã 1', 'dòng mã 60', 'Kết']) {
        if (!`${text} `.includes(want)) throw new Error(`no slide shows ${want}`);
      }
      const long = all.filter((s) => s.includes('Câu này nằm'));
      if (long.length < 2) throw new Error('the long paragraph does not go on to a second slide');
      const table = await hers.eval(() => document.querySelector('.dp-stage table').getClientRects().length);
      if (table < 2) throw new Error('the long table does not go on to a second slide');
      await an.press('End');
      const n = await total(hers);
      await hers.until('the last slide', async () => (await count(hers)) === `${n} / ${n}`);
      await an.press('Home');
      await hers.until('the first slide', async () => (await count(hers)) === `1 / ${n}`);
      await an.press('ArrowRight');
      await hers.until('the second slide', async () => (await onSlide(hers)).includes('Phụ lục'));

      await t.tool('binh', 'doc_write', { id, ops: [{ insert: { first: true, type: 'heading', level: 1, text: 'Lời mới của Bình' } }] });
      await hers.until('the new heading adds a slide', async () => (await count(hers)) === `3 / ${n + 1}`);
      if (!(await onSlide(hers)).includes('Phụ lục')) throw new Error('the speaker lost the slide');
      await hers.click(bar('Thoát trình chiếu'));
      await hers.until('the document is back', () => hers.eval(() => !document.querySelector('.dp') && document.activeElement.getAttribute('aria-label') === 'Trình chiếu'));
      const after = (await t.tool('an', 'doc_read', { id })).markdown;
      if (!after.endsWith(markdown)) throw new Error('presenting changed the document');
    },
  },
  {
    name: 'Present: the presenter window shows the next slide and a clock, and drives the slides',
    people: { an: 'An' },
    async run(t) {
      const id = await t.page('an', 'tai-lieu-trong', 'Hai màn hình');
      await t.tool('an', 'doc_write', { id, ops: [{ markdown: { text: '# Một\n\nchữ một\n\n# Hai\n\nchữ hai\n\n# Ba', mode: 'replace' } }] });
      const an = await t.open('an', `/a/${id}`), hers = an.frame('Hai màn hình');
      await hers.see('chữ một');
      await start(hers);
      const { browser } = an, windows = async () => (await browser.send('Target.getTargets')).targetInfos.filter((x) => x.type === 'page' && x.url.startsWith('blob:') && x.browserContextId === an.context);
      await hers.click(bar('Màn hình người nói'));
      const [target] = await hers.until('the window opens', async () => { const w = await windows(); return w.length && w; });
      const { sessionId } = await browser.send('Target.attachToTarget', { targetId: target.targetId, flatten: true });
      const inside = async (expression) => (await browser.send('Runtime.evaluate', { expression, returnByValue: true }, sessionId)).result.value;
      await hers.until('the window shows the slides', async () => /Hai/.test(await inside('document.querySelector(".dp-next").textContent')) && /chữ một/.test(await inside('document.querySelector(".dp-now").textContent')));
      if (!/\d\d:\d\d/.test(await inside('document.querySelector(".dp-clock").textContent'))) throw new Error('no clock');
      await hers.until('the window has its look', () => inside('getComputedStyle(document.querySelector(".dp-next .dp-flow")).columnFill === "auto" && document.querySelector(".dp-next .dp-canvas").getBoundingClientRect().width > 50'));
      t.equal(await inside('origin'), 'null');
      t.equal(await hers.eval(() => Boolean(document.querySelector('.dp-side'))), false);
      await inside('document.querySelector("[data-go=next]").click()');
      await hers.until('the slides follow', async () => (await count(hers)) === '2 / 3');
      await hers.until('the window follows', async () => /Ba/.test(await inside('document.querySelector(".dp-next").textContent')));
      await hers.click(bar('Thoát trình chiếu'));
      await hers.until('the window closes', async () => !(await windows()).length);

      const alone = await t.open('an', (await t.api('an', 'GET', `/pages/${id}/frame-url`)).url);
      const pages = async () => Buffer.from((await alone.send('Page.printToPDF', { preferCSSPageSize: true })).data, 'base64').toString('latin1').match(/\/MediaBox \[[^\]]*\]/g);
      await alone.see('chữ một');
      const plain = await pages();
      await start(alone);
      t.equal(await pages(), Array(3).fill('/MediaBox [0 0 1440 810]'));
      await alone.press('Escape');
      await alone.until('the slides are gone', () => alone.eval(() => !document.querySelector('.dp')));
      t.equal(await pages(), plain);
    },
  },
  {
    name: 'Present: a visitor on a phone in the dark taps and swipes through every slide',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.page('an', 'tai-lieu-trong', 'Cho khách');
      await t.tool('an', 'doc_write', { id, ops: [{ markdown: { text: TEXT, mode: 'replace' } }] });
      const link = await t.publicLink('an', id);
      const visitor = await t.visitor(link, { phone: true, dark: true, width: 390, height: 844 }), out = visitor.frame('Cho khách');
      await out.see('Lời chào');
      await start(out);
      await settled(out);
      const n = await total(out), box = await out.box({ css: '.dp-stage' });
      const tap = (fx) => visitor.clickAt([box.x + box.w * fx, box.y + box.h / 2]);
      await tap(0.8);
      await out.until('a tap goes on', async () => (await count(out)) === `2 / ${n}`);
      await tap(0.2);
      await out.until('a tap goes back', async () => (await count(out)) === `1 / ${n}`);
      const y = box.y + box.h / 2, touch = (type, x) => visitor.send('Input.dispatchTouchEvent', { type, touchPoints: type === 'touchEnd' ? [] : [{ x, y }] });
      await touch('touchStart', box.x + box.w * 0.8);
      for (const f of [0.7, 0.6, 0.5, 0.4]) await touch('touchMove', box.x + box.w * f);
      await touch('touchEnd');
      await out.until('a swipe goes on', async () => (await count(out)) === `2 / ${n}`);
      await readAll(t, visitor, out);
      t.equal(await out.eval(() => document.documentElement.scrollWidth <= innerWidth), true);
      t.equal(await out.eval(() => { const b = document.querySelector('.dp-bar').getBoundingClientRect(); return b.left >= 0 && b.right <= innerWidth; }), true);
      await out.click(bar('Màn hình người nói'));
      await out.has({ css: '.dp-side .dp-next' });
      t.equal(await cut(out), []);
      await out.click(bar('Thoát trình chiếu'));
      await out.see('Lời chào');
    },
  },
  {
    name: 'Present: on a published site, and an embedded document leaves out names and suggestions',
    people: { an: 'An' },
    async run(t) {
      const inner = await t.page('an', 'tai-lieu-trong', 'Trang nhúng nhỏ'), id = await t.page('an', 'tai-lieu-trong', 'Trang chính');
      await t.tool('an', 'doc_write', { id: inner, ops: [{ markdown: { text: `- [ ] Việc nguồn (@${t.email('an').split('@')[0]}, 2026-12-31)\n\ngiữ lại`, mode: 'replace' } }] });
      await t.tool('an', 'doc_write', { id, ops: [{ markdown: { text: '# Một\n\nchữ một\n\n# Hai\n\nchữ hai', mode: 'replace' } }] });
      const source = await t.open('an', `/a/${inner}`), editor = source.frame('Trang nhúng nhỏ');
      await editor.see('giữ lại');
      await editor.click({ css: '.dc-side button', name: 'Đề xuất' });
      await editor.click('giữ lại');
      await source.press('End');
      await source.type(' THÊM');
      await editor.has({ css: 'ins.dc-sg' });

      const an = await t.open('an', `/a/${id}`), hers = an.frame('Trang chính');
      await hers.see('chữ hai');
      await hers.eval((page) => window.DocUI.live.send([{ op: 'set', coll: 'blocks', id: 'emb', data: { at: window.SheetEngine.keyBetween(Object.values(window.DocUI.state.blocks).map((b) => b.at).sort().at(-1), ''), type: 'embed', page } }]), inner);
      await start(hers);
      await an.press('End');
      const deep = hers.frame('Trang nhúng');
      await deep.see('Việc nguồn');
      await deep.until('the embedded document is plain', () => deep.eval(() => document.querySelector('#doc').classList.contains('dc-plain')));
      const paper = async (media) => an.send('Emulation.setEmulatedMedia', { media }, (await hers.session()).id);
      await paper('print');
      t.equal(await hers.eval(() => {
        const box = document.querySelector('.dp-flow .pe-box'), look = () => [getComputedStyle(box, '::before').content, getComputedStyle(box.querySelector('iframe')).display, box.offsetHeight > 300];
        const loaded = look();
        box.dataset.paper = 'Trang nhúng: X';
        const waiting = look();
        delete box.dataset.paper;
        return [loaded, waiting];
      }), [['none', 'block', true], ['"Trang nhúng: X"', 'none', false]]);
      await paper('');
      await hers.until('the slides are laid out for the screen again', () => hers.eval(() => !matchMedia('print').matches && new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(() => done(document.querySelector('.dp-count').textContent.endsWith('/ 3')))))));
      const read = await deep.eval(() => document.querySelector('#doc').innerText);
      if (!read.includes('giữ lại') || /THÊM|31\/12|Đã giao|An\b/.test(read)) throw new Error(`the embedded document shows ${read}`);

      await an.press('Home');
      await an.press('ArrowRight');
      await hers.until('the second slide', async () => (await onSlide(hers)).includes('chữ hai'));
      await t.tool('an', 'doc_write', { id, ops: [{ markdown: { text: '# Ba\n\nchữ ba\n\n# Bốn\n\nchữ bốn\n\n# Năm', mode: 'replace' } }] });
      await hers.until('a replaced document keeps the slide', async () => (await count(hers)) === '2 / 3' && (await onSlide(hers)).includes('chữ bốn'));

      await t.tool('an', 'site_write', { slug: 'trinh-chieu-e2e', title: 'Trang e2e', published: true, nav: [{ page_id: id }] });
      const visitor = await t.visitor('/s/trinh-chieu-e2e/'), out = visitor.frame('Trang chính');
      await out.see('chữ ba');
      await start(out);
      await visitor.press('ArrowRight');
      await out.until('the second slide', async () => (await count(out)) === '2 / 3' && (await onSlide(out)).includes('chữ bốn'));
    },
  },
  {
    name: 'Present: a tap on a poll moves on and chooses nothing, and an embedded page does not renumber the slides',
    people: { an: 'An' },
    async run(t) {
      const inner = await t.page('an', 'tai-lieu-trong', 'Trang trong'), id = await t.page('an', 'tai-lieu-trong', 'Có bình chọn');
      await t.tool('an', 'doc_write', { id, ops: [{ markdown: { text: '# Đầu\n\n# Hỏi\n\n> [!POLL results=now]\n> Họp ngày nào?\n> - Thứ hai của tuần sau\n> - Thứ ba của tuần sau\n\n# Hai\n\n# Ba\n\n# Bốn\n\nchữ bốn', mode: 'replace' } }] });
      const an = await t.open('an', `/a/${id}`), hers = an.frame('Có bình chọn');
      await hers.see('chữ bốn');
      await hers.eval((page) => window.DocUI.live.send([{ op: 'set', coll: 'blocks', id: 'emb', data: { at: window.SheetEngine.keyBetween(Object.values(window.DocUI.state.blocks).map((b) => b.at).sort().at(-1), ''), type: 'embed', page } }]), inner);
      await start(hers);
      const n = await total(hers);
      await an.press('ArrowRight');
      await hers.has({ css: '.dp-stage .dc-pollt' });
      await hers.click({ css: '.dp-stage .dc-pollt', name: 'Thứ ba của tuần sau' });
      await hers.until('the tap on the left moves back', async () => (await count(hers)) === `1 / ${n}`);
      for (const key of ['Home', 'ArrowRight', 'ArrowRight', 'ArrowRight', 'ArrowRight', 'End']) await an.press(key);
      await hers.frame('Trang nhúng').see('Bắt đầu viết ở đây.');
      t.equal(await count(hers), `${n} / ${n}`);
      await an.press('Escape');
      if (await hers.eval(() => Boolean(document.querySelector('.dp')))) await an.press('Escape');
      await hers.until('the document is back', () => hers.eval(() => !document.querySelector('.dp')));
      t.equal(await hers.eval(() => document.querySelectorAll('.dc-pollopt input:checked').length), 0);
    },
  },
];
