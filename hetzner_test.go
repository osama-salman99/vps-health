package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func hzFile(checked int, offers ...string) []byte {
	return []byte(`{"checked":` + itoa(checked) + `,"offers":[` + strings.Join(offers, ",") + `]}`)
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

const (
	hzA  = `{"type":"cx22","loc":"dc1","price":4.5,"ours":true}`
	hzA2 = `{"loc":"dc1","price":4.5,"ours":true,"type":"cx22"}` // the same offer, fields in another order
	hzA3 = `{"type":"cx22","loc":"dc1","price":5.1,"ours":true}` // dearer
	hzB  = `{"type":"cx32","loc":"fsn1","price":8,"ours":false}`
)

// Only checks that changed something are kept, each as just what changed; a check
// whose offers are the same as the last one adds nothing, whenever it ran.
func TestHetznerHistoryKeepsOnlyChanges(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "h.jsonl")
	h := newHzHistory(filepath.Join(dir, "offers.json"), path)

	steps := []struct {
		data []byte
		want bool
	}{
		{hzFile(100, hzA, hzB), true},   // the first check: everything
		{hzFile(200, hzB, hzA2), false}, // same offers, other order: nothing
		{hzFile(250, hzA, hzB), false},  // a check run by hand, nothing new: nothing
		{hzFile(300, hzA3, hzB), true},  // our price went up
		{hzFile(150, hzA, hzB), false},  // older than one already seen: ignored
		{hzFile(400, hzA3), true},       // B no longer on offer
		{[]byte(`not json`), false},
	}
	for i, s := range steps {
		if got := h.ingest(s.data); got != s.want {
			t.Fatalf("step %d: recorded=%v, want %v", i, got, s.want)
		}
	}
	if len(h.changes) != 3 {
		t.Fatalf("%d changes, want 3", len(h.changes))
	}
	if c := h.changes[1]; c.T != 300 || len(c.Set) != 1 || len(c.Del) != 0 || !strings.Contains(string(c.Set[0]), `"price":5.1`) {
		t.Errorf("price change recorded as %+v", c)
	}
	if c := h.changes[2]; c.T != 400 || len(c.Set) != 0 || len(c.Del) != 1 || c.Del[0] != "cx32@fsn1" {
		t.Errorf("removal recorded as %+v", c)
	}

	// After a restart the file gives back the same history, and the same offers again are still nothing new.
	h2 := newHzHistory(h.src, path)
	h2.load()
	if len(h2.changes) != 3 || h2.last != 400 || len(h2.cur) != 1 {
		t.Fatalf("reloaded: %d changes, last %d, %d offers", len(h2.changes), h2.last, len(h2.cur))
	}
	if h2.ingest(hzFile(500, hzA3)) {
		t.Error("an unchanged check after a restart was recorded")
	}
	if !h2.ingest(hzFile(600, hzA3, hzB)) {
		t.Error("B coming back was not recorded")
	}
}

// poll picks up a rewritten offers.json, the way the watcher's checks arrive.
func TestHetznerHistoryPollsTheFile(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "offers.json")
	h := newHzHistory(src, filepath.Join(dir, "h.jsonl"))
	h.poll() // no file yet: nothing
	os.WriteFile(src, hzFile(100, hzA), 0o644)
	h.poll()
	os.WriteFile(src, hzFile(200, hzA, hzB), 0o644)
	h.poll()
	var got []hzChange
	if err := json.Unmarshal(h.json(), &got); err != nil || len(got) != 2 || got[1].T != 200 {
		t.Fatalf("history %s (%v)", h.json(), err)
	}
}
