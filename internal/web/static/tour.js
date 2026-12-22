(function () {
  "use strict";

  var tour = document.querySelector("[data-tour]");
  if (!tour) return;
  var steps = Array.from(tour.querySelectorAll("[data-tour-step]")), at = 0;
  var part = function (name) { return tour.querySelector("[data-tour-" + name + "]"); };
  var form = part("form"), back = part("back"), next = part("next"), skip = part("skip"), done = part("done");

  function show(i) {
    at = i;
    var last = i === steps.length - 1, count = (i + 1) + "/" + steps.length;
    steps.forEach(function (s, k) { s.hidden = k !== i; });
    back.hidden = i === 0;
    next.hidden = last;
    skip.hidden = last;
    done.hidden = !last;
    part("count").textContent = count;
    part("status").textContent = count + " " + steps[i].textContent.replace(/\s+/g, " ").trim();
  }

  function finish() {
    return fetch(form.action, {
      method: "POST",
      headers: { "X-Requested-With": "fetch" },
      body: new URLSearchParams(new FormData(form)),
      redirect: "manual"
    }).then(function (res) {
      if (!res.ok && res.type !== "opaqueredirect") return res.text().then(function (msg) { throw new Error(msg); });
      var inside = tour.contains(document.activeElement), title = document.querySelector("h1");
      tour.remove();
      if (inside && title) {
        title.tabIndex = -1;
        title.focus();
      }
    }).catch(function (err) {
      window.dispatchEvent(new CustomEvent("toast", { detail: err.message }));
    });
  }

  back.addEventListener("click", function () {
    show(at - 1);
    (back.hidden ? next : back).focus();
  });
  next.addEventListener("click", function () {
    show(at + 1);
    (next.hidden ? done : next).focus();
  });
  form.addEventListener("submit", function (e) {
    e.preventDefault();
    finish();
  });
  tour.addEventListener("keydown", function (e) {
    if (e.key !== "Escape") return;
    e.preventDefault();
    e.stopPropagation();
    finish();
  });
  show(0);
})();
