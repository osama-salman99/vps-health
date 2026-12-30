package otel

import (
	"encoding/json"
	"math"
	"math/bits"
	"os"
	"sort"
	"time"

	"github.com/osama-salman99/vps-health/site"
)

// Pace: how many tasks a session gets through per minute of work.
//
// A task is one finished tool call (a command, a file read, an edit). A minute of
// work is a minute in which that session, or a helper it started, was writing a
// reply or running a tool: replies and tools that overlap count once, and the time
// a session waits for its owner counts not at all. Two sessions working side by
// side are two minutes of work, so running more of them does not raise the pace.
//
// Each session's seconds are marked in ten-minute slots, which is what makes the
// overlap come out right whatever order the events arrive in. A slot is added to
// its hour once nothing that late is still expected, and the hours are kept in
// paceFile, as tool calls are not in the archive.

const (
	paceMaxOne  = 3600     // seconds a single reply or tool call may count for
	paceAhead   = 300      // an event further ahead of this clock than this is not believed
	paceTalks   = 2000     // sessions remembered as conversations
	paceSettle  = 3 * 3600 // a slot this old takes no more marks and joins its hour
	paceShown   = 15 * 24  // hours sent to the page: two weeks and the day running
	paceKeep    = 60 * 24  // hours kept in the file
	paceSaveLag = 5 * time.Second
)

var paceFile = site.Data("claude-pace.json")

// Tools that wait for the owner to answer: neither a task nor work.
var ownerTool = map[string]bool{"AskUserQuestion": true, "ExitPlanMode": true}

// PaceHour is one hour of work, every session together.
type PaceHour struct {
	TS    int64 `json:"ts"` // the hour's start
	Tasks int   `json:"tasks"`
	Work  int   `json:"work"`  // seconds of work, summed over sessions
	Write int   `json:"write"` // of those, the seconds a reply was being written
}

// secs is a slot's seconds, one bit each.
type secs [(usageSlot + 63) / 64]uint64

func (b *secs) count() (n int) {
	for _, w := range b {
		n += bits.OnesCount64(w)
	}
	return n
}

// paceSlot is one session's ten minutes.
type paceSlot struct {
	Tasks int  `json:"tasks"`
	Work  secs `json:"work"`
	Write secs `json:"write"`
}

// paceBook is what paceFile holds.
type paceBook struct {
	Hours map[int64]*PaceHour            `json:"hours"`
	Slots map[int64]map[string]*paceSlot `json:"slots"` // still open: slot start -> session
}

// writesForOwner: the conversation, its helpers and a compaction. Titles, summaries and
// suggestions run beside the work, and "sdk" is another program asking one question.
func writesForOwner(src string) bool {
	return src == "repl_main_thread" || src == "compact" || len(src) > 6 && src[:6] == "agent:"
}

func (s *Store) paceSlotFor(k int64, session string) *paceSlot {
	if s.pace.Slots == nil {
		s.pace.Slots = map[int64]map[string]*paceSlot{}
	}
	m := s.pace.Slots[k]
	if m == nil {
		m = map[string]*paceSlot{}
		s.pace.Slots[k] = m
	}
	p := m[session]
	if p == nil {
		p = &paceSlot{}
		m[session] = p
	}
	return p
}

// paceTime says whether an event that ended at end can still be counted: not one whose slot has
// settled, nor one from the future, whose slots would stay open for as long as that takes to come.
func paceTime(end float64, now int64) bool {
	return end >= float64(now-paceSettle+usageSlot) && end <= float64(now+paceAhead)
}

// paceMark marks the seconds from end-dur to end as work; end has passed paceTime. Callers hold s.mu.
func (s *Store) paceMark(session string, end, dur float64, write bool, now int64) {
	dur = min(max(dur, 0), paceMaxOne)
	from, to := int64(math.Round(end-dur)), int64(math.Round(end))
	from = max(from, now-paceSettle+usageSlot)
	for t := from; t < to; t++ {
		k := t - t%usageSlot
		p, i := s.paceSlotFor(k, session), t-k
		p.Work[i/64] |= 1 << (i % 64)
		if write {
			p.Write[i/64] |= 1 << (i % 64)
		}
	}
}

// paceTurn counts a reply. Callers hold s.mu.
func (s *Store) paceTurn(session, source string, end, dur float64, now int64) {
	if session != "" && writesForOwner(source) && paceTime(end, now) {
		s.paceMark(session, end, dur, true, now)
	}
}

// paceTool counts a finished tool call. The event does not say what kind of session it
// came from, so only sessions seen in conversation count. Callers hold s.mu.
func (s *Store) paceTool(session, tool string, end, dur float64, now int64) {
	if !s.talks[session] || ownerTool[tool] || !paceTime(end, now) {
		return
	}
	s.paceMark(session, end, dur, false, now)
	t := int64(end)
	s.paceSlotFor(t-t%usageSlot, session).Tasks++
}

// paceFold adds settled slots to their hours and drops hours past keeping. Callers hold s.mu.
func (s *Store) paceFold(now int64) {
	if s.pace.Hours == nil {
		s.pace.Hours = map[int64]*PaceHour{}
	}
	for k, m := range s.pace.Slots {
		if k > now-paceSettle {
			continue
		}
		for _, p := range m {
			addPace(s.pace.Hours, k, p)
		}
		delete(s.pace.Slots, k)
	}
	for h := range s.pace.Hours {
		if h < now-paceKeep*3600 {
			delete(s.pace.Hours, h)
		}
	}
}

func addPace(hours map[int64]*PaceHour, slot int64, p *paceSlot) {
	h := slot - slot%3600
	x := hours[h]
	if x == nil {
		x = &PaceHour{TS: h}
		hours[h] = x
	}
	x.Tasks += p.Tasks
	x.Work += p.Work.count()
	x.Write += p.Write.count()
}

// paceHours is the list for the page, oldest first, hours without work left out. By the
// hour, so the page can cut days where the phone's own day ends. Callers hold s.mu.
func (s *Store) paceHours(now int64) []PaceHour {
	s.paceFold(now)
	from := now - paceShown*3600
	sum := map[int64]*PaceHour{}
	for h, x := range s.pace.Hours {
		if h >= from {
			c := *x
			sum[h] = &c
		}
	}
	for k, m := range s.pace.Slots {
		for _, p := range m {
			addPace(sum, k, p)
		}
	}
	out := make([]PaceHour, 0, len(sum))
	for _, x := range sum {
		if x.Work > 0 {
			out = append(out, *x)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TS < out[j].TS })
	return out
}

// LoadPace reads the saved hours. It runs at start-up for the page, and again once this
// copy receives the telemetry: until then the old copy was still counting.
func (s *Store) LoadPace() {
	b, err := os.ReadFile(paceFile)
	if err != nil {
		return
	}
	var bk paceBook
	if json.Unmarshal(b, &bk) != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pace = bk
	for _, m := range bk.Slots {
		for id := range m {
			s.talk(id)
		}
	}
}

func (s *Store) talk(session string) {
	if session == "" || s.talks[session] {
		return
	}
	// Past the cap start over: a session still going is back with its next reply.
	if s.talks == nil || len(s.talks) >= paceTalks {
		s.talks = map[string]bool{}
	}
	s.talks[session] = true
}

// savePaceSoon writes the file a few seconds from now, once for however many events
// arrive until then. Callers hold s.mu.
func (s *Store) savePaceSoon() {
	if s.paceDue || !s.keepPace {
		return
	}
	s.paceDue = true
	time.AfterFunc(paceSaveLag, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.paceDue = false
		s.savePace(time.Now().Unix())
	})
}

func (s *Store) savePace(now int64) {
	s.paceFold(now)
	b, err := json.Marshal(s.pace)
	if err != nil {
		return
	}
	tmp := paceFile + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		os.Rename(tmp, paceFile)
	}
}
