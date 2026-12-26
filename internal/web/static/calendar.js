(function () {
  "use strict";
  var grid = document.querySelector("[data-calendar]");
  if (!grid) return;
  var cells = Array.from(grid.querySelectorAll("[data-date]")), wide = matchMedia("(width >= 48rem)");
  var moves = { ArrowLeft: -1, ArrowRight: 1, ArrowUp: -7, ArrowDown: 7 };
  var current = Math.max(0, cells.findIndex(function (c) { return "picked" in c.dataset; }));

  function mark() {
    cells.forEach(function (cell, i) {
      if (wide.matches) cell.tabIndex = i === current ? 0 : -1;
      else cell.removeAttribute("tabindex");
      cell.querySelectorAll("a").forEach(function (a) {
        if (wide.matches) a.tabIndex = -1;
        else a.removeAttribute("tabindex");
      });
    });
  }
  function go(i) {
    if (i < 0 || i >= cells.length) return;
    current = i;
    mark();
    cells[i].focus();
  }
  function turn(which) {
    var url = new URL(document.querySelector("[data-cal-" + which + "]").href);
    url.hash = "d-" + url.searchParams.get("date");
    window.location.assign(url);
  }

  grid.addEventListener("keydown", function (e) {
    if (!wide.matches || e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return;
    var row = current - (current % 7);
    if (e.key in moves) go(current + moves[e.key]);
    else if (e.key === "Home") go(row);
    else if (e.key === "End") go(row + 6);
    else if (e.key === "PageUp") turn("prev");
    else if (e.key === "PageDown") turn("next");
    else if (e.key === "Enter" && e.target === cells[current]) cells[current].querySelector("[data-cal-day]").click();
    else return;
    e.preventDefault();
  });
  grid.addEventListener("focusin", function (e) {
    var i = cells.indexOf(e.target.closest("[data-date]"));
    if (i < 0 || i === current) return;
    current = i;
    mark();
  });
  wide.addEventListener("change", mark);
  mark();
  if (window.location.hash === "#" + cells[current].id && wide.matches) cells[current].focus();
  if (window.location.hash === "#day" && document.getElementById("day")) document.getElementById("day").focus();
})();
