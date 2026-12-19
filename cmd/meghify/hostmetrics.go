package main

import "time"

// hostSample is one instantaneous reading of the machine the panel runs on.
//
// CPU percent and the network counters are deltas: the first sample of a
// process lifetime has no predecessor, so its CPU share reads zero.
type hostSample struct {
	CPUPercent float64

	MemUsed   int64
	MemTotal  int64
	DiskUsed  int64
	DiskTotal int64

	// NetRx and NetTx are cumulative byte counters across non-loopback
	// interfaces; per-second rates are derived from consecutive samples.
	NetRx int64
	NetTx int64

	// Load averages over 1, 5, and 15 minutes from /proc/loadavg.
	Load1  float64
	Load5  float64
	Load15 float64

	OS       string
	Kernel   string
	Arch     string
	CPUs     int
	BootTime time.Time
}
