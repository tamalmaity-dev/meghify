package docker

import (
	"testing"
	"time"
)

func TestContainerUsageCacheTTL(t *testing.T) {
	c := &Client{}
	now := time.Now()
	c.storeUsage("a", &ContainerUsage{CPUPercent: 12, MemoryBytes: 34}, now)

	if usage, ok := c.cachedUsage("a", now.Add(containerStatsTTL/2)); !ok || usage.CPUPercent != 12 || usage.MemoryBytes != 34 {
		t.Fatalf("cachedUsage() = %+v, %v; want the stored sample", usage, ok)
	}
	if _, ok := c.cachedUsage("a", now.Add(containerStatsTTL)); ok {
		t.Fatal("cachedUsage() served an expired sample")
	}
	if _, ok := c.cachedUsage("missing", now); ok {
		t.Fatal("cachedUsage() served an unknown container")
	}
}

func TestContainerUsageCacheReturnsCopy(t *testing.T) {
	c := &Client{}
	now := time.Now()
	c.storeUsage("a", &ContainerUsage{CPUPercent: 1}, now)

	first, _ := c.cachedUsage("a", now)
	first.CPUPercent = 99
	second, _ := c.cachedUsage("a", now)
	if second.CPUPercent != 1 {
		t.Fatalf("cache entry was mutated through the returned pointer: %+v", second)
	}
}

func TestContainerUsageCachePrunesExpired(t *testing.T) {
	c := &Client{}
	now := time.Now()
	c.storeUsage("old", &ContainerUsage{}, now)
	c.storeUsage("new", &ContainerUsage{}, now.Add(containerStatsTTL))
	if _, ok := c.usageCache["old"]; ok {
		t.Fatal("expired entry was not pruned")
	}
	if _, ok := c.usageCache["new"]; !ok {
		t.Fatal("fresh entry was pruned")
	}
}
