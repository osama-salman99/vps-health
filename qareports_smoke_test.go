package main

import (
	"net/http/httptest"
	"testing"
)

// The dashboard page must be embedded, or /cleanup 404s in prod.
func TestCleanupEmbedded(t *testing.T) {
	if _, err := staticFS.ReadFile("static/cleanup.html"); err != nil {
		t.Fatalf("static/cleanup.html not embedded: %v", err)
	}
}

// The API handler must degrade gracefully (never panic) when there is no token
// or GitHub is unreachable — it returns a JSON error, not a 500 crash.
func TestQAReportsHandlerNoPanic(t *testing.T) {
	rec := httptest.NewRecorder()
	handleQAReports(rec, httptest.NewRequest("GET", "/api/qa-reports", nil))
	if rec.Code != 200 && rec.Code != 502 {
		t.Fatalf("unexpected status %d: %s", rec.Code, rec.Body.String())
	}
}

// Filename fallback must yield a sane date/shift when metrics.json is absent.
func TestDeriveDateShift(t *testing.T) {
	cases := map[string][2]string{
		"2026-07-23":            {"2026-07-23", "nightly"},
		"2026-07-23-adhoc-late": {"2026-07-23", "adhoc-late"},
	}
	for name, want := range cases {
		s := &qaShift{Name: name}
		qaDeriveDateShift(s)
		if s.Date != want[0] || s.Shift != want[1] {
			t.Errorf("%s -> %q/%q, want %q/%q", name, s.Date, s.Shift, want[0], want[1])
		}
	}
}
