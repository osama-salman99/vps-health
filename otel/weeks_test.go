package otel

import (
	"path/filepath"
	"testing"
)

const testReset = int64(1795237200) // a Saturday 05:00 UTC weekly reset

func TestWeekEndBoundaries(t *testing.T) {
	a := testReset
	cases := []struct{ ts, want int64 }{
		{a - 1, a},
		{a, a + weekLen}, // the reset instant starts the next week
		{a - weekLen, a},
		{a - weekLen - 1, a - weekLen},
		{a + 3*weekLen + 5, a + 4*weekLen},
	}
	for _, c := range cases {
		if got := weekEnd(c.ts, a); got != c.want {
			t.Errorf("weekEnd(%d) = %d, want %d", c.ts-a, got-a, c.want-a)
		}
	}
}

func TestWeeksSplitOnTheResetAndKeepEmptyWeeks(t *testing.T) {
	s := newStore()
	s.limits.SevenD = LimitWindow{Reset: testReset, Utilization: 0.4}
	now := testReset - 3600
	// Two weeks back: two replies in one session, on day 0 and day 2.
	w2 := testReset - 3*weekLen
	s.addTurn(Turn{TS: w2 + 100, Session: "a", CostUSD: 1, OutTokens: 10, InTokens: 5})
	s.addTurn(Turn{TS: w2 + 2*86400 + 100, Session: "a", CostUSD: 2, OutTokens: 20})
	// The current week: one reply right on its start.
	s.addTurn(Turn{TS: testReset - weekLen, Session: "b", CostUSD: 4})
	s.noteWeekUse()

	ws := s.weeksLocked(now)
	if len(ws) != 3 {
		t.Fatalf("got %d weeks, want 3 (one of them empty): %+v", len(ws), ws)
	}
	if ws[0].End != w2+weekLen || ws[0].Replies != 2 || ws[0].Sessions != 1 || ws[0].Cost != 3 {
		t.Errorf("oldest week wrong: %+v", ws[0])
	}
	if ws[0].Days[0] != 1 || ws[0].Days[2] != 2 || ws[0].Tokens != 35 {
		t.Errorf("oldest week's days or tokens wrong: %+v", ws[0])
	}
	if ws[1].Replies != 0 || ws[1].Used != nil {
		t.Errorf("middle week should be empty: %+v", ws[1])
	}
	if ws[2].End != testReset || ws[2].Replies != 1 || ws[2].Used == nil || *ws[2].Used != 0.4 {
		t.Errorf("current week wrong: %+v", ws[2])
	}
	if ws[2].ActiveH != float64(usageSlot)/3600 {
		t.Errorf("active hours = %v", ws[2].ActiveH)
	}
}

func TestSavedWeeksOutliveTheArchive(t *testing.T) {
	old := weeksFile
	weeksFile = filepath.Join(t.TempDir(), "weeks.json")
	defer func() { weeksFile = old }()

	// First run: a full week three weeks back, and the current week's limit read.
	a := newStore()
	a.limits.SevenD = LimitWindow{Reset: testReset, Utilization: 0.43}
	start := testReset - 3*weekLen
	for i := int64(0); i < 50; i++ {
		a.addTurn(Turn{TS: start + i*3600, Session: "x", CostUSD: 1})
	}
	a.noteWeekUse()
	a.saveWeeks(testReset - 60)

	// Next run: the archive rolled and now starts half-way through that week,
	// and the limit has since reset into the following week.
	b := newStore()
	b.loadWeeks()
	b.limits.SevenD = LimitWindow{Reset: testReset + weekLen, Utilization: 0.05}
	for i := int64(30); i < 50; i++ {
		b.addTurn(Turn{TS: start + i*3600, Session: "x", CostUSD: 1})
	}
	b.noteWeekUse()
	ws := b.weeksLocked(testReset + 60)
	if len(ws) != 4 {
		t.Fatalf("got %d weeks, want 4: %+v", len(ws), ws)
	}
	if ws[0].Replies != 50 || ws[0].Cost != 50 {
		t.Errorf("the saved whole week should replace the partial one: %+v", ws[0])
	}
	if ws[2].Used == nil || *ws[2].Used != 0.43 {
		t.Errorf("last week's limit reading lost: %+v", ws[2])
	}
	if ws[3].Used == nil || *ws[3].Used != 0.05 {
		t.Errorf("this week's limit reading missing: %+v", ws[3])
	}
}

func TestWeeksCapAtTwelve(t *testing.T) {
	s := newStore()
	s.limits.SevenD = LimitWindow{Reset: testReset}
	for i := int64(0); i < 15; i++ {
		s.addTurn(Turn{TS: testReset - (i+1)*weekLen + 10, Session: "s"})
	}
	ws := s.weeksLocked(testReset - 5)
	if len(ws) != weeksShown || ws[len(ws)-1].End != testReset {
		t.Fatalf("got %d weeks ending %d", len(ws), ws[len(ws)-1].End-testReset)
	}
}

// The limit's reset is read as 04:59:59 one time and 05:00:00 the next. Weeks saved on
// either reading must stay one entry each, and none may take its neighbour's place.
func TestAResetReadASecondOffKeepsEachWeekOnce(t *testing.T) {
	old := weeksFile
	weeksFile = filepath.Join(t.TempDir(), "weeks.json")
	defer func() { weeksFile = old }()

	const n = 4
	replies := func(week int) int { return 10 * (week + 1) }
	// The archive starts inside the week `from`, so older weeks live only in the saved file.
	run := func(reset int64, from int) []Week {
		s := newStore()
		s.loadWeeks()
		s.limits.SevenD = LimitWindow{Reset: reset, Utilization: 0.5}
		for wk := from; wk < n; wk++ {
			for i := 0; i < replies(wk); i++ {
				ts := testReset - int64(n-wk)*weekLen + 7200 + int64(i)*3600
				s.addTurn(Turn{TS: ts, Session: "s", CostUSD: 1})
			}
		}
		s.noteWeekUse()
		s.saveWeeks(testReset - 3600)
		return s.weeksList
	}
	run(testReset, 0)
	for i, reset := range []int64{testReset - 1, testReset, testReset + 1, testReset} {
		ws := run(reset, 1+i/2)
		if len(ws) != n {
			t.Fatalf("run %d: got %d weeks, want %d: %+v", i, len(ws), n, ws)
		}
		for wk, w := range ws {
			if w.End != testReset-int64(n-1-wk)*weekLen || w.Replies != replies(wk) {
				t.Errorf("run %d, week %d: end %d replies %d, want replies %d", i, wk, w.End-testReset, w.Replies, replies(wk))
			}
		}
	}
}

// A file that already holds the same week twice, a second apart, reads back as one.
func TestASavedDuplicateWeekIsMerged(t *testing.T) {
	s := newStore()
	s.limits.SevenD = LimitWindow{Reset: testReset}
	e := testReset - weekLen
	s.book.Weeks = []Week{
		{Start: e - 2 - weekLen, End: e - 2},
		{Start: e - 1 - weekLen, End: e - 1, Replies: 5},
		{Start: e - weekLen, End: e, Replies: 7, Est: true},
	}
	ws := s.weeksLocked(testReset - 60)
	if len(ws) != 2 || ws[0].End != e || ws[0].Replies != 7 || !ws[0].Est || ws[1].End != testReset {
		t.Fatalf("want last week once and this week: %+v", ws)
	}
}
