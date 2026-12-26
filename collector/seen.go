package collector

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/osama-salman99/vps-health/deploys"
	"github.com/osama-salman99/vps-health/metrics"

	"github.com/osama-salman99/vps-health/site"
)

// Warnings a person has seen. A service's out-of-memory count is a
// total since it started, so its warning chip would stay on its card until
// the next deploy. Tapping a chip records the counts as they stand ("seen up to
// here"), and from then on only what happens after counts: the chip is gone, and
// comes back with the first new event. A total below the one recorded means the
// counter started over (the service was restarted or redeployed), so that part
// of the record is dropped and everything counts again.

type seenCounts struct {
	OOMKills int `json:"oom_kills"`
}

var (
	seenMu    sync.Mutex
	seenPath  = site.Data("warnings-seen.json")
	seen      map[string]seenCounts // by unit
	latestRaw = map[string]seenCounts{}
	rawStatus []metrics.ServiceStatus // the last poll, before anything seen is taken off
)

func loadSeenLocked() {
	if seen != nil {
		return
	}
	seen = map[string]seenCounts{}
	if b, err := os.ReadFile(seenPath); err == nil {
		if err := json.Unmarshal(b, &seen); err != nil {
			log.Printf("collector: %s unreadable, starting empty: %v", seenPath, err)
			seen = map[string]seenCounts{}
		}
	}
}

func saveSeenLocked() {
	b, _ := json.Marshal(seen)
	tmp := seenPath + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		log.Printf("collector: saving seen warnings: %v", err)
		return
	}
	if err := os.Rename(tmp, seenPath); err != nil {
		log.Printf("collector: saving seen warnings: %v", err)
	}
}

// publishServices takes what has been seen off a fresh poll and makes it the one
// every snapshot reads.
func publishServices(statuses []metrics.ServiceStatus) {
	seenMu.Lock()
	defer seenMu.Unlock()
	noteOOMTimes(statuses, time.Now().Unix())
	rawStatus = statuses
	latestRaw = make(map[string]seenCounts, len(statuses))
	for _, s := range statuses {
		latestRaw[s.Unit] = seenCounts{s.OOMKills}
	}
	storeSeenLocked()
}

func storeSeenLocked() {
	loadSeenLocked()
	out := make([]metrics.ServiceStatus, len(rawStatus))
	copy(out, rawStatus)
	changed := false
	for i := range out {
		s := &out[i]
		a, ok := seen[s.Unit]
		if !ok {
			continue
		}
		if s.OOMKills < a.OOMKills {
			a.OOMKills, changed = 0, true
		}
		if a == (seenCounts{}) {
			delete(seen, s.Unit)
			continue
		}
		seen[s.Unit] = a
		if s.OOMKills -= a.OOMKills; s.OOMKills == 0 {
			s.OOMAt = 0
		}
	}
	if changed {
		saveSeenLocked()
	}
	latestServices.Store(out)
}

// HandleWarningsSeen marks one service's warnings as seen: POST
// /api/warnings-seen/<unit>. The page drops the chip at once; the next snapshot,
// within a second, agrees.
func HandleWarningsSeen(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !deploys.SameOriginOnly(w, r) {
		return
	}
	unit := strings.TrimPrefix(r.URL.Path, "/api/warnings-seen/")
	seenMu.Lock()
	defer seenMu.Unlock()
	raw, ok := latestRaw[unit]
	if !ok || unit == "" {
		http.Error(w, "unknown service", http.StatusNotFound)
		return
	}
	loadSeenLocked()
	if raw == (seenCounts{}) {
		delete(seen, unit)
	} else {
		seen[unit] = raw
	}
	saveSeenLocked()
	storeSeenLocked()
	w.WriteHeader(http.StatusNoContent)
}
