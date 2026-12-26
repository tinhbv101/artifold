(function () {
  "use strict";
  var loc = function (s) { var a = arguments; return String((globalThis.TP_I18N || {})[s] ?? s).replace(/\{(\d+)\}/g, function (m, i) { return +i + 1 < a.length ? a[+i + 1] : m; }); };

  var STORE_KEY = "tp-tree-open";

  function ask(dialog, grows) {
    var text = dialog.querySelector("[data-tree-confirm-text]");
    text.textContent = loc("Thay đổi này cho thêm {0} người quyền mở (hoặc quyền cao hơn) trên {1} trang. Bạn có muốn tiếp tục?",
      grows.added_users, grows.added_pages);
    return new Promise(function (resolve) {
      dialog.addEventListener("close", function () { resolve(dialog.returnValue === "ok"); }, { once: true });
      dialog.returnValue = "";
      dialog.showModal();
    });
  }

  function send(url, data, csrf, dialog, confirm) {
    var body = new URLSearchParams(data);
    body.set("csrf", csrf);
    if (confirm) body.set("confirm", confirm);
    return fetch(url, {
      method: "POST",
      headers: { "X-Requested-With": "fetch", "Content-Type": "application/x-www-form-urlencoded" },
      body: body
    }).then(function (res) {
      if (res.status === 409) {
        return res.json().then(function (grows) {
          return ask(dialog, grows).then(function (ok) {
            return ok ? send(url, data, csrf, dialog, grows.confirm) : false;
          });
        });
      }
      if (!res.ok) {
        return res.text().then(function (msg) { throw new Error(msg || loc("Không thực hiện được")); });
      }
      return true;
    });
  }

  function treeItem(el) { return el && el.closest('[role="treeitem"]'); }
  function parentItem(it) { return treeItem(it.parentElement); }

  function shown(it) {
    for (var p = parentItem(it); p; p = parentItem(p)) {
      if (p.getAttribute("aria-expanded") === "false") return false;
    }
    return true;
  }

  function focusItem(tree, it) {
    tree.querySelectorAll('[role="treeitem"]').forEach(function (x) { x.tabIndex = -1; });
    it.tabIndex = 0;
    it.focus();
  }

  function onKey(tree, e) {
    var it = treeItem(e.target);
    if (!it) return;
    var list = Array.prototype.filter.call(tree.querySelectorAll('[role="treeitem"]'), shown);
    var i = list.indexOf(it);
    var expanded = it.getAttribute("aria-expanded");
    switch (e.key) {
      case "ArrowDown": if (list[i + 1]) focusItem(tree, list[i + 1]); break;
      case "ArrowUp": if (i > 0) focusItem(tree, list[i - 1]); break;
      case "Home": focusItem(tree, list[0]); break;
      case "End": focusItem(tree, list[list.length - 1]); break;
      case "ArrowRight":
        if (expanded === "false") it.setAttribute("aria-expanded", "true");
        else if (expanded === "true") focusItem(tree, it.querySelector('[role="group"] > [role="treeitem"]'));
        break;
      case "ArrowLeft":
        if (expanded === "true") it.setAttribute("aria-expanded", "false");
        else if (parentItem(it)) focusItem(tree, parentItem(it));
        break;
      case "Enter": location.href = it.querySelector(".tree-link").href; break;
      default: return;
    }
    e.preventDefault();
  }

  function dropTarget(tree, dragged, x, y) {
    var row = document.elementFromPoint(x, y);
    row = row && row.closest(".tree-row");
    if (!row || !tree.contains(row)) return null;
    var it = treeItem(row);
    if (it === dragged || dragged.contains(it)) return null;
    var r = row.getBoundingClientRect();
    var at = (y - r.top) / r.height;
    return { item: it, mode: at < 0.25 ? "before" : at > 0.75 ? "after" : "inside" };
  }

  function placement(dragged, t) {
    if (t.mode === "inside") return { parent: t.item.dataset.id };
    var parent = t.item.dataset.parent;
    var index = Number(t.item.dataset.pos) - (t.mode === "before" ? 1 : 0);
    if (dragged.dataset.parent === parent && Number(dragged.dataset.pos) <= index) index -= 1;
    return { parent: parent, position: String(Math.max(index, 0)) };
  }

  function initDrag(tree, panel) {
    var drag = null;
    var marked = null;
    var suppressClickUntil = 0;
    tree.addEventListener("click", function (c) {
      if (Date.now() < suppressClickUntil) { c.preventDefault(); c.stopPropagation(); }
    }, true);
    function mark(t) {
      if (marked) marked.item.classList.remove("tree-drop-" + marked.mode);
      marked = t;
      if (t) t.item.classList.add("tree-drop-" + t.mode);
    }
    function end() {
      if (drag) drag.it.classList.remove("tree-dragging");
      mark(null);
      drag = null;
    }
    tree.addEventListener("dragstart", function (e) { e.preventDefault(); });
    tree.addEventListener("pointerdown", function (e) {
      var it = e.button === 0 && treeItem(e.target);
      if (!it || !it.hasAttribute("data-movable") || e.target.closest("[data-tree-toggle]")) return;
      drag = { it: it, x: e.clientX, y: e.clientY, id: e.pointerId, active: false };
    });
    tree.addEventListener("pointermove", function (e) {
      if (!drag || e.pointerId !== drag.id) return;
      if (!drag.active) {
        if (Math.hypot(e.clientX - drag.x, e.clientY - drag.y) < 6) return;
        drag.active = true;
        tree.setPointerCapture(drag.id);
        drag.it.classList.add("tree-dragging");
      }
      mark(dropTarget(tree, drag.it, e.clientX, e.clientY));
      e.preventDefault();
    });
    tree.addEventListener("pointercancel", end);
    tree.addEventListener("pointerup", function (e) {
      if (!drag || !drag.active) { end(); return; }
      var dragged = drag.it;
      var t = dropTarget(tree, dragged, e.clientX, e.clientY);
      end();
      suppressClickUntil = Date.now() + 400;
      if (t) panel.move(dragged, placement(dragged, t));
    });
  }

  function initTree(tree, panel) {
    if (!tree) return;
    var start = tree.querySelector('[aria-current="page"]') || tree.querySelector('[role="treeitem"]');
    if (start) start.tabIndex = 0;
    tree.addEventListener("keydown", function (e) { onKey(tree, e); });
    tree.addEventListener("click", function (e) {
      var toggle = e.target.closest("[data-tree-toggle]");
      if (!toggle) return;
      var it = treeItem(toggle);
      it.setAttribute("aria-expanded", it.getAttribute("aria-expanded") === "true" ? "false" : "true");
    });
    initDrag(tree, panel);
  }

  function initPanel(el) {
    var button = el.querySelector("[data-tree-open]");
    var body = el.querySelector(".tree-body");
    var content = el.querySelector("[data-tree-content]");
    var status = el.querySelector("[data-tree-status]");
    var dialog = el.querySelector("[data-tree-confirm]");
    var loaded = false;

    function load() {
      loaded = true;
      content.setAttribute("aria-busy", "true");
      return fetch(el.dataset.src, { headers: { "X-Requested-With": "fetch" } }).then(function (res) {
        if (!res.ok) throw new Error("tree " + res.status);
        return res.text();
      }).then(function (html) {
        content.innerHTML = html;
        initTree(content.querySelector("[data-tree]"), panel);
      }).catch(function () {
        status.textContent = loc("Không tải được cây trang.");
      }).finally(function () {
        content.removeAttribute("aria-busy");
      });
    }

    function setOpen(open) {
      body.hidden = !open;
      button.setAttribute("aria-expanded", String(open));
      try { localStorage.setItem(STORE_KEY, open ? "1" : "0"); } catch (err) { stored = null; }
      if (open && !loaded) seen.observe(body);
    }

    var seen = new IntersectionObserver(function (entries) {
      if (loaded || !entries.some(function (e) { return e.isIntersecting; })) return;
      seen.disconnect();
      load();
    });

    var panel = {
      move: function (item, where) {
        status.textContent = loc("Đang chuyển…");
        send("/a/" + item.dataset.id + "/parent", where, el.dataset.csrf, dialog).then(function (done) {
          if (!done) { status.textContent = loc("Đã huỷ."); return; }
          if (item.getAttribute("aria-current") === "page") { location.reload(); return; }
          status.textContent = loc("Đã chuyển trang.");
          load();
        }).catch(function (err) { status.textContent = err.message; });
      }
    };

    button.addEventListener("click", function () { setOpen(body.hidden); });
    window.addEventListener("pages-changed", function () { if (loaded) load(); });
    var stored = null;
    try { stored = localStorage.getItem(STORE_KEY); } catch (err) { stored = null; }
    if (stored !== "0") setOpen(true);
  }

  document.addEventListener("submit", function (e) {
    var form = e.target.closest("[data-tree-form]");
    if (!form) return;
    e.preventDefault();
    var box = form.closest("[data-tree-move]");
    var error = box.querySelector("[data-tree-error]");
    var data = new FormData(form);
    data.delete("csrf");
    if (form.action.endsWith("/inherit") && !data.has("on")) data.set("on", "0");
    error.textContent = "";
    send(form.action, data, box.dataset.csrf, box.querySelector("[data-tree-confirm]")).then(function (done) {
      if (done) location.reload();
    }).catch(function (err) { error.textContent = err.message; });
  });

  document.querySelectorAll("[data-tree-panel]").forEach(initPanel);
})();
