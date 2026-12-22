(function () {
  "use strict";
  var loc = function (s) { var a = arguments; return String((globalThis.TP_I18N || {})[s] ?? s).replace(/\{(\d+)\}/g, function (m, i) { return +i + 1 < a.length ? a[+i + 1] : m; }); };
  var FRAME_TASKS = ["board", "continue", "rewrite", "shorten", "translate", "formula", "ask", "cluster"];
  var MAX_INPUT = 20000, MAX_INFLIGHT = 2;
  var CANCELLED = loc("Đã huỷ yêu cầu AI.");

  function toast(text) {
    window.dispatchEvent(new CustomEvent("toast", { detail: String(text) }));
  }

  function csrf() {
    var m = document.querySelector('meta[name="csrf-token"]');
    return m ? m.content : "";
  }

  function headers(token) {
    return { "Content-Type": "application/json", "X-CSRF-Token": token || "", "X-Requested-With": "fetch" };
  }

  async function run(url, task, onText, opts) {
    opts = opts || {};
    var res = await (opts.fetch || fetch)(url, { method: "POST", body: JSON.stringify(task), signal: opts.signal, headers: headers(opts.token) });
    if (!res.ok) throw new Error(String(await res.text()).trim() || loc("Trợ lý AI đang lỗi, hãy thử lại."));
    var reader = res.body.getReader(), dec = new TextDecoder(), buf = "", text = "";
    for (;;) {
      var r = await reader.read();
      if (r.done) break;
      buf += dec.decode(r.value, { stream: true });
      var lines = buf.split("\n");
      buf = lines.pop();
      for (var i = 0; i < lines.length; i++) {
        if (!lines[i].trim()) continue;
        var m = JSON.parse(lines[i]);
        if (typeof m.t === "string") {
          text += m.t;
          if (onText) onText(text);
        } else if (typeof m.error === "string") {
          throw new Error(m.error);
        } else if (m.done === true) {
          return text;
        }
      }
    }
    throw new Error(loc("Kết nối tới trợ lý AI bị ngắt, hãy thử lại."));
  }

  async function reply(url, opts) {
    opts = opts || {};
    var res = await (opts.fetch || fetch)(url, { method: "POST", body: "{}", headers: headers(opts.token) });
    if (!res.ok) throw new Error(String(await res.text()).trim() || loc("Trợ lý AI đang lỗi, hãy thử lại."));
  }

  function validFrameRequest(d) {
    return Boolean(d) && d.k === "ai-open" && typeof d.rid === "string" && /^[A-Za-z0-9_-]{1,40}$/.test(d.rid) &&
      FRAME_TASKS.indexOf(d.task) >= 0 && typeof d.input === "string" && d.input.length > 0 && d.input.length <= MAX_INPUT &&
      (d.lang === undefined || (typeof d.lang === "string" && d.lang.length <= 40));
  }

  function bridge(frame, url, deps) {
    var inflight = 0, asking = false;
    var post = function (m) { if (frame.contentWindow) frame.contentWindow.postMessage(m, "*"); };
    var ready = function () {
      if (deps.trusted()) deps.status().then(function (on) { post({ k: "ai-ready", on: on }); });
    };
    var fail = function (rid, message) { post({ k: "ai-error", rid: rid, message: message }); };
    var start = function (d) {
      if (d.task === "ask") {
        return deps.reply(url + "/reply").then(function () { post({ k: "ai-done", rid: d.rid, text: "" }); });
      }
      return deps.run(url, { task: d.task, input: d.input, lang: d.lang || "" }, function (t) { post({ k: "ai-chunk", rid: d.rid, text: t }); })
        .then(function (t) { post({ k: "ai-done", rid: d.rid, text: t }); });
    };
    var onMessage = function (e) {
      if (e.source !== frame.contentWindow || !e.data || !deps.trusted()) return;
      var d = e.data;
      if (d.k === "ai-hello") return ready();
      if (d.k !== "ai-open") return;
      var rid = typeof d.rid === "string" ? d.rid.slice(0, 40) : "";
      if (!validFrameRequest(d)) return fail(rid, loc("Yêu cầu AI không hợp lệ."));
      if (asking || inflight >= MAX_INFLIGHT) return fail(rid, loc("Đang chờ trợ lý AI trả lời, hãy thử lại sau."));
      asking = true;
      deps.confirm({ task: d.task, input: d.input, lang: d.lang || "" }).then(function (yes) {
        asking = false;
        if (!yes) return fail(rid, CANCELLED);
        inflight++;
        return start(d).catch(function (err) { fail(rid, String(err && err.message || err)); }).finally(function () { inflight--; });
      });
    };
    return { onMessage: onMessage, ready: ready };
  }

  window.TPAI = { run: run, reply: reply, validFrameRequest: validFrameRequest, bridge: bridge };
  if (typeof document === "undefined" || !document.addEventListener) return;

  document.addEventListener("ai-toast", function (e) {
    var d = e.detail;
    toast(d && typeof d === "object" && "value" in d ? d.value : d);
  });

  function statusOnce() {
    var p = null;
    return function () {
      if (!p) {
        p = fetch("/settings/ai/status", { headers: { "X-Requested-With": "fetch" } })
          .then(function (r) { return r.ok ? r.json() : { on: false }; })
          .then(function (j) { return j.on === true; })
          .catch(function () { p = null; return false; });
      }
      return p;
    };
  }

  function summary(root, url) {
    var btn = document.querySelector("[data-ai-summary]"), panel = document.getElementById("ai-panel");
    if (!btn || !panel) return;
    var out = panel.querySelector("[data-ai-out]"), ctrl = null;
    var go = function () {
      if (ctrl) ctrl.abort();
      ctrl = new AbortController();
      var mine = ctrl;
      out.textContent = loc("Đang tóm tắt…");
      run(url, { task: "summary" }, function (t) { if (mine === ctrl) out.textContent = t; }, { token: csrf(), signal: mine.signal })
        .then(function (t) { if (mine === ctrl) out.textContent = t; })
        .catch(function (err) { if (mine === ctrl && err.name !== "AbortError") out.textContent = err.message; });
    };
    var close = function () {
      if (ctrl) ctrl.abort();
      ctrl = null;
      panel.hidden = true;
      btn.setAttribute("aria-expanded", "false");
      btn.focus();
    };
    btn.addEventListener("click", function () {
      if (!panel.hidden) return close();
      panel.hidden = false;
      btn.setAttribute("aria-expanded", "true");
      go();
    });
    panel.querySelector("[data-ai-close]").addEventListener("click", close);
    panel.querySelector("[data-ai-again]").addEventListener("click", go);
    panel.addEventListener("keydown", function (e) { if (e.key === "Escape") close(); });
  }

  var TASK_LABELS = {
    board: loc("Vẽ sơ đồ bằng AI từ mô tả này:"),
    continue: loc("Viết tiếp đoạn văn này:"),
    rewrite: loc("Viết lại đoạn văn này:"),
    shorten: loc("Rút gọn đoạn văn này:"),
    translate: loc("Dịch đoạn văn này:"),
    formula: loc("Viết công thức bảng tính cho yêu cầu này:"),
    cluster: loc("Gom các ghi chú đã chọn thành nhóm theo chủ đề:"),
    ask: loc("Trả lời câu hỏi @ai mới nhất của bạn trong luồng bình luận:"),
  };

  function confirmer(dlg) {
    return function (req) {
      if (!dlg) return Promise.resolve(false);
      dlg.querySelector("[data-ai-ask-task]").textContent = TASK_LABELS[req.task] || "";
      dlg.querySelector("[data-ai-ask-input]").textContent = req.input;
      return new Promise(function (resolve) {
        var send = dlg.querySelector("[data-ai-ask-send]"), cancel = dlg.querySelector("[data-ai-ask-cancel]");
        var done = function (yes) {
          send.removeEventListener("click", onSend);
          cancel.removeEventListener("click", onCancel);
          dlg.removeEventListener("close", onCancel);
          if (dlg.open) dlg.close();
          resolve(yes);
        };
        var onSend = function (e) { if (e.isTrusted) done(true); };
        var onCancel = function () { done(false); };
        send.addEventListener("click", onSend);
        cancel.addEventListener("click", onCancel);
        dlg.addEventListener("close", onCancel);
        dlg.showModal();
      });
    };
  }

  document.addEventListener("DOMContentLoaded", function () {
    var root = document.querySelector("[data-ai]");
    if (!root) return;
    var url = root.dataset.ai;
    summary(root, url);
    var frame = root.querySelector("iframe");
    if (!frame || root.dataset.aiFrame === undefined) return;
    var b = bridge(frame, url, {
      trusted: function () { return Boolean(window.TPFrameTrusted && window.TPFrameTrusted(frame)); },
      status: statusOnce(),
      confirm: confirmer(document.getElementById("ai-ask")),
      run: function (u, task, onText) { return run(u, task, onText, { token: csrf() }); },
      reply: function (u) { return reply(u, { token: csrf() }); },
    });
    window.addEventListener("message", b.onMessage);
    frame.addEventListener("load", b.ready);
    b.ready();
  });
})();
