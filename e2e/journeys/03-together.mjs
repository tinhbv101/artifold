import { sleep } from '../browser.mjs';

async function pair(t, title, blocks) {
  const id = await t.page('an', 'tai-lieu-trong', title);
  await t.share('an', id, 'binh');
  await t.tool('an', 'doc_write', { id, ops: [{ markdown: { text: blocks, mode: 'replace' } }] });
  const an = await t.open('an', `/a/${id}`), binh = await t.open('binh', `/a/${id}`);
  return { id, an, binh, hers: an.frame(title), his: binh.frame(title) };
}
const read = (side) => side.eval(() => [...document.querySelectorAll('.dc-block')].map((b) => [...b.querySelectorAll('.dc-text, .dc-cell')].map((x) => x.textContent.replace(/\n$/, '')).join('|')));
async function both(t, { hers, his }, want) {
  for (const side of [hers, his]) {
    let got;
    await side.until(`never shows ${JSON.stringify(want)}`, async () => {
      got = JSON.stringify(await read(side));
      if (got !== JSON.stringify(want)) throw new Error(`it shows ${got}`);
      return true;
    });
  }
}
async function keys(page, text, ms = 25) {
  for (const ch of text) {
    await page.press(ch === ' ' ? 'Space' : ch);
    await sleep(ms);
  }
}
async function compose(page, ...steps) {
  for (const text of steps) {
    await page.send('Input.imeSetComposition', { text, selectionStart: text.length, selectionEnd: text.length });
    await sleep(120);
  }
  await page.send('Input.insertText', { text: steps.at(-1) });
}

export default [
  {
    name: 'Two people type in one paragraph and keep every word',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const side = await pair(t, 'Cùng một đoạn', 'giua'), { an, binh, hers, his } = side;
      await both(t, side, ['giua']);
      await hers.click({ css: '.dc-text' });
      await an.command('moveToBeginningOfDocument');
      await his.click({ css: '.dc-text' });
      await binh.command('moveToEndOfDocument');
      await Promise.all([keys(an, 'an types this at the start '), keys(binh, ' and binh types that at the end')]);
      await both(t, side, ['an types this at the start giua and binh types that at the end']);
      await Promise.all([keys(an, 'xyz abc ', 60), compose(binh, ' v', ' vi', ' việ', ' việt')]);
      await hers.see('việt');
      await his.see('abc');
      const now = (await read(hers))[0];
      t.equal([...now].sort().join(''), [...'an types this at the start xyz abc giua and binh types that at the end việt'].sort().join(''));
      await both(t, side, [now]);
      if (!now.endsWith(' at the end việt')) throw new Error(`the composed word is broken: ${now}`);
      await binh.press('Control+z');
      await both(t, side, [now.replace(' việt', '')]);
      await keys(an, 'q');
      await both(t, side, [now.replace(' việt', '').replace(' giua', ' qgiua')]);
    },
  },
  {
    name: 'Two people fill two cells of one table while a row is added',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const side = await pair(t, 'Bảng chung', '| a | b |\n| --- | --- |\n| c | d |'), { an, binh, hers, his } = side;
      await both(t, side, ['a|b|c|d']);
      await hers.click({ css: '.dc-cell', nth: 0 });
      await an.command('moveToEndOfDocument');
      await his.click({ css: '.dc-cell', nth: 3 });
      await binh.command('moveToEndOfDocument');
      await Promise.all([keys(an, ' first cell'), keys(binh, ' other cell')]);
      await both(t, side, ['a first cell|b|c|d other cell']);
      await Promise.all([hers.click('+ Hàng'), keys(binh, ' goes on typing here', 60)]);
      await both(t, side, ['a first cell|b|c|d other cell goes on typing here||']);
      await keys(binh, '!');
      await both(t, side, ['a first cell|b|c|d other cell goes on typing here!||']);
    },
  },
  {
    name: 'Words typed while the block is split or deleted are kept',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const side = await pair(t, 'Tách và xoá', 'dau duoi'), { an, binh, hers, his } = side;
      await both(t, side, ['dau duoi']);
      await hers.click({ css: '.dc-text' });
      await an.command('moveToBeginningOfDocument');
      for (let i = 0; i < 3; i++) await an.press('ArrowRight');
      await his.click({ css: '.dc-text' });
      await binh.command('moveToEndOfDocument');
      await Promise.all([keys(binh, ' typed on and on', 40), sleep(200).then(() => an.press('Enter'))]);
      const letters = (text) => [...text.replace(/\s/g, '')].sort().join('');
      const settled = (want) => hers.until(`the two sides never agree on ${want}`, async () => {
        const [a, b] = await Promise.all([read(hers), read(his)]);
        if (JSON.stringify(a) !== JSON.stringify(b) || letters(a.join('')) !== letters(want)) throw new Error(JSON.stringify([a, b]));
        return true;
      });
      await settled('dau duoi typed on and on');
      await hers.click({ css: '.dc-text', nth: 0 });
      await an.command('selectAll');
      await an.press('Backspace');
      await settled(' duoi' + (await read(hers)).slice(1).join('').replace(' duoi', ''));
      await his.click({ css: '.dc-text', nth: 1 });
      await binh.command('moveToEndOfDocument');
      await hers.click({ css: '.dc-text', nth: 1 });
      await an.command('moveToBeginningOfDocument');
      const rest = (await read(his)).join('');
      await Promise.all([keys(binh, 'KEPT WORDS', 40), sleep(150).then(() => an.press('Backspace'))]);
      await settled(rest + 'KEPT WORDS');
      await keys(binh, ' AND MORE');
      await settled(rest + 'KEPT WORDS AND MORE');
      await t.tool('an', 'doc_write', { id: side.id, ops: [{ markdown: { text: 'one\n\ntwo', mode: 'replace' } }] });
      await both(t, side, ['one', 'two']);
      await his.click({ css: '.dc-text', nth: 1 });
      await binh.command('moveToEndOfDocument');
      const { blocks } = await t.tool('an', 'doc_read', { id: side.id });
      await keys(binh, ' ab');
      await Promise.all([keys(binh, 'cdefghij', 30), t.tool('an', 'doc_write', { id: side.id, ops: [{ delete: blocks[1].id }] })]);
      await his.see('được giữ lại trong một khối mới');
      await keys(binh, 'k');
      await hers.until('the words typed after the delete are lost', async () => {
        const [a, b] = await Promise.all([read(hers), read(his)]);
        if (JSON.stringify(a) !== JSON.stringify(b) || a.length !== 2 || !/^(?!two).*jk$/.test(a[1])) throw new Error(JSON.stringify([a, b]));
        return true;
      });
    },
  },
  {
    name: 'A shortcut finished by a composed word keeps what the other person just typed',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const side = await pair(t, 'Gõ tắt', 'x'), { an, binh, hers, his } = side;
      await both(t, side, ['x']);
      await hers.click({ css: '.dc-text' });
      await an.command('selectAll');
      await an.press('-');
      await his.see('-');
      await an.send('Input.imeSetComposition', { text: ' ', selectionStart: 1, selectionEnd: 1 });
      await his.click({ css: '.dc-text' });
      await binh.command('moveToEndOfDocument');
      await keys(binh, 'REMOTE');
      await his.until('the words never reach the server', async () => JSON.stringify(await t.tool('an', 'doc_read', { id: side.id })).includes('REMOTE'));
      await sleep(500);
      await an.send('Input.insertText', { text: ' viec' });
      await hers.until('the words of the other person are gone', async () => {
        const [a, b] = await Promise.all([read(hers), read(his)]);
        if (JSON.stringify(a) !== JSON.stringify(b) || !a[0].includes('REMOTE') || !a[0].includes('viec')) throw new Error(JSON.stringify([a, b]));
        return true;
      });
    },
  },
  {
    name: 'Words typed in a block that someone joins to the one above are there once',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const side = await pair(t, 'Nối đoạn', 'dau \n\nduoi'), { an, binh, hers, his } = side;
      await both(t, side, ['dau', 'duoi']);
      await his.click({ css: '.dc-text', nth: 1 });
      await binh.command('moveToEndOfDocument');
      await hers.click({ css: '.dc-text', nth: 1 });
      await an.command('moveToBeginningOfDocument');
      await Promise.all([keys(binh, ' them', 15), sleep(40).then(() => an.press('Backspace'))]);
      await hers.until('the typed word is lost or doubled', async () => {
        const [a, b] = await Promise.all([read(hers), read(his)]);
        if (JSON.stringify(a) !== JSON.stringify(b) || a.join(' ').split('them').length !== 2 || a.join(' ').split('duoi').length !== 2) throw new Error(JSON.stringify([a, b]));
        return true;
      });
    },
  },
  {
    name: 'Someone who goes on typing while the block is split and joined again keeps the caret and every word',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const side = await pair(t, 'Gõ liền tay', 'dau duoi'), { an, binh, hers, his } = side;
      await both(t, side, ['dau duoi']);
      await his.click({ css: '.dc-text' });
      await binh.command('moveToEndOfDocument');
      await hers.click({ css: '.dc-text' });
      await an.command('moveToBeginningOfDocument');
      for (let i = 0; i < 3; i++) await an.press('ArrowRight');
      const first = ' alpha bravo charlie delta echo foxtrot golf', second = ' hotel india juliet kilo lima mike november';
      await Promise.all([keys(binh, first, 40), sleep(500).then(() => an.press('Enter'))]);
      await both(t, side, ['dau', ' duoi' + first]);
      await Promise.all([keys(binh, second, 40), sleep(500).then(() => an.press('Backspace'))]);
      await both(t, side, ['dau duoi' + first + second]);
      await binh.press('Enter');
      await keys(binh, 'end');
      await both(t, side, ['dau duoi' + first + second, 'end']);
    },
  },
  {
    name: 'The caret, a paste and an undo stay with their words when someone corrects, splits and joins around them',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const side = await pair(t, 'Con trỏ', 'mot hai xoa'), { an, binh, hers, his } = side;
      await both(t, side, ['mot hai xoa']);
      const toEnd = async (page, view, nth = 0) => {
        await view.click({ css: '.dc-text', nth });
        await page.command('moveToEndOfDocument');
      };
      const toStart = async (page, view, nth, right = 0) => {
        await view.click({ css: '.dc-text', nth });
        await page.command('moveToBeginningOfDocument');
        for (let i = 0; i < right; i++) await page.press('ArrowRight');
      };
      await toEnd(binh, his);
      await toEnd(an, hers);
      for (let i = 0; i < 2; i++) await an.press('Backspace');
      await keys(an, 'eo');
      await both(t, side, ['mot hai xeo']);
      await keys(binh, ' roi nhe');
      await both(t, side, ['mot hai xeo roi nhe']);
      await toStart(an, hers, 0, 4);
      await an.press('Enter');
      await an.press('Enter');
      await both(t, side, ['mot ', '', 'hai xeo roi nhe']);
      await keys(binh, ' ban');
      await both(t, side, ['mot ', '', 'hai xeo roi nhe ban']);
      await toStart(an, hers, 2);
      await an.press('Backspace');
      await toStart(an, hers, 1);
      await an.press('Backspace');
      await both(t, side, ['mot hai xeo roi nhe ban']);
      await keys(binh, 'g');
      await both(t, side, ['mot hai xeo roi nhe bang']);
      await sleep(1200);
      await keys(binh, ' cu');
      await both(t, side, ['mot hai xeo roi nhe bang cu']);
      await toStart(an, hers, 0, 4);
      await an.press('Enter');
      await both(t, side, ['mot ', 'hai xeo roi nhe bang cu']);
      await binh.press('Control+z');
      await both(t, side, ['mot ', 'hai xeo roi nhe bang']);
      await toStart(an, hers, 1, 4);
      await Promise.all([keys(binh, ' x', 10), an.press('Enter')]);
      await his.eval(() => {
        const data = new DataTransfer();
        data.setData('text/plain', 'A\nB');
        getSelection().anchorNode.parentElement.dispatchEvent(new ClipboardEvent('paste', { clipboardData: data, bubbles: true, cancelable: true }));
      });
      await both(t, side, ['mot ', 'hai ', 'xeo roi nhe bang xA', 'B']);
      await t.tool('an', 'doc_write', { id: side.id, ops: [{ markdown: { text: 'mot\n\nhai ba', mode: 'replace' } }] });
      await both(t, side, ['mot', 'hai ba']);
      await toEnd(binh, his, 1);
      await binh.send('Input.imeSetComposition', { text: ' vi', selectionStart: 3, selectionEnd: 3 });
      await toStart(an, hers, 1);
      await an.press('Backspace');
      await hers.until('the join never shows', async () => (await read(hers)).length === 1);
      await an.press('Enter');
      await hers.until('the split never shows', async () => (await read(hers)).length === 2);
      await sleep(500);
      await binh.send('Input.insertText', { text: ' việt' });
      await keys(binh, ' nam');
      await hers.see('ba việt nam');
      await his.see('ba việt nam');
    },
  },
  {
    name: 'The caret, a paste and an Enter of one person are undone and redone exactly',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const side = await pair(t, 'Hoàn tác', 'mot\n\nhai ba'), { an, hers } = side;
      const toStart = async (nth, right = 0) => {
        await hers.click({ css: '.dc-text', nth });
        await an.command('moveToBeginningOfDocument');
        for (let i = 0; i < right; i++) await an.press('ArrowRight');
      };
      const undo = () => an.press('Control+z'), redo = () => an.press('Control+Shift+z');
      const reset = async (text, want) => {
        await t.tool('an', 'doc_write', { id: side.id, ops: [{ markdown: { text, mode: 'replace' } }] });
        await both(t, side, want);
      };
      const walk = async (go, ...wants) => {
        for (const want of wants) {
          await go();
          await both(t, side, want);
        }
      };
      await both(t, side, ['mot', 'hai ba']);
      await toStart(0, 3);
      await keys(an, ' W1');
      await both(t, side, ['mot W1', 'hai ba']);
      await toStart(1);
      await an.press('Backspace');
      await hers.until('the join never shows', async () => (await read(hers)).length === 1);
      const [joined] = await read(hers);
      await both(t, side, [joined]);
      await walk(undo, ['mot W1', 'hai ba'], ['mot', 'hai ba']);
      await walk(redo, ['mot W1', 'hai ba'], [joined]);

      await reset('Mo dau. Ket thuc.', ['Mo dau. Ket thuc.']);
      await toStart(0, 8);
      await hers.eval(() => {
        const data = new DataTransfer();
        data.setData('text/plain', 'Dong mot.\nDong hai. ');
        getSelection().anchorNode.parentElement.dispatchEvent(new ClipboardEvent('paste', { clipboardData: data, bubbles: true, cancelable: true }));
      });
      const pasted = ['Mo dau. Dong mot.', 'Dong hai. Ket thuc.'];
      await both(t, side, pasted);
      await walk(undo, ['Mo dau. Ket thuc.']);
      await walk(redo, pasted);

      await reset('mot hai', ['mot hai']);
      await toStart(0, 4);
      await an.press('Enter');
      await both(t, side, ['mot ', 'hai']);
      await keys(an, 'MOI ');
      await both(t, side, ['mot ', 'MOI hai']);
      await walk(undo, ['mot ', 'hai'], ['mot hai']);
      await walk(redo, ['mot ', 'hai'], ['mot ', 'MOI hai']);

      await reset('mot', ['mot']);
      await toStart(0, 3);
      await keys(an, ' hai');
      await an.press('Enter');
      await both(t, side, ['mot hai', '']);
      await walk(undo, ['mot hai'], ['mot']);
      await keys(an, '!');
      await both(t, side, ['mot!']);
    },
  },
  {
    name: 'Words typed as the right to edit is taken away are named as lost',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const side = await pair(t, 'Mất quyền', 'chung'), { binh, his } = side;
      await both(t, side, ['chung']);
      await his.click({ css: '.dc-text' });
      await binh.command('moveToEndOfDocument');
      const lose = async (change, said) => {
        await his.eval(() => { window.said = ''; new MutationObserver(() => { window.said += [...document.querySelectorAll('.dc-toast, dialog')].map((n) => n.textContent).join(' ') + '\n'; }).observe(document.body, { subtree: true, childList: true, characterData: true }); });
        await Promise.all([keys(binh, 'abcdefghijklmnopqrstuvwxyzabcdefghijklmnopqrstuvwxyz', 40), sleep(300).then(change)]);
        await his.until('nobody says the words are lost', async () => said.test(await his.eval(() => window.said)));
      };
      await lose(() => t.share('an', side.id, 'binh', 'viewer'), /Không lưu được thay đổi|không còn sửa được/);
      await t.share('an', side.id, 'binh');
      await binh.goto(`/a/${side.id}`);
      await his.click({ css: '.dc-text' });
      await his.eval(() => { document.execCommand('insertText', false, 'z'); window.DocUI.live.revoke(); });
      await his.see('Bạn không còn sửa được trang này');
    },
  },
  {
    name: 'Two people edit one document at the same time',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.page('an', 'tai-lieu-trong', 'Biên bản chung');
      await t.share('an', id, 'binh');
      const an = await t.open('an', `/a/${id}`), binh = await t.open('binh', `/a/${id}`);
      const hers = an.frame('Biên bản chung'), his = binh.frame('Biên bản chung');
      await hers.click({ css: '.dc-text' });
      await an.command('selectAll');
      await an.type('Tiêu đề của An');
      await his.see('Tiêu đề của An');
      await his.click({ css: '.dc-text', nth: 1 });
      await binh.command('selectAll');
      await Promise.all([an.type(' và cả nhóm'), binh.type('Đoạn này do Bình viết')]);
      for (const side of [hers, his]) {
        await side.see('Tiêu đề của An và cả nhóm');
        await side.see('Đoạn này do Bình viết');
      }
      await his.see('An đang sửa');
      await hers.see('Bình đang sửa');
    },
  },
  {
    name: 'Two people move notes on one whiteboard and see each other',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.page('an', 'retro', 'Bảng chung');
      await t.share('an', id, 'binh');
      const an = await t.open('an', `/a/${id}`), binh = await t.open('binh', `/a/${id}`);
      const hers = an.frame('Bảng chung'), his = binh.frame('Bảng chung');
      await his.see('Họp đứng ngắn gọn');
      await hers.click('Ghi chú');
      await an.clickAt(await hers.spot(500, 440));
      await an.type('Từ An');
      await an.press('Escape');
      await his.see('Từ An');
      await his.click('Ghi chú');
      await binh.clickAt(await his.spot(700, 440));
      await binh.type('Từ Bình');
      await binh.press('Escape');
      await hers.see('Từ Bình');
      const [x, y] = await hers.spot(500, 440);
      const before = await his.box({ css: '.wb-el, [data-id]', name: 'Từ An' });
      await an.drag([x, y], [x - 200, y]);
      await his.until('the note never moves for Bình', async () => Math.abs((await his.box({ css: '.wb-el, [data-id]', name: 'Từ An' })).x - before.x) > 100);
    },
  },
  {
    name: 'A mention in a comment arrives as a notification that can be snoozed',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.html('an', 'Kế hoạch quý', '<h1>Kế hoạch</h1>');
      await t.share('an', id, 'binh', 'viewer');
      const an = await t.open('an', `/a/${id}`), binh = await t.open('binh', '/');
      await an.click({ css: '[data-details-toggle]' });
      await an.click({ css: '#comments textarea[name=body]' });
      await an.type('Nhờ @bin');
      await an.click(/^Bình · /);
      await an.type('xem giúp phần ngân sách');
      await an.click({ css: 'button', name: 'Bình luận' });
      await an.see('xem giúp phần ngân sách', { css: '#comments ul' });
      await binh.click(/^Hoạt động/);
      await binh.at('/activity');
      await binh.seeAfterReload('An nhắc bạn trong Kế hoạch quý');
      await binh.click(/An nhắc bạn trong/);
      await binh.at(/^\/a\//);
      await binh.see('xem giúp phần ngân sách', { css: '#comments' });
      await binh.fill({ css: 'textarea[name=body]' }, 'Đã xem, ổn rồi');
      await binh.click({ css: 'button', name: 'Bình luận' });
      await an.goto('/activity');
      await an.seeAfterReload('Bình bình luận trong');
      await binh.goto('/activity');
      await binh.click('Tuỳ chọn thông báo');
      await binh.click('Hoãn 1 giờ');
      await binh.see('Đã hoãn');
      await binh.gone('An nhắc bạn trong');
      await binh.click('Hiện lại ngay');
      await binh.see('An nhắc bạn trong');
      await binh.click('Góp ý của tôi');
      await binh.see('Kế hoạch quý');
    },
  },
  {
    name: 'A comment on a document block is answered and resolved',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.page('an', 'bien-ban-hop', 'Biên bản');
      await t.share('an', id, 'binh');
      const an = await t.open('an', `/a/${id}`), hers = an.frame('Biên bản');
      await hers.click({ css: '.dc-cbtn', nth: 1 });
      await hers.click({ css: 'textarea' });
      await an.type('Cần thêm số liệu @bin');
      await hers.click('Bình');
      await hers.click('Gửi');
      await hers.see('Cần thêm số liệu');
      const binh = await t.open('binh', '/activity');
      await binh.seeAfterReload('An nhắc bạn trong');
      await binh.click(/An nhắc bạn trong/);
      const his = binh.frame('Biên bản');
      await his.see('Cần thêm số liệu');
      await his.click({ css: 'textarea' });
      await binh.type('Mai mình bổ sung');
      await his.click('Gửi');
      await hers.see('Mai mình bổ sung');
      await hers.click('Đã xong');
      await his.has('Mở lại');
      await binh.goto(`/a/${id}?again`);
      await his.see('Biên bản họp');
      await his.gone('Cần thêm số liệu');
    },
  },
  {
    name: 'A review is requested and approved',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.html('an', 'Bài đăng', '<p>Nội dung</p>');
      await t.share('an', id, 'binh', 'viewer');
      const an = await t.open('an', `/a/${id}`);
      await an.click('Thao tác khác');
      await an.click({ within: '[data-more]', name: 'Duyệt' });
      await an.click(/^Bình /);
      await an.fill('Lời nhắn cho người duyệt', 'Đọc giúp mình nhé');
      await an.click('Gửi yêu cầu');
      await an.see('Chưa phản hồi');
      const binh = await t.open('binh', '/activity');
      await binh.click(/An nhờ bạn duyệt/);
      await binh.see('Đọc giúp mình nhé');
      await binh.click('Thao tác khác');
      await binh.click({ within: '[data-more]', name: 'Duyệt' });
      await binh.click({ css: 'label', name: 'Duyệt' });
      await binh.click('Gửi ý kiến');
      await binh.see('Đã duyệt', { css: '#review' });
      await an.reload();
      await an.has('Trạng thái duyệt: Đã duyệt');
    },
  },
];
