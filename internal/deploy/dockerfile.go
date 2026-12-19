package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/tamalmaity-dev/meghify/internal/db"
	"github.com/tamalmaity-dev/meghify/internal/docker"
)

// GitCredentialResolver mints a short-lived credential for an application that
// clones a private repository (for example through a GitHub App installation).
//
// A nil error with an empty token means "clone anonymously". An error aborts
// the build: retrying a private clone without credentials would only produce a
// confusing authentication failure.
type GitCredentialResolver func(app *db.Application) (username, token string, err error)

// runDockerfile builds from an explicit Dockerfile and swaps the container.
//
// The git clone and the image build run inside the helper container; hosts
// that carry git and the docker CLI themselves keep the panel-local path as a
// fallback when the helper image is unavailable.
func (p *Pipeline) runDockerfile(ctx context.Context, sink io.Writer, app *db.Application, payload Payload) error {
	imageRef := p.imageReference(app)

	if err := p.buildDockerfileInHelper(ctx, sink, app, imageRef, payload); err != nil {
		if !errors.Is(err, errHelperUnavailable) {
			return err
		}
		if hostErr := p.buildDockerfileOnHost(ctx, sink, app, imageRef, payload); hostErr != nil {
			return fmt.Errorf("no build helper available (%v) and the local build failed: %w", err, hostErr)
		}
	}

	if p.registry.URL != "" && p.registry.User != "" {
		sink.Write([]byte("[3/4] pushing " + imageRef + "\n"))
		if err := p.client.PushImage(ctx, imageRef, p.registryAuthHeader(), sink); err != nil {
			return fmt.Errorf("push: %w", err)
		}
	} else {
		sink.Write([]byte("[3/4] skipped push (no registry configured)\n"))
	}

	return p.release(ctx, sink, app, imageRef)
}

// addHostFlags renders the --add-host arguments a build needs to reach the
// application's other containers by name (a database service the app talks to,
// for example). Docker builds run against the default bridge of the target
// engine, where user-defined-network DNS is invisible, and the sandboxed
// daemon does not know the host engine's networks at all — Coolify passes the
// same assembled mapping to every build.
func (p *Pipeline) addHostFlags(ctx context.Context, app *db.Application) []string {
	if p.client == nil {
		return nil
	}
	endpoints, err := p.client.NetworkContainers(ctx, networkName(app))
	if err != nil || len(endpoints) == 0 {
		return nil
	}
	flags := make([]string, 0, len(endpoints))
	seen := make(map[string]bool, len(endpoints))
	for _, endpoint := range endpoints {
		key := endpoint.Name + ":" + endpoint.IP
		if seen[key] {
			continue
		}
		seen[key] = true
		flags = append(flags, "--add-host "+shellQuote(key))
	}
	return flags
}

// sortedLabelFlags renders image labels as quoted key=value flags in a stable
// order, so the build script is deterministic.
func sortedLabelFlags(labels map[string]string) []string {
	keys := make([]string, 0, len(labels))
	for key := range labels {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, key := range keys {
		out = append(out, shellQuote(key+"="+labels[key]))
	}
	return out
}

// buildDockerfileInHelper clones the repository and runs docker build inside
// the helper container (against the build sandbox when available).
func (p *Pipeline) buildDockerfileInHelper(ctx context.Context, sink io.Writer, app *db.Application, imageRef string, payload Payload) error {
	clone, secret, err := p.cloneURL(app)
	if err != nil {
		return err
	}
	build, err := p.newBuilder(ctx, sink, app, secret, payload.DeploymentID, false)
	if err != nil {
		return err
	}
	defer build.close(ctx)

	branch := valueOrDefault(app.GitBranch, "main")
	sink.Write([]byte("[1/4] cloning " + redactText(clone, secret) + " (" + branch + ")\n"))
	if err := build.clone(ctx, clone, branch); err != nil {
		return fmt.Errorf("clone: %w", err)
	}

	dockerfile, err := CleanRelativePath(app.Dockerfile, false)
	if err != nil {
		return fmt.Errorf("dockerfile path: %w", err)
	}

	buildArgs, err := p.buildArgs(ctx, app)
	if err != nil {
		return err
	}

	// Secrets stay out of the process arguments: values are exported inside
	// the script and referenced by name with --build-arg.
	var script strings.Builder
	script.WriteString("set -e\n")
	script.WriteString("cd " + shellQuote(builderContextDir(app)) + "\n")
	for name, value := range buildArgs {
		if !validEnvName(name) {
			continue
		}
		script.WriteString("export " + name + "=" + shellQuote(*value) + "\n")
	}
	script.WriteString("docker build --progress=plain -f " + shellQuote(dockerfile) + " -t " + shellQuote(imageRef))
	for _, flag := range p.addHostFlags(ctx, app) {
		script.WriteString(" " + flag)
	}
	labels := map[string]string{
		"meghify.application": app.ID,
		"meghify.environment": app.EnvironmentID,
	}
	for _, label := range sortedLabelFlags(labels) {
		script.WriteString(" --label " + label)
	}
	if payload.NoCache {
		script.WriteString(" --no-cache --pull")
	}
	for name := range buildArgs {
		if !validEnvName(name) {
			continue
		}
		script.WriteString(" --build-arg " + name)
	}
	script.WriteString(" .\n")
	if err := build.writeFile(ctx, "/workspace/build.sh", script.String()); err != nil {
		return err
	}

	sink.Write([]byte("[2/4] building " + imageRef + "\n"))
	if err := build.run(ctx, "sh", "/workspace/build.sh"); err != nil {
		return err
	}
	if build.sandboxed {
		return build.transferImage(ctx, imageRef)
	}
	return nil
}

// buildDockerfileOnHost is the panel-local fallback: clone onto the panel's
// filesystem and let the engine build from that context.
func (p *Pipeline) buildDockerfileOnHost(ctx context.Context, sink io.Writer, app *db.Application, imageRef string, payload Payload) error {
	workspace, err := p.prepareWorkspace(ctx, sink, app)
	if err != nil {
		return err
	}
	sink.Write([]byte("[2/4] building " + imageRef + "\n"))

	buildArgs, err := p.buildArgs(ctx, app)
	if err != nil {
		return err
	}
	dockerfile, err := CleanRelativePath(app.Dockerfile, false)
	if err != nil {
		return fmt.Errorf("dockerfile path: %w", err)
	}
	if _, err := p.client.Build(ctx, docker.BuildRequest{
		ContextDir: workspace,
		Dockerfile: dockerfile,
		Tags:       []string{imageRef},
		BuildArgs:  buildArgs,
		Labels: map[string]string{
			"meghify.application": app.ID,
			"meghify.environment": app.EnvironmentID,
		},
		NoCache: payload.NoCache,
		Pull:    payload.NoCache,
	}, sink); err != nil {
		return fmt.Errorf("build: %w", err)
	}
	return nil
}

// runAutoBuild generates a Dockerfile with a buildpack then builds it.
//
// Nixpacks and Railpack both emit a Dockerfile from source detection. They run
// inside the helper container so the panel ships neither engine; see newBuilder.
func (p *Pipeline) runAutoBuild(ctx context.Context, sink io.Writer, app *db.Application, payload Payload) error {
	imageRef := p.imageReference(app)

	if err := p.buildAutoInHelper(ctx, sink, app, imageRef, payload); err != nil {
		if !errors.Is(err, errHelperUnavailable) {
			return err
		}
		if hostErr := p.buildAutoOnHost(ctx, sink, app, imageRef); hostErr != nil {
			return fmt.Errorf("no build helper available (%v) and the local build failed: %w", err, hostErr)
		}
	}

	if p.registry.URL != "" && p.registry.User != "" {
		sink.Write([]byte("[3/4] pushing " + imageRef + "\n"))
		if err := p.client.PushImage(ctx, imageRef, p.registryAuthHeader(), sink); err != nil {
			return fmt.Errorf("push: %w", err)
		}
	} else {
		sink.Write([]byte("[3/4] skipped push (no registry configured)\n"))
	}

	return p.release(ctx, sink, app, imageRef)
}

// buildAutoInHelper clones the repository and runs nixpacks or railpack inside
// the helper container (against the build sandbox when available).
func (p *Pipeline) buildAutoInHelper(ctx context.Context, sink io.Writer, app *db.Application, imageRef string, payload Payload) error {
	clone, secret, err := p.cloneURL(app)
	if err != nil {
		return err
	}
	build, err := p.newBuilder(ctx, sink, app, secret, payload.DeploymentID, false)
	if err != nil {
		return err
	}
	defer build.close(ctx)

	branch := valueOrDefault(app.GitBranch, "main")
	sink.Write([]byte("[1/4] cloning " + redactText(clone, secret) + " (" + branch + ")\n"))
	if err := build.clone(ctx, clone, branch); err != nil {
		return fmt.Errorf("clone: %w", err)
	}

	ctxDir := builderContextDir(app)
	if app.BuildPack == db.BuildNixpacks {
		return p.buildNixpacks(ctx, sink, app, build, imageRef, payload, ctxDir)
	}
	return p.buildRailpack(ctx, sink, app, build, imageRef, payload, ctxDir)
}

// buildRailpack builds with Railpack (Railway's Nixpacks successor: native
// builders instead of Nix layers, so images are smaller and builds faster)
// through the same two-step organization as buildNixpacks: `railpack
// prepare` generates the build plan (detecting the stack and registering
// build-secret names), then a panel-controlled `docker buildx build` runs
// it through the railpack BuildKit frontend. Owning the docker invocation
// is what makes build-time --add-host entries, image labels, the shared
// cache key and --no-cache available — none of which the one-step
// `railpack build` CLI exposes. The helper ships no railpack binary for
// arm/v7, so there we fall back to nixpacks instead of failing the build.
func (p *Pipeline) buildRailpack(ctx context.Context, sink io.Writer, app *db.Application, build *builder, imageRef string, payload Payload, ctxDir string) error {
	if err := build.run(ctx, "sh", "-c", "command -v railpack >/dev/null 2>&1"); err != nil {
		sink.Write([]byte("[!] railpack is not available in the build helper for this architecture — falling back to nixpacks\n"))
		return p.buildNixpacks(ctx, sink, app, build, imageRef, payload, ctxDir)
	}
	// Coolify preflights buildx the same way: a helper without the plugin
	// fails here with that sentence, not as a mid-build CLI error.
	if err := build.run(ctx, "sh", "-c", "DOCKER_CONFIG=/root/.docker docker buildx version >/dev/null 2>&1"); err != nil {
		return fmt.Errorf("docker buildx is unavailable in the build helper — pull the latest Meghify helper image and retry: %w", err)
	}
	sink.Write([]byte("[2/4] building with railpack\n"))

	env, _ := p.nixpacksEnv(ctx, app)
	// The nixpacks node-version default is a nixpacks-only knob; the
	// railpack Node provider reads engines/.nvmrc instead.
	filtered := make([]string, 0, len(env))
	for _, kv := range env {
		if strings.HasPrefix(kv, "NIXPACKS_NODE_VERSION=") {
			continue
		}
		// Reserved Docker client variables must not reach the build:
		// exported into the frontend script they would redirect the
		// docker CLI/buildx away from the sandbox daemon.
		if name, _, _ := strings.Cut(kv, "="); isReservedDockerClientEnv(name) {
			continue
		}
		filtered = append(filtered, kv)
	}
	// Panel command overrides (Build & deploy card) ride the prepare env
	// as Railpack's own config variables; a non-empty start command also
	// counts as a custom start command, which disables SPA detection.
	env = applyRailpackCommandOverrides(filtered, app.InstallCommand, app.BuildCommand, app.StartCommand)
	if app.InstallCommand != "" || app.BuildCommand != "" || app.StartCommand != "" {
		sink.Write([]byte("[*] railpack command overrides from the panel settings are applied\n"))
	}

	// Railpack's Node provider regex-detects Next.js static exports
	// (`output: 'export'` anywhere in next.config), so an app whose config
	// mentions the string conditionally — but builds as a server — gets a
	// static Caddy plan whose final "copy /app/out" step fails because the
	// build never created that directory. Two defenses:
	//
	//  1. Up front: a Next.js app with API routes or middleware can never
	//     be a pure static export, so SPA mode is disabled before the
	//     first prepare and the doomed static build — minutes of
	//     install+build — never runs. Skipped when the user already set
	//     RAILPACK_NO_SPA or explicitly forced static mode with
	//     RAILPACK_SPA_OUTPUT_DIR.
	//  2. In the loop below: if a static plan still fails, re-prepare once
	//     with RAILPACK_NO_SPA=1 (Railpack's own opt-out, read from the
	//     prepare env) and rebuild as a server deployment.
	spaForced := false
	noSPA := false
	for _, kv := range env {
		if strings.HasPrefix(kv, "RAILPACK_SPA_OUTPUT_DIR=") {
			spaForced = true
		}
		if strings.HasPrefix(kv, "RAILPACK_NO_SPA=") {
			noSPA = true
		}
	}
	if !spaForced && !noSPA && railpackNextServerSignals(ctx, build, ctxDir) {
		env = append(env, "RAILPACK_NO_SPA=1")
		sink.Write([]byte("[*] Next.js server features detected (API routes/middleware) — disabling Railpack SPA mode for the first plan\n"))
	}
	effectiveEnv := env
	spaRetried := false
	for {
		// Step 1: prepare. Build vars register as secret names in the plan;
		// their values reach the build as docker build secrets in step 2.
		// Exit 75 is railpack's "transient, worth retrying" (e.g. a network
		// error downloading Mise); anything else fails the build at once.
		planPath := path.Join(ctxDir, "railpack-plan.json")
		prepareArgs := []string{"prepare", ctxDir, "--plan-out", planPath, "--info-out", path.Join(ctxDir, "railpack-info.json")}
		for _, kv := range effectiveEnv {
			prepareArgs = append(prepareArgs, "--env", kv)
		}
		for prepAttempt := 0; ; prepAttempt++ {
			err := build.run(ctx, append([]string{"railpack"}, prepareArgs...)...)
			if err == nil {
				break
			}
			if prepAttempt == 0 && strings.Contains(err.Error(), "code 75") {
				sink.Write([]byte("[*] railpack prepare hit a transient failure, retrying once\n"))
				continue
			}
			return fmt.Errorf("railpack prepare: %w", err)
		}
		// A static (SPA) plan deploys by running Caddy; a server plan never
		// mentions it in the deploy command.
		spaPlan := build.run(ctx, "sh", "-c", "grep -q 'caddy run' "+shellQuote(planPath)) == nil

		// Step 2: build with the railpack frontend, mirroring buildNixpacks'
		// script and Coolify's/Dokploy's railpack builder lifecycle: a named
		// docker-container builder (meghify-railpack, created once and reused
		// across builds in the long-lived sandbox daemon), bootstrapped via
		// inspect, building with --network host --load. The builder is
		// health-checked before the build and its logs are dumped on failure,
		// so a builder that cannot boot is diagnosable from the deployment log
		// instead of surfacing as an opaque "container is restarting". The
		// frontend tag matches the helper's railpack (RAILPACK_VERSION env
		// baked into the helper image; GHCR tags carry the v prefix).
		secretsHash := sha256.Sum256([]byte(strings.Join(effectiveEnv, "\n")))
		script := &strings.Builder{}
		script.WriteString("set -e\n")
		script.WriteString("cd " + shellQuote(ctxDir) + "\n")
		script.WriteString("if [ -z \"$RAILPACK_VERSION\" ]; then RP_VERSION=$(railpack --version 2>/dev/null | grep -oE '[0-9]+\\.[0-9]+\\.[0-9]+' | head -n1 || true); if [ -n \"$RP_VERSION\" ]; then RAILPACK_VERSION=\"v$RP_VERSION\"; fi; fi\n")
		script.WriteString("SYNTAX=\"ghcr.io/railwayapp/railpack-frontend:${RAILPACK_VERSION:-latest}\"\n")
		names := make([]string, 0, len(effectiveEnv))
		for _, kv := range effectiveEnv {
			name, value, _ := strings.Cut(kv, "=")
			if !validEnvName(name) {
				continue
			}
			names = append(names, name)
			script.WriteString("export " + name + "=" + shellQuote(value) + "\n")
		}
		script.WriteString(railpackBuilderShellFuncs())
		// Boot the named builder before building: the first attempt carries
		// GC flags (bare-MB keepstorage — see railpackBuilderShellFuncs); if
		// buildkitd still refuses to start, dump the builder container's logs
		// and retry once with a completely plain builder, exactly as Coolify
		// and Dokploy create theirs.
		script.WriteString("if ! ensure_railpack_builder gc; then\n")
		script.WriteString("  echo '[!] railpack builder failed to start with GC flags - dumping builder logs, retrying with a plain builder'\n")
		script.WriteString("  dump_railpack_builder_logs\n")
		script.WriteString("  DOCKER_CONFIG=/root/.docker docker buildx rm meghify-railpack >/dev/null 2>&1 || true\n")
		script.WriteString("  docker rm -f buildx_buildkit_meghify-railpack0 >/dev/null 2>&1 || true\n")
		script.WriteString("  if ! ensure_railpack_builder plain; then\n")
		script.WriteString("    dump_railpack_builder_logs\n")
		script.WriteString("    echo '[!] railpack builder failed to start'\n")
		script.WriteString("    exit 1\n")
		script.WriteString("  fi\n")
		script.WriteString("fi\n")
		buildCmd := &strings.Builder{}
		buildCmd.WriteString("DOCKER_CONFIG=/root/.docker DOCKER_BUILDKIT=1 docker buildx build --builder meghify-railpack --network host --progress=plain " +
			"--build-arg BUILDKIT_SYNTAX=\"$SYNTAX\" " +
			"--build-arg cache-key=" + shellQuote(app.ID) + " " +
			"--build-arg secrets-hash=" + hex.EncodeToString(secretsHash[:]) + " ")
		if build.secret != "" {
			buildCmd.WriteString("--build-arg github-token=" + shellQuote(build.secret) + " ")
		}
		for _, name := range names {
			buildCmd.WriteString("--secret id=" + shellQuote(name) + ",env=" + shellQuote(name) + " ")
		}
		for _, flag := range p.addHostFlags(ctx, app) {
			buildCmd.WriteString(flag + " ")
		}
		for _, label := range sortedLabelFlags(map[string]string{
			"meghify.application": app.ID,
			"meghify.environment": app.EnvironmentID,
		}) {
			buildCmd.WriteString("--label " + label + " ")
		}
		if payload.NoCache {
			buildCmd.WriteString("--no-cache ")
		}
		buildCmd.WriteString("-f railpack-plan.json --load -t " + shellQuote(imageRef) + " .")
		script.WriteString("if " + buildCmd.String() + "; then BUILD_RC=0; else BUILD_RC=$?; fi\n")
		// The builder intentionally persists in the sandbox daemon for the
		// next build (Coolify does the same), with its buildx metadata kept
		// in the persisted buildx volume; its cache is GC-bounded when the
		// builder was created with the GC flags, and the sandbox idle sweep
		// reclaims the whole daemon when idle.
		script.WriteString("exit $BUILD_RC\n")
		if err := build.writeFile(ctx, "/workspace/build.sh", script.String()); err != nil {
			return err
		}
		frontendErr := build.run(ctx, "sh", "/workspace/build.sh")
		if frontendErr == nil {
			break
		}
		if !spaRetried && spaPlan && !spaForced {
			spaRetried = true
			effectiveEnv = append(append([]string{}, env...), "RAILPACK_NO_SPA=1")
			sink.Write([]byte("[!] railpack planned a static (SPA/Caddy) deployment but the build produced no static output directory — re-planning as a server deployment (RAILPACK_NO_SPA=1) and rebuilding\n"))
			continue
		}
		// The frontend path needs a BuildKit-capable builder in the sandbox;
		// where that is unavailable, the one-step CLI build against a
		// freshly booted plain builder still produces the image (without
		// panel labels/add-host for this build). Dump the builder
		// container's logs first so a boot failure is visible in the
		// deployment log rather than an opaque exit code.
		sink.Write([]byte("[!] railpack frontend build failed (" + frontendErr.Error() + ") — falling back to one-step railpack build\n"))
		_ = build.run(ctx, "sh", "-c", "docker logs --tail 80 buildx_buildkit_meghify-railpack0 2>&1 || true")
		fallback := &strings.Builder{}
		fallback.WriteString(railpackBuilderShellFuncs())
		fallback.WriteString("if ! ensure_railpack_builder plain; then dump_railpack_builder_logs; exit 1; fi\n")
		for _, kv := range effectiveEnv {
			name, value, _ := strings.Cut(kv, "=")
			if !validEnvName(name) {
				continue
			}
			fallback.WriteString("export " + name + "=" + shellQuote(value) + "\n")
		}
		// After the build vars: a user-supplied DOCKER_CONFIG must not
		// redirect buildx metadata away from the persisted volume.
		fallback.WriteString("export DOCKER_CONFIG=/root/.docker\n")
		// BUILDKIT_HOST's final component must be the builder *container*
		// name (buildx names it buildx_buildkit_<instance>0), not the buildx
		// instance name — the instance form fails client.New with "failed to
		// get buildkit information" even while buildkitd is healthy.
		fallback.WriteString("export BUILDKIT_HOST=docker-container://buildx_buildkit_meghify-railpack0\n")
		fallbackArgs := []string{"build", ctxDir, "--name", imageRef, "--cache-key", app.ID}
		for _, kv := range effectiveEnv {
			fallbackArgs = append(fallbackArgs, "--env", kv)
		}
		if payload.NoCache {
			fallbackArgs = append(fallbackArgs, "--no-cache")
		}
		fallback.WriteString("railpack " + strings.Join(quotedArgs(fallbackArgs), " ") + "\n")
		fallback.WriteString("RC=$?; exit $RC\n")
		if ferr := build.run(ctx, "sh", "-c", fallback.String()); ferr != nil {
			return fmt.Errorf("railpack build: %w", ferr)
		}
		break
	}
	if build.sandboxed {
		return build.transferImage(ctx, imageRef)
	}
	return nil
}

// railpackServerSignalScript answers one question inside the helper: is
// this a Next.js app with server-only surface — API route handlers
// (app/api, pages/api, also under src/) or middleware — which a static
// export cannot serve? Exits 0 only for a confirmed "next" dependency
// plus at least one server signal.
func railpackServerSignalScript() string {
	return `grep -q '"next"' "$1/package.json" 2>/dev/null || exit 1
for d in app/api src/app/api pages/api src/pages/api; do
  [ -d "$1/$d" ] && exit 0
done
for f in middleware.ts middleware.js middleware.mts middleware.mjs middleware.cts middleware.cjs src/middleware.ts src/middleware.js src/middleware.mts src/middleware.mjs src/middleware.cts src/middleware.cjs; do
  [ -f "$1/$f" ] && exit 0
done
exit 1`
}

func railpackNextServerSignals(ctx context.Context, build *builder, ctxDir string) bool {
	return build.run(ctx, "sh", "-c", railpackServerSignalScript(), "sh", ctxDir) == nil
}

// reservedDockerClientEnvKeys are build-time variable names that must never
// reach the railpack frontend build's environment (Coolify filters the same
// list from its railpack variables): exported into the build script,
// DOCKER_HOST and friends would point the docker CLI/buildx away from the
// sandbox daemon and its persisted builder metadata.
var reservedDockerClientEnvKeys = map[string]bool{
	"BUILDKIT_HOST":           true,
	"BUILDX_BUILDER":          true,
	"BUILDX_CONFIG":           true,
	"DOCKER_API_VERSION":      true,
	"DOCKER_BUILDKIT":         true,
	"DOCKER_CERT_PATH":        true,
	"DOCKER_CLI_EXPERIMENTAL": true,
	"DOCKER_CONFIG":           true,
	"DOCKER_CONTEXT":          true,
	"DOCKER_HOST":             true,
	"DOCKER_TLS":              true,
	"DOCKER_TLS_VERIFY":       true,
}

func isReservedDockerClientEnv(name string) bool {
	return reservedDockerClientEnvKeys[strings.ToUpper(name)]
}

// applyRailpackCommandOverrides applies the panel's install/build/start
// command fields over the build env as Railpack's RAILPACK_*_CMD config
// variables. A non-empty field replaces the same-named variable; an empty
// field leaves a user-supplied variable untouched, so setting the variable
// directly remains a supported path (Coolify documents the fields as the
// preferred spelling).
func applyRailpackCommandOverrides(env []string, install, build, start string) []string {
	overrides := map[string]string{
		"RAILPACK_INSTALL_CMD": strings.TrimSpace(install),
		"RAILPACK_BUILD_CMD":   strings.TrimSpace(build),
		"RAILPACK_START_CMD":   strings.TrimSpace(start),
	}
	out := make([]string, 0, len(env)+3)
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if v, isOverride := overrides[name]; isOverride && v != "" {
			continue
		}
		out = append(out, kv)
	}
	for _, name := range []string{"RAILPACK_INSTALL_CMD", "RAILPACK_BUILD_CMD", "RAILPACK_START_CMD"} {
		if v := overrides[name]; v != "" {
			out = append(out, name+"="+v)
		}
	}
	return out
}

// railpackBuilderShellFuncs returns the shell helpers shared by the
// railpack frontend build script and its one-step fallback: bootstrapping
// the named docker-container builder with retries, and dumping the
// builder container's logs when it refuses to boot.
//
// Two buildkitd flag facts drive the shape of this code (verified against
// the buildkitd v0.35.x source in cmd/buildkitd):
//   - there is no --oci-worker-gc-keepduration flag;
//   - --oci-worker-gc-keepstorage parses each comma-separated part with
//     strconv.ParseInt as bare MB — a unit suffix (20GB) is a fatal
//     startup error, and the container restart-loops on it.
//
// So the GC attempt uses the bare-MB triple 2000,10000,20480 (reserved /
// min-free / max-used, bounding the builder cache at ~20GB), and any boot
// failure retries once with no flags at all — the plain
// `docker buildx create --driver docker-container` that Coolify and
// Dokploy both ship.
//
// ensure_railpack_builder also spends its first step reconciling stale
// state: a builder container this helper does not know about (fresh
// metadata volume, or one left by an older ephemeral helper) blocks
// buildx create by name, and a known builder whose container died must
// have the corpse removed before bootstrap can recreate it. The state
// volume (the build cache) is deliberately kept in both cases.
func railpackBuilderShellFuncs() string {
	return `ensure_railpack_builder() {
  if ! DOCKER_CONFIG=/root/.docker docker buildx inspect meghify-railpack >/dev/null 2>&1; then
    docker rm -f buildx_buildkit_meghify-railpack0 >/dev/null 2>&1 || true
  elif [ "$(docker inspect -f '{{.State.Running}}' buildx_buildkit_meghify-railpack0 2>/dev/null)" != "true" ]; then
    docker rm -f buildx_buildkit_meghify-railpack0 >/dev/null 2>&1 || true
  fi
  if [ "$1" = "gc" ]; then
    DOCKER_CONFIG=/root/.docker docker buildx create --name meghify-railpack --driver docker-container --buildkitd-flags '--oci-worker-gc=true --oci-worker-gc-keepstorage=2000,10000,20480' 2>/dev/null || true
  else
    DOCKER_CONFIG=/root/.docker docker buildx create --name meghify-railpack --driver docker-container 2>/dev/null || true
  fi
  for attempt in 1 2 3; do
    if DOCKER_CONFIG=/root/.docker docker buildx inspect --bootstrap meghify-railpack >/dev/null 2>&1; then
      return 0
    fi
    sleep 3
  done
  return 1
}
dump_railpack_builder_logs() {
  echo '[!] railpack builder container logs (last 80 lines):'
  docker logs --tail 80 buildx_buildkit_meghify-railpack0 2>&1 || true
}
`
}

// buildNixpacks reproduces Coolify's nixpacks invocation: `nixpacks build
// PATH --out` generates the Dockerfile and the build script without building,
// and the image is then built with a docker invocation Meghify controls. That
// is what makes build-time --add-host entries (the application network's
// containers, so a database a build renders against resolves by name) and
// image labels possible; a plain `nixpacks build` hides its docker build
// inside the binary.
func (p *Pipeline) buildNixpacks(ctx context.Context, sink io.Writer, app *db.Application, build *builder, imageRef string, payload Payload, ctxDir string) error {
	sink.Write([]byte("[2/4] building with nixpacks\n"))
	env, defaulted := p.nixpacksEnv(ctx, app)
	if defaulted != "" {
		sink.Write([]byte("[*] nixpacks node version " + defaulted + " (set NIXPACKS_NODE_VERSION to override)\n"))
	}

	// `--out` saves the generated Dockerfile instead of building it with
	// Docker; `--cache-key` keys the BuildKit cache mounts across deployments.
	args := []string{"build", ctxDir, "--out", ctxDir, "--cache-key", app.ID}
	for _, kv := range env {
		args = append(args, "--env", kv)
	}
	if err := build.run(ctx, append([]string{"nixpacks"}, args...)...); err != nil {
		return fmt.Errorf("nixpacks plan: %w", err)
	}

	// The generated Dockerfile re-declares every build env as ARG + ENV, so the
	// values are exported into the script and referenced by name with
	// --build-arg; nixpacks' own build script does the same.
	script := &strings.Builder{}
	script.WriteString("set -e\n")
	script.WriteString("cd " + shellQuote(ctxDir) + "\n")
	names := make([]string, 0, len(env))
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		if !validEnvName(name) {
			continue
		}
		names = append(names, name)
		script.WriteString("export " + name + "=" + shellQuote(value) + "\n")
	}
	script.WriteString("DOCKER_BUILDKIT=1 docker build --progress=plain -f .nixpacks/Dockerfile -t " + shellQuote(imageRef))
	for _, flag := range p.addHostFlags(ctx, app) {
		script.WriteString(" " + flag)
	}
	for _, label := range sortedLabelFlags(map[string]string{
		"meghify.application": app.ID,
		"meghify.environment": app.EnvironmentID,
	}) {
		script.WriteString(" --label " + label)
	}
	for _, name := range names {
		script.WriteString(" --build-arg " + name)
	}
	if payload.NoCache {
		script.WriteString(" --pull --no-cache")
	}
	script.WriteString(" .\n")
	if err := build.writeFile(ctx, "/workspace/build.sh", script.String()); err != nil {
		return err
	}
	if err := build.run(ctx, "sh", "/workspace/build.sh"); err != nil {
		return fmt.Errorf("nixpacks build: %w", err)
	}
	if build.sandboxed {
		return build.transferImage(ctx, imageRef)
	}
	return nil
}

// nixpacksEnv assembles the `--env` values for a nixpacks build: the
// application's build-time variables, plus a default Node version because
// nixpacks still falls back to the end-of-life Node 18 when package.json has
// no engines field. The application can always override with
// NIXPACKS_NODE_VERSION.
func (p *Pipeline) nixpacksEnv(ctx context.Context, app *db.Application) ([]string, string) {
	buildArgs, err := p.buildArgs(ctx, app)
	if err != nil {
		return nil, ""
	}
	names := make([]string, 0, len(buildArgs))
	for name := range buildArgs {
		if name == "PASS_IMAGE_REF" || !validEnvName(name) {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)

	out := make([]string, 0, len(names)+1)
	defaulted := ""
	for _, name := range names {
		out = append(out, name+"="+*buildArgs[name])
	}
	if _, ok := buildArgs["NIXPACKS_NODE_VERSION"]; !ok && p.defaultNodeVersion != "" {
		out = append(out, "NIXPACKS_NODE_VERSION="+p.defaultNodeVersion)
		defaulted = p.defaultNodeVersion
	}
	return out, defaulted
}

// buildAutoOnHost is the panel-local fallback and needs the buildpack binary
// installed on the host that runs the panel.
func (p *Pipeline) buildAutoOnHost(ctx context.Context, sink io.Writer, app *db.Application, imageRef string) error {
	workspace, err := p.prepareWorkspace(ctx, sink, app)
	if err != nil {
		return err
	}

	binary := "nixpacks"
	if app.BuildPack == db.BuildRailpack {
		binary = "railpack"
	}
	if _, err := exec.LookPath(binary); err != nil {
		return fmt.Errorf("%s is not installed on this node", binary)
	}

	args := []string{"build", ".", "--name", imageRef, "--cache-key", app.ID}
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Dir = workspace
	cmd.Stdout = sink
	cmd.Stderr = sink
	sink.Write([]byte("[2/4] running " + binary + "\n"))
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s build: %w", binary, err)
	}
	return nil
}

// runImage pulls a prebuilt image and releases it.
func (p *Pipeline) runImage(ctx context.Context, sink io.Writer, app *db.Application) error {
	imageRef := app.GitRepository
	if imageRef == "" {
		return fmt.Errorf("applications with build pack %q need gitRepository to hold the image reference", db.BuildImage)
	}
	sink.Write([]byte("[1/4] pulling " + imageRef + "\n"))
	if err := p.client.PullImageRetry(ctx, imageRef, sink); err != nil {
		return err
	}
	return p.release(ctx, sink, app, imageRef)
}

// runCompose deploys a Docker Compose stack through the compose CLI. It runs
// inside the helper container (which carries the compose plugin), falling back
// to the panel host's own compose for installs without a helper. Compose keeps
// the host socket: `docker compose up` creates the application containers on
// the engine that must run them, not inside the build sandbox.
func (p *Pipeline) runCompose(ctx context.Context, sink io.Writer, app *db.Application, payload Payload) error {
	if strings.TrimSpace(app.Dockerfile) == "" {
		return fmt.Errorf("applications with build pack %q must store the compose definition in the dockerfile field", db.BuildCompose)
	}

	if err := p.composeInHelper(ctx, sink, app, payload); err != nil {
		if !errors.Is(err, errHelperUnavailable) {
			return err
		}
		return p.composeOnHost(ctx, sink, app)
	}
	return nil
}

func (p *Pipeline) composeInHelper(ctx context.Context, sink io.Writer, app *db.Application, payload Payload) error {
	build, err := p.newBuilder(ctx, sink, app, "", payload.DeploymentID, true)
	if err != nil {
		return err
	}
	defer build.close(ctx)

	sink.Write([]byte("[1/2] applying compose stack\n"))
	if err := build.writeFile(ctx, "/workspace/compose.yaml", app.Dockerfile); err != nil {
		return err
	}
	command := "cd /workspace && docker compose -p " + shellQuote(ComposeProjectName(app)) +
		" -f /workspace/compose.yaml up -d --remove-orphans"
	if err := build.run(ctx, "sh", "-c", command); err != nil {
		return fmt.Errorf("compose up: %w", err)
	}
	sink.Write([]byte("[ok] compose stack applied\n"))
	return nil
}

func (p *Pipeline) composeOnHost(ctx context.Context, sink io.Writer, app *db.Application) error {
	workspace, err := p.prepareWorkspace(ctx, sink, app)
	if err != nil {
		return err
	}

	composePath := filepath.Join(workspace, "meghify-compose.yaml")
	if err := os.WriteFile(composePath, []byte(app.Dockerfile), 0o644); err != nil {
		return err
	}

	cmd := exec.CommandContext(ctx, "docker", "compose", "-p", ComposeProjectName(app), "-f", composePath, "up", "-d", "--remove-orphans")
	cmd.Dir = workspace
	cmd.Stdout = sink
	cmd.Stderr = sink
	sink.Write([]byte("[1/3] applying compose stack\n"))
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("compose up: %w", err)
	}
	sink.Write([]byte("[ok] compose stack applied\n"))
	return nil
}

// release starts the new container and retires the previous one only after the
// replacement is healthy. The new container is created under a temporary name
// (the previous one still owns the final name), then renamed once the old
// container is gone — the same rolling pattern, and what makes
// redeploys work.
func (p *Pipeline) release(ctx context.Context, sink io.Writer, app *db.Application, imageRef string) error {
	runtimeEnv, err := p.envList(ctx, app.ID, false)
	if err != nil {
		return err
	}
	runtimeEnv = withDefaultPort(runtimeEnv, app.Port)

	domains, err := p.store.Applications.DomainsByApplication(ctx, app.ID)
	if err != nil {
		return err
	}

	volumes, err := p.store.Applications.VolumesByTarget(ctx, db.TargetApplication, app.ID)
	if err != nil {
		return err
	}

	if len(domains) > 0 {
		addresses := make([]string, 0, len(domains))
		for _, domain := range domains {
			scheme := "https"
			if !domain.TLSEnabled {
				scheme = "http"
			}
			addresses = append(addresses, scheme+"://"+domain.Host)
		}
		sink.Write([]byte("[*] domains: " + strings.Join(addresses, ", ") + "\n"))
	}

	// The app's private network must exist before the container is created:
	// the create call attaches it. Every app also joins the shared panel
	// network so panel-managed resources such as S3 storages are reachable by
	// their stable container name even when the app has no public domain; the
	// reverse proxy uses the same network for domain routing.
	if _, err := p.client.EnsureNetwork(ctx, networkName(app), false); err != nil {
		return fmt.Errorf("ensure network: %w", err)
	}
	if _, err := p.client.EnsureNetwork(ctx, proxyNetwork, false); err != nil {
		return fmt.Errorf("ensure shared network: %w", err)
	}
	networks := []string{networkName(app), proxyNetwork}
	if len(domains) > 0 && p.proxyImage != "" {
		if err := p.ensureProxy(ctx, sink); err != nil {
			sink.Write([]byte("[!] proxy unavailable, domain routing may not work: " + err.Error() + "\n"))
		}
		// Domain routing is file-based: the snapshot is pushed before the
		// release so it is live the moment the swap happens, and it stays
		// correct on either outcome — the route addresses the container's
		// stable name, which both a completed release and a revert keep.
		if err := p.routeUpload(ctx, app, domains); err != nil {
			sink.Write([]byte("[!] route upload failed: " + err.Error() + "\n"))
		}
	}

	// Find the live container once; the replacement is created under a
	// temporary name, so this lookup only ever sees the previous one.
	previous, err := p.client.ContainerByName(ctx, ContainerName(app))
	if err != nil {
		sink.Write([]byte("[!] could not inspect previous container: " + err.Error() + "\n"))
		previous = nil
	}
	if app.PreDeployCommand != "" && previous != nil {
		sink.Write([]byte("[*] pre-deployment: " + app.PreDeployCommand + "\n"))
		if err := p.runContainerCommand(ctx, sink, previous.ID, app.PreDeployCommand); err != nil {
			return fmt.Errorf("pre-deployment command failed: %w", err)
		}
	}

	sink.Write([]byte("[4/4] creating container\n"))
	ports := map[int]int{app.Port: 0}
	publishedPorts := false
	if mappings, err := parseMappings(app.PortMappings); err != nil {
		sink.Write([]byte("[!] ignoring port mappings: " + err.Error() + "\n"))
	} else {
		for containerPort, hostPort := range mappings {
			ports[containerPort] = hostPort
			publishedPorts = true
		}
	}
	containerID, err := p.client.CreateContainer(ctx, &docker.ContainerSpec{
		Name:  fmt.Sprintf("%s-%d", ContainerName(app), time.Now().Unix()),
		Image: imageRef,
		Env:   runtimeEnv,
		// Routing metadata only: routers come from the proxy's dynamic
		// files, which is what makes domain edits hot (dynamic.go).
		Labels: map[string]string{
			"meghify.application": app.ID,
			"meghify.environment": app.EnvironmentID,
			"meghify.port":        fmt.Sprint(app.Port),
		},
		Ports:             ports,
		Exposed:           []int{app.Port},
		Volumes:           toMounts(volumes),
		Networks:          networks,
		RestartPolicy:     "unless-stopped",
		HealthCheck:       healthCheckFor(app),
		MemoryLimit:       app.MemoryLimit,
		CPULimit:          app.CPULimit,
		CPUShares:         specCPUShares(app.CPUShares),
		CpusetCpus:        app.CpusetCpus,
		MemoryReservation: app.MemoryReservationBytes,
		MemorySwap:        app.MemorySwapBytes,
		Swappiness:        specSwappiness(app.Swappiness),
	})
	if err != nil {
		return err
	}

	// Panel-stored file mounts are copied in now that the container exists
	// but before it starts; a failure aborts this release cleanly.
	if err := p.applyFileMounts(ctx, sink, containerID, volumes); err != nil {
		p.client.RemoveContainer(ctx, containerID)
		return err
	}

	// Host ports cannot be bound twice, so an application that publishes one
	// must retire the old container before the replacement starts. Everything
	// else swaps without downtime: start and health-check first, retire after.
	if publishedPorts && previous != nil {
		sink.Write([]byte("[ok] releasing published ports from the previous container\n"))
		p.client.StopContainer(ctx, previous.ID, 20*time.Second)
		p.client.RemoveContainer(ctx, previous.ID)
		previous = nil
	}

	sink.Write([]byte("[4/4] starting container " + shortID(containerID) + "\n"))
	if err := p.client.StartContainer(ctx, containerID); err != nil {
		p.client.RemoveContainer(ctx, containerID)
		return fmt.Errorf("start container: %w", err)
	}

	revert := func(err error) error {
		sink.Write([]byte("[!] container did not survive the release, keeping the previous deployment\n"))
		p.dumpContainerLogs(ctx, sink, containerID)
		p.client.StopContainer(ctx, containerID, 10*time.Second)
		p.client.RemoveContainer(ctx, containerID)
		return err
	}

	if app.HealthCheck != "" {
		if err := p.waitHealthy(ctx, containerID, 90*time.Second, sink); err != nil {
			sink.Write([]byte("[!] health check failed\n"))
			return revert(err)
		}
		sink.Write([]byte("[ok] container is healthy\n"))
	} else if err := p.confirmStartup(ctx, sink, containerID); err != nil {
		return revert(err)
	} else {
		sink.Write([]byte("[ok] container survived the release window\n"))
	}

	if previous != nil && previous.ID != containerID {
		sink.Write([]byte("[ok] retiring previous container\n"))
		p.client.StopContainer(ctx, previous.ID, 20*time.Second)
		p.client.RemoveContainer(ctx, previous.ID)
	}

	// Only one container may carry the application's name; the new one takes
	// it after the old one is gone.
	if err := p.client.RenameContainer(ctx, containerID, ContainerName(app)); err != nil {
		sink.Write([]byte("[!] could not rename container: " + err.Error() + "\n"))
	}

	if app.PostDeployCommand != "" {
		sink.Write([]byte("[*] post-deployment: " + app.PostDeployCommand + "\n"))
		if err := p.runContainerCommand(ctx, sink, containerID, app.PostDeployCommand); err != nil {
			return fmt.Errorf("post-deployment command failed: %w", err)
		}
	}

	p.store.Applications.PatchApplicationImage(ctx, app.ID, imageRef)
	p.store.Applications.PatchApplicationStatus(ctx, app.ID, db.StatusRunning)

	// Every build tags a fresh stamp, so the repository grows forever without
	// a trim: drop everything beyond the configured retention count (the
	// engine refuses images a running container still uses, which is the
	// safety valve here).
	p.trimReleaseImages(ctx, sink, app, imageRef)
	// The cache bound is otherwise enforced only by the GC job; a busy build
	// can push the cache past it between two passes.
	p.boundBuildCache(ctx, sink)
	return nil
}

// specCPUShares converts the stored CPU-weight setting (0 = engine default)
// for a container spec.
func specCPUShares(v int64) int64 {
	if v < 0 {
		return 0
	}
	return v
}

// specSwappiness converts the stored swappiness (-1 = unset) for a spec.
func specSwappiness(v int64) *int64 {
	if v < 0 {
		return nil
	}
	value := v
	return &value
}

// trimReleaseImages prunes old tagged releases of the application's
// repository right after a successful release. Best effort: a busy engine or
// an in-use image skips the pass, and the hourly GC job re-checks anyway.
func (p *Pipeline) trimReleaseImages(ctx context.Context, sink io.Writer, app *db.Application, current string) {
	if p.client == nil {
		return
	}
	keep := p.imageKeep
	if keep < 1 {
		keep = 1
	}
	// Stopped containers from interrupted earlier releases still reference
	// their images, and the engine refuses to delete an image any container
	// was created from — retention alone can never reclaim those. This
	// release just retired its predecessor, so any other stopped container
	// carrying this application's label is a leftover: remove it before
	// pruning. Running containers (the new release) are never touched.
	if containers, err := p.client.ListContainers(ctx, "meghify.application", app.ID); err == nil {
		removed := 0
		for _, c := range containers {
			if c.State == "running" {
				continue
			}
			if err := p.client.RemoveContainer(ctx, c.ID); err == nil {
				removed++
			}
		}
		if removed > 0 {
			sink.Write([]byte(fmt.Sprintf("[ok] removed %d stale stopped container(s) of %s\n", removed, app.Name)))
		}
	}
	reclaimed, removed, err := p.client.PruneManagedImages(ctx, docker.RepoOf(current), keep, map[string]struct{}{current: {}})
	if err != nil || removed == 0 {
		return
	}
	sink.Write([]byte(fmt.Sprintf("[ok] trimmed %d old image(s) of %s (~%s reclaimed)\n",
		removed, app.Name, formatBytes(reclaimed))))
}

// boundBuildCache pulls the build cache back under BUILD_CACHE_KEEP right
// after a release, on the engine and inside the sandbox. The most recent
// cache records — the ones a follow-up build reuses — survive a prune, so
// this costs a short pause, not the warm cache. Best effort: failures fall
// back to the GC job.
func (p *Pipeline) boundBuildCache(ctx context.Context, sink io.Writer) {
	keep := p.effectiveCacheKeep(ctx)
	if p.client == nil || keep <= 0 {
		return
	}
	var reclaimed int64
	if bytes, err := p.client.BuildCachePruneKeep(ctx, keep); err == nil {
		reclaimed += bytes
	}
	if bytes, _, err := PruneSandbox(ctx, p.client, keep); err == nil {
		reclaimed += bytes
	}
	// Trimming a few megabytes is noise; the hourly GC job runs the pass
	// regardless.
	if reclaimed > 64<<20 {
		sink.Write([]byte(fmt.Sprintf("[ok] build cache bounded to %s (~%s reclaimed)\n",
			formatBytes(keep), formatBytes(reclaimed))))
	}
}

// runContainerCommand executes a shell command inside a container and streams
// its output to the deployment log. The copy is context-aware so a canceled
// deployment does not block on a running command.
func (p *Pipeline) runContainerCommand(ctx context.Context, sink io.Writer, containerID, command string) error {
	result, err := p.client.RunExec(ctx, containerID, []string{"sh", "-c", command}, nil)
	if err != nil {
		return err
	}
	copyDone := make(chan error, 1)
	go func() {
		_, copyErr := io.Copy(sink, result.Output)
		result.Output.Close()
		copyDone <- copyErr
	}()
	select {
	case copyErr := <-copyDone:
		if copyErr != nil {
			return copyErr
		}
	case <-ctx.Done():
		result.Output.Close()
		<-copyDone
		return ctx.Err()
	}
	code, err := result.Wait(ctx)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("command exited with code %d", code)
	}
	return nil
}

// parseMappings splits the stored "host:container" list into the container →
// host map the container spec expects. Entries are validated on write; a
// malformed leftover is skipped with a warning in the deployment log.
func parseMappings(raw string) (map[int]int, error) {
	mappings := map[int]int{}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return mappings, nil
	}
	for _, entry := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' }) {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		hostRaw, containerRaw, found := strings.Cut(entry, ":")
		if !found {
			return nil, fmt.Errorf("port mapping %q is not hostPort:containerPort", entry)
		}
		host, hostErr := strconv.Atoi(strings.TrimSpace(hostRaw))
		container, containerErr := strconv.Atoi(strings.TrimSpace(containerRaw))
		if hostErr != nil || containerErr != nil || host < 1 || host > 65535 || container < 1 || container > 65535 {
			return nil, fmt.Errorf("port mapping %q has ports outside 1-65535", entry)
		}
		mappings[container] = host
	}
	return mappings, nil
}

// confirmStartup gives a container without a health check a short window
// against the most common release failure: the image starts and dies
// immediately (a missing environment variable, an OOM kill, a broken start
// command, a crash loop from restart policy). Deploying a dead container
// would report success while the domain answers the proxy's bare "404 page
// not found" — Coolify and Dokploy both fail the deployment instead.
func (p *Pipeline) confirmStartup(ctx context.Context, sink io.Writer, containerID string) error {
	deadline := time.Now().Add(10 * time.Second)
	for {
		info, err := p.client.InspectContainer(ctx, containerID)
		if err != nil {
			return err
		}
		if info.State != nil {
			status := info.State.Status
			restarting := info.RestartCount > 0 || status == "restarting"
			if status == "exited" || status == "dead" || restarting {
				reason := status
				if restarting {
					reason = fmt.Sprintf("restart loop (%d restarts in the startup window)", info.RestartCount)
				}
				if info.State.OOMKilled {
					reason += "; killed because its memory limit was reached"
				}
				return fmt.Errorf("container failed to start (%s)", reason)
			}
		}
		if time.Now().After(deadline) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// dumpContainerLogs copies the container's recent output into the deployment
// log, so a failed release shows why the process died without a second trip
// to the server shell.
func (p *Pipeline) dumpContainerLogs(ctx context.Context, sink io.Writer, containerID string) {
	logs, err := p.client.TailContainerLogs(ctx, containerID, "80", 12*1024)
	if err != nil || strings.TrimSpace(logs) == "" {
		sink.Write([]byte("[!] the container left no output\n"))
		return
	}
	sink.Write([]byte("[container output]\n" + logs + "\n\n"))
}

// waitHealthy polls a container until its healthcheck reports healthy.
func (p *Pipeline) waitHealthy(ctx context.Context, containerID string, timeout time.Duration, sink io.Writer) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		info, err := p.client.InspectContainer(ctx, containerID)
		if err != nil {
			return err
		}
		if info.State == nil {
			return fmt.Errorf("container vanished during start")
		}
		if info.State.Health != nil {
			switch info.State.Health.Status {
			case "healthy":
				return nil
			case "unhealthy":
				return fmt.Errorf("container health check reported unhealthy")
			}
		} else if info.State.Running {
			// No healthcheck configured: a running container is good enough.
			return nil
		}
		time.Sleep(time.Second)
	}
	return fmt.Errorf("container did not become healthy within %s", timeout)
}

// prepareWorkspace clones or refreshes the application's source tree and
// returns the directory that the build context should be sent from.
func (p *Pipeline) prepareWorkspace(ctx context.Context, sink io.Writer, app *db.Application) (string, error) {
	root := filepath.Join(p.dataDir, "workspaces", app.ID)
	// JoinRelative rejects absolute paths, drive letters and ".." components a
	// second time even though the API validates them: this value reaches
	// os.RemoveAll and must never be trusted just because it came from a row.
	workdir, err := JoinRelative(filepath.Join(root, "source"), app.BaseDirectory)
	if err != nil {
		return "", fmt.Errorf("base directory: %w", err)
	}

	if app.GitRepository == "" {
		// Image deployments have no source; build from an empty directory.
		if err := os.MkdirAll(filepath.Join(workdir, ".stub"), 0o755); err != nil {
			return "", err
		}
		return workdir, nil
	}

	if _, err := os.Stat(workdir); os.IsNotExist(err) {
		sink.Write([]byte("[0/4] cloning " + app.GitRepository + " (" + app.GitBranch + ")\n"))
		if err := p.gitClone(ctx, sink, app, workdir); err != nil {
			return "", err
		}
	} else {
		sink.Write([]byte("[0/4] updating source\n"))
		if err := p.gitFetch(ctx, sink, app, workdir); err != nil {
			sink.Write([]byte("[!] fetch failed, recloning\n"))
			os.RemoveAll(workdir)
			if err := p.gitClone(ctx, sink, app, workdir); err != nil {
				return "", err
			}
		}
	}

	// Build in a copy so a failed run cannot corrupt the cache.
	staging := filepath.Join(root, "build")
	os.RemoveAll(staging)
	if err := copyDir(workdir, staging); err != nil {
		return "", fmt.Errorf("stage build context: %w", err)
	}
	return staging, nil
}

func (p *Pipeline) gitClone(ctx context.Context, sink io.Writer, app *db.Application, workdir string) error {
	if err := os.MkdirAll(filepath.Dir(workdir), 0o755); err != nil {
		return err
	}
	clone, secret, err := p.cloneURL(app)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "git", "clone", "--depth", "1",
		"--branch", valueOrDefault(app.GitBranch, "main"), clone, workdir)
	out, flush := redactedWriter(sink, secret)
	cmd.Stdout, cmd.Stderr = out, out
	err = cmd.Run()
	flush()
	if err != nil {
		return err
	}
	// The credential was minted for this clone and expires within the hour.
	// Keep it out of .git/config so a later fetch cannot pick up a stale token.
	if clone != app.GitRepository {
		scrub := exec.CommandContext(ctx, "git", "remote", "set-url", "origin", app.GitRepository)
		scrub.Dir = workdir
		scrub.Stdout, scrub.Stderr = sink, sink
		if err := scrub.Run(); err != nil {
			sink.Write([]byte("[!] could not strip credentials from origin\n"))
		}
	}
	return nil
}

func (p *Pipeline) gitFetch(ctx context.Context, sink io.Writer, app *db.Application, workdir string) error {
	remote, secret, err := p.cloneURL(app)
	if err != nil {
		return err
	}
	fetch := exec.CommandContext(ctx, "git", "fetch", "--depth", "1", remote, valueOrDefault(app.GitBranch, "main"))
	fetch.Dir = workdir
	out, flush := redactedWriter(sink, secret)
	fetch.Stdout, fetch.Stderr = out, out
	err = fetch.Run()
	flush()
	if err != nil {
		return err
	}

	reset := exec.CommandContext(ctx, "git", "reset", "--hard", "FETCH_HEAD")
	reset.Dir = workdir
	reset.Stdout, reset.Stderr = sink, sink
	return reset.Run()
}

// redactedWriter wraps a sink so a credential embedded in command output is
// never written to the deployment log. The returned flush must be called after
// the command finishes.
func redactedWriter(sink io.Writer, secret string) (io.Writer, func()) {
	if secret == "" {
		return sink, func() {}
	}
	redactor := &redactWriter{w: sink, secret: secret}
	return redactor, redactor.Flush
}

// cloneURL injects credentials for private repositories. The credential is
// minted fresh for every git operation: GitHub App installation tokens live for
// one hour, so a token embedded at clone time would be expired by the next
// deployment. The secret is returned separately so it can be redacted from
// logs.
func (p *Pipeline) cloneURL(app *db.Application) (clone, secret string, err error) {
	if p.git == nil {
		return app.GitRepository, "", nil
	}
	user, token, err := p.git(app)
	if err != nil {
		return "", "", err
	}
	if token == "" {
		return app.GitRepository, "", nil
	}
	if !strings.Contains(app.GitRepository, "://") {
		return fmt.Sprintf("https://%s:%s@%s", user, token, app.GitRepository), token, nil
	}
	return strings.Replace(app.GitRepository, "://", "://"+user+":"+token+"@", 1), token, nil
}

// builderContextDir is where the build runs inside the helper: the repository
// root, or the configured base directory inside it.
func builderContextDir(app *db.Application) string {
	base, err := CleanRelativePath(app.BaseDirectory, true)
	if err != nil || base == "" {
		return "/workspace/src"
	}
	return "/workspace/src/" + base
}

// validEnvName reports whether a name can be exported in a shell script and is
// accepted by --build-arg.
func validEnvName(name string) bool {
	if name == "" {
		return false
	}
	for index, r := range name {
		switch {
		case r == '_' || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z'):
		case r >= '0' && r <= '9' && index > 0:
		default:
			return false
		}
	}
	return true
}

// imageReference computes the tag used for a build.
func (p *Pipeline) imageReference(app *db.Application) string {
	registry := strings.TrimSuffix(p.registry.URL, "/")
	if registry == "" {
		registry = "meghify.local"
	}
	short := shortID(app.ID)
	if len(short) > 8 {
		short = short[:8]
	}
	return fmt.Sprintf("%s/%s:%s-%d", registry, sanitizeName(app.Name), short, time.Now().Unix())
}

// registryAuthHeader builds the X-Registry-Auth payload for a push.
func (p *Pipeline) registryAuthHeader() string {
	if p.registry.User == "" {
		return ""
	}
	payload, _ := json.Marshal(map[string]string{
		"username": p.registry.User,
		"password": p.registry.Pass,
	})
	return base64.URLEncoding.EncodeToString(payload)
}

// buildArgs assembles the image build argument list.
func (p *Pipeline) buildArgs(ctx context.Context, app *db.Application) (map[string]*string, error) {
	vars, err := p.envList(ctx, app.ID, true)
	if err != nil {
		return nil, err
	}
	out := make(map[string]*string, len(vars)+1)
	for _, kv := range vars {
		parts := strings.SplitN(kv, "=", 2)
		if len(parts) != 2 {
			continue
		}
		value := parts[1]
		out[parts[0]] = &value
	}
	ref := p.imageReference(app)
	out["PASS_IMAGE_REF"] = &ref
	return out, nil
}

// withDefaultPort supplies PORT to the runtime unless the application defines
// it itself. The container port is the panel's contract with the proxy; many
// runtimes (Node, Next.js, Rails, .NET and others) listen on PORT, so passing
// the same value through keeps the process and the route in sync instead of
// deploying successfully onto a port nothing listens on.
func withDefaultPort(env []string, port int) []string {
	if port <= 0 {
		return env
	}
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		if strings.TrimSpace(name) == "PORT" {
			return env
		}
	}
	return append(env, "PORT="+strconv.Itoa(port))
}

// envList returns KEY=VALUE entries for a resource. When buildOnly is true only
// build-time variables are returned.
func (p *Pipeline) envList(ctx context.Context, targetID string, buildOnly bool) ([]string, error) {
	vars, err := p.store.Applications.EnvVarsByTarget(ctx, db.TargetApplication, targetID)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(vars))
	for _, v := range vars {
		if buildOnly != v.IsBuild {
			continue
		}
		plain, err := p.secrets.Decrypt(v.ValueEnc)
		if err != nil {
			return nil, fmt.Errorf("decrypt %s: %w", v.Key, err)
		}
		out = append(out, v.Key+"="+plain)
	}
	return out, nil
}

// toMounts converts stored volume records into container mounts. Named
// volumes and host bind mounts ride the create spec; file mounts are
// panel-stored content applied separately after create (applyFileMounts),
// because the content must not depend on a path existing on the engine host.
func toMounts(volumes []*db.Volume) []docker.Mount {
	out := make([]docker.Mount, 0, len(volumes))
	for _, v := range volumes {
		switch v.Kind {
		case db.VolumeKindFile:
			continue
		case db.VolumeKindHostFile, db.VolumeKindHostDir:
			out = append(out, docker.Mount{Source: v.SourcePath, Target: v.MountPath, ReadOnly: v.ReadOnly})
		default:
			out = append(out, docker.Mount{Source: VolumeName(v.ID), Target: v.MountPath, ReadOnly: v.ReadOnly})
		}
	}
	return out
}

// applyFileMounts copies each panel-stored file mount into the freshly
// created container, before it starts. A failure aborts the release: a
// missing config file should fail loudly here, not as a crash-looping app.
func (p *Pipeline) applyFileMounts(ctx context.Context, sink io.Writer, containerID string, volumes []*db.Volume) error {
	for _, v := range volumes {
		if v.Kind != db.VolumeKindFile {
			continue
		}
		mode := os.FileMode(0o644)
		if v.ReadOnly {
			mode = 0o444
		}
		sink.Write([]byte(fmt.Sprintf("[*] file mount %s (%d bytes)\n", v.MountPath, len(v.FileContent))))
		dir := path.Dir(v.MountPath)
		if err := p.client.CopyFileToContainer(ctx, containerID, dir, path.Base(v.MountPath), []byte(v.FileContent), mode); err != nil {
			return fmt.Errorf("file mount %s: %w", v.MountPath, err)
		}
	}
	return nil
}

// VolumeName is the stable engine-side name for a volume record. Deriving it
// from the record ID rather than the display name prevents collisions and keeps
// it stable across renames.
func VolumeName(volumeID string) string {
	return "meghify-vol-" + strings.ToLower(strings.TrimSpace(volumeID))
}

// domainPath normalises the router's path prefix.
func domainPath(domain *db.Domain) string {
	path := strings.TrimSpace(domain.Path)
	if path == "" {
		return "/"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return path
}

func healthCheckFor(app *db.Application) *container.HealthConfig {
	if app.HealthCheck == "" {
		return nil
	}
	target := "http://127.0.0.1:" + fmt.Sprint(app.Port) + app.HealthCheck
	return &container.HealthConfig{
		Test:        []string{"CMD-SHELL", "curl -fsS " + shellQuote(target) + " || exit 1"},
		Interval:    15 * time.Second,
		Timeout:     5 * time.Second,
		Retries:     3,
		StartPeriod: 20 * time.Second,
	}
}

// valueOrDefault returns def when s is zero or whitespace.
func valueOrDefault[T int | string](value T, def T) T {
	var zero T
	switch any(value).(type) {
	case string:
		if strings.TrimSpace(any(value).(string)) == "" {
			return def
		}
	default:
		if value == zero {
			return def
		}
	}
	return value
}

// copyDir recursively copies a directory tree.
func copyDir(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		switch {
		case info.IsDir():
			return os.MkdirAll(target, info.Mode().Perm())
		case info.Mode().IsRegular():
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			return copyFile(path, target, info.Mode())
		default:
			return nil
		}
	})
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode.Perm())
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}
