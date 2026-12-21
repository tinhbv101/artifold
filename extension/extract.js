"use strict";

globalThis.ArtifoldExtract = (() => {
  const MAX_BLOCKS = 900;
  const MAX_BYTES = 450 * 1024;
  const MAX_BLOCK_CHARS = 10000;
  const SKIP = new Set(["SCRIPT", "STYLE", "NOSCRIPT", "TEMPLATE", "FORM", "INPUT", "BUTTON", "SELECT", "TEXTAREA", "OPTION",
    "IFRAME", "FRAME", "OBJECT", "EMBED", "SVG", "CANVAS", "VIDEO", "AUDIO", "NAV", "ASIDE", "FOOTER", "DIALOG", "LINK", "META",
    "HEAD", "MATH", "MAP"]);
  const BLOCK = new Set(["P", "DIV", "SECTION", "ARTICLE", "MAIN", "HEADER", "FIGURE", "FIGCAPTION", "DL", "DT", "DD", "ADDRESS",
    "DETAILS", "SUMMARY", "CENTER", "TABLE", "THEAD", "TBODY", "TFOOT", "CAPTION", "BODY", "HTML"]);
  const LINK_SCHEMES = new Set(["http:", "https:", "mailto:"]);

  const escapeText = (s) => s.replace(/[\\`*_[\]()#+\-.!>|~<{}]/g, "\\$&");
  const escapeURL = (s) => s.replace(/[()\s\\]/g, (c) => "%" + c.charCodeAt(0).toString(16).toUpperCase().padStart(2, "0"));

  function absolute(href, base, schemes) {
    if (!href) return "";
    try {
      const u = new URL(href.trim(), base);
      return schemes.has(u.protocol) ? u.href : "";
    } catch {
      return "";
    }
  }

  function hidden(el) {
    if (el.getAttribute("hidden") !== null || el.getAttribute("aria-hidden") === "true") return true;
    return el.isConnected === true && typeof el.checkVisibility === "function" && !el.checkVisibility();
  }

  function textLength(node) {
    if (node.nodeType === 3) return node.nodeValue.trim().length;
    if (node.nodeType !== 1 && node.nodeType !== 11) return 0;
    if (node.nodeType === 1 && SKIP.has(node.nodeName.toUpperCase())) return 0;
    let n = 0;
    for (const c of node.childNodes) n += textLength(c);
    return n;
  }

  function collect(node, pred, out) {
    for (const c of node.childNodes) {
      if (c.nodeType !== 1 || SKIP.has(c.nodeName.toUpperCase())) continue;
      if (pred(c)) out.push(c);
      collect(c, pred, out);
    }
    return out;
  }

  function pickRoot(body) {
    const articles = collect(body, (el) => el.nodeName === "ARTICLE", []);
    if (articles.length) return articles.reduce((a, b) => (textLength(b) > textLength(a) ? b : a));
    return collect(body, (el) => el.nodeName === "MAIN", [])[0] ||
      collect(body, (el) => el.getAttribute("role") === "main", [])[0] || body;
  }

  function clamp(s) {
    if (s.length <= MAX_BLOCK_CHARS) return s;
    const cut = s.slice(0, MAX_BLOCK_CHARS);
    return /(^|[^\\])(\\\\)*\\$/.test(cut) ? cut.slice(0, -1) : cut;
  }

  function toMarkdown(root, base) {
    const blocks = [];
    let bytes = 0;
    let full = false;
    let buf = "";
    let prefix = "";
    let flushes = 0;
    const enc = new TextEncoder();

    const push = (s) => {
      if (full) return;
      const size = enc.encode(JSON.stringify(s)).length + 2;
      if (blocks.length >= MAX_BLOCKS || bytes + size > MAX_BYTES) {
        full = true;
        return;
      }
      blocks.push(s);
      bytes += size;
    };

    const flush = (quote) => {
      flushes++;
      const text = buf.split("\n").map((l) => l.replace(/[ \t\r\f\v]+/g, " ").trim()).filter(Boolean).join("\n");
      buf = "";
      if (!text) return;
      const p = prefix || (quote ? "> " : "");
      prefix = "";
      push(clamp(p + text.replaceAll("\n", "\n" + (quote ? "> " : ""))));
    };

    const wrap = (marker, el, ctx) => {
      const start = buf.length;
      const before = flushes;
      kids(el, ctx);
      if (flushes !== before) return;
      const inner = buf.slice(start);
      const m = inner.match(/^(\s*)([\s\S]*?)(\s*)$/);
      if (m[2]) buf = buf.slice(0, start) + m[1] + marker + m[2] + marker + m[3];
    };

    const kids = (el, ctx) => {
      for (const c of el.childNodes) {
        if (full) return;
        walk(c, ctx);
      }
    };

    const block = (el, ctx) => {
      flush(ctx.quote);
      kids(el, ctx);
      flush(ctx.quote);
    };

    function walk(node, ctx) {
      if (node.nodeType === 3) {
        buf += escapeText(node.nodeValue.replace(/\s+/g, " "));
        return;
      }
      if (node.nodeType === 11) return kids(node, ctx);
      if (node.nodeType !== 1 || SKIP.has(node.nodeName.toUpperCase()) || hidden(node)) return;
      const tag = node.nodeName.toUpperCase();
      const level = /^H([1-6])$/.exec(tag);
      if (level) {
        flush(ctx.quote);
        prefix = "#".repeat(Math.min(Number(level[1]), 3)) + " ";
        kids(node, ctx);
        flush(false);
        prefix = "";
        return;
      }
      switch (tag) {
        case "UL":
        case "OL":
          flush(ctx.quote);
          kids(node, { ...ctx, list: tag });
          flush(ctx.quote);
          return;
        case "LI":
          flush(ctx.quote);
          prefix = ctx.list === "OL" ? "1. " : "- ";
          kids(node, ctx);
          flush(ctx.quote);
          prefix = "";
          return;
        case "BLOCKQUOTE":
          return block(node, { ...ctx, quote: true });
        case "PRE": {
          flush(ctx.quote);
          const code = node.textContent.replace(/\n+$/, "").replace(/^(\s*)```\s*$/gm, "$1'''");
          if (code.trim()) push(clamp("```\n" + code) + "\n```");
          return;
        }
        case "HR":
          flush(ctx.quote);
          push("---");
          return;
        case "BR":
          buf += "\n";
          return;
        case "TR": {
          flush(ctx.quote);
          const cells = [];
          for (const c of node.childNodes) {
            if (c.nodeType !== 1 || (c.nodeName !== "TD" && c.nodeName !== "TH")) continue;
            kids(c, ctx);
            const cell = buf.replace(/\s+/g, " ").trim();
            buf = "";
            if (cell) cells.push(cell);
          }
          buf = cells.join(" · ");
          flush(ctx.quote);
          return;
        }
        case "STRONG":
        case "B":
          return wrap("**", node, ctx);
        case "EM":
        case "I":
          return wrap("*", node, ctx);
        case "A": {
          const href = ctx.link ? "" : absolute(node.getAttribute("href"), base, LINK_SCHEMES);
          if (!href) return kids(node, ctx);
          const start = buf.length;
          const before = flushes;
          kids(node, { ...ctx, link: true });
          if (flushes !== before) return;
          const inner = buf.slice(start).trim();
          buf = buf.slice(0, start) + (inner ? "[" + inner + "](" + escapeURL(href) + ")" : "");
          return;
        }
        case "IMG": {
          const src = absolute(node.getAttribute("src"), base, new Set(["http:", "https:"]));
          if (!src) return;
          const alt = (node.getAttribute("alt") || "").replace(/\s+/g, " ").trim();
          const label = escapeText(alt ? "Ảnh: " + alt : "Ảnh");
          buf += ctx.link ? label : "[" + label + "](" + escapeURL(src) + ")";
          return;
        }
      }
      if (BLOCK.has(tag)) return block(node, ctx);
      kids(node, ctx);
    }

    walk(root, {});
    flush(false);
    return blocks.join("\n\n");
  }

  function extract(mode) {
    const base = document.baseURI;
    let markdown = "";
    if (mode === "selection") {
      const sel = getSelection();
      const parts = [];
      for (let i = 0; sel && !sel.isCollapsed && i < sel.rangeCount; i++) {
        const md = toMarkdown(sel.getRangeAt(i).cloneContents(), base);
        if (md) parts.push(md);
      }
      markdown = parts.join("\n\n");
    } else {
      markdown = toMarkdown(pickRoot(document.body), base);
    }
    return { title: document.title, url: location.href, markdown };
  }

  return { toMarkdown, pickRoot, extract, escapeText, MAX_BLOCKS, MAX_BYTES };
})();
void 0;
