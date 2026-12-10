package main

// The Hetzner tab: every offer the deal watcher saw, now and in the past.
//
// A deal watcher outside this repo rewrites offers.json in DEALS_DIR on
// every check: hourly from its timer, and whenever someone runs it by hand. This keeps the
// history of those checks for the tab's time slider, but only what changed: a check that
// saw the same offers as the one before adds nothing. Each change is one line of a
// JSON-lines file: the check's time, the offers that are new or different, and the ones
// that are gone. The first line holds every offer.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/osama-salman99/vps-health/site"
)

// dealsDir is where the deal watcher writes; empty means there is none and the tab is off.
var dealsDir = os.Getenv("DEALS_DIR")

// hetznerOffersFile is written by the deal watcher.
var hetznerOffersFile = dealsDir + "/offers.json"

// hetznerHistoryFile is this service's own record of how the offers changed.
var hetznerHistoryFile = site.Data("hetzner-history.jsonl")

// hzChange is one check that saw something different from the check before it.
type hzChange struct {
	T   int64             `json:"t"`             // the check's time, Unix seconds
	Set []json.RawMessage `json:"set,omitempty"` // offers that are new or changed, whole
	Del []string          `json:"del,omitempty"` // offers gone, as "type@loc"
}

type hzHistory struct {
	mu      sync.Mutex
	src     string            // offers.json
	path    string            // the history file
	cur     map[string]string // the offers as of the last change: "type@loc" -> canonical JSON
	last    int64             // the latest check seen, changed or not
	changes []hzChange
	mod     time.Time // offers.json as last read, so an unchanged file is not read again
	size    int64
}

var hetznerHistory = newHzHistory(hetznerOffersFile, hetznerHistoryFile)

func newHzHistory(src, path string) *hzHistory {
	return &hzHistory{src: src, path: path, cur: map[string]string{}}
}

// load replays the history file. A line that does not parse is skipped, not fatal.
func (h *hzHistory) load() {
	f, err := os.Open(h.path)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("hetzner history: %v", err)
		}
		return
	}
	defer f.Close()
	h.mu.Lock()
	defer h.mu.Unlock()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
	for sc.Scan() {
		var c hzChange
		if err := json.Unmarshal(sc.Bytes(), &c); err != nil || c.T == 0 {
			continue
		}
		h.apply(c)
		h.changes = append(h.changes, c)
		if c.T > h.last {
			h.last = c.T
		}
	}
}

func (h *hzHistory) apply(c hzChange) {
	for _, k := range c.Del {
		delete(h.cur, k)
	}
	for _, raw := range c.Set {
		if k, canon, ok := hzCanon(raw); ok {
			h.cur[k] = canon
		}
	}
}

// hzCanon gives an offer's key and its JSON with the fields in a fixed order, so the same
// offer always compares equal however the watcher happened to write it.
func hzCanon(raw []byte) (key, canon string, ok bool) {
	var o map[string]any
	if json.Unmarshal(raw, &o) != nil {
		return "", "", false
	}
	typ, _ := o["type"].(string)
	loc, _ := o["loc"].(string)
	if typ == "" || loc == "" {
		return "", "", false
	}
	b, err := json.Marshal(o) // map keys come out sorted
	if err != nil {
		return "", "", false
	}
	return typ + "@" + loc, string(b), true
}

// poll reads offers.json if it changed on disk since the last look.
func (h *hzHistory) poll() {
	st, err := os.Stat(h.src)
	if err != nil {
		return
	}
	h.mu.Lock()
	same := st.ModTime().Equal(h.mod) && st.Size() == h.size
	h.mu.Unlock()
	if same {
		return
	}
	data, err := os.ReadFile(h.src)
	if err != nil {
		return
	}
	h.mu.Lock()
	h.mod, h.size = st.ModTime(), st.Size()
	h.mu.Unlock()
	h.ingest(data)
}

// ingest takes one check's offers.json and records what it changed, if anything. A check
// older than one already seen is ignored.
func (h *hzHistory) ingest(data []byte) bool {
	var f struct {
		Checked int64             `json:"checked"`
		Offers  []json.RawMessage `json:"offers"`
	}
	if json.Unmarshal(data, &f) != nil || f.Checked == 0 {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if f.Checked <= h.last {
		return false
	}
	h.last = f.Checked
	now := map[string]string{}
	for _, raw := range f.Offers {
		if k, canon, ok := hzCanon(raw); ok {
			now[k] = canon
		}
	}
	c := hzChange{T: f.Checked}
	keys := make([]string, 0, len(now))
	for k := range now {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if h.cur[k] != now[k] {
			c.Set = append(c.Set, json.RawMessage(now[k]))
		}
	}
	for k := range h.cur {
		if _, ok := now[k]; !ok {
			c.Del = append(c.Del, k)
		}
	}
	sort.Strings(c.Del)
	if len(c.Set) == 0 && len(c.Del) == 0 {
		return false
	}
	line, err := json.Marshal(c)
	if err != nil {
		return false
	}
	if err := appendLine(h.path, line); err != nil {
		log.Printf("hetzner history: %v", err)
		return false // not recorded: the next check compares against the old offers and tries again
	}
	h.apply(c)
	h.changes = append(h.changes, c)
	return true
}

func appendLine(path string, line []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// json is every change so far, oldest first.
func (h *hzHistory) json() json.RawMessage {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.changes) == 0 {
		return json.RawMessage("[]")
	}
	b, err := json.Marshal(h.changes)
	if err != nil {
		return json.RawMessage("[]")
	}
	return b
}

// run loads the history, then looks at offers.json every interval: a check run by hand
// lands within that, not only the hourly ones.
func (h *hzHistory) run(every time.Duration) {
	h.load()
	for {
		h.poll()
		time.Sleep(every)
	}
}

// serveHetznerOffers sends the latest check's offers with the history of changes added.
func serveHetznerOffers(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	hetznerHistory.poll() // a check that just finished is in the reply, not only after the next poll
	data, err := os.ReadFile(hetznerOffersFile)
	var out map[string]json.RawMessage
	if err != nil || json.Unmarshal(data, &out) != nil || out == nil {
		out = map[string]json.RawMessage{"offers": json.RawMessage("[]")}
	}
	out["history"] = hetznerHistory.json()
	var buf bytes.Buffer
	json.NewEncoder(&buf).Encode(out)
	w.Write(buf.Bytes())
}
