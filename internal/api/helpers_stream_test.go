package api

import "testing"

func TestStripLogTimestamps(t *testing.T) {
	stored := "2026-12-09T10:15:30.123Z first line\n" +
		"2026-12-09T10:15:31.000Z second line\n" +
		"\n" +
		"no prefix here\n" +
		"2026-12-09T10:15:32.5Z [ok] done\n"
	want := "first line\nsecond line\n\nno prefix here\n[ok] done\n"
	if got := stripLogTimestamps(stored); got != want {
		t.Fatalf("stripLogTimestamps = %q, want %q", got, want)
	}
}
