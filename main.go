package main

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"log"
	"net"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/osama-salman99/vps-health/authz"
	"github.com/osama-salman99/vps-health/collector"
	"github.com/osama-salman99/vps-health/deploys"
	"github.com/osama-salman99/vps-health/ntfy"
	"github.com/osama-salman99/vps-health/opens"
	"github.com/osama-salman99/vps-health/otel"
	"github.com/osama-salman99/vps-health/pi"
	"github.com/osama-salman99/vps-health/push"
	"github.com/osama-salman99/vps-health/site"
	"github.com/osama-salman99/vps-health/watchdog"
)

//go:embed static
var staticFS embed.FS

// Scripts every page loads from <head>: client-side navigation, the guarded
// DOM writers each page uses to update itself in place, and the Claude
// plan-usage bar (also loaded by the Sessions page, through its own server). Both get a route and a
// per-deploy cache-busting query.
// sw.js is the service worker that shows Health's notifications on the phone. iOS
// fetches it by itself, so like the rest it is served without the login.
// islands.js draws the Hetzner tab's 3D islands; the other tabs load and build it in the
// background (nav.js) so the tab shows at once, which is why it is shared too. It holds no
// data: the offers come from /api/hetzner, behind the login.
var sharedScripts = []string{"spa.js", "dom.js", "nav.js", "usage.js", "sw.js", "islands.js"}

// Shared scripts that only signed-in pages load, so they stay behind the login.
// pi-rules.js decides what counts as a problem with the Pi, for the Pi tab and the
// main page's problem list alike.
var viewScripts = []string{"pi-rules.js"}

// tabs.css is the tab bar every page shares. Like the shared scripts it holds no
// data, so it is public, and kept by the phone under each deploy's address (releaseCache).
const tabsCSS = "tabs.css"

const threeJS = "/vendor/three-0.160.0.module.min.js"

// Build version, set at link time via -ldflags "-X main.version=v<run>".
// Served uncached at /version and baked into every HTML page's bottom-left
// badge, so a stale cached tab shows red against the running build.
var version = "dev"

// versionBadge is injected before </body> of every served HTML page, with the
// shared script that stops lists scrolling when they fit on the screen. The
// version literal rides in the (tab-cached) HTML; the script compares it to the
// uncached /version and goes red when this tab is behind the running build.
func versionBadge() []byte {
	const tmpl = `<div id="osmosis-ver">%s</div><script src="%s"></script><script src="%s" defer></script>`
	return []byte(fmt.Sprintf(tmpl, version, html.EscapeString(site.URL("", "/osmosis-badge.js")), html.EscapeString(site.URL("", "/osmosis-fit.js"))))
}

// withBadge inserts the version badge just before the last </body> in an HTML
// document. If there is no </body> it returns the document unchanged.
func withBadge(data []byte) []byte {
	// Every file the page needs before its first frame carries the release in its address, so the phone keeps
	// it for a year and opens without asking for it again (releaseCache), and a deploy's new address gets a fix
	// through at once. The HTML itself is no-cache, so a fresh page always points at the current release.
	if version != "dev" {
		for _, name := range append(append([]string{}, sharedScripts...), viewScripts...) {
			data = bytes.Replace(data, []byte(`src="/`+name+`"`), []byte(`src="/`+name+`?v=`+version+`"`), 1)
		}
		data = bytes.Replace(data, []byte(`href="/`+tabsCSS+`"`), []byte(`href="/`+tabsCSS+`?v=`+version+`"`), 1)
		data = bytes.Replace(data, []byte(`href="/brand.css"`), []byte(`href="/brand.css?v=`+version+`"`), 1)
		// Health's own logo: the tab icon and the wordmark's mask are one address, so it is fetched once.
		for _, pair := range [][2]string{
			{`/favicon.svg?v=2"`, `/favicon.svg?v=` + version + `"`},
			{`url(/favicon.svg)`, `url(/favicon.svg?v=` + version + `)`},
			{`/favicon.png?v=2"`, `/favicon.png?v=` + version + `"`},
		} {
			data = bytes.ReplaceAll(data, []byte(pair[0]), []byte(pair[1]))
		}
	}
	data = withIconVersion(data)
	data = withoutOffTabs(data)
	data = bytes.Replace(data, []byte(`<span class="mk" aria-hidden="true"></span>`), logoMark(), 1)
	i := bytes.LastIndex(data, []byte("</body>"))
	if i < 0 {
		return data
	}
	out := make([]byte, 0, len(data)+220)
	out = append(out, data[:i]...)
	out = append(out, versionBadge()...)
	out = append(out, data[i:]...)
	return out
}

// logoMark is the wordmark's logo drawn into the page itself, from the one favicon.svg. Drawn as a mask of
// that file it arrived 110-160 ms after the name beside it on every open (a separate image to fetch and
// decode), so the name showed alone first. Inline, it is painted with the name. The page's mask rule stays as
// the fallback for a page that has no logo of its own here; the inline style switches it off.
var logoMark = sync.OnceValue(func() []byte {
	svg, err := staticFS.ReadFile("static/favicon.svg")
	empty := []byte(`<span class="mk" aria-hidden="true"></span>`)
	if err != nil {
		return empty
	}
	i, j := bytes.Index(svg, []byte("<g ")), bytes.LastIndex(svg, []byte("</svg>"))
	if i < 0 || j < i {
		return empty
	}
	// The favicon's own colour rule would leak into the page (its class "i" is the page's icon class too):
	// the drawing takes the wordmark's colour instead.
	body := bytes.ReplaceAll(svg[i:j], []byte(` class="i"`), nil)
	return []byte(`<span class="mk" aria-hidden="true" style="background:none;-webkit-mask:none;mask:none;color:var(--brand-ink,#187C32)">` +
		`<svg viewBox="0 0 64 64" width="100%" height="100%" style="display:block">` + strings.TrimSpace(string(body)) + `</svg></span>`)
})

func main() {
	// `vps-health helper` is the other half of Health: the few jobs that need root (see helper.go).
	if len(os.Args) > 1 && os.Args[1] == "helper" {
		runHelper()
		return
	}
	// Sign-in is checked by asking osmosis-auth (package authz): Health holds no key.
	if os.Getenv("BASE_DOMAIN") == "" {
		log.Fatal("vps-health needs this setting: BASE_DOMAIN")
	}
	// Load first: the collector reads Deploy's app list, so an empty list here would
	// mean a dashboard with no services on it. Deploy installs
	// every release; Health only shows what it does (see package deploys).
	for try := 1; !deploys.Load() && try < 5; try++ {
		time.Sleep(time.Second)
	}
	go deploys.Watch(15 * time.Second)

	// Open the dashboard's port before anything polls. The first service check runs
	// at once and includes this service, which would otherwise find nothing listening
	// yet and show Health as "not answering" for the 10 s after each of its own
	// deploys (it has no second copy to stand in). A request that arrives before
	// Serve starts waits in the listen queue.
	// Health runs as two copies that Deploy switches between for deploys with no
	// downtime: copy a serves on 8200, copy b on 8205 (PORT, from the copy's slot file).
	addr := "127.0.0.1:" + dashboardPort()
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatal(err)
	}

	go collector.Run()
	go watchdog.Run()

	// Ingest Claude Code's own OpenTelemetry: the sessions run inside the Coder
	// container and export to the host across the docker bridge, so this listener
	// sits on the bridge gateway (ufw only lets the docker subnet reach the port),
	// separate from the loopback-only dashboard.
	telemetry := otel.NewStore()
	go startOTLP(telemetry)

	// Claude usage (CLAUDE_USAGE=on, with CODER_CONTAINER): track the account's real
	// rate-limit quota (utilization + reset per window)
	// with the current OAuth token, read out of the Coder container read-only:
	// once a minute from the free usage address /usage reads, and every 5 minutes
	// from a 1-token request that harvests the anthropic-ratelimit-unified-*
	// headers (the warning labels, and the fallback when the usage read fails).
	// Read-only on purpose: refreshing would rotate the token and log the running
	// Claude Code out.
	if container := os.Getenv("CODER_CONTAINER"); container != "" && site.On("CLAUDE_USAGE") {
		go telemetry.RunLimits(container, time.Minute, 5*time.Minute)
	}

	// Ask the session controller what each session is called, so the Claude page
	// can list "Health" rather than a piece of a random id.
	go telemetry.RunSessionNames(time.Minute)

	// Read the Raspberry Pi hub at home over its tunnel every 30 seconds, for the Pi tab
	// (HUB_ADDR), and every 3 hours have it test the home internet's speed (see pi/speed.go).
	if pi.Enabled() {
		go pi.Run()
		go pi.RunSpeed()
	}

	// Alerts go straight to the Health home-screen app once a phone has signed up.
	ntfy.Push = push.Send
	go startNotifyInbox()
	go startIconSync()
	// The Hetzner tab's history: what each of the deal watcher's checks changed (DEALS_DIR).
	if dealsDir != "" {
		go hetznerHistory.run(30 * time.Second)
	}

	// Bind loopback only: Caddy reverse-proxies health.<domain> to
	// 127.0.0.1:8200 (GitHub's webhook goes to Deploy, not here), so the
	// service never needs a public interface. ufw already blocks the port; this
	// makes the bind match that intent.
	log.Println("vps-health listening on " + addr)
	log.Fatal(authz.Serve(ln, newMux(telemetry)))
}

// telemetrySource is what the Claude routes read from the OpenTelemetry store.
type telemetrySource interface {
	Snapshot() otel.Snapshot
	Quota() otel.Limits
}

// newMux is the dashboard's every route and who may use it. Each one either needs a
// privilege or is public (authz.Mux allows nothing else, and authz's guard test fails
// the build if anything registers a route around it):
//   - view: pages, reads and live feeds; any other method on them needs deploy, so a
//     viewer can change nothing even where a handler does not check the method.
//   - edit: everything that changes state.
//   - public: what was public before privileges (icons, the manifest, /version,
//     brand.css, tabs.css, the shared scripts, /logout, and the
//     launcher's two cross-origin feeds /api/fleet and /api/services).
//
// Who holds what is asked of the sign-in service (its /api/me), kept for a few seconds.
func newMux(telemetry telemetrySource) *authz.Mux {
	mux := authz.NewMux()
	mux.NoAccessPage = serveNoAccess
	view := func(pattern string, h http.HandlerFunc) { mux.RouteRW(pattern, authz.View, authz.Edit, h) }
	edit := func(pattern string, h http.HandlerFunc) { mux.Route(pattern, authz.Edit, h) }

	// The catch-all: the Overview page, and the 404 page for every path nothing else takes.
	view("/", serveIndex)
	// Public + uncached: the frontend badge polls this to detect a stale tab.
	mux.Public("/version", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		fmt.Fprintf(w, "{\"version\":%q}", version)
	})
	mux.Public("/favicon.svg", serveFavicon)
	mux.Public("/favicon.png", serveReleased("static/favicon.png", "image/png"))
	mux.Public("/apple-touch-icon.png", serveStaticFile("static/apple-touch-icon.png", "image/png"))
	mux.Public("/startup-dark.png", serveStaticFile("static/startup-dark.png", "image/png"))
	// The app's colour, written with its icons by the icon generator; the launcher reads it like the favicon.
	mux.Public("/brand.css", serveReleased("static/brand.css", "text/css; charset=utf-8"))
	// The home-screen app: its manifest and icons are fetched without the login cookie when the
	// page is added to a phone's home screen, so they are public like the favicons.
	mux.Public("/manifest.json", serveStaticFile("static/manifest.json", "application/manifest+json"))
	for _, name := range []string{"icon-192.png", "icon-512.png", "icon-maskable-512.png"} {
		mux.Public("/"+name, serveStaticFile("static/"+name, "image/png"))
	}
	mux.Public("/icons/", serveIcon)
	// Client-side navigation, the DOM helpers every page patches itself with, and
	// the draggable tab pill. All are shared by every page and hold no data (so no auth). Asked for under
	// the running release's address they are kept for a year (releaseCache); a deploy changes the address.
	serveShared := func(path, contentType string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			data, err := staticFS.ReadFile(path)
			if err != nil {
				http.Error(w, "not found", http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", contentType)
			w.Header().Set("Cache-Control", releaseCache(r))
			writeFile(w, r, data)
		}
	}
	serveScript := func(path string) http.HandlerFunc { return serveShared(path, "application/javascript; charset=utf-8") }
	for _, name := range sharedScripts {
		mux.Public("/"+name, serveScript("static/"+name))
	}
	for _, name := range viewScripts {
		view("/"+name, serveScript("static/"+name))
	}
	// The 3D library of the Hetzner tab, from the app itself (npm three@0.160.0, build/three.module.min.js): a page
	// here runs no script from another company's server. Its name carries its version, so it is kept for good.
	mux.Public(threeJS, func(w http.ResponseWriter, r *http.Request) {
		data, err := staticFS.ReadFile("static" + threeJS)
		if err != nil {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		w.Write(data)
	})
	mux.Public("/"+tabsCSS, serveShared("static/"+tabsCSS, "text/css; charset=utf-8"))
	view("/events", serveSSE)

	// Notifications on the phone: the key is a read; signing a phone up for every alert
	// is a change (the service worker, sw.js, is a public shared script).
	view("/api/push/key", push.HandleKey)
	edit("/api/push/subscription", push.HandleSubscription)

	// No local login: /logout hands over to the sign-in service's own /logout, which ends the sign-in.
	mux.Public("/logout", deploys.HandleLogout)

	// The Claude Code telemetry page and its data feed.
	view("/claude", serveStaticFile("static/claude.html", "text/html; charset=utf-8"))
	view("/api/claude", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(telemetry.Snapshot())
	})

	// Just the account quota, for the strip on the Overview page — the whole
	// /api/claude snapshot is far more than a two-bar strip needs once a minute.
	view("/api/limits", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(telemetry.Quota())
	})

	// Hetzner tab: every offer the deal watcher saw on its last check, as a 3D chart,
	// with how the offers changed over time for its slider (see hetzner.go).
	view("/hetzner", only(dealsDir != "", serveStaticFile("static/hetzner.html", "text/html; charset=utf-8")))
	view("/api/hetzner", only(dealsDir != "", serveHetznerOffers))

	// Pi tab: the home Raspberry Pi's health, read over the tunnel (see package pi).
	// Starting a speed test (POST /api/pi/speed) needs deploy, like every write.
	view("/pi", only(pi.Enabled(), serveStaticFile("static/pi.html", "text/html; charset=utf-8")))
	view("/api/pi", only(pi.Enabled(), pi.Handle))
	view("/api/pi/live", only(pi.Enabled(), pi.HandleLive))
	view("/api/pi/speed", only(pi.Enabled(), pi.HandleSpeed))

	// Deploys, read from Deploy: each app's release state, and the pushes that failed.
	// Builds, configs, retries and the full push list live in Deploy.
	view("/api/status", deploys.HandleStatus)
	view("/api/pipelines", deploys.HandlePipelines)
	edit("/api/warnings-seen/", collector.HandleWarningsSeen)
	// Real openings measured on the phone by the shared opening script, sent by every app (see package opens).
	view("/api/opens", opens.Handle)
	// Each app's outages in the last 7 days, for the strip in its sheet (see collector/outages.go).
	view("/api/outages", collector.HandleOutages)

	// Public, CORS-enabled fleet health for the launcher at the domain, which fetches it
	// cross-origin without credentials — one of the two data routes NOT behind the
	// login (the other is /api/services below; minimal: id/url/up only).
	mux.Public("/api/fleet", deploys.HandleFleet)

	// Public, CORS-enabled enabled/disabled state per service — lets a consumer
	// tell "switched off on purpose" apart from "down" (fleet omits disabled).
	mux.Public("/api/services", deploys.HandleServices)
	return mux
}

// only serves h while a part that is off until set up is on; otherwise the path is not there.
func only(on bool, h http.HandlerFunc) http.HandlerFunc {
	if on {
		return h
	}
	return func(w http.ResponseWriter, r *http.Request) { serve404(w) }
}

// offTabs are the tabs whose part is not set up: their links come out of every page.
func offTabs() []string {
	var off []string
	if !pi.Enabled() {
		off = append(off, "/pi")
	}
	if dealsDir == "" {
		off = append(off, "/hetzner")
	}
	return off
}

// withoutOffTabs takes the links to tabs that are off out of a page's tab bar.
func withoutOffTabs(data []byte) []byte {
	for _, p := range offTabs() {
		data = regexp.MustCompile(`\s*<a class="navlink[^"]*" href="`+regexp.QuoteMeta(p)+`">[^<]*</a>`).ReplaceAll(data, nil)
	}
	return data
}

// startNotifyInbox serves the local inbox the host's watcher scripts post their
// alerts to. Its own loopback port, which Caddy does not proxy, so the open
// endpoint is reachable from the VPS itself and nowhere else.
func startNotifyInbox() {
	const addr = "127.0.0.1:8201"
	srv := authz.NewServer(addr, newInboxMux())
	srv.ReadHeaderTimeout, srv.ReadTimeout, srv.WriteTimeout = 5*time.Second, 10*time.Second, 60*time.Second
	if err := srv.Serve(listenWhenFree(addr, "notify inbox")); err != nil {
		log.Printf("notify inbox stopped: %v", err)
	}
}

// newInboxMux is the inbox's one route. It is public on purpose: only the VPS itself
// can reach this port, and the watcher scripts that post to it hold no sign-in.
func newInboxMux() *authz.Mux {
	mux := authz.NewMux()
	mux.Public("/notify", push.HandleNotify)
	return mux
}

// startOTLP serves the OTLP/HTTP receiver on the docker bridge gateway so
// sessions inside the workspace container can reach it; ufw restricts the port
// to the docker subnet. A bind failure is logged, not fatal — the dashboard
// must keep serving even if telemetry ingest cannot come up.
func startOTLP(store *otel.Store) {
	const addr = "172.17.0.1:4318"
	// Explicit timeouts: this listener is reachable by everything in the workspace
	// container (docker-bridge gateway), so a stuck/slow OTLP client (or a Slowloris
	// from inside the container) must not hold connections + goroutines open forever on
	// a memory-tight host.
	srv := authz.NewServer(addr, store.Handler())
	srv.ReadHeaderTimeout = 5 * time.Second
	srv.ReadTimeout = 30 * time.Second
	srv.WriteTimeout = 30 * time.Second
	srv.IdleTimeout = 60 * time.Second
	ln := listenWhenFree(addr, "otel ingest")
	store.LoadPace() // what the copy before this one counted until it let go of the port
	if err := srv.Serve(ln); err != nil {
		log.Printf("otel ingest stopped: %v", err)
	}
}

func serveIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		serve404(w)
		return
	}
	data, err := staticFS.ReadFile("static/index.html")
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// Always revalidate: the SPA fetches these pages on navigation, and a stale
	// cached copy would swap in an old layout after a deploy. Private: a signed-in page is only ever the phone's.
	w.Header().Set("Cache-Control", pageCache)
	writePage(w, r, withBadge(data))
}

// writePage sends a page with a fingerprint of its bytes (ETag) and the time those bytes were first sent
// (Last-Modified). The page is revalidated on every open (no-cache); when the phone already holds this exact
// page the answer is an empty "not modified" instead of the whole 40 KB again. Cloudflare drops the ETag from
// pages, so through it the time is what the phone asks with (If-Modified-Since).
func writePage(w http.ResponseWriter, r *http.Request, data []byte) {
	sum := sha256.Sum256(data)
	tag := `"` + hex.EncodeToString(sum[:8]) + `"`
	at := pageChanged(r.URL.Path, tag)
	// Said with a "not modified" too: the browser replaces what it knew of the page with this answer's headers.
	setPagePolicy(w)
	w.Header().Set("ETag", tag)
	w.Header().Set("Last-Modified", at.UTC().Format(http.TimeFormat))
	if inm := r.Header.Get("If-None-Match"); inm != "" {
		for _, t := range strings.Split(inm, ",") {
			// Cloudflare weakens a fingerprint it passes on (W/"…"); it still names these bytes.
			if strings.TrimPrefix(strings.TrimSpace(t), "W/") == tag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
		}
	} else if since, err := http.ParseTime(r.Header.Get("If-Modified-Since")); err == nil && !at.After(since) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Write(data)
}

// pageChanged is when the bytes now sent for path were first sent: a page changes with each release and when
// an app's icon changes. Any change moves the time forward, even back to bytes sent before, so a phone holding
// newer bytes than these is never told it is up to date.
var pageTimes = struct {
	sync.Mutex
	m map[string]pageTime
}{m: map[string]pageTime{}}

type pageTime struct {
	tag string
	at  time.Time
}

func pageChanged(path, tag string) time.Time {
	pageTimes.Lock()
	defer pageTimes.Unlock()
	p, ok := pageTimes.m[path]
	if !ok || p.tag != tag {
		at := time.Now().Truncate(time.Second)
		if ok && !at.After(p.at) {
			at = p.at.Add(time.Second)
		}
		p = pageTime{tag, at}
		pageTimes.m[path] = p
	}
	return p.at
}

func serve404(w http.ResponseWriter) {
	data, err := staticFS.ReadFile("static/404.html")
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	setPagePolicy(w)
	w.WriteHeader(http.StatusNotFound)
	w.Write(withBadge(data))
}

// serveNoAccess is the page for someone signed in who holds none of Health's
// privileges: what this is, who to ask, and a way to sign in as someone else.
func serveNoAccess(w http.ResponseWriter, r *http.Request, signOutURL string) {
	w.Header().Set("Cache-Control", "no-store")
	data, err := staticFS.ReadFile("static/noaccess.html")
	if err != nil {
		http.Error(w, "No access. Ask the owner for access.", http.StatusForbidden)
		return
	}
	data = bytes.Replace(data, []byte("{{SIGN_OUT}}"), []byte(html.EscapeString(signOutURL)), 1)
	setPagePolicy(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusForbidden)
	w.Write(withBadge(data))
}

func serveFavicon(w http.ResponseWriter, r *http.Request) {
	data, err := staticFS.ReadFile("static/favicon.svg")
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", releaseCache(r))
	writeFile(w, r, data)
}

// keepForAYear is what a file asked for under the running release's address gets: the phone keeps it and
// opens the app without asking for it again. A new release changes the address, so it can never go stale.
// Private, so only the phone keeps it: Cloudflare rewrites any shorter or shared header to four hours.
const keepForAYear = "private, max-age=31536000, immutable"

// pageCache is for the pages themselves: checked on every open, and kept only by the phone, never by Cloudflare
// or any shared cache (the fleet's rule for HTML).
const pageCache = "private, no-cache"

// shownThenChecked is for a file asked for under an address that does not change with each release: the
// launcher shows every app's icon, logo and colours from their bare addresses on each open. The phone shows
// the copy it holds at once and asks in the background whether it is still current (an empty "not modified"
// when it is), so a change shows on the next open. Before, Cloudflare turned "no-cache" into four hours: after
// those, a launcher open waited for 14 icons to be checked before drawing them. Private, so Cloudflare passes
// it on unchanged and keeps nothing.
const shownThenChecked = "private, max-age=0, stale-while-revalidate=2592000"

// releaseCache is the Cache-Control for a file the pages ask for as /<file>?v=<release> (withBadge adds it).
// Only the running release's address is kept; any other address (an older page, a bare one) is shown and
// checked in the background (shownThenChecked).
// Only answers that carry the file get it: the handlers return before this on an error.
func releaseCache(r *http.Request) string {
	if version != "dev" && r.URL.Query().Get("v") == version {
		return keepForAYear
	}
	return shownThenChecked
}

// writeFile sends a file with a fingerprint of its bytes, so the background check above costs an empty
// "not modified" when nothing changed (Cloudflare may weaken the fingerprint it passes on to W/"…").
func writeFile(w http.ResponseWriter, r *http.Request, data []byte) {
	sum := sha256.Sum256(data)
	tag := `"` + hex.EncodeToString(sum[:8]) + `"`
	w.Header().Set("ETag", tag)
	for _, t := range strings.Split(r.Header.Get("If-None-Match"), ",") {
		if strings.TrimPrefix(strings.TrimSpace(t), "W/") == tag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	w.Write(data)
}

// serveReleased serves a file the pages ask for under the release's address (see releaseCache).
func serveReleased(path, contentType string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, err := staticFS.ReadFile(path)
		if err != nil {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Cache-Control", releaseCache(r))
		writeFile(w, r, data)
	}
}

var iconName = regexp.MustCompile(`^[a-z0-9-]+\.svg$`)

func serveStaticFile(path, contentType string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, err := staticFS.ReadFile(path)
		if err != nil {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", contentType)
		if strings.HasPrefix(contentType, "text/html") {
			// Revalidate HTML on every load so the SPA never swaps in a stale page.
			w.Header().Set("Cache-Control", pageCache)
			writePage(w, r, withBadge(data))
			return
		}
		// The home-screen icon, the launch pictures and the manifest: the same address in every release.
		w.Header().Set("Cache-Control", shownThenChecked)
		writeFile(w, r, data)
	}
}

func serveSSE(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming not supported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	send := func() {
		snap, ok := collector.Latest()
		if !ok {
			return
		}
		data, err := json.Marshal(snap)
		if err != nil {
			return
		}
		fmt.Fprintf(w, "data: %s\n\n", data)
		flusher.Flush()
	}

	// Send the current reading immediately on connect, then once a second. Waiting
	// a full tick first left the dashboard showing "Waiting for the first reading…"
	// for up to a second on every (re)connect — very visible now that switching to
	// Overview reconnects the stream.
	send()

	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			send()
		}
	}
}

// dashboardPort is the copy's own dashboard port: 8200 unless its slot file says otherwise.
func dashboardPort() string {
	if p := os.Getenv("PORT"); p != "" {
		return p
	}
	return "8200"
}

// listenWhenFree binds addr, waiting for it while the other copy still holds it.
// The inbox and the telemetry receiver have fixed addresses the watcher scripts
// and the Claude sessions send to, so only one copy can have them: during a deploy
// the new copy starts while the old one is still serving, and takes them over a
// moment after the old one stops.
var bindRetry = 2 * time.Second

func listenWhenFree(addr, what string) net.Listener {
	for waited := false; ; waited = true {
		ln, err := net.Listen("tcp", addr)
		if err == nil {
			log.Printf("%s listening on %s", what, addr)
			return ln
		}
		if !waited {
			log.Printf("%s: %v; waiting for it to be free", what, err)
		}
		time.Sleep(bindRetry)
	}
}
