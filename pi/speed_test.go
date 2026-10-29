package pi

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A reply in the shape the hub sends.
const speedReply = `{"time": 1793301583, "link": "wifi", "wifi_dbm": -52.0, "ping_ms": 11.5, "jitter_ms": 2.3,
 "down_mbps": 48.2, "up_mbps": 12.4, "used_mb": 80}`

func TestParseSpeed(t *testing.T) {
	s, err := ParseSpeed([]byte(speedReply))
	if err != nil {
		t.Fatal(err)
	}
	if s.Time != 1793301583 || *s.DownMbps != 48.2 || *s.UpMbps != 12.4 || *s.PingMs != 11.5 || s.Link != "wifi" || *s.WifiDBm != -52 {
		t.Fatalf("wrong: %+v", s)
	}
	// Half a result is still a result.
	if s, err := ParseSpeed([]byte(`{"time": 5, "down_mbps": 50, "error": "upload failed: timeout", "link": "carrier pigeon"}`)); err != nil || s.UpMbps != nil || s.Link != "" {
		t.Fatalf("partial: %+v %v", s, err)
	}
	if _, err := ParseSpeed([]byte(`{"time": 5, "error": "no internet"}`)); err == nil || describeSpeed(err) != "The Pi couldn't reach the test server." {
		t.Fatalf("no figures should fail with the Pi's reason, got %v", err)
	}
}

// stubSpeed points the file at a temp dir and stands in for the tunnel and the Pi.
func stubSpeed(t *testing.T, tunnel string, read func() (*Speed, error)) {
	t.Helper()
	oldFile, oldRead, oldLast := speedFile, speedReader, last
	speedFile = filepath.Join(t.TempDir(), "pi-speed.jsonl")
	speedReader = read
	last = Reading{Tunnel: tunnel}
	t.Cleanup(func() {
		speedFile, speedReader, last = oldFile, oldRead, oldLast
		speedTests, speedRun, speedNext, speedWhy, speedWhyAt = nil, false, 0, "", 0
	})
}

func TestSpeedTestIsKeptAcrossRestarts(t *testing.T) {
	now := time.Unix(1793300000, 0)
	stubSpeed(t, Up, func() (*Speed, error) { return ParseSpeed([]byte(speedReply)) })
	// A test 100 days ago is past keeping; one a day ago stays.
	old, _ := ParseSpeed([]byte(`{"time": 1784660000, "down_mbps": 10}`))
	recent, _ := ParseSpeed([]byte(`{"time": 1793213600, "down_mbps": 20}`))
	saveSpeed([]Speed{*old, *recent})

	loadSpeed(now)
	if len(speedTests) != 1 || *speedTests[0].DownMbps != 20 {
		t.Fatalf("loaded %+v", speedTests)
	}
	// The last test is a day old, so one is due, but not before the restart settles.
	if speedNext != now.Add(speedSettle).Unix() {
		t.Fatalf("next %d, want %d", speedNext, now.Add(speedSettle).Unix())
	}

	testSpeed(now)
	if len(speedTests) != 2 || speedNext != now.Add(speedEvery).Unix() || speedRun {
		t.Fatalf("after a test: %d tests, next %d, running %v", len(speedTests), speedNext, speedRun)
	}
	// A restart right after it reads both back and waits the full 3 hours.
	speedTests = nil
	loadSpeed(now)
	if len(speedTests) != 2 || *speedTests[1].UpMbps != 12.4 || speedNext != 1793301583+3*3600 {
		t.Fatalf("reloaded %d tests, next %d", len(speedTests), speedNext)
	}
}

func TestSpeedTestFailureRetriesSooner(t *testing.T) {
	now := time.Unix(1793300000, 0)
	ran := false
	stubSpeed(t, Down, func() (*Speed, error) { ran = true; return nil, errors.New("boom") })
	testSpeed(now)
	if ran {
		t.Fatal("tested with the Pi away")
	}
	if speedWhy != "The Pi isn't connected, so no test was run." || speedNext != now.Add(speedRetry).Unix() {
		t.Fatalf("problem %q, next %d", speedWhy, speedNext)
	}
	if _, err := os.Stat(speedFile); err == nil {
		t.Fatal("a failed test was saved")
	}
	last = Reading{Tunnel: Up}
	testSpeed(now)
	if !ran || speedWhy != "The speed test could not be run." {
		t.Fatalf("ran %v, problem %q", ran, speedWhy)
	}
}

func TestSpeedTestNowButton(t *testing.T) {
	stubSpeed(t, Up, nil)
	post := func(site string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/pi/speed", nil)
		r.Header.Set("Sec-Fetch-Site", site)
		w := httptest.NewRecorder()
		HandleSpeed(w, r)
		return w
	}
	// Another example.test page may not make the Pi test.
	if w := post("same-site"); w.Code != http.StatusForbidden || len(speedKick) != 0 {
		t.Fatalf("same-site: %d, kicked %d", w.Code, len(speedKick))
	}
	w := post("same-origin")
	if w.Code != http.StatusAccepted || len(speedKick) != 1 || !strings.Contains(w.Body.String(), `"running":true`) {
		t.Fatalf("same-origin: %d %s, kicked %d", w.Code, w.Body, len(speedKick))
	}
	// A second press while it runs doesn't queue another test.
	post("same-origin")
	if len(speedKick) != 1 {
		t.Fatalf("kicked %d", len(speedKick))
	}
	<-speedKick
}
