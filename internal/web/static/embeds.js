(function () {
  "use strict";
  var PAGE_ID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
  var FRAME_NAME = /^pe-[0-9a-f]{16}$/;
  var CHART_ID = /^[A-Za-z0-9_.~:@+-]{1,40}$/;

  function valid(d) {
    return PAGE_ID.test(String(d.page)) && FRAME_NAME.test(String(d.name)) &&
      (d.chart === undefined || (typeof d.chart === "string" && CHART_ID.test(d.chart)));
  }

  function bridge(frame, deps) {
    var answer = function (d, ok, more) {
      if (frame.contentWindow) frame.contentWindow.postMessage(Object.assign({ k: "embed-frame", n: d.n, ok: ok }, more), "*");
    };
    var onMessage = function (e) {
      var d = e.data;
      if (e.source !== frame.contentWindow || !deps.trusted() || !d || d.k !== "embed-frame" || typeof d.n !== "number") return;
      if (!valid(d)) return answer(d, false);
      deps.fetchURL("/a/" + d.page + "/frame-url?embed=1").then(function (page) {
        var child = frame.contentWindow && frame.contentWindow.frames[d.name];
        if (!child || typeof page.url !== "string") return answer(d, false);
        child.location.replace(page.url.split("#")[0] + "#embed" + (d.chart ? "&chart=" + encodeURIComponent(d.chart) : "") + (d.slides === true ? "&slides" : ""));
        answer(d, true, d.slides === true ? { slides: true, title: page.title } : {});
      }).catch(function () { answer(d, false); });
    };
    return { onMessage: onMessage };
  }

  window.TPEmbeds = { bridge: bridge };
  if (typeof document === "undefined" || !document.addEventListener) return;

  async function fetchURL(path) {
    var res = await fetch(path, { headers: { "X-Requested-With": "fetch" }, credentials: "same-origin" });
    if (!res.ok) throw new Error(String(res.status));
    return res.json();
  }

  document.addEventListener("DOMContentLoaded", function () {
    var root = document.querySelector("[data-embeds]");
    var frame = root && root.querySelector("iframe");
    if (!frame) return;
    var b = bridge(frame, {
      trusted: function () { return Boolean(window.TPFrameTrusted && window.TPFrameTrusted(frame)); },
      fetchURL: fetchURL,
    });
    window.addEventListener("message", b.onMessage);
  });
})();
