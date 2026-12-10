// Package opens keeps how long the owner's apps really took to open on the phone.
//
// Test browsers and the iPhone simulator only estimate an opening. The shared opening script
// (osmosis-start.js on the domain) measures each real one as the home-screen app, from the phone's own
// clock, and sends those numbers here once the opening is over: how long the connection and the page
// took, when the page was read, when iOS settled the window, when the opening started and when its
// cover was gone. Only numbers are kept, with the app's address and the time; a week of them at most.
//
// POST /api/opens comes from every app under the domain, so unlike Health's other changes it accepts a
// same-site request, but only from a page on the domain, only numbers under known names, only small
// bodies and only so many an hour. The worst a script on another page on the domain could do with it is
// add made-up timings, which no decision reads. GET /api/opens returns each app's medians.
package opens

import (
	"bufio"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/osama-salman99/vps-health/site"
)

// Fields are the numbers an opening may send, all in milliseconds from the start of the page's load
// unless said otherwise. Anything else in a body is dropped.
var Fields = []string{
	"dns", "conn", // name lookup and connection (0 when an open connection was reused)
	"first", "page", // first byte of the page, and its last byte
	"kept",         // 1 when the page came from the phone's store without the network
	"read", "load", // page read (DOMContentLoaded) and page loaded
	"frame", "fit", // the first frame, and when iOS had fitted the window around the status bar
	"steady", "at", // when the window was steady, and when the opening started
	"ms",     // how long the opening took to measure its parts
	"gone",   // when the cover was gone: the app is fully there
	"light",  // 1 in light mode
	"script", // how long the opening script itself took to arrive (a round trip when the phone checks its kept copy first)
}

const (
	maxBody   = 2048
	keepFor   = 7 * 24 * time.Hour
	maxRows   = 5000
	perHour   = 240
	maxNumber = 120000
)

// Open is one real opening.
type Open struct {
	T   int64          `json:"t"`   // when it was received, Unix seconds
	App string         `json:"app"` // the app's address, from the request's Origin
	N   map[string]int `json:"n"`
}

// Health runs as two copies (a and b) that take turns, so nothing is kept in memory between calls: every call
// reads the file, which holds a week at most (5000 openings, about a megabyte).
var (
	mu      sync.Mutex
	Path    = site.Data("opens.jsonl")
	hourAt  time.Time
	hourN   int
	nowFunc = time.Now
)

// Handle takes one opening (POST) or returns each app's medians (GET).
func Handle(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		take(w, r)
	case http.MethodGet, http.MethodHead:
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(Summary())
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// appOf returns the host on the domain a request came from, or "" when it did not come from one.
func appOf(r *http.Request) string {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "", "same-origin", "same-site":
	default:
		return ""
	}
	o := r.Header.Get("Origin")
	if o == "" {
		return ""
	}
	u, err := url.Parse(o)
	if err != nil || u.Scheme != "https" || u.Port() != "" {
		return ""
	}
	h := strings.ToLower(u.Hostname())
	if !site.OnDomain(h) {
		return ""
	}
	return h
}

func take(w http.ResponseWriter, r *http.Request) {
	app := appOf(r)
	if app == "" {
		http.Error(w, "only a page on this site may send an opening", http.StatusForbidden)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil || len(body) > maxBody {
		http.Error(w, "too large", http.StatusRequestEntityTooLarge)
		return
	}
	var in map[string]any
	dec := json.NewDecoder(strings.NewReader(string(body)))
	dec.UseNumber()
	if err := dec.Decode(&in); err != nil {
		http.Error(w, "not an opening", http.StatusBadRequest)
		return
	}
	n := map[string]int{}
	for _, f := range Fields {
		v, ok := in[f].(json.Number)
		if !ok {
			continue
		}
		x, err := v.Float64()
		if err != nil || x < 0 || x > maxNumber {
			continue
		}
		n[f] = int(x + 0.5)
	}
	if len(n) == 0 {
		http.Error(w, "not an opening", http.StatusBadRequest)
		return
	}
	if !add(Open{T: nowFunc().Unix(), App: app, N: n}) {
		http.Error(w, "too many openings this hour", http.StatusTooManyRequests)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func readLocked() []Open {
	f, err := os.Open(Path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var rows []Open
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var o Open
		if json.Unmarshal(sc.Bytes(), &o) == nil && o.App != "" {
			rows = append(rows, o)
		}
	}
	return rows
}

// add keeps one opening and reports whether it was taken (false past the hourly limit).
func add(o Open) bool {
	mu.Lock()
	defer mu.Unlock()
	now := nowFunc()
	if now.Sub(hourAt) >= time.Hour {
		hourAt, hourN = now, 0
	}
	if hourN >= perHour {
		return false
	}
	hourN++
	rows := append(readLocked(), o)
	cut := now.Add(-keepFor).Unix()
	drop := 0
	for drop < len(rows) && (rows[drop].T < cut || len(rows)-drop > maxRows) {
		drop++
	}
	if drop > 0 {
		rewriteLocked(rows[drop:])
		return true
	}
	line, _ := json.Marshal(o)
	f, err := os.OpenFile(Path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		log.Printf("opens: %v", err)
		return true
	}
	defer f.Close()
	if _, err := f.Write(append(line, '\n')); err != nil {
		log.Printf("opens: %v", err)
	}
	return true
}

func rewriteLocked(rows []Open) {
	tmp := Path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		log.Printf("opens: %v", err)
		return
	}
	bw := bufio.NewWriter(f)
	for _, o := range rows {
		line, _ := json.Marshal(o)
		bw.Write(append(line, '\n'))
	}
	if err := bw.Flush(); err != nil {
		f.Close()
		log.Printf("opens: %v", err)
		return
	}
	f.Close()
	if err := os.Rename(tmp, Path); err != nil {
		log.Printf("opens: %v", err)
	}
}

// AppSummary is one app's openings over the last week: how many, and the median of each number.
type AppSummary struct {
	App    string         `json:"app"`
	Count  int            `json:"count"`
	Median map[string]int `json:"median"`
	Last   int64          `json:"last"` // the newest opening, Unix seconds
}

// Summary returns each app's medians over the last week, the most opened app first.
func Summary() []AppSummary {
	mu.Lock()
	rows := readLocked()
	mu.Unlock()
	cut := nowFunc().Add(-keepFor).Unix()
	by := map[string][]Open{}
	for _, o := range rows {
		if o.T >= cut {
			by[o.App] = append(by[o.App], o)
		}
	}
	out := make([]AppSummary, 0, len(by))
	for app, list := range by {
		s := AppSummary{App: app, Count: len(list), Median: map[string]int{}}
		for _, f := range Fields {
			var v []int
			for _, o := range list {
				if x, ok := o.N[f]; ok {
					v = append(v, x)
				}
			}
			if len(v) > 0 {
				sort.Ints(v)
				s.Median[f] = v[len(v)/2]
			}
		}
		for _, o := range list {
			if o.T > s.Last {
				s.Last = o.T
			}
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].App < out[j].App
	})
	return out
}
