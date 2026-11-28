package pi

import (
	"os"
	"path/filepath"
	"testing"
)

// fresh resets the sensor note as a restart would, keeping the file.
func freshSensor() { off, offLoaded, sawOnline = nil, false, false }

func useSensorFile(t *testing.T) string {
	old := sensorFile
	sensorFile = filepath.Join(t.TempDir(), "pi-sensor-off.json")
	freshSensor()
	t.Cleanup(func() { sensorFile = old; freshSensor() })
	return sensorFile
}

func TestSensorOfflineSinceIsTheMomentItDropped(t *testing.T) {
	f := useSensorFile(t)
	on := &Sensor{Status: "online"}
	noteSensor(on, 100)
	if on.OfflineSince != 0 {
		t.Fatalf("online sensor got a since: %+v", on)
	}
	gone := &Sensor{Status: "offline"}
	noteSensor(gone, 200)
	if gone.OfflineSince != 200 || gone.OfflineUnsure {
		t.Fatalf("want since 200, sure: %+v", gone)
	}
	// Later readings keep the first moment.
	later := &Sensor{Status: "offline"}
	noteSensor(later, 5000)
	if later.OfflineSince != 200 {
		t.Fatalf("since moved: %+v", later)
	}
	// A restart reads it back from the file.
	freshSensor()
	again := &Sensor{Status: "offline"}
	noteSensor(again, 9000)
	if again.OfflineSince != 200 || again.OfflineUnsure {
		t.Fatalf("restart lost the note: %+v", again)
	}
	// Back online clears the note, on disk too.
	noteSensor(&Sensor{Status: "online"}, 9100)
	if _, err := os.Stat(f); !os.IsNotExist(err) {
		t.Fatalf("note left behind: %v", err)
	}
	back := &Sensor{Status: "offline"}
	noteSensor(back, 9200)
	if back.OfflineSince != 9200 {
		t.Fatalf("new drop kept the old moment: %+v", back)
	}
}

func TestSensorAlreadyOfflineAtStartIsUnsure(t *testing.T) {
	useSensorFile(t)
	sn := &Sensor{Status: "offline"}
	noteSensor(sn, 300)
	if sn.OfflineSince != 300 || !sn.OfflineUnsure {
		t.Fatalf("want since 300, unsure: %+v", sn)
	}
	// A reading without the sensor keeps the note.
	noteSensor(nil, 400)
	noteSensor(&Sensor{}, 500)
	sn2 := &Sensor{Status: "offline"}
	noteSensor(sn2, 600)
	if sn2.OfflineSince != 300 {
		t.Fatalf("note lost on a reading without the sensor: %+v", sn2)
	}
}

func TestPollStampsAnOfflineSensor(t *testing.T) {
	useSensorFile(t)
	defer func(w func() (Peer, bool), p func() (*Status, error), l Reading) { wgReader, piReader, last = w, p, l }(wgReader, piReader, last)
	wgReader = func() (Peer, bool) { return Peer{Handshake: 1}, true }
	piReader = func() (*Status, error) { return &Status{Sensor: &Sensor{Status: "offline"}}, nil }
	poll()
	if sn := Latest().Pi.Sensor; sn.OfflineSince == 0 || !sn.OfflineUnsure {
		t.Fatalf("poll left the sensor unstamped: %+v", sn)
	}
}
