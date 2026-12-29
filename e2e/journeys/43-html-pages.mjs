import { sleep } from '../browser.mjs';

const IMAGE = 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+M8AAAMBAQDJ/pLvAAAAAElFTkSuQmCC';
const html = (text, app) => `<!doctype html><meta charset="utf-8"><p>${text}</p><textarea></textarea><a href="${app}/login">Ra ngoài</a> <a target="_blank" href="${app}/login">Thẻ mới</a> <a href="hai.html">Trang hai</a><div style="height:3000px"></div>`;
const publish = async (t, text) => (await t.tool('an', 'publish', { title: 'Trang tay', files: [
  { path: 'index.html', content: html(text, t.stack.app) }, { path: 'hai.html', content: '<p>Đây là trang hai</p>' }, { path: 'logo.png', content: IMAGE, encoding: 'base64' }] })).id;
const later = (page, minutes) => page.eval((ms) => {
  const real = Date.now;
  Date.now = () => real() + ms;
  window.dispatchEvent(new Event('focus'));
}, minutes * 60000);
async function newTab(page, act) {
  const tabs = async () => (await page.browser.send('Target.getTargets')).targetInfos.filter((x) => x.type === 'page' && x.browserContextId === page.context);
  const before = (await tabs()).map((x) => x.targetId);
  await act();
  const { targetId } = await page.until('no new tab opened', async () => (await tabs()).find((x) => !before.includes(x.targetId)));
  const { sessionId } = await page.browser.send('Target.attachToTarget', { targetId, flatten: true });
  const whole = () => location.pathname === '/login' && origin !== 'null' && Boolean(localStorage) && document.body.innerText.length > 0;
  await page.until('the new tab is not a normal page', async () => (await page.browser.send('Runtime.evaluate', { expression: `(${whole})()`, returnByValue: true }, sessionId)).result.value);
  await page.browser.send('Target.closeTarget', { targetId });
}

export default [
  {
    name: 'HTML page: an open tab keeps its place, its typed text and its images, and says when the page has a new version',
    people: { an: 'An' },
    async run(t) {
      const id = await publish(t, 'Bản một');
      const visitor = await t.visitor(await t.publicLink('an', id)), an = await t.open('an', `/a/${id}`);
      for (const page of [an, visitor]) {
        const frame = page.frame('Trang tay');
        await frame.see('Bản một');
        await frame.eval(() => { document.querySelector('textarea').value = 'chữ đang gõ'; scrollTo(0, 500); });
        await later(page, 20);
        await sleep(700);
        t.equal(await frame.eval(() => [document.querySelector('textarea').value, scrollY]), ['chữ đang gõ', 500]);
        await page.gone('Trang này có phiên bản mới');
        await later(page, 13 * 60);
        await page.see('Trang mở đã lâu');
        t.equal(await frame.eval(() => [document.querySelector('textarea').value, scrollY]), ['chữ đang gõ', 500]);
      }
      await t.tool('an', 'update', { id, base_version: 1, files: [{ path: 'index.html', content: html('Bản hai', t.stack.app) }], keep: ['hai.html', 'logo.png'] });
      for (const page of [an, visitor]) {
        const frame = page.frame('Trang tay');
        await later(page, 1);
        await page.see('Trang này có phiên bản mới');
        await page.gone('Trang mở đã lâu');
        t.equal(await frame.eval(() => document.querySelector('textarea').value), 'chữ đang gõ');
        await page.click('Tải lại');
        await page.frame('Trang tay').see('Bản hai');
        await page.gone('Trang này có phiên bản mới');
      }
    },
  },
  {
    name: 'HTML page: links that leave the page open whole in a new tab and links between its files stay',
    people: { an: 'An' },
    async run(t) {
      const id = await publish(t, 'Có liên kết');
      const visitor = await t.visitor(await t.publicLink('an', id)), frame = visitor.frame('Trang tay');
      for (const name of ['Ra ngoài', 'Thẻ mới']) {
        await newTab(visitor, () => frame.click(name));
        await frame.see('Có liên kết');
      }
      await frame.click('Trang hai');
      await frame.see('Đây là trang hai');
    },
  },
];
