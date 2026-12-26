package collector

import (
	"encoding/json"
	"log"
	"os"

	"github.com/osama-salman99/vps-health/metrics"
	"github.com/osama-salman99/vps-health/site"
)

// When a service last ran out of memory. The kernel only keeps a total of the
// processes it killed, and one bad quarter of an hour can kill hundreds, so the
// total reads as hundreds of problems. The time says what matters: just now, or
// this morning and over. It is the poll that first saw the total go up, kept on
// disk so a restart of the dashboard does not lose it.

type oomRecord struct {
	Kills int   `json:"kills"`
	At    int64 `json:"at"` // Unix seconds, 0 when it happened before recording began
}

var (
	oomPath  = site.Data("oom-times.json")
	oomTimes map[string]oomRecord // by unit, only those with kills
)

// noteOOMTimes records the kills that are new in this poll and puts the time of
// the latest on each service. The caller holds seenMu.
func noteOOMTimes(statuses []metrics.ServiceStatus, now int64) {
	first := false
	if oomTimes == nil {
		oomTimes = map[string]oomRecord{}
		b, err := os.ReadFile(oomPath)
		if err != nil {
			first = true // nothing to compare with, so no time to give
		} else if err := json.Unmarshal(b, &oomTimes); err != nil {
			log.Printf("collector: %s unreadable, starting empty: %v", oomPath, err)
			oomTimes, first = map[string]oomRecord{}, true
		}
	}
	changed := first
	for i := range statuses {
		s := &statuses[i]
		old := oomTimes[s.Unit]
		if s.OOMKills != old.Kills {
			rec := oomRecord{Kills: s.OOMKills, At: old.At}
			switch {
			case s.OOMKills == 0:
				rec.At = 0
			case !first: // more than before, or a counter that started over and is not at zero
				rec.At = now
			}
			if rec.Kills == 0 {
				delete(oomTimes, s.Unit)
			} else {
				oomTimes[s.Unit] = rec
			}
			changed = true
		}
		s.OOMAt = oomTimes[s.Unit].At
	}
	if !changed {
		return
	}
	b, _ := json.Marshal(oomTimes)
	tmp := oomPath + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		log.Printf("collector: saving out-of-memory times: %v", err)
		return
	}
	if err := os.Rename(tmp, oomPath); err != nil {
		log.Printf("collector: saving out-of-memory times: %v", err)
	}
}
