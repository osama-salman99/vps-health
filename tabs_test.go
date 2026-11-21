package main

import (
	"net/http"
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
	me, _ := fakeMe(t)
	defer authz.SetForTest(signingKey, "owner", me)()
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

// Opened with no connection, the app shows its own "No connection" page, not the browser's error page.
func TestOpeningOfflineShowsHealthsOwnPage(t *testing.T) {
	sw, err := staticFS.ReadFile("static/sw.js")
	if err != nil {
		t.Fatal(err)
	}
	s := string(sw)
	if !strings.Contains(s, "addEventListener('fetch'") || !strings.Contains(s, "<h1>No connection</h1>") || !strings.Contains(s, "req.mode !== 'navigate'") {
		t.Error("sw.js has no page of its own for opening Health with no connection")
	}
}
