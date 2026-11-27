/* hlas. service worker: caches only static files and an offline page.
   Dynamic pages are never cached here (they contain the reader's own votes
   and must stay fresh). __VERSION__ is replaced by the server. */
var V = 'hlas-__VERSION__';
var STATIC = ['/static/style.css?v=__VERSION__', '/static/app.js?v=__VERSION__', '/static/icon.svg?v=__VERSION__', '/offline'];

self.addEventListener('install', function (e) {
  e.waitUntil(caches.open(V).then(function (c) { return c.addAll(STATIC); }).then(function () { return self.skipWaiting(); }));
});

self.addEventListener('activate', function (e) {
  e.waitUntil(caches.keys().then(function (keys) {
    return Promise.all(keys.filter(function (k) { return k !== V; }).map(function (k) { return caches.delete(k); }));
  }).then(function () { return self.clients.claim(); }));
});

self.addEventListener('fetch', function (e) {
  var r = e.request;
  if (r.method !== 'GET') return;
  var url = new URL(r.url);
  if (url.origin !== location.origin) return;
  if (url.pathname.indexOf('/static/') === 0) {
    e.respondWith(caches.match(r).then(function (hit) { return hit || fetch(r); }));
  } else if (r.mode === 'navigate') {
    e.respondWith(fetch(r).catch(function () { return caches.match('/offline'); }));
  }
});
