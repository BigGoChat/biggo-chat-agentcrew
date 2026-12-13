package report

import (
	"fmt"
	"os"
	"strings"
)

// The first sample is only a baseline. Guest time is already included in
// user and nice. Do not count it a second time.
type sampler struct{ total, idle uint64 }

func (s *sampler) sample(r *Runtime) {
	stat, _ := os.ReadFile("/proc/stat")
	s.cpu(string(stat), r)
	mem, _ := os.ReadFile("/proc/meminfo")
	memory(string(mem), r)
}

func (s *sampler) cpu(stat string, r *Runtime) {
	var user, nice, system, idle, wait, irq, soft, steal uint64
	if n, _ := fmt.Sscanf(stat, "cpu %d %d %d %d %d %d %d %d", &user, &nice, &system, &idle, &wait, &irq, &soft, &steal); n != 8 {
		return
	}
	total := user + nice + system + idle + wait + irq + soft + steal
	idle += wait
	if s.total != 0 && total > s.total && idle >= s.idle && idle-s.idle <= total-s.total {
		used := 100 * float64((total-s.total)-(idle-s.idle)) / float64(total-s.total)
		r.CPUPercent = &used
	}
	s.total, s.idle = total, idle
}

func memory(mem string, r *Runtime) {
	var available *int64
	for line := range strings.Lines(mem) {
		var key, unit string
		var kib int64
		if n, _ := fmt.Sscan(line, &key, &kib, &unit); n != 3 || unit != "kB" || kib < 0 || kib > (1<<53-1)/1024 {
			continue
		}
		switch key {
		case "MemTotal:":
			r.MemoryTotal = measured(kib * 1024)
		case "MemAvailable:":
			available = measured(kib * 1024)
		}
	}
	if available != nil && r.MemoryTotal != nil {
		r.MemoryUsed = measured(*r.MemoryTotal - *available)
	}
}
