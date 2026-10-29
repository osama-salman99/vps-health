package deployer

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// slotFixture is a slotted service whose copy b answers health checks on srv.
func slotFixture(t *testing.T, healthy bool) (Service, *[]string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !healthy {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	t.Cleanup(srv.Close)
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	p, _ := strconv.Atoi(port)

	dir := t.TempDir()
	s := Service{Name: "media-app", Unit: "media-app@.service", Kind: KindJar,
		Target:        filepath.Join(dir, "app.jar"),
		HealthURL:     "http://127.0.0.1:" + strconv.Itoa(p-slotOffset) + "/actuator/health",
		Upstream:      "127.0.0.1:8240",
		HealthWaitSec: 1, Slots: true}

	var calls []string
	oldCtl, oldReload, oldDir, oldDrain := systemctl, reloadCaddy, slotsDir, drainWait
	oldActive, oldPoll := unitActive, healthPollEvery
	systemctl = func(_ time.Duration, args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		return nil
	}
	reloadCaddy = func() error { calls = append(calls, "reload caddy"); return nil }
	slotsDir, drainWait = filepath.Join(dir, "caddy"), 0
	unitActive, healthPollEvery = func(string) string { return "active" }, 20*time.Millisecond
	t.Cleanup(func() {
		systemctl, reloadCaddy, slotsDir, drainWait = oldCtl, oldReload, oldDir, oldDrain
		unitActive, healthPollEvery = oldActive, oldPoll
	})
	return s, &calls
}

func newJar(t *testing.T) string {
	p := filepath.Join(t.TempDir(), "new.jar")
	if err := os.WriteFile(p, []byte("PK new release"), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// Everyone else sees the copy that is serving: its unit and its ports.
func TestLiveFollowsTheServingCopy(t *testing.T) {
	s, _ := slotFixture(t, true)
	s.HealthURL = "http://localhost:8241/actuator/health"
	if got := live(s); got.Unit != "media-app@a.service" || got.HealthURL != s.HealthURL || got.Upstream != "127.0.0.1:8240" {
		t.Fatalf("with no record copy a should serve, got %+v", got)
	}
	os.WriteFile(activeSlotPath(s), []byte("b"), 0o644)
	if got := live(s); got.Unit != "media-app@b.service" || got.HealthURL != "http://localhost:8246/actuator/health" || got.Upstream != "127.0.0.1:8245" {
		t.Fatalf("copy b should serve on ports +5, got %+v", got)
	}
}

// A healthy release gets traffic, and only then is the old copy stopped.
func TestSwitchSlotsMovesTrafficOnceHealthy(t *testing.T) {
	s, calls := slotFixture(t, true)
	if err := switchSlots(s, newJar(t), "v2"); err != nil {
		t.Fatal(err)
	}
	want := []string{"restart media-app@b.service", "reload caddy", "enable media-app@b.service",
		"disable media-app@a.service", "stop media-app@a.service"}
	if strings.Join(*calls, ", ") != strings.Join(want, ", ") {
		t.Fatalf("calls %q, want %q", *calls, want)
	}
	if activeSlot(s) != "b" {
		t.Error("copy b should now be recorded as serving")
	}
	up, _ := os.ReadFile(filepath.Join(slotsDir, "media-app.caddy"))
	if !strings.Contains(string(up), "reverse_proxy 127.0.0.1:8245\n") {
		t.Errorf("caddy upstream = %q, want copy b's port", up)
	}
	if b, _ := os.ReadFile(slotJar(s, "b")); string(b) != "PK new release" {
		t.Errorf("copy b runs %q, want the new jar", b)
	}
}

// A release that never gets healthy is never switched to, and the old copy is left alone.
func TestSwitchSlotsLeavesTheOldCopyServingWhenUnhealthy(t *testing.T) {
	s, calls := slotFixture(t, false)
	if err := switchSlots(s, newJar(t), "v2"); err == nil {
		t.Fatal("an unhealthy release must fail the deploy")
	}
	if got := strings.Join(*calls, ", "); got != "restart media-app@b.service, stop media-app@b.service" {
		t.Fatalf("calls %q, want only the new copy started and stopped", got)
	}
	if activeSlot(s) != "a" {
		t.Error("copy a must still be recorded as serving")
	}
	if _, err := os.Stat(filepath.Join(slotsDir, "media-app.caddy")); err == nil {
		t.Error("caddy must not have been pointed anywhere")
	}
}

// If Caddy will not take the new config, it keeps serving the old copy, and so must the file.
func TestSwitchSlotsUndoesTheUpstreamWhenCaddyRefuses(t *testing.T) {
	s, calls := slotFixture(t, true)
	reloadCaddy = func() error { *calls = append(*calls, "reload caddy"); return errors.New("bad config") }
	if err := switchSlots(s, newJar(t), "v2"); err == nil {
		t.Fatal("a refused reload must fail the deploy")
	}
	up, _ := os.ReadFile(filepath.Join(slotsDir, "media-app.caddy"))
	if !strings.Contains(string(up), "reverse_proxy 127.0.0.1:8240\n") || activeSlot(s) != "a" {
		t.Fatalf("upstream %q / slot %s, want copy a kept", up, activeSlot(s))
	}
	if last := (*calls)[len(*calls)-1]; last != "stop media-app@b.service" {
		t.Errorf("last call %q, want the new copy stopped", last)
	}
}

// When copy b serves, the next deploy goes back to copy a on its own ports, not b's ports shifted twice.
func TestSwitchSlotsBackToA(t *testing.T) {
	s, calls := slotFixture(t, true)
	mu.Lock()
	prev := cfg
	cfg = Config{Services: []Service{s}}
	mu.Unlock()
	defer func() { mu.Lock(); cfg = prev; mu.Unlock() }()
	os.WriteFile(activeSlotPath(s), []byte("b"), 0o644)
	// Copy a's health URL is the fixture's server minus five; point copy a at the server instead.
	mu.Lock()
	cfg.Services[0].HealthURL = shiftPort(s.HealthURL, "b")
	mu.Unlock()

	if err := switchSlots(live(Get().Services[0]), newJar(t), "v3"); err != nil {
		t.Fatal(err)
	}
	if (*calls)[0] != "restart media-app@a.service" || activeSlot(s) != "a" {
		t.Fatalf("calls %q, want copy a started and recorded", *calls)
	}
	up, _ := os.ReadFile(filepath.Join(slotsDir, "media-app.caddy"))
	if !strings.Contains(string(up), "reverse_proxy 127.0.0.1:8240\n") {
		t.Errorf("caddy upstream = %q, want copy a's port", up)
	}
}
