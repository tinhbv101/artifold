(function () {
  "use strict";
  var loc = function (s) { var a = arguments; return String((globalThis.TP_I18N || {})[s] ?? s).replace(/\{(\d+)\}/g, function (m, i) { return +i + 1 < a.length ? a[+i + 1] : m; }); };
  var first = document.querySelector('form input[name="people"]');
  if (!first) return;
  var form = first.form, names = ["when", "start", "end", "start_day", "end_day", "zone"], turn = 0, timer = 0, notes = [], known = null, line = document.createElement("p");
  line.className = "text-xs text-muted";
  line.setAttribute("role", "status");
  first.closest("fieldset").after(line);

  function tell() {
    var gone = [...form.querySelectorAll('input[name="people"]')].filter(function (box) { return known && box.checked && known[box.value]; }).length;
    var said = [gone && loc("{0} người được mời vắng.", gone), known && form.elements.repeat?.value && loc("Ngày vắng chỉ được kiểm tra cho lần đầu.")].filter(Boolean).join(" ");
    if (line.textContent !== said) line.textContent = said;
  }
  function show(found) {
    var away = found || {};
    known = found;
    notes.forEach(function (n) { n.remove(); });
    notes = [];
    form.querySelectorAll('input[name="people"]').forEach(function (box) {
      if (!away[box.value]) return;
      var note = document.createElement("span");
      note.className = "text-xs font-medium text-clay-ink";
      note.textContent = away[box.value];
      box.closest("label").append(note);
      notes.push(note);
    });
    tell();
  }
  async function ask() {
    var mine = ++turn, q = new URLSearchParams();
    names.forEach(function (n) { q.set(n, form.elements[n] ? form.elements[n].value : ""); });
    var away = null;
    try {
      var res = await fetch("/time-off/away?" + q, { headers: { "X-Requested-With": "fetch" } });
      if (res.ok) away = await res.json();
    } catch (err) { away = null; }
    if (mine === turn) show(away);
  }
  function soon(e) {
    if (e.target.name === "people" || e.target.name === "repeat") tell();
    if (!names.includes(e.target.name)) return;
    clearTimeout(timer);
    timer = setTimeout(ask, 300);
  }
  form.addEventListener("input", soon);
  form.addEventListener("change", soon);
  ask();
})();
