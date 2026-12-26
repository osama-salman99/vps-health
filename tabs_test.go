package main

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/osama-salman99/vps-health/authz"
)

// Every tab page loads the one shared tab bar, and each deploy's pages point at
// that deploy's copy (the edge caches CSS for hours).
func TestPagesShareTabsCSS(t *testing.T) {
	for _, page := range []string{"index", "claude", "pi", "hetzner"} {
		data, err := staticFS.ReadFile("static/" + page + ".html")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Count(string(data), `<link rel="stylesheet" href="/tabs.css">`) != 1 {
			t.Errorf("%s.html does not link /tabs.css exactly once", page)
		}
		if strings.Contains(string(data), ".navpill {") {
			t.Errorf("%s.html still carries its own copy of the tab bar's rules", page)
		}
	}
	old := version
	version = "v9"
	defer func() { version = old }()
	out := string(withBadge([]byte(`<link rel="stylesheet" href="/tabs.css"></body>`)))
	if !strings.Contains(out, `href="/tabs.css?v=v9"`) {
		t.Errorf("tabs.css link not cache-busted: %s", out)
	}
}

// The limit rings are defined once, in usage.js, for the Claude tab and the Sessions page alike:
// the ring and the whole row (which limits, in which order, one ring
// each), so the tab only gives them its colours and spacing.
func TestLimitRingsDefinedOnce(t *testing.T) {
	usage, err := staticFS.ReadFile("static/usage.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(usage), "customElements.define('usage-ring'") {
		t.Error("usage.js does not define the shared usage-ring")
	}
	claude, err := staticFS.ReadFile("static/claude.html")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(usage), "customElements.define('usage-rings'") {
		t.Error("usage.js does not define the shared row, usage-rings")
	}
	// Sessions asks the row to fit its card: each ring beside its words when wide,
	// so the card is one ring tall. Without fit (this tab) the rings stay stacked.
	for _, want := range []string{":host([fit]){max-width:none}", ":host([side]){flex-direction:row", "el.toggleAttribute('side', side)", ".tx{display:contents}"} {
		if !strings.Contains(string(usage), want) {
			t.Errorf("usage.js lacks the side-by-side layout for a wide row (%s)", want)
		}
	}
	if strings.Contains(string(claude), "<usage-rings class=\"rings\" id=\"rings\" fit") {
		t.Error("the Claude tab's rings should stay stacked")
	}
	if strings.Contains(string(claude), `class="dial"`) || !strings.Contains(string(claude), "<usage-rings") {
		t.Error("claude.html draws its own rings instead of using the shared usage-rings")
	}
	for _, own := range []string{"h('usage-ring')", "L.five_h", "L.seven_d", "'5-hour'"} {
		if strings.Contains(string(claude), own) {
			t.Errorf("claude.html still lists the limits or places the rings itself (%s)", own)
		}
	}
}

// Signed out or offline, every tab says so (the notice above the tab bar, reach() in dom.js) instead of showing
// old figures as if they were live. The page tells the two apart by the API's 401, so that must stay a 401.
func TestEveryTabSaysWhenHealthCannotBeReached(t *testing.T) {
	for _, f := range []string{"index.html", "claude.html", "pi.html", "islands.js"} {
		data, err := staticFS.ReadFile("static/" + f)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), "reachFrom(") || !strings.Contains(string(data), "reach('offline')") {
			t.Errorf("%s does not report a lost connection or sign-in to reach()", f)
		}
	}
	// Online but Health's server not answering (a 502 from the proxy) is its own message, not "No connection".
	dom, err := staticFS.ReadFile("static/dom.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(dom), "r.status >= 500) reach('down')") || !strings.Contains(string(dom), "down: [\"Health isn't answering\"") {
		t.Error("dom.js does not tell Health's server not answering apart from no connection")
	}
	me, _ := fakeMe(t)
	defer authz.SetForTest(me)()
	mux := newMux(noTelemetry{})
	for _, p := range []string{"/api/limits", "/api/claude", "/api/pi", "/api/hetzner"} {
		if w := request(mux, "GET", p, nil, "*/*"); w.Code != http.StatusUnauthorized {
			t.Errorf("%s signed out: %d, want 401", p, w.Code)
		}
	}
}

// A notification tapped while the app is open brings it forward as it was: the worker focuses it, and for
// another tab asks the page to switch in place (dom.js), never reloading Health's own window.
func TestNotificationTapDoesNotReloadTheOpenApp(t *testing.T) {
	sw, err := staticFS.ReadFile("static/sw.js")
	if err != nil {
		t.Fatal(err)
	}
	dom, err := staticFS.ReadFile("static/dom.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(sw), "if (same) return null;") || !strings.Contains(string(sw), "postMessage({ health: 'open'") {
		t.Error("sw.js reloads the open app on a notification tap instead of focusing it")
	}
	if !strings.Contains(string(dom), "m.health !== 'open'") {
		t.Error("dom.js does not switch tabs when the worker asks")
	}
}

// Opening the app never waits for the service worker: it has no fetch handler, so page loads go straight to the
// network. With one, every open first started the worker (about 170 ms on a reopen, measured).
func TestServiceWorkerStaysOutOfPageLoads(t *testing.T) {
	sw, err := staticFS.ReadFile("static/sw.js")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(sw), "addEventListener('fetch'") || strings.Contains(string(sw), "preload.enable()") {
		t.Error("sw.js handles page loads, so every open waits for the worker to start")
	}
}

// Opening the app asks for none of its own files again: every file the first frame needs carries the release
// in its address and that address is kept for a year. Another address (an older page) is revalidated, and the
// logo is one address for the tab icon and the wordmark, so it is fetched once.
func TestFirstFrameFilesAreKeptUnderTheReleaseAddress(t *testing.T) {
	old := version
	version = "v9"
	defer func() { version = old }()
	data, err := staticFS.ReadFile("static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(withBadge(data))
	for _, want := range []string{`src="/spa.js?v=v9"`, `src="/nav.js?v=v9"`, `src="/pi-rules.js?v=v9"`, `href="/tabs.css?v=v9"`,
		`href="/brand.css?v=v9"`, `href="/favicon.svg?v=v9"`, `href="/favicon.png?v=v9"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the page does not ask for %s", want)
		}
	}
	for _, page := range []string{"index", "claude", "pi", "hetzner", "404"} {
		data, _ := staticFS.ReadFile("static/" + page + ".html")
		if out := string(withBadge(data)); strings.Contains(out, "url(/favicon.svg)") || strings.Contains(out, "favicon.svg?v=2") {
			t.Errorf("%s.html asks for the logo under a second address", page)
		}
	}
	me, _ := fakeMe(t)
	defer authz.SetForTest(me)()
	mux := newMux(noTelemetry{})
	for _, p := range []string{"/spa.js", "/dom.js", "/tabs.css", "/brand.css", "/favicon.svg", "/favicon.png", "/islands.js"} {
		if cc := request(mux, "GET", p+"?v=v9", nil, "*/*").Header().Get("Cache-Control"); cc != "private, max-age=31536000, immutable" {
			t.Errorf("%s under the release's address: Cache-Control %q, want it kept for a year", p, cc)
		}
		if cc := request(mux, "GET", p+"?v=v8", nil, "*/*").Header().Get("Cache-Control"); cc != shownThenChecked {
			t.Errorf("%s under an older release's address: Cache-Control %q, want it shown and checked in the background", p, cc)
		}
	}
}

// Reopening the app with the page it already holds costs an empty "not modified", also through Cloudflare's
// weakened fingerprint, and a changed page is sent in full.
func TestPageRevalidatesWithoutResending(t *testing.T) {
	send := func(inm string, page string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/", nil)
		if inm != "" {
			r.Header.Set("If-None-Match", inm)
		}
		w := httptest.NewRecorder()
		writePage(w, r, []byte(page))
		return w
	}
	first := send("", "<p>a</p>")
	tag := first.Header().Get("ETag")
	if first.Code != 200 || tag == "" {
		t.Fatalf("first answer %d with ETag %q", first.Code, tag)
	}
	for _, inm := range []string{tag, "W/" + tag, `"x", W/` + tag} {
		if w := send(inm, "<p>a</p>"); w.Code != http.StatusNotModified || w.Body.Len() != 0 {
			t.Errorf("If-None-Match %s: %d with %d bytes, want an empty 304", inm, w.Code, w.Body.Len())
		}
	}
	if w := send(tag, "<p>b</p>"); w.Code != 200 || w.Body.String() != "<p>b</p>" {
		t.Errorf("a changed page came back %d %q", w.Code, w.Body.String())
	}
	// Through Cloudflare, which drops the ETag: the time the phone's copy was sent.
	byTime := func(since, page string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("If-Modified-Since", since)
		w := httptest.NewRecorder()
		writePage(w, r, []byte(page))
		return w
	}
	held := send("", "<p>b</p>").Header().Get("Last-Modified")
	if w := byTime(held, "<p>b</p>"); w.Code != http.StatusNotModified {
		t.Errorf("If-Modified-Since the copy's own time: %d, want 304", w.Code)
	}
	// Back to bytes sent before: still newer than the copy the phone holds.
	if w := byTime(held, "<p>a</p>"); w.Code != 200 || w.Body.String() != "<p>a</p>" {
		t.Errorf("a page that changed back came back %d %q", w.Code, w.Body.String())
	}
}

// The launcher draws every tile from Health's bare addresses (an app's icon, its colours, its logo) on each open.
// Each is shown at once from the phone's copy and checked behind it, never held for four hours and then waited
// on; the check costs an empty "not modified", also through Cloudflare's weakened fingerprint.
func TestBareAddressesShowAtOnceAndCheckBehind(t *testing.T) {
	mux := newMux(noTelemetry{})
	for _, p := range []string{"/icons/caddy.svg", "/brand.css", "/favicon.svg", "/favicon.png", "/apple-touch-icon.png", "/startup-dark.png", "/manifest.json"} {
		w := request(mux, "GET", p, nil, "*/*")
		if w.Code != 200 {
			t.Errorf("%s: status %d", p, w.Code)
			continue
		}
		if cc := w.Header().Get("Cache-Control"); cc != "private, max-age=0, stale-while-revalidate=2592000" {
			t.Errorf("%s at its bare address: Cache-Control %q, want it shown at once and checked in the background", p, cc)
		}
		tag := w.Header().Get("ETag")
		if tag == "" {
			t.Errorf("%s has no fingerprint, so each check sends it again", p)
			continue
		}
		r := httptest.NewRequest("GET", "https://health.example.test"+p, nil)
		r.Header.Set("X-Forwarded-Proto", "https")
		r.Header.Set("If-None-Match", "W/"+tag)
		again := httptest.NewRecorder()
		mux.ServeHTTP(again, r)
		if again.Code != http.StatusNotModified || again.Body.Len() != 0 {
			t.Errorf("%s checked with the fingerprint it had: status %d, %d bytes, want an empty 304", p, again.Code, again.Body.Len())
		}
	}
}

// A signed-in page is checked on every open and kept only by the phone, never by Cloudflare or another shared
// cache: the fleet's rule for HTML (it said only "no-cache").
func TestPagesArePrivateAndAlwaysChecked(t *testing.T) {
	me, grant := fakeMe(t)
	defer authz.SetForTest(me)()
	viewer := cookie("vera")
	grant(viewer, "vera", "health:view")
	mux := newMux(noTelemetry{})
	for _, p := range []string{"/", "/claude", "/pi", "/hetzner"} {
		rec := request(mux, "GET", p, viewer, "text/html")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d", p, rec.Code)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "private, no-cache" {
			t.Errorf("%s: Cache-Control %q, want private, no-cache", p, cc)
		}
	}
}

// A restart systemd did by itself needs nobody: one that does not come back shows as down. So no restart item, badge or chip.
func TestNoWarningForARestartThatRecovered(t *testing.T) {
	page, err := staticFS.ReadFile("static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"w.restarts", "s.restarts", "restarted`"} {
		if strings.Contains(string(page), bad) {
			t.Errorf("the main page still warns about restarts (%q)", bad)
		}
	}
}

// The spend figures say they count from each limit's last reset, and each one's breakdown has
// its heading (a change before left the headings blank).
func TestSpendFiguresNamed(t *testing.T) {
	claude, err := staticFS.ReadFile("static/claude.html")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`const sp = \[(.*)\]\.filter`).FindSubmatch(claude)
	if m == nil {
		t.Fatal("claude.html no longer lists the spend figures")
	}
	for _, want := range []string{"['5h', ' since 5h reset', 'Since 5h reset']", "['7d', ' since weekly reset', 'Since weekly reset']"} {
		if !strings.Contains(string(m[1]), want) {
			t.Errorf("spend figure missing or unnamed: want %s in %s", want, m[1])
		}
	}
}

// The spend lines keep clear of the line above them when they wrap to two lines on a phone
// (it was 1px).
func TestSpendLinesClearOfTheLine(t *testing.T) {
	claude, err := staticFS.ReadFile("static/claude.html")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?s)\.strip > summary \.chips \{([^}]*)\}`).FindSubmatch(claude)
	if m == nil || !strings.Contains(string(m[1]), "padding:12px 0") {
		t.Error("the spend strip's chips lost their room above and below")
	}
}

// During a tab switch the browser gives a tap to the whole page (Chrome) or sends no click at all (iPhone), so a
// second quick tap was lost. It is matched to a tab by position on pointerup, and the switch it overtakes must not
// put its own page up afterwards.
func TestLastTabTappedWins(t *testing.T) {
	data, err := staticFS.ReadFile("static/spa.js")
	if err != nil {
		t.Fatal(err)
	}
	js := string(data)
	for _, want := range []string{"_docAdd('pointerup'", "tabAt(e.clientX, e.clientY)", "sliding.skipTransition()",
		"if (token !== navToken) return false;", "if (token === navToken) location.replace(url);"} {
		if !strings.Contains(js, want) {
			t.Errorf("spa.js lacks %q: a tap during a tab switch can be lost", want)
		}
	}
}
