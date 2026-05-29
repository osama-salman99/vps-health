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
	Timestamp int64                    `json:"ts"`
	CPU       CPUMetric                `json:"cpu"`
	Mem       MemMetric                `json:"mem"`
	Disks     []metrics.DiskCapacity   `json:"disks"`
	Nets      []metrics.NetMetric      `json:"nets"`
	Services  []metrics.ServiceStatus  `json:"services"`
}

var latest atomic.Value
var latestServices atomic.Value

func Latest() (Snapshot, bool) {
	v := latest.Load()
	if v == nil {
		return Snapshot{}, false
	}
	return v.(Snapshot), true
}

func runServices() {
	update := func() {
		latestServices.Store(metrics.ReadServiceStatuses())
	}
	update()
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		update()
	}
}

func Run() {
	go runServices()

	prevCPU, _ := metrics.ReadCPU()
	prevNet, _ := metrics.ReadNetSamples()
	prevTime := time.Now()

	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	for range ticker.C {
		now := time.Now()
		elapsed := now.Sub(prevTime).Seconds()

		currCPU, _ := metrics.ReadCPU()
		mem, _ := metrics.ReadMemory()
		disks, _ := metrics.ReadDiskCapacity()
		currNet, _ := metrics.ReadNetSamples()

		overall := metrics.CPUPercent(prevCPU.Overall, currCPU.Overall)
		cores := make([]float64, len(currCPU.Cores))
		for i, c := range currCPU.Cores {
			if i < len(prevCPU.Cores) {
				cores[i] = metrics.CPUPercent(prevCPU.Cores[i], c)
			}
		}

		var services []metrics.ServiceStatus
		if v := latestServices.Load(); v != nil {
			services = v.([]metrics.ServiceStatus)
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
			Disks:    disks,
			Nets:     metrics.NetMetrics(prevNet, currNet, elapsed),
			Services: services,
		}

		latest.Store(snap)

		prevCPU = currCPU
		prevNet = currNet
		prevTime = now
	}
}
