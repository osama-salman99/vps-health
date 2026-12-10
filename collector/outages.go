package collector

import (
	"bufio"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/osama-salman99/vps-health/metrics"

	"github.com/osama-salman99/vps-health/site"
)

// Outages: when each service was down or not answering, for the "Last 7 days" strip in its sheet.
//
// The services are polled every 10 seconds. An outage starts after two bad polls in a row (one slow
// health check is not an outage) and is dated from the first of them; it ends at the first good poll.
// While Deploy installs a release, or a service is switched off on purpose, nothing counts, and an
// outage under way ends there.
//
// Each outage is appended to outagesPath as one JSON line when it ends. Both copies of Health poll and
// append, so the reader merges the overlapping copies of one outage. An outage still under way lives
// in memory only: a restart of Health in the middle of one finds it again two polls later.

// Outage is one stretch of a service being down (stopped) or sick (running, its health check failing).
type Outage struct {
	Name  string `json:"name,omitempty"`
	Kind  string `json:"kind,omitempty"`
	Start int64  `json:"start,omitempty"`
	End   int64  `json:"end,omitempty"` // 0 while it lasts
	// Only on the file's first line: when recording began, so a week not yet watched is not read as up.
	Since int64 `json:"since,omitempty"`
}

const (
	outageWeek = 7 * 24 * 3600
	badToStart = 2  // bad polls in a row before an outage starts
	mergeGap   = 30 // seconds: outages of one service this close are one (the two copies poll 10 s apart at most)
)

type outageBook struct {
	mu   sync.Mutex
	path string
	bad  map[string]int     // bad polls in a row
	from map[string]int64   // the first of them
	open map[string]*Outage // started and not yet over
}

var outages = newOutageBook(site.Data("outages.jsonl"))

func newOutageBook(path string) *outageBook {
	return &outageBook{path: path, bad: map[string]int{}, from: map[string]int64{}, open: map[string]*Outage{}}
}

// health says what a poll means for the record: "down", "sick", "ok", or "" when nothing counts
// (deploying, switched off on purpose, or a state that could not be read). The same rules as the page's.
func health(s metrics.ServiceStatus) string {
	switch {
	case s.Deploying, s.Unit != "" && !s.Enabled && s.State != "active":
		return ""
	case s.Unit != "" && (s.State == "inactive" || s.State == "failed"):
		return "down"
	case s.State == "active" && s.HasHealth && !s.HTTPOk:
		return "sick"
	case s.State == "unknown":
		return ""
	}
	return "ok"
}

// record takes one poll of every service.
func (b *outageBook) record(statuses []metrics.ServiceStatus, now int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, s := range statuses {
		n, k := s.Name, health(s)
		if k == "down" || k == "sick" {
			if b.bad[n]++; b.bad[n] == 1 {
				b.from[n] = now
			}
			if o := b.open[n]; o != nil {
				if k == "down" {
					o.Kind = "down" // stopped beats not answering
				}
			} else if b.bad[n] >= badToStart {
				b.open[n] = &Outage{Name: n, Kind: k, Start: b.from[n]}
			}
			continue
		}
		if o := b.open[n]; o != nil {
			o.End = now
			b.appendLocked(*o)
			delete(b.open, n)
		}
		delete(b.bad, n)
		delete(b.from, n)
	}
}

func (b *outageBook) appendLocked(o Outage) {
	_, err := os.Stat(b.path)
	f, ferr := os.OpenFile(b.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if ferr != nil {
		log.Printf("collector: recording an outage: %v", ferr)
		return
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	if os.IsNotExist(err) {
		enc.Encode(Outage{Since: o.Start})
	}
	enc.Encode(o)
}

// begin marks when recording started, the first time Health runs with it.
func (b *outageBook) begin(now int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, err := os.Stat(b.path); os.IsNotExist(err) {
		if f, err := os.OpenFile(b.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
			json.NewEncoder(f).Encode(Outage{Since: now})
			f.Close()
		}
	}
}

// Week is what the sheets read: since when the last 7 days are known, and each service's outages in
// them, oldest first, an outage under way with End 0.
type Week struct {
	Now   int64               `json:"now"`
	Since int64               `json:"since"`
	Apps  map[string][]Outage `json:"apps"`
}

func (b *outageBook) week(now int64) Week {
	b.mu.Lock()
	var all []Outage
	since := int64(0)
	if f, err := os.Open(b.path); err == nil {
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			var o Outage
			if json.Unmarshal(sc.Bytes(), &o) != nil {
				continue
			}
			if o.Since > 0 {
				if since == 0 || o.Since < since {
					since = o.Since
				}
				continue
			}
			if o.Name != "" && o.End >= now-outageWeek {
				all = append(all, o)
			}
		}
		f.Close()
	}
	for _, o := range b.open {
		all = append(all, *o)
	}
	b.mu.Unlock()

	if since == 0 {
		since = now // no first line: nothing is known yet
	}
	since = max(since, now-outageWeek)
	w := Week{Now: now, Since: since, Apps: map[string][]Outage{}}
	sort.Slice(all, func(i, j int) bool { return all[i].Start < all[j].Start })
	for _, o := range all {
		name := o.Name
		o.Name, o.Start = "", max(o.Start, now-outageWeek)
		list := w.Apps[name]
		if n := len(list); n > 0 && (list[n-1].End == 0 || o.Start <= list[n-1].End+mergeGap) {
			last := &list[n-1]
			if last.End != 0 && (o.End == 0 || o.End > last.End) {
				last.End = o.End
			}
			if o.Kind == "down" {
				last.Kind = "down"
			}
			continue
		}
		w.Apps[name] = append(list, o)
	}
	return w
}

// HandleOutages serves the last 7 days: GET /api/outages.
func HandleOutages(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(outages.week(time.Now().Unix()))
}
