package collector

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/osama-salman99/vps-health/metrics"
)

func shown(t *testing.T, unit string) int {
	t.Helper()
	for _, s := range latestServices.Load().([]metrics.ServiceStatus) {
		if s.Unit == unit {
			return s.OOMKills
		}
	}
	t.Fatalf("%s not published", unit)
	return 0
}

func poll(oom int) {
	publishServices([]metrics.ServiceStatus{{Unit: "a.service", OOMKills: oom}, {Unit: "b.service", OOMKills: 1}})
}

func TestWarningsSeen(t *testing.T) {
	seenPath = filepath.Join(t.TempDir(), "seen.json")
	seen = nil
	oomPath, oomTimes = filepath.Join(t.TempDir(), "oom.json"), nil

	poll(2)
	if o := shown(t, "a.service"); o != 2 {
		t.Fatalf("before a tap: got %d, want 2", o)
	}

	w := httptest.NewRecorder()
	HandleWarningsSeen(w, httptest.NewRequest(http.MethodPost, "/api/warnings-seen/a.service", nil))
	if w.Code != http.StatusNoContent {
		t.Fatalf("tap answered %d", w.Code)
	}
	if o := shown(t, "a.service"); o != 0 {
		t.Fatalf("after a tap: got %d, want 0", o)
	}
	if o := shown(t, "b.service"); o != 1 {
		t.Fatalf("another service lost its warning: %d", o)
	}

	// It survives a restart of the dashboard itself.
	seen = nil
	poll(3)
	if o := shown(t, "a.service"); o != 1 {
		t.Fatalf("one new out-of-memory kill: got %d, want 1", o)
	}

	// The service was restarted by hand, so its counter starts over.
	poll(1)
	if o := shown(t, "a.service"); o != 1 {
		t.Fatalf("counter started over: got %d, want 1", o)
	}

	w = httptest.NewRecorder()
	HandleWarningsSeen(w, httptest.NewRequest(http.MethodPost, "/api/warnings-seen/nope.service", nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("unknown service answered %d", w.Code)
	}
}
