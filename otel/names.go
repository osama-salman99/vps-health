package otel

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"
)

// Session ids are long random strings, so the recent-replies list shows the
// name the session was given instead — "Health", "Sessions", "VPS". Only the
// session controller knows those names: they come from the /rename record in
// each session's own transcript, and it already publishes the mapping.
//
// A request straight to its loopback port carries no forwarded headers, and with
// the X-Session-Names header it is let in without the sign-in wall, answered with
// each session's name and ids only. Without that header the controller asks for a
// login, so another server on the VPS that is talked into fetching a link cannot
// read the list. If the controller is down or
// slow we simply keep the last mapping we had and fall back to the short id —
// this is a nicety on a dashboard, never a reason to hold the page up.
const sessionsAPI = "http://127.0.0.1:8221/api/sessions"

// namesHeader is what the controller looks for on this lookup.
const namesHeader = "X-Session-Names"

type sessionListing struct {
	Sessions []struct {
		Title     string `json:"title"`
		SessionID string `json:"session_id"`
		BridgeID  string `json:"bridge_id"` // the id in its claude.ai link, which commits name
	} `json:"sessions"`
}

// RunSessionNames refreshes the id-to-name mapping on a ticker.
func (s *Store) RunSessionNames(interval time.Duration) {
	url := os.Getenv("SESSIONS_API")
	if url == "" {
		url = sessionsAPI
	}
	client := &http.Client{Timeout: 4 * time.Second}
	var lastErr string
	fetch := func() {
		names, links, err := fetchSessionNames(client, url)
		if err != nil {
			// Log a change of state only — the poll is frequent and a controller
			// restart would otherwise fill the journal with the same line.
			if e := err.Error(); e != lastErr {
				log.Printf("claude session names: %v (keeping the last mapping)", e)
				lastErr = e
			}
			return
		}
		lastErr = ""
		s.mergeNames(names, links)
	}
	fetch()
	for range time.Tick(interval) {
		fetch()
	}
}

// mergeNames folds a fresh listing into what we already know. It merges rather
// than replaces because the controller only lists the most recent thirty
// sessions, and a reply from one that has since dropped off should keep the
// name we already learned for it. A rename still wins — the fresh listing is
// written over the old entry. The reset is only a backstop so the map cannot
// grow forever.
func (s *Store) mergeNames(names, links map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.names == nil || len(s.names) > 1000 {
		s.names = make(map[string]string, len(names))
	}
	for id, name := range names {
		s.names[id] = name
	}
	if s.links == nil || len(s.links) > 1000 {
		s.links = make(map[string]string, len(links))
	}
	for id, name := range links {
		s.links[id] = name
	}
}

// NameForLink is the name of the session whose claude.ai link carries this id
// ("session_01…"), or "" when no session we have seen had it. Every commit a
// session makes ends with that link, which is how a deploy is traced back to
// the session that pushed it.
func (s *Store) NameForLink(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.links[id]
}

func fetchSessionNames(client *http.Client, url string) (map[string]string, map[string]string, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set(namesHeader, "1")
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("session list answered %s", resp.Status)
	}
	var listing sessionListing
	if err := json.NewDecoder(resp.Body).Decode(&listing); err != nil {
		return nil, nil, err
	}
	names := make(map[string]string, len(listing.Sessions))
	links := make(map[string]string, len(listing.Sessions))
	for _, sess := range listing.Sessions {
		if sess.SessionID != "" && sess.Title != "" {
			names[sess.SessionID] = sess.Title
			if sess.BridgeID != "" {
				links[sess.BridgeID] = sess.Title
			}
		}
	}
	return names, links, nil
}
