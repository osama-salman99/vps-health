package metrics

import (
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/osama-salman99/vps-health/rootjobs"
)

func TestClassifyProc(t *testing.T) {
	gradle := []string{"/opt/java/openjdk/bin/java", "-Xmx512m", "-cp",
		"/home/coder/.gradle/wrapper/dists/gradle-8.12/lib/gradle-daemon-main-8.12.jar",
		"org.gradle.launcher.daemon.bootstrap.GradleDaemon", "8.12"}

	cases := []struct {
		name string
		argv []string
		want string
	}{
		// The daemon is a java process, and must not be filed as one: it is the
		// single thing on this VPS most worth naming out loud.
		{"gradle daemon", gradle, "Gradle daemon"},
		{"plain jvm", []string{"/opt/java/openjdk/bin/java", "-jar", "app.jar"}, "Java"},
		{"claude session", []string{"claude", "--dangerously-skip-permissions", "--resume", "abc"}, "Claude sessions"},
		{"coder agent", []string{"./coder", "agent", "--no-reap"}, "Coder agent"},
		{"tmux server", []string{"tmux", "new-session", "-d", "-s", "work"}, "tmux"},
		{"node", []string{"node", "server.js"}, "Node"},
		{"shell", []string{"/bin/bash", "-c", "ls"}, "Shells & tools"},
		// a tool that starts with "cl" — it must not
		// be swept up as a Claude session and inflate the count.
		{"lookalike", []string{"clockwork", "--resume", "d36bb083"}, "Shells & tools"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := classifyProc(c.argv); got != c.want {
				t.Errorf("classifyProc(%v) = %q, want %q", c.argv, got, c.want)
			}
		})
	}
}

// The breakdown is drawn as segments of the card's memory figure, so the one thing
// it must never do is total more than that figure. Run it against whatever cgroup
// this test happens to be inside — the numbers vary, the invariant does not.
func TestBreakdownFitsInsideTheWhole(t *testing.T) {
	const scope = "/sys/fs/cgroup"
	if _, err := os.Stat(scope + "/cgroup.procs"); err != nil {
		t.Skip("no cgroup v2 here")
	}

	stat := readCgroupStat(scope)
	total := float64(stat["anon"]+stat["slab"]) / 1024 / 1024
	if total == 0 {
		t.Skip("cgroup reports no memory")
	}

	groups := readBreakdown(scope, total, 0)
	if len(groups) == 0 {
		t.Fatal("no processes attributed in a cgroup that is using memory")
	}

	var sum float64
	for i, g := range groups {
		if g.MemMB < 0 {
			t.Errorf("%s has negative memory: %.1f", g.Name, g.MemMB)
		}
		if i > 0 && groups[i-1].MemMB < g.MemMB {
			t.Errorf("not sorted: %s (%.1f) before %s (%.1f)",
				groups[i-1].Name, groups[i-1].MemMB, g.Name, g.MemMB)
		}
		sum += g.MemMB
		t.Logf("%-20s %8.1f MB  ×%d", g.Name, g.MemMB, g.Count)
	}
	t.Logf("%-20s %8.1f MB (cgroup anon+slab: %.1f MB)", "SUM", sum, total)

	// The remainder closes the gap exactly, so the parts should land on the whole.
	// Processes come and go between the two reads, so allow a little slack.
	if sum > total*1.05 {
		t.Errorf("breakdown sums to %.1f MB, more than the %.1f MB it divides", sum, total)
	}
}

// A group's CPU is what its processes burned between two polls: never a process's
// whole history, never a PID reused by a stranger counted against the old owner.
func TestCPUDeltas(t *testing.T) {
	const lastPoll = 5000 // ticks since boot at the previous poll
	prev := map[string]procCPU{
		"10": {start: 100, ticks: 900}, // a long-lived session
		"20": {start: 200, ticks: 50},  // will be replaced by a new process with the same PID
		"30": {start: 300, ticks: 400}, // its counter cannot go backwards; treat as no time
	}
	now := map[string]procCPU{
		"10": {start: 100, ticks: 960},  // +60
		"20": {start: 5100, ticks: 30},  // reused PID, started after the poll: all 30
		"30": {start: 300, ticks: 390},  // 0
		"40": {start: 5050, ticks: 25},  // brand new: all 25
		"50": {start: 1000, ticks: 700}, // old but unseen last time (over the cap): 0
	}
	groupOf := map[string]string{"10": "Claude sessions", "20": "Shells & tools", "30": "Java", "40": "Shells & tools", "50": "Java"}
	got := cpuDeltas(prev, now, groupOf, lastPoll)
	want := map[string]uint64{"Claude sessions": 60, "Shells & tools": 55}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: got %d ticks, want %d", k, got[k], v)
		}
	}
}

func TestReadProcCPUSelf(t *testing.T) {
	c, ok := readProcCPU("self")
	if !ok || c.start == 0 {
		t.Fatalf("could not read own /proc stat: %+v %v", c, ok)
	}
	if up := readUptimeTicks(); c.start > up {
		t.Errorf("started at %d ticks, after the uptime %d", c.start, up)
	}
}

// With a root helper every number of the container still arrives, the ones the page never sees included.
func TestTheContainerReadByTheHelperLosesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "h.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	want := ContainerReading{Running: true, Started: time.Now().Add(-time.Hour), MemMB: 2400, MemMaxMB: 6144, OOMKills: 3,
		MemPressure: &Pressure{Level: "light", Some: 2}, CPUNSec: 123456789012, Breakdown: []ProcGroup{{Name: "Java", MemMB: 700, CPUPct: 4, Count: 2}}}
	go rootjobs.Serve(ln, map[string]rootjobs.Job{"container": func(string) (any, error) { return want, nil }})
	t.Setenv("HEALTH_HELPER", path)
	s := ReadContainer(ContainerTarget{Name: "ws", Container: "ws"})
	if !s.Active || s.State != "active" || s.UptimeSec < 3599 || s.UptimeSec > 3700 {
		t.Errorf("state: %+v", s)
	}
	if s.MemMB != 2400 || s.MemMaxMB != 6144 || s.OOMKills != 3 || s.CPUNSec != 123456789012 ||
		s.MemPressure == nil || s.MemPressure.Level != "light" || len(s.Breakdown) != 1 || s.Breakdown[0] != want.Breakdown[0] {
		t.Errorf("numbers: %+v", s)
	}
	ln.Close()
	if s := ReadContainer(ContainerTarget{Name: "ws", Container: "ws"}); s.State != "unknown" || s.Down() {
		t.Errorf("no helper must read as unknown, not as an outage: %+v", s)
	}
}
