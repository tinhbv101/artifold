"use strict";

(() => {
  const ext = globalThis.browser ?? globalThis.chrome;
  const { fitImage, hostPattern, safeResultURL, request } = globalThis.ArtifoldLib;
  const $ = (id) => document.getElementById(id);
  const status = $("status");
  const buttons = [$("save-page"), $("save-selection"), $("save-shot")];
  const kindLabel = { doc: "Tài liệu", board: "Bảng trắng" };
  let settings = null;
  let searchTimer = 0;

  const say = (text, error = false) => {
    status.replaceChildren(text);
    status.classList.toggle("error", error);
  };

  const target = () => {
    if (document.querySelector('input[name="target"]:checked').value === "new") return { id: "", kind: "doc" };
    const opt = $("targets").selectedOptions[0];
    return opt ? { id: opt.value, kind: opt.dataset.kind } : null;
  };

  const refreshButtons = () => {
    const t = target();
    const board = t?.kind === "board";
    buttons[0].disabled = buttons[1].disabled = !t || board;
    buttons[2].disabled = !t;
    $("board-hint").hidden = !board;
  };

  async function search() {
    const list = $("targets");
    try {
      const q = encodeURIComponent($("search").value.trim());
      const { targets } = await request(settings, "/api/v1/clips/targets?q=" + q);
      list.replaceChildren(...targets.map((t) => {
        const o = new Option(t.title + " — " + (kindLabel[t.kind] || t.kind), t.id);
        o.dataset.kind = t.kind;
        return o;
      }));
      if (!targets.length) say("Không tìm thấy trang nào bạn được sửa");
    } catch (err) {
      say(err.message, true);
    }
    refreshButtons();
  }

  async function activeTab() {
    const [tab] = await ext.tabs.query({ active: true, currentWindow: true });
    if (!tab) throw new Error("Không tìm thấy thẻ đang mở");
    return tab;
  }

  async function extract(mode) {
    const tab = await activeTab();
    await ext.scripting.executeScript({ target: { tabId: tab.id }, files: ["extract.js"] });
    const [res] = await ext.scripting.executeScript({
      target: { tabId: tab.id },
      func: (m) => globalThis.ArtifoldExtract.extract(m),
      args: [mode],
    });
    const clip = res?.result;
    if (!clip?.markdown) throw new Error(mode === "selection" ? "Chưa chọn đoạn nào trên trang" : "Không đọc được nội dung trang");
    return clip;
  }

  function loadImage(src) {
    return new Promise((resolve, reject) => {
      const img = new Image();
      img.onload = () => resolve(img);
      img.onerror = () => reject(new Error("Không đọc được ảnh chụp"));
      img.src = src;
    });
  }

  async function screenshot() {
    const tab = await activeTab();
    const png = await ext.tabs.captureVisibleTab(tab.windowId, { format: "png" });
    const img = await loadImage(png);
    const canvas = document.createElement("canvas");
    const image = await fitImage(async ({ type, scale, quality }) => {
      if (type === "image/png" && scale === 1) return png;
      canvas.width = Math.max(1, Math.round(img.naturalWidth * scale));
      canvas.height = Math.max(1, Math.round(img.naturalHeight * scale));
      canvas.getContext("2d").drawImage(img, 0, 0, canvas.width, canvas.height);
      return canvas.toDataURL(type, quality);
    });
    if (!image) throw new Error("Ảnh chụp quá lớn, hãy thu nhỏ cửa sổ rồi thử lại");
    return { title: tab.title || "", url: tab.url || "", image };
  }

  async function save(make) {
    const t = target();
    if (!t) return say("Hãy chọn trang đích", true);
    buttons.forEach((b) => (b.disabled = true));
    say("Đang lưu…");
    try {
      const clip = await make();
      const out = await request(settings, "/api/v1/clips", { method: "POST", body: JSON.stringify({ target: t.id, ...clip }) });
      const href = safeResultURL(settings.origin, out.url);
      const done = document.createElement("span");
      done.append("Đã lưu. ");
      if (href) {
        const a = document.createElement("a");
        a.href = href;
        a.target = "_blank";
        a.rel = "noopener noreferrer";
        a.textContent = "Mở trang";
        done.append(a);
      }
      if (out.names_not_recorded?.length) done.append(" Không ghi tên người: " + out.names_not_recorded.join(", "));
      say(done);
    } catch (err) {
      say(err.message || "Không lưu được", true);
    }
    refreshButtons();
  }

  async function init() {
    const s = await ext.storage.local.get(["origin", "key"]);
    const ready = s.origin && s.key && (await ext.permissions.contains({ origins: [hostPattern(s.origin)] }));
    $("setup").hidden = Boolean(ready);
    $("main").hidden = !ready;
    if (!ready) return;
    settings = { origin: s.origin, key: s.key };
    refreshButtons();
  }

  $("open-options").addEventListener("click", () => ext.runtime.openOptionsPage());
  for (const r of document.querySelectorAll('input[name="target"]')) {
    r.addEventListener("change", () => {
      const existing = r.value === "existing";
      $("picker").hidden = !existing;
      if (existing && !$("targets").options.length) search();
      refreshButtons();
    });
  }
  $("search").addEventListener("input", () => {
    clearTimeout(searchTimer);
    searchTimer = setTimeout(search, 300);
  });
  $("targets").addEventListener("change", refreshButtons);
  $("save-page").addEventListener("click", () => save(() => extract("page")));
  $("save-selection").addEventListener("click", () => save(() => extract("selection")));
  $("save-shot").addEventListener("click", () => save(screenshot));
  init().catch((err) => say(err.message, true));
})();
