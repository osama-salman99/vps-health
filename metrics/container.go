package metrics

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// The Coder workspace container is the largest single consumer on this VPS — more
// than any crawler — and the only thing running on it with a memory limit of its
// own. It is where the Claude sessions live, and it can OOM-kill one
// of them against its own cap while the host still had RAM to spare.
//
// It is not a systemd unit, so nothing else in this package can see it: the
// dashboard's biggest number was the one thing missing from the dashboard.

// ContainerTarget is a docker container to watch. The name docker knows it by is
// not the name a human wants to read on a dashboard, so they are separate.
type ContainerTarget struct {
	Name      string // what to call it on the page
	Container string // what docker calls it
	PublicURL string
	Group     string
}

// Talk to docker over its unix socket rather than shelling out to the CLI: a
// `docker inspect` every 10s is a fork and ~30 MB of transient RSS on a VPS that
// has already been OOM-killed for less.
var dockerHTTP = &http.Client{
	Timeout: 4 * time.Second,
	Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", "/var/run/docker.sock")
		},
	},
}

type dockerInspect struct {
	ID    string `json:"Id"`
	State struct {
		Running   bool   `json:"Running"`
		StartedAt string `json:"StartedAt"`
	} `json:"State"`
}

// ReadContainer reports a container as if it were a service, so it can sit on the
// dashboard next to everything else.
func ReadContainer(t ContainerTarget) ServiceStatus {
	s := ServiceStatus{
		// Not a systemd unit, but the dashboard keys "is there something to judge"
		// off this field — an empty one means "static site, nothing runs".
		Name:      t.Name,
		Unit:      "docker/" + t.Container,
		Group:     t.Group,
		PublicURL: t.PublicURL,
		State:     "unknown",
		Enabled:   true, // a container is not something systemd switches on and off
	}

	insp, err := inspect(t.Container)
	if err != nil {
		log.Printf("metrics: cannot inspect container %s: %v", t.Container, err)
		return s
	}

	s.State = "inactive"
	s.Sub = "exited"
	if insp.State.Running {
		s.State = "active"
		s.Sub = "running"
		s.Active = true
	}
	if started, err := time.Parse(time.RFC3339Nano, insp.State.StartedAt); err == nil && s.Active {
		s.UptimeSec = time.Since(started).Seconds()
	}

	// The cgroup carries the numbers that matter: what it is using, and how close
	// that is to the limit it dies at.
	scope := filepath.Join("/sys/fs/cgroup/system.slice", "docker-"+insp.ID+".scope")

	// Report what the container cannot give back, not memory.current.
	//
	// memory.current includes page cache, and this container does enough file I/O
	// — jars, Gradle caches, node_modules, transcripts — to hold 500+ MB of it.
	// That cache is dropped the moment anything needs the memory, so counting it
	// overstates the container by a third and makes a healthy VPS look full. Only
	// anon and slab can actually collide with the limit, which is why the /session
	// guard already gates on exactly these two. The card and the guard must not
	// disagree about how full the thing is.
	//
	// The systemd units do not need this treatment: their file cache is 0-8 MB, so
	// their MemoryCurrent is honest already.
	stat := readCgroupStat(scope)
	s.MemMB = float64(stat["anon"]+stat["slab"]) / 1024 / 1024
	if max, ok := readCgroupInt(scope, "memory.max"); ok {
		s.MemMaxMB = float64(max) / 1024 / 1024
	}
	s.OOMKills = cgroupOOMKills(scope)

	return s
}

func inspect(name string) (dockerInspect, error) {
	var d dockerInspect
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, "GET",
		"http://docker/containers/"+name+"/json", nil)
	if err != nil {
		return d, err
	}
	resp, err := dockerHTTP.Do(req)
	if err != nil {
		return d, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return d, fmt.Errorf("docker returned %s", resp.Status)
	}
	return d, json.NewDecoder(resp.Body).Decode(&d)
}

// readCgroupInt reads one number out of a cgroup file. "max" — no limit — reads
// as absent rather than as a number, because a limit of "everything" is not a
// limit worth drawing a bar against.
func readCgroupInt(dir, file string) (uint64, bool) {
	b, err := os.ReadFile(filepath.Join(dir, file))
	if err != nil {
		return 0, false
	}
	txt := strings.TrimSpace(string(b))
	if txt == "max" {
		return 0, false
	}
	v, err := strconv.ParseUint(txt, 10, 64)
	if err != nil || v >= 1<<62 { // systemd writes a huge sentinel for "no limit"
		return 0, false
	}
	return v, true
}

// readCgroupStat parses memory.stat into its key/value pairs.
func readCgroupStat(dir string) map[string]uint64 {
	out := map[string]uint64{}
	b, err := os.ReadFile(filepath.Join(dir, "memory.stat"))
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), " "); ok {
			n, err := strconv.ParseUint(v, 10, 64)
			if err == nil {
				out[k] = n
			}
		}
	}
	return out
}

// cgroupOOMKills is how many processes the kernel has killed inside this cgroup
// for running it out of memory. It resets when the cgroup is recreated, so it
// means "since this thing started", which is the useful reading.
func cgroupOOMKills(dir string) int {
	b, err := os.ReadFile(filepath.Join(dir, "memory.events"))
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), " "); ok && k == "oom_kill" {
			n, _ := strconv.Atoi(v)
			return n
		}
	}
	return 0
}
