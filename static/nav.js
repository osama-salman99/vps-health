
// iOS Safari only applies :active (the pressed look) once some touch listener exists.
document.addEventListener('touchstart', function () {}, { passive: true });
// The tab pill: the green pill behind the current tab.
//
// It sits under the current tab, and it can be dragged: put a finger (or the
// mouse) on the tabs and slide, and the pill follows along, lighting up the tab
// it is over; let go on another tab and that tab opens, the pill carrying on
// from wherever it was left. A plain tap still works exactly as before. With a
// mouse, the pill also slides to whichever tab is hovered, and back to the
// current tab once the mouse leaves the tabs.
//
// Loaded once from <head>, like dom.js. spa.js swaps the whole body on every
// tab switch and re-runs each page's inline scripts, and each page's inline
// call to navPill() wires up its fresh header. Everything here hangs off the
// nav element itself, so it all goes away with the old body.

// The tabs are icons. Each page's nav lists its tabs as plain text links; this
// puts each tab's icon in front of its name, so every icon is defined here once.
// On a computer the tabs show only the icon (the name stays for screen readers
// and as the hover hint); on a phone they sit in the bottom bar with the name
// under the icon (tabs.css). The icons are drawn in
// currentColor, so they take whatever colour the tab's text would have had.
// Claude, Hetzner and the Pi are those projects' own logos, one colour only.
// A "viewBox|" prefix resizes one so they all look the same size: the solid
// Hetzner square reads bigger than the thin starburst. The icon may spill past
// its frame, so a prefix that zooms in (Claude's) enlarges the logo without
// cutting the tips of its rays off.
const NAV_ICONS = {
  '/': '<path fill-rule="evenodd" d="M4.5 3h15A2.5 2.5 0 0 1 22 5.5v3a2.5 2.5 0 0 1-2.5 2.5h-15A2.5 2.5 0 0 1 2 8.5v-3A2.5 2.5 0 0 1 4.5 3ZM6.5 5.5a1.5 1.5 0 1 0 0 3a1.5 1.5 0 1 0 0-3ZM11 6.25h7v1.5h-7ZM4.5 13h15a2.5 2.5 0 0 1 2.5 2.5v3a2.5 2.5 0 0 1-2.5 2.5h-15A2.5 2.5 0 0 1 2 18.5v-3A2.5 2.5 0 0 1 4.5 13ZM6.5 15.5a1.5 1.5 0 1 0 0 3a1.5 1.5 0 1 0 0-3ZM11 16.25h7v1.5h-7Z"/>',
  '/claude': '1 1 22 22|<path d="m4.7144 15.9555 4.7174-2.6471.079-.2307-.079-.1275h-.2307l-.7893-.0486-2.6956-.0729-2.3375-.0971-2.2646-.1214-.5707-.1215-.5343-.7042.0546-.3522.4797-.3218.686.0608 1.5179.1032 2.2767.1578 1.6514.0972 2.4468.255h.3886l.0546-.1579-.1336-.0971-.1032-.0972L6.973 9.8356l-2.55-1.6879-1.3356-.9714-.7225-.4918-.3643-.4614-.1578-1.0078.6557-.7225.8803.0607.2246.0607.8925.686 1.9064 1.4754 2.4893 1.8336.3643.3035.1457-.1032.0182-.0728-.164-.2733-1.3539-2.4467-1.445-2.4893-.6435-1.032-.17-.6194c-.0607-.255-.1032-.4674-.1032-.7285L6.287.1335 6.6997 0l.9957.1336.419.3642.6192 1.4147 1.0018 2.2282 1.5543 3.0296.4553.8985.2429.8318.091.255h.1579v-.1457l.1275-1.706.2368-2.0947.2307-2.6957.0789-.7589.3764-.9107.7468-.4918.5828.2793.4797.686-.0668.4433-.2853 1.8517-.5586 2.9021-.3643 1.9429h.2125l.2429-.2429.9835-1.3053 1.6514-2.0643.7286-.8196.85-.9046.5464-.4311h1.0321l.759 1.1293-.34 1.1657-1.0625 1.3478-.8804 1.1414-1.2628 1.7-.7893 1.36.0729.1093.1882-.0183 2.8535-.607 1.5421-.2794 1.8396-.3157.8318.3886.091.3946-.3278.8075-1.967.4857-2.3072.4614-3.4364.8136-.0425.0304.0486.0607 1.5482.1457.6618.0364h1.621l3.0175.2247.7892.522.4736.6376-.079.4857-1.2142.6193-1.6393-.3886-3.825-.9107-1.3113-.3279h-.1822v.1093l1.0929 1.0686 2.0035 1.8092 2.5075 2.3314.1275.5768-.3218.4554-.34-.0486-2.2039-1.6575-.85-.7468-1.9246-1.621h-.1275v.17l.4432.6496 2.3436 3.5214.1214 1.0807-.17.3521-.6071.2125-.6679-.1214-1.3721-1.9246L14.38 17.959l-1.1414-1.9428-.1397.079-.674 7.2552-.3156.3703-.7286.2793-.6071-.4614-.3218-.7468.3218-1.4753.3886-1.9246.3157-1.53.2853-1.9004.17-.6314-.0121-.0425-.1397.0182-1.4328 1.9672-2.1796 2.9446-1.7243 1.8456-.4128.164-.7164-.3704.0667-.6618.4008-.5889 2.386-3.0357 1.4389-1.882.929-1.0868-.0062-.1579h-.0546l-6.3385 4.1164-1.1293.1457-.4857-.4554.0608-.7467.2307-.2429 1.9064-1.3114Z"/>',
  '/hetzner': '-2.5 -2.5 29 29|<path d="M0 0v24h24V0H0zm4.602 4.025h2.244c.509 0 .716.215.716.717v5.64h8.883v-5.64c0-.509.215-.717.717-.717h2.229c.5 0 .71.23.724.717v14.516c0 .509-.215.717-.717.717h-2.23c-.51 0-.717-.215-.717-.717v-5.735H7.562v5.735c0 .516-.215.717-.716.717H4.602c-.51 0-.717-.208-.717-.717V4.742c0-.509.207-.717.717-.717z"/>',
  '/pi': '<path d="m19.8955 10.8961-.1726-.3028c.0068-2.1746-1.0022-3.061-2.1788-3.7348.356-.0938.7237-.1711.8245-.6182.6118-.1566.7397-.4398.8011-.7398.16-.1066.6955-.4061.6394-.9211.2998-.2069.4669-.4725.3819-.8487.3222-.3515.407-.6419.2702-.9096.3868-.4805.2152-.7295.05-.9817.2897-.5254.0341-1.0887-.7758-.9944-.3221-.4733-1.0244-.3659-1.133-.3637-.1215-.1519-.2819-.2821-.7755-.219-.3197-.2851-.6771-.2364-1.0458-.0964-.4378-.3403-.7275-.0675-1.0584.0356-.53-.1706-.6513.0631-.9117.1583-.5781-.1203-.7538.1416-1.0309.4182l-.3224-.0063c-.8719.5061-1.305 1.5366-1.4585 2.0664-.1536-.5299-.5858-1.5604-1.4575-2.0664l-.3223.0063C9.942.5014 9.7663.2394 9.1883.3597 8.9279.2646 8.807.0309 8.2766.2015c-.2172-.0677-.417-.2084-.6522-.2012l.0004.0002C7.5017.0041 7.369.049 7.2185.166c-.3688-.1401-.7262-.1887-1.0459.0964-.4936-.0631-.654.0671-.7756.219C5.2887.4791 4.5862.3717 4.264.845c-.8096-.0943-1.0655.4691-.7756.9944-.1653.2521-.3366.5013.05.9819-.1367.2677-.0519.5581.2703.9096-.085.3763.0822.6418.3819.8487-.0561.515.4795.8144.6394.9211.0614.3001.1894.5832.8011.7398.1008.4472.4685.5244.8245.6183-1.1766.6737-2.1856 1.56-2.1788 3.7348l-.1724.3028c-1.3491.8082-2.5629 3.4056-.6648 5.5167.124.6609.3319 1.1355.5171 1.6609.2769 2.117 2.0841 3.1082 2.5608 3.2255.6984.524 1.4423 1.0212 2.449 1.3696.949.964 1.977 1.3314 3.0107 1.3308.0152 0 .0306.0002.0457 0 1.0337.0006 2.0618-.3668 3.0107-1.3308 1.0067-.3483 1.7506-.8456 2.4491-1.3696.4766-.1173 2.2838-1.1085 2.5607-3.2255.1851-.5253.3931-1 .517-1.6609 1.8981-2.1113.6843-4.7089-.6649-5.517zm-1.0386-.3715c-.0704.8759-4.6354-3.0504-3.8472-3.1808 2.1391-.3558 3.9191.896 3.8472 3.1808zm-2.0155 4.3649c-1.1481.7409-2.8025.2626-3.6953-1.0681-.8928-1.3306-.6858-3.0101.4623-3.7509 1.1481-.7409 2.8025-.2627 3.6953 1.068.8927 1.3307.6858 3.0101-.4623 3.751zM13.6591 1.3721c.0396.1967.0843.321.1354.3577.2537-.272.4611-.5506.7878-.8123.0011.1537-.0776.3205.1169.4425.1752-.2356.4119-.4459.7263-.6244-.1514.2611-.026.3404.0554.4486.24-.2059.4681-.4144.9109-.5759-.121.1474-.2902.2914-.1108.4607.2473-.1544.496-.3086 1.0833-.4183-.1323.1475-.4059.295-.2401.4426.3104-.1186.6539-.2047 1.034-.2546-.182.1496-.3337.2963-.1846.4122.3323-.1022.7899-.2398 1.2372-.1212l-.2832.2849c-.0314.0382.6623.0297 1.1202.0364-.167.2321-.3375.4562-.437.8548.0454.0459.2723.0204.4862 0-.2194.4618-.6004.5783-.6893.776.134.1015.32.075.5232.006-.158.3254-.4892.5484-.7509.8123.0662.047.1818.075.4555.0425-.2418.257-.5339.492-.8802.7032.0614.0708.2722.0681.4678.0727-.3136.3069-.7173.466-1.0955.6668.1885.1288.3234.0988.4678.097-.2676.2198-.7225.3342-1.1448.4668.0803.1249.1607.1589.3324.194-.447.2473-1.0873.1343-1.2679.2607.0435.1243.1665.2053.3139.2728-.7197.0418-2.6879-.0262-3.0652-1.5156.7367-.8094 2.0813-1.7593 4.394-2.934-1.7994.6022-3.4229 1.405-4.7817 2.5096-1.5978-.7436-.4965-2.6197.283-3.3645zm-1.6126 5.3718c1.1329-.0123 2.5356.8325 2.53 1.6286-.005.7027-.9851 1.2715-2.5213 1.2607-1.5043-.0177-2.5172-.7148-2.5137-1.3957.003-.5603 1.2282-1.5263 2.505-1.4936zm-5.7646-.6006c.1717-.0351.252-.0692.3323-.194-.4223-.1327-.8772-.247-1.1448-.4668.1444.0018.2792.0318.4678-.097-.3783-.2008-.782-.3599-1.0956-.6668.1955-.0048.4064-.002.4677-.0728-.3462-.2113-.6383-.4463-.8801-.7033.2738.0325.3893.0045.4555-.0425-.2617-.264-.593-.487-.7509-.8123.2032.069.3892.0954.5232-.006-.089-.1977-.47-.3142-.6894-.776.214.0204.4409.0459.4863 0-.0994-.3985-.2698-.6226-.4369-.8547.4579-.0067 1.1516.0018 1.1202-.0364l-.2831-.2849c.4472-.1186.9049.019 1.2371.1213.1492-.1159-.0026-.2626-.1847-.4123.3801.05.7236.1361 1.034.2547.1659-.1476-.1076-.2951-.24-.4426.5872.1097.8361.2639 1.0833.4183.1794-.1694.0103-.3133-.1108-.4607.4428.1615.6709.37.911.5759.0814-.1082.2068-.1875.0554-.4486.3143.1785.5511.3888.7263.6244.1945-.122.1159-.2888.1169-.4426.3267.2618.534.5404.7879.8124.0511-.0366.0959-.161.1354-.3577.7794.7448 1.8807 2.6208.2831 3.3646-1.3589-1.1039-2.9817-1.9064-4.78-2.5086 2.3115 1.174 3.6556 2.1239 4.392 2.9328-.3773 1.4895-2.3455 1.5575-3.0651 1.5157.1473-.0676.2703-.1485.3139-.2728-.1806-.1264-.8209-.0134-1.2679-.2607zm2.8175 1.1334c.7881.1304-3.7769 4.0567-3.8472 3.1809-.0719-2.2846 1.7079-3.5367 3.8472-3.1809zm-4.847 8.7567c-1.1094-.8789-1.4668-3.4529.5901-4.6097 1.2394-.3273.4184 5.051-.5901 4.6097zm4.2656 4.5989c-.6257.3719-2.1452.2187-3.2252-1.3095-.7283-1.2823-.6345-2.5872-.123-2.9705.7648-.4589 1.9464.1609 2.8559 1.2003.7923.9405 1.1536 2.5927.4923 3.0797zm-1.2415-5.6086c-1.1481-.7409-1.3551-2.4203-.4623-3.7511.8928-1.3307 2.5472-1.8089 3.6952-1.068 1.1481.7409 1.3551 2.4203.4623 3.7509-.8926 1.3308-2.5471 1.809-3.6952 1.0682zm4.7948 8.2279c-1.3763.0584-2.7258-1.1105-2.7081-1.5157-.0206-.594 1.6758-1.0578 2.782-1.0306 1.1131-.0479 2.6068.3531 2.6097.8851.0184.5166-1.3547 1.6838-2.6836 1.6612zm2.7584-5.8578c.0081 1.3899-1.226 2.5225-2.7562 2.5299-1.5302.0073-2.7773-1.1135-2.7854-2.5033v-.0265c-.008-1.3899 1.2259-2.5226 2.7562-2.5299 1.5302-.0073 2.7773 1.1134 2.7853 2.5033a.7794.7794 0 0 1 .0001.0265zm3.855 2.0029c-1.186 1.6208-2.7916 1.684-3.3896 1.2325-.6255-.5811-.148-2.3854.7094-3.3747v-.0003c.9812-1.0912 2.0302-1.8037 2.7609-1.2469.4919.4828.7805 2.3008-.0807 3.3894zm1.0724-3.4301c-1.0086.4413-1.8298-4.9372-.5901-4.61 2.0568 1.1569 1.6994 3.731.5901 4.61zm-.0256-8.3279h.2985v-.5304h.2986c.1502 0 .2053.0624.2262.2052.0152.1088.0113.2395.0477.3253h.2984c-.0533-.0763-.0515-.2358-.0571-.3213-.0097-.1373-.0513-.2796-.1977-.3176v-.0037c.1502-.061.2149-.1807.2149-.341 0-.2048-.1539-.3738-.3974-.3738h-.732v1.3573zm.2985-1.1255h.3269c.1333 0 .2054.0573.2054.188 0 .1369-.0721.1942-.2054.1942H20.03v-.3822zm-1.0337.4633c0 .7009.5682 1.2694 1.2695 1.2694s1.2695-.5684 1.2695-1.2694c0-.7013-.5683-1.2697-1.2695-1.2697-.7013 0-1.2695.5684-1.2695 1.2697zm2.3275 0c0 .5845-.4737 1.058-1.058 1.058s-1.058-.4735-1.058-1.058c0-.5849.4737-1.058 1.058-1.058s1.058.4731 1.058 1.058z"/>',
};
function navIcons(nav) {
  nav.querySelectorAll('.navlink').forEach(a => {
    const icon = NAV_ICONS[a.getAttribute('href')];
    if (!icon || a.querySelector('svg')) return;
    const [box, svg] = icon.includes('|') ? icon.split('|') : ['0 0 24 24', icon];
    const name = a.textContent.trim();
    a.setAttribute('aria-label', name);
    a.title = name;
    if (a.classList.contains('current')) a.setAttribute('aria-current', 'page');
    a.innerHTML = '<svg viewBox="' + box + '" overflow="visible" aria-hidden="true">' + svg + '</svg>';
    const lab = document.createElement('span');
    lab.className = 'navlab'; lab.setAttribute('aria-hidden', 'true'); lab.textContent = name;
    a.appendChild(lab);
  });
}

// The Hetzner tab's islands are the heaviest thing on the site: a 3D library, the offers and a
// terrain built from them. So every other tab gets them ready in the background: once the page has
// loaded and been shown, at a moment when it has nothing better to do, the browser fetches and compiles
// the two modules and the module builds the scene off-screen (warm() in islands.js, which keeps it in
// memory). Swiping to Hetzner then shows the islands in its first frame. Not sooner: fetching and
// compiling the 135 KB library while the app opens competed with drawing the first screen. The build
// is retried on each tab until it has run, since a tab switch clears a pending timer (spa.js).
// Nothing here touches the page.
const ISLANDS_MODULE = '/islands.js' + ((document.currentScript && new URL(document.currentScript.src, location.href).search) || '');
const THREE_MODULE = '/vendor/three-0.160.0.module.min.js';   // the URL islands.js imports
function loadIslands() { return import(ISLANDS_MODULE); }
// Opened straight on the Hetzner tab (a reload, or iOS bringing back a page it had dropped), nothing
// was warmed. Each step waited for the one before: the page, then islands.js, then three.js it
// imports, then the offers asked for once the module ran - 1.8 s from first paint to the islands on
// a phone-speed processor. This script runs in <head>, once per document, so here the two modules and
// the offers all start together, at full priority; islands.js picks the offers up (takeEarlyOffers).
let earlyOffers = null;
if (location.pathname === '/hetzner') {
  for (const href of [THREE_MODULE, ISLANDS_MODULE]) {
    const l = document.createElement('link');
    l.rel = 'modulepreload'; l.href = href; l.setAttribute('fetchpriority', 'high');
    document.head.appendChild(l);
  }
  if (window.fetch) earlyOffers = fetch('/api/hetzner', { cache: 'no-store', credentials: 'same-origin', priority: 'high' });
}
function takeEarlyOffers() { const p = earlyOffers; earlyOffers = null; return p; }
let islandsWarmed = false;
// Nor while someone is using the page: the build takes 50-250 ms at a time on a phone, and it landed
// about 3 s after the opening, just as the first taps and scrolls came, which then stuttered.
// So it waits until the page has sat untouched for ISLANDS_QUIET (every touch, scroll or key restarts
// the wait), and a touch on the Hetzner tab itself starts it at once, while the tab is still coming.
// The listeners and the timer belong to this tab; a tab switch removes them (spa.js) and the next tab
// starts again.
const ISLANDS_QUIET = 2500, BUSY = ['pointerdown', 'touchstart', 'wheel', 'scroll', 'keydown'];
function warmIslands() {
  if (islandsWarmed) return;
  let timer = 0;
  const go = () => {
    if (islandsWarmed) return;
    islandsWarmed = true; clearTimeout(timer);
    BUSY.forEach(t => window.removeEventListener(t, busy, true));
    loadIslands().then(m => m.warm()).catch(() => {});
  };
  const later = () => {
    clearTimeout(timer);
    timer = setTimeout(() => (window.requestIdleCallback ? requestIdleCallback(go, { timeout: 2000 }) : go()), ISLANDS_QUIET);
  };
  const busy = e => {
    const t = e.target;
    if (t && t.closest && t.closest('a[href="/hetzner"]')) go(); else later();
  };
  const start = () => {
    if (islandsWarmed) return;
    BUSY.forEach(t => window.addEventListener(t, busy, { capture: true, passive: true }));
    later();
  };
  const loaded = () => { if (document.readyState === 'complete') start(); else window.addEventListener('load', start, { once: true }); };
  // After the opening too (osmosis-start.js): the browser counted its frames as idle time, so the library
  // was compiled and the scene built during the move, 140-320 ms at a time, and the opening stalled.
  if (window.osmosisStartDone) window.osmosisStartDone.then(loaded, loaded); else loaded();
}

// A tab switch slides the pill from the moment of the tap, not once the next page
// has arrived: spa.js calls pillTo() before it fetches that page, so the slide
// never waits on the network. The slide is a script animation of the pill's
// offset (a transform, which the browser can run off the page's own work) towards
// its new resting place. The next page's pill is a fresh element, so navPill()
// starts the same animation on it, already as far along as the old one had got:
// to the eye it is one slide. pillTrip is the slide in progress; it lives here
// because this script is loaded once and outlasts every page swap.
// Putting the new page in place stops all drawing for a moment (50-70 ms on a
// phone), and a slide caught in it visibly halts and jumps. So when the page is
// already at hand (spa.js fetches the tabs ahead), pillTo() only notes the trip
// (`held`) and the slide starts on the new page, once that moment is over: spa.js
// says when the transition's first frame, which holds drawing longest, is drawn.
const PILL_SLIDE = 500;
const PILL_SPRING = 'linear(0, 0.062, 0.204, 0.377, 0.548, 0.7, 0.822, 0.913, 0.976, 1.016, 1.037, 1.045, 1.045, 1.04, 1.032, 1.024, 1.017, 1.01, 1.006, 1.002, 1)';
let pillTrip = null;
// The slide is one `transform` animation whose spring and stretch are worked out
// here, as keyframes the browser only has to join with straight lines. That is
// the kind of animation a phone's browser can hand to the system to run beside
// the page. The earlier pair (translate on the spring curve, scale on a bezier)
// halted on the iPhone for 50-130 ms each time the new tab drew its data
// (seen on a recording), so it was evidently running with the page's own work.
const PILL_KEYS = (() => {
  const pts = PILL_SPRING.slice(7, -1).split(',').map(Number);
  const spring = (t) => { const i = Math.min(pts.length - 2, Math.floor(t * (pts.length - 1))), f = t * (pts.length - 1) - i; return pts[i] + (pts[i + 1] - pts[i]) * f; };
  // cubic-bezier(.3,0,.3,1): x(u) and y(u) share a shape, so solve x(u) = t and read y.
  const bez = (p1, p2, u) => 3 * p1 * u * (1 - u) ** 2 + 3 * p2 * u * u * (1 - u) + u ** 3;
  const ease = (t) => { let lo = 0, hi = 1; for (let k = 0; k < 30; k++) { const m = (lo + hi) / 2; if (bez(.3, .3, m) < t) lo = m; else hi = m; } return bez(0, 1, (lo + hi) / 2); };
  // A little stretch on the way, as a drop of something would: 1.08 wide, .88 tall at its peak.
  const stretch = (p, peak) => 1 + (peak - 1) * (p < .35 ? p / .35 : (1 - p) / .65);
  const n = 40, out = [];
  for (let i = 0; i <= n; i++) {
    const t = i / n, p = ease(t);
    out.push({ offset: t, k: spring(t), sx: +stretch(p, 1.08).toFixed(4), sy: +stretch(p, .88).toFixed(4) });
  }
  return out;
})();
function pillGlide(pill, trip) {
  const at = performance.now() - trip.t0;
  const run = (frames, easing) => { const a = pill.animate(frames, { duration: PILL_SLIDE, easing }); a.currentTime = at; };
  run(PILL_KEYS.map(({ offset, k, sx, sy }) => ({ offset,
    transform: `translate(${(trip.dx * (1 - k)).toFixed(2)}px, ${(trip.dy * (1 - k)).toFixed(2)}px) scale(${sx}, ${sy})` })), 'linear');
  const ink = pill.querySelector('.navink');
  if (ink) {
    const a = ink.animate(PILL_KEYS.map(({ offset, k, sx, sy }) => ({ offset,
      transform: `scale(${+(1 / sx).toFixed(4)}, ${+(1 / sy).toFixed(4)}) translate(${(-trip.dx * (1 - k)).toFixed(2)}px, ${(-trip.dy * (1 - k)).toFixed(2)}px)` })),
      { duration: PILL_SLIDE, easing: 'linear' });
    a.currentTime = at;
  }
  if (Math.abs(trip.w - pill.offsetWidth) > 0.5) run([{ width: trip.w + 'px' }, { width: pill.offsetWidth + 'px' }], PILL_SPRING);
}
// The white icons on the pill: a copy of the tabs' icons (and, on a phone, their
// names) inside it, each where its tab's icon is. pillAt() keeps the copy still while the pill moves (offset by the
// pill's own position), and pillGlide() runs the slide on it backwards, so an icon
// is white exactly as far as the pill covers it, edge and all. Both run beside the
// page, which tinting each icon from a script every frame did not on the phone.
// The inner layer undoes the swell a drag gives the pill.
function pillInk(nav, pill) {
  let ink = pill.querySelector('.navink');
  if (!ink) { ink = document.createElement('div'); ink.className = 'navink'; ink.appendChild(document.createElement('div')); pill.appendChild(ink); }
  const box = ink.firstElementChild, n = nav.getBoundingClientRect();
  box.textContent = '';
  for (const el of nav.querySelectorAll('.navlink:not(.signout) svg, .navlink:not(.signout) .navlab')) {
    const r = el.getBoundingClientRect();
    if (!r.width) continue;   // a name the computer layout hides
    const c = el.cloneNode(true);
    c.style.cssText = 'position:absolute; left:' + (r.left - n.left - nav.clientLeft) + 'px; top:' + (r.top - n.top - nav.clientTop) +
      'px; width:' + r.width + 'px; height:' + r.height + 'px';
    box.appendChild(c);
  }
}
// Puts the pill at x, y (within the nav) with its copy of the icons held in place.
function pillAt(pill, x, y, w, h) {
  Object.assign(pill.style, { left: x + 'px', top: y + 'px', width: w + 'px', height: h + 'px' });
  const bar = pill.parentElement;   // at an end of the bar it takes the bar's own curve (tabs.css)
  pill.dataset.end = x < 14 ? 'first' : bar && x + w > bar.clientWidth - 14 ? 'last' : '';
  const ink = pill.querySelector('.navink');
  if (!ink) return;
  ink.style.left = -x + 'px';
  ink.style.top = -y + 'px';
  // Both turn about the pill's middle, as the pill does.
  ink.style.transformOrigin = ink.firstElementChild.style.transformOrigin = (x + w / 2) + 'px ' + (y + h / 2) + 'px';
}
// Labels during a slide: all plain (.steer), and the tab being opened white once
// the pill is under it; the copy inside the pill whitens them on the way.
function pillLabels(nav, target, trip) {
  nav.classList.add('steer');
  nav.classList.remove('hovering', 'dragging');
  nav.querySelectorAll('.navlink').forEach(t => t.classList.remove('over'));
  const left = PILL_SLIDE - (performance.now() - trip.t0);
  setTimeout(() => target.classList.add('over'), Math.max(0, left - PILL_SLIDE * .55));
  return left;
}
function pillTo(path, held) {
  const nav = document.querySelector('header.console .nav');
  const pill = nav && nav.querySelector('.navpill');
  const target = nav && nav.querySelector('.navlink[href="' + path + '"]');
  if (!pill || !target || matchMedia('(prefers-reduced-motion: reduce)').matches) return;
  // Where the pill is drawn right now, mid-slide or mid-drag included.
  const n = nav.getBoundingClientRect(), r = pill.getBoundingClientRect();
  const w = parseFloat(getComputedStyle(pill).width) || r.width;
  const x = r.left + r.width / 2 - n.left - w / 2, y = r.top + r.height / 2 - n.top - target.offsetHeight / 2;
  if (held) { pillTrip = { nav, path, held, dx: x - target.offsetLeft, dy: y - target.offsetTop, w }; return; }
  pill.getAnimations({ subtree: true }).forEach(a => a.cancel());
  pill.querySelectorAll('*').forEach(e => { if (e.style) e.style.transition = 'none'; });
  pill.style.transition = 'none';
  pillAt(pill, target.offsetLeft, target.offsetTop, target.offsetWidth, target.offsetHeight);
  pillTrip = { nav, path, t0: performance.now(), dx: x - target.offsetLeft, dy: y - target.offsetTop, w };
  pillGlide(pill, pillTrip);
  const left = pillLabels(nav, target, pillTrip);
  // Sent back to the tab still open (spa.js: a tap on it while the other tab was coming): no new page follows to
  // take the slide over, so it ends here and the bar is free again.
  if (target.classList.contains('current')) {
    const trip = pillTrip;
    setTimeout(() => {
      if (pillTrip !== trip) return;
      pillTrip = null;
      nav.classList.remove('steer');
      target.classList.remove('over');
      pill.style.transition = '';
      pill.querySelectorAll('*').forEach(e => { if (e.style) e.style.transition = ''; });
    }, left + 20);
  }
}

function navPill() {
  const nav = document.querySelector('header.console .nav');
  if (nav) navIcons(nav);
  // iOS shows a pressed look (:active) only on a page that listens for touches; every tab gets one here.
  document.addEventListener('touchstart', () => {}, { passive: true });
  const pill = nav && nav.querySelector('.navpill');
  const cur = nav && nav.querySelector('.navlink.current');
  if (!pill || !cur) return;
  if (cur.getAttribute('href') !== '/hetzner') warmIslands();
  const tabs = [...nav.querySelectorAll('.navlink')].filter(a => !a.classList.contains('signout'));

  const put = (a) => pillAt(pill, a.offsetLeft, a.offsetTop, a.offsetWidth, a.offsetHeight);
  let drag = null;
  let steering = false; // a drag or hover is in progress or still settling
  let hovering = null;   // the tab under the mouse, while it is over one
  let rest = 0;
  const place = () => { if (!steering) put(cur); };
  pillInk(nav, pill);
  place();
  nav.classList.add('pilled');
  // Carries on a slide the previous page started (pillTo).
  const trip = pillTrip;
  pillTrip = null;
  const drawn = window.spaDrawn;
  window.spaDrawn = null;
  if (trip && trip.held) trip.t0 = performance.now();
  if (trip && trip.path === cur.getAttribute('href') && performance.now() - trip.t0 < PILL_SLIDE &&
      !matchMedia('(prefers-reduced-motion: reduce)').matches) {
    pillGlide(pill, trip);
    const go = () => {
      rest = setTimeout(() => {
        nav.classList.remove('steer');
        cur.classList.remove('over');
      }, pillLabels(nav, cur, trip));
    };
    if (trip.held && drawn) {
      // Held at its start until drawing resumes, then the whole slide from there.
      const anims = pill.getAnimations({ subtree: true });
      anims.forEach(a => a.pause());
      Promise.race([drawn, new Promise(res => setTimeout(res, 300))]).then(() => {
        trip.t0 = performance.now();
        anims.forEach(a => a.play());
        go();
      });
    } else go();
  }
  // Once a tab has been opened the pill is on its way there: nothing on this
  // page (a hover, the mouse leaving) may send it anywhere else.
  const gone = () => pillTrip && pillTrip.nav === nav;
  if (window.ResizeObserver) {
    const ro = new ResizeObserver(() => { pillInk(nav, pill); place(); });
    ro.observe(nav); tabs.forEach(a => ro.observe(a));
  }

  // A link dragged with the mouse would otherwise start the browser's own
  // drag-and-drop and steal the gesture.
  tabs.forEach(a => { a.draggable = false; });

  // A phone on its side stacks the tabs in a rail (tabs.css): there the pill is steered up and down.
  const rail = () => tabs.length > 1 && tabs[1].offsetTop > tabs[0].offsetTop + 8;
  const nearest = (x, y) => {
    const up = rail();
    let best = cur, bestD = Infinity;
    for (const a of tabs) {
      const r = a.getBoundingClientRect();
      const d = up ? Math.abs(y - (r.top + r.height / 2)) : Math.abs(x - (r.left + r.width / 2));
      if (d < bestD) { bestD = d; best = a; }
    }
    return best;
  };
  const light = (a) => {
    tabs.forEach(t => t.classList.toggle('over', t === a));
  };
  // Slides the pill to a tab other than the current one, lit up.
  const visit = (a) => {
    if (gone()) return;
    clearTimeout(rest);
    steering = true;
    nav.classList.add('steer');
    // A mouse merely resting on another tab gets the pale preview pill.
    nav.classList.toggle('hovering', !drag && a === hovering && a !== cur);
    light(a); put(a);
  };
  // Slides the pill back under the current tab, then drops the steering look
  // once it has landed.
  const home = () => {
    if (gone()) return;
    nav.classList.remove('hovering');
    light(cur); put(cur);
    clearTimeout(rest);
    rest = setTimeout(() => {
      if (drag || hovering) return;
      steering = false;
      nav.classList.remove('steer');
      tabs.forEach(t => t.classList.remove('over'));
    }, 350);
  };

  nav.addEventListener('pointerover', (e) => {
    if (e.pointerType !== 'mouse' || drag) return;
    const a = e.target.closest('.navlink');
    if (!a) return; // the gap between tabs: stay where it is
    if (!tabs.includes(a)) { hovering = null; home(); return; } // sign out
    if (a !== hovering) { hovering = a; visit(a); }
  });
  nav.addEventListener('pointerleave', (e) => {
    if (e.pointerType !== 'mouse' || !hovering) return;
    hovering = null;
    if (!drag) home();
  });

  nav.addEventListener('pointerdown', (e) => {
    if (e.button !== 0 || !e.isPrimary || gone()) return;
    drag = { id: e.pointerId, x0: e.clientX, y0: e.clientY, moved: false, over: cur };
  });

  nav.addEventListener('pointermove', (e) => {
    if (!drag || e.pointerId !== drag.id) return;
    if (!drag.moved) {
      // A small wobble is still a tap.
      if (Math.abs(rail() ? e.clientY - drag.y0 : e.clientX - drag.x0) < 8) return;
      drag.moved = steering = true;
      nav.classList.add('steer', 'dragging');
      nav.classList.remove('hovering');
      try { nav.setPointerCapture(e.pointerId); } catch (_) {}
    }
    const over = nearest(e.clientX, e.clientY);
    const w = over.offsetWidth;
    const first = tabs[0], last = tabs[tabs.length - 1];
    const min = first.offsetLeft, max = last.offsetLeft + last.offsetWidth - w;
    if (rail()) {
      const h = over.offsetHeight, y = e.clientY - nav.getBoundingClientRect().top - h / 2;
      pillAt(pill, over.offsetLeft, Math.max(first.offsetTop, Math.min(last.offsetTop + last.offsetHeight - h, y)), w, h);
    } else {
      const x = e.clientX - nav.getBoundingClientRect().left - w / 2;
      pillAt(pill, Math.max(min, Math.min(max, x)), parseFloat(pill.style.top), w, parseFloat(pill.style.height));
    }
    if (over !== drag.over) { drag.over = over; light(over); }
  });

  // Swallows the click the browser sends after a drag, so a drag that ends on
  // a link does not open it a second time on top of the navigation below.
  let swallow = false;
  nav.addEventListener('click', (e) => {
    if (swallow) { e.preventDefault(); e.stopPropagation(); }
  }, true);

  const end = (e, commit) => {
    if (!drag || e.pointerId !== drag.id) return;
    const d = drag;
    drag = null;
    if (!d.moved) return; // a plain tap: the click does the rest
    nav.classList.remove('dragging');
    const target = commit ? d.over : cur;
    // Settles onto the tab, through the .steer transition.
    if (target === cur) home(); else visit(target);
    swallow = true;
    setTimeout(() => {
      swallow = false;
      if (target !== cur) target.click(); // spa.js takes it from here (pillTo)
    }, 0);
  };
  nav.addEventListener('pointerup', (e) => end(e, true));
  nav.addEventListener('pointercancel', (e) => end(e, false));

  // Swiping the page left or right moves to the next or previous tab, like
  // flicking between pages in an app. Only a clear sideways flick counts: it must
  // travel 60px, mostly sideways, within 600ms. Left alone: swipes that start on
  // the tabs themselves (the pill drag above), in a form field, in anything that
  // scrolls sideways (the Claude tab's wide table), anything marked data-noswipe
  // (the Hetzner chart, which a sideways drag turns), or within 24px of the screen
  // edge, where the browser's own back/forward swipe lives. Registered through
  // document.addEventListener, so spa.js removes it with the page it belongs to.
  const scrollsSideways = (el) => {
    for (; el && el !== document.body; el = el.parentElement) {
      const ox = getComputedStyle(el).overflowX;
      if ((ox === 'auto' || ox === 'scroll') && el.scrollWidth > el.clientWidth + 1) return true;
    }
    return false;
  };
  let swipe = null;
  document.addEventListener('touchstart', (e) => {
    swipe = null;
    if (e.touches.length !== 1) return;
    const t = e.touches[0];
    if (t.clientX < 24 || t.clientX > window.innerWidth - 24) return;
    if (e.target.closest('header.console .nav, input, textarea, select, [contenteditable], [data-noswipe]')) return;
    if (scrollsSideways(e.target)) return;
    swipe = { x: t.clientX, y: t.clientY, at: Date.now() };
  }, { passive: true });
  document.addEventListener('touchcancel', () => { swipe = null; }, { passive: true });
  document.addEventListener('touchend', (e) => {
    const s = swipe;
    swipe = null;
    if (!s || e.touches.length) return;
    const t = e.changedTouches[0];
    const dx = t.clientX - s.x, dy = t.clientY - s.y;
    if (Math.abs(dx) < 60 || Math.abs(dx) < 2 * Math.abs(dy) || Date.now() - s.at > 600) return;
    const sel = window.getSelection && window.getSelection();
    if (sel && !sel.isCollapsed) return; // selecting text, not swiping
    const next = tabs[tabs.indexOf(cur) + (dx < 0 ? 1 : -1)];
    if (next) next.click(); // spa.js takes it from here (pillTo)
  }, { passive: true });
}
