package main

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/osama-salman99/vps-health/deploys"
	"github.com/osama-salman99/vps-health/rootjobs"
)

// The dashboard's requests, and nothing else, are what the helper does.
func TestTheHelpersJobsAreTheseSeven(t *testing.T) {
	want := []string{"apps", "storage", "container", "tunnel", "restart", "usage", "probe"}
	jobs := helperJobs()
	if len(jobs) != len(want) {
		t.Errorf("%d jobs, want %d: a new one is a new thing the dashboard's account can have root do", len(jobs), len(want))
	}
	for _, n := range want {
		if jobs[n] == nil {
			t.Errorf("no job %s", n)
		}
	}
}

// Without CLAUDE_USAGE and a container nothing touches the Claude account or Docker.
func TestJobsThatAreNotSetUpDoNothing(t *testing.T) {
	t.Setenv("CODER_CONTAINER", "")
	t.Setenv("CLAUDE_USAGE", "on")
	jobs := helperJobs()
	for _, n := range []string{"container", "usage", "probe"} {
		if _, err := jobs[n](""); err != errOff {
			t.Errorf("%s: %v", n, err)
		}
	}
}

func TestAtMostEveryKeepsTheAnswer(t *testing.T) {
	runs := 0
	job := atMostEvery(50*time.Millisecond, func() (any, error) { runs++; return runs, nil })
	for range 5 {
		if v, _ := job(""); v != 1 {
			t.Fatalf("asked again too soon and got %v", v)
		}
	}
	time.Sleep(60 * time.Millisecond)
	if v, _ := job(""); v != 2 {
		t.Fatalf("after the wait: %v", v)
	}
}

// The app list crosses to the dashboard; the token and the webhook secret in the same file do not.
func TestTheAppListLeavesTheSecretsBehind(t *testing.T) {
	dir := t.TempDir()
	conf := `{"github_token":"tok-123","webhook_secret":"hook-456","services":[{"name":"cart","unit":"cart@.service","token":"x-789"}]}`
	if err := os.WriteFile(filepath.Join(dir, "deploy-config.json"), []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	defer deploys.UseConfig(filepath.Join(dir, "deploy-config.json"))()
	path := filepath.Join(t.TempDir(), "h.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go rootjobs.Serve(ln, helperJobs())
	t.Setenv("HEALTH_HELPER", path)
	var raw json.RawMessage
	if err := rootjobs.Call("apps", "", 2*time.Second, &raw); err != nil {
		t.Fatal(err)
	}
	if s := string(raw); !strings.Contains(s, `"cart"`) || strings.Contains(s, "-123") || strings.Contains(s, "-456") || strings.Contains(s, "-789") {
		t.Fatalf("sent to the dashboard: %s", s)
	}
}
