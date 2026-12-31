package watchdog

import (
	"context"
	"fmt"
	"log"
	"os/exec"
	"time"

	"github.com/osama-salman99/vps-health/collector"
	"github.com/osama-salman99/vps-health/metrics"
	"github.com/osama-salman99/vps-health/ntfy"
	"github.com/osama-salman99/vps-health/rootjobs"
)

const (
	restartAfter  = 30 * time.Second
	notifyAfter   = 60 * time.Second
	checkInterval = 10 * time.Second
)

type serviceState struct {
	downSince        time.Time
	restartAttempted bool
	notifiedDown     bool
}

func Run() {
	states := make(map[string]*serviceState)

	ticker := time.NewTicker(checkInterval)
	defer ticker.Stop()

	for range ticker.C {
		snap, ok := collector.Latest()
		if !ok {
			continue
		}
		for _, svc := range snap.Services {
			check(svc, states)
		}
		checkHelper(rootjobs.Away())
	}
}

func check(svc metrics.ServiceStatus, states map[string]*serviceState) {
	// Three things that look like an outage but are not, and restarting or
	// paging for any of them is worse than doing nothing:
	//   - a static site has no unit to restart
	//   - "unknown" means we could not ask systemd, not that the unit is gone
	//   - a disabled unit is off because someone switched it off
	if svc.Unit == "" || svc.State == "unknown" || !svc.Enabled {
		delete(states, svc.Name)
		return
	}

	// A deploy is already restarting this unit on purpose. Stand back entirely —
	// and without touching the state, because a deploy is not a recovery: if the
	// service was down before it started, it is still down, and clearing the
	// timers here would page "recovered" for a service nobody has fixed yet.
	if svc.Deploying {
		return
	}

	st, ok := states[svc.Name]
	if !ok {
		st = &serviceState{}
		states[svc.Name] = st
	}

	// "activating" is on its way up; only a definitive stop counts as down.
	if !svc.Down() {
		if st.notifiedDown {
			log.Printf("watchdog: %s recovered, sending notification", svc.Name)
			ntfy.Send("watchdog", "Service Recovered", fmt.Sprintf("%s is back up", svc.Name), "white_check_mark", "default")
			st.notifiedDown = false
		}
		st.downSince = time.Time{}
		st.restartAttempted = false
		return
	}

	if st.downSince.IsZero() {
		st.downSince = time.Now()
		log.Printf("watchdog: %s went down", svc.Name)
		return
	}

	down := time.Since(st.downSince)

	if down >= restartAfter && !st.restartAttempted {
		log.Printf("watchdog: restarting %s (down %v)", svc.Name, down.Round(time.Second))
		restart(svc.Unit)
		st.restartAttempted = true
	}

	if down >= notifyAfter && !st.notifiedDown {
		log.Printf("watchdog: notifying %s down (down %v)", svc.Name, down.Round(time.Second))
		ntfy.Send("watchdog", "Service Down", fmt.Sprintf("%s has been down for over 1 minute", svc.Name), "rotating_light", "high")
		st.notifiedDown = true
	}
}

var helperReported bool

// checkHelper says so when the root helper does not answer: without it nothing gets restarted.
func checkHelper(away time.Duration) {
	switch {
	case away >= notifyAfter && !helperReported:
		helperReported = true
		log.Printf("watchdog: the root helper has not answered for %v", away.Round(time.Second))
		ntfy.Send("watchdog", "Health cannot restart services", "Its root helper is not answering, so a service that stops stays down", "rotating_light", "high")
	case away == 0 && helperReported:
		helperReported = false
		log.Print("watchdog: the root helper answers again")
		ntfy.Send("watchdog", "Health can restart services again", "Its root helper is back", "white_check_mark", "default")
	}
}

func restart(unit string) {
	var err error
	if rootjobs.On() {
		err = rootjobs.Call("restart", unit, restartTimeout+5*time.Second, nil)
	} else {
		err = systemctlRestart(unit)
	}
	if err != nil {
		log.Printf("watchdog: failed to restart %s: %v", unit, err)
	}
}

const restartTimeout = 15 * time.Second

func systemctlRestart(unit string) error {
	ctx, cancel := context.WithTimeout(context.Background(), restartTimeout)
	defer cancel()
	return exec.CommandContext(ctx, "systemctl", "restart", unit).Run()
}

// What RestartDown asks, swappable for tests.
var (
	unitDown = metrics.UnitDown
	doit     = systemctlRestart
)

// RestartDown is the helper's side of a restart. It trusts nothing it is told: the unit must be one
// Health watches (watched is the helper's own list), and systemd itself must say that it is switched
// on and stopped. So the dashboard can bring a dead service back, and never stop or restart a live one.
func RestartDown(unit string, watched []metrics.ServiceTarget) error {
	known := false
	for _, t := range watched {
		known = known || (t.Unit != "" && t.Unit == unit)
	}
	if !known {
		return fmt.Errorf("%.80q is not a unit Health watches", unit)
	}
	if !unitDown(unit) {
		return fmt.Errorf("%s is not down", unit)
	}
	return doit(unit)
}

// ntfy sending (with the ASCII-Title fold, and the deadline that keeps a hung
// POST from stalling this ticker loop) now lives in the shared ntfy package.
