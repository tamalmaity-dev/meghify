package deploy

import (
	"strings"
	"testing"
)

// The railpack builder bootstrap script must never carry the two flag
// forms that kill buildkitd at startup: --oci-worker-gc-keepduration does
// not exist in buildkitd v0.35, and --oci-worker-gc-keepstorage parses
// bare MB integers only (strconv.ParseInt per part), so a unit suffix
// like 20GB makes buildkitd exit immediately and the builder container
// restart-loops ("container is restarting"). Both mistakes shipped in
// earlier releases; this test pins the working forms.
func TestRailpackBuilderShellFuncs(t *testing.T) {
	script := railpackBuilderShellFuncs()

	for _, bad := range []string{"keepduration", "keepstorage=20GB", "=20GB"} {
		if strings.Contains(script, bad) {
			t.Fatalf("builder script contains fatal flag fragment %q", bad)
		}
	}
	for _, want := range []string{
		"--oci-worker-gc-keepstorage=2000,10000,20480",
		"docker buildx create --name meghify-railpack --driver docker-container 2>/dev/null",
		"docker buildx inspect --bootstrap meghify-railpack",
		"docker logs --tail 80 buildx_buildkit_meghify-railpack0",
		"ensure_railpack_builder()",
		"dump_railpack_builder_logs()",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("builder script missing %q", want)
		}
	}
}
