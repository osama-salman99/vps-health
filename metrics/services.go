package metrics

import (
	"context"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Group separates the things this box exists to run from the things that keep
// it running. The dashboard shows apps large and infrastructure small.
const (
	GroupApp   = "app"
	GroupInfra = "infra"
)

// ServiceTarget is what the caller wants watched. It is deliberately not tied
// to the deployer's Service type: infrastructure units are watched here without
// ever being deployable.
type ServiceTarget struct {
	Name      string
	Unit      string // empty = nothing to ask systemd about (e.g. a static site)
	HealthURL string // empty = no HTTP check
	PublicURL string // where a human can go and look at it
	Group     string
}

// ServiceStatus is one row of the dashboard: is it up, since when, how fat, and
// does it actually answer over HTTP.
type ServiceStatus struct {
	Name      string  `json:"name"`
	Unit      string  `json:"unit"`
	Group     string  `json:"group"`
	State     string  `json:"state"` // active / inactive / failed / activating / unknown / n/a
	Sub       string  `json:"sub"`   // running / exited / dead / …
	Active    bool    `json:"active"`
	UptimeSec float64 `json:"uptime_sec"` // 0 when unknown
	MemMB     float64 `json:"mem_mb"`     // 0 when unknown
	Restarts  int     `json:"restarts"`
	HasHealth bool    `json:"has_health"`
	HTTPOk    bool    `json:"http_ok"`
	PublicURL string  `json:"url"`
}

// ReadServiceStatuses probes every target. systemctl and HTTP are both slow
// enough that a dozen services done in series would blow past the refresh
// interval, so they run concurrently.
func ReadServiceStatuses(targets []ServiceTarget) []ServiceStatus {
	out := make([]ServiceStatus, len(targets))
	bootUptime := uptimeSeconds()

	var wg sync.WaitGroup
	for i, t := range targets {
		wg.Add(1)
		go func(i int, t ServiceTarget) {
			defer wg.Done()
			out[i] = probe(t, bootUptime)
		}(i, t)
	}
	wg.Wait()
	return out
}

func probe(t ServiceTarget, bootUptime float64) ServiceStatus {
	s := ServiceStatus{
		Name:      t.Name,
		Unit:      t.Unit,
		Group:     t.Group,
		State:     "n/a",
		PublicURL: t.PublicURL,
		HasHealth: t.HealthURL != "",
	}
	if s.Group == "" {
		s.Group = GroupApp
	}

	if t.Unit != "" {
		props := showUnit(t.Unit)
		s.State = props["ActiveState"]
		s.Sub = props["SubState"]
		if s.State == "" {
			s.State = "unknown"
		}
		s.Active = s.State == "active"
		s.Restarts, _ = strconv.Atoi(props["NRestarts"])

		// MemoryCurrent is "[not set]" for units without a cgroup accounting
		// controller, and a huge sentinel on older systemd; both parse to junk.
		if mem, err := strconv.ParseUint(props["MemoryCurrent"], 10, 64); err == nil && mem < 1<<62 {
			s.MemMB = float64(mem) / 1024 / 1024
		}

		// systemd reports when the unit went active as microseconds on the same
		// monotonic clock as /proc/uptime, so the difference is its uptime — no
		// timezone parsing, no clock skew.
		if us, err := strconv.ParseUint(props["ActiveEnterTimestampMonotonic"], 10, 64); err == nil && us > 0 && s.Active {
			if up := bootUptime - float64(us)/1e6; up > 0 {
				s.UptimeSec = up
			}
		}
	}

	if t.HealthURL != "" {
		s.HTTPOk = checkHTTP(t.HealthURL)
	}
	return s
}

func showUnit(unit string) map[string]string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	out, err := exec.CommandContext(ctx, "systemctl", "show", unit,
		"-p", "ActiveState",
		"-p", "SubState",
		"-p", "ActiveEnterTimestampMonotonic",
		"-p", "MemoryCurrent",
		"-p", "NRestarts",
	).Output()
	if err != nil {
		return nil
	}

	props := make(map[string]string, 5)
	for _, line := range strings.Split(string(out), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok {
			props[k] = v
		}
	}
	return props
}

func checkHTTP(url string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	// A login redirect or a 404 still means the app is alive and serving; only a
	// server-side failure (or no answer at all) counts as unhealthy.
	return resp.StatusCode < 500
}
