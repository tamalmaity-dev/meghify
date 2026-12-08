package resourceguard

import (
	"testing"
	"time"

	"github.com/tamalmaity-dev/meghify/internal/db"
	"github.com/tamalmaity-dev/meghify/internal/docker"
)

// observeMinutes feeds one sample per minute (the guard samples far more
// often in production; minute steps keep the arithmetic readable).
func observeMinutes(w *sustainedWindow, start time.Time, values []float64) windowVerdict {
	var verdict windowVerdict
	for i, value := range values {
		verdict = w.observe(start.Add(time.Duration(i)*time.Minute), value, 40, 10*time.Minute)
	}
	return verdict
}

func TestSustainedWindowFiresAfterDurationAndResets(t *testing.T) {
	start := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	var w sustainedWindow

	var v windowVerdict
	for minute := 0; minute <= 10; minute++ {
		v = w.observe(start.Add(time.Duration(minute)*time.Minute), 50, 40, 10*time.Minute)
		if minute < 10 && v.Complete {
			t.Fatalf("completed early at minute %d", minute)
		}
	}
	if !v.Complete || !v.Over {
		t.Fatalf("verdict = %+v, want complete+over", v)
	}
	if v.Peak != 50 || v.Avg != 50 {
		t.Fatalf("peak/avg = %v/%v, want 50/50", v.Peak, v.Avg)
	}
	// The window reset inside observe(): the next window needs its own
	// full duration before it can complete again (this is what lets a
	// throttle escalate to a stop on the following window).
	for minute := 11; minute <= 20; minute++ {
		v = w.observe(start.Add(time.Duration(minute)*time.Minute), 50, 40, 10*time.Minute)
		if minute < 20 && v.Complete {
			t.Fatalf("second window completed early at minute %d", minute)
		}
	}
	if !v.Complete || !v.Over {
		t.Fatalf("second verdict = %+v, want complete+over", v)
	}
}

func TestSustainedWindowToleratesDipButNotShortSpike(t *testing.T) {
	start := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)

	// Over threshold except one dip minute in ten: duty 90% fires.
	var w sustainedWindow
	v := observeMinutes(&w, start, []float64{50, 50, 50, 50, 10, 50, 50, 50, 50, 50, 50})
	if !v.Complete || !v.Over {
		t.Fatalf("dip verdict = %+v, want complete+over (duty %.2f)", v, v.Duty)
	}

	// Over for only 2 of 10 minutes: short spike, calm verdict.
	var spike sustainedWindow
	v = observeMinutes(&spike, start, []float64{90, 90, 5, 5, 5, 5, 5, 5, 5, 5, 5})
	if !v.Complete || v.Over {
		t.Fatalf("spike verdict = %+v, want complete+calm", v)
	}

	// Oscillating 100%/0% averages 50% over the threshold: fires on average.
	var osc sustainedWindow
	v = observeMinutes(&osc, start, []float64{100, 0, 100, 0, 100, 0, 100, 0, 100, 0, 100})
	if !v.Complete || !v.Over {
		t.Fatalf("oscillating verdict = %+v, want complete+over", v)
	}
}

func TestSustainedWindowExpiresAfterGap(t *testing.T) {
	start := time.Now().UTC()
	var w sustainedWindow
	w.observe(start, 50, 40, time.Minute)
	// A 5-minute silence: the old window must not complete on stale credit.
	v := w.observe(start.Add(5*time.Minute), 50, 40, time.Minute)
	if v.Complete {
		t.Fatal("gap sample completed a stale window")
	}
	v = w.observe(start.Add(6*time.Minute), 50, 40, time.Minute)
	if !v.Complete || !v.Over {
		t.Fatalf("post-gap verdict = %+v, want complete+over over the new window", v)
	}
}

func TestLeakTrackerProjectsBreach(t *testing.T) {
	start := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	const limit = int64(1000)
	var leak leakTracker

	// 500 -> 700 over 4 minutes: 50/min, remaining 300 => 6 min to limit.
	leak.observe(start, 500, limit)
	leak.observe(start.Add(2*time.Minute), 600, limit)
	if leak.observe(start.Add(4*time.Minute), 700, limit) != true {
		t.Fatal("steady growth toward the limit was not projected as a breach")
	}

	// Flat usage at the same level: no growth, no breach.
	leak.reset()
	leak.observe(start, 800, limit)
	if leak.observe(start.Add(5*time.Minute), 800, limit) {
		t.Fatal("flat usage flagged as a leak")
	}

	// Growth that collapses (GC) restarts the window.
	leak.observe(start.Add(6*time.Minute), 950, limit)
	leak.observe(start.Add(7*time.Minute), 810, limit) // baseline 800, near floor
	if leak.observe(start.Add(12*time.Minute), 810, limit) {
		t.Fatal("collapsed growth still flagged after restart")
	}

	// Slow growth (5/min): 1000-700=300 away => 60 min, beyond the horizon.
	leak.reset()
	leak.observe(start, 600, limit)
	if leak.observe(start.Add(20*time.Minute), 700, limit) {
		t.Fatal("slow growth inside the horizon was flagged")
	}
}

func TestEffectiveActionPrefersPerAppOverride(t *testing.T) {
	if got := effectiveAction(db.GuardActionStop, db.GuardActionThrottle); got != db.GuardActionStop {
		t.Fatalf("override = %q", got)
	}
	if got := effectiveAction("", db.GuardActionThrottle); got != db.GuardActionThrottle {
		t.Fatalf("inherited = %q", got)
	}
	if got := effectiveAction("bad", ""); got != db.GuardActionNotify {
		t.Fatalf("fallback = %q", got)
	}
}

func TestThrottleCoresHonoursHostAndApplicationLimit(t *testing.T) {
	if got := throttleCores(4, 50, 0); got != 2 {
		t.Fatalf("4 CPUs at 50%% = %v, want 2", got)
	}
	if got := throttleCores(4, 50, 0.5); got != 0.5 {
		t.Fatalf("existing lower limit = %v, want 0.5", got)
	}
	if got := throttleCores(0, 50, 0); got != 0.5 {
		t.Fatalf("unknown CPU count = %v, want 0.5", got)
	}
	if got := throttleCores(4, 50, 0.001); got != 0.001 {
		t.Fatalf("tiny existing limit = %v, want 0.001", got)
	}
}

func appTarget(id string, container *docker.ContainerInfo, usage *docker.ContainerUsage) *target {
	return &target{
		kind: db.GuardWorkloadApplication, id: id, container: container, usage: usage,
		policy: policy{guardEnabled: true},
	}
}

func TestLargestMemorySkipsOptedOutGraceAndStopped(t *testing.T) {
	now := time.Now().UTC()
	old := &docker.ContainerInfo{ID: "old", Created: now.Add(-time.Hour).Unix()}
	optedOut := appTarget("opted-out", old, &docker.ContainerUsage{MemoryBytes: 4 << 30})
	optedOut.guardEnabled = false
	stopped := appTarget("stopped", old, &docker.ContainerUsage{MemoryBytes: 2 << 30})
	stopped.stopped = true
	targets := []*target{
		optedOut,
		appTarget("grace", &docker.ContainerInfo{ID: "new", Created: now.Unix()},
			&docker.ContainerUsage{MemoryBytes: 3 << 30}),
		stopped,
		appTarget("running", old, &docker.ContainerUsage{MemoryBytes: 1 << 30}),
	}
	got := largestMemory(targets, now, 300)
	if got == nil || got.id != "running" {
		t.Fatalf("candidate = %+v, want the running protected application", got)
	}
}

func TestLargestCPUSkipsSmallDeployingAndGrace(t *testing.T) {
	now := time.Now().UTC()
	old := &docker.ContainerInfo{ID: "old", Created: now.Add(-time.Hour).Unix()}
	deploying := appTarget("deploying", old, &docker.ContainerUsage{CPUPercent: 95})
	deploying.deploying = true
	targets := []*target{
		appTarget("small", old, &docker.ContainerUsage{CPUPercent: 15}),
		deploying,
		appTarget("big", old, &docker.ContainerUsage{CPUPercent: 60}),
	}
	got := largestCPU(targets, now, 300)
	if got == nil || got.id != "big" {
		t.Fatalf("candidate = %+v, want the dominant protected application", got)
	}
	onlySmall := []*target{appTarget("small", old, &docker.ContainerUsage{CPUPercent: 10})}
	if got := largestCPU(onlySmall, now, 300); got != nil {
		t.Fatalf("candidate = %+v, want nil below the dominance share", got)
	}
}

func TestStateForCarriesCooldownAcrossContainerReplacement(t *testing.T) {
	guard := New(Options{})
	first := &target{
		kind: db.GuardWorkloadApplication, id: "app-1",
		container: &docker.ContainerInfo{ID: "container-1"},
	}
	guard.stateFor(first)
	actionAt := time.Now().Add(-5 * time.Minute)
	guard.markAction(first, db.GuardMetricCPU, actionAt)
	guard.markAction(first, db.GuardMetricMemory, actionAt.Add(time.Minute))

	second := &target{
		kind: db.GuardWorkloadApplication, id: "app-1",
		container: &docker.ContainerInfo{ID: "container-2"},
	}
	next := guard.stateFor(second)
	if next.ContainerID != "container-2" {
		t.Fatalf("container id = %q", next.ContainerID)
	}
	if !guard.cooldownFor(second).cpu.Equal(actionAt) ||
		!guard.cooldownFor(second).memory.Equal(actionAt.Add(time.Minute)) {
		t.Fatal("cooldown timestamps were not carried across a redeploy")
	}
	if next.Throttled {
		t.Fatal("a replacement container must not inherit the throttled flag")
	}

	guard.ResetApplication("app-1")
	if _, ok := guard.apps[second.stateKey()]; ok {
		t.Fatal("ResetApplication did not clear the state")
	}
	if _, ok := guard.cooldowns[second.workloadKey()]; ok {
		t.Fatal("ResetApplication did not clear the cooldown")
	}
}

func TestResetAllClearsStates(t *testing.T) {
	guard := New(Options{})
	guard.apps["app"] = &appState{ContainerID: "container"}
	guard.cooldowns["application/app"] = &actionTimes{}
	guard.nodes["node"] = &nodeState{}
	guard.ResetAll()
	if len(guard.apps) != 0 || len(guard.nodes) != 0 || len(guard.cooldowns) != 0 {
		t.Fatal("ResetAll left cached state behind")
	}
}

func TestObserveWriteRate(t *testing.T) {
	start := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	var state appState
	if rate := state.observeWrite(start, 0); rate != 0 {
		t.Fatalf("first sample rate = %v, want 0", rate)
	}
	// 10 MiB written in 10 seconds.
	if rate := state.observeWrite(start.Add(10*time.Second), 10<<20); rate != float64(1<<20) {
		t.Fatalf("rate = %v, want 1 MiB/s", rate)
	}
	// Counter reset (container recreated): baseline only, no negative rate.
	if rate := state.observeWrite(start.Add(20*time.Second), 5<<20); rate != 0 {
		t.Fatalf("reset rate = %v, want 0", rate)
	}
}

func TestPercentOfAndDurationMessages(t *testing.T) {
	if got := percentOf(512, 1024); got != 50 {
		t.Fatalf("percentOf = %v", got)
	}
	if got := percentOf(1, 0); got != 0 {
		t.Fatalf("zero total = %v", got)
	}
	if got := humanDuration(600); got != "10 minutes" {
		t.Fatalf("humanDuration = %q", got)
	}
	if got := humanDuration(3600); got != "1 hour" {
		t.Fatalf("humanDuration hour = %q", got)
	}
}
