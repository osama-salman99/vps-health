package deploys

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/osama-salman99/vps-health/authz"

	"github.com/osama-salman99/vps-health/site"
)

// ---------- public fleet status ----------
//
// A deliberately minimal, unauthenticated, CORS-enabled snapshot for the
// launcher at the domain itself: per public-facing service, a stable id, its URL, and
// whether it is up right now. No repo/tag/deploy internals leave the building,
// and services without a PublicURL (internal-only units) are omitted entirely.
// Disabled services (enabled:false) are omitted too — a unit that was switched
// off on purpose is not "down", so it must not appear on the launcher or count
// against it.

func fleetOrigin() string { return site.URL("", "") }

var (
	fleetMu   sync.Mutex
	fleetBody []byte
	fleetAt   time.Time
)

// HandleFleet answers the launcher's health poll. It is registered as public in
// main.go — one of the two public data routes (the other is HandleServices).
func HandleFleet(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", fleetOrigin())
	w.Header().Set("Vary", "Origin")
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=15")

	// Probing every service on every hit would let a refresh loop spawn a burst of
	// health checks; a short memo keeps it to one sweep per ~10s no matter the traffic.
	fleetMu.Lock()
	body, age := fleetBody, time.Since(fleetAt)
	fleetMu.Unlock()
	if body == nil || age > 10*time.Second {
		body = buildFleet()
		fleetMu.Lock()
		fleetBody, fleetAt = body, time.Now()
		fleetMu.Unlock()
	}
	w.Write(body)
}

func buildFleet() []byte {
	type svc struct {
		ID  string `json:"id"`
		URL string `json:"url"`
		Up  bool   `json:"up"`
	}

	var pub []Service
	for _, s := range Get().Services {
		if s.PublicURL != "" && s.Enabled {
			pub = append(pub, s)
		}
	}

	units := make([]string, 0, len(pub))
	for _, s := range pub {
		if s.Unit != "" {
			units = append(units, s.Unit)
		}
	}
	states := unitStates(units)

	list := make([]svc, len(pub))
	var wg sync.WaitGroup
	for i, s := range pub {
		wg.Add(1)
		go func(i int, s Service) {
			defer wg.Done()
			// Judge on what there is to judge: a systemd unit must be active, a
			// health URL must answer. A pure static site (no unit, no health — e.g.
			// osmosis-index, served straight from Caddy) has nothing to fail, so it
			// counts as up rather than being falsely reported down.
			up := true
			if s.Unit != "" {
				up = stateFromMap(s, states) == "active"
			}
			if up && s.HealthURL != "" {
				up = httpOK(s.HealthURL)
			}
			list[i] = svc{ID: s.Name, URL: s.PublicURL, Up: up}
		}(i, s)
	}
	wg.Wait()

	upN := 0
	for _, x := range list {
		if x.Up {
			upN++
		}
	}
	b, _ := json.Marshal(struct {
		TS       int64 `json:"ts"`
		Up       int   `json:"up"`
		Down     int   `json:"down"`
		Services []svc `json:"services"`
	}{time.Now().Unix(), upN, len(list) - upN, list})
	return b
}

// HandleServices reports which public-facing services are switched on. Unlike
// HandleFleet it does NO health probing and hides nothing — it lists every
// service that has a PublicURL together with its enabled/disabled state, so a
// consumer can tell "intentionally off" apart from "down" (HandleFleet already
// omits the disabled ones, so on its own it cannot make that distinction).
// Public and CORS-enabled, same as the fleet route; no deploy internals leak.
func HandleServices(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", fleetOrigin())
	w.Header().Set("Vary", "Origin")
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=15")

	type svc struct {
		ID      string `json:"id"`
		URL     string `json:"url"`
		Enabled bool   `json:"enabled"`
	}
	var list []svc
	for _, s := range Get().Services {
		if s.PublicURL == "" {
			continue
		}
		list = append(list, svc{ID: s.Name, URL: s.PublicURL, Enabled: s.Enabled})
	}
	b, _ := json.Marshal(struct {
		TS       int64 `json:"ts"`
		Services []svc `json:"services"`
	}{time.Now().Unix(), list})
	w.Write(b)
}

// unitStates reads the active-state of many units in ONE `systemctl is-active`
// call. A page render must never fork one child per service: the config page
// polls /api/status every 15s, and with ~15 configured units that is ~15
// systemctl processes spawned at once inside vps-health's ~128 MB cgroup. The
// metrics package already learnt (services.go) that the kernel then OOM-kills
// some of those children, whose empty output reads back as "unknown" and looks
// exactly like an outage — periodic, self-inflicted, on the highest-blast-radius
// service. `is-active u1 u2 …` prints one state per line, in order, on stdout
// regardless of exit code; a missing/empty line maps to "unknown", matching the
// single-unit fallback. Static sites (empty Unit) are not queried — the caller
// maps those to "n/a".
func unitStates(units []string) map[string]string {
	m := make(map[string]string, len(units))
	if len(units) == 0 {
		return m
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, "systemctl", append([]string{"is-active"}, units...)...).Output()
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	for i, u := range units {
		st := ""
		if i < len(lines) {
			st = strings.TrimSpace(lines[i])
		}
		if st == "" {
			st = "unknown"
		}
		m[u] = st
	}
	return m
}

// stateFromMap resolves a service's unit state from a map built by unitStates,
// mirroring unitState's "n/a" for unit-less services and "unknown" for a unit we
// somehow have no reading for.
func stateFromMap(s Service, states map[string]string) string {
	if s.Unit == "" {
		return "n/a"
	}
	if st, ok := states[s.Unit]; ok {
		return st
	}
	return "unknown"
}

// retryDelays are the waits before each retry after the first attempt fails:

func httpOK(url string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode < 500
}

// Who may use which route is decided in package authz, where every route is registered.
// What stays here: sign-out, and the same-origin check the mutating handlers make.

// sameOriginOnly refuses a browser cross-context request to a state-mutating route
// and reports whether the request may proceed. The SSO cookie is SameSite=Lax, which
// blocks true third-party requests but NOT same-site ones — and a public page on the same
// domain is same-site with the admin surfaces, so a script or an XSS on
// any page under the domain could fire a request here with the Lax cookie attached. A
// "simple" POST whose target rides in the URL path (e.g. /api/redeploy/<svc>, body
// ignored) triggers no CORS preflight, so Lax alone does not protect it. The config
// page's own fetches are Sec-Fetch-Site: same-origin and non-browser callers send no
// such header — both still pass; only a browser same-site/cross-site request is refused.
// An older browser that leaves Sec-Fetch-Site out still names its page in Origin, so a
// foreign (or "null") Origin is refused too.
// (Applied to mutating routes only, never to GET: same-site top-level navigations —
// clicking through to Health from the launcher — are legitimate.)
func sameOriginOnly(w http.ResponseWriter, r *http.Request) bool {
	sfs := r.Header.Get("Sec-Fetch-Site")
	if (sfs != "" && sfs != "same-origin") || (sfs == "" && foreignOrigin(r)) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return false
	}
	return true
}

// foreignOrigin reports whether the request names a page on another host as its origin.
func foreignOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil || u.Hostname() == "" {
		return true
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return !strings.EqualFold(u.Hostname(), host)
}

// SameOriginOnly is sameOriginOnly for other packages' mutating routes.
func SameOriginOnly(w http.ResponseWriter, r *http.Request) bool { return sameOriginOnly(w, r) }

// HandleLogout clears the shared cookie (global logout) and returns to the central login.
func HandleLogout(w http.ResponseWriter, r *http.Request) {
	clearSSO(w, r)
	http.Redirect(w, r, site.URL("auth", "/"), http.StatusSeeOther)
}

// The shared single-sign-on cookie, minted by osmosis-auth and checked in package authz.
func ssoDomain() string { return "." + site.Domain() }

// clearSSO expires the shared cookie on the parent domain (global logout).
func clearSSO(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     authz.CookieName,
		Value:    "",
		Domain:   ssoDomain(),
		Path:     "/",
		HttpOnly: true,
		Secure:   authz.IsTLS(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}
