// The Claude plan-usage bar: <usage-bar span="18000">.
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
// run out before the reset. A dark mark shows where the fill would be at even
// use, so the gap between fill and mark is how far ahead or behind the pace is.
// When the limit would run out early, the bar's tooltip says when.
(() => {
  if (customElements.get('usage-bar')) return;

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

  // The pace state, by the same rules as the rings on Health's Claude tab:
  // 'bad' over the limit or on pace for more than 120% after the settling stretch;
  // 'warn' on pace for 100-120%, a fast start (over 120% with at least the
  // settling stretch's even share already used), or the account's own warning.
  const pace = (w, span) => {
    const used = Math.max(0, (w && w.utilization) || 0);
    const now = Date.now() / 1000;
    const elapsed = span && w && w.reset ? Math.min(1, Math.max(0, 1 - (w.reset - now) / span)) : null;
    const proj = elapsed ? used / elapsed : 0;
    let state = '';
    if ((w && w.status === 'rejected') || used >= 1) state = 'bad';
    else if (elapsed >= SETTLE && proj > 1.2) state = 'bad';
    else if (elapsed >= SETTLE && proj >= 1) state = 'warn';
    else if (elapsed !== null && elapsed < SETTLE && used >= SETTLE && proj > 1.2) state = 'warn';
    else if (w && w.status === 'allowed_warning') state = 'warn';
    return {used, elapsed, proj, state};
  };

  const CSS = `
    :host{display:block;min-width:36px;
      --_track:var(--ub-track,rgba(127,127,127,.16));
      --_ok:var(--ub-ok,#34c759);--_warn:var(--ub-warn,#f5a524);--_bad:var(--ub-bad,#f04438)}
    .w{position:relative}
    .t{position:relative;height:var(--ub-height,10px);border-radius:999px;
      background:var(--_track);overflow:hidden}
    .f{position:absolute;inset:0 auto 0 0;width:0;border-radius:inherit;background:var(--_ok);
      transition:width .5s ease,background .3s ease}
    .f.y{background:var(--_warn)} .f.r{background:var(--_bad)}
    /* The even-use mark, the same ink as the mark on the Claude tab's rings, so it
       reads on the track and on any fill colour. A page may pass its own ink. It
       stands a little proud of the bar, so it still shows at its true place inside
       the rounded ends (2% into a week is inside the curve). */
    .m{position:absolute;top:-2px;bottom:-2px;width:2px;margin-left:-1px;border-radius:1px;
      background:var(--ub-mark,#12241a)}
    @media (prefers-color-scheme:dark){.m{background:var(--ub-mark,#f2f7f3)}}
    .m[hidden]{display:none}
    @media (prefers-reduced-motion:reduce){.f{transition:none}}`;

  class UsageBar extends HTMLElement {
    static until = until;
    static runsOutIn = runsOutIn;
    static pace = pace;

    constructor() {
      super();
      const root = this.attachShadow({mode: 'open'});
      root.innerHTML = `<style>${CSS}</style><div class="w"><div class="t"><div class="f"></div></div>`
        + `<i class="m" hidden></i></div>`;
      this._f = root.querySelector('.f');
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
      const pct = Math.min(100, 100 * used);
      this._f.style.width = pct.toFixed(1) + '%';
      const span = Number(this.getAttribute('span'));
      const p = pace(this._w, span);
      this._f.className = 'f' + (p.state === 'bad' ? ' r' : p.state === 'warn' ? ' y' : '');
      this._m.hidden = p.elapsed === null;
      if (p.elapsed !== null) this._m.style.left = `clamp(1px, ${(100 * p.elapsed).toFixed(1)}%, calc(100% - 1px))`;

      const left = runsOutIn(used, this._w.reset, span);
      if (left === null) { this.removeAttribute('title'); return; }
      this.title = `At this pace the limit runs out in ${until(Date.now() / 1000 + left)}`
        + `, before it resets in ${until(this._w.reset)}`;
    }
  }
  customElements.define('usage-bar', UsageBar);
})();
