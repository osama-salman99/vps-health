package otel

import (
	"path/filepath"
	"testing"
	"time"
)

// A restart must bring back the last per-model limit read, with its age, and
// drop one whose week has already reset.
func TestModelLimitsSurviveARestart(t *testing.T) {
	p := filepath.Join(t.TempDir(), "limits.json")
	now := time.Unix(1_800_000_000, 0)
	saveModelLimits(p, []ModelLimit{
		{Name: "Fable", Checked: now.Unix() - 60, LimitWindow: LimitWindow{Utilization: 0.37, Reset: now.Unix() + 3600}},
		{Name: "Old", LimitWindow: LimitWindow{Utilization: 0.9, Reset: now.Unix() - 1}},
	})
	got := loadModelLimits(p, now)
	if len(got) != 1 || got[0].Name != "Fable" || got[0].Utilization != 0.37 || got[0].Checked != now.Unix()-60 {
		t.Fatalf("got %+v, want just Fable at 37%% read a minute ago", got)
	}
	if loadModelLimits(filepath.Join(t.TempDir(), "missing.json"), now) != nil {
		t.Error("a missing file should give no limits")
	}
}

// Each model limit carries the time it was read, even once later probes have
// moved the page's own "checked" time on.
func TestWithUsageStampsModelLimits(t *testing.T) {
	out := withUsage(Limits{}, usageReading{Fetched: 1234, Models: []ModelLimit{{Name: "Fable"}}})
	if len(out.Models) != 1 || out.Models[0].Checked != 1234 {
		t.Fatalf("got %+v, want Fable checked at 1234", out.Models)
	}
}
