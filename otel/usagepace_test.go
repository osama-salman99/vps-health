package otel

import (
	"errors"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

const (
	tMin = time.Minute
	tMax = 5 * time.Minute
)

// A restart seconds after the process before read the usage address must not
// read it again at once: that is what greeted every Health deploy with a 429.
func TestUsagePacerRestartWaitsForTheGap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	t0 := time.Unix(1_800_000_000, 0)

	before := newUsagePacer(tMin, tMax, t0.Add(-tMin))
	before.ok(t0, Limits{OK: true, Fetched: t0.Unix(), FiveH: LimitWindow{Utilization: 0.42}})
	before.save(path)

	after := loadUsagePacer(path, tMin, tMax, t0.Add(10*time.Second))
	if after.due(t0.Add(10 * time.Second)) {
		t.Fatal("a restart 10 s after a read may read again at once; want it to wait out the minute")
	}
	if !after.due(t0.Add(tMin)) {
		t.Fatal("the read should go out a minute after the last one")
	}
	if after.Reading == nil || after.Reading.FiveH.Utilization != 0.42 {
		t.Fatalf("the last good reading should come back for the page, got %+v", after.Reading)
	}

	// With nothing saved (the first start of this version) it still waits one gap.
	fresh := loadUsagePacer(filepath.Join(t.TempDir(), "missing.json"), tMin, tMax, t0)
	if fresh.due(t0) || !fresh.due(t0.Add(tMin)) {
		t.Fatal("with no saved state the first read should wait one minute")
	}
}

// A restart during a wait after a 429 keeps waiting instead of asking again.
func TestUsagePacerRestartKeepsThrottleWait(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	t0 := time.Unix(1_800_000_000, 0)
	p := newUsagePacer(tMin, tMax, t0)
	p.throttled(t0, 0)
	p.save(path)
	q := loadUsagePacer(path, tMin, tMax, t0.Add(time.Minute))
	if q.due(t0.Add(4 * time.Minute)) {
		t.Fatal("a restart inside the five-minute wait after a 429 read again early")
	}
	if !q.due(t0.Add(tMax)) {
		t.Fatal("the read should resume once the wait is over")
	}
}

// After a 429 the gap widens and the wait honours Retry-After; a run of good
// reads brings the gap back down, never below a minute and never above five.
func TestUsagePacerBacksOffAndRecovers(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	p := newUsagePacer(tMin, tMax, now)
	if w := p.throttled(now, 0); w != tMax || p.Every != 2*tMin {
		t.Fatalf("first 429: wait %v gap %v, want 5m and 2m", w, p.Every)
	}
	if w := p.throttled(now, 20*time.Minute); w != 20*time.Minute {
		t.Fatalf("Retry-After of 20m gave a wait of %v", w)
	}
	p.throttled(now, 0)
	p.throttled(now, 0)
	if p.Every != tMax {
		t.Fatalf("gap %v after four 429s, want capped at 5m", p.Every)
	}
	for i := 0; i < 4*usageCalmAfter; i++ {
		now = now.Add(p.Every)
		if !p.due(now) {
			t.Fatalf("read %d not due one gap (%v) after the last", i, p.Every)
		}
		p.ok(now, Limits{})
	}
	if p.Every != tMin {
		t.Fatalf("gap %v after many good reads, want back to 1m", p.Every)
	}
}

// The saved wait is capped, so a bad clock or a broken file cannot stop the reads for long.
func TestUsagePacerCapsASavedWait(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	now := time.Unix(1_800_000_000, 0)
	p := newUsagePacer(tMin, tMax, now)
	p.Next = now.Add(48 * time.Hour)
	p.Every = time.Hour
	p.save(path)
	q := loadUsagePacer(path, tMin, tMax, now)
	if !q.due(now.Add(tMax)) || q.Every != tMax {
		t.Fatalf("next %v gap %v, want due within 5m and the gap capped at 5m", q.Next.Sub(now), q.Every)
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 11, 14, 23, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		in   string
		want time.Duration
	}{
		{"", 0},
		{"120", 2 * time.Minute},
		{now.Add(90 * time.Second).Format(http.TimeFormat), 90 * time.Second},
		{"-5", 0},
		{"soon", 0},
		{"999999", 0},
	} {
		if got := parseRetryAfter(c.in, now); got != c.want {
			t.Errorf("parseRetryAfter(%q) = %v, want %v", c.in, got, c.want)
		}
	}
	err := error(throttledError{2 * time.Minute})
	if !errors.Is(err, errUsageThrottled) {
		t.Error("a throttled error with a wait should still count as throttled")
	}
}
