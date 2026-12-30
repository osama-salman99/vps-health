// Writing to the DOM without throwing the page away.
//
// Every page here refreshes on a timer — once a second on Overview, every five
// seconds on Claude, every fifteen on Deploy — but almost nothing on screen
// actually changed between two frames. Rebuilding a region from an HTML string
// replaces all of it regardless, which drops any text the reader had selected,
// collapses anything they had expanded, resets a scrolled table, and restarts
// every CSS transition. These helpers write only on a real change, and leave an
// unchanged node completely alone.
//
// Loaded once from <head>. The client-side navigation in spa.js re-runs a page's
// inline scripts but not its external ones, so this stays loaded across tabs.

// Assigning textContent replaces the text node even when the string is
// identical, and assigning an attribute rewrites it even when the value is —
// both are real writes, so all of these are guarded.
function setText(el, text) { if (el.textContent !== text) el.textContent = text; }
function setClass(el, cls) { if (el.className !== cls) el.className = cls; }
function setHidden(el, hidden) { if (el.hidden !== hidden) el.hidden = hidden; }
function setStyle(el, prop, val) { if (el.style[prop] !== val) el.style[prop] = val; }
function setAttr(el, name, val) {
  if (val === null || val === undefined || val === false) { if (el.hasAttribute(name)) el.removeAttribute(name); return; }
  if (el.getAttribute(name) !== String(val)) el.setAttribute(name, val);
}
function setProp(el, prop, val) { if (el[prop] !== val) el[prop] = val; }
function setHTML(el, html) {
  if (el._html === html) return;   // cached: reading innerHTML back would serialize the DOM
  el._html = html;
  el.innerHTML = html;
}
// Never fight the person typing: a value only lands in a field they are not in.
function setValue(el, val) {
  if (document.activeElement === el) return;
  if (el.value !== val) el.value = val;
}
function h(tag, cls) { const e = document.createElement(tag); if (cls) e.className = cls; return e; }

/* syncList is the reason a reading can be held on screen. setHTML still rewrites
   a whole region whenever any part of it changed, and a region that carries a
   figure ticking every second changed every second — so the nodes around it were
   thrown away and rebuilt too, taking any selection with them. This keeps one
   element per key across frames, creates and removes only what actually appeared
   or went away, and leaves everything else where it is; the update callback then
   writes individual fields through the guarded setters above, so a number that
   did not move is never touched at all.

   `items` are {key, …} objects. create(item) builds the element; update(el, item)
   fills it in. Keys must be unique within the host.                            */
function syncList(host, items, create, update) {
  const kept = host._keyed || new Map();
  const next = new Map();
  let prev = null;
  for (const it of items) {
    let el = kept.get(it.key);
    if (el) kept.delete(it.key);
    else el = create(it);
    update(el, it);
    // Move it only if it is not already sitting where it belongs.
    const want = prev ? prev.nextSibling : host.firstChild;
    if (el !== want) host.insertBefore(el, want);
    prev = el;
    next.set(it.key, el);
  }
  for (const el of kept.values()) el.remove();
  host._keyed = next;
  host._html = null;   // this host is no longer setHTML's to cache
}

/* The fixed scaffolding of a page — headings, table headers, the empty cells a
   value will later be written into — is the same on every refresh, so it is
   built once and then only filled in. Returns true the first time, for callers
   that need to bind listeners to what was just created. */
function scaffold(host, html) {
  if (host._scaffold === html) return false;
  host._scaffold = html;
  host._keyed = null;
  host.innerHTML = html;
  return true;
}

// What each service is called on screen. The internal names (unit, repo, deploy
// config) stay as they are — they are what systemd, GitHub and the deployer key
// on — but people read "Orders", not "orders-app". The name is the label Deploy keeps
// for the app (or Health for the server's own services), noted from every frame by
// noteLabels; without one it is made from the short name ("orders-app" reads Orders).
const SERVICE_LABELS = {};
function noteLabels(services) { (services || []).forEach(s => { if (s && s.label) SERVICE_LABELS[s.name] = s.label; }); }
function serviceLabel(name) {
  return SERVICE_LABELS[name] || String(name || '').replace(/-(app|service)$/, '').split('-')
    .map(w => w.charAt(0).toUpperCase() + w.slice(1)).join(' ');
}

// An app's logo. The server keeps each icon as the latest copy of that app's own
// favicon, and tags this script's own address with the version of the whole icon
// set (?icons=…, a hash of every icon as served). The same tag on every icon address
// lets the browser keep the icons for good: a redrawn favicon changes the tag, so
// the next page load asks for the new one. Without the tag (an older page) the
// build (?v=…) is used, and the server has the browser revalidate those.
// Under the tag, every icon comes from one file, the icon sheet (/icons/_all.svg#care):
// each SVG picture is a small document the phone reads on its own, so twenty icons
// read one by one held the opening back by about 190 ms at phone speed. An icon the
// sheet can't hold safely is named in ?solo= and keeps its own file. A service with
// no icon gets a blank picture from the sheet, or (on its own file) none at all.
const ICON_Q = (() => {
  try { return new URL(document.currentScript.src).searchParams; } catch (e) { return new URLSearchParams(); }
})();
const ICON_SET = ICON_Q.get('icons') || '';
const ICON_V = ICON_SET || ICON_Q.get('v') || '';
const ICON_SOLO = new Set((ICON_Q.get('solo') || '').split(',').filter(Boolean));

// Each address also says which look the page is in, and the server sends the icon in that one (icons.go, inLook):
// left to pick for itself, an icon was sometimes drawn in its light-page colour on a dark page on the iPhone.
const darkPage = matchMedia('(prefers-color-scheme: dark)');
const iconLook = () => (darkPage.matches ? 'dark' : 'light');
const iconSrc = (name) => ICON_SET && !ICON_SOLO.has(name)
  ? `/icons/_all.svg?v=${ICON_SET}&look=${iconLook()}#${name}`
  : `/icons/${name}.svg?look=${iconLook()}` + (ICON_V ? `&v=${ICON_V}` : '');

// The phone changed its look while the page is open: every icon on it is asked for again in the new one.
function iconsFollowLook() {
  document.querySelectorAll('img[src^="/icons/"]').forEach((img) => {
    const was = img.getAttribute('src'), now = was.replace(/([?&]look=)[a-z]+/, '$1' + iconLook());
    if (now === was) return;
    if (!img.hidden) img.onload = null;   // already on screen: it changes colour, it doesn't fade in again
    img.setAttribute('src', now);
  });
}
darkPage.addEventListener('change', iconsFollowLook);
addEventListener('pageshow', iconsFollowLook);

// The icons shown last time are fetched and decoded as this script loads, before
// the first reading arrives, so the first tiles are drawn with their icons
// instead of a frame or two before them.
const ICONS_KEY = 'health-icons';
const iconsSeen = new Set((() => { try { return JSON.parse(localStorage.getItem(ICONS_KEY)) || []; } catch (e) { return []; } })());
// Each file once: the sheet holds most icons, so this is usually a single fetch.
const iconsWarm = [...new Set([...iconsSeen].map((name) => iconSrc(name).split('#')[0]))].map((src) => {
  const im = new Image();
  im.src = src;
  if (im.decode) im.decode().catch(() => {});
  return im;
});
let iconsSave = 0;
function iconSeen(name) {
  if (iconsSeen.has(name)) return;
  iconsSeen.add(name);
  clearTimeout(iconsSave);
  iconsSave = setTimeout(() => { try { localStorage.setItem(ICONS_KEY, JSON.stringify([...iconsSeen].slice(-80))); } catch (e) {} }, 1000);
}

function setIcon(img, name) {
  const src = iconSrc(name);
  if (img.getAttribute('src') === src) return;   // already right; don't re-fetch
  img.hidden = true;
  img.onerror = () => { img.hidden = true; };
  img.setAttribute('src', src);
  // An icon the browser already holds is complete at once: show it with its tile,
  // not a moment after (on a tab switch the tile was drawn first, its icon later).
  if (img.complete && img.naturalWidth > 0) { img.hidden = false; iconSeen(name); return; }
  // One that arrives after its tile fades in rather than popping.
  img.onload = () => {
    img.hidden = false;
    iconSeen(name);
    paintMove(img, [{ show: 0 }, { show: 1 }], { duration: 180, easing: 'ease-out' });
  };
}

// Moves, fades or uncovers one element without lifting it out of the page: the numbers registered in tabs.css (which says
// why) change, and the element is painted by them. `frames` hold x and y (px), show (0 to 1), and cut: how much of its right
// and bottom edge is hidden, with the corner to keep; `more` in a frame is plain styles (a height). An element has one move at a
// time: a new one ends the last. The styles it needs go when it ends. An iPhone moves it by the real thing instead: it
// never blinks there, and runs smoothly beside a busy page, which a number does not.
const SMOOTH = CSS.supports('-webkit-touch-callout', 'none');
const PAINT = { x: ['--slide-x', 'px'], y: ['--slide-y', 'px'], show: ['--show', ''], cutX: ['--cut-x', 'px'], cutY: ['--cut-y', 'px'] };
function paintMove(el, frames, opts, corner) {
  if (!el.animate) return null;
  if (el._paint) { const old = el._paint; el._paint = null; old.cancel(); old.unset(); }   // another kind of move would leave its styles on
  const has = (k) => frames.some((f) => k in f);
  const set = (k, v) => { el.style[k] = v; };
  const used = [];
  if (has('x') || has('y')) used.push(['translate', 'var(--slide-x) var(--slide-y)']);
  if (has('show')) used.push(['opacity', 'var(--show)']);
  if (has('cutX') || has('cutY')) used.push(['clipPath', `inset(0 var(--cut-x) var(--cut-y) 0 round ${corner || '0px'})`]);
  if (!SMOOTH) for (const [k, v] of used) set(k, v);
  const a = el.animate(frames.map((f) => {
    const out = { ...(f.more || {}) };
    if (SMOOTH) {
      if (has('x') || has('y')) out.translate = `${f.x || 0}px ${f.y || 0}px`;
      if (has('show')) out.opacity = f.show;
      if (has('cutX') || has('cutY')) out.clipPath = `inset(0 ${f.cutX || 0}px ${f.cutY || 0}px 0 round ${corner || '0px'})`;
      return out;
    }
    for (const k in PAINT) if (k in f) out[PAINT[k][0]] = f[k] + PAINT[k][1];
    return out;
  }), opts);
  el._paint = a;
  a.unset = () => { if (!SMOOTH) for (const [k] of used) set(k, ''); };
  const clear = () => { if (el._paint === a) { el._paint = null; a.unset(); } };
  a.oncancel = clear;
  if (opts.fill !== 'forwards') a.onfinish = clear;
  return a;
}

// Glides a layout change instead of letting it snap. Each element in `els` is
// measured, the change is made, and each is then moved from where it was to
// where it now is, painted there (paintMove) without laying the page
// out again on every frame. An element that grew is revealed from its old
// size with a clip, so its contents never stretch. An element that sits inside
// another one in the list moves only by the difference, so the two never fight.
// Something that shrinks cannot be clipped larger than it is, so with `undo` the
// old layout stays up while everything glides to its new place, and the change
// is made for real as the glide ends. A new glide finishes any still running.
const GLIDE_EASE = 'cubic-bezier(.2,.8,.2,1)';
let glideEnd = null;
function glide(els, change, { undo = null, ms = 300 } = {}) {
  if (glideEnd) glideEnd();
  els = els.filter((el) => el && el.isConnected && !el.hidden);
  if (!document.body.animate || matchMedia('(prefers-reduced-motion: reduce)').matches) { change(); return; }
  const measure = () => new Map(els.map((el) => [el, el.getBoundingClientRect()]));
  const a = measure();
  change();
  const b = measure();
  if (undo) undo();
  const vh = innerHeight;
  const delta = new Map();
  for (const el of els) {
    const r0 = a.get(el), r1 = b.get(el);
    delta.set(el, [r1.left - r0.left, r1.top - r0.top]);
  }
  const anims = [];
  for (const el of els) {
    const r0 = a.get(el), r1 = b.get(el);
    if (r0.width === 0 && r1.width === 0) continue;
    if ((r0.top > vh && r1.top > vh) || (r0.bottom < 0 && r1.bottom < 0)) continue;   // never on screen
    // Move only as far as this element moves inside its nearest listed parent.
    let [dx, dy] = delta.get(el);
    for (let p = el.parentElement; p; p = p.parentElement) {
      if (delta.has(p)) { dx -= delta.get(p)[0]; dy -= delta.get(p)[1]; break; }
    }
    const dw = r1.width - r0.width, dh = r1.height - r0.height;
    // A clip shows less of an element, never more: it trims the new box to the
    // old size while opening, and the old box to the new size while closing.
    const trim = undo ? [-dw, -dh] : [dw, dh];
    const clip = trim[0] > 1 || trim[1] > 1;
    // The other way round (a card a row-mate no longer stretches) a clip can't
    // help, so the height itself eases. Only top-level blocks; it reflows inside.
    const ease = trim[1] < -1 && ![...delta.keys()].some((p) => p !== el && p.contains(el));
    if (Math.abs(dx) < .5 && Math.abs(dy) < .5 && !clip && !ease) continue;
    const rad = clip ? getComputedStyle(el).borderTopLeftRadius : '';
    // Opening: start at the old place and size, end at home. Closing: start at
    // home, end at the new place and size, where the real change takes over.
    // A matching bottom margin keeps the space it takes as it is, so nothing below shifts.
    const shown = (undo ? r0 : r1).height, mb = ease ? parseFloat(getComputedStyle(el).marginBottom) || 0 : 0;
    const size = (h) => (ease ? { height: h + 'px', marginBottom: mb + shown - h + 'px' } : {});
    const there = { x: undo ? dx : -dx, y: undo ? dy : -dy, ...(clip && { cutX: Math.max(0, trim[0]), cutY: Math.max(0, trim[1]) }),
      more: size(undo ? r1.height : r0.height) };
    const home = { x: 0, y: 0, ...(clip && { cutX: 0, cutY: 0 }), more: size(shown) };
    anims.push(paintMove(el, undo ? [home, there] : [there, home],
      { duration: ms, easing: GLIDE_EASE, fill: undo ? 'forwards' : 'none' }, rad));
  }
  let ended = false;
  const end = () => {
    if (ended) return;
    ended = true;
    glideEnd = null;
    if (undo) change();
    for (const x of anims) x.cancel();
  };
  glideEnd = end;
  if (!anims.length) { end(); return; }
  Promise.all(anims.map((x) => x.finished)).then(end, end);
}

// Makes every <details> under `root` open and close with a glide instead of a
// snap: the opened box is revealed from its old size, and whatever sits below
// it in the page moves with it. Delegated, so rows redrawn later work too.
// While one closes it carries data-shut, so its chevron turns back at once.
function glideDetails(root) {
  root.addEventListener('click', (e) => {
    const sum = e.target.closest('summary');
    const d = sum && sum.parentElement;
    if (!d || d.tagName !== 'DETAILS' || e.defaultPrevented || !root.contains(d)) return;
    e.preventDefault();
    const els = [d];
    for (let el = d; el && el !== root.parentElement; el = el.parentElement) {
      for (let n = el.nextElementSibling; n; n = n.nextElementSibling) els.push(n);
    }
    if (!d.open) { glide(els, () => { d.open = true; }); return; }
    d.setAttribute('data-shut', '');
    glide(els, () => { d.open = false; d.removeAttribute('data-shut'); },
      { undo: () => { d.open = true; } });
  });
}

// ---- When Health cannot be reached ----
// A pill floating above the tab bar says why the figures stopped coming: no connection, Health's server not
// answering (the phone is online, but Cloudflare or the proxy answers with an error: the phone's wifi is not the
// problem), or the sign-in ran out (with Sign in, which reloads the tab through the sign-in page and back), or a
// sign-in without access. It
// floats, so the cards never move; what they show stays as last seen. Every tab's own fetches report here:
// reachFrom(answer) for an answer, reach('offline') for a fetch that failed. Any answer that got through clears
// it; other refusals (an app's own error) say nothing about reaching Health and leave it as it is.
const REACH = {
  offline: ['No connection', 'Showing the last figures', null],
  down: ["Health isn't answering", 'Showing the last figures', null],
  signedout: ['Signed out', null, 'Sign in'],
  noaccess: ['No access to Health', null, 'Sign out'],
};
let reachNow = null;
function reach(kind) {
  reachNow = REACH[kind] ? kind : null;
  let el = document.getElementById('reach');
  if (!reachNow) { if (el) setHidden(el, true); return; }
  if (el && el.dataset.kind === reachNow && !el.hidden) return;
  // A fresh pill for each change: iOS repaints changed text on a floating layer only where the old text was.
  if (el) { el.remove(); el = null; }
  if (!el) {
    el = h('div', 'reach');
    el.id = 'reach';
    el.setAttribute('role', 'status');
    el.setAttribute('aria-live', 'polite');
    el.innerHTML = '<span class="reach-lamp"></span><span class="reach-t"><b></b><small></small></span><button type="button"></button>';
    el.querySelector('button').addEventListener('click', () => {
      if (reachNow === 'noaccess') location.href = '/logout'; else location.reload();
    });
    document.body.append(el);
  }
  const [title, sub, act] = REACH[reachNow];
  el.dataset.kind = reachNow;
  setText(el.querySelector('b'), title);
  const small = el.querySelector('small');
  setText(small, sub || ''); setHidden(small, !sub);
  const btn = el.querySelector('button');
  setText(btn, act || ''); setHidden(btn, !act);
  setHidden(el, false);
}
// What an answer says about reaching Health: 401 (or a sign-in redirect) is signed out, 403 with Health's own
// "no access" is a sign-in Health refuses, a server error (502 and the like, from the proxy or Cloudflare while
// Health is down) is Health not answering, and anything else that came back means the way here works.
function reachFrom(r) {
  if (r.status === 401 || r.type === 'opaqueredirect' || (r.redirected && new URL(r.url).origin !== location.origin)) reach('signedout');
  else if (r.status === 403 && reachNow !== 'signedout') r.clone().json().then((b) => { if (b && b.error === 'no access') reach('noaccess'); }, () => {});
  else if (r.status >= 500) reach('down');
  else if (r.ok) reach(null);
  return r;
}

// A notification tapped while the app is open asks for another tab (sw.js): switch to it as a tap on the tab
// bar would, in place, rather than reloading the app. dom.js stays loaded across tab switches, so once is enough.
if (navigator.serviceWorker && !window.__healthOpenHooked) {
  window.__healthOpenHooked = true;
  navigator.serviceWorker.addEventListener('message', (e) => {
    const m = e.data;
    if (!m || m.health !== 'open' || typeof m.path !== 'string' || !m.path.startsWith('/') || m.path.startsWith('//')) return;
    const a = document.createElement('a');
    a.href = m.path; a.hidden = true;
    document.body.append(a); a.click(); a.remove();
  });
}
