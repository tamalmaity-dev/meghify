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

// Reserved Docker client variables must never reach the railpack build
// env: exported into the build script, DOCKER_HOST and friends would
// redirect the docker CLI/buildx away from the sandbox daemon (Coolify
// filters the same list).
func TestIsReservedDockerClientEnv(t *testing.T) {
	for _, name := range []string{"DOCKER_HOST", "docker_host", "DOCKER_CONFIG", "BUILDKIT_HOST", "BUILDX_CONFIG", "DOCKER_CONTEXT"} {
		if !isReservedDockerClientEnv(name) {
			t.Fatalf("%q should be reserved", name)
		}
	}
	for _, name := range []string{"NODE_ENV", "RAILPACK_NO_SPA", "DATABASE_URL"} {
		if isReservedDockerClientEnv(name) {
			t.Fatalf("%q should not be reserved", name)
		}
	}
}

// Panel command fields win over user-supplied RAILPACK_*_CMD variables;
// an empty field leaves the user's variable untouched.
func TestApplyRailpackCommandOverrides(t *testing.T) {
	env := []string{"RAILPACK_BUILD_CMD=from-env", "RAILPACK_START_CMD=from-env", "KEEP=1"}

	out := applyRailpackCommandOverrides(env, "", "npm run custom-build", "")
	joined := strings.Join(out, "\n")
	if !strings.Contains(joined, "RAILPACK_BUILD_CMD=npm run custom-build") {
		t.Fatalf("panel build command should win: %v", out)
	}
	if strings.Contains(joined, "RAILPACK_BUILD_CMD=from-env") {
		t.Fatalf("env build command should be replaced: %v", out)
	}
	if !strings.Contains(joined, "RAILPACK_START_CMD=from-env") {
		t.Fatalf("empty field should keep the env start command: %v", out)
	}
	if !strings.Contains(joined, "KEEP=1") {
		t.Fatalf("unrelated variables must survive: %v", out)
	}

	out = applyRailpackCommandOverrides(env, "npm ci", "", "node server.js")
	joined = strings.Join(out, "\n")
	if !strings.Contains(joined, "RAILPACK_INSTALL_CMD=npm ci") || !strings.Contains(joined, "RAILPACK_START_CMD=node server.js") {
		t.Fatalf("install/start overrides missing: %v", out)
	}
}

// The up-front SPA pre-check script must look for a Next dependency plus
// API-route directories and middleware files, in both root and src/
// layouts — missing any of these silently reintroduces the wasted
// doomed-static-build pass.
func TestRailpackServerSignalScript(t *testing.T) {
	script := railpackServerSignalScript()
	for _, want := range []string{
		`grep -q '"next"' "$1/package.json"`,
		"app/api", "src/app/api", "pages/api", "src/pages/api",
		"middleware.ts", "src/middleware.ts",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("server signal script missing %q", want)
		}
	}
}
