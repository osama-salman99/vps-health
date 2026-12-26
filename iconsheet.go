package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
)

// The icon sheet: every icon in one SVG file, each one shown through its own <view>
// (/icons/_all.svg#care). The phone reads each SVG picture as a small document of its
// own, and Health's first screen holds about twenty icons: at phone speed that cost
// the opening about 190 ms. One file is read once, and the page opens that much sooner.
//
// The icons are drawn on top of each other in one document, so nothing of one may reach
// another: each icon's classes and ids get its name in front. An icon whose style the
// sheet can't keep to itself (anything but class rules, an import, a link out) stays
// on its own file, and the page is told so (withIconVersion adds it to "solo=").
//
// "_all" can never be a service's name: iconName takes letters, digits and dashes only.
const iconSheetName = "_all.svg"

var (
	sheetMu   sync.Mutex
	sheetV    string // the icon set version the sheet below was built for
	sheetData []byte
	sheetSolo []string
)

var (
	svgComment  = regexp.MustCompile(`(?s)<!--.*?-->`)
	svgViewBox  = regexp.MustCompile(`\bviewBox\s*=\s*"([^"]*)"`)
	svgStyle    = regexp.MustCompile(`(?s)<style[^>]*>(.*?)</style>`)
	svgClass    = regexp.MustCompile(`\bclass\s*=\s*"([^"]*)"`)
	svgID       = regexp.MustCompile(`\bid\s*=\s*"([^"]*)"`)
	svgURLRef   = regexp.MustCompile(`url\(\s*#([^)\s]+)\s*\)`)
	svgHrefRef  = regexp.MustCompile(`((?:xlink:)?href\s*=\s*")#([^"]*)"`)
	svgRootAttr = regexp.MustCompile(`\s([a-zA-Z:-]+)\s*=\s*"([^"]*)"`)
	cssRule     = regexp.MustCompile(`([^{}]*)\{([^{}]*)\}`)
	cssClassSel = regexp.MustCompile(`^\.([A-Za-z_][\w-]*)$`)
	cssMedia    = regexp.MustCompile(`@media[^{]*\{`)
)

// svgRoot returns the root element's attributes and what is inside it, skipping a
// leading XML declaration and comments.
func svgRoot(data []byte) (attrs, body string, ok bool) {
	t := strings.TrimSpace(string(data))
	for {
		switch {
		case strings.HasPrefix(t, "<?xml"):
			end := strings.Index(t, "?>")
			if end < 0 {
				return "", "", false
			}
			t = strings.TrimSpace(t[end+2:])
			continue
		case strings.HasPrefix(t, "<!--"):
			end := strings.Index(t, "-->")
			if end < 0 {
				return "", "", false
			}
			t = strings.TrimSpace(t[end+3:])
			continue
		}
		break
	}
	if !strings.HasPrefix(t, "<svg") {
		return "", "", false
	}
	end := strings.Index(t, ">")
	if end < 0 {
		return "", "", false
	}
	if strings.HasSuffix(t[:end], "/") {
		return t[4 : end-1], "", true
	}
	close := strings.LastIndex(t, "</svg>")
	if close < end {
		return "", "", false
	}
	return t[4:end], t[end+1 : close], true
}

// scopeStyle gives every class in a style its icon's name in front. It answers false
// for any style that is not made only of class rules (plain or inside @media), as
// such a style would reach the other icons in the sheet.
func scopeStyle(css, prefix string, classes map[string]bool) (string, bool) {
	if strings.Contains(css, "@import") || strings.Contains(css, "url(") || strings.Contains(css, "\\") {
		return "", false
	}
	flat := cssMedia.ReplaceAllString(css, "")
	rest := cssRule.ReplaceAllStringFunc(flat, func(rule string) string {
		m := cssRule.FindStringSubmatch(rule)
		for _, sel := range strings.Split(m[1], ",") {
			c := cssClassSel.FindStringSubmatch(strings.TrimSpace(sel))
			if c == nil {
				classes["\x00"] = true // marks a selector the sheet can't scope
				continue
			}
			classes[c[1]] = true
		}
		return ""
	})
	if classes["\x00"] || strings.Trim(rest, " \t\r\n}") != "" {
		return "", false
	}
	out := css
	for c := range classes {
		out = regexp.MustCompile(`\.`+regexp.QuoteMeta(c)+`([\s,{])`).ReplaceAllString(out, "."+prefix+c+"$1")
	}
	return out, true
}

// sheetPart is one icon's piece of the sheet, drawn at height y: its <view>, its own
// <svg> with the original viewBox, and its style, all with its name in front.
func sheetPart(name string, data []byte, y int) (part, style string, ok bool) {
	attrs, body, ok := svgRoot(data)
	if !ok {
		return "", "", false
	}
	vb := svgViewBox.FindStringSubmatch(attrs)
	if vb == nil || strings.Contains(body, "<script") || strings.Contains(body, "<foreignObject") {
		return "", "", false
	}
	prefix := name + "--"
	classes := map[string]bool{}
	var css strings.Builder
	for _, m := range svgStyle.FindAllStringSubmatch(body, -1) {
		s, ok := scopeStyle(m[1], prefix, classes)
		if !ok {
			return "", "", false
		}
		css.WriteString(s)
	}
	body = svgComment.ReplaceAllString(svgStyle.ReplaceAllString(body, ""), "")
	// The root's own attributes other than its size go on the icon's <svg> in the sheet.
	var keep strings.Builder
	for _, a := range svgRootAttr.FindAllStringSubmatch(" "+attrs, -1) {
		switch a[1] {
		case "xmlns", "xmlns:xlink", "width", "height", "viewBox", "x", "y", "version":
			continue
		}
		fmt.Fprintf(&keep, ` %s="%s"`, a[1], a[2])
	}
	el := fmt.Sprintf(`<svg y="%d" width="64" height="64" viewBox="%s"%s>%s</svg>`, y, vb[1], keep.String(), body)
	el = svgClass.ReplaceAllStringFunc(el, func(s string) string {
		list := strings.Fields(svgClass.FindStringSubmatch(s)[1])
		for i, c := range list {
			if classes[c] {
				list[i] = prefix + c
			}
		}
		return `class="` + strings.Join(list, " ") + `"`
	})
	el = svgID.ReplaceAllString(el, `id="`+prefix+`$1"`)
	el = svgURLRef.ReplaceAllString(el, `url(#`+prefix+`$1)`)
	el = svgHrefRef.ReplaceAllString(el, `${1}#`+prefix+`$2"`)
	return fmt.Sprintf(`<view id="%s" viewBox="0 %d 64 64"/>`, name, y) + el, css.String(), true
}

// iconSheet builds the sheet for the icon set as it is now (and the names left on
// their own files), once per set version.
func iconSheet() ([]byte, []string, string) {
	v := iconSetVersion()
	sheetMu.Lock()
	defer sheetMu.Unlock()
	if sheetV == v && sheetData != nil {
		return sheetData, sheetSolo, v
	}
	var parts, styles strings.Builder
	var solo []string
	y := 0
	for _, n := range iconNames() {
		data, _ := iconData(n)
		part, style, ok := sheetPart(n, data, y)
		if !ok {
			solo = append(solo, n)
			continue
		}
		parts.WriteString(part)
		styles.WriteString(style)
		y += 64
	}
	// With no view named, the sheet shows the empty square above the first icon: a
	// service with no icon gets a blank picture, never another app's logo.
	sheetData = []byte(`<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" width="64" height="64" viewBox="0 -64 64 64"><style>` +
		styles.String() + `</style>` + parts.String() + `</svg>`)
	sheetSolo, sheetV = solo, v
	return sheetData, sheetSolo, v
}

func serveIconSheet(w http.ResponseWriter, r *http.Request) {
	data, _, v := iconSheet()
	data = inLook(data, r.URL.Query().Get("look"))
	sum := sha256.Sum256(data)
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`
	w.Header().Set("Content-Type", "image/svg+xml")
	if q := r.URL.Query().Get("v"); q != "" && q == v {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", shownThenChecked)
	}
	w.Header().Set("ETag", etag)
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if inm := strings.TrimPrefix(strings.TrimSpace(r.Header.Get("If-None-Match")), "W/"); inm == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Write(data)
}
