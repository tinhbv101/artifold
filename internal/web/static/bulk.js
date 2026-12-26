(function () {
  "use strict";
  var loc = function (s) { var a = arguments; return String((globalThis.TP_I18N || {})[s] ?? s).replace(/\{(\d+)\}/g, function (m, i) { return +i + 1 < a.length ? a[+i + 1] : m; }); };

  function init(bar, rows, toggle) {
    var picked = new Set();
    var anchor = null;
    var selecting = false;
    var busy = false;
    var listKey = currentList();
    var max = Number(bar.dataset.max);
    var count = bar.querySelector("[data-bulk-count]");
    var result = bar.querySelector("[data-bulk-result]");
    var failed = bar.querySelector("[data-bulk-failed]");
    var undo = bar.querySelector("[data-bulk-undo]");
    var ask = document.getElementById("bulk-ask");

    function boxes() { return Array.from(rows.querySelectorAll("[data-pick]")); }

    function currentList() {
      var el = rows.querySelector("[data-list-url]");
      if (!el) return "";
      var url = new URL(el.dataset.listUrl, location.origin);
      url.searchParams.delete("after");
      return url.search;
    }

    function paint(note) {
      boxes().forEach(function (b) { b.checked = picked.has(b.value); });
      bar.querySelectorAll("[data-bulk-op]").forEach(function (b) { b.disabled = busy || !picked.size; });
      count.textContent = note || (picked.size ? loc("Đã chọn {0} trang", picked.size) : loc("Chưa chọn trang nào"));
    }

    function add(ids) {
      var full = false;
      ids.forEach(function (id) {
        if (picked.size < max || picked.has(id)) picked.add(id);
        else full = true;
      });
      paint(full ? loc("Đã chọn {0} trang, là mức tối đa cho một lần", picked.size) : "");
    }

    function hideResult() {
      result.hidden = true;
      undo.hidden = true;
    }

    function setSelecting(on) {
      selecting = on;
      bar.hidden = !on;
      rows.toggleAttribute("data-selecting", on);
      toggle.setAttribute("aria-pressed", String(on));
      picked.clear();
      anchor = null;
      hideResult();
      paint();
    }

    function leave() {
      setSelecting(false);
      toggle.focus();
    }

    function sync() {
      var now = currentList();
      if (now !== listKey) {
        listKey = now;
        picked.clear();
        anchor = null;
        hideResult();
      }
      var shown = new Set(boxes().map(function (b) { return b.value; }));
      picked.forEach(function (id) { if (!shown.has(id)) picked.delete(id); });
      paint();
    }

    function showError(where, text) {
      var error = where && where.querySelector("[data-bulk-error]");
      if (error) {
        error.textContent = text;
        error.hidden = false;
        return;
      }
      showResult({ message: text, failed: [] });
    }

    function showResult(data) {
      bar.querySelector("[data-bulk-message]").textContent = data.message;
      failed.replaceChildren();
      data.failed.forEach(function (f) {
        var li = document.createElement("li");
        li.textContent = (f.title ? "“" + f.title + "”" : loc("Một trang không mở được")) + ": " + f.reason;
        failed.appendChild(li);
      });
      failed.hidden = !data.failed.length;
      undo.hidden = true;
      result.hidden = false;
      result.focus();
    }

    function showQuestion(data, form) {
      ask.querySelector("[data-ask-title]").textContent = data.title;
      ask.querySelector("[data-ask-message]").textContent = data.message;
      ask.querySelector("[data-ask-others]").textContent = data.others || "";
      ask.querySelector("[data-ask-pages]").replaceChildren.apply(ask.querySelector("[data-ask-pages]"), data.pages.map(function (title) {
        var li = document.createElement("li");
        li.textContent = title;
        return li;
      }));
      ask.querySelector("[data-bulk-error]").hidden = true;
      form.set("confirm", data.confirm);
      ask.pending = form;
      if (!ask.open) ask.showModal();
    }

    function afterChange(op, done) {
      if (op === "trash" || op === "restore") {
        done.forEach(function (id) {
          document.querySelectorAll('.shelf-item[href="/a/' + CSS.escape(id) + '"]').forEach(function (a) { a.parentElement.hidden = op === "trash"; });
        });
        window.dispatchEvent(new CustomEvent("pages-changed"));
      }
      if (window.htmx) window.htmx.trigger(rows, "refresh");
    }

    async function send(form, dialog) {
      if (busy) return;
      busy = true;
      paint();
      try {
        var res = await fetch("/bulk", {
          method: "POST",
          body: new URLSearchParams(form),
          headers: { "X-CSRF-Token": document.querySelector('meta[name="csrf-token"]').content, "X-Requested-With": "fetch" },
        });
        if (res.status !== 200 && res.status !== 409) throw new Error((await res.text()).trim());
        var data = await res.json();
        if (dialog && (res.ok || dialog !== ask)) dialog.close();
        if (res.status === 409) {
          showQuestion(data, form);
          return;
        }
        showResult(data);
        if (form.get("op") === "trash" && data.done.length) {
          undo.hidden = false;
          undo.ids = data.done;
        }
        if (data.rest) {
          undo.hidden = false;
          undo.ids = data.rest;
        }
        afterChange(form.get("op"), data.done);
        if (data.ask) showQuestion(data.ask, request("restore", data.rest));
      } catch (err) {
        showError(dialog, err instanceof TypeError ? loc("Lỗi mạng, hãy thử lại") : err.message);
      } finally {
        busy = false;
        paint();
      }
    }

    function request(op, ids) {
      var form = new FormData();
      form.set("op", op);
      ids.forEach(function (id) { form.append("ids", id); });
      return form;
    }

    toggle.addEventListener("click", function () { setSelecting(!selecting); });
    bar.querySelector("[data-bulk-exit]").addEventListener("click", leave);
    bar.querySelector("[data-bulk-all]").addEventListener("click", function () {
      hideResult();
      add(boxes().map(function (b) { return b.value; }));
    });

    rows.addEventListener("click", function (e) {
      var box = e.target.closest("[data-pick]");
      if (!box) return;
      hideResult();
      var list = boxes();
      var from = list.findIndex(function (b) { return b.value === anchor; });
      var to = list.indexOf(box);
      var ids = [box.value];
      if (e.shiftKey && from >= 0) {
        ids = list.slice(Math.min(from, to), Math.max(from, to) + 1).map(function (b) { return b.value; });
      }
      anchor = box.value;
      if (box.checked) {
        add(ids);
      } else {
        ids.forEach(function (id) { picked.delete(id); });
        paint();
      }
    });

    bar.querySelectorAll("[data-bulk-op]").forEach(function (b) {
      b.addEventListener("click", function () {
        var dialog = document.getElementById("bulk-" + b.dataset.bulkOp);
        if (!dialog) {
          send(request(b.dataset.bulkOp, picked), null);
          return;
        }
        var title = dialog.querySelector("[data-bulk-trash-title]");
        if (title) title.textContent = loc("Chuyển {0} trang vào thùng rác?", picked.size);
        dialog.querySelector("[data-bulk-error]").hidden = true;
        dialog.showModal();
      });
    });

    document.querySelectorAll("[data-bulk-form]").forEach(function (form) {
      form.addEventListener("submit", function (e) {
        e.preventDefault();
        var body = request(e.submitter.value, picked);
        new FormData(form).forEach(function (value, name) { body.set(name, value); });
        send(body, form.closest("dialog"));
      });
    });
    document.querySelectorAll("[data-bulk-cancel]").forEach(function (b) {
      b.addEventListener("click", function () { b.closest("dialog").close(); });
    });
    ask.querySelector("[data-bulk-ask]").addEventListener("submit", function (e) {
      e.preventDefault();
      send(ask.pending, ask);
    });
    undo.addEventListener("click", function () { send(request("restore", undo.ids), null); });

    var group = document.querySelector("[data-bulk-group]");
    if (group) {
      group.addEventListener("change", function () {
        group.form.elements.email.disabled = group.value !== "";
      });
    }

    rows.addEventListener("htmx:afterSettle", sync);
    document.addEventListener("keydown", function (e) {
      if (e.key !== "Escape" || !selecting) return;
      if (document.querySelector('dialog[open], details[open], [data-drawer="open"]')) return;
      if (e.target.closest("input:not([type=checkbox]), textarea, select")) return;
      e.preventDefault();
      leave();
    }, true);
  }

  document.addEventListener("DOMContentLoaded", function () {
    var bar = document.getElementById("bulk");
    if (bar) init(bar, document.getElementById("rows"), document.querySelector("[data-bulk-toggle]"));
  });
})();
