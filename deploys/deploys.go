// Package deploys is Health's read-only view of Deploy (deploy.<domain>), the app that
// installs every release. Health used to do that itself; now it only shows it:
//   - the list of apps comes from Deploy's config file, read and never written;
//   - what is being installed, failed pushes and each app's release state come from
//     Deploy's local port, 127.0.0.1:8203/state, which answers this server and nothing else.
//
// Nothing here can deploy, retry, change the config or read its secrets. The config file is root's
// alone because of those secrets, so when the dashboard has a root helper, that reads it and hands
// over the app list only.
package deploys

import (
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/osama-salman99/vps-health/rootjobs"
	"github.com/osama-salman99/vps-health/site"
)

// configPath is Deploy's config. Health reads only the app list from it.
var configPath = site.Env("DEPLOY_DIR", "/opt/deploy") + "/deploy-config.json"

// stateURL is Deploy's local port.
var stateURL = "http://127.0.0.1:8203/state"

// DeployURL() is where every deploy action now happens.
func DeployURL() string { return site.URL("deploy", "/") }

// Service is the part of an app's deploy entry Health shows.
type Service struct {
	Name      string `json:"name"`
	Repo      string `json:"repo"`
	Unit      string `json:"unit"`
	HealthURL string `json:"health_url"`
	PublicURL string `json:"public_url"`
	Label     string `json:"label,omitempty"` // the name pages show; empty: made from Name
	Enabled   bool   `json:"enabled"`
	// Two-copy apps: Unit is a template (cart@.service) and the copy serving now is
	// in .active-slot beside the app's files. Get resolves it, so readers see a real unit.
	Slots  bool   `json:"slots,omitempty"`
	Kind   string `json:"kind"`
	Target string `json:"target"`
}

// Config is the app list. The token and webhook secret in the same file are never decoded.
type Config struct {
	Services []Service `json:"services"`
}

var (
	mu      sync.RWMutex
	current Config
	stamp   string
)

// UseConfig points Health at another config file, for tests; the result puts the old one back.
func UseConfig(path string) func() {
	old := configPath
	configPath = path
	return func() { configPath = old }
}

// ReadConfig reads the app list from Deploy's file.
func ReadConfig() (Config, error) {
	var c Config
	b, err := os.ReadFile(configPath)
	if err != nil {
		return c, err
	}
	if json.Unmarshal(b, &c) != nil { // its error can quote the file, which holds secrets
		return Config{}, errors.New("not valid JSON")
	}
	return c, nil
}

// Load reads the app list and reports whether it could. A missing or broken file keeps whatever
// was read before.
func Load() bool {
	at := fileStamp()
	var c Config
	var err error
	if rootjobs.On() {
		err = rootjobs.Call("apps", "", 5*time.Second, &c)
	} else {
		c, err = ReadConfig()
	}
	if err != nil {
		log.Printf("deploys: cannot read Deploy's config: %v", err)
		return false
	}
	mu.Lock()
	current, stamp = c, at
	mu.Unlock()
	log.Printf("deploys: %d services in Deploy's config", len(c.Services))
	return true
}

// Get returns the app list, each two-copy app resolved to the copy serving now.
func Get() Config {
	mu.RLock()
	defer mu.RUnlock()
	c := Config{Services: make([]Service, len(current.Services))}
	for i, s := range current.Services {
		c.Services[i] = live(s)
	}
	return c
}

// slotOffset is how far copy b's ports sit above copy a's, as Deploy has them.
const slotOffset = 5

// live is a two-copy app as the copy that serves now: its unit and its health port.
func live(s Service) Service {
	if !s.Slots {
		return s
	}
	dir := filepath.Dir(s.Target)
	if s.Kind == "tarball" {
		dir = s.Target
	}
	slot := "a"
	if b, _ := os.ReadFile(filepath.Join(dir, ".active-slot")); strings.TrimSpace(string(b)) == "b" {
		slot = "b"
	}
	prefix, _, _ := strings.Cut(s.Unit, "@")
	s.Unit = prefix + "@" + slot + ".service"
	if slot == "b" {
		s.HealthURL = shiftPort(s.HealthURL)
	}
	return s
}

// shiftPort moves a URL's port up to copy b's.
func shiftPort(addr string) string {
	u, err := url.Parse(addr)
	if err != nil || u.Host == "" {
		return addr
	}
	host, port, err := net.SplitHostPort(u.Host)
	if err != nil {
		return addr
	}
	p, err := strconv.Atoi(port)
	if err != nil {
		return addr
	}
	u.Host = net.JoinHostPort(host, strconv.Itoa(p+slotOffset))
	return u.String()
}

func fileStamp() string {
	fi, err := os.Stat(configPath)
	if err != nil {
		return ""
	}
	return fi.ModTime().String() + "/" + strconv.FormatInt(fi.Size(), 10)
}

// Watch re-reads the app list whenever Deploy saves its config.
func Watch(every time.Duration) {
	for range time.Tick(every) {
		mu.RLock()
		old := stamp
		mu.RUnlock()
		if s := fileStamp(); s != "" && s != old {
			Load()
		}
	}
}

// InFlight is a release being installed right now.
type InFlight struct {
	Tag   string    `json:"tag"`
	Since time.Time `json:"since"`
}

type state struct {
	InCharge  string              `json:"in_charge"`
	Deploying map[string]InFlight `json:"deploying"`
	Pipelines []json.RawMessage   `json:"pipelines"`
	Status    []json.RawMessage   `json:"status"`
}

var client = &http.Client{Timeout: 10 * time.Second}

func fetch(withStatus bool) (state, error) {
	u := stateURL
	if withStatus {
		u += "?status=1"
	}
	var s state
	resp, err := client.Get(u)
	if err != nil {
		return s, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return s, &http.ProtocolError{ErrorString: "Deploy answered " + resp.Status}
	}
	return s, json.NewDecoder(resp.Body).Decode(&s)
}

// cache keeps one reading for a short while, so the per-second collector and many open
// pages cost Deploy one request per period, not one each.
type cache struct {
	mu     sync.Mutex
	every  time.Duration
	status bool
	at     time.Time
	val    state
	ok     bool
}

func (c *cache) get() (state, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Since(c.at) < c.every {
		return c.val, c.ok
	}
	v, err := fetch(c.status)
	c.at = time.Now()
	if err != nil {
		// Keep showing the last good reading of releases, but never a stale deploy in progress.
		c.val.Deploying = nil
		c.ok = false
		return c.val, false
	}
	c.val, c.ok = v, true
	return v, true
}

var (
	quick  = &cache{every: time.Second}
	status = &cache{every: 30 * time.Second, status: true}
)

// DeployingAll lists what Deploy is installing right now.
func DeployingAll() map[string]InFlight {
	s, _ := quick.get()
	out := make(map[string]InFlight, len(s.Deploying))
	for k, v := range s.Deploying {
		out[k] = v
	}
	return out
}

// Deploying reports whether Deploy is installing this app right now.
func Deploying(name string) (InFlight, bool) {
	d, ok := DeployingAll()[name]
	return d, ok
}

// HandlePipelines lists the pushes that failed to build or deploy, and nothing else:
// pushes that are fine belong on Deploy's own page.
func HandlePipelines(w http.ResponseWriter, r *http.Request) {
	s, _ := quick.get()
	out := []json.RawMessage{}
	for _, p := range s.Pipelines {
		var head struct {
			Stage string `json:"stage"`
		}
		if json.Unmarshal(p, &head) == nil && strings.HasSuffix(head.Stage, "_failed") {
			out = append(out, p)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(out)
}

// HandleStatus is each app's release state: what runs, the newest release, a failed one.
func HandleStatus(w http.ResponseWriter, r *http.Request) {
	s, ok := status.get()
	if !ok && s.Status == nil {
		http.Error(w, "Deploy is not answering", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if s.Status == nil {
		s.Status = []json.RawMessage{}
	}
	json.NewEncoder(w).Encode(s.Status)
}
