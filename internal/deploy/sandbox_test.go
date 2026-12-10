package deploy

import (
	"context"
	"testing"
	"time"
)

func TestSandboxIdleExpired(t *testing.T) {
	now := time.Date(2026, 10, 21, 12, 0, 0, 0, time.UTC)
	if sandboxIdleExpired(time.Time{}, now, 15*time.Minute) {
		t.Fatal("an unused sandbox timestamp must not expire")
	}
	if sandboxIdleExpired(now.Add(-14*time.Minute), now, 15*time.Minute) {
		t.Fatal("a recent build must keep the sandbox alive")
	}
	if !sandboxIdleExpired(now.Add(-15*time.Minute), now, 15*time.Minute) {
		t.Fatal("a sandbox at the idle boundary should stop")
	}
}

// Auto limits are sized for small VPSes first: a 2-core node gives builds
// ONE core (not two), a 4-core/8GB node gets 2 cores and 4 GB, and caps
// clamp at 4 cores / 8 GB. Explicit values always win.
func TestResolveSandboxLimits(t *testing.T) {
	const giB = int64(1) << 30
	cases := []struct {
		name       string
		ncpu       int
		memTotal   int64
		cpuLimit   float64
		memLimit   int64
		wantCPU    float64
		wantMemory int64
	}{
		{"2-core 4GB small vps", 2, 4 * giB, 0, 0, 1, 2 * giB},
		{"4-core 8GB", 4, 8 * giB, 0, 0, 2, 4 * giB},
		{"8-core 16GB", 8, 16 * giB, 0, 0, 4, 8 * giB},
		{"16-core 64GB clamps", 16, 64 * giB, 0, 0, 4, 8 * giB},
		{"1-core tiny", 1, 2 * giB, 0, 0, 1, 1 * giB},
		{"explicit wins", 4, 8 * giB, 1.5, 3 * giB, 1.5, 3 * giB},
	}
	for _, tc := range cases {
		cpu, memory := resolveSandboxLimits(tc.ncpu, tc.memTotal, tc.cpuLimit, tc.memLimit)
		if cpu != tc.wantCPU || memory != tc.wantMemory {
			t.Fatalf("%s: got (%v, %d), want (%v, %d)", tc.name, cpu, memory, tc.wantCPU, tc.wantMemory)
		}
	}
}

// The cache ceiling auto-scales with node RAM instead of a flat 8 GB.
func TestAutoCacheKeepBytes(t *testing.T) {
	const giB = int64(1) << 30
	cases := []struct {
		memTotal int64
		want     int64
	}{
		{2 * giB, 2 * giB},
		{4 * giB, 2 * giB},
		{8 * giB, 4 * giB},
		{12 * giB, 6 * giB},
		{16 * giB, 6 * giB},
		{32 * giB, 8 * giB},
	}
	for _, tc := range cases {
		if got := autoCacheKeepBytes(tc.memTotal); got != tc.want {
			t.Fatalf("autoCacheKeepBytes(%d GiB) = %d, want %d", tc.memTotal/giB, got, tc.want)
		}
	}
}

func TestStopIdleSandboxesDisabled(t *testing.T) {
	p := &Pipeline{}
	stopped, err := p.StopIdleSandboxes(context.Background(), 0)
	if err != nil || stopped != 0 {
		t.Fatalf("disabled sweep = (%d, %v), want (0, nil)", stopped, err)
	}
}
