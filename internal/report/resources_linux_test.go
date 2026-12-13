package report

import "testing"

func TestCPUAndMemory(t *testing.T) {
	var s sampler
	var r Runtime
	s.cpu("cpu 10 0 20 50 0 0 0 0 5", &r)
	if r.CPUPercent != nil {
		t.Fatal("inferred CPU from one sample")
	}
	s.cpu("cpu 15 0 20 65 0 0 0 0 6", &r)
	memory("MemTotal: 100 kB\nMemAvailable: 40 kB", &r)
	if *r.CPUPercent != 25 || *r.MemoryTotal != 102400 || *r.MemoryUsed != 61440 {
		t.Fatal(r)
	}
}
