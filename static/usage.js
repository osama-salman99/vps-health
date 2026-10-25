// The Claude plan-usage bar: <usage-bar span="18000">.
//
// The one definition of the bar every page on the VPS shows for the 5-hour and
// weekly limits: Health's home strip, its Claude tab, and the Sessions page
// (which loads this file through its own server). A page sets the colours with
// --ub-ok, --ub-warn, --ub-bad and --ub-track, and hands the bar one window of
// the quota reading:
//
//   bar.update({utilization: 0.42, reset: 1793000000})
//
// span is the window's length in seconds. With it the bar also works out the
// pace: usage so far divided by the time the window has been open, carried to
// the end of the window. If that runs past the limit before the reset, a turtle
// sits at the far end of the bar, as a sign to slow down.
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

    constructor() {
      super();
      const root = this.attachShadow({mode: 'open'});
      root.innerHTML = `<style>${CSS}</style><div class="t"><div class="f"></div>`
        + `<span class="k" hidden>${TURTLE}</span></div>`;
      [this._t] = root.querySelectorAll('.t');
      this._f = root.querySelector('.f');
      this._k = root.querySelector('.k');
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
      this._f.className = 'f' + (pct >= 85 ? ' r' : pct >= 60 ? ' y' : '');

      const left = runsOutIn(used, this._w.reset, Number(this.getAttribute('span')));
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
  customElements.define('usage-bar', UsageBar);
})();
