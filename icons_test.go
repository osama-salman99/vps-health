package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/osama-salman99/vps-health/deploys"
)

func getIcon(t *testing.T, name string) (int, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	serveIcon(rec, httptest.NewRequest("GET", "/icons/"+name+".svg", nil))
	return rec.Code, rec.Body.String()
}

// The card icon is the app's live favicon, it survives the app going down, and an
// app that serves no favicon keeps the embedded one.
func TestCardIconFollowsFavicon(t *testing.T) {
	iconDir = t.TempDir()
	fetchedIcons = map[string][]byte{}
	favicon := "<!--\n  Care's logo\n-->\n" + `<svg xmlns="http://www.w3.org/2000/svg" id="live-v1"/>`
	up := true
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !up || r.URL.Path != "/favicon.svg" {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Write([]byte(favicon))
	}))
	defer app.Close()
	services := []deploys.Service{
		{Name: "care", Enabled: true, HealthURL: strings.Replace(app.URL, "127.0.0.1", "localhost", 1) + "/actuator/health"},
		{Name: "osmosis-auth", Enabled: true, PublicURL: app.URL + "/nothing-here"},
	}

	syncIcons(services)
	if _, body := getIcon(t, "care"); !strings.Contains(body, "live-v1") {
		t.Fatalf("card icon is not the app's favicon: %q", body)
	}

	favicon = `<svg xmlns="http://www.w3.org/2000/svg" id="live-v2"/>`
	syncIcons(services)
	if _, body := getIcon(t, "care"); !strings.Contains(body, "live-v2") {
		t.Fatalf("redrawn favicon did not reach the card: %q", body)
	}

	up = false
	syncIcons(services)
	fetchedIcons = map[string][]byte{} // a restart while the app is down
	loadSavedIcons()
	if _, body := getIcon(t, "care"); !strings.Contains(body, "live-v2") {
		t.Fatalf("icon lost while the app is down: %q", body)
	}

	embedded, _ := staticFS.ReadFile("static/icons/osmosis-auth.svg")
	if code, body := getIcon(t, "osmosis-auth"); code != 200 || body != string(embedded) {
		t.Fatalf("app without a favicon lost its embedded icon (code %d)", code)
	}
}

// Only an SVG is accepted, so an error page or HTML never becomes an icon.
func TestCardIconRejectsNonSVG(t *testing.T) {
	iconDir = t.TempDir()
	fetchedIcons = map[string][]byte{}
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<html>login</html>"))
	}))
	defer app.Close()
	syncIcons([]deploys.Service{{Name: "care", Enabled: true, PublicURL: app.URL}})
	if code, body := getIcon(t, "care"); code != http.StatusNotFound {
		t.Fatalf("a non-SVG reply became an icon (code %d): %q", code, body)
	}
}

// An app that serves its own favicon must not also keep a frozen copy here, or
// the card shows the old logo whenever the live one has not been fetched yet.
func TestNoFrozenAppIcons(t *testing.T) {
	for _, name := range []string{"care", "cart", "closet", "gold", "home-app", "home-control", "mail", "media-app",
		"milestones", "orders-app", "osmosis-index", "session-controller", "stream", "transport-service", "vps-health"} {
		if _, err := staticFS.ReadFile("static/icons/" + name + ".svg"); err == nil {
			t.Errorf("static/icons/%s.svg is a copy of an app's own favicon; delete it", name)
		}
	}
}

// The page tells dom.js the icon set's version, and an icon asked for under it is
// kept by the browser (no question to the server on a launch or a tab switch). A
// redrawn favicon changes the version, and the old address is revalidated again.
func TestIconsKeptUnderTheSetVersion(t *testing.T) {
	iconDir = t.TempDir()
	fetchedIcons = map[string][]byte{}
	favicon := `<svg xmlns="http://www.w3.org/2000/svg" id="kept-v1"/>`
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Write([]byte(favicon))
	}))
	defer app.Close()
	services := []deploys.Service{{Name: "care", Enabled: true, PublicURL: app.URL}}
	syncIcons(services)

	setOf := func() string {
		t.Helper()
		page := string(withBadge([]byte(`<script src="/dom.js"></script></body>`)))
		i := strings.Index(page, "icons=")
		if i < 0 {
			t.Fatalf("the page does not carry the icon set's version: %s", page)
		}
		v := page[i+len("icons="):]
		return v[:strings.IndexAny(v, `&"`)]
	}
	keep := func(v string) string {
		t.Helper()
		rec := httptest.NewRecorder()
		serveIcon(rec, httptest.NewRequest("GET", "/icons/care.svg?v="+v, nil))
		return rec.Header().Get("Cache-Control")
	}

	v1 := setOf()
	if cc := keep(v1); !strings.Contains(cc, "immutable") || !strings.Contains(cc, "max-age=31536000") {
		t.Fatalf("an icon under the current set version is not kept by the browser: Cache-Control %q", cc)
	}
	if cc := keep("v999"); cc != shownThenChecked {
		t.Fatalf("an icon under another version must be revalidated: Cache-Control %q", cc)
	}

	favicon = `<svg xmlns="http://www.w3.org/2000/svg" id="kept-v2"/>`
	syncIcons(services)
	v2 := setOf()
	if v2 == v1 {
		t.Fatalf("a redrawn favicon did not change the icon set's version (%s)", v1)
	}
	if cc := keep(v1); cc != shownThenChecked {
		t.Fatalf("the old version's address is still kept after a redraw: Cache-Control %q", cc)
	}
}
