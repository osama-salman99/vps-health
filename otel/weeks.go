package otel

import (
	"bytes"
	"encoding/json"
	"os"
	"strconv"

	"github.com/osama-salman99/vps-health/site"
)

// Weeks: the owner's Claude use week by week, for the Claude tab's history.
//
// A week here is the account's own allowance week: it ends when the weekly
// limit resets (seven_d.reset), so each bar lines up with one week of the plan.
// The figures come from every reply the telemetry sees (cost at API prices,
// tokens, sessions, time active). The archive they are rebuilt from at start-up
// is capped at about two weeks of busy use, so each week's summary is also saved
// to weeksFile, and a week the archive no longer holds whole comes from there.
// How much of the weekly limit a week used is only known from the quota
// readings, so the last reading of each week is saved there too.

const (
	weekLen    = 7 * 24 * 3600
	weeksShown = 12 // weeks sent to the page, the current one included
	weeksKeep  = 16 // weeks of slots held in memory before only the saved summary is left
	weeksFresh = 30 // seconds a built list is reused for, as the page asks every 5 s
)

var weeksFile = site.Data("claude-weeks.json")

// Week is one allowance week's use.
type Week struct {
	Start    int64      `json:"start"`
	End      int64      `json:"end"` // when the weekly limit reset (or will)
	Replies  int        `json:"replies"`
	Sessions int        `json:"sessions"`
	Tokens   float64    `json:"tokens"` // in + out + cache reads
	Out      float64    `json:"out_tokens"`
	Cost     float64    `json:"cost"`     // at API prices
	ActiveH  float64    `json:"active_h"` // hours with any reply, in 10-minute steps
	Days     [7]float64 `json:"days"`     // cost per 24 hours from Start
	// Used is the share of the weekly limit used when it was last read in this
	// week (0..1); absent for weeks from before the readings were kept. The last
	// reading, not the highest: a plan change resets the count mid-week.
	Used *float64 `json:"used,omitempty"`
	// From is set when the record starts inside the week, so it is only part of it.
	From int64 `json:"from,omitempty"`
	// Est marks a saved week whose record was lost and whose figures were worked out
	// afterwards from the conversations themselves.
	Est bool `json:"est,omitempty"`
}

// histSlot is everything in one 10-minute slot that a week's summary needs.
type histSlot struct {
	replies           int
	tokens, out, cost float64
	sessions          map[string]struct{}
}

// weekBook is what weeksFile holds.
type weekBook struct {
	Anchor int64              `json:"anchor"` // a weekly reset; weeks end on it, 7 days apart
	Used   map[string]float64 `json:"used"`   // week end in whole hours -> share of the limit last read
	Weeks  []Week             `json:"weeks"`  // the summaries as last built
}

func (s *Store) addHist(t Turn) {
	if s.hist == nil {
		s.hist = map[int64]*histSlot{}
	}
	k := t.TS - t.TS%usageSlot
	h := s.hist[k]
	if h == nil {
		h = &histSlot{sessions: map[string]struct{}{}}
		s.hist[k] = h
	}
	h.replies++
	h.tokens += t.InTokens + t.OutTokens + t.CacheRead
	h.out += t.OutTokens
	h.cost += t.CostUSD
	if t.Session != "" {
		h.sessions[t.Session] = struct{}{}
	}
	s.weeksAt = 0
}

// hourKey names a week end by its whole hour, so a reset read a few seconds
// differently still finds its week.
func hourKey(ts int64) string { return strconv.FormatInt((ts+1800)/3600, 10) }

// weekEnd is the end of the week holding ts, for weeks that end on anchor.
func weekEnd(ts, anchor int64) int64 {
	d := ts - anchor
	q := d / weekLen
	if d%weekLen != 0 && d < 0 {
		q-- // round down, not toward zero; a reset instant starts the week after it
	}
	return anchor + q*weekLen + weekLen
}

// wholeMinute drops the second or two by which readings of the same reset differ
// (04:59:59 and 05:00:00), so one week never gets two ends.
func wholeMinute(ts int64) int64 { return (ts + 30) / 60 * 60 }

func (s *Store) anchor() int64 {
	if r := s.limits.SevenD.Reset; r > 0 {
		return wholeMinute(r)
	}
	return wholeMinute(s.book.Anchor) // 0 when nothing is known: weeks then end on Thursday 00:00 UTC
}

// noteWeekUse keeps the latest weekly-limit reading against its week. Callers hold s.mu.
func (s *Store) noteWeekUse() {
	w := s.limits.SevenD
	if w.Reset <= 0 {
		return
	}
	if s.book.Used == nil {
		s.book.Used = map[string]float64{}
	}
	s.book.Anchor = wholeMinute(w.Reset)
	s.book.Used[hourKey(w.Reset)] = w.Utilization
	s.weeksAt = 0
}

// weeksLocked is the list for the page, oldest first, ending with the current
// week. Callers hold s.mu.
func (s *Store) weeksLocked(now int64) []Week {
	if s.weeksAt > 0 && now-s.weeksAt < weeksFresh {
		return s.weeksList
	}
	a := s.anchor()
	cur := weekEnd(now, a)
	oldest := cur - weeksShown*weekLen // the end of the week before the first one shown

	built := map[int64]*Week{}
	sess := map[int64]map[string]struct{}{}
	for k, h := range s.hist {
		if k < cur-weeksKeep*weekLen {
			delete(s.hist, k)
			continue
		}
		e := weekEnd(k, a)
		if e <= oldest || e > cur {
			continue
		}
		w := built[e]
		if w == nil {
			w = &Week{Start: e - weekLen, End: e}
			built[e] = w
			sess[e] = map[string]struct{}{}
		}
		w.Replies += h.replies
		w.Tokens += h.tokens
		w.Out += h.out
		w.Cost += h.cost
		w.ActiveH += float64(usageSlot) / 3600
		if d := (k - w.Start) / 86400; d >= 0 && d < 7 {
			w.Days[d] += h.cost
		}
		for id := range h.sessions {
			sess[e][id] = struct{}{}
		}
	}
	for e, w := range built {
		w.Sessions = len(sess[e])
		if s.usageFrom > w.Start {
			w.From = s.usageFrom
		}
	}

	// Saved weeks fill in what the slots no longer hold whole. Each belongs to the one
	// week that holds its middle: weeks that only touch at an edge are different weeks,
	// and of two saved copies of the same week the fuller one stays.
	for _, sw := range s.book.Weeks {
		e := weekEnd(sw.Start+(sw.End-sw.Start)/2, a)
		if e <= oldest || e > cur {
			continue
		}
		if w := built[e]; w != nil {
			wholeInSlots := sess[e] != nil && w.From == 0
			if wholeInSlots || sw.Replies <= w.Replies {
				continue
			}
		}
		c := sw
		if hourKey(c.End) == hourKey(e) {
			c.Start, c.End = e-weekLen, e
		}
		built[e] = &c
		delete(sess, e) // no longer the slots' own count
	}

	// Every week from the first with anything in it up to now, empty ones included.
	first := cur
	for e := range built {
		first = min(first, e)
	}
	var out []Week
	for e := first; e <= cur; e += weekLen {
		w := built[e]
		if w == nil {
			w = &Week{Start: e - weekLen, End: e}
		}
		w.Used = nil
		if u, ok := s.book.Used[hourKey(w.End)]; ok {
			w.Used = &u
		}
		out = append(out, *w)
	}
	if len(out) > weeksShown {
		out = out[len(out)-weeksShown:]
	}
	s.weeksList, s.weeksAt = out, now
	return out
}

// loadWeeks reads the saved book; a missing or broken file starts an empty one.
func (s *Store) loadWeeks() {
	b, err := os.ReadFile(weeksFile)
	if err != nil {
		return
	}
	var bk weekBook
	if json.Unmarshal(b, &bk) == nil {
		s.book = bk
	}
}

// saveWeeks writes the book when it changed. Callers hold s.mu.
func (s *Store) saveWeeks(now int64) {
	s.book.Weeks = s.weeksLocked(now)
	b, err := json.Marshal(s.book)
	if err != nil || bytes.Equal(b, s.bookSaved) {
		return
	}
	tmp := weeksFile + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil && os.Rename(tmp, weeksFile) == nil {
		s.bookSaved = b
	}
}
