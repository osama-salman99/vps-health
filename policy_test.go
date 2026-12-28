package main

import (
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/osama-salman99/vps-health/authz"
)

// Every page names the scripts of every page, as a tab switch puts one page into another's document, and holds no
// script the browser would refuse: none in an attribute, none from another company's server.
func TestEveryPageNamesTheScriptsThatMayRun(t *testing.T) {
	me, grant := fakeMe(t)
	defer authz.SetForTest(me)()
	viewer, nobody := cookie("vera"), cookie("nora")
	grant(viewer, "vera", "health:view")
	grant(nobody, "nora")
	mux := newMux(noTelemetry{})
	pages := map[string]*httptest.ResponseRecorder{
		"/": request(mux, "GET", "/", viewer, "text/html"), "/claude": request(mux, "GET", "/claude", viewer, "text/html"),
		"/pi": request(mux, "GET", "/pi", viewer, "text/html"), "/hetzner": request(mux, "GET", "/hetzner", viewer, "text/html"),
		"/missing": request(mux, "GET", "/missing", viewer, "text/html"), "no access": request(mux, "GET", "/", nobody, "text/html"),
	}
	policy := pagePolicy()
	if strings.Contains(policy, "script-src 'self' https://example.test 'sha256-") == false || strings.Contains(policy, "unsafe-eval") {
		t.Fatalf("policy %s", policy)
	}
	attribute := regexp.MustCompile(`<[a-z][^<>]*\son[a-z]+=`)
	for name, rec := range pages {
		if got := rec.Header().Get("Content-Security-Policy"); got != policy {
			t.Errorf("%s says %q, want the one policy", name, got)
		}
		body := rec.Body.Bytes()
		scripts := inlineScripts(body)
		if len(scripts) == 0 {
			t.Errorf("%s holds no script: not the page this test means", name)
		}
		for _, s := range scripts {
			if !strings.Contains(policy, fingerprint(s)) || !strings.Contains(policy, fingerprint("(function(){\n"+s+"\n})();")) {
				t.Errorf("%s holds a script that would not run: %.80s", name, s)
			}
		}
		if m := attribute.Find(body); m != nil {
			t.Errorf("%s holds a script in an attribute, which never runs: %s", name, m)
		}
	}
	tag := pages["/"].Header().Get("Last-Modified")
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("If-Modified-Since", tag)
	w := httptest.NewRecorder()
	writePage(w, r, pages["/"].Body.Bytes())
	if w.Code != 304 || w.Header().Get("Content-Security-Policy") != policy {
		t.Errorf("not modified: %d, policy %q", w.Code, w.Header().Get("Content-Security-Policy"))
	}
	if n := len(policy); n > 4000 {
		t.Errorf("the policy is %d bytes: too much for a header", n)
	}
}

// spa.js wraps the scripts of a page it puts in place exactly as the policy names them.
func TestTabSwitchRunsScriptsAsNamed(t *testing.T) {
	data, _ := staticFS.ReadFile("static/spa.js")
	if !strings.Contains(string(data), `s.textContent = '(function(){\n' + old.textContent + '\n})();';`) {
		t.Error("spa.js wraps a page's scripts another way than policy.go names them: a tab switch would run none")
	}
}

func TestNoScriptFromAnotherServer(t *testing.T) {
	for _, name := range []string{"index.html", "claude.html", "hetzner.html", "pi.html", "404.html", "noaccess.html", "spa.js", "dom.js", "nav.js", "usage.js", "islands.js", "pi-rules.js"} {
		data, err := staticFS.ReadFile("static/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if m := regexp.MustCompile(`(?:from|import\(|src=|<link[^>]*href=)\s*['"]https?://[^'"]+`).Find(data); m != nil {
			t.Errorf("%s takes something from another server: %s", name, m)
		}
	}
}
