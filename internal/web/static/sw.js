"use strict";
var STATIC = "artifold-static-" + VERSION, COPIES = "artifold-copies-";
var MINE = COPIES + new URLSearchParams(self.location.search).get("u");
var ASSET_WAIT = 300, STORAGE_WAIT = 3000, INSTALL_WAIT = 30000;
var ASSETS = ["/static/app.css", "/static/app.js", "/static/offline.js"];
var PAGE = /^\/a\/([0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12})$/;

function route(request, origin) {
  var url = new URL(request.url);
  if (url.origin !== origin) return "";
  if (request.method === "POST") return url.pathname === "/logout" ? "clear" : "";
  if (request.method !== "GET" || request.headers.has("Range")) return "";
  if (request.mode === "navigate") return url.pathname === "/" || PAGE.test(url.pathname) && !url.searchParams.has("v") ? "page" : "";
  return ASSETS.includes(url.pathname) ? "asset" : "";
}

function within(ms, work) {
  return Promise.race([
    work().catch(function (err) { console.info("offline storage:", err); }),
    new Promise(function (done) { setTimeout(done, ms); }),
  ]);
}

async function removeCaches(prefix, except) {
  var names = (await caches.keys()).filter(function (name) { return name.startsWith(prefix) && name !== except; });
  await Promise.all(names.map(function (name) { return caches.delete(name); }));
}

function clear() {
  return within(STORAGE_WAIT, function () { return removeCaches(COPIES); });
}

function drop(id) {
  return within(STORAGE_WAIT, async function () {
    if (await caches.has(MINE)) await (await caches.open(MINE)).delete("/offline/a/" + id);
  });
}

function kept(id) {
  return within(STORAGE_WAIT, async function () {
    var from = { cacheName: MINE, ignoreVary: true };
    return id && await caches.match("/offline/a/" + id, from) || await caches.match("/offline", from);
  });
}

async function page(event) {
  var match = PAGE.exec(new URL(event.request.url).pathname), id = match && match[1], res;
  try {
    res = await fetch(event.request);
  } catch (err) {
    return await kept(id) || Response.error();
  }
  if (id && (res.status === 403 || res.status === 404)) event.waitUntil(drop(id));
  return res;
}

async function asset(request) {
  var exact = await within(ASSET_WAIT, function () { return caches.match(request, { cacheName: STATIC }); });
  if (exact) return exact;
  try {
    return await fetch(request);
  } catch (err) {
    return await within(STORAGE_WAIT, function () { return caches.match(request, { cacheName: STATIC, ignoreSearch: true }); }) || Response.error();
  }
}

async function install() {
  await within(INSTALL_WAIT, async function () {
    var signal = AbortSignal.timeout(INSTALL_WAIT), cache = await caches.open(STATIC);
    await cache.addAll(ASSETS.map(function (path) { return new Request(path + "?v=" + VERSION, { cache: "reload", signal: signal }); }));
  });
  await self.skipWaiting();
}

function activate() {
  within(STORAGE_WAIT, function () { return removeCaches("artifold-static-", STATIC); });
  return self.clients.claim();
}

self.addEventListener("install", function (event) { event.waitUntil(install()); });
self.addEventListener("activate", function (event) { event.waitUntil(activate()); });
self.addEventListener("fetch", function (event) {
  var way = route(event.request, self.location.origin);
  if (way === "clear") event.waitUntil(clear());
  if (way === "page") event.respondWith(page(event));
  if (way === "asset") event.respondWith(asset(event.request));
});
self.addEventListener("notificationclick", function (event) {
  event.notification.close();
  var url = new URL(event.notification.data.url, self.location.origin);
  if (url.origin === self.location.origin) event.waitUntil(self.clients.openWindow(url.href));
});
