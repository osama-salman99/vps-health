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
    // pill slides to the new tab and the cards move (see "Card morph" below):
    // each card on the old tab glides and resizes into the card in the same place
    // in reading order on the new one, its contents cross-fading as it goes. The
    // rest of the page (headings, plain text) fades across quickly underneath.
    if (fromClick) history.replaceState({ spa: true }, '', url);
    if (document.startViewTransition && document.querySelector('.navpill') &&
        !matchMedia('(prefers-reduced-motion: reduce)').matches) {
      try {
        const before = cardsOnScreen();
        nameCards(before);
        const vt = document.startViewTransition(async () => {
          swap();
          // Most tabs draw their cards once their data arrives, so give the new
          // page a moment to fill in before taking its picture.
          await settle();
          const after = cardsOnScreen();
          nameCards(after);
          morphStyle(Math.max(before.length, after.length), after.length ? after : before);
        });
        vt.finished.finally(() => unnameCards());
        return;
      } catch (_) {}
    }
    swap();
  }

  // ---- Card morph ----
  // A card is anything in the page with rounded corners and a fill, border or
  // shadow of its own; the search stops at the first card down each branch, so
  // cards inside cards are carried along by their parent. Only cards at least
  // partly on screen take part, at most MAX of them.
  const MAX = 24;
  function isCard(el) {
    const cs = getComputedStyle(el);
    if (cs.display === 'inline' || cs.position === 'fixed' || cs.viewTransitionName && cs.viewTransitionName !== 'none') return false;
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
  let named = [];
  function nameCards(list) {
    unnameCards();
    // The rest of the page cross-fades as one picture, minus the cards.
    const page = document.getElementById('page');
    if (page) { page.style.viewTransitionName = 'tx-page'; named.push(page); }
    list.forEach((el, i) => { el.style.viewTransitionName = 'tx-' + i; named.push(el); });
  }
  function unnameCards() {
    for (const el of named) el.style.viewTransitionName = '';
    named = [];
  }
  // Resolves once the new page has cards and their number has held still for a
  // few ticks, or after 250ms at the outside, so a slow reply never holds up the
  // switch. (Native timers: the page's own are torn down on the way out.)
  function settle() {
    return new Promise((done) => {
      const t0 = performance.now();
      let last = -1, still = 0;
      const tick = () => {
        const n = cardsOnScreen().length;
        still = n > 0 && n === last ? still + 1 : 0;
        last = n;
        if (still >= 2 || performance.now() - t0 > 250) done(); else _setTimeout(tick, 16);
      };
      tick();
    });
  }
  // The rules for each card's morph. Each picture keeps its own size, pinned to
  // the top left, inside a frame with the card's corners that slides and resizes,
  // so text never stretches. A card that only exists on one side rises in or
  // sinks out where it is. A small stagger down the page makes the cards land one
  // after another rather than all at once; everything is done within ~0.35s.
  const txStyle = document.createElement('style');
  txStyle.id = 'spa-tx';
  txStyle.textContent = `
    ::view-transition-old(tx-page) { animation: spa-tx-out 120ms ease-out both; }
    ::view-transition-new(tx-page) { animation: spa-tx-in 180ms ease-out 60ms both; }
    @keyframes spa-tx-out { to { opacity: 0; } }
    @keyframes spa-tx-in { from { opacity: 0; } }
    @keyframes spa-tx-xout { 0% { opacity: 1; } 35%, 100% { opacity: 0; } }
    @keyframes spa-tx-xin { 0%, 30% { opacity: 0; } 75%, 100% { opacity: 1; } }
    @keyframes spa-tx-rise { from { opacity: 0; translate: 0 14px; scale: .97; } }
    @keyframes spa-tx-sink { to { opacity: 0; translate: 0 8px; scale: .97; } }`;
  const morphRules = document.createElement('style');
  morphRules.id = 'spa-tx-cards';
  document.head.append(txStyle, morphRules);
  function morphStyle(n, ref) {
    const ease = 'cubic-bezier(.2,.8,.2,1)';
    let css = '';
    for (let i = 0; i < n; i++) {
      const el = ref[Math.min(i, ref.length - 1)];
      const rad = el ? getComputedStyle(el).borderTopLeftRadius : '14px';
      const d = Math.min(i * 12, 90) + 'ms';
      const t = 'tx-' + i;
      css += `
    ::view-transition-group(${t}) { animation-duration: 260ms; animation-timing-function: ${ease}; animation-delay: ${d}; }
    ::view-transition-image-pair(${t}) { overflow: clip; border-radius: ${rad}; }
    ::view-transition-old(${t}), ::view-transition-new(${t}) { width: auto; height: auto; inset: 0 auto auto 0; object-fit: none; object-position: left top; }
    ::view-transition-old(${t}) { animation: spa-tx-xout 260ms ${ease} ${d} both; }
    ::view-transition-new(${t}) { animation: spa-tx-xin 260ms ${ease} ${d} both; }
    ::view-transition-old(${t}):only-child { animation: spa-tx-sink 160ms ease-in both; }
    ::view-transition-new(${t}):only-child { animation: spa-tx-rise 260ms ${ease} ${d} both; }`;
    }
    morphRules.textContent = css;
  }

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
