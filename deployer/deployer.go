// Package deployer pulls released artifacts from GitHub and installs them on
// this box: download -> atomic swap -> restart -> health-check -> roll back if
// the service does not come up.
package deployer

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	configPath   = "/opt/vps-health/deploy-config.json"
	ntfyURL      = "REDACTED"
	pollInterval = 10 * time.Minute // safety net for missed webhooks
	healthWait   = 60 * time.Second
	latestTTL    = 5 * time.Minute // how long a fetched release tag stays good
)

// Kind describes how an artifact is installed.
const (
	KindJar     = "jar"     // replace a file, restart the unit
	KindBinary  = "binary"  // same as jar, but the file is an executable
	KindTarball = "tarball" // unpack into a directory (static sites)
)

// Service is one deployable unit.
type Service struct {
	Name         string `json:"name"`
	Repo         string `json:"repo"` // owner/name
	Unit         string `json:"unit"` // systemd unit; empty = nothing to restart
	Kind         string `json:"kind"`
	Target       string `json:"target"`        // file path, or directory for tarball
	AssetPattern string `json:"asset_pattern"` // regex matched against asset names
	HealthURL    string `json:"health_url"`    // optional HTTP check after restart
	PublicURL    string `json:"public_url"`    // where a human reaches it; shown on the dashboard
	Enabled      bool   `json:"enabled"`
}

// Config is the whole deployer configuration, edited from the config tab.
type Config struct {
	GitHubToken     string    `json:"github_token"`   // read-only; needed for private release assets
	WebhookSecret   string    `json:"webhook_secret"` // shared secret for GitHub webhooks
	WatchdogEnabled bool      `json:"watchdog_enabled"`
	Services        []Service `json:"services"`
}

var (
	mu  sync.RWMutex
	cfg Config
)

// OnSave runs after the config changes, so whatever the config controls can be
// brought in line with it. main wires this up; the deployer itself must not
// import the packages it would otherwise need to call.
var OnSave func(Config)

// Load reads config from disk, seeding defaults on first run.
func Load() {
	mu.Lock()
	defer mu.Unlock()

	data, err := os.ReadFile(configPath)
	if err != nil {
		log.Printf("deployer: no config at %s, seeding defaults", configPath)
		cfg = defaultConfig()
		saveLocked()
		return
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		log.Printf("deployer: config is corrupt (%v), seeding defaults", err)
		cfg = defaultConfig()
		saveLocked()
		return
	}
	if backfillLocked() {
		log.Print("deployer: filled in missing public URLs")
		saveLocked()
	}
	log.Printf("deployer: loaded %d services", len(cfg.Services))
}

// Get returns a copy of the current config.
func Get() Config {
	mu.RLock()
	defer mu.RUnlock()
	return cfg
}

// Put replaces the config and persists it. If it cannot be written to disk the
// previous config stays in effect, so what is running always matches what is saved.
func Put(c Config) error {
	mu.Lock()
	prev := cfg
	cfg = c
	if err := saveLocked(); err != nil {
		cfg = prev
		mu.Unlock()
		return err
	}
	mu.Unlock()

	// Outside the lock: the hook shells out to systemctl, and holding the config
	// lock while doing that would stall every page that reads it.
	if OnSave != nil {
		OnSave(c)
	}
	return nil
}

func saveLocked() error {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
		return err
	}
	// 0600: the file holds the GitHub token and webhook secret.
	return os.WriteFile(configPath, data, 0o600)
}

func defaultConfig() Config {
	return Config{
		WatchdogEnabled: true,
		Services: []Service{
			{Name: "feed-a-crawler", Repo: "owner/feed-a-crawler", Unit: "feed-a-crawler.service",
				Kind: KindJar, Target: "/opt/feed-a-crawler/app.jar", AssetPattern: `feed-a-crawler-.*\.jar$`,
				HealthURL: "http://localhost:8080/", PublicURL: "https://feed-a.example.test", Enabled: true},
			{Name: "feed-b-crawler", Repo: "owner/feed-b-crawler", Unit: "feed-b-crawler.service",
				Kind: KindJar, Target: "/opt/feed-b-crawler/app.jar", AssetPattern: `feed-b-crawler-.*\.jar$`,
				HealthURL: "http://localhost:8100/", PublicURL: "https://feed-b.example.test", Enabled: true},
			{Name: "feed-c-crawler", Repo: "owner/feed-c-crawler", Unit: "feed-c-crawler.service",
				Kind: KindJar, Target: "/opt/feed-c-crawler/app.jar", AssetPattern: `feed-c-crawler-.*\.jar$`,
				HealthURL: "http://localhost:8120/", PublicURL: "https://feed-c.example.test", Enabled: true},
			{Name: "feed-d-crawler", Repo: "owner/feed-d-crawler", Unit: "feed-d-crawler.service",
				Kind: KindJar, Target: "/opt/feed-d-crawler/app.jar", AssetPattern: `feed-d-crawler-.*\.jar$`,
				HealthURL: "http://localhost:8130/", PublicURL: "https://feed-d.example.test", Enabled: true},
			{Name: "transport-service", Repo: "owner/transport-service", Unit: "transport-service.service",
				Kind: KindJar, Target: "/opt/transport-service/app.jar", AssetPattern: `transport-service-.*\.jar$`,
				HealthURL: "http://localhost:8140/", PublicURL: "https://transport.example.test", Enabled: true},
			{Name: "vps-health", Repo: "owner/vps-health", Unit: "vps-health.service",
				Kind: KindBinary, Target: "/opt/vps-health/vps-health", AssetPattern: `^vps-health$`,
				HealthURL: "", PublicURL: "https://health.example.test", Enabled: true},
			{Name: "osmosis-index", Repo: "owner/osmosis-index", Unit: "",
				Kind: KindTarball, Target: "/var/www/osmosis", AssetPattern: `\.tar\.gz$`,
				HealthURL: "", PublicURL: "https://example.test", Enabled: true},
		},
	}
}

// backfill fills in fields added after a config was written. Without it, adding
// a field would mean every existing install silently runs with it blank until
// someone types the value in by hand.
func backfillLocked() bool {
	defaults := defaultConfig().Services
	changed := false
	for i, s := range cfg.Services {
		if s.PublicURL != "" {
			continue
		}
		for _, d := range defaults {
			if d.Name == s.Name && d.PublicURL != "" {
				cfg.Services[i].PublicURL = d.PublicURL
				changed = true
				break
			}
		}
	}
	return changed
}

func findByRepo(repo string) (Service, bool) {
	mu.RLock()
	defer mu.RUnlock()
	for _, s := range cfg.Services {
		if strings.EqualFold(s.Repo, repo) {
			return s, true
		}
	}
	return Service{}, false
}

// deployedTagPath records what is currently installed, so the poller can tell
// whether a release is already live.
func deployedTagPath(s Service) string {
	dir := s.Target
	if s.Kind != KindTarball {
		dir = filepath.Dir(s.Target)
	}
	return filepath.Join(dir, ".deployed-tag")
}

func deployedTag(s Service) string {
	b, err := os.ReadFile(deployedTagPath(s))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// deployedAt is when the current version was installed (the marker's mtime).
func deployedAt(s Service) string {
	fi, err := os.Stat(deployedTagPath(s))
	if err != nil {
		return ""
	}
	return fi.ModTime().UTC().Format(time.RFC3339)
}

// unitState reports the systemd state, or "n/a" for things with no unit (a
// static site has nothing to run).
func unitState(s Service) string {
	if s.Unit == "" {
		return "n/a"
	}
	out, _ := exec.Command("systemctl", "is-active", s.Unit).Output()
	st := strings.TrimSpace(string(out))
	if st == "" {
		return "unknown"
	}
	return st
}

// Deploy installs the given release tag of a service. It is the single entry
// point used by both the webhook and the poller.
func Deploy(s Service, tag string) error {
	// An empty tag means "whatever is newest" (a manual redeploy). Resolve it up
	// front so the version we record is the version we actually installed.
	if tag == "" {
		rel := refreshLatest(s.Repo)
		if rel.Tag == "" {
			return fmt.Errorf("no release found for %s: %s", s.Repo, rel.Err)
		}
		tag = rel.Tag
	}
	log.Printf("deployer: %s -> %s", s.Name, tag)

	// Published for the whole deploy, rollback included: the restart it does on
	// the way out looks just as much like an outage as the one on the way in.
	beginDeploy(s.Name, tag)
	defer endDeploy(s.Name)

	asset, err := findAsset(s, tag)
	if err != nil {
		return fmt.Errorf("locate asset: %w", err)
	}

	tmp, err := download(asset)
	if err != nil {
		return fmt.Errorf("download: %w", err)
	}
	defer os.Remove(tmp)

	backup, err := install(s, tmp)
	if err != nil {
		return fmt.Errorf("install: %w", err)
	}

	if err := restart(s); err != nil {
		rollback(s, backup)
		notify("Deploy failed", fmt.Sprintf("%s %s: restart failed, rolled back", s.Name, tag), "rotating_light", "high")
		return fmt.Errorf("restart: %w", err)
	}

	if err := verify(s); err != nil {
		rollback(s, backup)
		notify("Deploy failed", fmt.Sprintf("%s %s: unhealthy, rolled back", s.Name, tag), "rotating_light", "high")
		return fmt.Errorf("verify: %w", err)
	}

	_ = os.WriteFile(deployedTagPath(s), []byte(tag), 0o644)
	markDeployed(s.Repo, tag)
	if backup != "" {
		os.RemoveAll(backup)
	}
	// Successful deploys are routine — only failures are worth interrupting for.
	log.Printf("deployer: %s %s deployed OK", s.Name, tag)
	return nil
}

// ---------- GitHub ----------

type ghAsset struct {
	Name string `json:"name"`
	URL  string `json:"url"` // API URL, works for private repos with a token
}

type ghRelease struct {
	TagName string    `json:"tag_name"`
	Assets  []ghAsset `json:"assets"`
}

// Release lookups sit on the path that serves the config page, so a stalled
// connection to GitHub must not hang it. Asset downloads keep the default
// (unbounded) client — a jar can legitimately take a while.
var ghClient = &http.Client{Timeout: 10 * time.Second}

func fetchRelease(repo, tag string) (ghRelease, error) {
	var rel ghRelease
	url := fmt.Sprintf("https://api.github.com/repos/%s/releases/tags/%s", repo, tag)
	if tag == "" {
		url = fmt.Sprintf("https://api.github.com/repos/%s/releases/latest", repo)
	}

	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return rel, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	if t := Get().GitHubToken; t != "" {
		req.Header.Set("Authorization", "Bearer "+t)
	}

	resp, err := ghClient.Do(req)
	if err != nil {
		return rel, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 400))
		return rel, fmt.Errorf("github %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}
	return rel, json.NewDecoder(resp.Body).Decode(&rel)
}

// ---------- latest-release cache ----------

// An open config page asks for the newest tag of every service every 15s. Going
// to GitHub each time would burn the rate limit for an answer that changes a few
// times a day, so tags are cached and refetched at most once per latestTTL.
type latestRel struct {
	Tag     string // newest published tag; "" if we have never got one
	Err     string // why the last fetch failed, if it did
	Fetched time.Time
}

var (
	latestMu sync.Mutex
	latest   = map[string]latestRel{} // repo -> newest release
)

// latestFor returns the newest published tag of a repo, fetching it only when
// the cached copy has aged out.
func latestFor(repo string) latestRel {
	latestMu.Lock()
	prev, ok := latest[repo]
	latestMu.Unlock()

	if ok && time.Since(prev.Fetched) < latestTTL {
		return prev
	}
	return refreshLatest(repo)
}

// refreshLatest always asks GitHub. Use it where a stale answer would be wrong
// (deploying), rather than merely out of date (drawing the page).
func refreshLatest(repo string) latestRel {
	rel, err := fetchRelease(repo, "")

	latestMu.Lock()
	defer latestMu.Unlock()

	cur := latestRel{Tag: rel.TagName, Fetched: time.Now()}
	if err != nil {
		// A GitHub blip should not erase a tag we already know; report the error
		// alongside the last good answer instead of pretending we know nothing.
		cur.Tag = latest[repo].Tag
		cur.Err = err.Error()
	}
	latest[repo] = cur
	return cur
}

// markDeployed records a tag we just installed. It came from a real release, so
// it is at least as new as anything cached — without this, a service would look
// "outdated" for the rest of the TTL immediately after being updated.
func markDeployed(repo, tag string) {
	latestMu.Lock()
	defer latestMu.Unlock()
	if prev, ok := latest[repo]; ok && prev.Tag == tag {
		return
	}
	latest[repo] = latestRel{Tag: tag, Fetched: time.Now()}
}

func findAsset(s Service, tag string) (ghAsset, error) {
	rel, err := fetchRelease(s.Repo, tag)
	if err != nil {
		return ghAsset{}, err
	}
	re, err := regexp.Compile(s.AssetPattern)
	if err != nil {
		return ghAsset{}, fmt.Errorf("bad asset_pattern %q: %w", s.AssetPattern, err)
	}
	for _, a := range rel.Assets {
		if re.MatchString(a.Name) {
			return a, nil
		}
	}
	return ghAsset{}, fmt.Errorf("no asset matching %q in %s", s.AssetPattern, rel.TagName)
}

// download streams a release asset to a temp file.
func download(a ghAsset) (string, error) {
	req, err := http.NewRequest("GET", a.URL, nil)
	if err != nil {
		return "", err
	}
	// Asking for octet-stream makes the API return the binary, not JSON metadata.
	req.Header.Set("Accept", "application/octet-stream")
	if t := Get().GitHubToken; t != "" {
		req.Header.Set("Authorization", "Bearer "+t)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("asset download: %s", resp.Status)
	}

	f, err := os.CreateTemp("/tmp", "deploy-*")
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := io.Copy(f, resp.Body); err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// ---------- install ----------

// install puts the artifact in place and returns the path of the backup it took.
func install(s Service, tmp string) (string, error) {
	switch s.Kind {
	case KindTarball:
		return installTarball(s, tmp)
	default:
		return installFile(s, tmp)
	}
}

func installFile(s Service, tmp string) (string, error) {
	if err := os.MkdirAll(filepath.Dir(s.Target), 0o755); err != nil {
		return "", err
	}

	backup := ""
	if _, err := os.Stat(s.Target); err == nil {
		backup = s.Target + ".bak"
		if err := os.Rename(s.Target, backup); err != nil {
			return "", fmt.Errorf("backup: %w", err)
		}
	}

	mode := os.FileMode(0o644)
	if s.Kind == KindBinary {
		mode = 0o755
	}
	// Stage next to the target so the rename is atomic (same filesystem).
	staged := s.Target + ".new"
	if err := copyFile(tmp, staged, mode); err != nil {
		return backup, err
	}
	if err := os.Rename(staged, s.Target); err != nil {
		return backup, err
	}
	return backup, nil
}

func installTarball(s Service, tmp string) (string, error) {
	backup := ""
	if _, err := os.Stat(s.Target); err == nil {
		backup = s.Target + ".bak"
		os.RemoveAll(backup)
		if err := os.Rename(s.Target, backup); err != nil {
			return "", fmt.Errorf("backup: %w", err)
		}
	}
	if err := os.MkdirAll(s.Target, 0o755); err != nil {
		return backup, err
	}
	if err := untar(tmp, s.Target); err != nil {
		return backup, err
	}
	return backup, nil
}

func untar(archive, dest string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}

		// Reject path traversal (../) before touching the filesystem.
		target := filepath.Join(dest, filepath.Clean("/"+h.Name))
		if !strings.HasPrefix(target, filepath.Clean(dest)+string(os.PathSeparator)) && target != filepath.Clean(dest) {
			return fmt.Errorf("unsafe path in archive: %s", h.Name)
		}

		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, os.FileMode(h.Mode))
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, tr); err != nil {
				out.Close()
				return err
			}
			out.Close()
		}
	}
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	defer out.Close()

	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Sync()
}

func rollback(s Service, backup string) {
	if backup == "" {
		return
	}
	log.Printf("deployer: rolling back %s", s.Name)
	if s.Kind == KindTarball {
		os.RemoveAll(s.Target)
	} else {
		os.Remove(s.Target)
	}
	if err := os.Rename(backup, s.Target); err != nil {
		log.Printf("deployer: rollback failed for %s: %v", s.Name, err)
		return
	}
	_ = restart(s)
}

// ---------- restart & verify ----------

func restart(s Service) error {
	if s.Unit == "" {
		return nil // static site: nothing to restart
	}

	// vps-health restarting itself would kill this process mid-request, so do it
	// detached and let systemd bring the new binary up.
	if s.Unit == "vps-health.service" {
		go func() {
			time.Sleep(2 * time.Second)
			exec.Command("systemctl", "restart", s.Unit).Run()
		}()
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "systemctl", "restart", s.Unit).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// verify waits for the unit to be active and (optionally) for HTTP to answer.
func verify(s Service) error {
	if s.Unit == "" || s.Unit == "vps-health.service" {
		return nil // nothing to check, or we are the thing restarting
	}

	deadline := time.Now().Add(healthWait)
	for time.Now().Before(deadline) {
		time.Sleep(3 * time.Second)

		out, _ := exec.Command("systemctl", "is-active", s.Unit).Output()
		if strings.TrimSpace(string(out)) != "active" {
			continue
		}
		if s.HealthURL == "" {
			return nil
		}
		if httpOK(s.HealthURL) {
			return nil
		}
	}
	return fmt.Errorf("%s did not become healthy within %s", s.Name, healthWait)
}

func httpOK(url string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode < 500
}

// ---------- poller (safety net) ----------

// Poll catches releases whose webhook never arrived. It runs once at startup so
// a freshly booted box converges immediately instead of idling for an interval.
func Poll() {
	pollOnce()

	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for range ticker.C {
		pollOnce()
	}
}

func pollOnce() {
	for _, s := range Get().Services {
		// Look up disabled services too: they do not deploy, but the config page
		// still shows how far behind they have drifted.
		rel := latestFor(s.Repo)
		if rel.Err != "" {
			log.Printf("deployer: cannot read releases for %s: %s", s.Name, rel.Err)
		}
		if !s.Enabled || rel.Tag == "" || rel.Tag == deployedTag(s) {
			continue
		}
		log.Printf("deployer: %s has %s, deployed %q", s.Name, rel.Tag, deployedTag(s))
		if err := Deploy(s, rel.Tag); err != nil {
			log.Printf("deployer: %s failed: %v", s.Name, err)
		}
	}
}

func notify(title, message, tag, priority string) {
	req, err := http.NewRequest("POST", ntfyURL, strings.NewReader(message))
	if err != nil {
		return
	}
	req.Header.Set("Title", title)
	req.Header.Set("Tags", tag)
	req.Header.Set("Priority", priority)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return
	}
	resp.Body.Close()
}
