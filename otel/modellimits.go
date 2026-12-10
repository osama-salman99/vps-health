package otel

import (
	"bytes"
	"encoding/json"
	"log"
	"os"
	"time"

	"github.com/osama-salman99/vps-health/site"
)

// The per-model weekly limits come only from the usage address,
// which turns away about half of all reads as too frequent. Kept in memory only,
// they vanished on every restart and stayed gone until a read got through, which
// could take a good while. So the last ones read are also kept on disk and put
// back at start-up, each with the time it was read so the page can say how old
// it is.
var modelLimitsFile = site.Data("claude-model-limits.json")

// loadModelLimits returns the saved limits whose week has not yet reset. A
// missing or unreadable file just means there is nothing to show yet.
func loadModelLimits(path string, now time.Time) []ModelLimit {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var saved []ModelLimit
	if err := json.Unmarshal(b, &saved); err != nil {
		log.Printf("claude model limits: ignoring %s: %v", path, err)
		return nil
	}
	out := saved[:0]
	for _, m := range saved {
		if m.Reset == 0 || m.Reset > now.Unix() {
			out = append(out, m)
		}
	}
	return out
}

// saveModelLimits writes the limits through a temporary file, so a crash
// mid-write never leaves half a file behind. It skips the write when nothing
// changed, which is most minutes.
func saveModelLimits(path string, models []ModelLimit) {
	b, err := json.Marshal(models)
	if err != nil {
		return
	}
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, b) {
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		log.Printf("claude model limits: save: %v", err)
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		log.Printf("claude model limits: save: %v", err)
	}
}
