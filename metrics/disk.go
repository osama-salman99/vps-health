package metrics

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

type DiskSample struct {
	Device        string
	SectorsRead   uint64
	SectorsWritten uint64
}

type DiskMetric struct {
	Device   string  `json:"device"`
	Mount    string  `json:"mount"`
	ReadMBs  float64 `json:"read_mbs"`
	WriteMBs float64 `json:"write_mbs"`
	UsedPct  float64 `json:"used_pct"`
}

// mountedDevices returns a map of base device name → mount point
// e.g. "sda1" → "/"
func mountedDevices() map[string]string {
	result := make(map[string]string)
	f, err := os.Open("/proc/mounts")
	if err != nil {
		return result
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		dev := fields[0]
		mount := fields[1]
		if !strings.HasPrefix(dev, "/dev/") {
			continue
		}
		base := filepath.Base(dev)
		// prefer shorter mounts (avoid duplicate devices with sub-mounts)
		if _, exists := result[base]; !exists {
			result[base] = mount
		}
	}
	return result
}

func ReadDiskSamples() ([]DiskSample, error) {
	mounted := mountedDevices()

	f, err := os.Open("/proc/diskstats")
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var samples []DiskSample
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 10 {
			continue
		}
		name := fields[2]
		if _, ok := mounted[name]; !ok {
			continue
		}
		sectorsRead, _ := strconv.ParseUint(fields[5], 10, 64)
		sectorsWritten, _ := strconv.ParseUint(fields[9], 10, 64)
		samples = append(samples, DiskSample{
			Device:         name,
			SectorsRead:    sectorsRead,
			SectorsWritten: sectorsWritten,
		})
	}
	return samples, scanner.Err()
}

func DiskMetrics(prev, curr []DiskSample, elapsed float64) []DiskMetric {
	mounted := mountedDevices()

	prevMap := make(map[string]DiskSample)
	for _, s := range prev {
		prevMap[s.Device] = s
	}

	var metrics []DiskMetric
	for _, c := range curr {
		p, ok := prevMap[c.Device]
		if !ok {
			continue
		}
		mount := mounted[c.Device]
		readMBs := float64(c.SectorsRead-p.SectorsRead) * 512 / 1024 / 1024 / elapsed
		writeMBs := float64(c.SectorsWritten-p.SectorsWritten) * 512 / 1024 / 1024 / elapsed
		if readMBs < 0 {
			readMBs = 0
		}
		if writeMBs < 0 {
			writeMBs = 0
		}
		usedPct := diskUsedPct(mount)
		metrics = append(metrics, DiskMetric{
			Device:   c.Device,
			Mount:    mount,
			ReadMBs:  readMBs,
			WriteMBs: writeMBs,
			UsedPct:  usedPct,
		})
	}
	return metrics
}

func diskUsedPct(mount string) float64 {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(mount, &stat); err != nil {
		return 0
	}
	if stat.Blocks == 0 {
		return 0
	}
	return 100 * float64(stat.Blocks-stat.Bfree) / float64(stat.Blocks)
}
