package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// Every icon comes in one file, each behind its own view, and nothing of one icon
// (a class, an id) can reach another. An icon whose style the sheet can't keep to
// itself stays on its own file, and the page says so.
func TestIconSheet(t *testing.T) {
	iconDir = t.TempDir()
	fetchedIcons = map[string][]byte{
		"care": []byte("<!--\n  Care's logo\n-->\n" + `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><style>.i{color:#123}@media (prefers-color-scheme:dark){.i{color:#456}}</style><defs><linearGradient id="g"/></defs><path class="i" fill="url(#g)" d="M0 0h1"/><use href="#g"/></svg>`),
		"gold": []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><style>path{fill:red}</style><path d="M0 0h1"/></svg>`),
	}
	iconSetChanged()

	rec := httptest.NewRecorder()
	serveIcon(rec, httptest.NewRequest("GET", "/icons/_all.svg", nil))
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/svg+xml" {
		t.Fatalf("the sheet is not served: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	sheet := rec.Body.String()
	for _, want := range []string{
		`<view id="care" viewBox="0 `,
		`.care--i{color:#123}`, `.care--i{color:#456}`, `class="care--i"`,
		`id="care--g"`, `url(#care--g)`, `href="#care--g"`,
		`viewBox="0 -64 64 64"`, // nothing named: a blank picture, not the first icon
	} {
		if !strings.Contains(sheet, want) {
			t.Errorf("sheet lacks %q", want)
		}
	}
	if strings.Contains(sheet, `<!--`) || strings.Contains(sheet, `class="i"`) || strings.Contains(sheet, `id="g"`) {
		t.Errorf("an icon's comment, class or id reached the sheet unscoped")
	}
	if strings.Contains(sheet, "fill:red") || strings.Contains(sheet, `id="gold"`) {
		t.Errorf("an icon with an element-wide style went into the sheet, where it would paint the others")
	}

	page := string(withBadge([]byte(`<script src="/dom.js"></script></body>`)))
	if !strings.Contains(page, "&solo=gold") {
		t.Fatalf("the page does not name the icon left on its own file: %s", page)
	}
	if _, body := getIcon(t, "gold"); !strings.Contains(body, "fill:red") {
		t.Fatalf("the icon left out of the sheet is no longer served on its own")
	}

	v := page[strings.Index(page, "icons=")+len("icons="):]
	v = v[:strings.IndexAny(v, `&"`)]
	rec = httptest.NewRecorder()
	serveIcon(rec, httptest.NewRequest("GET", "/icons/_all.svg?v="+v, nil))
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Fatalf("the sheet under the current set version is not kept: %q", cc)
	}
	rec2 := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/icons/_all.svg", nil)
	req.Header.Set("If-None-Match", rec.Header().Get("ETag"))
	serveIcon(rec2, req)
	if rec2.Code != 304 {
		t.Fatalf("an unchanged sheet is sent again instead of 304: %d", rec2.Code)
	}

	// A redrawn favicon rebuilds the sheet.
	fetchedIcons["care"] = []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><path id="v2" d="M0 0h1"/></svg>`)
	iconSetChanged()
	rec = httptest.NewRecorder()
	serveIcon(rec, httptest.NewRequest("GET", "/icons/_all.svg", nil))
	if !strings.Contains(rec.Body.String(), `id="care--v2"`) {
		t.Fatalf("a redrawn favicon did not reach the sheet")
	}
}
