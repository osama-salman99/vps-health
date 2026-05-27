package metrics

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
)

type CPUSample struct {
	Total uint64
	Idle  uint64
}

type CPUReading struct {
	Overall CPUSample
	Cores   []CPUSample
}

func ReadCPU() (CPUReading, error) {
	f, err := os.Open("/proc/stat")
	if err != nil {
		return CPUReading{}, err
	}
	defer f.Close()

	var r CPUReading
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "cpu") {
			break
		}
		s, err := parseCPULine(line)
		if err != nil {
			continue
		}
		if line[:4] == "cpu " {
			r.Overall = s
		} else {
			r.Cores = append(r.Cores, s)
		}
	}
	return r, scanner.Err()
}

func parseCPULine(line string) (CPUSample, error) {
	fields := strings.Fields(line)
	if len(fields) < 5 {
		return CPUSample{}, fmt.Errorf("short cpu line")
	}
	var vals [10]uint64
	for i := 1; i < len(fields) && i <= 10; i++ {
		v, _ := strconv.ParseUint(fields[i], 10, 64)
		vals[i-1] = v
	}
	// idle = idle + iowait (index 3 and 4)
	idle := vals[3] + vals[4]
	total := vals[0] + vals[1] + vals[2] + vals[3] + vals[4] + vals[5] + vals[6] + vals[7]
	return CPUSample{Total: total, Idle: idle}, nil
}

func CPUPercent(prev, curr CPUSample) float64 {
	td := float64(curr.Total - prev.Total)
	if td <= 0 {
		return 0
	}
	id := float64(curr.Idle - prev.Idle)
	pct := 100 * (1 - id/td)
	if pct < 0 {
		return 0
	}
	if pct > 100 {
		return 100
	}
	return pct
}
