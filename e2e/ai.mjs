import { createServer } from 'node:https';

const words = (s) => new Set(s.normalize('NFD').replace(/\p{M}/gu, '').toLowerCase().match(/[a-z]{3,}/g) ?? []);

function embed(text) {
  const v = new Array(64).fill(0.001);
  for (const w of words(text)) {
    let h = 7;
    for (const c of w) h = (h * 31 + c.charCodeAt(0)) % 64;
    v[h] += 1;
  }
  return v;
}

const answers = [
  [/Tóm tắt trang/, () => 'Tổng quan của trợ lý giả.\n- Ý chính thứ nhất\n- Ý chính thứ hai'],
  [/mã Mermaid/, () => 'flowchart TD\nA[Nhận đơn] --> B[Kiểm tra]\nB --> C[Giao hàng]'],
  [/công thức bảng tính/, () => '=SUM(B2:B4)'],
  [/Viết lại văn bản/, () => 'Câu này đã được trợ lý viết lại.'],
];

export async function fakeAI({ key, cert }) {
  const seen = [];
  const server = createServer({ key, cert }, async (req, res) => {
    let raw = '';
    for await (const chunk of req) raw += chunk;
    const body = JSON.parse(raw || '{}');
    seen.push({ path: req.url, auth: req.headers.authorization, body });
    if (req.url.endsWith('/embeddings')) {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ data: body.input.map((text, index) => ({ index, embedding: embed(text) })) }));
      return;
    }
    const system = body.messages.find((m) => m.role === 'system')?.content ?? '';
    const text = answers.find(([re]) => re.test(system))?.[1]() ?? 'Trợ lý giả trả lời từ các trang của bạn.';
    res.writeHead(200, { 'Content-Type': 'text/event-stream' });
    for (const piece of text.match(/[\s\S]{1,12}/gu)) {
      res.write(`data: ${JSON.stringify({ choices: [{ index: 0, delta: { content: piece } }] })}\n\n`);
    }
    res.end('data: [DONE]\n\n');
  });
  await new Promise((ok) => server.listen(0, '127.0.0.1', ok));
  return { url: `https://127.0.0.1:${server.address().port}/v1`, seen, close: () => { server.closeAllConnections(); server.close(); } };
}
