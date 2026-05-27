package collector

import (
	"sync/atomic"
	"time"

	"github.com/osama-salman99/vps-health/metrics"
)

type CPUMetric struct {
	Overall float64   `json:"overall"`
	Cores   []float64 `json:"cores"`
}

type MemMetric struct {
	TotalMB     float64 `json:"total_mb"`
	UsedMB      float64 `json:"used_mb"`
	CachedMB    float64 `json:"cached_mb"`
	BuffersMB   float64 `json:"buffers_mb"`
	FreeMB      float64 `json:"free_mb"`
	SwapTotalMB float64 `json:"swap_total_mb"`
	SwapUsedMB  float64 `json:"swap_used_mb"`
}

type Snapshot struct {
	Timestamp int64                `json:"ts"`
	CPU       CPUMetric            `json:"cpu"`
	Mem       MemMetric            `json:"mem"`
	Disks     []metrics.DiskMetric `json:"disks"`
	Nets      []metrics.NetMetric  `json:"nets"`
}

var latest atomic.Value

func Latest() (Snapshot, bool) {
	v := latest.Load()
	if v == nil {
		return Snapshot{}, false
	}
	return v.(Snapshot), true
}

func Run() {
	// prime samples before first diff
	prevCPU, _ := metrics.ReadCPU()
	prevDisk, _ := metrics.ReadDiskSamples()
	prevNet, _ := metrics.ReadNetSamples()
	prevTime := time.Now()

	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	for range ticker.C {
		now := time.Now()
		elapsed := now.Sub(prevTime).Seconds()

		currCPU, _ := metrics.ReadCPU()
		mem, _ := metrics.ReadMemory()
		currDisk, _ := metrics.ReadDiskSamples()
		currNet, _ := metrics.ReadNetSamples()

		// CPU
		overall := metrics.CPUPercent(prevCPU.Overall, currCPU.Overall)
		cores := make([]float64, len(currCPU.Cores))
		for i, c := range currCPU.Cores {
			if i < len(prevCPU.Cores) {
				cores[i] = metrics.CPUPercent(prevCPU.Cores[i], c)
			}
		}

		snap := Snapshot{
			Timestamp: now.Unix(),
			CPU: CPUMetric{
				Overall: overall,
				Cores:   cores,
			},
			Mem: MemMetric{
				TotalMB:     mem.TotalMB,
				UsedMB:      mem.UsedMB,
				CachedMB:    mem.CachedMB,
				BuffersMB:   mem.BuffersMB,
				FreeMB:      mem.FreeMB,
				SwapTotalMB: mem.SwapTotalMB,
				SwapUsedMB:  mem.SwapUsedMB,
			},
			Disks: metrics.DiskMetrics(prevDisk, currDisk, elapsed),
			Nets:  metrics.NetMetrics(prevNet, currNet, elapsed),
		}

		latest.Store(snap)

		prevCPU = currCPU
		prevDisk = currDisk
		prevNet = currNet
		prevTime = now
	}
}
