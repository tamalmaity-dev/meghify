package api

import (
	"context"
	"strings"
	"testing"

	"github.com/tamalmaity-dev/meghify/internal/config"
)

func TestLocalPostgresCommand(t *testing.T) {
	cmd := localPostgresCommand(8 << 30)
	if len(cmd) < 3 || cmd[0] != "postgres" || cmd[1] != "-c" {
		t.Fatalf("command = %v", cmd)
	}
	joined := strings.Join(cmd, " ")
	for _, want := range []string{
		"shared_buffers=1024MB", // capped at 1 GiB
		"effective_cache_size=4096MB",
		"wal_compression=on",
		"random_page_cost=1.1",
		"timezone=UTC",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("command %q missing %q", joined, want)
		}
	}

	small := strings.Join(localPostgresCommand(1<<30), " ")
	if !strings.Contains(small, "shared_buffers=256MB") || !strings.Contains(small, "work_mem=4MB") {
		t.Fatalf("small command = %q", small)
	}

	// Zero memory falls back to the conservative default instead of 0MB.
	fallback := strings.Join(localPostgresCommand(0), " ")
	if !strings.Contains(fallback, "shared_buffers=512MB") {
		t.Fatalf("fallback command = %q", fallback)
	}
}

func TestEnsureManagedPostgresNoSelection(t *testing.T) {
	cfg := &config.Config{DataDir: t.TempDir()}
	if err := EnsureManagedPostgres(context.Background(), cfg, nil); err != nil {
		t.Fatalf("EnsureManagedPostgres() = %v, want nil without a selection", err)
	}
}
