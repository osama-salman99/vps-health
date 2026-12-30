// The Claude plan-usage bar <usage-bar span="18000"> and ring <usage-ring> (further down).
//
// The one definition of the bar every page on the VPS shows for the 5-hour and
// weekly limits: Health's home strip, its Claude tab, and the Sessions page
// (which loads this file through its own server). A page sets the colours with
// --ub-ok, --ub-warn, --ub-bad, --ub-track and --ub-mark, and hands the bar one window of
// the quota reading:
//
//   bar.update({utilization: 0.42, reset: 1793000000})
//
// span is the window's length in seconds. With it the bar also works out the
// pace: usage so far divided by the time the window has been open, carried to
// the end of the window. The bar's colour follows that pace, as the limit rings
// on Health's Claude tab do: green on pace, amber tight, red when the limit would
// run out before the reset (then a turtle also sits at the far end, as a sign to
// slow down). The fill is what is left; a dark mark shows what would be left at
// even use, so a fill short of the mark is usage running ahead of the pace.
(() => {
  if (customElements.get('usage-bar') && customElements.get('usage-ring') && customElements.get('usage-rings')) return;

  // Too early in a window, a few minutes' usage says nothing about the rest of
  // it: 2% in the first minute would "project" to 600%. So the pace is only
  // judged once a twentieth of the window has gone by (15 min of 5 h, 8 h of 7 d).
  const SETTLE = 0.05;

  const until = ts => {
    const s = (ts || 0) - Date.now() / 1000;
    if (s <= 0) return 'now';
    const d = Math.floor(s / 86400), h = Math.floor(s % 86400 / 3600), m = Math.floor(s % 3600 / 60);
    return d ? `${d}d ${h}h` : h ? `${h}h ${m}m` : `${m}m`;
  };

  // How long until the limit runs out at the pace so far, or null when the
  // pace is fine (or there is not enough of the window behind us to judge).
  const runsOutIn = (used, reset, span) => {
    const now = Date.now() / 1000;
    const elapsed = now - (reset - span);
    if (!span || !reset || used <= 0 || used >= 1) return null;
    if (elapsed < span * SETTLE || elapsed > span) return null;
    const rate = used / elapsed;                    // share of the limit per second
    if (rate * span <= 1) return null;              // lands under the limit in time
    const left = (1 - used) / rate;
    return left < reset - now ? left : null;
  };

  // The pace rule, the one definition every page judges a Claude window by (Health's
  // home strip and Claude tab, these bars, Sessions). kind says why:
  // 'over' the limit; 'bad' on pace for more than 120% after the settling stretch;
  // 'warn' on pace for 100-120%; 'fast' a fast start (over 120% with at least the
  // settling stretch's even share already used); 'near' the account's own warning.
  // state is the colour: 'bad' for over and bad, 'warn' for the other three, else ''.
  // now (seconds) defaults to this device's clock; a page with the server's passes it.
  const pace = (w, span, now = Date.now() / 1000) => {
    const used = Math.max(0, (w && w.utilization) || 0);
    const elapsed = span && w && w.reset ? Math.min(1, Math.max(0, 1 - (w.reset - now) / span)) : null;
    const proj = elapsed ? used / elapsed : 0;
    let kind = '';
    if ((w && w.status === 'rejected') || used >= 1) kind = 'over';
    else if (elapsed >= SETTLE && proj > 1.2) kind = 'bad';
    else if (elapsed >= SETTLE && proj >= 1) kind = 'warn';
    else if (elapsed !== null && elapsed < SETTLE && used >= SETTLE && proj > 1.2) kind = 'fast';
    else if (w && w.status === 'allowed_warning') kind = 'near';
    const state = kind === 'over' || kind === 'bad' ? 'bad' : kind ? 'warn' : '';
    return {used, elapsed, proj, state, kind};
  };

  // A side-on turtle, facing the end of the bar: shell, head, two feet.
  const TURTLE = '<svg viewBox="0 0 16 10" aria-hidden="true">'
    + '<path d="M1.5 7.2C1.5 3.6 4 1.2 7 1.2s5.5 2.4 5.5 6z"/>'
    + '<circle cx="13.9" cy="5.6" r="1.7"/>'
    + '<rect x="3" y="7.2" width="2.2" height="2.3" rx=".9"/>'
    + '<rect x="9" y="7.2" width="2.2" height="2.3" rx=".9"/></svg>';

  const CSS = `
    :host{display:block;min-width:36px;
      --_track:var(--ub-track,rgba(127,127,127,.16));
      --_ok:var(--ub-ok,#34c759);--_warn:var(--ub-warn,#f5a524);--_bad:var(--ub-bad,#f04438)}
    .t{position:relative;height:var(--ub-height,10px);border-radius:999px;
      background:var(--_track);overflow:hidden}
    .f{position:absolute;inset:0 auto 0 0;width:0;border-radius:inherit;background:var(--_ok);
      transition:width .5s ease,background .3s ease}
    .f.y{background:var(--_warn)} .f.r{background:var(--_bad)}
    /* The even-use mark, the same ink as the mark on the Claude tab's rings, so it
       reads on the track and on any fill colour. A page may pass its own ink. */
    .m{position:absolute;top:0;bottom:0;width:2px;margin-left:-1px;background:var(--ub-mark,#12241a)}
    @media (prefers-color-scheme:dark){.m{background:var(--ub-mark,#f2f7f3)}}
    .m[hidden]{display:none}
    /* Inset from the end by the same gap above and below it, so it sits in the
       rounded end rather than against it. */
    .k{position:absolute;top:1px;bottom:1px;right:4px;display:flex;align-items:center;
      color:var(--_warn)}
    .k[hidden]{display:none}
    .k svg{height:100%;max-height:8px;width:auto;fill:currentColor}
    /* Once the fill reaches the turtle it would vanish into a bar of its own
       colour, so it takes the track's colour instead and reads as a cut-out. */
    .k.on{color:var(--ub-on-fill,rgba(0,0,0,.55))}
    @media (prefers-reduced-motion:reduce){.f{transition:none}}`;

  class UsageBar extends HTMLElement {
    static until = until;
    static runsOutIn = runsOutIn;
    static pace = pace;

    constructor() {
      super();
      const root = this.attachShadow({mode: 'open'});
      root.innerHTML = `<style>${CSS}</style><div class="t"><div class="f"></div><i class="m" hidden></i>`
        + `<span class="k" hidden>${TURTLE}</span></div>`;
      [this._t] = root.querySelectorAll('.t');
      this._f = root.querySelector('.f');
      this._k = root.querySelector('.k');
      this._m = root.querySelector('.m');
      this._w = null;
    }

    connectedCallback() {
      // The pace changes with the clock, not only with new readings, so it is
      // checked again every minute between updates.
      this._tick = setInterval(() => this._w && this.update(this._w), 60000);
    }
    disconnectedCallback() { clearInterval(this._tick); }

    update(w) {
      this._w = w || {};
      const used = Math.max(0, this._w.utilization || 0);
      // The bar shows what is left, emptying as the limit is used, like the
      // figure beside it and the rings on the Claude tab.
      const pct = Math.max(0, 100 - 100 * used);
      this._f.style.width = pct.toFixed(1) + '%';
      const span = Number(this.getAttribute('span'));
      const p = pace(this._w, span);
      this._f.className = 'f' + (p.state === 'bad' ? ' r' : p.state === 'warn' ? ' y' : '');
      this._m.hidden = p.elapsed === null;
      // Kept clear of the rounded ends, where it would read as a cap rather than a mark.
      if (p.elapsed !== null) this._m.style.left = `clamp(5px, ${(100 - 100 * p.elapsed).toFixed(1)}%, calc(100% - 5px))`;

      const left = runsOutIn(used, this._w.reset, span);
      this._k.hidden = left === null;
      if (left === null) { this.removeAttribute('title'); return; }
      const msg = `At this pace the limit runs out in ${until(Date.now() / 1000 + left)}`
        + `, before it resets in ${until(this._w.reset)}`;
      this.title = msg;
      this._k.setAttribute('aria-label', msg);
      // Covered once the fill passes the turtle's left edge.
      const tw = this._t.clientWidth, kw = this._k.offsetWidth + 4;
      this._k.classList.toggle('on', tw > 0 && pct / 100 * tw > tw - kw);
    }
  }

  // The Claude plan-usage ring: <usage-ring name="Weekly" span="604800">.
  //
  // The one definition of the limit rings: Health's Claude tab and the Sessions
  // page. The ring reads like a clock: marks for each hour (5-hour) or day (a week)
  // of the window, and a hand that turns clockwise from the top as the window goes
  // by. The arc is what is left of the limit, running from where use has got to on
  // round to the top, so it shrinks clockwise too: the hand on the arc is use behind
  // the clock, the hand short of it is use running ahead. The arc's colour is the
  // pace rule above (green, amber tight, red when the limit would run out before the
  // reset). Under the ring what is left, then the window's name as a pill in the
  // ring's colour (green on pace, amber tight, red running out),
  // and when it resets: a countdown for windows under a day, a weekday and time
  // (the phone's own time zone) for the rest. A page sets the colours with --ur-ok, --ur-warn,
  // --ur-bad, --ur-track, --ur-tick (the hand), --ur-gap (the card behind, the
  // hand's centre), --ur-ink, --ur-soft, --ur-faint, --ur-ok-ink, --ur-ok-bg, --ur-warn-ink,
  // --ur-warn-bg, --ur-bad-ink, --ur-bad-bg, the number's face with --ur-font and size with --ur-v, the
  // reset time's size with --ur-t, and hands it
  // one window of the quota reading (null: no reading, shown as a dash):
  //
  //   ring.update({utilization: 0.42, reset: 1793000000}, now)
  function RING() {
    if (customElements.get('usage-ring')) return;
    const R = 29, C = 2 * Math.PI * R, HR0 = R - 6.4, HR1 = R - 4.6;
    const ICON = {
      clock: '<circle cx="8" cy="8" r="6"/><path d="M8 4.8V8l2.2 1.4"/>',
      bang: '<path d="M8 3v6.5M8 12.6v.1"/>',
      check: '<path d="M3.5 8.5l3 3 6-7"/>',
      wait: '<path d="M4.5 2h7M4.5 14h7M5.5 2c0 3.5 5 3.5 5 6s-5 2.5-5 6M10.5 2c0 3.5-5 3.5-5 6"/>',
    };
    const WORD = {over: 'over limit', bad: 'runs out early', warn: 'tight', fast: 'fast start', near: 'near limit'};
    const dur = sec => {
      sec = Math.max(0, Math.round(sec));
      const d = Math.floor(sec / 86400), h = Math.floor(sec % 86400 / 3600), m = Math.floor(sec % 3600 / 60), s = sec % 60;
      return d ? `${d}d ${h}h` : h ? `${h}h ${m}m` : m ? `${m}m${m < 10 && s ? ' ' + s + 's' : ''}` : `${s}s`;
    };
    const short = s => s >= 86400 ? Math.floor(s / 86400) + 'd' : s >= 3600 ? Math.floor(s / 3600) + 'h' : Math.max(1, Math.floor(s / 60)) + 'm';
    const dayTime = ts => new Date(ts * 1000).toLocaleString('en-GB',
      {weekday: 'short', hour: '2-digit', minute: '2-digit', hour12: false}).replace(',', '');
    // The hand turns by a number that only paints. Turned by transform, the browser gives it (and what lies over it) a
    // drawing of its own while it runs and throws that away after, and a tablet shows the ring without it for a frame.
    try { window.CSS.registerProperty({name: '--ur-turn', syntax: '<angle>', inherits: false, initialValue: '0deg'}); } catch (e) { /* known already */ }
    const CSS = `
      :host{display:flex;flex-direction:column;align-items:center;gap:3px;min-width:0;
        --_ok:var(--ur-ok,#34c759);--_warn:var(--ur-warn,#f5a524);--_bad:var(--ur-bad,#f04438);
        --_ink:var(--ur-ink,currentColor);--_soft:var(--ur-soft,currentColor);--_faint:var(--ur-faint,currentColor)}
      .dial{position:relative;width:78px;height:78px;margin-bottom:2px}
      svg.d{position:absolute;inset:0;width:100%;height:100%;transform:rotate(-90deg);overflow:visible}
      .d circle{fill:none;stroke-width:6}
      .tr{stroke:var(--ur-track,rgba(127,127,127,.2))}
      /* Mirrored, so the arc runs back from the top: it ends at 12 and its start moves clockwise. */
      .fg{stroke:var(--_ok);stroke-linecap:round;transform:scaleY(-1);transform-origin:34px 34px;
        transition:stroke-dashoffset .6s cubic-bezier(.2,.8,.2,1)}
      :host(.warn) .fg{stroke:var(--_warn)} :host(.bad) .fg{stroke:var(--_bad)}
      /* The hand: how far through the window the clock is, which is where use would
         have got to at an even pace. */
      .hd{transform-origin:34px 34px;transform:rotate(var(--ur-turn));transition:--ur-turn .6s cubic-bezier(.2,.8,.2,1)}
      .hd line{stroke:var(--ur-tick,currentColor);stroke-width:2.2;stroke-linecap:round}
      .hd circle{fill:var(--ur-tick,currentColor)} .hd .hc{fill:var(--ur-gap,transparent)}
      /* Where each hour (a 5-hour window) or day (a week) of the window begins: small
         marks just inside the ring, like a clock face's. */
      .hr line{stroke:var(--ur-hour,var(--_faint));stroke-width:1.4;stroke-linecap:round;opacity:.75}
      .v{display:flex;align-items:baseline;justify-content:center;gap:4px;line-height:1.2}
      .v b{font-family:var(--ur-font,inherit);font-size:var(--ur-v,17px);font-weight:700;letter-spacing:-.02em;
        color:var(--_ink);font-variant-numeric:tabular-nums}
      .v small{font-size:11px;font-weight:600;color:var(--_faint)}
      :host(.warn) .v b{color:var(--ur-warn-ink,var(--_warn))} :host(.bad) .v b{color:var(--ur-bad-ink,var(--_bad))}
      :host(.none) .v b{color:var(--_faint)}
      .chip{display:inline-flex;align-items:center;gap:4px;padding:0;border-radius:999px;font-size:var(--ur-t,12px);
        font-weight:600;white-space:nowrap;font-variant-numeric:tabular-nums;color:var(--_soft);max-width:100%;flex:none}
      .chip[hidden]{display:none}
      .chip svg{width:13px;height:13px;flex:none;fill:none;stroke:currentColor;stroke-width:1.6;
        stroke-linecap:round;stroke-linejoin:round;display:block;color:var(--_faint)}
      .chip>span{min-width:0;overflow:hidden;text-overflow:ellipsis}
      /* The same height with or without its warning pill, so every ring's name and
         reset time sit on one line. */
      .rl{font-size:13px;line-height:19px;padding-block:3px}
      .rl svg{display:none}
      .rl.good,.rl.warn,.rl.bad{padding:3px 8px 3px 6px}
      .rl.good svg,.rl.warn svg,.rl.bad svg{display:block;color:inherit}
      .rl.good{color:var(--ur-ok-ink,var(--_ok));background:var(--ur-ok-bg,rgba(52,199,89,.15))}
      .rl.warn{color:var(--ur-warn-ink,var(--_warn));background:var(--ur-warn-bg,rgba(245,165,36,.15))}
      .rl.bad{color:var(--ur-bad-ink,var(--_bad));background:var(--ur-bad-bg,rgba(240,68,56,.15))}
      /* The reset time has under 100px on a 360px phone: a tight gap keeps "Mon 04:44" whole. */
      .rs{gap:3px;letter-spacing:-.01em}
      .rs svg{width:12px;height:12px}
      .tx{display:contents}
      /* Side by side, set by the row when each ring has the room (<usage-rings fit>): the dial on
         the left and what is left, the name and the reset stacked beside it, so a wide card is
         one ring's height instead of mostly empty. */
      :host([side]){flex-direction:row;justify-content:center;gap:14px}
      :host([side]) .dial{margin:0;flex:none}
      :host([side]) .tx{display:flex;flex-direction:column;align-items:flex-start;gap:3px;min-width:0}
      :host([side]) .v{justify-content:flex-start}
      @media (prefers-reduced-motion:reduce){.fg,.hd{transition:none}}`;

    class UsageRing extends HTMLElement {
      // A small ring for a folded summary (Sessions' heading), drawn like the big one: the arc is
      // what is left and ends at the top. Rotate the svg -90deg; style .t (track) and .f (arc).
      static mini(left) {
        const c = 2 * Math.PI * 7;
        return '<svg viewBox="0 0 18 18" aria-hidden="true"><circle class="t" cx="9" cy="9" r="7"/>'
          + (left > 0 ? `<circle class="f" cx="9" cy="9" r="7" transform="translate(0 18) scale(1 -1)" `
            + `stroke-dasharray="${c.toFixed(2)}" stroke-dashoffset="${(c * (1 - left / 100)).toFixed(2)}"/>` : '')
          + '</svg>';
      }
      constructor() {
        super();
        const root = this.attachShadow({mode: 'open'});
        root.innerHTML = `<style>${CSS}</style><div class="dial"><svg class="d" viewBox="0 0 68 68" aria-hidden="true">`
          + `<circle class="tr" cx="34" cy="34" r="${R}"/><circle class="fg" cx="34" cy="34" r="${R}" `
          + `stroke-dasharray="${C.toFixed(2)} ${C.toFixed(2)}" stroke-dashoffset="${C.toFixed(2)}"/>`
          + `<g class="hr"></g><g class="hd"><line x1="34" y1="34" x2="${34 + R - 5}" y2="34"/>`
          + `<circle cx="34" cy="34" r="3"/><circle class="hc" cx="34" cy="34" r="1.2"/></g></svg></div>`
          + `<div class="tx"><div class="v"><b></b><small></small></div>`
          + `<span class="chip rl"><svg viewBox="0 0 16 16" aria-hidden="true"></svg><span></span></span>`
          + `<span class="chip rs" hidden><svg viewBox="0 0 16 16" aria-hidden="true">${ICON.clock}</svg><span></span></span></div>`;
        this._fg = root.querySelector('.fg');
        this._hd = root.querySelector('.hd');
        this._hr = root.querySelector('.hr');
        [this._b, this._small] = root.querySelector('.v').children;
        [this._rl, this._rs] = root.querySelectorAll('.chip');
        this._w = undefined;
      }

      connectedCallback() {
        // The pace and the countdown move with the clock, so they are redrawn every
        // minute between readings, like the bar's.
        this._tick = setInterval(() => this._w !== undefined && this.update(this._w), 60000);
      }
      disconnectedCallback() { clearInterval(this._tick); }

      update(w, now = Date.now() / 1000) {
        this._w = w;
        const name = this.getAttribute('name') || '', span = Number(this.getAttribute('span'));
        const ok = !!w && w.utilization !== undefined;
        // One mark per hour of a window under a day, one per day of a longer one.
        const n = !span ? 0 : Math.round(span / (span < 86400 ? 3600 : 86400));
        if (this._hr.dataset.n !== String(n)) {
          this._hr.dataset.n = n;
          this._hr.innerHTML = n > 1 && n <= 24 ? Array.from({length: n}, (_, k) => {
            const a = k / n * 2 * Math.PI, c = Math.cos(a), s = Math.sin(a), f = v => v.toFixed(2);
            return `<line x1="${f(34 + HR0 * c)}" y1="${f(34 + HR0 * s)}" x2="${f(34 + HR1 * c)}" y2="${f(34 + HR1 * s)}"/>`;
          }).join('') : '';
        }
        const p = ok ? pace(w, span, now) : null;
        const lv = p ? p.state : '';
        for (const k of ['warn', 'bad']) this.classList.toggle(k, lv === k);
        this.classList.toggle('none', !ok);
        const left = ok ? Math.max(0, 100 - 100 * p.used) : 0;
        this._b.textContent = ok ? Math.round(left) + '%' : '—';
        this._small.textContent = ok ? 'left' : 'no data';
        this._fg.setAttribute('stroke-dashoffset', (C * (1 - left / 100)).toFixed(2));
        this._fg.style.opacity = left > 0.5 ? '' : '0';
        const hand = ok && w.reset && p.elapsed !== null;
        // The hand points elapsed of the way round, clockwise from the top.
        if (hand) this._hd.style.setProperty('--ur-turn', (p.elapsed * 360).toFixed(2) + 'deg');
        this._hd.style.display = hand ? '' : 'none';
        // The name is a pill in the ring's colour: green on pace, amber tight, red
        // running out. With no reading it stays plain.
        const pill = !ok ? '' : lv || 'good';
        this._rl.className = 'chip rl' + (pill ? ' ' + pill : '');
        this._rl.firstChild.innerHTML = pill ? ICON[pill === 'bad' ? 'bang' : pill === 'warn' ? 'wait' : 'check'] : '';
        this._rl.lastChild.textContent = name;
        if (pill) this._rl.title = lv ? WORD[p.kind] : 'on pace'; else this._rl.removeAttribute('title');
        if (ok) {
          const stale = w.checked && now - w.checked > 300 ? `, checked ${short(now - w.checked)} ago` : '';
          this.title = `The hand: ${Math.round((p.elapsed || 0) * 100)}% of the window gone; on pace for `
            + `${p.proj > 1 ? '100%+' : Math.round(100 * p.proj) + '%'} used${stale}`;
        } else this.removeAttribute('title');
        // When it resets, right under its name.
        this._rs.hidden = !(ok && w.reset);
        if (ok && w.reset) {
          const until = w.reset - now, soon = span < 86400;
          this._rs.lastChild.textContent = until <= 0 ? 'resetting' : soon ? 'in ' + dur(until) : dayTime(w.reset);
          this._rs.title = 'Resets ' + (soon ? 'in ' + dur(until) : dayTime(w.reset));
        }
      }
    }
    customElements.define('usage-ring', UsageRing);
  }

  // <usage-rings>: the whole row, one ring per limit, as every page that shows the rings has
  // it (Health's Claude tab, Sessions): which limits, in which order, named and timed how, and
  // how each one fares. A page hands it the whole reading and sets only the row's spacing:
  //
  //   row.update(limits, now)
  //
  // <usage-rings fit> also lays each ring out side by side (dial, then its words) whenever every
  // ring has SIDE px of the row, and spreads the row over the whole width; without fit the row
  // keeps the stacked rings under a 520px cap (Health's Claude tab).
  //
  // Then row.windows says, per limit in the row's order, {key, name, span, ok, state, left}
  // (state '', 'warn' or 'bad'; left the whole percent left), and row.worst the worst state.
  // A page draws what only it has (Health's tint, Sessions' small rings) from those.
  function ROW() {
    if (customElements.get('usage-rings')) return;
    const LIMITS = L => [
      {key: '5h', name: '5-hour', span: 18000, lim: L.five_h},
      {key: '7d', name: 'Weekly', span: 604800, lim: L.seven_d},
      ...(L.models || []).map(m => ({key: 'm:' + m.name, name: m.name, span: 604800, lim: m})),
    ];

    class UsageRings extends HTMLElement {
      constructor() {
        super();
        this.windows = []; this.worst = '';
        // The row's own layout, as :host so a page's rule wins: a page sets only the spacing. (In the
        // element, not a page-wide style: Health's tabs swap the head, which would take it away.)
        this.attachShadow({mode: 'open'}).innerHTML = '<style>:host{display:grid;align-items:start;gap:4px;'
          + 'max-width:520px;margin-inline:auto}:host([fit]){max-width:none}</style><slot></slot>';
      }

      connectedCallback() {
        if (!this.hasAttribute('fit') || typeof ResizeObserver === 'undefined') return;
        this._ro = new ResizeObserver(() => this._fit());
        this._ro.observe(this);
      }
      disconnectedCallback() { if (this._ro) this._ro.disconnect(); }

      // Side by side only when the dial, a gap and the widest words ("in 4h 53m", a name pill)
      // fit in each ring's share of the row.
      _fit() {
        const n = this.children.length;
        const side = this.hasAttribute('fit') && n > 0 && this.clientWidth / n >= UsageRings.SIDE;
        for (const el of this.children) el.toggleAttribute('side', side);
      }

      update(L, now = Date.now() / 1000) {
        L = L || {};
        const read = L.fetched > 0;
        this.windows = LIMITS(L).map(w => {
          const ok = read && !!w.lim && w.lim.utilization !== undefined;
          const p = ok ? pace(w.lim, w.span, now) : null;
          return {key: w.key, name: w.name, span: w.span, lim: ok ? w.lim : null, ok,
            state: p ? p.state : '', left: p ? Math.round(Math.max(0, 100 - 100 * p.used)) : 0};
        });
        this.worst = this.windows.some(w => w.state === 'bad') ? 'bad' : this.windows.some(w => w.state) ? 'warn' : '';
        this.style.gridTemplateColumns = `repeat(${this.windows.length}, minmax(0,1fr))`;
        const have = new Map([...this.children].map(el => [el.dataset.key, el]));
        this.windows.forEach((w, i) => {
          let el = have.get(w.key);
          if (el) have.delete(w.key);
          else { el = document.createElement('usage-ring'); el.dataset.key = w.key; }
          el.setAttribute('name', w.name);
          el.setAttribute('span', String(w.span));
          if (this.children[i] !== el) this.insertBefore(el, this.children[i] || null);
          el.update(w.lim, now);
          if (!w.ok) el.title = L.err || 'probe pending…';
        });
        for (const el of have.values()) el.remove();
        this._fit();
      }
    }
    UsageRings.SIDE = 190;
    customElements.define('usage-rings', UsageRings);
  }

  if (!customElements.get('usage-bar')) customElements.define('usage-bar', UsageBar);
  RING();
  ROW();
})();
