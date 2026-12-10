package pi

// The Pi tab's home internet speed. Every 3 hours, and whenever someone presses
// Test now, the Pi runs pi-status in its "speedtest" mode: download, upload and
// ping against Cloudflare's public speed test server, printed as one JSON
// object. The Pi only measures; when to test is decided here. Results are kept
// for 90 days in a file, so a restart keeps the history and doesn't set off an
// extra test.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/osama-salman99/vps-health/deploys"

	"github.com/osama-salman99/vps-health/site"
)

const (
	speedEvery = 3 * time.Hour
	// After a failed try, or a start-up with a test overdue, wait this long instead.
	speedRetry   = 30 * time.Minute
	speedSettle  = 2 * time.Minute
	speedKeep    = 90 * 24 * time.Hour
	speedTimeout = 60 * time.Second
)

var speedFile = site.Data("pi-speed.jsonl")

// Speed is one test. Link is "wifi" or "cable": how the Pi reached the router.
type Speed struct {
	Time     int64    `json:"time"`
	DownMbps *float64 `json:"down_mbps,omitempty"`
	UpMbps   *float64 `json:"up_mbps,omitempty"`
	PingMs   *float64 `json:"ping_ms,omitempty"`
	JitterMs *float64 `json:"jitter_ms,omitempty"`
	Link     string   `json:"link,omitempty"`
	WifiDBm  *float64 `json:"wifi_dbm,omitempty"`
	UsedMB   *float64 `json:"used_mb,omitempty"`
}

// SpeedReading is what /api/pi/speed serves.
type SpeedReading struct {
	Now       int64   `json:"now"`
	Tests     []Speed `json:"tests"`
	Running   bool    `json:"running"`
	Next      int64   `json:"next,omitempty"`
	Problem   string  `json:"problem,omitempty"` // why the last try failed, in one line
	ProblemAt int64   `json:"problemAt,omitempty"`
}

// ParseSpeed reads pi-status speedtest's JSON. A test that got neither a
// download nor an upload figure is a failure, with the Pi's reason.
func ParseSpeed(out []byte) (*Speed, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(bytes.TrimSpace(out), &m); err != nil {
		return nil, fmt.Errorf("not a JSON object: %w", err)
	}
	s := &Speed{}
	field(m, "time", &s.Time)
	field(m, "down_mbps", &s.DownMbps)
	field(m, "up_mbps", &s.UpMbps)
	field(m, "ping_ms", &s.PingMs)
	field(m, "jitter_ms", &s.JitterMs)
	field(m, "link", &s.Link)
	field(m, "wifi_dbm", &s.WifiDBm)
	field(m, "used_mb", &s.UsedMB)
	if s.Link != "wifi" && s.Link != "cable" {
		s.Link = ""
	}
	if s.DownMbps == nil && s.UpMbps == nil {
		var why string
		field(m, "error", &why)
		return nil, fmt.Errorf("no result: %s", why)
	}
	if s.Time == 0 {
		s.Time = time.Now().Unix()
	}
	return s, nil
}

var (
	speedMu    sync.Mutex
	speedTests []Speed
	speedRun   bool
	speedNext  int64
	speedWhy   string
	speedWhyAt int64
	speedKick  = make(chan struct{}, 1)
)

// speedReader runs one test on the Pi; swappable for tests.
var speedReader = readSpeed

// RunSpeed loads the history, then tests on schedule forever.
func RunSpeed() {
	loadSpeed(time.Now())
	for {
		speedMu.Lock()
		wait := time.Until(time.Unix(speedNext, 0))
		speedMu.Unlock()
		select {
		case <-time.After(wait):
		case <-speedKick:
		}
		testSpeed(time.Now())
	}
}

// loadSpeed reads the kept tests and sets the first one due: 3 hours after the
// last, but never sooner than 2 minutes from now, so a deploy doesn't test.
func loadSpeed(now time.Time) {
	var tests []Speed
	if f, err := os.Open(speedFile); err == nil {
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			var s Speed
			if json.Unmarshal(sc.Bytes(), &s) == nil && s.Time > now.Add(-speedKeep).Unix() {
				tests = append(tests, s)
			}
		}
		f.Close()
	}
	next := now.Add(speedSettle).Unix()
	if n := len(tests); n > 0 {
		next = max(next, tests[n-1].Time+int64(speedEvery/time.Second))
	}
	speedMu.Lock()
	speedTests, speedNext = tests, next
	speedMu.Unlock()
}

func testSpeed(now time.Time) {
	speedMu.Lock()
	speedRun = true
	speedMu.Unlock()
	var s *Speed
	err := errNotConnected
	if Latest().Tunnel == Up {
		s, err = speedReader()
	}

	speedMu.Lock()
	defer speedMu.Unlock()
	speedRun = false
	if err != nil {
		speedWhy, speedWhyAt = describeSpeed(err), now.Unix()
		speedNext = now.Add(speedRetry).Unix()
		return
	}
	speedWhy, speedWhyAt = "", 0
	cut := now.Add(-speedKeep).Unix()
	kept := speedTests[:0:0]
	for _, t := range speedTests {
		if t.Time > cut {
			kept = append(kept, t)
		}
	}
	speedTests = append(kept, *s)
	speedNext = now.Add(speedEvery).Unix()
	saveSpeed(speedTests)
}

// saveSpeed rewrites the whole file: 90 days is under a thousand short lines.
func saveSpeed(tests []Speed) {
	var b bytes.Buffer
	for _, t := range tests {
		line, _ := json.Marshal(t)
		b.Write(append(line, '\n'))
	}
	tmp := speedFile + ".tmp"
	if err := os.WriteFile(tmp, b.Bytes(), 0o644); err != nil {
		log.Printf("pi: saving speed tests: %v", err)
		return
	}
	if err := os.Rename(tmp, speedFile); err != nil {
		log.Printf("pi: saving speed tests: %v", err)
	}
}

var errNotConnected = errors.New("pi not connected")

func readSpeed() (*Speed, error) {
	ctx, cancel := context.WithTimeout(context.Background(), speedTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ssh", "-i", keyPath,
		"-o", "BatchMode=yes", "-o", "ConnectTimeout=5", "-o", "StrictHostKeyChecking=accept-new",
		piUser+"@"+piAddr(), "speedtest")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &limited{&stdout, 16 << 10}, &limited{&stderr, 4 << 10}
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, errTimeout
	}
	if err != nil {
		return nil, fmt.Errorf("%v: %s", err, strings.TrimSpace(stderr.String()))
	}
	return ParseSpeed(stdout.Bytes())
}

// describeSpeed turns a failed test into one plain line for the page.
func describeSpeed(err error) string {
	log.Printf("pi: speed test failed: %v", err)
	msg := err.Error()
	switch {
	case errors.Is(err, errNotConnected):
		return "The Pi isn't connected, so no test was run."
	case errors.Is(err, errTimeout):
		return "The speed test didn't finish within a minute."
	case strings.Contains(msg, "no internet"):
		return "The Pi couldn't reach the test server."
	case strings.HasPrefix(msg, "no result"):
		return "The test ran but measured nothing."
	}
	return "The speed test could not be run."
}

func latestSpeed() SpeedReading {
	speedMu.Lock()
	defer speedMu.Unlock()
	return SpeedReading{Now: time.Now().Unix(), Tests: append([]Speed{}, speedTests...),
		Running: speedRun, Next: speedNext, Problem: speedWhy, ProblemAt: speedWhyAt}
}

// HandleSpeed serves the tests; a POST asks for one now.
func HandleSpeed(w http.ResponseWriter, r *http.Request) {
	status := http.StatusOK
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		// It makes the Pi use the home connection, so only the page itself may ask.
		if !deploys.SameOriginOnly(w, r) {
			return
		}
		speedMu.Lock()
		if !speedRun {
			speedRun = true // shown at once; testSpeed sets it again when it starts
			select {
			case speedKick <- struct{}{}:
			default:
			}
		}
		speedMu.Unlock()
		status = http.StatusAccepted
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(latestSpeed())
}
