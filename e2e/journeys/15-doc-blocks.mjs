const TEXT = `# Mở đầu

> [!WARNING]
> Coi chừng nước nóng

## Phụ lục <!-- fold:closed -->

chữ trong phụ lục

## Sau phụ lục

\`\`\`go
func main() { return 1 }
\`\`\`

\`\`\`mermaid
flowchart LR
A[Viết]-->B[Duyệt]
\`\`\`

\`\`\`math
\\frac{\\text{Diện tích}}{2}
\`\`\`

\`\`\`math
\\frac{a
\`\`\``;

const height = (frame, words) => frame.eval((w) => [...document.querySelectorAll('.dc-block')].find((n) => n.textContent.includes(w))?.getBoundingClientRect().height ?? -1, words);
const painted = (frame, name) => frame.eval((n) => CSS.highlights?.get(n)?.size ?? 0, name);

export default [
  {
    name: 'Document blocks: callouts, folding sections, code colours, diagrams and formulas',
    people: { an: 'An', binh: 'Bình' },
    async run(t) {
      const id = await t.page('an', 'tai-lieu-trong', 'Hướng dẫn máy');
      await t.tool('an', 'doc_write', { id, ops: [{ markdown: { text: TEXT, mode: 'replace' } }] });
      await t.share('an', id, 'binh', 'viewer');
      const link = await t.publicLink('an', id);

      const an = await t.open('an', `/a/${id}`), hers = an.frame('Hướng dẫn máy');
      const binh = await t.open('binh', `/a/${id}`, { phone: true, width: 390, height: 844, dark: true }), his = binh.frame('Hướng dẫn máy');
      const visitor = await t.visitor(link), out = visitor.frame('Hướng dẫn máy');
      for (const side of [hers, his, out]) {
        await side.see('Cảnh báo', { css: '.dc-tone' });
        await side.see('Coi chừng nước nóng');
        await side.counts('.dc-out svg', 1);
        await side.counts('.dc-out math', 1);
        await side.see('Công thức có lỗi', { css: '.dc-drawnote' });
        await side.see('\\frac{a');
        await side.until('the code has colours', async () => await painted(side, 'dc-keyword') > 0);
        t.equal(await side.eval(() => document.querySelectorAll('.dc-code .dc-text *').length), 0);
        t.equal(await side.eval(() => document.documentElement.scrollWidth <= innerWidth), true);
        t.equal(await height(side, 'chữ trong phụ lục'), 0);
      }
      await his.counts('.dc-nosource', 2);

      await his.click('Đóng hoặc mở mục này');
      await his.until('the section opens', async () => await height(his, 'chữ trong phụ lục') > 0);
      t.equal(await height(hers, 'chữ trong phụ lục'), 0);

      const { blocks } = await t.tool('an', 'doc_read', { id });
      t.equal(blocks.find((b) => b.text === 'Phụ lục').fold, 'closed');
      const inside = blocks.find((b) => b.text === 'chữ trong phụ lục').id;
      const linked = await t.open('an', `/a/${id}#block=${inside}`), there = linked.frame('Hướng dẫn máy');
      await there.until('a link opens the section it leads to', async () => await height(there, 'chữ trong phụ lục') > 0);

      await hers.click({ css: '.dc-code[data-lang=go] .dc-text' });
      await an.press('End');
      await an.type(' // xong');
      await his.see('// xong');
      await hers.until('the new comment has its colour', async () => await painted(hers, 'dc-comment') > 0);
      await hers.click({ css: '.dc-code[data-lang=mermaid] .dc-text' });
      await an.command('selectAll');
      await an.type('flowchart LR\nA-->B\nB-->C[Xong]');
      await his.see('Xong', { css: '.dc-out svg' });

      await hers.click({ css: '.dc-quote .dc-text' });
      await hers.until('the toolbar follows the caret', () => hers.eval(() => document.querySelector('.dc-type').value === 'q-warning'));
      await hers.set('Loại khối', 'Khung: Mẹo');
      await his.see('Mẹo', { css: '.dc-tone' });
      const { markdown } = await t.tool('an', 'doc_read', { id });
      for (const want of ['> [!TIP]\n> Coi chừng nước nóng', '## Phụ lục <!-- fold:closed -->', '```go', '// xong', '```mermaid\nflowchart LR\nA-->B\nB-->C[Xong]']) {
        if (!markdown.includes(want)) throw new Error(`Markdown lacks ${want}: ${markdown}`);
      }
    },
  },
];
