package collector

import (
	"path/filepath"
	"testing"

	"github.com/osama-salman99/vps-health/metrics"
)

func TestOOMTimeIsWhenTheKillsLastWentUp(t *testing.T) {
	oomPath = filepath.Join(t.TempDir(), "oom.json")
	oomTimes = nil
	at := func(kills int, now int64) int64 {
		t.Helper()
		s := []metrics.ServiceStatus{{Unit: "a.service", OOMKills: kills}, {Unit: "b.service"}}
		noteOOMTimes(s, now)
		if s[1].OOMAt != 0 {
			t.Fatalf("a service that never ran out got a time: %d", s[1].OOMAt)
		}
		return s[0].OOMAt
	}
	for _, c := range []struct {
		say        string
		restart    bool
		kills      int
		now, wants int64
	}{
		{"killed before recording began: no made-up time", false, 5, 100, 0},
		{"one more", false, 6, 200, 200},
		{"nothing new", false, 6, 300, 200},
		{"the dashboard restarted", true, 6, 400, 200},
		{"killed while the dashboard was away", true, 9, 500, 500},
		{"the service restarted", false, 0, 600, 0},
		{"its first kill since", false, 1, 700, 700},
		{"the dashboard restarted again", true, 1, 800, 700},
	} {
		if c.restart {
			oomTimes = nil
		}
		if got := at(c.kills, c.now); got != c.wants {
			t.Fatalf("%s: got %d, want %d", c.say, got, c.wants)
		}
	}
}
