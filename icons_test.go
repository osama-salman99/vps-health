package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/osama-salman99/vps-health/deployer"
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
	services := []deployer.Service{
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
	syncIcons([]deployer.Service{{Name: "care", Enabled: true, PublicURL: app.URL}})
	if code, body := getIcon(t, "care"); code != http.StatusNotFound {
		t.Fatalf("a non-SVG reply became an icon (code %d): %q", code, body)
	}
}

// An app that serves its own favicon must not also keep a frozen copy here, or
// the card shows the old logo whenever the live one has not been fetched yet.
func TestNoFrozenAppIcons(t *testing.T) {
	for _, name := range []string{"care", "cart", "gold", "home-app", "home-control", "mail", "media-app",
		"milestones", "orders-app", "osmosis-index", "session-controller", "transport-service", "vps-health"} {
		if _, err := staticFS.ReadFile("static/icons/" + name + ".svg"); err == nil {
			t.Errorf("static/icons/%s.svg is a copy of an app's own favicon; delete it", name)
		}
	}
}
