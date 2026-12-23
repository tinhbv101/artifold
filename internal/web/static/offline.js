(function () {
  "use strict";
  var COPIES = "artifold-copies-", LIMIT = 50 * 1024 * 1024, SYNC_EVERY = 5 * 60 * 1000, POLL_EVERY = 60 * 1000;
  var mode = document.currentScript.dataset, user = mode.user;
  var supported = "serviceWorker" in navigator && "caches" in window;

  function get(url) {
    return fetch(url, { headers: { "X-Requested-With": "fetch" }, redirect: "error", cache: "no-store" });
  }

  function alone(name, work) {
    return navigator.locks ? navigator.locks.request(name, work) : work();
  }

  async function quietly(work) {
    try {
      return await work();
    } catch (err) {
      console.info("offline copies:", err);
    }
  }

  function over(res) { return res.status === 401 || res.status === 404; }

  async function removeCaches(prefix, except) {
    for (var name of await caches.keys()) if (name.startsWith(prefix) && name !== except) await caches.delete(name);
  }

  async function clear() {
    await removeCaches(COPIES);
    for (var reg of await navigator.serviceWorker.getRegistrations()) {
      (await reg.getNotifications()).forEach(function (n) { n.close(); });
    }
  }

  function pathOf(id) { return "/offline/a/" + id; }

  async function readIndex(cache) {
    var res = await cache.match("/offline/pages");
    return res ? (await res.json()).pages : [];
  }

  async function dropUnlisted(cache, wanted) {
    var paths = new Set(wanted.map(function (p) { return pathOf(p.id); }));
    for (var key of await cache.keys()) {
      var path = new URL(key.url).pathname;
      if (path.startsWith("/offline/a/") && !paths.has(path)) await cache.delete(path);
    }
  }

  async function store(cache, wanted, i, res) {
    for (var last = wanted.length - 1; ; last--) {
      try {
        await cache.put(pathOf(wanted[i].id), res.clone());
        return true;
      } catch (err) {
        if (last <= i) return false;
        await cache.delete(pathOf(wanted[last].id));
      }
    }
  }

  async function sync(limit = LIMIT) {
    if (localStorage.getItem("offline") === "off") return clear();
    var cache = await caches.open(COPIES + user);
    var res = await get("/offline/pages");
    if (over(res)) return clear();
    if (!res.ok) return;
    var list = await res.json();
    if (list.user !== user) return caches.delete(COPIES + user);
    await removeCaches(COPIES, COPIES + user);
    var since = Number(localStorage.getItem("offline-since")) || 0;
    var wanted = list.pages.filter(function (p) { return p.used > since; });
    var before = new Map((await readIndex(cache)).map(function (p) { return [p.id, p]; }));
    await dropUnlisted(cache, wanted);
    var shell = await get("/offline");
    if (shell.ok) await cache.put("/offline", shell);
    var known = [], total = 0;
    for (var i = 0; i < wanted.length; i++) {
      var page = wanted[i], path = pathOf(page.id), entry = before.get(page.id), stored = await cache.match(path), copy = null;
      if (!entry || entry.rev !== page.rev || !stored && total + entry.size <= limit) {
        copy = await get(path + "?tz=" + encodeURIComponent(Intl.DateTimeFormat().resolvedOptions().timeZone || ""));
        if (copy.status === 401) return clear();
        if (copy.ok) entry = { id: page.id, rev: page.rev, size: (await copy.clone().blob()).size, saved: Date.now() };
        else if (copy.status === 404 || !stored) entry = null;
      }
      if (!entry || total + entry.size > limit) await cache.delete(path);
      else if (copy && copy.ok && !await store(cache, wanted, i, copy)) break;
      else total += entry.size;
      if (entry) known.push(Object.assign({}, entry, { title: page.title, used: page.used }));
    }
    await cache.put("/offline/pages", new Response(JSON.stringify({ pages: known })));
  }

  async function held() {
    var pages = [];
    if (!await caches.has(COPIES + user)) return pages;
    var cache = await caches.open(COPIES + user);
    for (var p of await readIndex(cache)) if (await cache.match(pathOf(p.id))) pages.push(p);
    return pages;
  }

  async function poll() {
    if (localStorage.getItem("notify") !== user || Notification.permission !== "granted") return;
    var mark = (localStorage.getItem("notify-last") || "").split(" "), after = mark[0] === user ? mark[1] : "";
    var res = await get("/activity/new?after=" + after);
    if (over(res)) return clear();
    if (!res.ok) return;
    var news = await res.json(), reg = await navigator.serviceWorker.getRegistration();
    if (news.user !== user || !reg) return;
    localStorage.setItem("notify-last", user + " " + news.last);
    for (var n of news.items) {
      await reg.showNotification(n.title, { body: n.body, tag: "note-" + n.id, icon: "/static/icon-192.png", data: { url: n.url } });
    }
  }

  function syncNow() { return quietly(function () { return alone("artifold-offline", function () { return sync(); }); }); }
  function pollNow() { return quietly(function () { return alone("artifold-notify", poll); }); }

  async function start() {
    if (!supported) return;
    if (mode.off !== undefined) {
      return quietly(async function () {
        for (var reg of await navigator.serviceWorker.getRegistrations()) await reg.unregister();
        await removeCaches("artifold-");
      });
    }
    if (!user) return quietly(clear);
    var others = quietly(function () { return removeCaches(COPIES, COPIES + user); });
    await quietly(function () { return navigator.serviceWorker.register("/sw?u=" + user, { updateViaCache: "none" }); });
    await others;
    setInterval(function () { if (!document.hidden) syncNow(); }, SYNC_EVERY);
    setInterval(pollNow, POLL_EVERY);
    window.addEventListener("online", syncNow);
    pollNow();
    await syncNow();
    await quietly(paint);
  }

  function each(selector, work) { document.querySelectorAll(selector).forEach(work); }

  async function paint() {
    var pages = await held(), notes = localStorage.getItem("notify") === user && window.Notification && Notification.permission === "granted";
    each("[data-offline-keep]", function (box) { box.checked = localStorage.getItem("offline") !== "off"; });
    each("[data-offline-count]", function (el) { el.textContent = pages.length; });
    each("[data-offline-size]", function (el) { el.textContent = (pages.reduce(function (n, p) { return n + p.size; }, 0) / 1048576).toFixed(1); });
    each("[data-notify-on]", function (el) { el.hidden = Boolean(notes); });
    each("[data-notify-off]", function (el) { el.hidden = !notes; });
    each("[data-notify-denied]", function (el) { el.hidden = !window.Notification || Notification.permission !== "denied"; });
    var list = document.querySelector("[data-offline-list]");
    if (!list) return;
    list.replaceChildren.apply(list, pages.map(function (p) {
      var li = document.createElement("li"), a = document.createElement("a"), at = document.createElement("time");
      li.className = "sheet-row";
      a.className = "min-w-0 flex-1 truncate underline-offset-2 hover:underline";
      a.href = "/a/" + p.id;
      a.textContent = p.title;
      at.className = "text-xs text-muted";
      at.dateTime = new Date(p.saved).toISOString();
      at.textContent = new Date(p.saved).toLocaleString(document.documentElement.lang);
      li.append(a, at);
      return li;
    }));
    each("[data-offline-none]", function (el) { el.hidden = pages.length > 0; });
  }

  async function clearByHand() {
    var newest = Math.max.apply(null, (await held()).map(function (p) { return p.used; }).concat(Number(localStorage.getItem("offline-since")) || 0));
    localStorage.setItem("offline-since", newest);
    await clear();
    await paint();
  }

  async function toggleNotes() {
    if (localStorage.getItem("notify") === user && Notification.permission === "granted") {
      localStorage.removeItem("notify");
    } else if (await Notification.requestPermission() === "granted") {
      localStorage.removeItem("notify-last");
      localStorage.setItem("notify", user);
      await pollNow();
    }
    await paint();
  }

  var offer = null;
  function showInstall() {
    each("[data-install]", function (el) { el.hidden = !offer; });
    each("[data-install-hint]", function (el) { el.hidden = !offer || localStorage.getItem("install-hint") === "no"; });
  }
  async function install() {
    var asked = offer;
    offer = null;
    showInstall();
    if (asked) await asked.prompt();
  }

  function wire() {
    if (!supported || !user) return;
    each("[data-offline-settings]", function (el) { el.hidden = false; });
    each("[data-offline-keep]", function (box) {
      box.addEventListener("change", async function () {
        localStorage.setItem("offline", box.checked ? "on" : "off");
        await syncNow();
        await quietly(paint);
      });
    });
    each("[data-offline-clear]", function (el) { el.addEventListener("click", function () { return quietly(clearByHand); }); });
    each("[data-notify]", function (el) {
      el.hidden = !window.Notification;
      el.addEventListener("click", function () { return quietly(toggleNotes); });
    });
    each("[data-install]", function (el) { el.addEventListener("click", function () { return quietly(install); }); });
    each("[data-install-dismiss]", function (el) {
      el.addEventListener("click", function () {
        localStorage.setItem("install-hint", "no");
        showInstall();
      });
    });
    showInstall();
    quietly(paint);
  }

  window.addEventListener("beforeinstallprompt", function (e) {
    if (!user) return;
    e.preventDefault();
    offer = e;
    showInstall();
  });
  document.addEventListener("DOMContentLoaded", wire);
  window.addEventListener("load", start);
  window.TPOffline = { sync: sync, poll: poll, clear: clear };
})();
