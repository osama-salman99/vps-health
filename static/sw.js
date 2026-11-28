// Health's alerts: a service down or back up, a failed deploy, a Hetzner deal. The server encrypts each one for this phone; the phone's push service wakes this
// worker, which draws it. iOS cancels the subscription of an app that receives a push without showing one,
// so every push shows a notification. Silent: no sound or vibration, only the notification.
self.addEventListener('install', function () { self.skipWaiting(); });
// Navigation preload: opening the app asks for the page at once, while the phone is still starting this worker,
// instead of only once the worker runs (the worker only steps in when that request fails, below).
self.addEventListener('activate', function (event) {
  var preload = self.registration.navigationPreload;
  event.waitUntil(Promise.all([self.clients.claim(), preload ? preload.enable().catch(function () {}) : null]));
});

self.addEventListener('push', function (event) {
  var m = {};
  try { m = event.data ? event.data.json() : {}; } catch (e) { m = { body: event.data ? event.data.text() : '' }; }
  event.waitUntil(self.registration.showNotification(m.title || 'Health', {
    body: m.body || '',
    tag: m.tag || undefined,
    icon: '/icon-192.png',
    silent: true,
    data: { url: m.url || '/' }
  }));
});

// A tap opens the app on the page the notification is about. An app already open is brought forward as it
// was, never reloaded: on that page already it is only focused, and for another of Health's tabs the page is
// asked to switch tabs itself, in place (dom.js). Only a page elsewhere is loaded into the window.
self.addEventListener('notificationclick', function (event) {
  event.notification.close();
  var to = new URL((event.notification.data && event.notification.data.url) || '/', self.location.origin);
  var url = to.href;
  event.waitUntil(self.clients.matchAll({ type: 'window', includeUncontrolled: true }).then(function (open) {
    for (var i = 0; i < open.length; i++) {
      if ('focus' in open[i]) {
        var c = open[i], at = new URL(c.url);
        var here = to.origin === at.origin;
        var same = here && to.pathname === at.pathname && to.search === at.search;
        return c.focus().then(function () {
          if (same) return null;
          if (here) return c.postMessage({ health: 'open', path: to.pathname + to.search });
          return c.navigate ? c.navigate(url) : null;
        }).catch(function () {});
      }
    }
    return self.clients.openWindow(url);
  }));
});

// Opened with no connection (from the home screen, a link, or a reload): instead of the browser's own error
// page, a small page of Health's own that says so and tries again by itself once the phone is back online.
// Only the page loads go through here (the request the phone already started, see navigation preload above),
// and only when the network fails; nothing is ever stored.
var OFFLINE = '<!DOCTYPE html><html lang="en"><head><meta charset="UTF-8">' +
  '<meta name="viewport" content="width=device-width, initial-scale=1.0"><meta name="color-scheme" content="light dark">' +
  '<meta name="theme-color" content="#ffffff" media="(prefers-color-scheme: light)">' +
  '<meta name="theme-color" content="#0e1411" media="(prefers-color-scheme: dark)"><title>No connection – Health</title><style>' +
  ':root{--bg:#f3f7f4;--panel:#fff;--line:#e6ede8;--ink:#12241a;--brand:#34C759;--brand-ink:#187C32;--brand-deep:#0B4A1C}' +
  '@media (prefers-color-scheme: dark){:root{--bg:#0e1411;--panel:#161e1a;--line:#26312b;--ink:#e4ede7;--brand-ink:#34C759}}' +
  '*{box-sizing:border-box;margin:0}html{background:var(--bg)}body{min-height:100vh;display:flex;flex-direction:column;' +
  'align-items:center;justify-content:center;gap:18px;padding:40px 16px;color:var(--ink);text-align:center;' +
  'font-family:system-ui,-apple-system,sans-serif}.mk{font:750 1.2rem ui-rounded,"SF Pro Rounded",system-ui,sans-serif;color:var(--brand-ink)}' +
  'h1{font:800 1.6rem ui-rounded,"SF Pro Rounded",system-ui,sans-serif;letter-spacing:-.02em}' +
  'button{min-height:44px;padding:0 22px;border:0;border-radius:999px;background:var(--brand);color:var(--brand-deep);font:700 16px system-ui,sans-serif;cursor:pointer}' +
  'button:active{opacity:.8}</style></head><body><div class="mk">Health</div><h1>No connection</h1>' +
  '<button type="button" onclick="location.reload()">Try again</button>' +
  '<script>addEventListener("online",function(){location.reload()})</script></body></html>';

self.addEventListener('fetch', function (event) {
  var req = event.request;
  if (req.mode !== 'navigate' || new URL(req.url).origin !== self.location.origin) return;
  event.respondWith(Promise.resolve(event.preloadResponse).then(function (early) { return early || fetch(req); }).catch(function () {
    return new Response(OFFLINE, { status: 503, headers: { 'Content-Type': 'text/html; charset=utf-8', 'Cache-Control': 'no-store' } });
  }));
});
