package pi

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// The tests talk to a made-up hub on a made-up tunnel.
func init() { os.Setenv("HUB_ADDR", "10.99.0.2") }

// The example from the contract the Pi side was built to.
const contractReply = `{
  "host": "hub",
  "time": 1761345600,
  "uptime_s": 86400,
  "load": [0.12, 0.10, 0.08],
  "cpus": 4,
  "cpu_temp_c": 45.0,
  "throttled": "0x0",
  "mem": {"total_mb": 8000, "available_mb": 7100},
  "disk": {"total_gb": 64.0, "used_gb": 8.0},
  "os": "Debian GNU/Linux 12 (bookworm)",
  "kernel": "6.6.31-v8",
  "model": "Raspberry Pi 4 Model B Rev 1.4",
  "containers": [
    {"name": "zigbee2mqtt", "image": "koenkk/zigbee2mqtt:2.6.2", "state": "running",
     "status": "Up 3 days", "started": "2026-10-21T10:00:00Z", "version": "2.6.2"}
  ],
  "zigbee": {"bridge": "online", "devices": 5},
  "sensor": {"status": "online", "uptime_s": 123456, "firmware": "1.0.0"},
  "tunnel": {"latest_handshake": 1761345590, "rx_bytes": 123, "tx_bytes": 456}
}`

func TestParseContractExample(t *testing.T) {
	s, err := Parse([]byte(contractReply))
	if err != nil {
		t.Fatal(err)
	}
	if s.Host != "hub" || *s.UptimeS != 86400 || *s.CPUs != 4 || *s.CPUTempC != 45 {
		t.Fatalf("basics wrong: %+v", s)
	}
	if !reflect.DeepEqual(s.Load, []float64{0.12, 0.10, 0.08}) {
		t.Fatalf("load %v", s.Load)
	}
	if *s.Mem.TotalMB != 8000 || *s.Mem.AvailableMB != 7100 || *s.Disk.UsedGB != 8 {
		t.Fatalf("mem/disk wrong: %+v %+v", s.Mem, s.Disk)
	}
	if s.Model != "Raspberry Pi 4 Model B Rev 1.4" || s.OS == "" || s.Kernel == "" {
		t.Fatalf("facts wrong: %+v", s)
	}
	if len(s.Containers) != 1 || s.Containers[0].Version != "2.6.2" || s.Containers[0].State != "running" {
		t.Fatalf("containers %+v", s.Containers)
	}
	if s.Zigbee.Bridge != "online" || *s.Zigbee.Devices != 5 {
		t.Fatalf("zigbee %+v", s.Zigbee)
	}
	if s.Sensor == nil || s.Sensor.Status != "online" || *s.Sensor.UptimeS != 123456 || s.Sensor.Firmware != "1.0.0" {
		t.Fatalf("sensor %+v", s.Sensor)
	}
	if len(s.Throttle.Now) != 0 || len(s.Throttle.Past) != 0 {
		t.Fatalf("0x0 should be no throttling, got %+v", s.Throttle)
	}
}

// Every field is optional: nulls, missing keys and a field of the wrong type
// must each drop only themselves.
func TestParseToleratesMissingNullAndWrongTypes(t *testing.T) {
	s, err := Parse([]byte(`{"host":"hub","cpu_temp_c":null,"throttled":null,"zigbee":null,
		"cpus":"four","load":[1.5],"mem":{"total_mb":4096},"containers":[{"image":"no-name"},{"name":"mosquitto","state":"exited"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if s.CPUTempC != nil || s.Throttle != nil || s.Zigbee != nil || s.CPUs != nil || s.Disk != nil {
		t.Fatalf("absent fields should stay unset: %+v", s)
	}
	if s.Mem.AvailableMB != nil || *s.Mem.TotalMB != 4096 {
		t.Fatalf("mem %+v", s.Mem)
	}
	if len(s.Containers) != 1 || s.Containers[0].Name != "mosquitto" {
		t.Fatalf("a container without a name is skipped: %+v", s.Containers)
	}
	if _, err := Parse([]byte("Permission denied (publickey).")); err == nil {
		t.Fatal("non-JSON must be an error")
	}
}

func TestThrottledFlags(t *testing.T) {
	s, _ := Parse([]byte(`{"throttled":"0x50005"}`))
	if !reflect.DeepEqual(s.Throttle.Now, []string{"under-voltage", "throttled"}) ||
		!reflect.DeepEqual(s.Throttle.Past, []string{"under-voltage", "throttled"}) {
		t.Fatalf("0x50005: %+v", s.Throttle)
	}
	s, _ = Parse([]byte(`{"throttled":"0x80000"}`))
	if len(s.Throttle.Now) != 0 || !reflect.DeepEqual(s.Throttle.Past, []string{"temperature limit"}) {
		t.Fatalf("0x80000: %+v", s.Throttle)
	}
	s, _ = Parse([]byte(`{"throttled":"garbage"}`))
	if s.Throttle != nil || s.Throttled != nil {
		t.Fatal("unreadable flags are dropped")
	}
}

func TestParseWG(t *testing.T) {
	dump := "PRIVKEY\tPUBKEY\t51820\toff\n" +
		"OTHERPEER\t(none)\t(none)\t10.99.0.5/32\t0\t0\t0\toff\n" +
		"PIPEER\t(none)\t203.0.113.7:40211\t10.99.0.2/32\t1761345590\t123\t456\t25\n"
	p, ok := ParseWG(dump)
	if !ok || p.Handshake != 1761345590 || p.RX != 123 || p.TX != 456 {
		t.Fatalf("got %+v %v", p, ok)
	}
	// One peer that never shook hands: found, handshake 0.
	p, ok = ParseWG("PRIVKEY\tPUBKEY\t51820\toff\nPIPEER\t(none)\t(none)\t10.99.0.0/24\t0\t0\t0\t25\n")
	if !ok || p.Handshake != 0 {
		t.Fatalf("single peer: %+v %v", p, ok)
	}
	// wg0 up with no peer at all: the Pi is not on it yet.
	if _, ok := ParseWG("PRIVKEY\tPUBKEY\t51820\toff\n"); ok {
		t.Fatal("no peers must not count as set up")
	}
}

func TestTunnelStates(t *testing.T) {
	defer func(w func() (Peer, bool), p func() (*Status, error)) { wgReader, piReader = w, p }(wgReader, piReader)
	useSensorFile(t)
	last = Reading{Tunnel: NotSetUp}
	good, _ := Parse([]byte(contractReply))
	fail := func() (*Status, error) { return nil, errTimeout }

	wgReader = func() (Peer, bool) { return Peer{}, false }
	piReader = func() (*Status, error) { t.Fatal("no ssh while there is no tunnel"); return nil, nil }
	poll()
	if r := Latest(); r.Tunnel != NotSetUp || r.Problem != "" {
		t.Fatalf("no wg0: %+v", r)
	}

	wgReader = func() (Peer, bool) { return Peer{}, true }
	piReader = fail
	poll()
	if r := Latest(); r.Tunnel != Waiting || r.Problem != "" {
		t.Fatalf("never seen: %+v", r)
	}

	wgReader = func() (Peer, bool) { return Peer{Handshake: 1761345590}, true }
	piReader = func() (*Status, error) { return good, nil }
	poll()
	r := Latest()
	if r.Tunnel != Up || r.Pi != good || r.LastOK == 0 {
		t.Fatalf("answered: %+v", r)
	}

	piReader = func() (*Status, error) { return nil, errors.New("exit status 255: Permission denied (publickey).") }
	poll()
	r2 := Latest()
	if r2.Tunnel != Down || r2.Pi != good || r2.LastOK != r.LastOK || r2.Problem != "The Pi turned the status key away." {
		t.Fatalf("gone away should keep the last reading: %+v", r2)
	}
}

// A helper that does not answer leaves the last peer entry standing: the ssh that follows says whether
// the Pi is there. And the key systemd hands the service wins over the file in HUB_KEY.
func TestThePiWithoutRoot(t *testing.T) {
	t.Setenv("HEALTH_HELPER", filepath.Join(t.TempDir(), "nobody.sock"))
	old := seenPeer
	defer func() { seenPeer = old }()
	seenPeer = Peer{Handshake: 7}
	if p, up := readWG(); !up || p.Handshake != 7 {
		t.Errorf("no helper: %+v %v", p, up)
	}

	dir := t.TempDir()
	t.Setenv("HUB_KEY", "/some/key")
	t.Setenv("CREDENTIALS_DIRECTORY", dir)
	if k := hubKey(); k != "/some/key" {
		t.Errorf("no credential: %s", k)
	}
	if err := os.WriteFile(filepath.Join(dir, "hub-key"), []byte("x"), 0o400); err != nil {
		t.Fatal(err)
	}
	if k := hubKey(); k != filepath.Join(dir, "hub-key") {
		t.Errorf("with a credential: %s", k)
	}
	t.Setenv("HUB_ADDR", "10.0.0.2")
	if got := sshPi(t.Context(), "live").Args; got[len(got)-1] != "live" || got[len(got)-2] != piUser+"@10.0.0.2" {
		t.Errorf("ssh arguments: %v", got)
	}
}
