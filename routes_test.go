package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/osama-salman99/vps-health/authz"
	"github.com/osama-salman99/vps-health/otel"
	"github.com/osama-salman99/vps-health/push"
)

type noTelemetry struct{}

func (noTelemetry) Snapshot() otel.Snapshot { return otel.Snapshot{} }
func (noTelemetry) Quota() otel.Limits      { return otel.Limits{} }

// Every route and who may use it. A new route fails this test until it is added here,
// so what it needs is a decision someone wrote down, not a default.
var wantRoutes = map[string]string{
	// Pages, reads and live feeds; any other method on them needs deploy.
	"/": "view", "/events": "view", "/claude": "view", "/api/claude": "view", "/api/limits": "view",
	"/hetzner": "view", "/api/hetzner": "view", "/pi": "view", "/api/pi": "view", "/api/pi/live": "view",
	"/api/pi/speed": "view", "/pi-rules.js": "view", "/builds": "view", "/config": "view", "/api/status": "view",
	"/api/pipelines": "view", "/api/deploy-metrics": "view", "/api/push/key": "view",
	// Changes, and the config with its secrets.
	"/api/config": "deploy", "/api/redeploy/": "deploy", "/api/warnings-seen/": "deploy",
	"/api/decommission/": "deploy", "/api/push/subscription": "deploy",
	// Public before privileges existed, public now.
	"/version": "public", "/favicon.svg": "public", "/favicon.png": "public", "/apple-touch-icon.png": "public",
	"/startup-dark.png": "public", "/brand.css": "public", "/tabs.css": "public",
	"/manifest.json": "public", "/icon-192.png": "public", "/icon-512.png": "public",
	"/icon-maskable-512.png": "public", "/icons/": "public", "/spa.js": "public", "/dom.js": "public",
	"/nav.js": "public", "/usage.js": "public", "/sw.js": "public", "/islands.js": "public",
	"/hooks/github": "public", "/logout": "public", "/api/fleet": "public", "/api/services": "public",
}

func kind(r authz.RouteInfo) string {
	switch {
	case r.Public:
		return "public"
	case r.Read == authz.View && r.Write == authz.Deploy:
		return "view"
	case r.Read == authz.Deploy && r.Write == authz.Deploy:
		return "deploy"
	}
	return fmt.Sprintf("read %q, write %q", r.Read, r.Write)
}

func TestEveryRouteDeclaresWhoMayUseIt(t *testing.T) {
	got := map[string]string{}
	for _, r := range newMux(noTelemetry{}).Routes() {
		if !r.Public && (!authz.ValidPrivilege(r.Read) || !authz.ValidPrivilege(r.Write)) {
			t.Errorf("%s declares no valid privilege (read %q, write %q)", r.Pattern, r.Read, r.Write)
		}
		got[r.Pattern] = kind(r)
	}
	var diffs []string
	for p, k := range got {
		if wantRoutes[p] != k {
			diffs = append(diffs, fmt.Sprintf("%s is %s, the table says %q", p, k, wantRoutes[p]))
		}
	}
	for p, k := range wantRoutes {
		if _, ok := got[p]; !ok {
			diffs = append(diffs, fmt.Sprintf("%s (%s) is in the table but not registered", p, k))
		}
	}
	sort.Strings(diffs)
	for _, d := range diffs {
		t.Error(d)
	}
	for _, r := range newInboxMux().Routes() {
		if r.Pattern != "/notify" || !r.Public {
			t.Errorf("inbox route %+v, want only a public /notify", r)
		}
	}
	for _, r := range (&otel.Store{}).Handler().Routes() {
		if !r.Public || !strings.HasPrefix(r.Pattern, "/v1/") {
			t.Errorf("OTLP route %+v, want only public /v1/ routes", r)
		}
	}
}

const signingKey = "routes-test-signing-key"

func cookie(user string) *http.Cookie {
	return &http.Cookie{Name: authz.CookieName, Value: authz.Mint(signingKey, "owner", user, time.Now().Add(time.Hour).Unix())}
}

// fakeMe stands in for osmosis-auth's /api/me.
func fakeMe(t *testing.T) (url string, grant func(c *http.Cookie, user string, privs ...string)) {
	var mu sync.Mutex
	users := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		c, err := r.Cookie(authz.CookieName)
		if err == nil {
			if body, ok := users[c.Value]; ok {
				fmt.Fprint(w, body)
				return
			}
		}
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"user":null,"role":null,"privileges":[]}`)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/api/me", func(c *http.Cookie, user string, privs ...string) {
		mu.Lock()
		defer mu.Unlock()
		users[c.Value] = fmt.Sprintf(`{"user":%q,"owner":false,"role":"guest","privileges":["%s"]}`, user, strings.Join(privs, `","`))
	}
}

func request(h http.Handler, method, path string, c *http.Cookie, accept string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "https://health.example.test"+path, nil)
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	if accept != "" {
		r.Header.Set("Accept", accept)
	}
	if c != nil {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// concrete turns a route pattern into a path it serves.
func concrete(pattern string) string {
	if strings.HasSuffix(pattern, "/") && pattern != "/" {
		return pattern + "nothing-by-this-name"
	}
	return pattern
}

// The landing page reads these two cross-origin without credentials; they stay public
// with their CORS header, and every other /api/ route refuses a caller with no cookie.
func TestOnlyFleetAndServicesAreOpenAPIs(t *testing.T) {
	me, _ := fakeMe(t)
	defer authz.SetForTest(signingKey, "owner", me)()
	mux := newMux(noTelemetry{})
	for _, p := range []string{"/api/fleet", "/api/services"} {
		w := request(mux, "GET", p, nil, "")
		if w.Code != http.StatusOK || w.Header().Get("Access-Control-Allow-Origin") != "https://example.test" ||
			w.Header().Get("Content-Type") != "application/json" {
			t.Errorf("%s with no cookie: %d, CORS %q, type %q", p, w.Code, w.Header().Get("Access-Control-Allow-Origin"), w.Header().Get("Content-Type"))
		}
	}
	n := 0
	for _, r := range mux.Routes() {
		if !strings.HasPrefix(r.Pattern, "/api/") || r.Pattern == "/api/fleet" || r.Pattern == "/api/services" {
			continue
		}
		for _, method := range []string{"GET", "POST", "PUT"} {
			n++
			if w := request(mux, method, concrete(r.Pattern), nil, ""); w.Code != http.StatusUnauthorized {
				t.Errorf("%s %s with no cookie: %d, want 401", method, r.Pattern, w.Code)
			}
		}
	}
	if n < 3*15 {
		t.Fatalf("only %d checks: the route list is not what it should be", n)
	}
}

// Every walled page sends a stranger to the sign-in, as before.
func TestAnonymousPagesGoToTheSignIn(t *testing.T) {
	me, _ := fakeMe(t)
	defer authz.SetForTest(signingKey, "owner", me)()
	mux := newMux(noTelemetry{})
	for _, p := range []string{"/", "/builds", "/config", "/claude", "/pi", "/hetzner", "/events", "/no-such-page"} {
		w := request(mux, "GET", p, nil, "text/html")
		if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "https://auth.example.test/?next=https%3A%2F%2Fhealth.example.test") {
			t.Errorf("%s: %d to %q", p, w.Code, w.Header().Get("Location"))
		}
	}
}

// The owner sees exactly what they saw before, with osmosis-auth not even there.
func TestOwnerSeesEverythingWithoutOsmosisAuth(t *testing.T) {
	defer authz.SetForTest(signingKey, "owner", "http://127.0.0.1:1/api/me")()
	oldPath := push.Path
	push.Path = filepath.Join(t.TempDir(), "push.json") // /api/push/key makes a key on first use
	defer func() { push.Path = oldPath }()
	mux := newMux(noTelemetry{})
	owner := cookie("owner")
	for _, p := range []string{"/", "/builds", "/config", "/claude", "/pi", "/hetzner", "/api/limits", "/api/claude", "/api/push/key"} {
		if w := request(mux, "GET", p, owner, "text/html"); w.Code != http.StatusOK {
			t.Errorf("owner %s: %d", p, w.Code)
		}
	}
	if w := request(mux, "GET", "/no-such-page", owner, "text/html"); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "Nothing monitoring here") {
		t.Errorf("owner, unknown page: %d, want the 404 page", w.Code)
	}
	// The handler itself answers (an unknown service), so the owner got through.
	if w := request(mux, "POST", "/api/redeploy/nothing-by-this-name", owner, ""); w.Code != http.StatusNotFound {
		t.Errorf("owner redeploy: %d, want the handler's 404", w.Code)
	}
}

func TestGuestsGetOnlyWhatTheyHold(t *testing.T) {
	me, grant := fakeMe(t)
	defer authz.SetForTest(signingKey, "owner", me)()
	mux := newMux(noTelemetry{})
	viewer, deployer, lights, gone := cookie("vera"), cookie("dan"), cookie("gus"), cookie("ghost")
	grant(viewer, "vera", "health:view")
	grant(deployer, "dan", "health:view", "health:deploy")
	grant(lights, "gus", "home-control:lights")

	cases := []struct {
		who    string
		c      *http.Cookie
		method string
		path   string
		code   int
	}{
		{"viewer", viewer, "GET", "/builds", 200},
		{"viewer", viewer, "GET", "/api/limits", 200},
		{"viewer", viewer, "GET", "/api/config", 403}, // holds the GitHub token
		{"viewer", viewer, "PUT", "/api/config", 403},
		{"viewer", viewer, "POST", "/api/redeploy/nothing-by-this-name", 403},
		{"viewer", viewer, "POST", "/api/decommission/nothing-by-this-name", 403},
		{"viewer", viewer, "POST", "/api/warnings-seen/nothing-by-this-name", 403},
		{"viewer", viewer, "PUT", "/api/push/subscription", 403},
		{"viewer", viewer, "POST", "/api/pi/speed", 403},
		{"deployer", deployer, "POST", "/api/redeploy/nothing-by-this-name", 404}, // reached the handler
		{"lights only", lights, "GET", "/api/limits", 403},
		{"lights only", lights, "GET", "/api/fleet", 200},
		{"unknown to osmosis-auth", gone, "GET", "/api/status", 403},
	}
	for _, c := range cases {
		if w := request(mux, c.method, c.path, c.c, ""); w.Code != c.code {
			t.Errorf("%s %s %s: %d, want %d (%s)", c.who, c.method, c.path, w.Code, c.code, strings.TrimSpace(w.Body.String()))
		}
	}
}

// Signed in with none of Health's privileges: the no-access page, never the sign-in.
func TestNoAccessPage(t *testing.T) {
	me, grant := fakeMe(t)
	defer authz.SetForTest(signingKey, "owner", me)()
	lights := cookie("gus")
	grant(lights, "gus", "home-control:lights")
	w := request(newMux(noTelemetry{}), "GET", "/builds?tab=1", lights, "text/html,application/xhtml+xml")
	body := w.Body.String()
	if w.Code != http.StatusForbidden || w.Header().Get("Content-Type") != "text/html; charset=utf-8" {
		t.Fatalf("%d %q, want a 403 page", w.Code, w.Header().Get("Content-Type"))
	}
	for _, want := range []string{
		">Health<", "Ask the owner for access.",
		`href="https://auth.example.test/logout?next=https%3A%2F%2Fhealth.example.test%2Fbuilds%3Ftab%3D1"`,
		`<div id="osmosis-ver">`, "@media (hover: hover) and (pointer: fine)", "touchstart",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("no-access page lacks %q", want)
		}
	}
	if strings.Contains(body, "{{") || strings.Contains(body, "·") {
		t.Error("no-access page has a placeholder or a middle dot left in it")
	}
}

// The GitHub webhook is public: no cookie, and its own signature check answers.
func TestWebhookIsJudgedByItsSignatureNotACookie(t *testing.T) {
	me, _ := fakeMe(t)
	defer authz.SetForTest(signingKey, "owner", me)()
	w := request(newMux(noTelemetry{}), "POST", "/hooks/github", nil, "")
	if w.Code == http.StatusOK || w.Code == http.StatusSeeOther || strings.TrimSpace(w.Body.String()) == "unauthorized" {
		t.Fatalf("%d %q: the webhook's own check did not answer", w.Code, w.Body.String())
	}
}

func TestInboxAnswersOnlyNotify(t *testing.T) {
	if w := request(newInboxMux(), "GET", "/other", nil, ""); w.Code != http.StatusNotFound {
		t.Fatalf("%d, want 404", w.Code)
	}
}
