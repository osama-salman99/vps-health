package pi

import (
	"encoding/json"
	"log"
	"os"

	"github.com/osama-salman99/vps-health/site"
)

// sensorFile keeps when Health first saw the presence sensor offline, so a restart
// does not make a sensor that has been unplugged for a week look as if it just dropped out.
var sensorFile = site.Data("pi-sensor-off.json")

type sensorOff struct {
	Since  int64 `json:"since"`
	Unsure bool  `json:"unsure,omitempty"` // it was already offline when Health first looked
}

var (
	off       *sensorOff // nil while the sensor is online (or never seen)
	offLoaded bool
	sawOnline bool // seen online since Health started, so a change to offline is a real moment
)

// noteSensor stamps a fresh reading's sensor with when it went offline, and keeps the
// note on disk while it stays offline. Called from poll with mu held.
func noteSensor(sn *Sensor, now int64) {
	if !offLoaded {
		offLoaded = true
		off = loadSensorOff()
	}
	if sn == nil || sn.Status == "" {
		return // the hub said nothing about it: keep the note as it is
	}
	if sn.Status == "online" {
		sawOnline = true
		if off != nil {
			off = nil
			saveSensorOff(nil)
		}
		return
	}
	if off == nil {
		off = &sensorOff{Since: now, Unsure: !sawOnline}
		saveSensorOff(off)
	}
	sn.OfflineSince, sn.OfflineUnsure = off.Since, off.Unsure
}

func loadSensorOff() *sensorOff {
	b, err := os.ReadFile(sensorFile)
	if err != nil {
		return nil
	}
	var o sensorOff
	if json.Unmarshal(b, &o) != nil || o.Since <= 0 {
		return nil
	}
	return &o
}

// saveSensorOff writes the note (a temporary file, then a rename), or removes it when nil.
func saveSensorOff(o *sensorOff) {
	if o == nil {
		if err := os.Remove(sensorFile); err != nil && !os.IsNotExist(err) {
			log.Printf("pi: clearing the sensor note: %v", err)
		}
		return
	}
	b, _ := json.Marshal(o)
	tmp := sensorFile + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		log.Printf("pi: saving the sensor note: %v", err)
		return
	}
	if err := os.Rename(tmp, sensorFile); err != nil {
		log.Printf("pi: saving the sensor note: %v", err)
	}
}
