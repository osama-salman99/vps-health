package deployer

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A queued VPS build must leave a wake-up file for the build runner straight away,
// instead of waiting up to 20 s for its next look at GitHub.
func TestQueuedVPSJobWakesTheBuildRunner(t *testing.T) {
	dir := t.TempDir()
	prev := buildWakeDir
	buildWakeDir = filepath.Join(dir, "wake")
	t.Cleanup(func() { buildWakeDir = prev })
	woke := func(repo string) bool {
		_, err := os.Stat(filepath.Join(buildWakeDir, repo))
		os.Remove(filepath.Join(buildWakeDir, repo))
		return err == nil
	}

	wakeBuildRunner("queued", "o/cart-app", []string{"self-hosted", "vps"})
	if !woke("cart-app") {
		t.Fatal("queued vps job: no wake-up file")
	}
	wakeBuildRunner("in_progress", "o/cart-app", []string{"vps"})
	wakeBuildRunner("queued", "o/cart-app", []string{"ubuntu-latest"})
	wakeBuildRunner("queued", "o/..", []string{"vps"})
	if left, _ := os.ReadDir(buildWakeDir); len(left) > 0 {
		t.Fatal("woke the runner for a started job, a GitHub-hosted job, or a bad name")
	}
}

func TestWebhookPassesQueuedJobsToTheBuildRunner(t *testing.T) {
	prev := buildWakeDir
	buildWakeDir = filepath.Join(t.TempDir(), "wake")
	t.Cleanup(func() { buildWakeDir = prev })
	mu.Lock()
	prevCfg := cfg
	cfg = Config{WebhookSecret: "sec"}
	mu.Unlock()
	t.Cleanup(func() { mu.Lock(); cfg = prevCfg; mu.Unlock() })

	body := `{"action":"queued","repository":{"full_name":"o/mail-app"},"workflow_job":{"labels":["self-hosted","linux","x64","vps"]}}`
	mac := hmac.New(sha256.New, []byte("sec"))
	mac.Write([]byte(body))
	r := httptest.NewRequest(http.MethodPost, "/hooks/github", strings.NewReader(body))
	r.Header.Set("X-GitHub-Event", "workflow_job")
	r.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	HandleWebhook(httptest.NewRecorder(), r)
	if _, err := os.Stat(filepath.Join(buildWakeDir, "mail-app")); err != nil {
		t.Fatalf("webhook did not wake the build runner: %v", err)
	}
}
