package main

// QA-reports dashboard backend: fetches the qa-reports repo's REPORTS/ (the .md
// shift reports and their .metrics.json siblings) from GitHub, pairs them by
// name, and serves them to /cleanup as JSON. Read-only; reuses the deployer's
// GitHub token. Results are cached briefly so a page load (or a few) doesn't
// spend a GitHub call per file every time.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/osama-salman99/vps-health/deployer"
)

const (
	qaRepo        = "owner/qa-reports"
	qaReportsPath = "REPORTS"
	qaTTL         = 2 * time.Minute
	qaMaxFile     = 1 << 20 // 1 MiB per file
)

type qaShift struct {
	Name     string          `json:"name"`     // base, e.g. "2026-07-23-adhoc-late"
	Report   string          `json:"report"`   // "REPORTS/<name>.md"
	Date     string          `json:"date"`     // fallback if metrics absent
	Shift    string          `json:"shift"`    // fallback if metrics absent
	Metrics  json.RawMessage `json:"metrics"`  // parsed metrics.json, or null
	Markdown string          `json:"markdown"` // the .md content
}

var (
	qaMu      sync.Mutex
	qaData    []qaShift
	qaErr     error
	qaFetched time.Time
	qaClient  = &http.Client{Timeout: 20 * time.Second}
)

func handleQAReports(w http.ResponseWriter, r *http.Request) {
	shifts, err := qaGet()
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if err != nil && len(shifts) == 0 {
		w.WriteHeader(http.StatusBadGateway)
		json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}
	json.NewEncoder(w).Encode(map[string]any{"shifts": shifts})
}

func qaGet() ([]qaShift, error) {
	qaMu.Lock()
	defer qaMu.Unlock()
	if qaData != nil && time.Since(qaFetched) < qaTTL {
		return qaData, qaErr
	}
	data, err := qaFetch()
	if err != nil {
		// Serve the last good copy rather than an error, if we have one.
		if qaData != nil {
			return qaData, nil
		}
		qaErr = err
		qaFetched = time.Now()
		return nil, err
	}
	qaData, qaErr, qaFetched = data, nil, time.Now()
	return qaData, nil
}

func qaFetch() ([]qaShift, error) {
	token := deployer.Get().GitHubToken
	if token == "" {
		return nil, fmt.Errorf("no GitHub token configured")
	}

	var listing []struct {
		Name string `json:"name"`
		Type string `json:"type"`
	}
	if err := qaAPIJSON("/repos/"+qaRepo+"/contents/"+qaReportsPath, token, &listing); err != nil {
		return nil, err
	}

	byBase := map[string]*qaShift{}
	var order []string
	get := func(base string) *qaShift {
		if s, ok := byBase[base]; ok {
			return s
		}
		s := &qaShift{Name: base}
		byBase[base] = s
		order = append(order, base)
		return s
	}

	for _, f := range listing {
		if f.Type != "file" {
			continue
		}
		switch {
		case strings.HasSuffix(f.Name, ".metrics.json"):
			s := get(strings.TrimSuffix(f.Name, ".metrics.json"))
			if raw, err := qaRaw(f.Name, token); err == nil {
				s.Metrics = json.RawMessage(raw)
			}
		case strings.HasSuffix(f.Name, ".md") && f.Name != "README.md":
			s := get(strings.TrimSuffix(f.Name, ".md"))
			s.Report = qaReportsPath + "/" + f.Name
			if raw, err := qaRaw(f.Name, token); err == nil {
				s.Markdown = string(raw)
			}
		}
	}

	out := make([]qaShift, 0, len(order))
	for _, base := range order {
		s := byBase[base]
		qaDeriveDateShift(s)
		if s.Markdown == "" && len(s.Metrics) == 0 {
			continue
		}
		out = append(out, *s)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Date != out[j].Date {
			return out[i].Date > out[j].Date // newest date first
		}
		return qaShiftRank(out[i].Shift) > qaShiftRank(out[j].Shift) // later slot first
	})
	return out, nil
}

// qaDeriveDateShift fills Date/Shift from metrics.json when present, else from
// the filename ("YYYY-MM-DD" or "YYYY-MM-DD-<shift>").
func qaDeriveDateShift(s *qaShift) {
	if len(s.Metrics) > 0 {
		var m struct{ Date, Shift string }
		if json.Unmarshal(s.Metrics, &m) == nil {
			s.Date, s.Shift = m.Date, m.Shift
		}
	}
	if len(s.Name) >= 10 {
		if s.Date == "" {
			s.Date = s.Name[:10]
		}
		if s.Shift == "" {
			if len(s.Name) > 11 {
				s.Shift = s.Name[11:]
			} else {
				s.Shift = "nightly"
			}
		}
	}
}

// qaShiftRank orders same-day shifts by start time so "newest first" puts the
// latest slot on top.
func qaShiftRank(shift string) int {
	switch shift {
	case "nightly":
		return 1
	case "adhoc-morning":
		return 2
	case "adhoc-afternoon":
		return 3
	case "adhoc-evening":
		return 4
	case "adhoc-late":
		return 5
	default:
		return 3
	}
}

func qaAPIJSON(path, token string, dest any) error {
	body, err := qaAPI(path, token, "application/vnd.github+json")
	if err != nil {
		return err
	}
	return json.Unmarshal(body, dest)
}

func qaRaw(name, token string) ([]byte, error) {
	return qaAPI("/repos/"+qaRepo+"/contents/"+qaReportsPath+"/"+name, token, "application/vnd.github.raw")
}

func qaAPI(path, token, accept string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, "https://api.github.com"+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", accept)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	resp, err := qaClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, qaMaxFile))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("github %s: %s", path, strings.TrimSpace(string(body[:min(len(body), 200)])))
	}
	return body, nil
}
