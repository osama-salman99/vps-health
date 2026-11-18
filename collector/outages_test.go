package collector

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/osama-salman99/vps-health/metrics"
)

var (
	up       = metrics.ServiceStatus{Name: "cart", Unit: "cart.service", State: "active", Enabled: true, HasHealth: true, HTTPOk: true}
	stopped  = metrics.ServiceStatus{Name: "cart", Unit: "cart.service", State: "failed", Enabled: true, HasHealth: true}
	noAnswer = metrics.ServiceStatus{Name: "cart", Unit: "cart.service", State: "active", Enabled: true, HasHealth: true}
)

func book(t *testing.T) *outageBook {
	t.Helper()
	b := newOutageBook(filepath.Join(t.TempDir(), "outages.jsonl"))
	b.begin(1000)
	return b
}

func polls(b *outageBook, at int64, ss ...metrics.ServiceStatus) int64 {
	for _, s := range ss {
		b.record([]metrics.ServiceStatus{s}, at)
		at += 10
	}
	return at
}

func TestOneBadPollIsNoOutage(t *testing.T) {
	b := book(t)
	polls(b, 2000, up, noAnswer, up, up)
	if w := b.week(2100); len(w.Apps["cart"]) != 0 {
		t.Fatalf("one failed health check made an outage: %+v", w.Apps)
	}
}

func TestOutageFromFirstBadPollToFirstGood(t *testing.T) {
	b := book(t)
	polls(b, 2000, up, stopped, stopped, stopped, up)
	w := b.week(3000)
	got := w.Apps["cart"]
	if len(got) != 1 || got[0].Start != 2010 || got[0].End != 2040 || got[0].Kind != "down" {
		t.Fatalf("want one outage 2010-2040 down, got %+v", got)
	}
	if w.Since != 1000 {
		t.Fatalf("since: want 1000, got %d", w.Since)
	}
}

func TestOutageUnderWayIsShownOpen(t *testing.T) {
	b := book(t)
	polls(b, 2000, noAnswer, noAnswer, stopped)
	got := b.week(2100).Apps["cart"]
	if len(got) != 1 || got[0].End != 0 || got[0].Kind != "down" || got[0].Start != 2000 {
		t.Fatalf("want an open outage from 2000 that turned to down, got %+v", got)
	}
}

func TestDeployAndSwitchedOffDoNotCount(t *testing.T) {
	b := book(t)
	deploying := stopped
	deploying.Deploying = true
	off := stopped
	off.Enabled, off.State = false, "inactive"
	polls(b, 2000, deploying, deploying, deploying, off, off, off, up)
	if got := b.week(3000).Apps["cart"]; len(got) != 0 {
		t.Fatalf("a deploy or switching off counted as an outage: %+v", got)
	}
	// An outage under way ends when a deploy starts.
	polls(b, 4000, stopped, stopped, deploying, up)
	if got := b.week(5000).Apps["cart"]; len(got) != 1 || got[0].End != 4020 {
		t.Fatalf("want the outage to end at the deploy (4020), got %+v", got)
	}
}

func TestTwoCopiesWritingTheSameOutageMerge(t *testing.T) {
	b := book(t)
	other := &outageBook{path: b.path, bad: map[string]int{}, from: map[string]int64{}, open: map[string]*Outage{}}
	polls(b, 2000, stopped, stopped, stopped, up)
	polls(other, 2004, stopped, stopped, stopped, stopped, up)
	got := b.week(3000).Apps["cart"]
	if len(got) != 1 || got[0].Start != 2000 || got[0].End != 2044 {
		t.Fatalf("want one merged outage 2000-2044, got %+v", got)
	}
}

func TestOnlyTheLastSevenDays(t *testing.T) {
	b := book(t)
	now := int64(1000 + 10*86400)
	polls(b, now-8*86400, stopped, stopped, up)                // over before the week began
	polls(b, now-outageWeek-10, stopped, stopped, stopped, up) // runs into it
	w := b.week(now)
	got := w.Apps["cart"]
	if len(got) != 1 || got[0].Start != now-outageWeek {
		t.Fatalf("want one outage clipped to the week's start, got %+v", got)
	}
	if w.Since != now-outageWeek {
		t.Fatalf("since: want the week's start, got %d", w.Since)
	}
}

func TestFileIsOneLinePerOutage(t *testing.T) {
	b := book(t)
	polls(b, 2000, stopped, stopped, up, noAnswer, noAnswer, up)
	raw, _ := os.ReadFile(b.path)
	var lines []Outage
	for _, l := range splitLines(raw) {
		var o Outage
		if err := json.Unmarshal(l, &o); err != nil {
			t.Fatalf("bad line %q: %v", l, err)
		}
		lines = append(lines, o)
	}
	if len(lines) != 3 || lines[0].Since != 1000 || lines[1].Kind != "down" || lines[2].Kind != "sick" {
		t.Fatalf("want since, down, sick; got %+v", lines)
	}
}

func splitLines(b []byte) (out [][]byte) {
	start := 0
	for i, c := range b {
		if c == '\n' {
			out = append(out, b[start:i])
			start = i + 1
		}
	}
	return
}
