package watchdog

import (
	"strings"
	"testing"

	"github.com/osama-salman99/vps-health/metrics"
)

// The dashboard may have a dead service brought back. It may not name any other unit, and it may not
// touch one that runs or that somebody switched off.
func TestOnlyAWatchedUnitThatIsDownIsRestarted(t *testing.T) {
	oldDown, oldDo := unitDown, doit
	t.Cleanup(func() { unitDown, doit = oldDown, oldDo })
	var restarted []string
	doit = func(u string) error { restarted = append(restarted, u); return nil }
	unitDown = func(u string) bool { return u == "dead.service" || u == "ssh.service" }
	watched := []metrics.ServiceTarget{{Name: "static site"}, {Unit: "dead.service"}, {Unit: "alive.service"}}

	for unit, why := range map[string]string{
		"ssh.service":              "not a unit Health watches",
		"":                         "not a unit Health watches",
		"--version":                "not a unit Health watches",
		"dead.service ssh.service": "not a unit Health watches",
		"alive.service":            "is not down",
	} {
		if err := RestartDown(unit, watched); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%q: %v, want %q", unit, err, why)
		}
	}
	if len(restarted) != 0 {
		t.Fatalf("restarted %v", restarted)
	}
	if err := RestartDown("dead.service", watched); err != nil || len(restarted) != 1 {
		t.Fatalf("the dead one: %v, restarted %v", err, restarted)
	}
}

func TestAStoppedUnitCountsAsDownOnlyWhileItIsSwitchedOn(t *testing.T) {
	// UnitDown reads systemd; a unit that does not exist is neither on nor down.
	if metrics.UnitDown("vps-health-no-such-unit.service") {
		t.Error("a unit that does not exist would be restarted")
	}
}
