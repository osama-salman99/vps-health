package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/osama-salman99/vps-health/deploys"

	"github.com/osama-salman99/vps-health/site"
)

// The card icons follow each app's own favicon, so a redrawn favicon shows up on
// the dashboard without touching this repo. Every few minutes the server fetches
// each app's /favicon.svg and keeps the last good copy, in memory and on disk: the
// dashboard has to draw a service most clearly at the moment that service is down,
// which is exactly when its favicon would fail to load. static/icons holds only
// the icons of things that serve no favicon of their own (the login service, the
// infrastructure units); an app's logo is never copied there, so its favicon stays
// the one source of truth.
var (
	iconDir      = site.Data("icons")
	iconInterval = 5 * time.Minute
	iconClient   = &http.Client{Timeout: 5 * time.Second}
	iconMaxBytes = int64(64 << 10)

	fetchedMu    sync.RWMutex
	fetchedIcons = map[string][]byte{}
)

func startIconSync() {
	loadSavedIcons()
	for {
		syncIcons(append(deploys.Get().Services, alsoKept()...))
		time.Sleep(iconInterval)
	}
}

// alsoKept is Admin: a page of the login service with a logo of its own. No unit stands behind it, so it is not
// among the services, but the launcher shows it beside them and takes every icon from here.
func alsoKept() []deploys.Service {
	if site.Domain() == "" {
		return nil
	}
	return []deploys.Service{{Name: "admin", Enabled: true, PublicURL: site.URL("admin", "")}}
}

func loadSavedIcons() {
	files, _ := filepath.Glob(filepath.Join(iconDir, "*.svg"))
	fetchedMu.Lock()
	defer fetchedMu.Unlock()
	for _, f := range files {
		if data, err := os.ReadFile(f); err == nil && looksLikeSVG(data) {
			fetchedIcons[strings.TrimSuffix(filepath.Base(f), ".svg")] = data
		}
	}
	iconSetChanged()
}

func syncIcons(services []deploys.Service) {
	for _, s := range services {
		if !s.Enabled || !iconName.MatchString(s.Name+".svg") {
			continue
		}
		u := faviconURL(s)
		if u == "" {
			continue
		}
		data, err := fetchIcon(u)
		if _, have := fetchedIcon(s.Name); err != nil && !have && s.PublicURL != "" {
			// A new app: the local address is its first copy's, which is not running while the second serves.
			data, err = fetchIcon(strings.TrimSuffix(s.PublicURL, "/") + "/favicon.svg")
		}
		if err != nil {
			continue // keep whatever we had; a down service is the normal case here
		}
		fetchedMu.RLock()
		same := bytes.Equal(fetchedIcons[s.Name], data)
		fetchedMu.RUnlock()
		if same {
			continue
		}
		fetchedMu.Lock()
		fetchedIcons[s.Name] = data
		fetchedMu.Unlock()
		iconSetChanged()
		if err := os.MkdirAll(iconDir, 0o755); err == nil {
			if err := os.WriteFile(filepath.Join(iconDir, s.Name+".svg"), data, 0o644); err != nil {
				log.Printf("icons: saving %s: %v", s.Name, err)
			}
		}
	}
}

// faviconURL asks the app itself on the VPS when its health check is local, so the
// fetch skips Cloudflare and its cache; otherwise it goes through the public site.
func faviconURL(s deploys.Service) string {
	if h, err := url.Parse(s.HealthURL); err == nil && (h.Hostname() == "localhost" || h.Hostname() == "127.0.0.1") {
		return h.Scheme + "://" + h.Host + "/favicon.svg"
	}
	if s.PublicURL != "" {
		return strings.TrimSuffix(s.PublicURL, "/") + "/favicon.svg"
	}
	return ""
}

func fetchIcon(u string) ([]byte, error) {
	resp, err := iconClient.Get(u)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "image/svg+xml") {
		return nil, os.ErrNotExist
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, iconMaxBytes+1))
	if err != nil || int64(len(data)) > iconMaxBytes || !looksLikeSVG(data) {
		return nil, os.ErrInvalid
	}
	return data, nil
}

// looksLikeSVG skips a leading XML declaration and comments (most of the apps'
// favicons open with a comment naming the logo) and wants an <svg> element next.
func looksLikeSVG(data []byte) bool {
	t := bytes.TrimSpace(data)
	for {
		switch {
		case bytes.HasPrefix(t, []byte("<?xml")):
			end := bytes.Index(t, []byte("?>"))
			if end < 0 {
				return false
			}
			t = bytes.TrimSpace(t[end+2:])
		case bytes.HasPrefix(t, []byte("<!--")):
			end := bytes.Index(t, []byte("-->"))
			if end < 0 {
				return false
			}
			t = bytes.TrimSpace(t[end+3:])
		default:
			return bytes.HasPrefix(t, []byte("<svg"))
		}
	}
}

func fetchedIcon(name string) ([]byte, bool) {
	fetchedMu.RLock()
	defer fetchedMu.RUnlock()
	data, ok := fetchedIcons[name]
	return data, ok
}

// iconData is the icon as served: the latest copy of the app's favicon, else the embedded one.
func iconData(name string) ([]byte, bool) {
	if data, ok := fetchedIcon(name); ok {
		return data, true
	}
	data, err := staticFS.ReadFile("static/icons/" + name + ".svg")
	return data, err == nil
}

// An icon picks its colour itself, by the phone's look (a prefers-color-scheme block in its style). An iPhone
// sometimes reads a picture before a home-screen app has been told it is dark, and never draws it again: a deep
// icon on a dark page. So a page can ask for the look it is in (?look=dark, ?look=light) and gets the same icon
// with that already decided, and no such block left in it.
var lookBlock = regexp.MustCompile(`@media\s*\(\s*prefers-color-scheme\s*:\s*(dark|light)\s*\)\s*\{((?:[^{}]*\{[^{}]*\})*[^{}]*)\}`)

// inLook is an icon (or the sheet) in the look asked for; any other look leaves it as it is.
func inLook(data []byte, look string) []byte {
	if look != "dark" && look != "light" {
		return data
	}
	return lookBlock.ReplaceAllFunc(data, func(block []byte) []byte {
		m := lookBlock.FindSubmatch(block)
		if string(m[1]) == look {
			return m[2] // in its place, so it still overrides the rules before it
		}
		return nil
	})
}

// The icon set's version: a short hash of every icon as it is served right now.
// Each page carries it (withIconVersion tags dom.js's address with it), dom.js puts
// it on every icon address, and an icon asked for under the current version may be
// kept by the browser for a year. So a launch or a tab switch draws the icons from
// the phone's own copies without asking the server first. A redrawn favicon changes
// the version, so the next page load asks for the new icons; an address carrying
// any other version (a page loaded before the change, or none) is revalidated as
// before. Cloudflare's 4-hour edge rule doesn't matter here: it only ever shortened
// the browser's keep, and a new version is a new address.
var (
	iconSetMu sync.Mutex
	iconSetV  string // "" until worked out again
)

func iconSetChanged() {
	iconSetMu.Lock()
	iconSetV = ""
	iconSetMu.Unlock()
}

func iconSetVersion() string {
	iconSetMu.Lock()
	defer iconSetMu.Unlock()
	if iconSetV != "" {
		return iconSetV
	}
	sorted := iconNames()
	h := sha256.New()
	for _, n := range sorted {
		data, _ := iconData(n)
		sum := sha256.Sum256(data)
		h.Write([]byte(n + "\x00"))
		h.Write(sum[:])
	}
	iconSetV = hex.EncodeToString(h.Sum(nil)[:6])
	return iconSetV
}

// iconNames lists every icon there is: the embedded ones and the fetched favicons, sorted.
func iconNames() []string {
	names := map[string]bool{}
	if entries, err := fs.ReadDir(staticFS, "static/icons"); err == nil {
		for _, e := range entries {
			if n := e.Name(); strings.HasSuffix(n, ".svg") {
				names[strings.TrimSuffix(n, ".svg")] = true
			}
		}
	}
	fetchedMu.RLock()
	for n := range fetchedIcons {
		names[n] = true
	}
	fetchedMu.RUnlock()
	sorted := make([]string, 0, len(names))
	for n := range names {
		sorted = append(sorted, n)
	}
	sort.Strings(sorted)
	return sorted
}

// withIconVersion tags the page's dom.js address with the icon set's version
// (src="/dom.js?icons=<set>&v=<build>"), for dom.js to read and put on the icons,
// and names the icons the sheet could not hold (&solo=a,b), which dom.js asks for one by one.
func withIconVersion(data []byte) []byte {
	tag := []byte(`src="/dom.js`)
	i := bytes.Index(data, tag)
	if i < 0 {
		return data
	}
	j := i + len(tag)
	_, solo, v := iconSheet()
	q := "?icons=" + v
	if len(solo) > 0 {
		q += "&solo=" + strings.Join(solo, ",")
	}
	if j < len(data) && data[j] == '?' {
		q += "&"
		j++
	}
	out := make([]byte, 0, len(data)+len(q))
	out = append(out, data[:i+len(tag)]...)
	out = append(out, q...)
	return append(out, data[j:]...)
}

// serveIcon hands out a service's icon (iconData). Asked for under the current icon
// set version it may be kept for a year; otherwise the browser revalidates it each
// time (cheap, by ETag), as fetched icons change on the apps' schedule, not Health's.
func serveIcon(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/icons/")
	if name == iconSheetName {
		serveIconSheet(w, r)
		return
	}
	// The name comes off the wire, so it does not get to pick a path.
	if name == "" || !iconName.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	data, ok := iconData(strings.TrimSuffix(name, ".svg"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	data = inLook(data, r.URL.Query().Get("look"))
	sum := sha256.Sum256(data)
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`
	w.Header().Set("Content-Type", "image/svg+xml")
	if v := r.URL.Query().Get("v"); v != "" && v == iconSetVersion() {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		// The launcher's tiles ask without a version on every open: shown at once, checked behind.
		w.Header().Set("Cache-Control", shownThenChecked)
	}
	w.Header().Set("ETag", etag)
	// Another app's file served from this origin: never let it run script here if opened directly.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if inm := strings.TrimPrefix(strings.TrimSpace(r.Header.Get("If-None-Match")), "W/"); inm == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Write(data)
}
