package updateprogress

import (
	"path/filepath"
	"testing"
	"time"
)

func TestWriteReadRoundTrip(t *testing.T) {
	t.Setenv("MEGHIFY_UPDATE_STATUS_FILE", filepath.Join(t.TempDir(), "update-status.json"))

	if _, ok := Read(); ok {
		t.Fatal("Read before Write returned ok")
	}
	want := State{Status: StatusDownloading, Percent: 42, Message: "Downloading…", FromVersion: "0.12.0", ToVersion: "v0.13.0"}
	if err := Write(want); err != nil {
		t.Fatal(err)
	}
	got, ok := Read()
	if !ok {
		t.Fatal("Read after Write not ok")
	}
	if got.Status != want.Status || got.Percent != want.Percent || got.ToVersion != want.ToVersion {
		t.Fatalf("round trip = %+v, want %+v", got, want)
	}
	if got.UpdatedAt == "" {
		t.Error("UpdatedAt was not stamped")
	}
	if got.Stale(time.Now()) {
		t.Error("fresh state reported stale")
	}
}

func TestStaleRules(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	old := State{Status: StatusDownloading, UpdatedAt: now.Add(-20 * time.Minute).Format(time.RFC3339)}
	if !old.Stale(now) {
		t.Error("20-minute-old downloading state should be stale")
	}
	old.Status = StatusDone
	if old.Stale(now) {
		t.Error("20-minute-old done state should still be fresh")
	}
	old.UpdatedAt = now.Add(-time.Hour).Format(time.RFC3339)
	if !old.Stale(now) {
		t.Error("1-hour-old done state should be stale")
	}
	if (State{Status: StatusDownloading}).Stale(now) != true {
		t.Error("state without timestamp should be stale")
	}
}
