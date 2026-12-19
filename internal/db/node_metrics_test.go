package db

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/tamalmaity-dev/meghify/internal/config"
)

func TestMetricsBucketedSQLite(t *testing.T) {
	handle, err := OpenPath(filepath.Join(t.TempDir(), "metrics.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	repo := &NodeRepo{db: handle}
	ctx := context.Background()
	if err := repo.EnsureLocalNode(ctx); err != nil {
		t.Fatal(err)
	}

	base := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	for i := 0; i < 6; i++ {
		if err := repo.InsertMetric(ctx, &NodeMetrics{
			ID:         NewID(),
			NodeID:     LocalNodeID,
			CPUPercent: float64(i * 10),
			MemUsed:    int64(100 + i*10),
			MemTotal:   1000,
			DiskUsed:   int64(200 + i*10),
			DiskTotal:  2000,
			NetRx:      int64(i * 100),
			NetTx:      int64(i * 50),
			RecordedAt: base.Add(time.Duration(i) * 15 * time.Second),
		}); err != nil {
			t.Fatal(err)
		}
	}

	rows, err := repo.MetricsBucketed(ctx, LocalNodeID, base, 30*time.Second, config.DialectSQLite, 500)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatalf("rows = %d, want 3", len(rows))
	}
	// First bucket averages samples 0 and 1; the cumulative network counter
	// keeps its maximum.
	first := rows[0]
	if first.CPUPercent != 5 || first.MemUsed != 105 || first.DiskUsed != 205 ||
		first.MemTotal != 1000 || first.DiskTotal != 2000 || first.NetRx != 100 || first.NetTx != 50 {
		t.Fatalf("first bucket = %+v", first)
	}
	if !first.RecordedAt.Equal(base) {
		t.Fatalf("first bucket time = %v, want %v", first.RecordedAt, base)
	}
	last := rows[2]
	if last.CPUPercent != 45 || last.NetRx != 500 || last.NetTx != 250 {
		t.Fatalf("last bucket = %+v", last)
	}

	// The limit caps the number of buckets, oldest first.
	limited, err := repo.MetricsBucketed(ctx, LocalNodeID, base, 30*time.Second, config.DialectSQLite, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(limited) != 2 {
		t.Fatalf("limited rows = %d, want 2", len(limited))
	}
}
