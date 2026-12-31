// Package pi keeps an eye on a Raspberry Pi hub at home for the dashboard's Pi tab.
// It is off until HUB_ADDR is set.
//
// The Pi sits behind a WireGuard tunnel: HUB_ADDR is its address on the tunnel
// (HUB_TUNNEL, usually wg0). Every 30 seconds this asks the Pi for its health over
// ssh as HUB_USER, with a key (HUB_KEY) the Pi only accepts for one forced command
// (pi-status, which prints one JSON object), and reads this end of the tunnel with
// `wg show <tunnel> dump` for when the Pi last checked in. The result is cached; the
// page only ever reads the cache, so a Pi that is off or slow never holds anything up.
//
// The tunnel is set up separately and may not exist yet. Until it does, the tab
// says the Pi is not connected yet rather than showing errors.
package pi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/osama-salman99/vps-health/rootjobs"
	"github.com/osama-salman99/vps-health/site"
)

// The hub's settings; HUB_ADDR empty means there is no hub and the tab is off.
var (
	piUser = site.Env("HUB_USER", "pi")
	tunnel = site.Env("HUB_TUNNEL", "wg0")
)

// piAddr is the hub's address on the tunnel (HUB_ADDR).
func piAddr() string { return os.Getenv("HUB_ADDR") }

// Enabled reports whether a hub is set up (HUB_ADDR).
func Enabled() bool { return piAddr() != "" }

const (
	pollEvery  = 30 * time.Second
	sshTimeout = 5 * time.Second
	// A reply is never more than a few kilobytes; anything far bigger is not pi-status.
	maxReply = 256 << 10
)

// Container is one entry of `docker ps -a` on the Pi.
type Container struct {
	Name    string `json:"name"`
	Image   string `json:"image,omitempty"`
	State   string `json:"state,omitempty"`
	Status  string `json:"status,omitempty"`
	Started string `json:"started,omitempty"`
	Version string `json:"version,omitempty"`
}

// Status is what pi-status reports. Every field may be missing or null on the
// Pi's side, so everything here is optional too, and a field of the wrong type
// is dropped on its own instead of failing the whole reading.
type Status struct {
	Host       string      `json:"host,omitempty"`
	Time       *int64      `json:"time,omitempty"`
	UptimeS    *int64      `json:"uptime_s,omitempty"`
	Load       []float64   `json:"load,omitempty"`
	CPUs       *int        `json:"cpus,omitempty"`
	CPUTempC   *float64    `json:"cpu_temp_c,omitempty"`
	Throttled  *string     `json:"throttled,omitempty"`
	Throttle   *Throttle   `json:"throttle,omitempty"`
	Mem        *Mem        `json:"mem,omitempty"`
	Disk       *Disk       `json:"disk,omitempty"`
	OS         string      `json:"os,omitempty"`
	Kernel     string      `json:"kernel,omitempty"`
	Model      string      `json:"model,omitempty"`
	Containers []Container `json:"containers,omitempty"`
	Zigbee     *Zigbee     `json:"zigbee,omitempty"`
	Sensor     *Sensor     `json:"sensor,omitempty"`
}

type Mem struct {
	TotalMB     *float64 `json:"total_mb,omitempty"`
	AvailableMB *float64 `json:"available_mb,omitempty"`
}

type Disk struct {
	TotalGB *float64 `json:"total_gb,omitempty"`
	UsedGB  *float64 `json:"used_gb,omitempty"`
}

type Zigbee struct {
	Bridge  string `json:"bridge,omitempty"`
	Devices *int   `json:"devices,omitempty"`
}

// Sensor is the presence sensor in the living room, as the message hub sees it:
// "online" or "offline" (its last will), how long it has been up, its firmware.
// OfflineSince is Health's own note of when it first saw the sensor offline, so the
// pages can tell a sensor that just dropped out from one that was unplugged on purpose;
// OfflineUnsure says it was already offline when Health first looked.
type Sensor struct {
	Status        string `json:"status,omitempty"`
	UptimeS       *int64 `json:"uptime_s,omitempty"`
	Firmware      string `json:"firmware,omitempty"`
	OfflineSince  int64  `json:"offline_since,omitempty"`
	OfflineUnsure bool   `json:"offline_unsure,omitempty"`
}

// Throttle is the Pi firmware's throttled flags (vcgencmd get_throttled) in
// words: what is happening now, and what has happened since it booted.
type Throttle struct {
	Now  []string `json:"now"`
	Past []string `json:"past"`
}

var throttleBits = []string{"under-voltage", "speed capped", "throttled", "temperature limit"}

// decodeThrottled reads "0x50005"-style flags: bits 0-3 are now, 16-19 since boot.
func decodeThrottled(s string) (*Throttle, bool) {
	v, err := strconv.ParseUint(strings.TrimPrefix(strings.TrimSpace(strings.ToLower(s)), "0x"), 16, 32)
	if err != nil {
		return nil, false
	}
	t := &Throttle{Now: []string{}, Past: []string{}}
	for i, name := range throttleBits {
		if v&(1<<i) != 0 {
			t.Now = append(t.Now, name)
		}
		if v&(1<<(16+i)) != 0 {
			t.Past = append(t.Past, name)
		}
	}
	return t, true
}

// Parse reads pi-status's JSON.
func Parse(out []byte) (*Status, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(bytes.TrimSpace(out), &m); err != nil {
		return nil, fmt.Errorf("not a JSON object: %w", err)
	}
	s := &Status{}
	field(m, "host", &s.Host)
	field(m, "time", &s.Time)
	field(m, "uptime_s", &s.UptimeS)
	field(m, "load", &s.Load)
	field(m, "cpus", &s.CPUs)
	field(m, "cpu_temp_c", &s.CPUTempC)
	field(m, "throttled", &s.Throttled)
	field(m, "os", &s.OS)
	field(m, "kernel", &s.Kernel)
	field(m, "model", &s.Model)
	if s.Throttled != nil {
		if t, ok := decodeThrottled(*s.Throttled); ok {
			s.Throttle = t
		} else {
			s.Throttled = nil
		}
	}
	if len(s.Load) > 3 {
		s.Load = s.Load[:3]
	}
	var sub map[string]json.RawMessage
	if field(m, "mem", &sub) {
		mem := &Mem{}
		field(sub, "total_mb", &mem.TotalMB)
		field(sub, "available_mb", &mem.AvailableMB)
		s.Mem = mem
	}
	sub = nil
	if field(m, "disk", &sub) {
		d := &Disk{}
		field(sub, "total_gb", &d.TotalGB)
		field(sub, "used_gb", &d.UsedGB)
		s.Disk = d
	}
	sub = nil
	if field(m, "zigbee", &sub) {
		z := &Zigbee{}
		field(sub, "bridge", &z.Bridge)
		field(sub, "devices", &z.Devices)
		s.Zigbee = z
	}
	sub = nil
	if field(m, "sensor", &sub) {
		sn := &Sensor{}
		field(sub, "status", &sn.Status)
		field(sub, "uptime_s", &sn.UptimeS)
		field(sub, "firmware", &sn.Firmware)
		s.Sensor = sn
	}
	var list []map[string]json.RawMessage
	if field(m, "containers", &list) {
		for _, cm := range list {
			var c Container
			field(cm, "name", &c.Name)
			if c.Name == "" {
				continue
			}
			field(cm, "image", &c.Image)
			field(cm, "state", &c.State)
			field(cm, "status", &c.Status)
			field(cm, "started", &c.Started)
			field(cm, "version", &c.Version)
			s.Containers = append(s.Containers, c)
		}
	}
	return s, nil
}

// field decodes m[key] into dst, leaving dst alone when the key is missing,
// null or of the wrong type. Reports whether it was set.
func field(m map[string]json.RawMessage, key string, dst any) bool {
	raw, ok := m[key]
	if !ok || len(raw) == 0 || string(raw) == "null" {
		return false
	}
	// Decode into a fresh value first: a failed decode can still leave a
	// half-set pointer behind in dst.
	v := reflect.New(reflect.TypeOf(dst).Elem())
	if json.Unmarshal(raw, v.Interface()) != nil {
		return false
	}
	reflect.ValueOf(dst).Elem().Set(v.Elem())
	return true
}

// Peer is the Pi as the VPS end of the tunnel sees it.
type Peer struct {
	Handshake int64 `json:"handshake"` // unix seconds, 0 = never
	RX        int64 `json:"rx"`
	TX        int64 `json:"tx"`
}

// ParseWG finds the Pi in `wg show <tunnel> dump`: the first line is the interface,
// each further line a peer (public key, preshared key, endpoint, allowed IPs,
// latest handshake, received, sent, keepalive), tab-separated. The Pi is the peer
// whose allowed IPs cover its address, or else the only peer there is.
func ParseWG(dump string) (Peer, bool) {
	ip := net.ParseIP(piAddr())
	var peers []Peer
	var match *Peer
	for i, line := range strings.Split(strings.TrimSpace(dump), "\n") {
		f := strings.Split(line, "\t")
		if i == 0 || len(f) < 8 {
			continue
		}
		p := Peer{}
		p.Handshake, _ = strconv.ParseInt(f[4], 10, 64)
		p.RX, _ = strconv.ParseInt(f[5], 10, 64)
		p.TX, _ = strconv.ParseInt(f[6], 10, 64)
		peers = append(peers, p)
		for _, cidr := range strings.Split(f[3], ",") {
			if _, n, err := net.ParseCIDR(strings.TrimSpace(cidr)); err == nil && n.Contains(ip) && match == nil {
				m := p
				match = &m
			}
		}
	}
	if match != nil {
		return *match, true
	}
	if len(peers) == 1 {
		return peers[0], true
	}
	return Peer{}, false
}

// Tunnel states, as the page reads them.
const (
	NotSetUp = "not-set-up" // no tunnel on this server, or no Pi on it
	Waiting  = "waiting"    // set up, but the Pi has never answered
	Up       = "up"         // the last reading came through
	Down     = "down"       // it answered before, but not on the last try
)

// Reading is what /api/pi serves.
type Reading struct {
	Tunnel  string  `json:"tunnel"`
	Now     int64   `json:"now"`
	Checked int64   `json:"checked,omitempty"`
	LastOK  int64   `json:"lastOK,omitempty"`
	Peer    *Peer   `json:"peer,omitempty"`
	Problem string  `json:"problem,omitempty"` // one plain line, only when the Pi did not answer
	Pi      *Status `json:"pi,omitempty"`      // the last good reading, kept while the Pi is away
}

var (
	mu   sync.Mutex
	last = Reading{Tunnel: NotSetUp}
)

// Latest is the cached reading.
func Latest() Reading {
	mu.Lock()
	r := last
	mu.Unlock()
	r.Now = time.Now().Unix()
	return r
}

// Run polls forever: once at start, then every 30 seconds.
func Run() {
	for {
		poll()
		time.Sleep(pollEvery)
	}
}

func poll() {
	now := time.Now().Unix()
	peer, wgUp := wgReader()
	var st *Status
	problem := ""
	if wgUp {
		var err error
		st, err = piReader()
		if err != nil {
			problem = describe(err)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	prev := last.Tunnel
	r := Reading{Checked: now, LastOK: last.LastOK, Pi: last.Pi}
	if wgUp {
		r.Peer = &peer
	}
	switch {
	case !wgUp:
		r.Tunnel = NotSetUp
	case st != nil:
		noteSensor(st.Sensor, now)
		r.Tunnel, r.LastOK, r.Pi = Up, now, st
	case r.LastOK == 0 && peer.Handshake == 0:
		// Never heard from: nothing has gone wrong yet, it just isn't there.
		r.Tunnel = Waiting
	default:
		r.Tunnel, r.Problem = Down, problem
	}
	last = r
	if r.Tunnel != prev {
		log.Printf("pi: tunnel %s -> %s %s", prev, r.Tunnel, problem)
	}
}

// The two readers, swappable so tests can stand in for wg and ssh.
var wgReader, piReader = readWG, readPi

// hubKey is the ssh key for the Pi: the one systemd hands the service (LoadCredential=hub-key, so the
// file itself stays root's), else the file HUB_KEY names.
func hubKey() string {
	if d := os.Getenv("CREDENTIALS_DIRECTORY"); d != "" {
		if p := filepath.Join(d, "hub-key"); readable(p) {
			return p
		}
	}
	return site.Env("HUB_KEY", "/root/.ssh/hub_status")
}

func readable(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	f.Close()
	return true
}

// sshPi is one ssh to the Pi, which runs its forced command with command as the argument. The Pi's
// identity is remembered in the data folder: the service's account has no home folder.
func sshPi(ctx context.Context, command string, opts ...string) *exec.Cmd {
	args := []string{"-i", hubKey(), "-o", "BatchMode=yes", "-o", "ConnectTimeout=5",
		"-o", "StrictHostKeyChecking=accept-new", "-o", "UserKnownHostsFile=" + site.Data("hub-known-hosts")}
	args = append(append(args, opts...), piUser+"@"+piAddr())
	if command != "" {
		args = append(args, command)
	}
	return exec.CommandContext(ctx, "ssh", args...)
}

// TunnelReading is readWG's answer as the root helper hands it over. What wg prints holds the
// tunnel's keys; they go no further than the helper.
type TunnelReading struct {
	Peer Peer `json:"peer"`
	Up   bool `json:"up"`
}

// ReadTunnel is the helper's side of readWG.
func ReadTunnel() TunnelReading {
	p, up := showWG()
	return TunnelReading{p, up}
}

var seenPeer Peer // the last peer entry the helper gave; only poll's goroutine uses it

// readWG reports the Pi's peer entry, and whether the tunnel is set up at all
// (the tunnel exists and has the Pi on it).
func readWG() (Peer, bool) {
	if !rootjobs.On() {
		return showWG()
	}
	var r TunnelReading
	if err := rootjobs.Call("tunnel", "", sshTimeout+2*time.Second, &r); err != nil {
		// Not knowing is no reason to call the tunnel gone: the ssh that follows finds out.
		log.Printf("pi: tunnel not read: %v", err)
		return seenPeer, true
	}
	seenPeer = r.Peer
	return r.Peer, r.Up
}

func showWG() (Peer, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), sshTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "wg", "show", tunnel, "dump").Output()
	if err != nil {
		return Peer{}, false
	}
	return ParseWG(string(out))
}

var errTimeout = errors.New("timeout")

func readPi() (*Status, error) {
	ctx, cancel := context.WithTimeout(context.Background(), sshTimeout)
	defer cancel()
	cmd := sshPi(ctx, "")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &limited{&stdout, maxReply}, &limited{&stderr, 4 << 10}
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, errTimeout
	}
	if err != nil {
		return nil, fmt.Errorf("%v: %s", err, strings.TrimSpace(stderr.String()))
	}
	return Parse(stdout.Bytes())
}

// describe turns a failed read into one plain line for the page; the detail
// goes to the log.
func describe(err error) string {
	log.Printf("pi: read failed: %v", err)
	msg := err.Error()
	switch {
	case errors.Is(err, errTimeout):
		return "No answer from the Pi within 5 seconds."
	case strings.Contains(msg, "Permission denied"):
		return "The Pi turned the status key away."
	case strings.Contains(msg, "not a JSON object"):
		return "The Pi answered, but not with a status reading."
	case strings.Contains(msg, "No route") || strings.Contains(msg, "Connection refused") || strings.Contains(msg, "timed out"):
		return "The Pi can't be reached over the tunnel."
	}
	return "The Pi's status could not be read."
}

// limited is a writer that keeps the first n bytes and drops the rest.
type limited struct {
	b *bytes.Buffer
	n int
}

func (l *limited) Write(p []byte) (int, error) {
	if room := l.n - l.b.Len(); room > 0 {
		l.b.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

// Handle serves the cached reading.
func Handle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(Latest())
}
