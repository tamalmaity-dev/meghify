package docker

import (
	"testing"

	"github.com/docker/docker/api/types/volume"
)

func TestSelectVolumesToPrune(t *testing.T) {
	usage := func(refCount int64) *volume.UsageData {
		return &volume.UsageData{RefCount: refCount, Size: 1024}
	}
	volumes := []*volume.Volume{
		{Name: "panel-database", UsageData: usage(0)},
		{Name: "in-use", UsageData: usage(1)},
		{Name: "junk", UsageData: usage(0)},
		{Name: "unknown-usage"},
		nil,
	}
	protect := map[string]struct{}{"panel-database": {}}

	got := selectVolumesToPrune(volumes, protect)
	names := make([]string, 0, len(got))
	for _, v := range got {
		names = append(names, v.Name)
	}
	if len(names) != 2 || names[0] != "junk" || names[1] != "unknown-usage" {
		t.Fatalf("selectVolumesToPrune() = %v, want [junk unknown-usage]", names)
	}
}

func TestSelectVolumesToPruneNilProtect(t *testing.T) {
	volumes := []*volume.Volume{
		{Name: "a", UsageData: &volume.UsageData{RefCount: 0}},
		{Name: "b", UsageData: &volume.UsageData{RefCount: 2}},
	}
	got := selectVolumesToPrune(volumes, nil)
	if len(got) != 1 || got[0].Name != "a" {
		t.Fatalf("selectVolumesToPrune() = %+v, want only a", got)
	}
}
