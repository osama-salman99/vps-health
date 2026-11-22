package main

import (
	"strings"
	"testing"
)

// The wordmark's logo is part of every page, so it is painted with the name beside it instead of arriving
// as a separate image after it.
func TestWordmarkLogoIsDrawnWithThePage(t *testing.T) {
	for _, page := range []string{"index", "claude", "pi", "hetzner", "404", "noaccess"} {
		data, err := staticFS.ReadFile("static/" + page + ".html")
		if err != nil {
			t.Fatal(err)
		}
		out := string(withBadge(data))
		if !strings.Contains(out, `<span class="mk" aria-hidden="true" style="background:none;-webkit-mask:none;mask:none;`) || !strings.Contains(out, `<path d="M19 52H35`) {
			t.Errorf("%s.html: the logo is not drawn into the page", page)
		}
		if strings.Contains(out, `class="i" transform`) || strings.Contains(out, "prefers-color-scheme:dark){.i") {
			t.Errorf("%s.html: the favicon's own colour rule leaked into the page", page)
		}
	}
}
