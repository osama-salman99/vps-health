package main

import (
	"strings"
	"testing"
)

// Every tab page loads the one shared tab bar, and each deploy's pages point at
// that deploy's copy (the edge caches CSS for hours).
func TestPagesShareTabsCSS(t *testing.T) {
	for _, page := range []string{"index", "claude", "pi", "hetzner", "builds", "config"} {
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
