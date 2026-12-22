(function () {
  "use strict";
  var loc = function (s) { var a = arguments; return String((globalThis.TP_I18N || {})[s] ?? s).replace(/\{(\d+)\}/g, function (m, i) { return +i + 1 < a.length ? a[+i + 1] : m; }); };
  var POLL_MS = 1000;
  var KIND = { doc: loc("Tài liệu"), sheet: loc("Bảng tính"), board: loc("Bảng trắng") };
  var STATE = { running: loc("Đang nhập"), done: loc("Đã nhập xong"), failed: loc("Nhập thất bại"), canceled: loc("Đã dừng nhập") };

  function toast(text) {
    window.dispatchEvent(new CustomEvent("toast", { detail: String(text) }));
  }

  function csrf() {
    var m = document.querySelector('meta[name="csrf-token"]');
    return m ? m.content : "";
  }

  async function call(method, url, body) {
    var res = await fetch(url, {
      method: method,
      body: body,
      headers: { "X-CSRF-Token": csrf(), "X-Requested-With": "fetch" },
    });
    var data = await res.json().catch(function () { return {}; });
    if (!res.ok) throw Object.assign(new Error(data.error || loc("Nhập tệp thất bại")), { status: res.status });
    return data;
  }

  function item(text, href) {
    var li = document.createElement("li");
    if (href) {
      var a = document.createElement("a");
      a.href = href;
      a.textContent = text;
      a.className = "underline";
      li.appendChild(a);
    } else {
      li.textContent = text;
    }
    return li;
  }

  function init(dlg) {
    var form = document.getElementById("import-form");
    var input = document.getElementById("import-file");
    var picked = document.getElementById("import-picked");
    var bar = document.getElementById("import-bar");
    var state = document.getElementById("import-state");
    var progress = document.getElementById("import-progress");
    var summary = document.getElementById("import-summary");
    var created = document.getElementById("import-created");
    var skipped = document.getElementById("import-skipped");
    var skippedTitle = document.getElementById("import-skipped-title");
    var cancel = dlg.querySelector("[data-import-cancel]");
    var submit = dlg.querySelector("[data-import-submit]");
    var max = Number(dlg.dataset.max) || 0;
    var timer = null;
    document.getElementById("import-limit").textContent = loc("Tối đa {0} MB", Math.floor(max / 1048576));

    function render(st) {
      var running = st.state === "running";
      progress.hidden = false;
      bar.max = Math.max(1, st.total || 0);
      bar.value = st.done || 0;
      state.textContent = (STATE[st.state] || st.state) + " · " + (st.done || 0) + "/" + (st.total || 0) +
        (st.format ? " · " + st.format : "") + (st.error ? " · " + st.error : "");
      cancel.hidden = !running;
      submit.disabled = running;
      created.replaceChildren();
      skipped.replaceChildren();
      (st.created || []).forEach(function (c) {
        created.appendChild(item(c.title + " (" + (KIND[c.kind] || c.kind) + ")", "/a/" + encodeURIComponent(c.id)));
      });
      (st.skipped || []).forEach(function (s) { skipped.appendChild(item(s.name + ": " + s.reason)); });
      skippedTitle.hidden = !(st.skipped || []).length;
      summary.hidden = !(st.created || []).length && !(st.skipped || []).length;
      clearTimeout(timer);
      if (running) {
        timer = setTimeout(poll, POLL_MS);
      } else if ((st.created || []).length) {
        var rows = document.getElementById("rows");
        if (rows && window.htmx) window.htmx.trigger(rows, "refresh");
      }
    }

    async function poll() {
      try {
        render(await call("GET", "/import"));
      } catch (err) {
        if (err.status !== 404) toast(err.message);
      }
    }

    document.querySelectorAll("[data-import-open]").forEach(function (b) {
      b.addEventListener("click", function () {
        dlg.showModal();
        poll();
      });
    });
    dlg.querySelector("[data-import-close]").addEventListener("click", function () {
      clearTimeout(timer);
      dlg.close();
    });
    dlg.addEventListener("close", function () { clearTimeout(timer); });
    input.addEventListener("change", function () {
      picked.textContent = input.files.length ? input.files[0].name : loc("Chọn tệp");
    });
    cancel.addEventListener("click", async function () {
      try {
        render(await call("POST", "/import/cancel"));
      } catch (err) {
        toast(err.message);
      }
    });
    form.addEventListener("submit", async function (e) {
      e.preventDefault();
      var f = input.files[0];
      if (!f) return toast(loc("Hãy chọn một tệp"));
      if (max && f.size > max) return toast(loc("Tệp quá lớn (tối đa {0} MB)", Math.floor(max / 1048576)));
      var fd = new FormData();
      fd.append("file", f, f.name);
      submit.disabled = true;
      try {
        var asDb = document.getElementById("import-as-db");
        render(await call("POST", asDb && asDb.checked ? "/import?as=db" : "/import", fd));
      } catch (err) {
        submit.disabled = false;
        toast(err.message);
      }
    });
  }

  document.addEventListener("DOMContentLoaded", function () {
    var dlg = document.getElementById("import-dialog");
    if (dlg) init(dlg);
  });
})();
