// Hetzner's servers as islands (the Hetzner tab).
//
// Every server Hetzner sells is a hill on one of six islands, one island per data
// centre with the nearest at the front. Dearer servers lie further right and the
// land rises with the specs. The sea stands at our server's specs, so a stronger
// server is land above it and a weaker one a shoal under it; the amber box over
// our island, cheaper than ours, is where a better deal would stand.
//
// This file is an ES module shared by every page (see sharedScripts in main.go):
// the Hetzner page mounts the view, and the other tabs call warm() from the
// background (nav.js) so the heavy parts - three.js, the offers, the terrain, the
// shaders - are ready before the tab is swiped to. The scene is built once and
// kept here, in module scope, across tab switches: spa.js swaps the body and
// re-runs each page's inline script, but a module loaded once stays loaded, so a
// second visit shows the islands in the first frame and costs nothing to leave.
//
// Light on a phone: fewer terrain vertices and a smaller shadow map, the pixel
// ratio capped at 2, and a frame is drawn only when the camera moved or something
// changed - a still view costs nothing, and an unmounted one has no frame loop.
import * as THREE from 'https://cdnjs.cloudflare.com/ajax/libs/three.js/0.160.0/three.module.min.js';

const PHONE = matchMedia('(max-width: 600px)').matches;
const REDUCE = matchMedia('(prefers-reduced-motion: reduce)').matches;
const V = (x, y, z) => new THREE.Vector3(x, y, z);

// ---------- the offers ----------
// data: the last good reply from /api/hetzner. Fetched once by warm() and again
// on every mount; rebuilt only when the reply's text changed.
// quiet: a refresh of offers already drawn, which a tab switch need not wait for (spa.js).
let data = null, fetching = null;
function fetchOffers(priority, quiet = false) {
  if (fetching) return fetching;
  const early = window.takeEarlyOffers && window.takeEarlyOffers();   // asked for in <head> on a direct open (nav.js)
  fetching = (early || fetch('/api/hetzner', { cache: 'no-store', credentials: 'same-origin', priority, spaWait: !quiet }))
    .then(r => { if (window.reachFrom) reachFrom(r); if (!r.ok || !(r.headers.get('content-type') || '').includes('json')) throw new Error('offers ' + r.status); return r.json(); },
      e => { if (window.reach) reach('offline'); throw e; })
    .then(d => {
      const offers = (d.offers || []).filter(okOffer);
      const states = timeline(d, offers);
      const key = JSON.stringify(offers) + '|' + states.map(s => s.t).join(',');   // same offers and history, same islands
      if (data && data.key === key) return data;
      data = { key, offers, states, ours: offers.find(o => o.ours) || null };
      return data;
    })
    .then(d => { d.at = Date.now(); return d; })
    .finally(() => { fetching = null; });
  return fetching;
}

// The history: Health keeps what each of the watcher's checks changed (see hetzner.go),
// and the offers as of each of those checks are rebuilt here, oldest first. The latest
// check is always the last state, even before Health has recorded it.
const okOffer = o => o.price > 0 && o.km > 0 && o.spec > 0 && o.loc && o.city;
const keyOf = o => o.type + '@' + o.loc;
const canon = o => JSON.stringify(Object.keys(o).sort().map(k => [k, o[k]]));
function timeline(d, offers) {
  const cur = new Map(), states = [];
  for (const c of d.history || []) {
    for (const k of c.del || []) cur.delete(k);
    for (const o of c.set || []) cur.set(keyOf(o), o);
    states.push({ t: c.t, offers: [...cur.values()].filter(okOffer) });
  }
  const now = new Map(offers.map(o => [keyOf(o), canon(o)])), last = states.at(-1);
  const same = last && last.offers.length === offers.length && last.offers.every(o => now.get(keyOf(o)) === canon(o));
  if (same) last.offers = offers;
  else states.push({ t: d.checked || Math.round(Date.now() / 1000), offers });
  return states.filter(s => s.offers.some(o => o.ours));
}

// ---------- scales and places ----------
// Everything about the layout comes from the offers themselves, so a new data
// centre or a new price range just shows up: the islands' rows from the sites seen,
// the left-right and height scales from the cheapest-to-dearest and weakest-to-
// strongest on offer, the price ticks from whichever round prices fall inside.
// Every check in the history counts, so the map holds still while the slider moves.
function layout(d) {
  const all = d.states.flatMap(s => s.offers);
  const span = (vals, pad) => { const lo = Math.min(...vals) / pad, hi = Math.max(...vals) * pad; return v => (Math.log(v) - Math.log(lo)) / (Math.log(hi) - Math.log(lo)); };
  const PU = span(all.map(o => o.price), 1.25), SU = span(all.map(o => o.spec), 1.25);
  const short = c => c.replace(/, [A-Z]{2}$/, '');
  const sites = [...new Map(all.map(o => [o.loc, { loc: o.loc, city: short(o.city), km: o.km }])).values()].sort((a, b) => a.km - b.km);
  sites.forEach((s, i) => { s.i = i; });
  const siteOf = Object.fromEntries(sites.map(s => [s.loc, s]));
  return { PU, SU, sites, siteOf, oursSite: siteOf[d.ours.loc], PRICE_TICKS: [1, 3, 10, 30, 100, 300, 1000, 3000, 10000].filter(v => PU(v) > 0 && PU(v) < 1) };
}
const kmTxt = km => km.toLocaleString('en') + ' km';
const eur = v => '€' + (v >= 100 ? Math.round(v) : v.toFixed(2));

// ---------- theme ----------
// The page's own colours, read from its CSS tokens (the same on every tab).
const css = n => getComputedStyle(document.documentElement).getPropertyValue(n).trim();
function palette() {
  const K = {};
  for (const n of ['bg', 'panel', 'panel2', 'line', 'ink', 'soft', 'faint', 'green', 'amber']) K[n] = css('--' + n) || '#888888';
  const c = new THREE.Color(K.bg); K.dark = (c.r + c.g + c.b) < 1.2;
  K.key = [K.dark, K.bg, K.panel, K.line, K.green, K.amber].join();   // what the scene is built from; the same on every tab
  return K;
}
const solid = c => new THREE.MeshStandardMaterial({ color: c, roughness: 0.42, metalness: 0.04 });
const glass = (c, o) => new THREE.MeshPhysicalMaterial({ color: c, roughness: 0.1, metalness: 0, transparent: true, opacity: o, side: THREE.DoubleSide, depthWrite: false });
const lineMat = (c, o = 1) => new THREE.LineBasicMaterial({ color: c, transparent: o < 1, opacity: o });
const label = (pos, text, cls = '', sub = '') => ({ pos, text, cls, sub, anchor: cls.split(' ').find(c => c === 'r' || c === 'l' || c === 't' || c === 'b') || 'c' });

function lights(scene, K, size, L = {}) {
  scene.add(new THREE.HemisphereLight(new THREE.Color(L.sky ?? '#ffffff'), new THREE.Color(L.ground ?? K.bg), L.hemi ?? (K.dark ? 0.9 : 1.0)));
  const sun = new THREE.DirectionalLight(new THREE.Color(L.sunColor ?? '#ffffff'), L.sun ?? (K.dark ? 1.7 : 1.9));
  sun.position.copy(L.pos ?? V(-4, 11, 5)); sun.castShadow = true;
  sun.shadow.mapSize.set(PHONE ? 1024 : 2048, PHONE ? 1024 : 2048);
  Object.assign(sun.shadow.camera, { left: -size, right: size, top: size, bottom: -size, near: 1, far: 30 });
  sun.shadow.bias = -0.0006; sun.shadow.normalBias = 0.02;
  scene.add(sun);
  const fill = new THREE.DirectionalLight(new THREE.Color(L.fillColor ?? '#ffffff'), L.fill ?? 0.5); fill.position.copy(L.fillPos ?? V(4, 2, -3)); scene.add(fill);
  scene.fog = new THREE.Fog(new THREE.Color(L.fog ?? K.panel), L.fogNear ?? 7, L.fogFar ?? 17);
}
function glassBox(K, x0, x1, y0, y1, z0, z1) {
  const geo = new THREE.BoxGeometry(x1 - x0, y1 - y0, z1 - z0);
  const g = new THREE.Group(); g.position.set((x0 + x1) / 2, (y0 + y1) / 2, (z0 + z1) / 2);
  const m = new THREE.Mesh(geo, glass(K.amber, 0.16)); m.renderOrder = 5; g.add(m);
  g.add(new THREE.LineSegments(new THREE.EdgesGeometry(geo), lineMat(K.amber, 0.75)));
  return g;
}

// ---------- the islands ----------
// The terrain is drawn for one point in the history: a whole state (a check), or part
// of the way from one to the next while the slider moves, each height and colour
// blended between the two so the hills rise and sink smoothly.
function build(d, K) {
  const { PU, SU, sites, siteOf, PRICE_TICKS } = layout(d), ours = d.ours, oursSite = siteOf[ours.loc], states = d.states, last = states.length - 1;
  const g = new THREE.Group(), labels = [], pick = [];
  const ROW = 0.58, X = p => -1.5 + PU(p) * 3.0, Z = i => (sites.length - 1) / 2 * ROW - i * ROW, Y = s => 0.1 + SU(s) * 1.1;
  const W = 3.5, Dp = sites.length * ROW + 0.32, SEA = Y(ours.spec);
  const hash = (i, j) => { const n = Math.sin(i * 127.1 + j * 311.7) * 43758.5453; return n - Math.floor(n); };
  const vnoise = (x, z) => { const i = Math.floor(x), j = Math.floor(z), fx = x - i, fz = z - j, sx = fx * fx * (3 - 2 * fx), sz = fz * fz * (3 - 2 * fz);
    const a = hash(i, j), b = hash(i + 1, j), c = hash(i, j + 1), dd = hash(i + 1, j + 1); return (a + (b - a) * sx + (c - a) * sz + (a - b - c + dd) * sx * sz) * 2 - 1; };
  const noise = (x, z) => 0.65 * vnoise(x, z) + 0.35 * vnoise(x * 2.3 + 5, z * 2.3 + 7);
  const smooth = (e0, e1, v) => { const t = Math.max(0, Math.min(1, (v - e0) / (e1 - e0))); return t * t * (3 - 2 * t); };
  const peaksOf = s => s.peaks || (s.peaks = s.offers.map(o => ({ x: X(o.price), z: Z(siteOf[o.loc].i), h: Y(o.spec), o })));
  const toCol = s => new THREE.Color(s), c = new THREE.Color();
  const ramp = (stops, v) => { if (v <= stops[0][0]) return stops[0][1]; for (let i = 1; i < stops.length; i++) if (v <= stops[i][0]) return c.copy(stops[i - 1][1]).lerp(stops[i][1], (v - stops[i - 1][0]) / (stops[i][0] - stops[i - 1][0])); return stops.at(-1)[1]; };
  // Land by height over the sea: shallows, sand, grass, rock, snow. By night the same slopes in moonlight.
  const landStops = (K.dark
    ? [[-0.5, '#122038'], [-0.08, '#35587a'], [-0.02, '#b9bec8'], [0.03, '#c4c9d2'], [0.07, '#80a08e'], [0.12, '#60806e'], [0.3, '#4b6658'], [0.38, '#7c848d'], [0.5, '#9aa3ad'], [0.58, '#e6edf6']]
    : [[-0.5, '#2b5f86'], [-0.08, '#56a7b0'], [-0.02, '#e6d7a4'], [0.03, '#eadca8'], [0.07, '#8cc466'], [0.12, '#5ea34f'], [0.3, '#48843f'], [0.38, '#8f887a'], [0.5, '#b3ada2'], [0.58, '#f4f6f7']]
  ).map(([h, s]) => [h, toCol(s)]);
  // Sea by depth: the paler the shallower.
  const seaStops = (K.dark
    ? [[0, '#d2ddec'], [0.012, '#7a9cbc'], [0.045, '#38648e'], [0.14, '#204468'], [0.3, '#152e4e'], [0.6, '#0e2038']]
    : [[0, '#f2f8f9'], [0.012, '#a6e3e6'], [0.045, '#45b7c9'], [0.14, '#2f7fc0'], [0.3, '#2360a0'], [0.6, '#1b4a84']]
  ).map(([h, s]) => [h, toCol(s)]);
  // Terrain resolution: a phone shows the islands small, so it gets fewer vertices (about 14k against 32k).
  const NX = PHONE ? 112 : 170, NZ = Math.round(NX * Dp / W);
  const land = new THREE.PlaneGeometry(W, Dp, NX, NZ); land.rotateX(-Math.PI / 2);
  const sea = new THREE.PlaneGeometry(W, Dp, NX, NZ); sea.rotateX(-Math.PI / 2);
  const lp = land.attributes.position, sp = sea.attributes.position, NV = lp.count, lc = new Float32Array(NV * 3), sc = new Float32Array(NV * 3);
  // What does not change with the offers is worked out once per vertex: where the coast's
  // wobble moves it, the ground under the sea and the rock's grain.
  const WX = new Float32Array(NV), WZ = new Float32Array(NV), BASE = new Float32Array(NV), GRAIN = new Float32Array(NV), EDGE = new Uint8Array(NV);
  for (let i = 0; i < NV; i++) {
    const x = lp.getX(i), z = lp.getZ(i);
    EDGE[i] = Math.abs(x) > W / 2 - 0.001 || Math.abs(z) > Dp / 2 - 0.001 ? 1 : 0;
    WX[i] = x + 0.035 * noise(x * 2.7 + 3, z * 2.7); WZ[i] = z + 0.025 * noise(x * 2.7, z * 2.7 + 9);
    BASE[i] = 0.02 + 0.02 * (noise(x * 1.3, z * 1.3) + 1); GRAIN[i] = 0.02 * noise(x * 3.3, z * 3.3);
    sp.setY(i, SEA);
  }
  // A rounded hill per server, plus a shallow shoal around it so weak servers still show under the water.
  // Each state's heights are kept once worked out, up to about 24 MB of them.
  const cache = new Map(), keep = Math.max(8, Math.floor(24e6 / (NV * 4)));
  const heightsOf = si => {
    let H = cache.get(si);
    if (H) return H;
    const peaks = peaksOf(states[si]); H = new Float32Array(NV);
    for (let i = 0; i < NV; i++) {
      if (EDGE[i]) continue;
      const wx = WX[i], wz = WZ[i]; let h = BASE[i];
      for (const p of peaks) {
        const dx = wx - p.x; if (dx > 1.3 || dx < -1.3) continue;
        const dz = (wz - p.z) * 2.1; if (dz > 1.3 || dz < -1.3) continue;
        const r2 = dx * dx + dz * dz, s = 0.1 + 0.28 * p.h;   // a bell: the taller the hill, the broader its base
        h = Math.max(h, p.h * Math.exp(-r2 / (2 * s * s)), Math.min(p.h, SEA - 0.03) - 0.9 * Math.max(0, Math.sqrt(r2) - 0.1));
      }
      H[i] = h + GRAIN[i] * smooth(SEA + 0.04, SEA + 0.3, h);
    }
    if (cache.size >= keep) cache.delete(cache.keys().next().value);
    cache.set(si, H);
    return H;
  };
  const la = lp.array;
  const paint = (H0, H1, f) => {
    for (let i = 0; i < NV; i++) {
      const h = f ? H0[i] + (H1[i] - H0[i]) * f : H0[i]; la[i * 3 + 1] = h;
      let k = ramp(landStops, h - SEA); lc[i * 3] = k.r; lc[i * 3 + 1] = k.g; lc[i * 3 + 2] = k.b;
      k = ramp(seaStops, SEA - h); sc[i * 3] = k.r; sc[i * 3 + 1] = k.g; sc[i * 3 + 2] = k.b;
    }
    lp.needsUpdate = true; land.attributes.color.needsUpdate = true; sea.attributes.color.needsUpdate = true;
    land.computeVertexNormals();
  };
  land.setAttribute('color', new THREE.BufferAttribute(lc, 3));
  sea.setAttribute('color', new THREE.BufferAttribute(sc, 3));
  const landM = new THREE.Mesh(land, new THREE.MeshStandardMaterial({ vertexColors: true, roughness: 0.95, metalness: 0 }));
  landM.castShadow = true; landM.receiveShadow = true; landM.frustumCulled = false; g.add(landM);
  const seaM = new THREE.Mesh(sea, new THREE.MeshPhysicalMaterial({ vertexColors: true, transparent: true, opacity: 0.86, roughness: K.dark ? 0.12 : 0.18, metalness: 0, clearcoat: 0.7, clearcoatRoughness: K.dark ? 0.15 : 0.25 }));
  seaM.receiveShadow = true; seaM.renderOrder = 5; g.add(seaM);
  const side = new THREE.Mesh(new THREE.BoxGeometry(W, SEA - 0.004, Dp), new THREE.MeshPhysicalMaterial({ color: K.dark ? '#112744' : '#2f7fc0', transparent: true, opacity: 0.55, roughness: 0.2, depthWrite: false }));
  side.position.y = (SEA - 0.004) / 2; side.renderOrder = 4; g.add(side);
  const base = new THREE.Mesh(new THREE.BoxGeometry(W + 0.1, 0.06, Dp + 0.1), solid(K.line)); base.position.y = -0.03; base.receiveShadow = true; g.add(base);
  // Tap anywhere: the nearest server to the spot you touched, in the check on show.
  let shown = last;
  const tops = o => Math.max(Y(o.spec), SEA);
  const nearest = pt => { let best = null, bd = 0.3; for (const p of peaksOf(states[shown])) { const dd = Math.hypot(pt.x - p.x, (pt.z - p.z) * 2); if (dd < bd) { bd = dd; best = p; } } return best && { o: best.o, pos: V(best.x, Math.max(best.h, SEA) + 0.02, best.z), size: 0.1 }; };
  landM.userData.nearest = nearest; seaM.userData.nearest = nearest; pick.push(landM, seaM);
  // Pins only where they matter: ours, and any better deal. A deal pin grows out of its hill
  // when the deal appears and sinks back when it goes.
  const pins = [];
  const pin = (col, of) => {
    const grp = new THREE.Group();
    const pole = new THREE.Mesh(new THREE.CylinderGeometry(0.007, 0.007, 0.2, 6), solid(col)); pole.position.y = 0.1; grp.add(pole);
    const ball = new THREE.Mesh(new THREE.SphereGeometry(0.04, 20, 14), solid(col)); ball.position.y = 0.2; ball.castShadow = true; grp.add(ball);
    const p = { grp, of };
    ball.userData.nearest = () => { const o = of(states[shown]); return o && { o, pos: V(X(o.price), tops(o) + 0.02, Z(siteOf[o.loc].i)), size: 0.1 }; }; pick.push(ball);   // a tap on the pin itself
    g.add(grp); pins.push(p); return p;
  };
  const oursPin = pin(K.green, s => s.offers.find(o => o.ours));
  const oursLabel = label(V(0, 0, 0), 'Ours', 'ours'); labels.push(oursLabel);
  for (const k of new Set(states.flatMap(s => s.offers.filter(o => o.deal && !o.ours).map(keyOf))))
    pin(K.amber, s => s.offers.find(o => o.deal && !o.ours && keyOf(o) === k));
  // City names on the far side, small; price ticks under the front edge.
  for (const s of sites) labels.push(label(V(W / 2 + 0.05, SEA + 0.02, Z(s.i)), s.city, 'city l' + (s === oursSite ? ' ours' : ''), kmTxt(s.km)));
  for (const v of PRICE_TICKS) labels.push(label(V(X(v), -0.06, Dp / 2 + 0.04), '€' + v, 'b'));
  // The amber box over our island, up to our price: one unit wide, stretched to fit each check.
  const topH = Math.max(...states.flatMap(s => peaksOf(s).map(p => p.h))) + 0.12;
  const box = glassBox(K, -0.5, 0.5, SEA, topH, -0.29, 0.29); g.add(box);
  const lerp = (a, b, f) => a + (b - a) * f;
  // Shows the history at p: 0 is the first check, states.length - 1 the latest.
  let at = -1;
  function show(p) {
    p = Math.max(0, Math.min(last, p));
    if (p === at) return false;
    at = p;
    const i = Math.min(last, Math.floor(p)), j = Math.min(last, i + 1), f = j === i ? 0 : p - i;
    shown = Math.round(p);
    paint(heightsOf(i), f ? heightsOf(j) : null, f);
    for (const q of pins) {
      const a = q.of(states[i]), b = q.of(states[j]);
      if (!a && !b) { q.grp.visible = false; continue; }
      const A = a || b, B = b || a, k = lerp(a ? 1 : 0, b ? 1 : 0, f);
      q.grp.visible = k > 0.002; q.grp.scale.setScalar(Math.max(k, 0.002));
      q.grp.position.set(lerp(X(A.price), X(B.price), f), lerp(tops(A), tops(B), f), lerp(Z(siteOf[A.loc].i), Z(siteOf[B.loc].i), f));
      if (q === oursPin) {
        oursLabel.pos.set(q.grp.position.x, q.grp.position.y + 0.32, q.grp.position.z);
        const x1 = q.grp.position.x, x0 = -1.65;
        box.scale.x = Math.max(0.001, x1 - x0); box.position.x = (x0 + x1) / 2; box.position.z = q.grp.position.z;
      }
    }
    return true;
  }
  show(last);
  // At night the islands lie under the moon: cool light from behind, a glint on the water, soft blue sky light.
  let light;
  if (K.dark) {
    light = { sky: '#a7b9e2', ground: '#141a28', hemi: 1.4, sunColor: '#dde7fc', sun: 1.7, pos: V(3.5, 7, -6), fillColor: '#b4c4e4', fill: 0.8, fillPos: V(-5, 3, 6), fog: '#0b1018', fogNear: 10, fogFar: 24 };
    const moon = new THREE.Mesh(new THREE.SphereGeometry(0.42, 24, 16), new THREE.MeshBasicMaterial({ color: '#eef3fb', fog: false }));
    moon.position.copy(light.pos).normalize().multiplyScalar(15); moon.userData.noFit = true; g.add(moon);
  }
  // Works out a state's heights ahead of need (from idle time), newest first, so playing never waits on it.
  const prepare = () => { if (cache.size >= keep) return false; for (let si = last; si >= 0; si--) if (!cache.has(si)) { heightsOf(si); return true; } return false; };
  return { group: g, labels, pick, light, siteOf, show, prepare, n: states.length, states };
}

// ---------- camera ----------
// Turn with one finger, zoom and slide with two (or the wheel), eased so it feels like a real object.
class Orbit {
  constructor(o) { this.goal = { theta: o.theta, phi: o.phi, radius: 6, target: V(0, 0, 0) }; this.cur = { theta: o.theta, phi: o.phi, radius: 6, target: V(0, 0, 0) }; this.lim = { ...o, rMin: 1, rMax: 30 }; this.touched = false; this.autoUntil = 0; }
  touch() { this.touched = true; this.autoUntil = 0; }
  clamp() { const g = this.goal, l = this.lim; g.phi = Math.max(l.phiMin, Math.min(l.phiMax, g.phi)); g.radius = Math.max(l.rMin, Math.min(l.rMax, g.radius)); }
  rotate(dx, dy, h) { this.touch(); this.goal.theta -= dx / h * 2.6; this.goal.phi -= dy / h * 2.6; this.clamp(); }
  zoom(f) { this.touch(); this.goal.radius *= f; this.clamp(); }
  pan(dx, dy, h, cam) { this.touch(); const k = 2 * this.cur.radius * Math.tan(cam.fov * Math.PI / 360) / h; const right = V(1, 0, 0).applyQuaternion(cam.quaternion), up = V(0, 1, 0).applyQuaternion(cam.quaternion); this.goal.target.addScaledVector(right, -dx * k).addScaledVector(up, dy * k); }
  // Frame the whole shape: the nearest distance at which every corner of its box and every label's text is on screen.
  fit(box, W, H, cam, labels) {
    const g = this.goal, tv = Math.tan(cam.fov * Math.PI / 360), th = tv * (W / H);
    const f = V(-Math.sin(g.phi) * Math.sin(g.theta), -Math.cos(g.phi), -Math.sin(g.phi) * Math.cos(g.theta));
    const rt = f.clone().cross(V(0, 1, 0)).normalize(), up = f.clone().negate().cross(rt).normalize();
    const corners = []; for (const x of [box.min.x, box.max.x]) for (const y of [box.min.y, box.max.y]) for (const z of [box.min.z, box.max.z]) corners.push(V(x, y, z));
    const target = box.getCenter(V(0, 0, 0)), rel = p => { const v = p.clone().sub(target); return { a: v.dot(rt), b: v.dot(up), c: v.dot(f) }; };
    let d = Math.max(...corners.map(rel).map(p => Math.max(Math.abs(p.a) / th - p.c, Math.abs(p.b) / tv - p.c)));
    const pad = 10;
    for (let it = 0; it < 14; it++) {
      let x0 = Infinity, x1 = -Infinity, y0 = Infinity, y1 = -Infinity;
      const add = (p, w = 0, h = 0, anchor = 'c') => {
        const r = rel(p), depth = Math.max(0.05, d + r.c);
        const x = (r.a / (depth * th) + 1) / 2 * W, y = (1 - r.b / (depth * tv)) / 2 * H;
        const lx = anchor === 'r' ? x - w : anchor === 'l' ? x : x - w / 2, ly = anchor === 't' ? y - h : anchor === 'b' ? y : y - h / 2;
        x0 = Math.min(x0, lx); x1 = Math.max(x1, lx + w); y0 = Math.min(y0, ly); y1 = Math.max(y1, ly + h);
      };
      corners.forEach(c => add(c));
      labels.forEach(l => add(l.pos, l.w, l.h, l.anchor));
      const need = Math.max((x1 - x0) / (W - 2 * pad), (y1 - y0) / (H - 2 * pad)), cx = (x0 + x1) / 2 - W / 2, cy = (y0 + y1) / 2 - H / 2;
      target.addScaledVector(rt, cx / W * 2 * d * th).addScaledVector(up, -cy / H * 2 * d * tv);
      if (Math.abs(need - 1) < 0.005 && Math.abs(cx) < 0.5 && Math.abs(cy) < 0.5) break;
      d *= Math.pow(need, 0.85);
    }
    g.radius = d; g.target.copy(target); this.lim.rMin = d * 0.3; this.lim.rMax = d * 2.5;
    this.cur.radius = d; this.cur.target.copy(target);
  }
  update(dt, cam) {
    if (!this.touched && !REDUCE && performance.now() < this.autoUntil) this.goal.theta += dt * 0.1;
    const g = this.goal, c = this.cur;
    // Ease towards the goal, and snap onto it once the rest of the way is under a fraction of a
    // pixel: the easing alone never quite arrives, which kept the scene redrawing for seconds.
    const gap = Math.max(Math.abs(g.theta - c.theta), Math.abs(g.phi - c.phi), Math.abs(g.radius - c.radius) / g.radius, c.target.distanceTo(g.target) / g.radius);
    if (gap > 0 && gap < 2e-4) { c.theta = g.theta; c.phi = g.phi; c.radius = g.radius; c.target.copy(g.target); }
    else if (gap > 0) { const k = 1 - Math.exp(-dt * 10); c.theta += (g.theta - c.theta) * k; c.phi += (g.phi - c.phi) * k; c.radius += (g.radius - c.radius) * k; c.target.lerp(g.target, k); }
    cam.position.set(c.target.x + c.radius * Math.sin(c.phi) * Math.sin(c.theta), c.target.y + c.radius * Math.cos(c.phi), c.target.z + c.radius * Math.sin(c.phi) * Math.cos(c.theta));
    cam.lookAt(c.target);
    return gap > 0;
  }
}
const CAM = { theta: -0.45, phi: 0.82, phiMin: 0.2, phiMax: 1.5 };

// ---------- the one scene, kept across tab switches ----------
let renderer = null, camera = null, view = null, lost = false;
const raycaster = new THREE.Raycaster();

function ensureRenderer() {
  if (renderer) return renderer;
  const canvas = document.createElement('canvas');
  renderer = new THREE.WebGLRenderer({ canvas, antialias: true, alpha: true, powerPreference: PHONE ? 'default' : 'high-performance' });
  renderer.setClearColor(0x000000, 0);
  renderer.toneMapping = THREE.NoToneMapping;
  renderer.shadowMap.enabled = true; renderer.shadowMap.type = THREE.PCFSoftShadowMap;
  camera = new THREE.PerspectiveCamera(36, 1, 0.1, 100);
  // The browser can take the drawing context away (a phone short of memory, the
  // app sat in the background). While shown, the page says so and waits for it
  // back; out of sight, everything is dropped and built afresh on the next visit.
  canvas.addEventListener('webglcontextlost', e => { e.preventDefault(); lost = true; if (mounted) mounted.note('The 3D view stopped. Reload the page to bring it back.'); else dropAll(); });
  canvas.addEventListener('webglcontextrestored', () => { lost = false; if (mounted) { mounted.note(''); mounted.needs = true; } });
  return renderer;
}
function disposeScene(w) { w.scene.traverse(o => { o.geometry?.dispose?.(); const m = o.material; if (m) (Array.isArray(m) ? m : [m]).forEach(x => x.dispose()); }); }
function dropAll() {
  if (view) { disposeScene(view); view = null; }
  if (renderer) { try { renderer.dispose(); renderer.forceContextLoss(); } catch (_) {} renderer.domElement.remove(); renderer = null; camera = null; }
  lost = false;
}
// Builds the islands for the offers in hand and the page's current colours.
function makeView(d, K) {
  const built = build(d, K), scene = new THREE.Scene();
  built.group.updateMatrixWorld(true);
  const box = new THREE.Box3();
  built.group.traverse(o => { if (!o.userData.noFit && (o.isMesh || o.isLine)) box.expandByObject(o); });
  for (const l of built.labels) box.expandByPoint(l.pos);
  lights(scene, K, box.getBoundingSphere(new THREE.Sphere()).radius + 0.5, built.light);
  scene.add(built.group);
  const spans = built.labels.map(l => { const s = document.createElement('span'); s.className = l.cls; s.textContent = l.text; if (l.sub) { const sm = document.createElement('small'); sm.textContent = l.sub; s.appendChild(sm); } return s; });
  const orbit = new Orbit(CAM);
  // A first framing without the labels' sizes (measured on the page itself at mount) so the view has a camera before it is shown.
  orbit.fit(box, 360, 400, camera, built.labels);
  return { scene, labels: built.labels, spans, pick: built.pick, orbit, box, siteOf: built.siteOf, show: built.show, prepare: built.prepare, n: built.n, states: built.states, offers: d.key, key: K.key, measured: false };
}
// The scene matches the offers and the theme in hand, or is rebuilt to.
function ensureView(K) {
  if (view && view.offers === data.key && view.key === K.key) return view;
  const keep = view && view.orbit.touched ? view.orbit : null;
  if (view) disposeScene(view);
  view = makeView(data, K);
  if (keep) { view.orbit = keep; }   // the camera the person set stays through a data refresh or a theme change
  return view;
}

// ---------- warm-up from the other tabs ----------
// Each step is one short piece of work; nothing here touches the page. Calling it
// again carries on from wherever it got to, so a call cut short costs nothing.
let warmed = false, warming = null;
export function warm() {
  if (mounted || warmed) return Promise.resolve();
  return warming || (warming = (async () => {
    try {
      if (!data) await fetchOffers('low');
      if (!data.ours || mounted) return;
      await idle(); if (mounted) return;   // the person got there first: mount() has the renderer now
      ensureRenderer(); if (lost) return;
      const w = ensureView(palette());
      await idle(); if (mounted) return;
      // One small frame off-screen compiles every shader, the slowest part of a first frame.
      renderer.setPixelRatio(1); renderer.setSize(96, 96, false);
      w.orbit.update(0, camera); renderer.render(w.scene, camera);
      warmed = true;
    } catch (_) {} finally { warming = null; }
  })());
}
const idle = () => new Promise(r => (window.requestIdleCallback ? requestIdleCallback(r, { timeout: 1500 }) : requestAnimationFrame(() => requestAnimationFrame(r))));
// For a quick look from the console or a test: what is ready.
export const status = () => ({ offers: !!data, built: !!view, warmed, mounted: !!mounted, lost });

// ---------- on the Hetzner page ----------
let mounted = null;
// Where the time slider was left, kept across tab switches; null is the latest check, and
// stays the latest when a new check arrives.
let timeAt = null;
const fmtWhen = t => { const d = new Date(t * 1000), two = n => String(n).padStart(2, '0');
  return d.getDate() + ' ' + d.toLocaleString('en', { month: 'short' }) + ' ' + two(d.getHours()) + ':' + two(d.getMinutes()); };
const PLAY_MS = 3000, REWIND_MS = 700;
// stage: the .h3d card holding .labels, .measure, .tip and .note.
export function mount(stage) {
  if (mounted) mounted.unmount();
  const labelsEl = stage.querySelector('.labels:not(.measure)'), measureEl = stage.querySelector('.measure'), tipEl = stage.querySelector('.tip'), noteEl = stage.querySelector('.note');
  const m = mounted = { stage, needs: true, sel: null, halo: null, raf: 0, ro: null, timer: 0, note: t => { noteEl.textContent = t; noteEl.classList.toggle('on', !!t); } };
  let K = palette();
  const tmp = new THREE.Vector3();

  // Puts the islands on the page: when first shown, and again only when the offers or the theme changed.
  function show() {
    const prev = view, w = ensureView(K);
    if (w === prev && m.shown) return;
    m.shown = true;
    if (!w.measured) {
      // Label sizes come from the page's own styles, so they are measured here, hidden, and the framing redone with them.
      measureEl.replaceChildren(...w.spans); w.labels.forEach((l, i) => { l.w = w.spans[i].offsetWidth; l.h = w.spans[i].offsetHeight; }); measureEl.replaceChildren();
      w.measured = true;
      if (!w.orbit.touched) w.orbit.fit(w.box, stage.clientWidth || 360, stage.clientHeight || 400, camera, w.labels);
    }
    labelsEl.replaceChildren(...w.spans);
    syncTime(w);
    // Islands that arrive after the card was shown (opened straight on the tab) fade in, not pop.
    if (m.fade) { m.fade = false; if (!matchMedia('(prefers-reduced-motion: reduce)').matches)
      for (const el of [renderer.domElement, labelsEl]) el.animate?.([{ opacity: 0 }, { opacity: 1 }], { duration: 180, easing: 'ease-out' }); }
    if (!w.orbit.touched) w.orbit.autoUntil = performance.now() + 7000;
    clearSel();
    m.note(lost ? 'The 3D view stopped. Reload the page to bring it back.' : '');
    m.needs = true;
  }
  function clearSel() { if (m.halo) { m.halo.parent?.remove(m.halo); m.halo = null; } m.sel = null; tipEl.style.display = 'none'; }

  function resize() {
    const w = stage.clientWidth, h = stage.clientHeight; if (!w || !h || !renderer) return;
    // A TV or 4K screen zooms the whole page (tabs.css); the canvas then needs that many more pixels per CSS pixel,
    // or the islands come out blurred.
    renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2) * (stage.currentCSSZoom || 1)); renderer.setSize(w, h, false);
    camera.aspect = w / h; camera.updateProjectionMatrix(); m.needs = true;
    if (view && view.measured && !view.orbit.touched) view.orbit.fit(view.box, w, h, camera, view.labels);
    drawSlider();
  }
  function placeLabels() {
    const w = stage.clientWidth, h = stage.clientHeight, out = [];
    view.labels.forEach((l, i) => {
      tmp.copy(l.pos).project(camera);
      const s = view.spans[i];
      if (tmp.z > 1 || Math.abs(tmp.x) > 1.3 || Math.abs(tmp.y) > 1.3) { s.classList.add('hide'); return; }
      s.classList.remove('hide');
      out.push({ l, s, x: (tmp.x + 1) / 2 * w, y: (1 - tmp.y) / 2 * h });
    });
    // City names never sit on top of each other: neighbours in the same column are eased apart, keeping their order.
    const cities = out.filter(e => e.l.cls.includes('city')).sort((a, b) => a.y - b.y), gap = (view.cityH ||= (cities0 => cities0 ? cities0.s.offsetHeight + 4 : 32)(out.find(e => e.l.cls.includes('city'))));   // two 11px lines and a little air
    for (let k = 0; k < 10; k++) for (let i = 1; i < cities.length; i++) {
      const a = cities[i - 1], b = cities[i];
      if (Math.abs(a.x - b.x) < 96 && b.y - a.y < gap) { const push = (gap - (b.y - a.y)) / 2; a.y -= push; b.y += push; }
    }
    for (const { l, s, x, y } of out) s.style.transform = `translate(${x.toFixed(1)}px,${y.toFixed(1)}px) ${l.anchor === 'r' ? 'translate(-100%,-50%)' : l.anchor === 'l' ? 'translate(0,-50%)' : l.anchor === 't' ? 'translate(-50%,-100%)' : l.anchor === 'b' ? 'translate(-50%,0)' : 'translate(-50%,-50%)'}`;
    if (m.sel) {
      tmp.copy(m.sel.pos).project(camera);
      const x = (tmp.x + 1) / 2 * w, y = (1 - tmp.y) / 2 * h, tw = tipEl.offsetWidth, th = tipEl.offsetHeight;
      tipEl.style.left = Math.max(8, Math.min(w - tw - 8, x - tw / 2)) + 'px';
      tipEl.style.top = (y - th - 18 < 8 ? y + 18 : y - th - 18) + 'px';
    }
  }
  let last = performance.now();
  function loop(t) {
    if (!stage.isConnected) { m.unmount(); return; }   // the tab was left: spa.js swapped the body
    m.raf = requestAnimationFrame(loop);
    const dt = Math.min(0.25, (t - last) / 1000); last = t;   // capped, so a pause in the background is no leap
    if (!view || !renderer || lost || document.hidden) return;
    const timed = stepTime(dt, t);
    const moved = view.orbit.update(dt, camera);
    if (moved || timed || m.needs) { renderer.render(view.scene, camera); placeLabels(); m.needs = false; }
  }

  // ---- the time slider: every check that changed something, oldest on the left ----
  // Dragging blends the islands between the checks either side of the finger; let go and it
  // settles on the nearest. Play runs from wherever it stands to the latest check in 3
  // seconds; from the end it first winds back to the start.
  const hist = stage.closest('.isl')?.querySelector('.hist');
  const H = hist && { play: hist.querySelector('.hplay'), track: hist.querySelector('.htrack'), thumb: hist.querySelector('.hthumb'),
    fill: hist.querySelector('.hrail i'), ticks: hist.querySelector('.hticks'), when: hist.querySelector('.hwhen span') };
  const tl = { pos: 0, goal: 0, drag: null, play: null, n: 0, idx: -1, mode: '', ticks: '' };
  const lastIdx = () => tl.n - 1;
  function syncTime(w) {
    tl.n = w.n;
    tl.pos = tl.goal = timeAt == null ? lastIdx() : Math.min(lastIdx(), Math.round(timeAt));
    tl.play = tl.drag = null; tl.idx = -1; hist?.classList.remove('drag');
    w.show(tl.pos); drawSlider();
    // Every check's terrain worked out in idle time, so playing never waits on it.
    const pre = () => { if (mounted === m && view === w && w.prepare()) idle().then(pre); };
    idle().then(pre);
  }
  function drawSlider() {
    if (!H || !view) return;
    const end = lastIdx(), frac = end > 0 ? tl.pos / end : 1, travel = Math.max(0, H.track.clientWidth - 28);
    hist.classList.toggle('one', end < 1);
    H.thumb.style.transform = `translateX(${(frac * travel).toFixed(1)}px)`;
    H.fill.style.transform = `scaleX(${frac.toFixed(4)})`;
    const idx = Math.round(tl.pos);
    if (idx !== tl.idx) {
      tl.idx = idx;
      const when = idx >= end ? 'Now' : fmtWhen(view.states[idx].t);
      H.when.textContent = when;
      H.track.setAttribute('aria-valuemax', String(Math.max(0, end))); H.track.setAttribute('aria-valuenow', String(idx));
      H.track.setAttribute('aria-valuetext', idx >= end ? 'The latest check' : 'The check of ' + when);
      // The page's deal card follows the check on show (hetzner.html).
      m.stage.dispatchEvent(new CustomEvent('islands:check', { detail: { offers: view.states[idx].offers, t: view.states[idx].t, latest: idx >= end } }));
    }
    const mode = tl.play ? 'pause' : end > 0 && tl.pos >= end - 0.01 ? 'replay' : 'play';
    if (mode !== tl.mode) { tl.mode = mode; H.play.dataset.mode = mode; H.play.setAttribute('aria-label', mode === 'pause' ? 'Pause' : mode === 'replay' ? 'Play the history from the start' : 'Play the history'); }
    const tk = end + '|' + travel;
    if (tk !== tl.ticks) {   // a dot per check, while there is room for them
      tl.ticks = tk;
      const dots = [];
      if (end > 0 && travel / end >= 5) for (let k = 0; k <= end; k++) { const d = document.createElement('i'); d.style.left = (14 + k / end * travel).toFixed(1) + 'px'; dots.push(d); }
      H.ticks.replaceChildren(...dots);
    }
  }
  // One step of the slider per frame; true when the islands moved.
  function stepTime(dt, now) {
    if (!view || tl.n < 2) return false;
    const before = tl.pos;
    if (tl.play) {
      const P = tl.play, e = Math.min(1, (now - P.t0) / P.dur), k = 0.5 - Math.cos(Math.PI * e) / 2;   // eased in and out
      tl.pos = tl.goal = P.from + (P.to - P.from) * k;
      if (e >= 1) tl.play = P.then != null ? { from: tl.pos, to: P.then, t0: now, dur: PLAY_MS } : null;
    } else {
      const goal = tl.drag ? tl.drag.target : tl.goal, gap = goal - tl.pos;
      tl.pos = Math.abs(gap) < 1e-3 ? goal : tl.pos + gap * (1 - Math.exp(-dt * (tl.drag ? 22 : 12)));
    }
    timeAt = !tl.play && !tl.drag && tl.goal >= lastIdx() ? null : tl.goal;
    if (tl.pos === before) { if (tl.mode === 'pause' && !tl.play) drawSlider(); return false; }
    if (Math.round(tl.pos) !== Math.round(before)) clearSel();
    view.show(tl.pos); drawSlider();
    return true;
  }
  if (H) {
    const posAt = x => { const r = H.track.getBoundingClientRect(), travel = r.width - 28; return Math.max(0, Math.min(1, (x - r.left - 14) / travel)) * lastIdx(); };
    H.track.addEventListener('pointerdown', e => {
      if (tl.n < 2) return;
      e.preventDefault(); H.track.setPointerCapture(e.pointerId); H.track.focus({ preventScroll: true });
      tl.play = null; tl.drag = { id: e.pointerId, target: posAt(e.clientX) }; hist.classList.add('drag');
    });
    H.track.addEventListener('pointermove', e => { if (tl.drag && tl.drag.id === e.pointerId) tl.drag.target = posAt(e.clientX); });
    const let_go = e => { if (!tl.drag || tl.drag.id !== e.pointerId) return; tl.goal = Math.round(tl.drag.target); tl.drag = null; hist.classList.remove('drag'); };
    H.track.addEventListener('pointerup', let_go); H.track.addEventListener('pointercancel', let_go);
    H.track.addEventListener('keydown', e => {
      const end = lastIdx(), g = Math.round(tl.goal);
      const to = { ArrowLeft: g - 1, ArrowDown: g - 1, ArrowRight: g + 1, ArrowUp: g + 1, Home: 0, End: end }[e.key];
      if (to == null || end < 1) return;
      e.preventDefault(); tl.play = null; tl.goal = Math.max(0, Math.min(end, to));
    });
    H.play.addEventListener('click', () => {
      const end = lastIdx(), now = performance.now();
      if (end < 1 || !view) return;
      if (tl.play) tl.goal = Math.round(tl.pos), tl.play = null;
      else if (tl.pos >= end - 0.01) tl.play = { from: tl.pos, to: 0, t0: now, dur: REWIND_MS, then: end };
      else tl.play = { from: tl.pos, to: end, t0: now, dur: PLAY_MS };
      tl.drag = null; drawSlider();
    });
    H.play.addEventListener('touchstart', () => {}, { passive: true });
  }

  // Pointer handling: one pointer turns, two pinch and slide; a still tap picks a server.
  const ptrs = new Map(); let tap = null;
  stage.addEventListener('pointerdown', e => {
    if (!view) return;
    stage.setPointerCapture(e.pointerId); ptrs.set(e.pointerId, { x: e.clientX, y: e.clientY }); stage.classList.add('grabbing');
    tap = ptrs.size === 1 ? { x: e.clientX, y: e.clientY, t: performance.now() } : null;
  });
  stage.addEventListener('pointermove', e => {
    const p = ptrs.get(e.pointerId); if (!p || !view) return;
    const h = stage.clientHeight;
    if (ptrs.size === 1) { view.orbit.rotate(e.clientX - p.x, e.clientY - p.y, h); }
    else if (ptrs.size === 2) {
      const [a, b] = [...ptrs.values()], other = a === p ? b : a;
      const d0 = Math.hypot(p.x - other.x, p.y - other.y), d1 = Math.hypot(e.clientX - other.x, e.clientY - other.y);
      if (d0 > 0 && d1 > 0) view.orbit.zoom(d0 / d1);
      view.orbit.pan((e.clientX - p.x) / 2, (e.clientY - p.y) / 2, h, camera);
    }
    if (tap && Math.hypot(e.clientX - tap.x, e.clientY - tap.y) > 6) tap = null;
    p.x = e.clientX; p.y = e.clientY;
  });
  const end = e => {
    if (!ptrs.has(e.pointerId)) return;
    ptrs.delete(e.pointerId); if (!ptrs.size) stage.classList.remove('grabbing');
    if (tap && e.type === 'pointerup' && performance.now() - tap.t < 500) pickAt(e.clientX, e.clientY);
    tap = null;
  };
  stage.addEventListener('pointerup', end); stage.addEventListener('pointercancel', end);
  stage.addEventListener('wheel', e => { if (!view) return; e.preventDefault(); view.orbit.zoom(Math.exp(e.deltaY * 0.0012)); }, { passive: false });
  stage.addEventListener('touchstart', () => {}, { passive: true });

  function pickAt(cx, cy) {
    const r = stage.getBoundingClientRect();
    raycaster.setFromCamera(new THREE.Vector2(((cx - r.left) / r.width) * 2 - 1, -((cy - r.top) / r.height) * 2 + 1), camera);
    const hit = raycaster.intersectObjects(view.pick, false)[0];
    const near = hit && hit.object.userData.nearest(hit.point);
    const was = m.sel && m.sel.o;
    clearSel(); m.needs = true;
    if (!near || near.o === was) return;
    m.sel = { o: near.o, pos: near.pos };
    m.halo = new THREE.Mesh(new THREE.SphereGeometry(near.size, 24, 16), new THREE.MeshBasicMaterial({ color: K.ink, transparent: true, opacity: 0.22, depthWrite: false }));
    m.halo.position.copy(near.pos); m.halo.renderOrder = 9; view.scene.add(m.halo);
    const o = near.o, s = view.siteOf[o.loc], b = document.createElement('b'), row = document.createElement('div');
    b.textContent = o.type; row.className = 'row';
    for (const t of [eur(o.price) + ' a month', o.cores + ' cores', o.memory + ' GB memory', o.disk + ' GB disk', kmTxt(o.km), o.spec + '× our specs']) { const sp = document.createElement('span'); sp.textContent = t; row.appendChild(sp); }
    tipEl.replaceChildren(b, document.createTextNode(' in ' + s.city + (o.ours ? ' (ours)' : '')), row);
    tipEl.style.display = 'block';
  }

  // The offers again: at once (the warm copy may be an hour old), then every ten minutes while the tab is open.
  async function load() {
    try {
      // Offers fetched in the last ten minutes are drawn at once (below) and only refreshed here,
      // so switching to the tab doesn't wait on the network for them; older ones are waited for.
      await fetchOffers('high', !!(data && data.ours && Date.now() - data.at < 600000));
      if (mounted !== m) return;
      if (!data.ours) { m.note('No offers yet: the hourly check has not run.'); return; }
      show();
    } catch (_) { if (mounted === m && !view) m.note('The offers could not be loaded.'); }
  }
  function retheme() { if (mounted !== m) return; K = palette(); if (view) show(); }
  const scheme = matchMedia('(prefers-color-scheme: dark)');
  scheme.addEventListener('change', retheme);
  const onVis = () => { m.needs = true; last = performance.now(); };
  document.addEventListener('visibilitychange', onVis);
  // Leaving the tab: spa.js says so just before its page transition copies the old page. The live
  // canvas gives way to a still picture of its last frame, so the transition shows the islands as
  // they were without copying a live 3D surface, and the loop stops now rather than a frame after
  // the swap. The scene and the renderer stay for the next visit.
  const onLeave = () => {
    if (mounted !== m) return;
    if (renderer && view && !lost) {
      try {
        const live = renderer.domElement, still = document.createElement('canvas');
        still.width = live.width; still.height = live.height;
        renderer.render(view.scene, camera);
        still.getContext('2d').drawImage(live, 0, 0);
        live.replaceWith(still);
      } catch (_) {}
    }
    m.unmount();
  };
  document.addEventListener('spa:leave', onLeave);

  m.unmount = () => {
    if (mounted !== m) return;
    mounted = null;
    cancelAnimationFrame(m.raf); m.ro?.disconnect(); clearInterval(m.timer);
    scheme.removeEventListener('change', retheme); document.removeEventListener('visibilitychange', onVis);
    document.removeEventListener('spa:leave', onLeave);
    clearSel();
    if (renderer) renderer.domElement.remove();   // the scene itself stays, ready for the next visit
    if (lost) dropAll();
  };

  // Go: the canvas into the card, the islands if they are built already, and the latest offers.
  try { ensureRenderer(); } catch (_) { m.note('This browser cannot draw the 3D view.'); return m.unmount; }
  stage.prepend(renderer.domElement);
  m.ro = new ResizeObserver(resize); m.ro.observe(stage); if (hist) m.ro.observe(hist); resize();
  if (data && data.ours) { show(); }
  else m.fade = true;
  if (!data) setTimeout(() => { if (mounted === m && !view) m.note('Loading the islands…'); }, 600);
  load();
  m.timer = setInterval(load, 10 * 60 * 1000);
  m.raf = requestAnimationFrame(loop);
  return m.unmount;
}
