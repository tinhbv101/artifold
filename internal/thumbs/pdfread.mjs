import * as pdfjs from './pdf.mjs';

const { maxPages, maxChars } = document.body.dataset;

async function read() {
  pdfjs.GlobalWorkerOptions.workerSrc = new URL('worker.mjs', location.href).href;
  const doc = await pdfjs.getDocument({ url: new URL('raw', location.href).href, isEvalSupported: false, enableXfa: false, disableRange: true }).promise;
  const pages = [];
  let left = Number(maxChars);
  for (let n = 1; n <= Math.min(doc.numPages, Number(maxPages)) && left > 0; n++) {
    let text = '';
    try {
      const page = await doc.getPage(n);
      const { items } = await page.getTextContent();
      text = items.map((it) => (it.str ?? '') + (it.hasEOL ? '\n' : '')).join('').slice(0, left);
      page.cleanup();
    } catch (err) {
      console.error(`page ${n}: ${err?.name}`);
    }
    left -= text.length;
    pages.push(text);
  }
  return { pages };
}

const result = await read().catch((err) => ({ error: String(err?.name || 'Error') }));
await fetch('done', { method: 'POST', body: JSON.stringify(result) });
