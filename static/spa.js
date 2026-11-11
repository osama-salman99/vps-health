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

  // ---- which <style> blocks are the page's own ----
  // A tab switch swaps only these. The shared scripts add their own to <head> (the
  // version badge's look, osmosis-fit's rules) and those must stay: dropping them
  // left the badge unstyled, so gone from the corner, until its script ran again.
  // The page's own are the ones written in its HTML, which the parser has put in
  // <head> by the time <body> begins; anything added after is a script's.
  const PAGE_STYLE = 'data-spa-page';
  document.head.querySelectorAll('style').forEach((el) => el.setAttribute(PAGE_STYLE, ''));
  const parsing = new MutationObserver((records) => {
    for (const r of records) {
      if (r.target === document.documentElement) {
        if ([...r.addedNodes].some((n) => n.nodeName === 'BODY')) { parsing.disconnect(); return; }
        continue;
      }
      r.addedNodes.forEach((n) => { if (n.nodeName === 'STYLE' && !n.id.startsWith('spa-tx')) n.setAttribute(PAGE_STYLE, ''); });
    }
  });
  parsing.observe(document.head, { childList: true });
  parsing.observe(document.documentElement, { childList: true });

  // ---- track what each page starts, to tear it down on the way out ----
  const timers = [], timeouts = new Set(), sources = [], listeners = [];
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
  // A timeout leaves the list once it has fired, so a page that sets one a second doesn't grow it forever.
  window.setTimeout = (f, ...a) => {
    if (typeof f !== 'function') { const id = _setTimeout(f, ...a); timeouts.add(id); return id; }
    const id = _setTimeout((...x) => { timeouts.delete(id); f(...x); }, ...a);
    timeouts.add(id); return id;
  };
  window.clearTimeout = (id) => { timeouts.delete(id); _clearTimeout(id); };
  if (NativeES) {
    window.EventSource = function (url, cfg) { const es = new NativeES(url, cfg); sources.push(es); return es; };
    window.EventSource.prototype = NativeES.prototype;
    for (const k of ['CONNECTING', 'OPEN', 'CLOSED']) window.EventSource[k] = NativeES[k];
  }
  // ---- the new tab's first data ----
  // While a new tab waits to be shown, every request it makes and every live
  // stream it opens is counted until its answer has been read (a stream: its first
  // message). The tab is shown once they are all in and drawn, so it appears whole
  // instead of filling in, and jumping, a moment after it appears.
  let waiting = null;
  const _fetch = window.fetch && window.fetch.bind(window);
  const track = () => {
    const w = waiting;
    if (!w) return () => {};
    w.n++;
    let once = false;
    return () => { if (once) return; once = true; _setTimeout(() => { w.n--; }, 0); };
  };
  if (_fetch) window.fetch = (...a) => {
    const done = track();
    return _fetch(...a).then((r) => {
      if (!r.ok) { done(); return r; }
      for (const k of ['json', 'text']) {
        const read = r[k].bind(r);
        r[k] = () => read().finally(done);
      }
      _setTimeout(done, 300);   // a body that is never read must not hold the tab back
      return r;
    }, (e) => { done(); throw e; });
  };
  if (NativeES) {
    const Wrapped = window.EventSource;
    window.EventSource = function (url, cfg) {
      const es = new Wrapped(url, cfg);
      const done = track();
      es.addEventListener('message', done, { once: true });
      es.addEventListener('error', done, { once: true });
      return es;
    };
    window.EventSource.prototype = NativeES.prototype;
    for (const k of ['CONNECTING', 'OPEN', 'CLOSED']) window.EventSource[k] = NativeES[k];
  }
  window.addEventListener = (type, fn, opts) => { _winAdd(type, fn, opts); listeners.push([window, type, fn, opts]); };
  document.addEventListener = (type, fn, opts) => { _docAdd(type, fn, opts); listeners.push([document, type, fn, opts]); };

  function teardown() {
    for (const [k, id] of timers) (k === 'i' ? _clearInterval : _clearTimeout)(id);
    timers.length = 0;
    for (const id of timeouts) _clearTimeout(id);
    timeouts.clear();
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

  // ---- the other tabs, fetched ahead ----
  // A tab whose page is already here switches without waiting on the network, so
  // the moment drawing stops for the swap comes straight after the tap, before the
  // pill moves, rather than in the middle of its slide. Each tab's page is fetched
  // quietly once the current one has settled, the current tab's own too, and a page
  // just opened is kept, so going straight back to the tab before is never a wait
  // (on the phone, switching back and forth fetched every time). The pages are only
  // the frame: what they show is fetched live, so a copy a minute old is as good as
  // a new one; older copies are fetched again.
  const ahead = new Map(); // url -> { text, at }; { at: 0 } while it is on its way
  let aheadTimer = 0;
  function fetchAhead(ms) {
    if (!_fetch) return;
    _clearTimeout(aheadTimer);
    aheadTimer = _setTimeout(() => {
      for (const a of document.querySelectorAll('header.console a.navlink:not(.signout)')) {
        const url = a.getAttribute('href');
        const had = ahead.get(url);
        if (!url || !url.startsWith('/') || url === '/logout' || (had && (!had.text || performance.now() - had.at < 60000))) continue;
        if (!had) ahead.set(url, { at: 0 });
        _fetch(url, { credentials: 'same-origin' }).then((res) => {
          if (res.redirected || !res.ok || !(res.headers.get('content-type') || '').includes('text/html')) throw 0;
          return res.text();
        }).then((text) => { ahead.set(url, { text, at: performance.now() }); }, () => { if (!(ahead.get(url) || {}).text) ahead.delete(url); });
      }
    }, ms);
  }
  fetchAhead(1500);

  // Switching tabs replaces the current history entry rather than adding one,
  // so Back leaves the dashboard instead of stepping through every tab visited.
  // The fallbacks below replace too, for the same reason.
  let navToken = 0;
  async function navigate(url, fromClick) {
    const token = ++navToken;
    const ready = (ahead.get(url) || {}).text;
    // The tab pill sets off for the new tab now, while the page loads; a page
    // already at hand swaps at once, and the pill sets off once it has (nav.js).
    if (window.pillTo) pillTo(new URL(url, location.href).pathname, !!ready);
    let doc;
    try {
      let text = ready;
      if (!text) {
        const res = await fetch(url, { credentials: 'same-origin' });
        // A session-expiry redirect lands on the login host (cross-origin); let the
        // browser handle that as a real navigation.
        if (res.redirected && new URL(res.url).origin !== location.origin) throw 0;
        if (!res.ok || !(res.headers.get('content-type') || '').includes('text/html')) throw 0;
        text = await res.text();
        ahead.set(url, { text, at: performance.now() });
      }
      doc = new DOMParser().parseFromString(text, 'text/html');
      fetchAhead(2000);
    } catch (_) {
      location.replace(url);
      return;
    }
    if (token !== navToken) return; // superseded by a newer click
    // The page is about to be swapped away: a tab holding something live (the Hetzner tab's 3D
    // canvas) can leave a still picture in its place before the transition copies the old page.
    document.dispatchEvent(new Event('spa:leave'));

    let wait = false;
    const swap = () => {
      try {
        teardown();
        document.title = doc.title;
        // Swap the page's own <style> blocks; the icon <link>s, this script and the
        // shared scripts' styles stay. The badge's script runs again for the new
        // badge and adds its styles once more, so only one copy of each is kept.
        const kept = new Set();
        document.head.querySelectorAll('style:not([id^="spa-tx"])').forEach((el) => {
          if (el.hasAttribute(PAGE_STYLE) || kept.has(el.textContent)) el.remove();
          else kept.add(el.textContent);
        });
        doc.head.querySelectorAll('style').forEach((el) => {
          const copy = document.importNode(el, true);
          copy.setAttribute(PAGE_STYLE, '');
          document.head.insertBefore(copy, txStyle);
        });
        // Swap the whole body: its header already carries the right current tab and
        // the page's own extras (the live pill on Overview, Sign out on Deploy).
        document.body.replaceWith(document.adoptNode(doc.body));
        if (wait) waiting = { n: 0 };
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
    // it (see "Tab pill" in their CSS), so the shell, tab pill included, stays
    // live and still. The old page stays up as a still picture until
    // the new tab's cards are drawn; then each new card glides from where the
    // card before it in reading order sat, at that card's size, into its own
    // place, while the old picture fades away (see "Card morph" below). The swap
    // itself runs straight away, never waiting for the new page's data: the
    // phone's browser keeps drawing the page during such a wait, which showed an
    // empty screen.
    if (fromClick) history.replaceState({ spa: true }, '', url);
    if (document.startViewTransition && document.querySelector('.navpill') &&
        !matchMedia('(prefers-reduced-motion: reduce)').matches) {
      try {
        const page = document.getElementById('page');
        const before = cardsOnScreen().map(el => el.getBoundingClientRect());
        if (page) page.style.viewTransitionName = 'tx-page';
        txRules.textContent = '';
        wait = true;
        // The pill's slide on the new page waits for this (nav.js): the first frame
        // of the transition holds drawing for 50-80 ms on the phone, and a slide
        // already running through it jumped half its way at once.
        let drawn;
        window.spaDrawn = new Promise((res) => { drawn = res; });
        const vt = document.startViewTransition(() => { swap(); morphCards(before); });
        vt.finished.finally(() => { txRules.textContent = ''; });
        vt.ready.then(() => requestAnimationFrame(() => drawn()), () => drawn());
        return;
      } catch (_) {}
    }
    swap();
  }

  // Rules for the transition in progress, cleared when it ends.
  const txRules = document.createElement('style');
  txRules.id = 'spa-tx-rules';

  // ---- Card morph ----
  // A card is anything in the page with rounded corners and a fill, border or
  // shadow of its own; the search stops at the first card down each branch, so
  // cards inside cards are carried along by their parent.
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
  // Waits (at most 700ms) for the new page's first data to arrive and its cards
  // to be drawn and hold still,
  // then moves each one in from the old card at the same place in reading order:
  // it starts at that card's spot, cut down to its size, and opens out into its
  // own place as it lands, so nothing is ever stretched. Cards with no partner
  // rise in where they are. Cards drawn later still, within the first moments,
  // rise in too. (Native timers: the page's own are torn down on the way out.)
  function morphCards(before) {
    const page = document.getElementById('page');
    const seen = new WeakSet();
    const t0 = performance.now();
    const ease = 'cubic-bezier(.2,.8,.2,1)';
    let last = '', still = 0, n = 0, released = false;
    // The new page stays hidden while it waits, or it would show through the
    // gaps between the old page's cards.
    if (page) page.style.opacity = '0';
    const release = () => {
      released = true;
      waiting = null;
      if (page) page.style.opacity = '';
      // Swapping the old picture's animation in a style sheet: a script
      // animation on it was dropped by the phone's engine after it ended,
      // which brought the old page back for a moment.
      txRules.textContent += '::view-transition-old(tx-page) { animation: spa-tx-out 80ms ease-out both; }';
    };
    const tick = () => {
      if (document.getElementById('page') !== page) return; // already left again
      const cards = cardsOnScreen();
      if (!released) {
        // Still = the same cards in the same places, with no answer outstanding.
        const sig = cards.map((el) => { const r = el.getBoundingClientRect(); return Math.round(r.top) + ',' + Math.round(r.height); }).join(';');
        still = cards.length > 0 && sig === last && !(waiting && waiting.n > 0) ? still + 1 : 0;
        last = sig;
        if (still < 2 && performance.now() - t0 < 700) { _setTimeout(tick, 16); return; }
        release();
      }
      cards.forEach((el) => {
        if (seen.has(el)) return;
        seen.add(el);
        if (!el.animate) return;
        const i = n++;
        // All partnered cards move together: staggering them makes cards that
        // have landed get crossed by ones still on their way.
        // A card whose partner sat far away rises in instead: a long slide
        // drags it across the cards around it.
        const r = el.getBoundingClientRect();
        const was = before[i] && Math.hypot(before[i].left - r.left, before[i].top - r.top) < 140 ? before[i] : null;
        const delay = was ? 0 : 60 + Math.min(i * 14, 100);
        if (was) {
          const rad = getComputedStyle(el).borderTopLeftRadius;
          const cut = `inset(0 ${Math.max(0, r.width - was.width)}px ${Math.max(0, r.height - was.height)}px 0 round ${rad})`;
          el.animate([
            { translate: `${was.left - r.left}px ${was.top - r.top}px`, clipPath: cut },
            { translate: '0 0', clipPath: `inset(0 0 0 0 round ${rad})` }],
            { duration: 320, easing: ease, fill: 'backwards' });
          el.animate([{ opacity: 0 }, { opacity: 1 }], { duration: 220, easing: 'ease-out', fill: 'backwards' });
        } else {
          el.animate([{ opacity: 0, translate: '0 12px' }, { opacity: 1, translate: '0 0' }],
            { duration: 260, delay, easing: ease, fill: 'backwards' });
        }
      });
      if (performance.now() - t0 < 900) _setTimeout(tick, 16);
    };
    tick();
  }

  const txStyle = document.createElement('style');
  txStyle.id = 'spa-tx';
  txStyle.textContent = `
    ::view-transition-old(tx-page) { animation: spa-tx-hold 900ms both; }
    /* The fleet's version badge gets its own layer in the switch: the page's
       pictures are drawn over everything else, so they covered the badge. */
    #osmosis-ver { view-transition-name: tx-badge; }
    ::view-transition-group(tx-badge), ::view-transition-new(tx-badge) { animation: none; }
    ::view-transition-old(tx-badge) { display: none; }
    @keyframes spa-tx-hold { 0%, 95% { opacity: 1; } 100% { opacity: 0; } }
    @keyframes spa-tx-out { to { opacity: 0; } }
  `;
  document.head.append(txStyle, txRules);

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
