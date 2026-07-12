package deployer

import (
	"sync"
	"time"
)

// A deploy stops the unit, swaps the artifact and starts it again, so for a few
// seconds systemd reports exactly what a crash reports. Everything that reacts
// to a service being down — the dashboard's alarm, the watchdog's restart-and-
// page — has to be able to tell the two apart, so a running deploy publishes
// itself here for the rest of the process to read.
type InFlight struct {
	Tag   string    `json:"tag"`
	Since time.Time `json:"since"`
}

// A deploy that never finishes must not mute a service forever: download has no
// timeout, so a stalled GitHub connection could otherwise hide a real outage for
// as long as the process lives. Everything else in a deploy is bounded well
// inside this, so a marker older than it is a leak, not a slow deploy.
const inFlightTTL = 10 * time.Minute

var (
	inFlightMu sync.RWMutex
	inFlight   = map[string]InFlight{} // service name -> deploy currently running
)

// Deploying reports the deploy running for a service, if there is one.
func Deploying(name string) (InFlight, bool) {
	inFlightMu.RLock()
	defer inFlightMu.RUnlock()
	d, ok := inFlight[name]
	if !ok || time.Since(d.Since) > inFlightTTL {
		return InFlight{}, false
	}
	return d, true
}

// DeployingAll is every deploy running right now, keyed by service name.
func DeployingAll() map[string]InFlight {
	inFlightMu.RLock()
	defer inFlightMu.RUnlock()
	out := make(map[string]InFlight, len(inFlight))
	for name, d := range inFlight {
		if time.Since(d.Since) <= inFlightTTL {
			out[name] = d
		}
	}
	return out
}

func beginDeploy(name, tag string) {
	inFlightMu.Lock()
	defer inFlightMu.Unlock()
	inFlight[name] = InFlight{Tag: tag, Since: time.Now()}
}

func endDeploy(name string) {
	inFlightMu.Lock()
	defer inFlightMu.Unlock()
	delete(inFlight, name)
}
