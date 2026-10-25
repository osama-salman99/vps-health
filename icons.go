package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/osama-salman99/vps-health/deployer"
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
	iconDir      = "/opt/vps-health/icons"
	iconInterval = 5 * time.Minute
	iconClient   = &http.Client{Timeout: 5 * time.Second}
	iconMaxBytes = int64(64 << 10)

	fetchedMu    sync.RWMutex
	fetchedIcons = map[string][]byte{}
)

func startIconSync() {
	loadSavedIcons()
	for {
		syncIcons(deployer.Get().Services)
		time.Sleep(iconInterval)
	}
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
}

func syncIcons(services []deployer.Service) {
	for _, s := range services {
		if !s.Enabled || !iconName.MatchString(s.Name+".svg") {
			continue
		}
		u := faviconURL(s)
		if u == "" {
			continue
		}
		data, err := fetchIcon(u)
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
		if err := os.MkdirAll(iconDir, 0o755); err == nil {
			if err := os.WriteFile(filepath.Join(iconDir, s.Name+".svg"), data, 0o644); err != nil {
				log.Printf("icons: saving %s: %v", s.Name, err)
			}
		}
	}
}

// faviconURL asks the app itself on the VPS when its health check is local, so the
// fetch skips Cloudflare and its cache; otherwise it goes through the public site.
func faviconURL(s deployer.Service) string {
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

// serveIcon hands out a service's icon: the latest copy of its favicon, else the
// embedded one. Fetched icons change on the apps' schedule, not Health's, so the
// browser revalidates each time (cheap, by ETag) rather than caching for a day.
func serveIcon(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/icons/")
	// The name comes off the wire, so it does not get to pick a path.
	if name == "" || !iconName.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	data, ok := fetchedIcon(strings.TrimSuffix(name, ".svg"))
	if !ok {
		var err error
		if data, err = staticFS.ReadFile("static/icons/" + name); err != nil {
			http.NotFound(w, r)
			return
		}
	}
	sum := sha256.Sum256(data)
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("ETag", etag)
	// Another app's file served from this origin: never let it run script here if opened directly.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Write(data)
}
