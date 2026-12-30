package otel

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
)

const paceT = int64(1_790_000_400) // a whole ten-minute slot, 20 minutes before an hour ends

func onePace(t *testing.T, s *Store, now int64) PaceHour {
	t.Helper()
	var sum PaceHour
	for _, h := range s.paceHours(now) {
		sum.Tasks += h.Tasks
		sum.Work += h.Work
		sum.Write += h.Write
	}
	return sum
}

func TestPaceCountsOverlappingWorkOnce(t *testing.T) {
	s, end := newStore(), float64(paceT)
	s.talk("a")
	// Tools first, the reply they overlap after: the order events arrive in must not matter.
	s.paceTool("a", "Bash", end+30, 20, paceT+60) // 10..30
	s.paceTool("a", "Read", end+30, 10, paceT+60) // 20..30, side by side
	s.paceTurn("a", "repl_main_thread", end+12, 12, paceT+60)
	if got := onePace(t, s, paceT+60); got.Tasks != 2 || got.Work != 30 || got.Write != 12 {
		t.Fatalf("got %+v, want 2 tasks, 30 s of work, 12 s writing", got)
	}
	// Another session at the same moment is work of its own.
	s.talk("b")
	s.paceTool("b", "Bash", end+30, 20, paceT+60)
	if got := onePace(t, s, paceT+60); got.Tasks != 3 || got.Work != 50 {
		t.Fatalf("two sessions: got %+v, want 3 tasks and 50 s", got)
	}
}

func TestPaceLeavesOutWhatIsNotWork(t *testing.T) {
	s, end := newStore(), float64(paceT)
	s.paceTool("mail", "Bash", end, 5, paceT) // a session never seen in conversation
	s.paceTurn("mail", "sdk", end, 5, paceT)
	s.talk("a")
	s.paceTurn("a", "agent_summary", end, 5, paceT)
	s.paceTool("a", "AskUserQuestion", end, 300, paceT)
	if got := onePace(t, s, paceT); got != (PaceHour{}) {
		t.Fatalf("got %+v, want nothing", got)
	}
	s.paceTurn("a", "agent:builtin:general-purpose", end, 5, paceT)
	if got := onePace(t, s, paceT); got.Work != 5 {
		t.Fatalf("a helper's reply is work: got %+v", got)
	}
}

func TestPaceSettlesIntoHoursAndSurvivesARestart(t *testing.T) {
	old := paceFile
	paceFile = filepath.Join(t.TempDir(), "pace.json")
	defer func() { paceFile = old }()

	a := newStore()
	a.talk("a")
	a.paceTool("a", "Bash", float64(paceT)+10, 30, paceT+10) // runs across a slot's edge
	before := onePace(t, a, paceT+10)
	if before.Work != 30 || before.Tasks != 1 {
		t.Fatalf("across two slots: %+v", before)
	}
	a.savePace(paceT + 10)

	b := newStore()
	b.LoadPace()
	if !b.talks["a"] {
		t.Error("a session with open slots should still be known after a restart")
	}
	b.paceTool("a", "Bash", float64(paceT)+15, 10, paceT+15) // 5..15, half of it already counted
	if got := onePace(t, b, paceT+15); got.Work != 35 || got.Tasks != 2 {
		t.Fatalf("after a restart: %+v, want 35 s and 2 tasks", got)
	}
	later := paceT + paceSettle + usageSlot
	if got := onePace(t, b, later); got.Work != 35 || got.Tasks != 2 || len(b.pace.Slots) != 0 {
		t.Fatalf("settled: %+v with %d slots open", got, len(b.pace.Slots))
	}
	// Something this late would count its seconds twice.
	b.paceTool("a", "Bash", float64(paceT)+15, 10, later)
	if got := onePace(t, b, later); got.Tasks != 2 || got.Work != 35 {
		t.Fatalf("a late event changed a settled slot: %+v", got)
	}
}

func TestIngestCountsPace(t *testing.T) {
	s := newStore()
	ts := recordTime(otlpRecord{})
	ev := func(name, extra string) string {
		return fmt.Sprintf(`{"timeUnixNano":"%.0f","attributes":[{"key":"event.name","value":{"stringValue":"%s"}},
			{"key":"session.id","value":{"stringValue":"a"}},{"key":"duration_ms","value":{"stringValue":"4000"}},%s]}`, ts*1e9, name, extra)
	}
	s.ingestLogs(mustLogs(t, `{"resourceLogs":[{"scopeLogs":[{"logRecords":[`+
		ev("api_request", `{"key":"query_source","value":{"stringValue":"repl_main_thread"}}`)+","+
		ev("tool_result", `{"key":"tool_name","value":{"stringValue":"Bash"}}`)+`]}]}]}`))
	var got PaceHour
	for _, h := range s.Snapshot().Pace {
		got.Tasks += h.Tasks
		got.Work += h.Work
	}
	if got.Tasks != 1 || got.Work != 4 {
		t.Fatalf("got %+v, want 1 task in 4 s", got)
	}
}

func mustLogs(t *testing.T, body string) (p otlpLogs) {
	t.Helper()
	if err := json.Unmarshal([]byte(body), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPaceDoesNotBelieveImpossibleTimes(t *testing.T) {
	s := newStore()
	s.talk("a")
	year := float64(paceT + 365*86400)
	s.paceTurn("a", "repl_main_thread", year, 365*86400, paceT)
	s.paceTool("a", "Bash", year, 10, paceT)
	if n := len(s.pace.Slots); n != 0 {
		t.Fatalf("a reply that ends next year opened %d slots, want none", n)
	}
	s.paceTurn("a", "repl_main_thread", float64(paceT), 1e12, paceT)
	if got := onePace(t, s, paceT); got.Work != paceMaxOne {
		t.Fatalf("an endless reply counts for %d s, want %d", got.Work, paceMaxOne)
	}
	s.paceTool("a", "Bash", float64(paceT)+5, -10, paceT)
	if got := onePace(t, s, paceT); got.Work != paceMaxOne || got.Tasks != 1 {
		t.Fatalf("a tool of less than no time: %+v", got)
	}
	for i := range 3 * paceTalks {
		s.talk(fmt.Sprint(i))
	}
	if len(s.talks) > paceTalks {
		t.Fatalf("%d sessions remembered, want at most %d", len(s.talks), paceTalks)
	}
}
