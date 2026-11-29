// Health's alerts: a service down or back up, a failed deploy, a Hetzner deal. The server encrypts each one for this phone; the phone's push service wakes this
// worker, which draws it. iOS cancels the subscription of an app that receives a push without showing one,
// so every push shows a notification. Silent: no sound or vibration, only the notification.
self.addEventListener('install', function () { self.skipWaiting(); });
// No page loads pass through this worker: it has no fetch handler, so the phone opens the app straight from the
// network without first starting the worker (with one, every open waited for it; about 170 ms on a reopen).
// Turning off the navigation preload an older copy of this worker switched on.
self.addEventListener('activate', function (event) {
  var preload = self.registration.navigationPreload;
  event.waitUntil(Promise.all([self.clients.claim(), preload ? preload.disable().catch(function () {}) : null]));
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
