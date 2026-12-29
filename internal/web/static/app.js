// Loaded in <head> before Alpine (deferred) and after htmx; no inline code anywhere (strict CSP).
(function () {
  "use strict";
  var loc = function (s) { var a = arguments; return String((globalThis.TP_I18N || {})[s] ?? s).replace(/\{(\d+)\}/g, function (m, i) { return +i + 1 < a.length ? a[+i + 1] : m; }); };

  var root = document.documentElement, osDark = matchMedia("(prefers-color-scheme: dark)"), member = "theme" in root.dataset;
  function paintTheme() {
    if ("fixedTheme" in root.dataset) return;
    var t = member ? root.dataset.theme : localStorage.getItem("public-theme");
    root.classList.toggle("dark", t === "dark" || (t !== "light" && osDark.matches));
  }
  function themedURL(url) {
    var t = !member && !("fixedTheme" in root.dataset) && localStorage.getItem("public-theme");
    return t ? url.replace(/(\/t\/[^\/~]+)(~\w+)?\//, "$1~" + t + "/") : url;
  }
  paintTheme();
  osDark.addEventListener("change", paintTheme);
  // Page list layout, set before first paint like the theme.
  document.documentElement.dataset.view = localStorage.getItem("view") === "list" ? "list" : "grid";
  root.dataset.side = localStorage.getItem("side") === "fold" ? "fold" : "wide";
  root.dataset.team = localStorage.getItem("team") === "fold" ? "fold" : "wide";
  root.dataset.details = localStorage.getItem("details") === "open" ? "open" : "closed";

  document.addEventListener("DOMContentLoaded", function () {
    var side = document.getElementById("sidebar");
    if (!side) return;
    var fold = side.querySelector("[data-side-fold]"), wide = matchMedia("(width >= 64rem)"), opener = null;
    var foldLabel = fold.getAttribute("aria-label");
    var openers = document.querySelectorAll("[data-side-open]");
    function label() {
      var text = root.dataset.side === "fold" ? fold.dataset.expand : foldLabel;
      fold.setAttribute("aria-label", text);
      fold.title = text;
    }
    fold.addEventListener("click", function () {
      root.dataset.side = root.dataset.side === "fold" ? "wide" : "fold";
      localStorage.setItem("side", root.dataset.side);
      label();
    });
    label();
    side.querySelectorAll("[data-team-fold]").forEach(function (b) {
      function state() { b.setAttribute("aria-expanded", String(root.dataset.team !== "fold")); }
      b.addEventListener("click", function () {
        root.dataset.team = root.dataset.team === "fold" ? "wide" : "fold";
        localStorage.setItem("team", root.dataset.team);
        state();
      });
      state();
    });
    side.querySelectorAll("nav [aria-current]").forEach(function (a) {
      var nav = a.closest("nav");
      nav.scrollTop = Math.max(0, a.offsetTop - nav.offsetTop + 2 * a.offsetHeight - nav.clientHeight);
    });
    function drawer(open) {
      if (open) root.dataset.drawer = "open"; else delete root.dataset.drawer;
      document.querySelectorAll("body > :is(main, .topbar, .bottombar)").forEach(function (el) { el.inert = open; });
      openers.forEach(function (b) { b.setAttribute("aria-expanded", String(open)); });
      if (open) side.querySelector(".side-x").focus();
      else if (opener) { opener.focus(); opener = null; }
    }
    openers.forEach(function (b) { b.addEventListener("click", function () { opener = b; drawer(true); }); });
    document.querySelectorAll("[data-side-close]").forEach(function (b) { b.addEventListener("click", function () { drawer(false); }); });
    side.querySelectorAll("[data-quick-open]").forEach(function (b) { b.addEventListener("click", function () { opener = null; drawer(false); }); });
    document.addEventListener("keydown", function (e) { if (e.key === "Escape" && root.dataset.drawer && !document.querySelector("dialog:modal")) drawer(false); });
    wide.addEventListener("change", function () { opener = null; drawer(false); });
  });

  function localTimes(box) {
    var fmt = new Intl.DateTimeFormat(root.lang, { dateStyle: "medium", timeStyle: "short" });
    box.querySelectorAll('time[title$=" UTC"]').forEach(function (t) {
      var at = new Date(t.dateTime);
      if (isNaN(at)) return;
      t.title = fmt.format(at);
      if ("clock" in t.dataset) t.textContent = t.title;
    });
    box.querySelectorAll("[data-utc]").forEach(function (el) {
      var utc = el.dataset.utc, local = fmt.format(new Date(el.dataset.time));
      if (el.matches("option")) el.textContent = local;
      ["aria-label", "hx-confirm"].forEach(function (name) {
        if (el.hasAttribute(name)) el.setAttribute(name, el.getAttribute(name).replace(utc, local));
      });
      el.removeAttribute("data-utc");
    });
    box.querySelectorAll('input[type="datetime-local"][data-sends]').forEach(function (el) {
      var at = el.form.elements[el.dataset.sends].value;
      if (at) el.value = localInput(new Date(at));
    });
  }
  document.addEventListener("DOMContentLoaded", function () { localTimes(document); });
  document.addEventListener("input", function (e) {
    var el = e.target;
    if (!el.dataset || !el.dataset.sends) return;
    var field = el.form.elements[el.dataset.sends];
    field.disabled = false;
    if (el.type === "checkbox") field.value = el.checked ? "1" : "0";
    else field.value = el.type === "datetime-local" && el.value ? new Date(el.value).toISOString() : el.value;
  });
  document.addEventListener("DOMContentLoaded", function () {
    var box = document.querySelector("[data-wait-ms]"), timer = 0;
    if (!box) return;
    var at = Date.now() + Number(box.dataset.waitMs) + Math.random() * 5000;
    function look() {
      clearTimeout(timer);
      var left = at - Date.now();
      if (left <= 0) return location.replace(box.dataset.href);
      timer = setTimeout(look, Math.min(left, 3600000));
    }
    document.addEventListener("visibilitychange", function () { if (!document.hidden) look(); });
    look();
  });
  document.addEventListener("click", function (e) { if (e.target.closest && e.target.closest("[data-print]")) window.print(); });
  document.addEventListener("DOMContentLoaded", function () {
    var here = document.querySelector('.section-nav [aria-current="page"]');
    if (here) here.closest(".section-nav").scrollLeft = here.offsetLeft - 16;
  });
  document.addEventListener("htmx:afterSwap", function (e) { localTimes(e.target.parentElement || document); });
  document.addEventListener("DOMContentLoaded", function () {
    if (!document.getElementById("sidebar")) return;
    if (window.location.pathname === "/activity" && window.location.hash === "#reminders") return window.location.replace("/my-work?kind=reminder");
    var zone = Intl.DateTimeFormat().resolvedOptions().timeZone, screen = document.querySelector("[data-zone]");
    if (!zone) return;
    var crumb = "tz=" + encodeURIComponent(zone);
    var kept = function () { return document.cookie.split("; ").includes(crumb); };
    if (kept()) return;
    document.cookie = crumb + "; path=/; max-age=31536000; samesite=lax" + (window.location.protocol === "https:" ? "; secure" : "");
    if (screen && kept()) window.location.reload();
  });

  if (window.htmx) {
    htmx.config.allowEval = false;
    htmx.config.allowScriptTags = false;
    htmx.config.includeIndicatorStyles = false; // its inline <style> would break style-src 'self'
  }

  // Native <details> menus stay open on outside clicks and Esc; close them like a dropdown.
  function closeMenus(keep) {
    if (document.querySelector("dialog:modal")) return;
    document.querySelectorAll("details[open]").forEach(function (d) {
      if (keep && d.contains(keep)) return;
      var focused = !keep && d.contains(document.activeElement);
      d.open = false;
      if (focused) d.querySelector("summary").focus();
    });
  }
  document.addEventListener("click", function (e) { closeMenus(e.target); });
  document.addEventListener("keydown", function (e) { if (e.key === "Escape") closeMenus(null); });

  // A thumbnail whose token expired before the rows refresh leaves the sheet blank, not a broken-image icon.
  document.addEventListener("error", function (e) {
    var t = e.target;
    if (t && t.tagName === "IMG" && t.closest(".peek-sheet")) t.remove();
  }, true);

  // The list's thumbnail tokens expire; re-fetch the rows before they do, and on return to a stale tab.
  document.addEventListener("DOMContentLoaded", function () {
    var rows = document.getElementById("rows");
    if (!rows || !window.htmx) return;
    var every = Number(rows.dataset.refreshMs) || 0;
    if (!every) return;
    var at = Date.now();
    function refresh() { at = Date.now(); htmx.trigger(rows, "refresh"); }
    setInterval(function () { if (!document.hidden) refresh(); }, every);
    document.addEventListener("visibilitychange", function () {
      if (!document.hidden && Date.now() - at > every) refresh();
    });
  });

  var wasLocked = false;
  function refresh(id) {
    var n = document.getElementById(id);
    if (n && window.htmx) htmx.trigger(n, "refresh");
  }
  function askLock() {
    wasLocked = Boolean(document.getElementById("locked"));
    refresh("lock-state");
  }
  document.addEventListener("htmx:beforeOnLoad", function (e) {
    if (e.target.id === "lock-state" && e.detail.xhr.status === 401) e.preventDefault();
  });
  document.addEventListener("htmx:afterSwap", function (e) {
    if (e.target.id !== "lock-state") return;
    var locked = Boolean(document.getElementById("locked"));
    document.querySelectorAll("[data-while-open]").forEach(function (n) {
      if (locked) n.querySelectorAll("dialog[open]").forEach(function (dlg) { dlg.close(); });
      n.hidden = locked;
    });
    document.querySelectorAll("[data-while-locked]").forEach(function (n) { n.hidden = !locked; });
    if (locked !== wasLocked) refresh("attachments");
  });

  document.addEventListener("htmx:configRequest", function (e) {
    var list = e.target.id === "rows" && e.target.querySelector("[data-list-url]");
    if (!list) return;
    e.detail.path = list.dataset.listUrl;
    e.detail.parameters.shown = list.querySelectorAll(".card-item").length;
  });

  function csrf() {
    var m = document.querySelector('meta[name="csrf-token"]');
    return m ? m.content : "";
  }

  function toast(text) {
    window.dispatchEvent(new CustomEvent("toast", { detail: String(text || loc("Đã có lỗi xảy ra")) }));
  }

  function themeFrames() {
    var theme = root.classList.contains("dark") ? "dark" : "light";
    document.querySelectorAll("iframe").forEach(function (f) { f.contentWindow.postMessage({ k: "theme", theme: theme }, "*"); });
  }
  async function saveTheme(theme) {
    var before = root.dataset.theme;
    root.dataset.theme = theme;
    paintTheme();
    try {
      var res = await fetch("/settings/theme", { method: "POST", body: new URLSearchParams({ theme: theme }), headers: { "X-CSRF-Token": csrf(), "X-Requested-With": "fetch" } });
      checkSession(res);
      if (!res.ok) throw new Error(await res.text());
      themeFrames();
    } catch (err) {
      root.dataset.theme = before;
      paintTheme();
      toast(err.message);
    }
  }
  document.addEventListener("DOMContentLoaded", function () {
    var old = localStorage.getItem("theme");
    if (!member || !old) return;
    localStorage.removeItem("theme");
    if (root.dataset.theme === "system" && (old === "dark" || old === "light")) saveTheme(old);
  });

  document.addEventListener("submit", function (e) {
    var form = e.target;
    if (!form.matches("form[data-once]")) return;
    if (form.dataset.sent) e.preventDefault();
    else {
      form.dataset.sent = "1";
      setTimeout(function () { delete form.dataset.sent; }, 20000);
    }
  });
  window.addEventListener("pageshow", function () {
    document.querySelectorAll("form[data-once]").forEach(function (form) { delete form.dataset.sent; });
  });
  var copyWaiting;
  document.addEventListener("htmx:beforeRequest", function (e) {
    var body = e.detail.target;
    if (!body || body.id !== "copy-body") return;
    if (copyWaiting === undefined) copyWaiting = body.innerHTML;
    else body.innerHTML = copyWaiting;
  });

  document.addEventListener("htmx:responseError", function (e) {
    toast(e.detail.xhr.responseText);
  });
  document.addEventListener("htmx:sendError", function () {
    toast(loc("Lỗi mạng, hãy thử lại"));
  });
  document.addEventListener("htmx:afterRequest", function (e) {
    var el = e.detail.elt;
    if (e.detail.successful && el.matches("form[data-reset]")) el.reset();
  });

  // A frame load is ours only right after the view page set its src (the first one comes from the template);
  // any other load is the frame navigating itself, and it gets no data until the page sets src again.
  // app.js runs in <head> before the iframe exists, so this capture listener sees every load.
  var frameLoads = new WeakMap();
  function frameState(f) {
    var st = frameLoads.get(f);
    if (!st) frameLoads.set(f, (st = { expect: true, trusted: false }));
    return st;
  }
  window.TPFrameTrusted = function (f) { return frameState(f).trusted; };
  document.addEventListener("load", function (e) {
    if (e.target.tagName !== "IFRAME" || !e.target.hasAttribute("x-ref")) return;
    var st = frameState(e.target);
    st.trusted = st.expect;
    if (st.expect && st.next) st.version = st.next;
    st.expect = false;
  }, true);

  // ---- @mentions: the picker and highlights for page comments (design comments have their own in the runtime) ----
  var people = {};
  // One fetch per page; a failure leaves the picker closed and is retried on the next use.
  function loadPeople(url) {
    if (!people[url]) {
      people[url] = fetch(url, { headers: { "X-Requested-With": "fetch" } })
        .then(function (res) {
          if (!res.ok) throw new Error(res.status);
          return res.json();
        })
        .then(function (d) { return d.people || []; })
        .catch(function () {
          delete people[url];
          return [];
        });
    }
    return people[url];
  }
  function fold(s) {
    return String(s).normalize("NFD").replace(/\p{M}/gu, "").replace(/[đĐ]/g, "d").toLowerCase();
  }
  // Same rules as design-comments@1.js and the server's mentionRE.
  function mentionAt(text, caret) {
    var m = /(?:^|[^\p{L}\p{N}_])@(\S{0,64})$/u.exec(text.slice(0, caret));
    return m ? { start: caret - m[1].length - 1, q: m[1] } : null;
  }
  // Word starts (name words, token, email) rank before mid-word matches, then the cap of 6.
  function rankPeople(list, f) {
    function rank(p) {
      var name = fold(p.name), tok = p.token.slice(1).toLowerCase(), email = p.email.toLowerCase();
      if (!f || name.split(/\s+/).some(function (w) { return w.startsWith(f); }) || tok.startsWith(f) || email.startsWith(f)) return 0;
      return name.includes(f) || tok.includes(f) || email.includes(f) ? 1 : 2;
    }
    return list.map(function (p) { return [rank(p), p]; })
      .filter(function (x) { return x[0] < 2; })
      .sort(function (a, b) { return a[0] - b[0]; })
      .map(function (x) { return x[1]; })
      .slice(0, 6);
  }
  function mentionParts(text, list) {
    var known = new Set(list.map(function (p) { return p.token.toLowerCase(); }));
    var re = /(^|[^\p{L}\p{N}_])@(~[0-9]{1,19}|[A-Za-z0-9._-]+(?:@[A-Za-z0-9.-]+\.[A-Za-z]{2,})?)/gu, out = [], at = 0, m;
    while ((m = re.exec(text))) {
      var tok = "@" + m[2].replace(/\.+$/, ""), i = m.index + m[1].length;
      if (!known.has(tok.toLowerCase())) continue;
      if (i > at) out.push(document.createTextNode(text.slice(at, i)));
      var span = document.createElement("span");
      span.className = "mention";
      span.textContent = tok;
      out.push(span);
      at = i + tok.length;
    }
    if (at < text.length) out.push(document.createTextNode(text.slice(at)));
    return out;
  }
  function highlight(root) {
    var ps = root.querySelectorAll("[data-mentions]");
    if (!ps.length) return;
    loadPeople(ps[0].dataset.mentions).then(function (list) {
      if (!list.length) return;
      ps.forEach(function (p) { p.replaceChildren.apply(p, mentionParts(p.textContent, list)); });
    });
  }
  document.addEventListener("DOMContentLoaded", function () { highlight(document); });
  document.addEventListener("htmx:afterSwap", function (e) { highlight(e.detail.target); });

  var mp = null; // open picker: textarea, listbox, start of the @word, matches, active index
  function mClose() {
    if (!mp) return;
    mp.ta.removeAttribute("aria-activedescendant");
    mp.ta.setAttribute("aria-expanded", "false");
    mp.ul.hidden = true;
    mp = null;
  }
  function mPaint() {
    mp.ul.replaceChildren();
    mp.items.forEach(function (p, k) {
      var li = document.createElement("li");
      li.id = "mention-opt-" + k;
      li.setAttribute("role", "option");
      li.setAttribute("aria-selected", String(k === mp.i));
      li.textContent = p.label || p.name + " · " + p.email;
      // pointerdown + preventDefault: the textarea keeps focus and its caret.
      li.addEventListener("pointerdown", function (e) { e.preventDefault(); mp.i = k; mPut(); });
      mp.ul.appendChild(li);
    });
    mp.ta.setAttribute("aria-activedescendant", "mention-opt-" + mp.i);
    mp.ta.setAttribute("aria-expanded", "true");
    mp.ul.hidden = false;
  }
  function mPut() {
    var it = mp.items[mp.i], ta = mp.ta, tok = (it.insert || it.token) + " ", c = mp.start + tok.length;
    ta.value = ta.value.slice(0, mp.start) + tok + ta.value.slice(ta.selectionStart);
    ta.setSelectionRange(c, c);
    mClose();
  }
  function pageQuery(text, caret) {
    var before = text.slice(0, caret), start = before.lastIndexOf("[[");
    if (start < 0) return null;
    var q = before.slice(start + 2);
    return q.length > 80 || /[\]\n]/.test(q) ? null : { start: start, q: q };
  }
  function quickPages(q) {
    return fetch("/quick?q=" + encodeURIComponent(q), { headers: { "X-Requested-With": "fetch" } })
      .then(function (res) {
        if (!res.ok) throw new Error(res.status);
        return res.json();
      })
      .then(function (d) {
        return (d.pages || []).map(function (p) { return { id: p.id, title: p.title, kind: p.kind || "", url: location.origin + "/a/" + p.id }; });
      });
  }
  var pageAsk = 0;
  document.addEventListener("input", function (e) {
    var ta = e.target;
    if (!ta.matches || !ta.matches("textarea[data-mention]")) return;
    var pq = ta.selectionStart === ta.selectionEnd ? pageQuery(ta.value, ta.selectionStart) : null, mine = ++pageAsk;
    if (pq) {
      quickPages(pq.q).then(function (list) {
        var ul = document.getElementById(ta.getAttribute("aria-controls"));
        if (mine !== pageAsk || !list.length || !ul || document.activeElement !== ta) return mClose();
        mp = { ta: ta, ul: ul, start: pq.start, items: list.slice(0, 8).map(function (p) { return { label: p.title, insert: p.url }; }), i: 0 };
        mPaint();
      }, mClose);
      return;
    }
    loadPeople(ta.dataset.mention).then(function (list) {
      var at = ta.selectionStart === ta.selectionEnd ? mentionAt(ta.value, ta.selectionStart) : null;
      var items = at ? rankPeople(list, fold(at.q)) : [];
      var ul = document.getElementById(ta.getAttribute("aria-controls"));
      if (!items.length || !ul || document.activeElement !== ta) return mClose();
      mp = { ta: ta, ul: ul, start: at.start, items: items, i: 0 };
      mPaint();
    });
  });
  document.addEventListener("keydown", function (e) {
    if (!mp || e.target !== mp.ta) return;
    var n = mp.items.length;
    if (e.key === "ArrowDown" || e.key === "ArrowUp") { mp.i = (mp.i + (e.key === "ArrowDown" ? 1 : n - 1)) % n; mPaint(); }
    else if ((e.key === "Enter" || e.key === "Tab") && !e.isComposing && e.keyCode !== 229) mPut();
    else if (e.key === "Escape") mClose();
    else return;
    e.preventDefault();
    e.stopPropagation();
  }, true);
  document.addEventListener("focusout", function (e) { if (mp && e.target === mp.ta) mClose(); });

  function mb(bytes) {
    return Math.round(bytes / 1048576) + " MB";
  }

  // Mirrors the server limits so an oversized upload never reaches a 413 the browser may report as "Failed to fetch".
  function checkLimits(files, d) {
    if (files.length > Number(d.maxFiles)) return loc("Quá nhiều tệp: {0} (tối đa {1})", files.length, d.maxFiles);
    var total = 0;
    for (var i = 0; i < files.length; i++) {
      if (files[i].size > Number(d.maxFileBytes)) return loc("{0} lớn hơn {1}", files[i].name, mb(d.maxFileBytes));
      total += files[i].size;
    }
    if (total > Number(d.maxVersionBytes)) return loc("Tổng dung lượng quá lớn: {0} (tối đa {1})", mb(total), mb(d.maxVersionBytes));
    return "";
  }

  // An expired session answers fetch with 401; send the user to sign in and back here.
  function checkSession(res) {
    if (res.status === 401) {
      window.location.assign("/login?next=" + encodeURIComponent(location.pathname + location.search));
      throw new Error(loc("Phiên đã hết hạn, đang đăng nhập lại"));
    }
  }

  function clicked() { return !navigator.userActivation || navigator.userActivation.isActive; }

  function ownURL(endpoint) { return endpoint + (endpoint.includes("?") ? "&" : "?") + "own=1"; }

  async function freshURL(endpoint, st) {
    var res = await fetch(endpoint, { headers: { "X-Requested-With": "fetch" } });
    checkSession(res);
    if (!res.ok) throw new Error(await res.text());
    var fresh = await res.json();
    if (fresh.shell === false && document.querySelector("[data-ai-frame]")) {
      location.reload();
      throw new Error(loc("Trang vừa đổi, đang tải lại"));
    }
    if (st) st.next = fresh.version;
    return fresh.url;
  }

  function dispositionName(cd) {
    var m = /filename\*=UTF-8''([^;]+)/i.exec(cd || "");
    if (m) {
      try {
        return decodeURIComponent(m[1]);
      } catch (err) {} // malformed escape: use the ASCII fallback
    }
    m = /filename="([^"]*)"/i.exec(cd || "");
    return m ? m[1] : "export.png";
  }

  // Fetches an export and saves it under the server's filename; errors become a toast so the page stays.
  async function downloadExport(url, method) {
    try {
      var opts = { credentials: "same-origin", headers: { "X-Requested-With": "fetch" } };
      if (method === "post") {
        opts.method = "POST";
        opts.headers["X-CSRF-Token"] = csrf();
      }
      var res = await fetch(url, opts);
      checkSession(res);
      if (!res.ok) throw new Error(await res.text());
      var href = URL.createObjectURL(await res.blob());
      var a = document.createElement("a");
      a.href = href;
      a.download = dispositionName(res.headers.get("Content-Disposition"));
      document.body.appendChild(a);
      a.click();
      a.remove();
      setTimeout(function () { URL.revokeObjectURL(href); }, 1000);
    } catch (err) {
      toast(err.message);
    }
  }

  // Menu exports go through fetch so errors show as a toast and the item shows progress while Chrome renders.
  document.addEventListener("click", function (e) {
    var a = e.target.closest && e.target.closest("a[data-export]");
    if (!a) return;
    e.preventDefault();
    if (a.getAttribute("aria-disabled") === "true") return;
    var label = a.textContent;
    a.setAttribute("aria-disabled", "true");
    a.textContent = loc("Đang xuất…");
    downloadExport(a.href, a.dataset.method).finally(function () {
      a.removeAttribute("aria-disabled");
      a.textContent = label;
    });
  });

  document.addEventListener("click", function (e) {
    var pick = e.target.closest && e.target.closest("[data-kind-pick]");
    if (!pick) return;
    document.querySelectorAll("[data-kind-pick]").forEach(function (b) { b.setAttribute("aria-pressed", String(b === pick)); });
    document.querySelectorAll("[data-kind-group]").forEach(function (g) { g.hidden = Boolean(pick.dataset.kindPick) && g.dataset.kindGroup !== pick.dataset.kindPick; });
  });

  document.addEventListener("input", function (e) {
    var filters = e.target.matches('[role="search"] [name="q"]') && document.querySelector(".filter-form");
    if (!filters) return;
    filters.elements.q.value = e.target.value;
    document.querySelectorAll("[data-chip]").forEach(function (a) {
      var url = new URL(a.href);
      if (e.target.value) url.searchParams.set("q", e.target.value); else url.searchParams.delete("q");
      a.href = url;
    });
  });

  function smartForm(form) {
    function current(name) {
      var parts = name.split("@"), el = form.elements[parts[0]];
      if (!parts[1]) return el.disabled ? "" : el.value;
      return el.selectedOptions[0] ? el.selectedOptions[0].dataset[parts[1]] : "";
    }
    function holds(rule) {
      return rule.split(" ").every(function (one) {
        var at = one.indexOf("="), value = current(one.slice(0, at)), wanted = one.slice(at + 1);
        return wanted === "*" ? value !== "" : wanted.split(",").indexOf(value) >= 0;
      });
    }
    function fields(el) { return el.matches("input, select, textarea") ? [el] : Array.from(el.querySelectorAll("input, select, textarea")); }
    function show() {
      form.querySelectorAll("[data-when]").forEach(function (el) {
        var on = holds(el.dataset.when);
        el.hidden = !on;
        fields(el).forEach(function (f) { f.disabled = !on; });
      });
    }
    var waiting = Array.from(form.querySelectorAll("[data-slot]")).filter(function (el) { return !form.elements[el.dataset.slot].value; });
    waiting.forEach(function (el) { el.hidden = true; });
    form.querySelectorAll("[data-slot-add]").forEach(function (button) {
      function next() { return waiting.find(function (el) { return el.hidden && el.dataset.slot.startsWith(button.dataset.slotAdd); }); }
      button.hidden = !next();
      button.addEventListener("click", function () {
        var el = next();
        el.hidden = false;
        fields(el)[0].focus();
        button.hidden = !next();
      });
    });
    form.addEventListener("change", show);
    show();
  }
  document.addEventListener("DOMContentLoaded", function () { document.querySelectorAll("form[data-smart]").forEach(smartForm); });

  document.addEventListener("change", function (e) {
    var t = e.target;
    if (t.matches && t.matches("[data-autosubmit]") && t.form) t.form.requestSubmit();
  });

  function morning(days) {
    var now = new Date();
    return new Date(now.getFullYear(), now.getMonth(), now.getDate() + days, 9);
  }
  function remindTime(when, local) {
    if (when === "hour") return new Date(Date.now() + 3600000);
    if (when === "tomorrow") return morning(1);
    if (when === "monday") return morning((8 - new Date().getDay()) % 7 || 7);
    return new Date(local);
  }
  function localInput(at) {
    var two = function (n) { return String(n).padStart(2, "0"); };
    return at.getFullYear() + "-" + two(at.getMonth() + 1) + "-" + two(at.getDate()) + "T" + two(at.getHours()) + ":" + two(at.getMinutes());
  }
  function clockText(at) { return new Intl.DateTimeFormat(root.lang, { weekday: "short", day: "numeric", month: "numeric", hour: "2-digit", minute: "2-digit" }).format(at); }
  var remindTurn = 0;
  function openReminder(d) {
    var dlg = document.getElementById("remind"), form = dlg.querySelector("[data-remind-form]"), f = form.elements;
    remindTurn++;
    dlg.querySelector("[data-remind-save]").disabled = false;
    form.reset();
    form.setAttribute("action", d.remind);
    dlg.querySelector("#remind-title").textContent = d.at ? dlg.dataset.edit : dlg.dataset.add;
    dlg.querySelector("[data-remind-error]").hidden = true;
    f.ref.value = d.ref || "";
    f.at.value = "";
    f.note.value = d.note || "";
    f.local.min = localInput(new Date());
    f.local.value = localInput(d.at ? new Date(d.at) : morning(1));
    if (d.at) f.when.value = "pick";
    form.querySelectorAll("[data-remind-at]").forEach(function (n) { n.textContent = clockText(remindTime(n.dataset.remindAt)); });
    form.dispatchEvent(new Event("change"));
    dlg.showModal();
    form.querySelector("[name=when]:checked").focus();
  }
  document.addEventListener("change", function (e) {
    var form = e.target.form;
    if (form && form.matches("[data-remind-form]")) form.elements.at.value = "";
  });
  document.addEventListener("click", function (e) {
    var b = e.target.closest && e.target.closest("[data-remind]"), shut = e.target.closest && e.target.closest("[data-remind-close]");
    if (shut || e.target.id === "remind") return document.getElementById("remind").close();
    if (!b) return;
    var menu = b.closest("details");
    if (menu) {
      menu.open = false;
      menu.querySelector("summary").focus();
    }
    openReminder(b.dataset);
  });
  document.addEventListener("submit", async function (e) {
    var form = e.target;
    if (!form.matches || !form.matches("[data-remind-form]")) return;
    e.preventDefault();
    var f = form.elements, dlg = form.closest("dialog"), alert = dlg.querySelector("[data-remind-error]"), save = dlg.querySelector("[data-remind-save]");
    var at = f.at.value ? new Date(f.at.value) : remindTime(f.when.value, f.local.value);
    if (save.disabled || isNaN(at)) return;
    var turn = remindTurn, action = form.getAttribute("action"), current = function () { return turn === remindTurn; };
    save.disabled = true;
    f.at.value = at.toISOString();
    try {
      var res = await fetch(action, { method: "POST", body: new URLSearchParams(new FormData(form)), headers: { "X-CSRF-Token": csrf(), "X-Requested-With": "fetch" } });
      checkSession(res);
      if (!res.ok) {
        if (current()) f.at.value = "";
        throw new Error(await res.text());
      }
      if (current()) {
        dlg.close();
        if (action.startsWith("/reminders/")) return window.location.reload();
      }
      toast(loc("Sẽ nhắc bạn lúc {0}", clockText(at)));
    } catch (err) {
      var text = err instanceof TypeError ? loc("Lỗi mạng, hãy thử lại") : err.message;
      if (!current()) return toast(text);
      alert.textContent = text;
      alert.hidden = false;
    } finally {
      if (current()) save.disabled = false;
    }
  });

  (function quickSwitcher() {
    var dlg, input, list, items = [], active = -1, seq = 0, timer = 0;

    function option(it, i) {
      var li = document.createElement("li");
      li.id = "quick-opt-" + i;
      li.className = "quick-opt";
      li.setAttribute("role", "option");
      li.setAttribute("aria-selected", i === active ? "true" : "false");
      var title = document.createElement("span");
      title.className = "truncate";
      title.textContent = it.title;
      var meta = document.createElement("span");
      meta.className = "quick-meta";
      meta.textContent = (it.recent ? loc("Mở gần đây · ") : "") + it.owner;
      li.append(title, meta);
      li.addEventListener("pointerdown", function (e) { e.preventDefault(); go(i); });
      return li;
    }

    function render() {
      list.replaceChildren(...items.map(option));
      if (!items.length) {
        var none = document.createElement("li");
        none.className = "px-3 py-2 text-sm text-muted";
        none.textContent = input.value.trim() ? loc("Không có trang nào khớp") : loc("Chưa mở trang nào gần đây");
        list.appendChild(none);
      }
      if (active >= 0) {
        input.setAttribute("aria-activedescendant", "quick-opt-" + active);
        list.children[active].scrollIntoView({ block: "nearest" });
      } else {
        input.removeAttribute("aria-activedescendant");
      }
    }

    function load() {
      var n = ++seq;
      fetch("/quick?q=" + encodeURIComponent(input.value), { headers: { "X-Requested-With": "fetch" } })
        .then(function (r) {
          if (!r.ok) return r.text().then(function (t) { throw new Error(t); });
          return r.json();
        })
        .then(function (d) {
          if (n !== seq) return;
          items = (d.pages || []).concat(d.matches || []);
          active = items.length ? 0 : -1;
          render();
        })
        .catch(function (err) { if (n === seq) toast(err.message); });
    }

    function go(i) { if (items[i]) window.location.assign(items[i].url); }

    function move(by) {
      if (!items.length) return;
      active = (active + by + items.length) % items.length;
      render();
    }

    function open() {
      input.value = "";
      items = [];
      active = -1;
      render();
      dlg.showModal();
      input.focus();
      load();
    }

    document.addEventListener("DOMContentLoaded", function () {
      dlg = document.getElementById("quick");
      if (!dlg) return;
      input = document.getElementById("quick-input");
      list = document.getElementById("quick-list");
      input.addEventListener("input", function () {
        clearTimeout(timer);
        timer = setTimeout(load, 150);
      });
      input.addEventListener("keydown", function (e) {
        if (e.key === "ArrowDown") { e.preventDefault(); move(1); }
        else if (e.key === "ArrowUp") { e.preventDefault(); move(-1); }
        else if (e.key === "Enter") { e.preventDefault(); go(active); }
      });
      dlg.addEventListener("click", function (e) { if (e.target === dlg) dlg.close(); });
      document.querySelectorAll("[data-quick-open]").forEach(function (b) { b.addEventListener("click", open); });
    });

    document.addEventListener("keydown", function (e) {
      if (!dlg || !(e.metaKey || e.ctrlKey) || e.altKey || e.shiftKey || e.key.toLowerCase() !== "k") return;
      e.preventDefault();
      if (dlg.open) dlg.close(); else open();
    });

    window.addEventListener("message", function (e) {
      if (!dlg || !e.data || e.data.k !== "quick-open") return;
      var ours = Array.prototype.some.call(document.querySelectorAll("iframe"), function (f) { return f.contentWindow === e.source; });
      if (!ours) return;
      if (dlg.open) dlg.close(); else open();
    });
  })();

  document.addEventListener("alpine:init", function () {
    Alpine.data("theme", function () {
      return {
        toggle: function () {
          var next = root.classList.contains("dark") ? "light" : "dark";
          if (member) return saveTheme(next);
          localStorage.setItem("public-theme", next);
          paintTheme();
          themeFrames();
        },
      };
    });

    Alpine.data("viewMode", function () {
      function set(v) { document.documentElement.dataset.view = v; localStorage.setItem("view", v); }
      return {
        mode: document.documentElement.dataset.view,
        get isGrid() { return String(this.mode === "grid"); },
        get isList() { return String(this.mode === "list"); },
        grid: function () { this.mode = "grid"; set("grid"); },
        list: function () { this.mode = "list"; set("list"); },
      };
    });

    Alpine.data("toasts", function () {
      return {
        items: [],
        seq: 0,
        init: function () {
          var self = this;
          window.addEventListener("toast", function (e) {
            var id = ++self.seq;
            self.items.push({ id: id, text: e.detail });
            setTimeout(function () {
              self.items = self.items.filter(function (t) { return t.id !== id; });
            }, 5000);
          });
        },
      };
    });

    Alpine.data("copy", function () {
      return {
        copy: async function () {
          var d = this.$root.dataset;
          try {
            await navigator.clipboard.writeText(d.copy);
            toast(d.done || loc("Đã sao chép"));
          } catch (err) {
            toast(loc("Không sao chép được, hãy chọn và chép thủ công"));
          }
        },
      };
    });

    Alpine.data("modal", function () {
      return {
        init: function () {
          var dlg = this.$refs.dlg, menu = this.$root.closest("details");
          if (!menu) return;
          dlg.addEventListener("close", function () {
            menu.open = false;
            menu.querySelector("summary").focus();
          });
        },
        open: function () { this.$refs.dlg.showModal(); },
        close: function () { this.$refs.dlg.close(); },
      };
    });

    // Uploads go through fetch so folder paths survive (webkitRelativePath) and the token rides in a header.
    Alpine.data("upload", function () {
      return {
        busy: false,
        summary: "",
        get idle() { return !this.busy; },
        pick: function (e) {
          var other = this.$root.querySelectorAll('input[type="file"]');
          other.forEach(function (input) { if (input !== e.target) input.value = ""; });
          var n = e.target.files.length;
          this.summary = n ? loc("Đã chọn {0} tệp", n) : "";
        },
        submit: async function () {
          var form = this.$root;
          var fd = new FormData();
          form.querySelectorAll("input:not([type=file])").forEach(function (i) { if (i.name) fd.append(i.name, i.value); });
          var files = [];
          form.querySelectorAll('input[type="file"]').forEach(function (input) {
            Array.prototype.forEach.call(input.files, function (f) {
              fd.append("files", f, f.webkitRelativePath || f.name);
              files.push(f);
            });
          });
          if (!files.length) return toast(loc("Hãy chọn ít nhất một tệp"));
          var tooBig = checkLimits(files, form.dataset);
          if (tooBig) return toast(tooBig);
          this.busy = true;
          try {
            var res = await fetch(form.action, {
              method: "POST",
              body: fd,
              headers: { "X-CSRF-Token": csrf(), "X-Requested-With": "fetch" },
            });
            checkSession(res);
            if (!res.ok) throw new Error(await res.text());
            window.location.assign(res.url);
          } catch (err) {
            toast(err.message);
            this.busy = false;
          }
        },
      };
    });

    // Swaps in a fresh content URL when the tab returns after the token is close to expiry.
    Alpine.data("frame", function () {
      return {
        loadedAt: Date.now(),
        unsent: false,
        presenting: false,
        presentedAt: 0,
        putOff: false,
        newer: false,
        stale: false,
        get aged() { return this.stale && !this.newer; },
        again: function () { location.reload(); },
        lookForNewer: async function () {
          var shown = Number(this.$root.dataset.shownVersion);
          if (this.newer || document.visibilityState !== "visible" || navigator.onLine === false) return;
          try {
            var res = await fetch(ownURL(this.$root.dataset.endpoint), { headers: { "X-Requested-With": "fetch" } });
            if (res.ok) this.newer = (await res.json()).version > shown;
          } catch (err) { return; }
        },
        init: function () {
          var self = this;
          if (this.$root.dataset.shownVersion) {
            var look = function () { self.lookForNewer(); };
            document.addEventListener("visibilitychange", look);
            window.addEventListener("focus", look);
            setInterval(look, 60000);
          }
          var PRESENT_MAX_MS = 4 * 3600000;
          var refreshMs = Number(this.$root.dataset.refreshMs);
          var check = function () {
            if (document.visibilityState !== "visible" || Date.now() - self.loadedAt <= refreshMs || self.unsent) return;
            if (self.$root.dataset.shownVersion) return void (self.stale = true);
            self.putOff = self.presenting && Date.now() - self.presentedAt < PRESENT_MAX_MS;
            if (!self.putOff) self.reload();
          };
          window.addEventListener("message", function (e) {
            var d = e.data, own = self.$refs.frame;
            if (e.source !== own.contentWindow || !frameState(own).trusted || !d || d.k !== "presenting") return;
            self.presenting = d.on === true;
            if (self.presenting) self.$root.dataset.presenting = "";
            else delete self.$root.dataset.presenting;
            if (self.presenting) self.presentedAt = self.presentedAt || Date.now();
            else if (self.putOff) check();
          });
          // A member board keeps its stream alive on a live token; reloading would only drop it.
          if (this.$root.dataset.live === undefined) {
            document.addEventListener("visibilitychange", check);
            window.addEventListener("focus", check);
            document.addEventListener("visibilitychange", function () {
              if (document.visibilityState === "visible" && navigator.onLine !== false) askLock();
            });
          }
          // iOS ignores interactive-widget, so the board frame follows the visual viewport above the keyboard.
          var vv = window.visualViewport;
          if (this.$root.dataset.board !== undefined && vv) {
            var css = document.documentElement.style;
            var fit = function () {
              css.setProperty("--board-top", vv.offsetTop + "px");
              css.setProperty("--board-h", vv.height + "px");
            };
            vv.addEventListener("resize", fit);
            vv.addEventListener("scroll", fit);
            fit();
          }
          // Design focus view asks for an artboard PNG; trust only our own frame and the live store's id rule.
          var png = this.$root.dataset.exportPng;
          if (png) {
            var frame = this.$refs.frame;
            window.addEventListener("message", function (e) {
              var d = e.data;
              if (e.source !== frame.contentWindow || !frameState(frame).trusted || !clicked() || !d || d.k !== "export-png") return;
              if (typeof d.artboard !== "string" || !/^[A-Za-z0-9_.~:@+-]{1,40}$/.test(d.artboard)) return;
              downloadExport(png + "?artboard=" + encodeURIComponent(d.artboard));
            });
            // The runtime shows its "Tải PNG" button only after this; the frame may have loaded before Alpine started.
            var ready = function () { frame.contentWindow.postMessage({ k: "export-ready" }, "*"); };
            frame.addEventListener("load", ready);
            ready();
          }
          var src = this.$refs.frame.getAttribute("src"), wanted = themedURL(src);
          if (wanted !== src) {
            frameState(this.$refs.frame).expect = true;
            this.$refs.frame.src = wanted;
          }
          var ownFrame = this.$refs.frame, endpoint = this.$root.dataset.endpoint;
          if (this.$root.dataset.form !== undefined) {
            var firstVersion = this.$root.dataset.frameVersion;
            window.addEventListener("message", function (e) {
              var d = e.data;
              if (e.source !== ownFrame.contentWindow || !frameState(ownFrame).trusted || !d) return;
              if (d.k === "form-dirty") self.unsent = d.on === true;
              if (d.k !== "form-token" || typeof d.n !== "number") return;
              var loaded = frameState(ownFrame).version || firstVersion;
              freshURL(endpoint.split("?")[0] + (loaded ? "?v=" + loaded : "")).then(function (url) { ownFrame.contentWindow.postMessage({ k: "form-token", n: d.n, url: url }, "*"); }, function () {});
            });
          }
          var peopleURL = this.$root.dataset.people;
          if (this.$root.dataset.live !== undefined) {
            var dframe = this.$refs.frame, st = frameState(dframe), canSearch = this.$root.dataset.pageSearch !== undefined;
            var remindURL = this.$root.dataset.reminders, canRemind = Boolean(remindURL && document.getElementById("remind"));
            var post = function (m) { if (st.trusted) dframe.contentWindow.postMessage(m, "*"); };
            var thread = function () {
              if (location.hash.startsWith("#card=")) {
                try { post({ k: "open-card", id: decodeURIComponent(location.hash.slice(6)) }); } catch (err) {}
                return;
              }
              if (location.hash.startsWith("#block=")) {
                try { post({ k: "open-block", id: decodeURIComponent(location.hash.slice(7)) }); } catch (err) {}
                return;
              }
              if (!location.hash.startsWith("#thread=")) return;
              try { post({ k: "open-thread", id: decodeURIComponent(location.hash.slice(8)) }); } catch (err) {} // malformed link: ignore
            };
            var greet = function () {
              if (!st.trusted) return;
              // Names and tokens only: emails never enter the frame.
              if (peopleURL) loadPeople(peopleURL).then(function (list) {
                post({ k: "people", list: list.map(function (p) { return { id: p.id, name: p.name, token: p.token }; }) });
              });
              if (canRemind) post({ k: "remind-ready" });
              loadTerms();
              loadAway();
              thread();
            };
            var awayURL = this.$root.dataset.away, awayAt = 0;
            var loadAway = async function () {
              if (!awayURL) return;
              awayAt = Date.now();
              try {
                var res = await fetch(awayURL, { headers: { "X-Requested-With": "fetch" } });
                if (res.status >= 500) return;
                post(Object.assign({ k: "away", days: {} }, res.ok && await res.json()));
              } catch (err) { return; }
            };
            if (awayURL) document.addEventListener("visibilitychange", function () { if (document.visibilityState === "visible" && Date.now() - awayAt >= 60000) loadAway(); });
            var termsURL = this.$root.dataset.glossary, termForm = this.$root.dataset.glossaryForm, termsAt = 0, terms = {}, termsTag = null;
            var loadTerms = async function () {
              if (!termsURL) return;
              termsAt = Date.now();
              try {
                var res = await fetch(termsURL, { headers: Object.assign({ "X-Requested-With": "fetch" }, termsTag && { "If-None-Match": termsTag }) });
                if (res.status >= 500) return;
                if (res.status !== 304) {
                  terms = res.ok ? await res.json() : {};
                  termsTag = res.ok ? res.headers.get("ETag") : null;
                }
                post({ k: "glossary", on: terms.on === true, terms: terms.terms || [] });
              } catch (err) { return; }
            };
            if (termsURL) document.addEventListener("visibilitychange", function () { if (document.visibilityState === "visible" && Date.now() - termsAt >= 60000) loadTerms(); });
            if (termsURL) setInterval(function () { if (document.visibilityState === "visible") loadTerms(); }, 60000);
            if (termsURL) document.addEventListener("keydown", function (e) { if (e.key === "Escape") post({ k: "glossary-close" }); });
            window.addEventListener("message", function (e) {
              var d = e.data;
              if (!termForm || e.source !== dframe.contentWindow || !st.trusted || !clicked() || !d || d.k !== "glossary-add" || typeof d.term !== "string") return;
              location.assign(termForm + "&term=" + encodeURIComponent(d.term.slice(0, 80)));
            });
            dframe.addEventListener("load", greet);
            greet();
            window.addEventListener("message", function (e) {
              var d = e.data;
              if (e.source !== dframe.contentWindow || !st.trusted || !d || d.k !== "lock") return;
              if ((d.on === true) !== Boolean(document.getElementById("locked"))) askLock();
            });
            var viewsOf = null, decisionsURL = this.$root.dataset.decisions;
            window.addEventListener("message", function (e) {
              var d = e.data;
              if (e.source !== dframe.contentWindow || !st.trusted || !d || typeof d.n !== "number") return;
              var answer = function (m) { post(Object.assign({ k: d.k, n: d.n }, m)); };
              if (d.k === "page-search" && canSearch) {
                quickPages(String(d.q || "").slice(0, 100)).then(function (list) { answer({ pages: list }); }, function () { answer({ pages: [] }); });
              }
              if (d.k === "decision-find" && decisionsURL) {
                var here = new URLSearchParams(decisionsURL.split("?")[1]).get("except");
                var links = Array.isArray(d.links) ? d.links.filter(function (l) { return l && typeof l.page === "string" && typeof l.block === "string"; }).slice(0, 50) : null;
                if (links ? !links.length : !canSearch) return answer({ items: [] });
                var find = links ? decisionsURL.split("?")[0] + "?" + links.map(function (l) { return "link=" + encodeURIComponent(l.page + "#" + l.block); }).join("&") : decisionsURL + "&q=" + encodeURIComponent(String(d.q || "").slice(0, 80));
                fetch(find, { headers: { "X-Requested-With": "fetch" } }).then(function (r) { return r.ok ? r.json() : {}; })
                  .then(function (found) { answer({ items: (found.items || []).map(function (x) { return links ? Object.assign({ here: x.page_id === here }, x) : x; }) }); }).catch(function () { answer({ items: [] }); });
              }
              if (d.k === "db-views") {
                var who = Number.isInteger(d.who) ? d.who : 0;
                if (viewsOf === null) viewsOf = who;
                if (who !== viewsOf) return answer({ views: null });
                var vkey = "db-views:" + endpoint + ":" + who;
                try {
                  if (typeof d.set === "string" && d.set.length <= 50000) localStorage.setItem(vkey, d.set);
                  answer({ views: localStorage.getItem(vkey) });
                } catch (err) {
                  answer({ views: null });
                }
              }
            });
            window.addEventListener("hashchange", thread);
            window.addEventListener("message", function (e) {
              var d = e.data;
              if (!canRemind || e.source !== dframe.contentWindow || !st.trusted || !clicked() || !d || d.k !== "remind" || typeof d.id !== "string") return;
              if (/^[A-Za-z0-9_.~:@+-]{1,40}$/.test(d.id)) openReminder({ remind: remindURL, ref: "t" + d.id });
            });
            window.addEventListener("message", function (e) {
              var d = e.data;
              if (e.source !== dframe.contentWindow || !st.trusted || !clicked() || !d || d.k !== "open-page" || typeof d.id !== "string") return;
              if (/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/.test(d.id)) location.assign("/a/" + d.id);
            });
          }
          // The sections below the frame that notes link to must reach their section even when the board fills a phone screen.
          var root = this.$root;
          var sections = ["comments", "attachments", "review", "reads-panel", "freshness"];
          var toSection = function () {
            var anchor = location.hash.slice(1);
            if (sections.indexOf(anchor) < 0) return;
            root.classList.remove("board-full");
            var t = root.querySelector('[x-on\\:click="toggleBoard"]');
            if (t) t.setAttribute("aria-pressed", "true");
            self.showDetails(true);
            document.getElementById(anchor)?.scrollIntoView(); // the public page has no comment list
          };
          window.addEventListener("hashchange", toSection);
          root.addEventListener("click", function (e) {
            var a = e.target.closest('a[href^="#"]');
            if (a && a.hash === location.hash) toSection();
          });
          this.showDetails(document.documentElement.dataset.details === "open");
          toSection();
        },
        showDetails: function (open) {
          var button = this.$root.querySelector("[data-details-toggle]");
          if (!button) return;
          document.documentElement.dataset.details = open ? "open" : "closed";
          button.setAttribute("aria-expanded", String(open));
        },
        toggleDetails: function () {
          if (matchMedia("(width < 64rem)").matches) return document.getElementById("details").scrollIntoView();
          var open = document.documentElement.dataset.details !== "open";
          this.showDetails(open);
          localStorage.setItem("details", open ? "open" : "closed");
        },
        toggleBoard: function (e) {
          var full = this.$root.classList.toggle("board-full");
          e.currentTarget.setAttribute("aria-pressed", String(!full));
          if (!full) window.scrollTo(0, 0);
        },
        reload: async function () {
          this.loadedAt = Date.now();
          this.presenting = this.putOff = false;
          delete this.$root.dataset.presenting;
          this.presentedAt = 0;
          try {
            var url = await freshURL(ownURL(this.$root.dataset.endpoint), frameState(this.$refs.frame));
            frameState(this.$refs.frame).expect = true;
            this.$refs.frame.src = themedURL(url);
          } catch (err) {
            toast(err.message);
          }
        },
        openFull: async function () {
          var win = window.open("", "_blank"); // open now so popup blockers allow it
          try {
            var url = await freshURL(ownURL(this.$root.dataset.endpoint));
            url = themedURL(url);
            if (win) { win.opener = null; win.location = url; } else { window.location.assign(url); }
          } catch (err) {
            if (win) win.close();
            toast(err.message);
          }
        },
      };
    });
  });
})();
