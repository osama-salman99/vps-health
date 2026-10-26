// Client-side navigation ("SPA boost").
//
// The dashboard is five standalone pages that share one shell. Following a nav
// link normally reloads the whole document — re-parsing all the CSS/JS, tearing
// down and rebuilding the live SSE stream, a white flash. This fetches the target
// page and swaps it in place instead, so switching tabs is instant and the shell
// stays put.
//
// Two rules keep it safe:
//   1. Anything a page starts (timers, the SSE stream, window listeners) is
//      tracked and torn down before the next page loads, so nothing leaks or
//      double-fires. This script runs first (blocking, in <head>), so it even
//      catches what the very first page sets up.
//   2. Any failure — a fetch error, a session-expiry redirect to the login host,
//      an exception — falls back to a normal navigation. A bug here can slow a
//      click down to a full reload, but it can never break a link.
(() => {
  if (window.__spaBoost) return;
  window.__spaBoost = true;

  // ---- track what each page starts, to tear it down on the way out ----
  const timers = [], sources = [], listeners = [];
  const _setInterval = window.setInterval.bind(window);
  const _setTimeout = window.setTimeout.bind(window);
  const _clearInterval = window.clearInterval.bind(window);
  const _clearTimeout = window.clearTimeout.bind(window);
  const NativeES = window.EventSource;
  const _winAdd = window.addEventListener.bind(window);
  const _winRemove = window.removeEventListener.bind(window);
  const _docAdd = document.addEventListener.bind(document);
  const _docRemove = document.removeEventListener.bind(document);

  window.setInterval = (...a) => { const id = _setInterval(...a); timers.push(['i', id]); return id; };
  window.setTimeout = (...a) => { const id = _setTimeout(...a); timers.push(['t', id]); return id; };
  if (NativeES) {
    window.EventSource = function (url, cfg) { const es = new NativeES(url, cfg); sources.push(es); return es; };
    window.EventSource.prototype = NativeES.prototype;
    for (const k of ['CONNECTING', 'OPEN', 'CLOSED']) window.EventSource[k] = NativeES[k];
  }
  window.addEventListener = (type, fn, opts) => { _winAdd(type, fn, opts); listeners.push([window, type, fn, opts]); };
  document.addEventListener = (type, fn, opts) => { _docAdd(type, fn, opts); listeners.push([document, type, fn, opts]); };

  function teardown() {
    for (const [k, id] of timers) (k === 'i' ? _clearInterval : _clearTimeout)(id);
    timers.length = 0;
    for (const es of sources) { try { es.close(); } catch (_) {} }
    sources.length = 0;
    for (const [t, type, fn, opts] of listeners) {
      try { (t === window ? _winRemove : _docRemove)(type, fn, opts); } catch (_) {}
    }
    listeners.length = 0;
  }

  // Scripts parsed by DOMParser / adopted from another document do not execute, so
  // re-run each inline one in a fresh function scope — its top-level const/let stay
  // local, so re-visiting a page never collides with the last visit's globals.
  // A script file in the body (the fleet's version badge) is loaded again too: the
  // new page's badge needs its tap handler, and the swap dropped the badge's style.
  function runScripts(root) {
    for (const old of root.querySelectorAll('script')) {
      if (old.src) {
        const s = document.createElement('script');
        s.src = old.src;
        old.replaceWith(s);
        continue;
      }
      const s = document.createElement('script');
      s.textContent = '(function(){\n' + old.textContent + '\n})();';
      document.body.appendChild(s);
      s.remove();
    }
  }

  // Switching tabs replaces the current history entry rather than adding one,
  // so Back leaves the dashboard instead of stepping through every tab visited.
  // The fallbacks below replace too, for the same reason.
  let navToken = 0;
  async function navigate(url, fromClick) {
    const token = ++navToken;
    let doc;
    try {
      const res = await fetch(url, { credentials: 'same-origin' });
      // A session-expiry redirect lands on the login host (cross-origin); let the
      // browser handle that as a real navigation.
      if (res.redirected && new URL(res.url).origin !== location.origin) throw 0;
      if (!res.ok || !(res.headers.get('content-type') || '').includes('text/html')) throw 0;
      doc = new DOMParser().parseFromString(await res.text(), 'text/html');
    } catch (_) {
      location.replace(url);
      return;
    }
    if (token !== navToken) return; // superseded by a newer click

    const swap = () => {
      try {
        teardown();
        document.title = doc.title;
        // Swap the page-specific <style> blocks; the icon <link>s and this script stay.
        document.head.querySelectorAll('style:not([id^="spa-tx"])').forEach((el) => el.remove());
        doc.head.querySelectorAll('style').forEach((el) => document.head.insertBefore(document.importNode(el, true), txStyle));
        // Swap the whole body: its header already carries the right current tab and
        // the page's own extras (the live pill on Overview, Sign out on Deploy).
        document.body.replaceWith(document.adoptNode(doc.body));
        runScripts(document.body);
        // The window never scrolls; each page's own #page does, and starts at the top.
        const page = document.getElementById('page');
        if (page) page.scrollTop = 0;
      } catch (e) {
        console.error('spa: swap failed', e);
        location.replace(url);
      }
    };

    // Switching tabs runs a view transition. The pages leave their root out of
    // it (see "Tab pill" in their CSS), so the shell stays still while the tab
    // pill slides to the new tab. The old page fades away on top, and the new
    // tab's cards rise into place one after another underneath (see "Cards
    // rising in" below). The swap runs straight away, never waiting for the new
    // page's data: the phone's browser keeps drawing the page while it waits,
    // which showed an empty screen.
    if (fromClick) history.replaceState({ spa: true }, '', url);
    if (document.startViewTransition && document.querySelector('.navpill') &&
        !matchMedia('(prefers-reduced-motion: reduce)').matches) {
      try {
        const page = document.getElementById('page');
        if (page) page.style.viewTransitionName = 'tx-page';
        labelStyle(url);
        const vt = document.startViewTransition(() => { swap(); riseCards(); });
        vt.finished.finally(() => { labelRules.textContent = ''; });
        return;
      } catch (_) {}
    }
    swap();
  }

  // ---- Tab labels ----
  // Each tab label is its own picture in the transition. The tab being left goes
  // plain at once, as the pill leaves it; the tab being opened stays plain until
  // the pill has nearly reached it and only then turns white, so its label is
  // never white on the bare background. The pressed look of the tapped tab is
  // dropped before the old picture is taken, or it lingers as a grey ghost.
  const labelRules = document.createElement('style');
  labelRules.id = 'spa-tx-labels';
  function labelStyle(url) {
    const nav = document.querySelector('header.console .nav');
    const path = new URL(url, location.href).pathname;
    const name = (a) => a && getComputedStyle(a).viewTransitionName;
    const from = name(nav && nav.querySelector('.navlink.current'));
    const to = name(nav && nav.querySelector(`.navlink[href="${path}"]`));
    if (nav) nav.classList.add('leaving');
    let css = '';
    if (from && from !== 'none') css += `
    ::view-transition-old(${from}) { animation: spa-tx-out 90ms ease-out both; }
    ::view-transition-new(${from}) { animation: none; }`;
    if (to && to !== 'none' && to !== from) css += `
    ::view-transition-old(${to}) { animation: spa-tx-out 120ms ease-out 190ms both; }
    ::view-transition-new(${to}) { animation: spa-tx-in 120ms ease-out 190ms both; }`;
    labelRules.textContent = css;
  }

  // ---- Cards rising in ----
  // A card is anything in the page with rounded corners and a fill, border or
  // shadow of its own; the search stops at the first card down each branch, so
  // cards inside cards are carried along by their parent. For a short while
  // after the swap, each card that is on screen rises in, a little after the one
  // before it. Most tabs draw their cards once their data arrives, so the watch
  // keeps going for a moment and catches those as they appear.
  const MAX = 24;
  function isCard(el) {
    const cs = getComputedStyle(el);
    if (cs.display === 'inline' || cs.position === 'fixed') return false;
    if (parseFloat(cs.borderTopLeftRadius) < 8) return false;
    const fill = cs.backgroundColor && !/^rgba\(.*,\s*0\)$|^transparent$/.test(cs.backgroundColor);
    return fill || cs.backgroundImage !== 'none' || cs.boxShadow !== 'none' || parseFloat(cs.borderTopWidth) > 0;
  }
  function cardsOnScreen() {
    const page = document.getElementById('page');
    const out = [];
    if (!page) return out;
    const vh = window.innerHeight;
    const walk = (el) => {
      for (const c of el.children) {
        if (out.length >= MAX) return;
        const r = c.getBoundingClientRect();
        if (r.width < 40 || r.height < 24 || r.bottom < 0 || r.top > vh) continue;
        if (isCard(c)) out.push(c); else walk(c);
      }
    };
    walk(page);
    return out;
  }
  // (Native timers: the page's own are torn down on the way out.)
  function riseCards() {
    const page = document.getElementById('page');
    const seen = new WeakSet();
    const t0 = performance.now();
    let n = 0;
    // The new page itself comes in just as the old one has gone, so the two
    // never sit on top of each other.
    if (page && page.animate) page.animate([{ opacity: 0 }, { opacity: 1 }], { duration: 180, delay: 70, easing: 'ease-out', fill: 'backwards' });
    const tick = () => {
      if (document.getElementById('page') !== page) return; // already left again
      for (const el of cardsOnScreen()) {
        if (seen.has(el)) continue;
        seen.add(el);
        if (!el.animate) continue;
        el.animate([{ opacity: 0, translate: '0 12px' }, { opacity: 1, translate: '0 0' }],
          { duration: 260, delay: 70 + Math.min(n++ * 18, 140), easing: 'cubic-bezier(.2,.8,.2,1)', fill: 'backwards' });
      }
      if (performance.now() - t0 < 400) _setTimeout(tick, 16);
    };
    tick();
  }

  const txStyle = document.createElement('style');
  txStyle.id = 'spa-tx';
  txStyle.textContent = `
    ::view-transition-old(tx-page) { animation: spa-tx-out 110ms ease-out both; }
    @keyframes spa-tx-out { to { opacity: 0; } }
    @keyframes spa-tx-in { from { opacity: 0; } }
    .nav.leaving .navlink { background: transparent !important; box-shadow: none !important; }`;
  document.head.append(txStyle, labelRules);

  _docAdd('click', (e) => {
    if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    const a = e.target.closest('a');
    if (!a || a.target === '_blank' || a.hasAttribute('download')) return;
    const href = a.getAttribute('href');
    if (!href || href.startsWith('#')) return;
    let url;
    try { url = new URL(a.href, location.href); } catch (_) { return; }
    if (url.origin !== location.origin || url.pathname === '/logout') return; // external / sign-out → real nav
    e.preventDefault();
    if (url.href !== location.href) navigate(url.pathname + url.search, true);
  });

  _winAdd('popstate', () => navigate(location.pathname + location.search, false));
})();
