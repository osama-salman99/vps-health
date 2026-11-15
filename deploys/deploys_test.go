package deploys

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeDeploy stands in for Deploy's local port and counts how often it was asked.
func fakeDeploy(t *testing.T, body string) (*int, func()) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.URL.Path != "/state" {
			http.NotFound(w, r)
			return
		}
		out := body
		if r.URL.Query().Get("status") != "1" {
			var m map[string]any
			json.Unmarshal([]byte(body), &m)
			delete(m, "status")
			b, _ := json.Marshal(m)
			out = string(b)
		}
		w.Write([]byte(out))
	}))
	old := stateURL
	stateURL = srv.URL + "/state"
	forget := func() {
		for _, c := range []*cache{quick, status} {
			c.at, c.val, c.ok = time.Time{}, state{}, false
		}
	}
	forget()
	return &hits, func() {
		srv.Close()
		stateURL = old
		forget()
	}
}

const sample = `{"version":"v3","in_charge":"deploy",
 "deploying":{"cart":{"tag":"v72-abc1234","since":"2026-11-15T00:00:00Z"}},
 "pipelines":[{"name":"cart","sha":"a","stage":"deploying"},{"name":"gold","sha":"b","stage":"live"},
  {"name":"mail","sha":"c","stage":"build_failed"},{"name":"care","sha":"d","stage":"deploy_failed","retrying":true}],
 "status":[{"name":"cart","tag":"v71-x"}]}`

// Health shows only the pushes that failed; the full list is Deploy's.
func TestPipelinesAreOnlyTheFailedOnes(t *testing.T) {
	_, done := fakeDeploy(t, sample)
	defer done()
	w := httptest.NewRecorder()
	HandlePipelines(w, httptest.NewRequest("GET", "/api/pipelines", nil))
	var got []map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range got {
		names = append(names, p["name"].(string))
	}
	if strings.Join(names, ",") != "mail,care" {
		t.Fatalf("pipelines = %v, want only the failed mail and care", names)
	}
	if got[1]["retrying"] != true {
		t.Error("a failed row lost its other fields on the way through")
	}
}

// What Deploy is installing comes from its port, and one reading serves a burst of callers.
func TestDeployingIsReadFromDeployAndCached(t *testing.T) {
	hits, done := fakeDeploy(t, sample)
	defer done()
	for i := 0; i < 20; i++ {
		if d, ok := Deploying("cart"); !ok || d.Tag != "v72-abc1234" {
			t.Fatalf("Deploying(cart) = %v %v", d, ok)
		}
	}
	if _, ok := Deploying("gold"); ok {
		t.Error("gold is not being installed")
	}
	if *hits != 1 {
		t.Errorf("Deploy was asked %d times for one second's readings, want 1", *hits)
	}
}

// Each app's release state passes through as Deploy gave it.
func TestStatusComesFromDeploy(t *testing.T) {
	_, done := fakeDeploy(t, sample)
	defer done()
	w := httptest.NewRecorder()
	HandleStatus(w, httptest.NewRequest("GET", "/api/status", nil))
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != `[{"name":"cart","tag":"v71-x"}]` {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

// With Deploy down, nothing is shown as being installed and the status says so.
func TestDeployDown(t *testing.T) {
	_, done := fakeDeploy(t, sample)
	defer done()
	if len(DeployingAll()) != 1 {
		t.Fatal("no reading while Deploy was up")
	}
	stateURL = "http://127.0.0.1:1/state"
	quick.at, status.at = time.Time{}, time.Time{}
	if d := DeployingAll(); len(d) != 0 {
		t.Errorf("Deploy is down, yet %v shows as being installed", d)
	}
	w := httptest.NewRecorder()
	HandleStatus(w, httptest.NewRequest("GET", "/api/status", nil))
	if w.Code != http.StatusBadGateway {
		t.Errorf("status with Deploy down: %d, want 502", w.Code)
	}
}

// Health reads Deploy's app list and nothing else from the file: the token and the
// webhook secret beside it are never decoded, so no reply can carry them.
func TestConfigIsReadWithoutItsSecrets(t *testing.T) {
	dir := t.TempDir()
	old := configPath
	configPath = filepath.Join(dir, "deploy-config.json")
	defer func() { configPath = old }()
	os.WriteFile(configPath, []byte(`{"github_token":"ghp_SECRET","webhook_secret":"WHSECRET",
	  "services":[{"name":"cart","unit":"cart-a.service","enabled":true,"public_url":"https://cart.example.test"}]}`), 0o600)
	Load()
	b, _ := json.Marshal(Get())
	if strings.Contains(string(b), "SECRET") {
		t.Fatalf("a secret was kept: %s", b)
	}
	if s := Get().Services; len(s) != 1 || s[0].Unit != "cart-a.service" || !s[0].Enabled {
		t.Fatalf("services = %+v", s)
	}
}

// A two-copy app reads as the copy that serves now, never as its template unit: systemd
// refuses a template name, and one in the list makes it answer nothing for every app.
func TestTwoCopyAppsResolveToTheServingCopy(t *testing.T) {
	dir := t.TempDir()
	old := configPath
	configPath = filepath.Join(dir, "deploy-config.json")
	defer func() { configPath = old }()
	os.WriteFile(configPath, []byte(`{"services":[
	  {"name":"cart","unit":"cart@.service","slots":true,"target":"`+dir+`/cart/app.jar","health_url":"http://localhost:8280/actuator/health"},
	  {"name":"vps-health","unit":"vps-health.service","target":"/opt/vps-health/vps-health","health_url":"http://127.0.0.1:8200/version"}]}`), 0o600)
	os.MkdirAll(filepath.Join(dir, "cart"), 0o755)
	Load()
	s := Get().Services
	if s[0].Unit != "cart@a.service" || s[0].HealthURL != "http://localhost:8280/actuator/health" {
		t.Errorf("copy a: %s %s", s[0].Unit, s[0].HealthURL)
	}
	if s[1].Unit != "vps-health.service" {
		t.Errorf("a one-copy app changed: %s", s[1].Unit)
	}
	os.WriteFile(filepath.Join(dir, "cart", ".active-slot"), []byte("b\n"), 0o644)
	if s := Get().Services[0]; s.Unit != "cart@b.service" || s.HealthURL != "http://localhost:8285/actuator/health" {
		t.Errorf("copy b: %s %s", s.Unit, s.HealthURL)
	}
}
