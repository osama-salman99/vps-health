package collector

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/osama-salman99/vps-health/metrics"
)

func shown(t *testing.T, unit string) (oom, restarts int) {
	t.Helper()
	for _, s := range latestServices.Load().([]metrics.ServiceStatus) {
		if s.Unit == unit {
			return s.OOMKills, s.Restarts
		}
	}
	t.Fatalf("%s not published", unit)
	return
}

func poll(oom, restarts int) {
	publishServices([]metrics.ServiceStatus{{Unit: "a.service", OOMKills: oom, Restarts: restarts}, {Unit: "b.service", Restarts: 1}})
}

func TestWarningsSeen(t *testing.T) {
	seenPath = filepath.Join(t.TempDir(), "seen.json")
	seen = nil

	poll(2, 3)
	if o, r := shown(t, "a.service"); o != 2 || r != 3 {
		t.Fatalf("before a tap: got %d/%d, want 2/3", o, r)
	}

	w := httptest.NewRecorder()
	HandleWarningsSeen(w, httptest.NewRequest(http.MethodPost, "/api/warnings-seen/a.service", nil))
	if w.Code != http.StatusNoContent {
		t.Fatalf("tap answered %d", w.Code)
	}
	if o, r := shown(t, "a.service"); o != 0 || r != 0 {
		t.Fatalf("after a tap: got %d/%d, want 0/0", o, r)
	}
	if _, r := shown(t, "b.service"); r != 1 {
		t.Fatalf("another service lost its warning: %d", r)
	}

	// It survives a restart of the dashboard itself.
	seen = nil
	poll(2, 4)
	if o, r := shown(t, "a.service"); o != 0 || r != 1 {
		t.Fatalf("one new restart: got %d/%d, want 0/1", o, r)
	}

	// The service was restarted by hand, so its counters start over.
	poll(2, 1)
	if o, r := shown(t, "a.service"); o != 0 || r != 1 {
		t.Fatalf("counter started over: got %d/%d, want 0/1", o, r)
	}

	w = httptest.NewRecorder()
	HandleWarningsSeen(w, httptest.NewRequest(http.MethodPost, "/api/warnings-seen/nope.service", nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("unknown service answered %d", w.Code)
	}
}
