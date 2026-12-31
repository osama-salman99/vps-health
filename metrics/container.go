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
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/osama-salman99/vps-health/rootjobs"
)

// The Coder workspace container is often the largest single consumer on the server
// — more than any app — and the only thing running on it with a memory limit of its
// own. It is where the Claude sessions live, and it can OOM-kill one of them against
// its own cap while the host still has RAM to spare.
//
// It is not a systemd unit, so nothing else in this package can see it: the
// dashboard's biggest number was the one thing missing from the dashboard.

// ContainerTarget is a docker container to watch. The name docker knows it by is
// not the name a human wants to read on a dashboard, so they are separate.
type ContainerTarget struct {
	Name      string // its key on the page
	Label     string // what to call it on the page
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
		Label:     t.Label,
		Unit:      "docker/" + t.Container,
		Group:     t.Group,
		PublicURL: t.PublicURL,
		State:     "unknown",
		Enabled:   true, // a container is not something systemd switches on and off
	}

	var r ContainerReading
	var err error
	if rootjobs.On() {
		err = rootjobs.Call("container", "", 8*time.Second, &r)
	} else {
		r, err = MeasureContainer(t.Container)
	}
	if err != nil {
		log.Printf("metrics: cannot read container %s: %v", t.Container, err)
		return s
	}

	s.State = "inactive"
	s.Sub = "exited"
	if r.Running {
		s.State = "active"
		s.Sub = "running"
		s.Active = true
	}
	if !r.Started.IsZero() && s.Active {
		s.UptimeSec = time.Since(r.Started).Seconds()
	}
	s.MemMB, s.MemMaxMB, s.OOMKills = r.MemMB, r.MemMaxMB, r.OOMKills
	s.MemPressure, s.CPUNSec, s.Breakdown = r.MemPressure, r.CPUNSec, r.Breakdown
	return s
}

// ContainerReading is what takes root to learn about the container: Docker's word on whether it
// runs, and what the processes inside hold. No command line is in it, only the kinds of process.
type ContainerReading struct {
	Running     bool        `json:"running"`
	Started     time.Time   `json:"started"`
	MemMB       float64     `json:"mem_mb"`
	MemMaxMB    float64     `json:"mem_max_mb"`
	OOMKills    int         `json:"oom_kills"`
	MemPressure *Pressure   `json:"mem_pressure,omitempty"`
	CPUNSec     uint64      `json:"cpu_nsec"`
	Breakdown   []ProcGroup `json:"breakdown,omitempty"`
}

// MeasureContainer reads the container docker knows as name.
func MeasureContainer(name string) (ContainerReading, error) {
	insp, err := inspect(name)
	if err != nil {
		return ContainerReading{}, err
	}
	s := ContainerReading{Running: insp.State.Running}
	s.Started, _ = time.Parse(time.RFC3339Nano, insp.State.StartedAt)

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
	s.MemPressure = readPressure(scope, "memory.pressure")

	// The container has no systemd unit to ask, so its cumulative CPU comes from
	// the same cgroup its memory does. cpu.stat counts microseconds; everything
	// downstream works in nanoseconds, like systemd's CPUUsageNSec.
	usec, _ := readCgroupKV(scope, "cpu.stat")["usage_usec"]
	s.CPUNSec = usec * 1000
	s.Breakdown = readBreakdown(scope, s.MemMB, usec)

	return s, nil
}

// readBreakdown splits a container's memory across the processes inside it.
//
// The workspace sits at the top of the dashboard every single time, because it is
// three Claude sessions and whatever they have started — and one number for all of
// that says only "it is big", never "a Gradle daemon has been holding 700 MB doing
// nothing since lunch", which is the thing you actually came to find out.
//
// Two decisions make the parts add up to the whole they are drawn under:
//
// Anonymous PSS, not RSS. RSS counts a shared page once per process, and the
// Claude sessions share a large interpreter and its libraries — summing their RSS
// gives more memory than the container holds, which would be a breakdown that
// exceeds the thing it breaks down. PSS gives each sharer its fraction, so the
// sum is honest. And *anonymous* PSS because the card's figure is anon+slab, page
// cache deliberately excluded (see above): file-backed pages must be left out here
// too, or the segments would total more than the bar they sit in.
//
// Whatever the processes do not account for is the kernel's own memory (slab,
// stacks) plus anything that came and went between the two reads. It is named
// rather than hidden, because a remainder folded silently into the largest group
// is how a breakdown starts lying.
//
// Each group also carries its share of the VPS's processor since the last poll, so
// the card answers "who is busy" as well as "who is big" (see shareCPU).
func readBreakdown(scope string, totalMB float64, usageUsec uint64) []ProcGroup {
	pids := readCgroupProcs(scope)
	if len(pids) == 0 {
		return nil
	}

	groups := map[string]*ProcGroup{}
	groupOf := make(map[string]string, len(pids))
	cpuNow := make(map[string]procCPU, len(pids))
	var accounted float64
	for _, pid := range pids {
		argv := readCmdline(pid)
		if len(argv) == 0 {
			continue // exited between listing and reading, or has no command line
		}
		name := classifyProc(argv)
		g := groups[name]
		if g == nil {
			g = &ProcGroup{Name: name}
			groups[name] = g
		}
		mb := pssAnonMB(pid)
		g.MemMB += mb
		g.Count++
		accounted += mb
		groupOf[pid] = name
		if c, ok := readProcCPU(pid); ok {
			cpuNow[pid] = c
		}
	}
	ended := shareCPU(groups, groupOf, cpuNow, usageUsec)

	out := make([]ProcGroup, 0, len(groups)+2)
	for _, g := range groups {
		if g.MemMB >= 1 || g.CPUPct >= 1 { // a sliver is a legend row nobody can see a segment for
			out = append(out, *g)
		}
	}
	if rest := totalMB - accounted; rest >= 1 {
		out = append(out, ProcGroup{Name: "Kernel & overhead", MemMB: rest})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].MemMB > out[j].MemMB })
	// Holds no memory, so it always sorts last.
	if ended >= 1 {
		out = append(out, ProcGroup{Name: "Ended processes", CPUPct: ended})
	}
	return out
}

// procCPU is one process's processor counter: when it started, in clock ticks
// after boot, and the user + system ticks it has burned itself.
type procCPU struct{ start, ticks uint64 }

// clkTck is USER_HZ, the unit /proc reports CPU time in: 100 on every Linux this runs on.
const clkTck = 100

// cpuSeen is the previous poll's counters, so each group's share can be the time
// it burned since then. Only the services poll reads the container, every 10 s;
// the lock is there so a second caller could never corrupt it.
var cpuSeen struct {
	sync.Mutex
	at     time.Time
	uptime uint64 // ticks since boot at that poll
	usage  uint64 // the container's cpu.stat usage_usec
	procs  map[string]procCPU
}

// shareCPU fills in each group's share of the whole VPS since the last poll and
// returns the share burned by processes that ended before this poll could see them.
//
// A process's own time only. Its children's time would also be in /proc (cutime),
// but the kernel adds it to the parent in one lump when a child exits, the child's
// whole life at once, and that life was already counted while the child ran.
// Whatever the live processes do not account for (a Claude session's short commands,
// a compiler that came and went) is the container's total minus their sum, and it is
// named as its own row rather than folded silently into the biggest group.
func shareCPU(groups map[string]*ProcGroup, groupOf map[string]string, now map[string]procCPU, usageUsec uint64) float64 {
	cpuSeen.Lock()
	defer cpuSeen.Unlock()
	at, up := time.Now(), readUptimeTicks()
	prev, prevAt, prevUp, prevUsage := cpuSeen.procs, cpuSeen.at, cpuSeen.uptime, cpuSeen.usage
	cpuSeen.at, cpuSeen.uptime, cpuSeen.usage, cpuSeen.procs = at, up, usageUsec, now
	if prev == nil || up == 0 || prevUp == 0 {
		return 0 // the first poll only sets the baseline
	}
	capacity := at.Sub(prevAt).Seconds() * float64(runtime.NumCPU())
	if capacity <= 0 {
		return 0
	}
	var sum float64
	for name, ticks := range cpuDeltas(prev, now, groupOf, prevUp) {
		pct := 100 * float64(ticks) / clkTck / capacity
		groups[name].CPUPct = pct
		sum += pct
	}
	if usageUsec <= prevUsage {
		return 0
	}
	return max(0, 100*float64(usageUsec-prevUsage)/1e6/capacity-sum)
}

// cpuDeltas is the ticks each group burned between two polls. A process seen both
// times counts the difference; one that is new counts its whole life, but only if
// it started after the last poll (an older one was hidden by the 256-process cap
// and its life is mostly outside the window). A PID reused by a new process shows a
// different start time and is treated as new.
func cpuDeltas(prev, now map[string]procCPU, groupOf map[string]string, prevUptime uint64) map[string]uint64 {
	out := map[string]uint64{}
	for pid, c := range now {
		var d uint64
		if p, ok := prev[pid]; ok && p.start == c.start {
			if c.ticks > p.ticks {
				d = c.ticks - p.ticks
			}
		} else if c.start >= prevUptime {
			d = c.ticks
		}
		if d > 0 {
			out[groupOf[pid]] += d
		}
	}
	return out
}

// readProcCPU reads a process's start time and its own CPU ticks from /proc/<pid>/stat.
// The command name in field 2 may hold spaces and brackets, so fields are counted
// from the last ")".
func readProcCPU(pid string) (procCPU, bool) {
	b, err := os.ReadFile("/proc/" + pid + "/stat")
	if err != nil {
		return procCPU{}, false
	}
	i := strings.LastIndexByte(string(b), ')')
	if i < 0 {
		return procCPU{}, false
	}
	f := strings.Fields(string(b[i+1:])) // f[0] is field 3, so field n is f[n-3]
	if len(f) < 20 {
		return procCPU{}, false
	}
	ut, err1 := strconv.ParseUint(f[11], 10, 64)
	st, err2 := strconv.ParseUint(f[12], 10, 64)
	start, err3 := strconv.ParseUint(f[19], 10, 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return procCPU{}, false
	}
	return procCPU{start: start, ticks: ut + st}, true
}

// readUptimeTicks is the time since boot in the same ticks /proc/<pid>/stat uses.
func readUptimeTicks() uint64 {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return 0
	}
	secs, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return 0
	}
	return uint64(secs * clkTck)
}

// classifyProc names a process the way a person would. Order matters: the Gradle
// daemon is a java process, and it is the one worth calling out by name — it is
// the thing that quietly sits on half a gigabyte long after a build is done.
func classifyProc(argv []string) string {
	full := strings.Join(argv, " ")
	exe := filepath.Base(argv[0])
	switch {
	case strings.Contains(full, "GradleDaemon"), strings.Contains(full, "gradle-daemon-main"):
		return "Gradle daemon"
	case exe == "java":
		return "Java"
	case strings.HasPrefix(exe, "claude"):
		return "Claude sessions"
	case exe == "coder":
		return "Coder agent"
	case strings.HasPrefix(exe, "tmux"):
		return "tmux"
	case exe == "node":
		return "Node"
	default:
		return "Shells & tools"
	}
}

// readCgroupProcs lists the processes in a cgroup. These are host PIDs — this
// process runs on the host, outside the container's PID namespace — which is
// exactly what makes /proc readable for them.
func readCgroupProcs(dir string) []string {
	b, err := os.ReadFile(filepath.Join(dir, "cgroup.procs"))
	if err != nil {
		return nil
	}
	pids := strings.Fields(string(b))
	// A runaway build could fill this cgroup with short-lived compiler processes,
	// and every entry costs a page-table walk below. The tail of that list is all
	// slivers anyway; it lands in the remainder.
	if len(pids) > 256 {
		pids = pids[:256]
	}
	return pids
}

func readCmdline(pid string) []string {
	b, err := os.ReadFile("/proc/" + pid + "/cmdline")
	if err != nil || len(b) == 0 {
		return nil
	}
	argv := strings.Split(strings.TrimRight(string(b), "\x00"), "\x00")
	if len(argv) == 0 || argv[0] == "" {
		return nil
	}
	return argv
}

// pssAnonMB is the process's fair share of the anonymous memory it holds: pages it
// owns outright, plus its slice of any it shares.
func pssAnonMB(pid string) float64 {
	b, err := os.ReadFile("/proc/" + pid + "/smaps_rollup")
	if err != nil {
		return 0 // died mid-read, or a kernel thread with nothing to roll up
	}
	for _, line := range strings.Split(string(b), "\n") {
		v, ok := strings.CutPrefix(line, "Pss_Anon:")
		if !ok {
			continue
		}
		kb, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(v), " kB"), 64)
		if err != nil {
			return 0
		}
		return kb / 1024
	}
	return 0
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
	return readCgroupKV(dir, "memory.stat")
}

// readCgroupKV parses any of the cgroup v2 "key value" files (memory.stat,
// cpu.stat, …) into a map.
func readCgroupKV(dir, file string) map[string]uint64 {
	out := map[string]uint64{}
	b, err := os.ReadFile(filepath.Join(dir, file))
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
