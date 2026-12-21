import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

const src = readFileSync(new URL("../extract.js", import.meta.url), "utf8");

function load(globals = {}) {
  const ctx = vm.createContext({ URL, TextEncoder, ...globals });
  vm.runInContext(src, ctx);
  return ctx.ArtifoldExtract;
}

function h(tag, attrs, ...kids) {
  const el = {
    nodeType: 1,
    nodeName: tag.toUpperCase(),
    attrs: attrs || {},
    childNodes: [],
    getAttribute(n) { return n in this.attrs ? this.attrs[n] : null; },
    get textContent() { return this.childNodes.map((c) => c.textContent).join(""); },
  };
  for (const k of kids) {
    el.childNodes.push(typeof k === "string" ? { nodeType: 3, nodeName: "#text", nodeValue: k, textContent: k } : k);
  }
  return el;
}

const base = "https://example.test/blog/post";

test("keeps headings, paragraphs, lists and safe links; drops scripts, styles, forms and nav", () => {
  const { toMarkdown } = load();
  const body = h("body", null,
    h("nav", null, h("a", { href: "/" }, "Trang chủ")),
    h("h1", null, "Tiêu đề"),
    h("script", null, "alert(1)"),
    h("style", null, "p{}"),
    h("p", null, "Xem ", h("a", { href: "../x" }, "bài khác"), " và ", h("a", { href: "javascript:alert(1)" }, "mồi"), "."),
    h("form", null, h("input", { value: "bí mật" }), "Gửi"),
    h("ul", null, h("li", null, "một"), h("li", null, h("strong", null, "hai"))),
    h("ol", null, h("li", null, "ba")),
    h("p", null, h("a", { href: "mailto:a@example.test" }, "thư")),
  );
  assert.equal(toMarkdown(body, base),
    "# Tiêu đề\n\n" +
    "Xem [bài khác](https://example.test/x) và mồi\\.\n\n" +
    "- một\n\n- **hai**\n\n1. ba\n\n" +
    "[thư](mailto:a@example.test)");
});

test("escapes Markdown in page text so it stays text", () => {
  const { toMarkdown } = load();
  const body = h("body", null, h("p", null, "# không phải tiêu đề"), h("p", null, "1. a*b* [x](javascript:y) `c`"), h("p", null, "- không phải mục"));
  assert.equal(toMarkdown(body, base),
    "\\# không phải tiêu đề\n\n1\\. a\\*b\\* \\[x\\]\\(javascript:y\\) \\`c\\`\n\n\\- không phải mục");
});

test("images become links to absolute http(s) URLs or are dropped", () => {
  const { toMarkdown } = load();
  const body = h("body", null,
    h("p", null, h("img", { src: "/a (1).png", alt: "Biểu đồ" })),
    h("p", null, h("img", { src: "data:image/png;base64,AAAA", alt: "nhúng" }), "chữ"),
    h("p", null, h("a", { href: "https://example.test/z" }, h("img", { src: "/z.png", alt: "" }))));
  assert.equal(toMarkdown(body, base),
    "[Ảnh: Biểu đồ](https://example.test/a%20%281%29.png)\n\nchữ\n\n[Ảnh](https://example.test/z)");
});

test("code blocks keep their text and cannot close the fence early", () => {
  const { toMarkdown } = load();
  const body = h("body", null, h("pre", null, "a *b*\n```\nc"));
  assert.equal(toMarkdown(body, base), "```\na *b*\n'''\nc\n```");
});

test("picks the longest article, then main, then body; skips hidden parts", () => {
  const { pickRoot } = load();
  const short = h("article", null, "ngắn");
  const long = h("article", null, "dài hơn nhiều");
  const main = h("main", null, short, long);
  const body = h("body", null, main);
  assert.equal(pickRoot(body), long);
  assert.equal(pickRoot(h("body", null, h("div", null, h("main", null, "x")))).nodeName, "MAIN");
  assert.equal(pickRoot(h("body", null, h("div", { role: "main" }, "x"))).getAttribute("role"), "main");
  const plain = h("body", null, "x");
  assert.equal(pickRoot(plain), plain);
  const { toMarkdown } = load();
  assert.equal(toMarkdown(h("body", null, h("p", { hidden: "" }, "ẩn"), h("p", { "aria-hidden": "true" }, "ẩn"), h("p", null, "hiện")), base), "hiện");
});

test("caps the number of blocks and the size of the result", () => {
  const { toMarkdown, MAX_BLOCKS, MAX_BYTES } = load();
  const many = h("body", null, ...Array.from({ length: MAX_BLOCKS + 50 }, (_, i) => h("p", null, "đoạn " + i)));
  assert.equal(toMarkdown(many, base).split("\n\n").length, MAX_BLOCKS);
  const big = h("body", null, ...Array.from({ length: 200 }, () => h("p", null, "ư".repeat(5000))));
  assert.ok(new TextEncoder().encode(toMarkdown(big, base)).length <= MAX_BYTES);
});

test("extract reads the page or the selection", () => {
  const article = h("article", null, h("p", null, "nội dung"));
  const body = h("body", null, article);
  const fragment = { nodeType: 11, nodeName: "#document-fragment", childNodes: [h("p", null, "đoạn chọn")] };
  const selection = { rangeCount: 1, isCollapsed: false, getRangeAt: () => ({ cloneContents: () => fragment }) };
  const document = { body, title: "Bài", baseURI: base };
  const { extract } = load({ document, location: { href: base }, getSelection: () => selection });
  assert.deepEqual({ ...extract("page") }, { title: "Bài", url: base, markdown: "nội dung" });
  assert.equal(extract("selection").markdown, "đoạn chọn");
  const none = load({ document, location: { href: base }, getSelection: () => ({ rangeCount: 0, isCollapsed: true }) });
  assert.equal(none.extract("selection").markdown, "");
});

test("list items keep their marker when they wrap paragraphs; empty headings leak nothing", () => {
  const { toMarkdown } = load();
  const body = h("body", null,
    h("ul", null, h("li", null, h("p", null, "một")), h("li", null, h("p", null, "hai"))),
    h("h2", null),
    h("p", null, "sau"),
    { ...h("svg", null, h("title", null, "biểu tượng")), nodeName: "svg" });
  assert.equal(toMarkdown(body, base), "- một\n\n- hai\n\nsau");
});

test("the JSON-encoded size stays under the cap even with heavy escaping", () => {
  const { toMarkdown, MAX_BYTES } = load();
  const body = h("body", null, ...Array.from({ length: 200 }, () => h("p", null, "\\.".repeat(2000))));
  assert.ok(new TextEncoder().encode(JSON.stringify(toMarkdown(body, base))).length <= MAX_BYTES);
});
