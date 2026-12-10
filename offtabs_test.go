package main

import (
	"github.com/osama-salman99/vps-health/authz"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The hub and server deals tabs are off until set up: their links leave every page's tab
// bar, and their pages and data are not there.
func TestTabsThatAreNotSetUpAreGone(t *testing.T) {
	t.Setenv("HUB_ADDR", "")
	saved := dealsDir
	dealsDir = ""
	defer func() { dealsDir = saved }()

	page := string(withBadge(mustRead(t, "static/index.html")))
	for _, link := range []string{`class="navlink" href="/pi"`, `class="navlink" href="/hetzner"`} {
		if strings.Contains(page, link) {
			t.Errorf("the tab bar still links to %s", link)
		}
	}
	if !strings.Contains(page, `href="/claude"`) {
		t.Error("the Claude tab went too")
	}
	defer authz.SetForTest(signingKey, "owner", "http://127.0.0.1:1/api/me")()
	mux := newMux(nil)
	for _, path := range []string{"/pi", "/api/pi", "/hetzner", "/api/hetzner"} {
		r := httptest.NewRequest("GET", "https://health.example.test"+path, nil)
		r.AddCookie(cookie("owner"))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404 while it is off", path, w.Code)
		}
	}
}

func mustRead(t *testing.T, name string) []byte {
	t.Helper()
	b, err := staticFS.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
