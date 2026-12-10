package otel

import (
	"bytes"
	"encoding/json"
	"log"
	"os"
	"time"

	"github.com/osama-salman99/vps-health/site"
)

// The usage address turns away reads it thinks come too often, and the budget
// it allows is shared with every Claude Code session on the account, so no
// fixed rate is safe. Two things made it worse here. Every restart (each Health
// deploy) read it straight away, often seconds after the process before had,
// so a deploy was greeted with an HTTP 429. And after a 429 the reads went back
// to once a minute, so they ran into it again about every ten minutes.
//
// usagePacer decides when the next read may go out. It starts at the normal
// gap (a minute) and never goes below it. A 429 doubles the gap, up to the
// header probe's five minutes, and waits at least as long as the reply's
// Retry-After asks (or five minutes when it names none, as before). Each run of
// reads that all get through halves the gap again, so it settles near the
// fastest pace the address accepts. Its state is kept on disk with the last good
// reading, so a restart carries on where the last process left off, and shows
// the last numbers, instead of asking again at once.
type usagePacer struct {
	Every   time.Duration `json:"every"`   // current gap between reads
	Next    time.Time     `json:"next"`    // no read before this
	Streak  int           `json:"streak"`  // reads in a row that got through at this gap
	Reading *Limits       `json:"reading"` // the last good reading, put back on screen at start-up

	min, max, pause time.Duration
}

// usageCalmAfter is how many reads in a row must get through before the gap
// is halved again.
const usageCalmAfter = 10

// usageEarly lets a read go out a little before its time, because the minute
// ticker may fire a hair before the exact gap has passed.
const usageEarly = 5 * time.Second

var usageStateFile = site.Data("claude-usage-state.json")

func newUsagePacer(min, max time.Duration, now time.Time) *usagePacer {
	// With nothing saved, the process before may have just read: wait one gap.
	return &usagePacer{Every: min, Next: now.Add(min), min: min, max: max, pause: max}
}

// due says whether a read may go out now.
func (p *usagePacer) due(now time.Time) bool { return !now.Add(usageEarly).Before(p.Next) }

// ok records a read that got through.
func (p *usagePacer) ok(now time.Time, reading Limits) {
	p.Streak++
	if p.Streak >= usageCalmAfter && p.Every > p.min {
		p.Every, p.Streak = max(p.Every/2, p.min), 0
	}
	p.Next = now.Add(p.Every)
	p.Reading = &reading
}

// throttled records a 429, and returns how long until the next try.
func (p *usagePacer) throttled(now time.Time, retryAfter time.Duration) time.Duration {
	p.Streak = 0
	p.Every = min(p.Every*2, p.max)
	wait := max(retryAfter, p.pause, p.Every)
	p.Next = now.Add(wait)
	return wait
}

// failed records any other failure: try again after the usual gap.
func (p *usagePacer) failed(now time.Time) {
	p.Next = now.Add(p.Every)
}

// loadUsagePacer brings back the saved pace and reading. A missing or unreadable
// file starts afresh. The saved gap is kept within today's limits, and a saved
// wait is never stretched past one full pause from now, so a clock jump cannot
// stop the reads for long.
func loadUsagePacer(path string, min, max time.Duration, now time.Time) *usagePacer {
	p := newUsagePacer(min, max, now)
	b, err := os.ReadFile(path)
	if err != nil {
		return p
	}
	var saved usagePacer
	if err := json.Unmarshal(b, &saved); err != nil {
		log.Printf("claude usage: ignoring %s: %v", path, err)
		return p
	}
	p.Every = saved.Every
	if p.Every < min {
		p.Every = min
	}
	if p.Every > max {
		p.Every = max
	}
	p.Streak = saved.Streak
	p.Next = saved.Next
	if limit := now.Add(p.pause); p.Next.After(limit) {
		p.Next = limit
	}
	p.Reading = saved.Reading
	return p
}

// save writes the pace through a temporary file, so a crash mid-write never
// leaves half a file, and skips the write when nothing changed.
func (p *usagePacer) save(path string) {
	b, err := json.Marshal(p)
	if err != nil {
		return
	}
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, b) {
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		log.Printf("claude usage: save: %v", err)
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		log.Printf("claude usage: save: %v", err)
	}
}
