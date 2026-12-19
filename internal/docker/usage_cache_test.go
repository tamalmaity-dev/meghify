package docker

import (
	"testing"
	"time"
)

func TestContainerUsageCacheTTL(t *testing.T) {
	c := &Client{}
	now := time.Now()
	c.storeUsage("a", &ContainerUsage{CPUPercent: 12, MemoryBytes: 34}, now)

	if usage, ok := c.cachedUsage("a", now.Add(containerStatsTTL/2), 0); !ok || usage.CPUPercent != 12 || usage.MemoryBytes != 34 {
		t.Fatalf("cachedUsage() = %+v, %v; want the stored sample", usage, ok)
	}
	if _, ok := c.cachedUsage("a", now.Add(containerStatsTTL), 0); ok {
		t.Fatal("cachedUsage() served an expired sample")
	}
	if _, ok := c.cachedUsage("missing", now, 0); ok {
		t.Fatal("cachedUsage() served an unknown container")
	}
}

func TestContainerUsageCacheServesWiderWindowForPages(t *testing.T) {
	c := &Client{}
	now := time.Now()
	c.storeUsage("a", &ContainerUsage{CPUPercent: 12}, now)

	// Older than the guard's fresh window, still inside the page window.
	if _, ok := c.cachedUsage("a", now.Add(containerStatsTTL+time.Second), 0); ok {
		t.Fatal("guard window served a stale sample")
	}
	if usage, ok := c.cachedUsage("a", now.Add(30*time.Second), containerStatsRetention); !ok || usage.CPUPercent != 12 {
		t.Fatalf("page window did not serve the 30s-old sample: %+v, %v", usage, ok)
	}
	// The long retention keeps the entry in the map for the page window.
	if _, ok := c.cachedUsage("a", now.Add(containerStatsRetention-time.Second), containerStatsRetention); !ok {
		t.Fatal("retention window dropped a still-usable sample")
	}
	if _, ok := c.cachedUsage("a", now.Add(containerStatsRetention), containerStatsRetention); ok {
		t.Fatal("retention window served a sample past its age limit")
	}
}

func TestContainerUsageCacheReturnsCopy(t *testing.T) {
	c := &Client{}
	now := time.Now()
	c.storeUsage("a", &ContainerUsage{CPUPercent: 1}, now)

	first, _ := c.cachedUsage("a", now, 0)
	first.CPUPercent = 99
	second, _ := c.cachedUsage("a", now, 0)
	if second.CPUPercent != 1 {
		t.Fatalf("cache entry was mutated through the returned pointer: %+v", second)
	}
}

func TestContainerUsageCachePrunesExpired(t *testing.T) {
	c := &Client{}
	now := time.Now()
	c.storeUsage("old", &ContainerUsage{}, now)
	c.storeUsage("new", &ContainerUsage{}, now.Add(containerStatsRetention))
	if _, ok := c.usageCache["old"]; ok {
		t.Fatal("expired entry was not pruned")
	}
	if _, ok := c.usageCache["new"]; !ok {
		t.Fatal("fresh entry was pruned")
	}
}
