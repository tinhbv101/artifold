(function () {
  "use strict";
  var loc = function (s) { var a = arguments; return String((globalThis.TP_I18N || {})[s] ?? s).replace(/\{(\d+)\}/g, function (m, i) { return +i + 1 < a.length ? a[+i + 1] : m; }); };
  var CUT = loc("Câu trả lời bị ngắt giữa chừng, hãy thử lại.");

  function toast(text) {
    window.dispatchEvent(new CustomEvent("toast", { detail: String(text) }));
  }

  function csrf() {
    var m = document.querySelector('meta[name="csrf-token"]');
    return m ? m.content : "";
  }

  function post(url, body, opts) {
    return (opts.fetch || fetch)(url, {
      method: "POST",
      body: JSON.stringify(body),
      signal: opts.signal,
      headers: { "Content-Type": "application/json", "X-CSRF-Token": opts.token || "", "X-Requested-With": "fetch" },
    });
  }

  async function failure(res) {
    throw new Error(String(await res.text()).trim() || loc("Không tìm được, hãy thử lại."));
  }

  async function search(q, opts) {
    opts = opts || {};
    var res = await post("/semantic/search", { q: q }, opts);
    if (!res.ok) await failure(res);
    var d = await res.json();
    return d.pages || [];
  }

  async function ask(q, on, opts) {
    on = on || {};
    opts = opts || {};
    var res = await post("/semantic/ask", { q: q }, opts);
    if (!res.ok) await failure(res);
    var reader = res.body.getReader(), dec = new TextDecoder(), buf = "", text = "";
    for (;;) {
      var r = await reader.read();
      if (r.done) break;
      buf += dec.decode(r.value, { stream: true });
      var lines = buf.split("\n");
      buf = lines.pop();
      for (var i = 0; i < lines.length; i++) {
        if (!lines[i]) continue;
        var m = JSON.parse(lines[i]);
        if (m.error) throw new Error(m.error);
        if (m.done) return text;
        if (m.sources && on.onSources) on.onSources(m.sources);
        if (typeof m.t === "string") {
          text += m.t;
          if (on.onText) on.onText(text);
        }
      }
    }
    throw new Error(CUT);
  }

  function safeURL(u) {
    return typeof u === "string" && /^\/a\/[A-Za-z0-9_-]+(#block=[A-Za-z0-9_.~:@+-]{1,40})?$/.test(u);
  }

  function answerNodes(text, sources, make) {
    var byN = {};
    (sources || []).forEach(function (s) { if (safeURL(s.url)) byN[s.n] = s; });
    var out = [], re = /\[(\d{1,3})\]/g, last = 0, m;
    while ((m = re.exec(text))) {
      var s = byN[Number(m[1])];
      if (!s) continue;
      if (m.index > last) out.push(make.text(text.slice(last, m.index)));
      out.push(make.link(s.url, m[0]));
      last = m.index + m[0].length;
    }
    if (last < text.length) out.push(make.text(text.slice(last)));
    return out;
  }

  window.TPSemantic = { search: search, ask: ask, answerNodes: answerNodes, safeURL: safeURL };

  if (typeof document === "undefined") return;

  var dom = {
    text: function (s) { return document.createTextNode(s); },
    link: function (href, label) {
      var a = document.createElement("a");
      a.href = href;
      a.className = "underline";
      a.textContent = label;
      return a;
    },
  };

  function askPanel() {
    var dlg = document.getElementById("ask");
    if (!dlg) return null;
    var form = document.getElementById("ask-form"), q = document.getElementById("ask-q");
    var answer = document.getElementById("ask-answer"), list = document.getElementById("ask-sources");
    var send = document.getElementById("ask-send"), ctrl = null;
    document.getElementById("ask-close").addEventListener("click", function () { dlg.close(); });
    dlg.addEventListener("close", function () { if (ctrl) ctrl.abort(); });
    form.addEventListener("submit", function (e) {
      e.preventDefault();
      if (!e.isTrusted || !q.value.trim()) return;
      if (ctrl) ctrl.abort();
      var mine = (ctrl = new AbortController()), sources = [];
      answer.textContent = loc("Đang tìm…");
      list.replaceChildren();
      send.disabled = true;
      ask(q.value, {
        onSources: function (s) {
          sources = s;
          list.replaceChildren.apply(list, s.filter(function (x) { return safeURL(x.url); }).map(function (x) {
            var li = document.createElement("li");
            li.appendChild(dom.link(x.url, x.title || "Trang"));
            return li;
          }));
          answer.textContent = s.length ? "" : loc("Không tìm thấy đoạn nào liên quan trong các trang của bạn.");
        },
        onText: function (t) { if (mine === ctrl) answer.replaceChildren.apply(answer, answerNodes(t, sources, dom)); },
      }, { token: csrf(), signal: mine.signal })
        .catch(function (err) { if (mine === ctrl && err.name !== "AbortError") { answer.textContent = ""; toast(err.message); } })
        .finally(function () { if (mine === ctrl) send.disabled = false; });
    });
    return {
      open: function (text) {
        q.value = text || "";
        answer.textContent = "";
        list.replaceChildren();
        dlg.showModal();
        q.focus();
      },
    };
  }

  function quickMode(dlg, panel) {
    var tools = dlg.querySelector("[data-semantic-tools]");
    var input = document.getElementById("quick-input"), list = document.getElementById("quick-list");
    var toggle = document.getElementById("quick-sem"), hint = document.getElementById("quick-sem-hint");
    var placeholder = input.placeholder, on = false, items = [], active = -1, shownFor = null, seq = 0, checked = false;

    function setMode(v) {
      on = v;
      items = [];
      active = -1;
      shownFor = null;
      toggle.setAttribute("aria-pressed", v ? "true" : "false");
      hint.hidden = !v;
      input.placeholder = v ? loc("Mô tả điều bạn cần tìm rồi nhấn Enter") : placeholder;
      input.removeAttribute("aria-activedescendant");
      list.replaceChildren();
      if (!v && dlg.open) input.dispatchEvent(new Event("input", { bubbles: true }));
    }

    function render() {
      list.replaceChildren.apply(list, items.map(function (it, i) {
        var li = document.createElement("li");
        li.id = "quick-opt-" + i;
        li.className = "quick-opt";
        li.setAttribute("role", "option");
        li.setAttribute("aria-selected", i === active ? "true" : "false");
        var title = document.createElement("span");
        title.className = "truncate";
        title.textContent = it.title;
        var meta = document.createElement("span");
        meta.className = "quick-meta truncate";
        meta.textContent = it.snippet || "";
        li.append(title, meta);
        li.addEventListener("pointerdown", function (e) { e.preventDefault(); go(i); });
        return li;
      }));
      if (!items.length) {
        var none = document.createElement("li");
        none.className = "px-3 py-2 text-sm text-muted";
        none.textContent = loc("Không có trang nào gần nghĩa");
        list.appendChild(none);
      }
      if (active >= 0) input.setAttribute("aria-activedescendant", "quick-opt-" + active);
      else input.removeAttribute("aria-activedescendant");
    }

    function go(i) { if (items[i] && safeURL(items[i].url)) window.location.assign(items[i].url); }

    function run() {
      var q = input.value.trim(), n = ++seq;
      if (!q) return;
      search(q, { token: csrf() }).then(function (pages) {
        if (n !== seq || !on) return;
        items = pages.filter(function (p) { return safeURL(p.url); });
        active = items.length ? 0 : -1;
        shownFor = q;
        render();
      }, function (err) { if (n === seq) toast(err.message); });
    }

    toggle.addEventListener("click", function () { setMode(!on); input.focus(); });
    document.getElementById("quick-ask").addEventListener("click", function () {
      var text = input.value;
      dlg.close();
      panel.open(text);
    });
    dlg.addEventListener("input", function (e) { if (on) e.stopImmediatePropagation(); }, true);
    dlg.addEventListener("keydown", function (e) {
      if (!on || e.target !== input) return;
      if (e.key === "Enter") {
        e.preventDefault();
        e.stopImmediatePropagation();
        if (shownFor === input.value.trim() && active >= 0) go(active);
        else run();
      } else if ((e.key === "ArrowDown" || e.key === "ArrowUp") && items.length) {
        e.preventDefault();
        e.stopImmediatePropagation();
        active = (active + (e.key === "ArrowDown" ? 1 : -1) + items.length) % items.length;
        render();
      }
    }, true);
    dlg.addEventListener("close", function () { if (on) setMode(false); });
    dlg.addEventListener("focusin", function () {
      if (checked) return;
      checked = true;
      fetch("/semantic/status", { headers: { "X-Requested-With": "fetch" } })
        .then(function (r) { return r.ok ? r.json() : { on: false }; })
        .then(function (d) { tools.hidden = !d.on; }, function () {});
    });
  }

  document.addEventListener("DOMContentLoaded", function () {
    var dlg = document.getElementById("quick");
    var panel = askPanel();
    if (dlg && panel && dlg.querySelector("[data-semantic-tools]")) quickMode(dlg, panel);
  });
})();
