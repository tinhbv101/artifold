"use strict";
(function () {
  var root = document.querySelector("[data-hours]"), frame = root && root.querySelector("iframe"), dlg = document.getElementById("hours");
  if (!frame || !dlg) return;
  var body = document.getElementById("hours-body"), waiting = body.innerHTML;
  function trusted() { return Boolean(window.TPFrameTrusted && window.TPFrameTrusted(frame)); }
  function greet() {
    if (trusted()) frame.contentWindow.postMessage({ k: "hours-ready", edit: "hoursEdit" in root.dataset }, "*");
  }
  frame.addEventListener("load", greet);
  greet();
  window.addEventListener("message", function (e) {
    var d = e.data;
    if (e.source !== frame.contentWindow || !trusted() || navigator.userActivation && !navigator.userActivation.isActive) return;
    if (!d || d.k !== "hours" || typeof d.id !== "string" || !/^[A-Za-z0-9_.~:@+-]{1,40}$/.test(d.id)) return;
    dlg.dataset.card = d.id;
    body.innerHTML = waiting;
    if (!dlg.open) dlg.showModal();
    window.htmx.ajax("GET", root.dataset.hours, { target: "#hours-body", swap: "innerHTML", values: { card: d.id } });
  });
  document.addEventListener("htmx:beforeSwap", function (e) {
    if (e.detail.target !== body) return;
    if (e.detail.requestConfig.parameters.card !== dlg.dataset.card) {
      e.detail.shouldSwap = false;
    } else if ((e.detail.xhr.status === 400 || e.detail.xhr.status === 409) && /^text\/html/.test(e.detail.xhr.getResponseHeader("Content-Type"))) {
      e.detail.shouldSwap = true;
      e.detail.isError = false;
    }
  });
  document.addEventListener("htmx:afterSwap", function (e) {
    if (e.detail.target !== body || !dlg.open) return;
    var next = body.querySelector("[role=alert]") || body.querySelector("[data-hours-first]") || body.querySelector("a");
    if (next) next.focus();
  });
  dlg.addEventListener("click", function (e) {
    if (e.target === dlg || e.target.closest("[data-hours-close]")) dlg.close();
  });
})();
