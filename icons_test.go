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
	for _, name := range []string{"admin", "care", "cart", "closet", "gold", "home-app", "home-control", "mail", "media-app",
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

// A page asks for the look it is in and gets an icon with nothing left to decide, so the
// phone can't draw the other one; asked for without a look, an icon still decides by itself.
func TestIconInThePagesLook(t *testing.T) {
	iconDir = t.TempDir()
	const (
		head = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><style>`
		tail = `</style><path class="i" d="M0 0h1"/></svg>`
		care = head + `.i{color:#123}@media (prefers-color-scheme:dark){.i{color:#456}.j{color:#457}}.k{color:#458}` + tail
		cart = head + `.i{color:#abc}@media (prefers-color-scheme: light) { .i{color:#def} }` + tail
		gold = head + `.i{color:#789}` + tail
	)
	fetchedIcons = map[string][]byte{"care": []byte(care), "cart": []byte(cart), "gold": []byte(gold)}
	iconSetChanged()
	ask := func(address string) *httptest.ResponseRecorder {
		t.Helper()
		rec := httptest.NewRecorder()
		serveIcon(rec, httptest.NewRequest("GET", address, nil))
		if rec.Code != 200 {
			t.Fatalf("%s: %d", address, rec.Code)
		}
		return rec
	}

	for address, want := range map[string]string{
		"/icons/care.svg":             care,
		"/icons/care.svg?look=":       care,
		"/icons/care.svg?look=purple": care,
		"/icons/care.svg?look=dark":   head + `.i{color:#123}.i{color:#456}.j{color:#457}.k{color:#458}` + tail,
		"/icons/care.svg?look=light":  head + `.i{color:#123}.k{color:#458}` + tail,
		"/icons/cart.svg?look=dark":   head + `.i{color:#abc}` + tail,
		"/icons/cart.svg?look=light":  head + `.i{color:#abc} .i{color:#def} ` + tail,
		"/icons/gold.svg?look=dark":   gold,
		"/icons/gold.svg?look=light":  gold,
	} {
		if got := ask(address).Body.String(); got != want {
			t.Errorf("%s\n got %s\nwant %s", address, got, want)
		}
	}

	for _, file := range []string{"care", "_all"} {
		tags := map[string]bool{}
		for _, look := range []string{"", "dark", "light"} {
			address := "/icons/" + file + ".svg?look=" + look
			rec := ask(address)
			tag := rec.Header().Get("ETag")
			if tags[tag] {
				t.Errorf("%s carries another look's ETag", address)
			}
			tags[tag] = true
			if rec.Header().Get("Cache-Control") != shownThenChecked || rec.Header().Get("Content-Security-Policy") == "" {
				t.Errorf("%s lost its cache or security headers: %v", address, rec.Header())
			}
			if cc := ask(address + "&v=" + iconSetVersion()).Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
				t.Errorf("%s under the current set version is not kept: %q", address, cc)
			}
			if decided := !strings.Contains(rec.Body.String(), "prefers-color-scheme"); decided != (look != "") {
				t.Errorf("%s: colour already decided = %v", address, decided)
			}
		}
	}
	if s := ask("/icons/_all.svg?look=dark").Body.String(); !strings.Contains(s, `.care--i{color:#123}.care--i{color:#456}`) || strings.Contains(s, "#def") {
		t.Errorf("the sheet in the dark look: %s", s)
	}
	if s := ask("/icons/_all.svg?look=light").Body.String(); strings.Contains(s, "#456") || !strings.Contains(s, `.cart--i{color:#def}`) {
		t.Errorf("the sheet in the light look: %s", s)
	}
}

// Admin has no unit of its own, so Deploy's list lacks it; its icon is kept like the others for the launcher.
func TestAdminsIconIsKept(t *testing.T) {
	t.Setenv("BASE_DOMAIN", "example.org")
	also := alsoKept()
	if len(also) != 1 || also[0].Name != "admin" || faviconURL(also[0]) != "https://admin.example.org/favicon.svg" {
		t.Fatalf("Admin's icon is not fetched from its own page: %+v", also)
	}
	t.Setenv("BASE_DOMAIN", "")
	if len(alsoKept()) != 0 {
		t.Fatal("without a site there is no Admin to ask")
	}
}

// A new app's first release may be served by its second copy, while the address Health knows is the first's: its
// icon then comes from its public address. An app whose icon is known keeps it instead.
func TestANewAppsIconComesFromItsPublicAddress(t *testing.T) {
	iconDir = t.TempDir()
	fetchedIcons = map[string][]byte{}
	icon := `<svg xmlns="http://www.w3.org/2000/svg" id="public"/>`
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/svg+xml")
		_, _ = w.Write([]byte(icon))
	}))
	defer app.Close()
	off := []deploys.Service{{Name: "newapp", Enabled: true, HealthURL: "http://127.0.0.1:1/actuator/health", PublicURL: app.URL}}
	syncIcons(off)
	if _, body := getIcon(t, "newapp"); !strings.Contains(body, `id="public"`) {
		t.Fatalf("no icon from the public address: %q", body)
	}
	icon = `<svg xmlns="http://www.w3.org/2000/svg" id="newer"/>`
	syncIcons(off)
	if _, body := getIcon(t, "newapp"); !strings.Contains(body, `id="public"`) {
		t.Fatalf("a kept icon was replaced from the public address: %q", body)
	}
}
