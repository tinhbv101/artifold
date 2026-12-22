(function () {
  "use strict";
  var loc = function (s) { var a = arguments; return String((globalThis.TP_I18N || {})[s] ?? s).replace(/\{(\d+)\}/g, function (m, i) { return +i + 1 < a.length ? a[+i + 1] : m; }); };
  var form = document.querySelector("[data-site-form]");
  if (!form) return;
  var list = form.querySelector("[data-site-nav]");
  var rowTemplate = form.querySelector("template[data-site-row]");
  var picker = form.querySelector("[data-site-add]");

  function rows() { return Array.prototype.slice.call(list.querySelectorAll(".site-row")); }

  function setDepth(li, depth) {
    if (depth === 1 && !li.previousElementSibling) depth = 0;
    li.dataset.depth = String(depth);
    var b = li.querySelector("[data-indent]");
    if (b) b.textContent = depth === 1 ? loc("Đưa ra") : loc("Lồng vào");
  }

  function normalize() {
    rows().forEach(function (li) { setDepth(li, Number(li.dataset.depth)); });
  }

  function addPage(id, title) {
    if (!id || list.querySelector('.site-row[data-page="' + CSS.escape(id) + '"]')) return;
    var li = rowTemplate.content.firstElementChild.cloneNode(true);
    li.dataset.page = id;
    li.querySelector("[data-title]").textContent = title;
    list.appendChild(li);
    normalize();
  }

  list.addEventListener("click", function (e) {
    var li = e.target.closest(".site-row");
    if (!li) return;
    if (e.target.closest("[data-remove]")) li.remove();
    else if (e.target.closest("[data-indent]")) setDepth(li, li.dataset.depth === "1" ? 0 : 1);
    else if (e.target.closest("[data-up]") && li.previousElementSibling) list.insertBefore(li, li.previousElementSibling);
    else if (e.target.closest("[data-down]") && li.nextElementSibling) list.insertBefore(li.nextElementSibling, li);
    normalize();
  });

  form.querySelector("[data-site-add-btn]").addEventListener("click", function () {
    var opt = picker.options[picker.selectedIndex];
    if (opt) addPage(opt.value, opt.textContent);
  });

  var drag = null;
  list.addEventListener("pointerdown", function (e) {
    var handle = e.target.closest("[data-drag]");
    if (!handle) return;
    e.preventDefault();
    var li = handle.closest(".site-row");
    drag = { li: li, x: e.clientX, depth: Number(li.dataset.depth) };
    li.classList.add("is-dragging");
    handle.setPointerCapture(e.pointerId);
  });
  list.addEventListener("pointermove", function (e) {
    if (!drag) return;
    var over = rows().filter(function (r) { return r !== drag.li; }).find(function (r) {
      var box = r.getBoundingClientRect();
      return e.clientY < box.top + box.height / 2;
    });
    if (over) list.insertBefore(drag.li, over);
    else list.appendChild(drag.li);
    var dx = e.clientX - drag.x;
    setDepth(drag.li, dx > 32 ? 1 : dx < -32 ? 0 : drag.depth);
  });
  function drop() {
    if (!drag) return;
    drag.li.classList.remove("is-dragging");
    drag = null;
    normalize();
  }
  list.addEventListener("pointerup", drop);
  list.addEventListener("pointercancel", drop);

  form.addEventListener("submit", function () {
    var nav = [];
    rows().forEach(function (li) {
      var item = {
        page_id: li.dataset.page,
        label: li.querySelector('[data-field="label"]').value,
        slug: li.querySelector('[data-field="slug"]').value,
      };
      if (li.dataset.depth === "1" && nav.length) {
        var parent = nav[nav.length - 1];
        (parent.children = parent.children || []).push(item);
      } else {
        nav.push(item);
      }
    });
    form.querySelector("[data-site-nav-json]").value = JSON.stringify(nav);
    var home = form.querySelector('select[name="home"]');
    var listed = rows().some(function (li) { return li.dataset.page === home.value; });
    if (!listed) home.selectedIndex = -1;
  });
})();
