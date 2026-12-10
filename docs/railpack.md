# Railpack Builds

Railpack is Railway's successor to Nixpacks. It detects your application's
language and framework from the codebase, installs dependencies with
[native builders](https://railpack.com/languages/node/) (no Nix store), and
produces a container image through Docker BuildKit — smaller base images and
much better rebuild caching than Nixpacks.

In Meghify, Railpack is the **default build pack for auto-detected
applications** (Git-based apps). It can build server applications and
frontend applications that produce static files.

> [!NOTE]
> **Two-step by design.** Meghify runs `railpack prepare` to generate the
> build plan, then owns the `docker buildx build` itself — the same
> architecture Coolify and Dokploy use. That is what makes panel labels,
> build-time `--add-host` entries, secret mounts and controlled caching
> possible; the one-step `railpack build` CLI hides all of them.

## At a glance

| | Railpack in Meghify |
|---|---|
| **Select it** | Build strategy **Railpack** on the application (default for new auto-detect apps) |
| **Runs where** | Build helper container → isolated [build sandbox](deployments.md#the-build-sandbox) → host engine |
| **Bundled version** | Pinned in the helper image; frontend image always matches (see [Version pairing](#bundled-version--builder-lifecycle)) |
| **Config file** | `railpack.json` in the repository (auto-discovered) |
| **Command overrides** | Install / Build / Start fields on the Build & deploy card |
| **Fallbacks** | Automatic SPA recovery → one-step CLI build → Nixpacks on arm/v7 |

---

## Deploy with Railpack

1. **Create the application** from a Git repository (public, deploy key, or
   GitHub App) and pick a branch.
2. **Select Railpack** as the build strategy — either at creation (it is the
   auto-detect default) or later under **Build & deploy** on the General page.
3. **Set the Base directory** to the folder Railpack should inspect: `/` for
   the repo root, or e.g. `/apps/api` in a monorepo.
4. **(Optional) Override commands** — leave Install/Build/Start empty for
   auto-detection, or fill them in when detection is wrong (see
   [Command overrides](#command-overrides)).
5. **Add build-time environment variables** marked *available during build*
   (see [Environment variables](#environment-variables)). `RAILPACK_*`
   variables configure Railpack itself.
6. **Deploy** and read the log: it prints the detected provider, packages,
   steps and deploy command before anything builds.

> [!IMPORTANT]
> **Railpack requires Docker Buildx.** It is bundled in the Meghify helper
> image; every deployment preflights it and fails with a clear message if
> the plugin is missing — pull the current helper image (redeploying does
> this automatically) and retry.

---

## How a build runs

```text
clone ─► preflight ─► railpack prepare ─► builder boot ─► frontend build
                                                              │
                              transfer image ◄── (SPA recovery / one-step fallback, if needed)
```

| Stage | What happens |
|---|---|
| **Preflight** | Railpack binary + `docker buildx version` must answer in the helper. No Railpack binary (arm/v7) → automatic Nixpacks fallback. |
| **Prepare** | `railpack prepare <base-directory>` detects the stack and writes `railpack-plan.json`. Build variables register as secret *names*; values arrive later as BuildKit secrets. A repo `railpack.json` is honored automatically. |
| **Builder boot** | The persistent `meghify-railpack` docker-container builder inside the sandbox is health-checked (`inspect --bootstrap`) before building; on failure its container logs are dumped into the deployment log and a plain builder is retried. |
| **Frontend build** | `docker buildx build --builder meghify-railpack --network host --load` through the version-matched `railpack-frontend` image, with panel labels, `--add-host` entries for the app network, one `--secret` per build variable, the application cache key, a secrets hash, and `--no-cache` on forced rebuilds. |
| **Static-plan recovery** | If a static (Caddy) plan was generated but the build produced no output directory, Meghify re-plans once as a server deployment — see [Static sites](#static-sites--spa-detection). |
| **One-step fallback** | Last resort: the `railpack build` CLI against a freshly booted builder (builder logs dumped first). Loses panel labels/`--add-host` for that build only. |
| **Transfer** | The image is copied from the sandbox to the host engine and released like any other build; the builder and its cache persist for the next deploy. |

The deep implementation notes — GC flag forms, stale-builder
reconciliation, metadata persistence, cache bounding — live in
[How Railpack builds work in Meghify](deployments.md#how-railpack-builds-work-in-meghify).

---

## Bundled version & builder lifecycle

| Component | Value | Notes |
|---|---|---|
| Railpack CLI | Pinned per release in `helper/Dockerfile` (`RAILPACK_VERSION`) | Ships inside the helper image; also exported as an environment variable |
| Frontend image | `ghcr.io/railwayapp/railpack-frontend:v<same version>` | GHCR tags carry the `v` prefix; the tag is composed from the helper's pinned version, never guessed |
| Builder | `meghify-railpack` (docker-container driver) | Lives in the build sandbox daemon, reused across deploys |
| Builder metadata | `meghify-buildx-config` volume (`/root/.docker/buildx`) | Persists across the ephemeral per-deploy helpers — the same trick Coolify uses with the host's `~/.docker/buildx` |

> [!WARNING]
> **Version pairing is load-bearing.** The plan a CLI writes must be
> executed by the frontend of the *same* version. If you pin a custom
> helper image, keep its Railpack CLI and the frontend tag in step, or
> builds fail at `resolve image config … railpack-frontend:<tag>: not found`.

The builder is intentionally long-lived: its cache (npm layers, Mise
installs, intermediate images) is what makes rebuilds fast. It is bounded
two ways — buildkitd GC flags cap it at ~20 GB internally, and sandbox
cleanup prunes it back to `BUILD_CACHE_KEEP` (auto-sized by node RAM, up to
8g) after every
release. When the sandbox goes idle it is stopped entirely, releasing its
RAM; the next build starts it again. An idle builder/sandbox is expected —
it does not mean the last deployment failed.

> [!TIP]
> **Watching disk?** The sandbox storage volume (`meghify-build-cache`) holds
> both build caches and pulled base images. Press **Free up space** on the
> dashboard (or set a smaller `BUILD_CACHE_KEEP`) to prune it back to the
> configured ceiling; the next build simply re-downloads what it needs.

---

## Command overrides

Leave the command fields empty and Railpack auto-detects install, build and
start commands from your manifests (`package.json` scripts, etc.). Override
only when detection is wrong or your codebase needs a custom command:

| Panel field (Build & deploy card) | Railpack variable | Replaces |
|---|---|---|
| Install command | `RAILPACK_INSTALL_CMD` | Detected dependency installation |
| Build command | `RAILPACK_BUILD_CMD` | Detected build step |
| Start command | `RAILPACK_START_CMD` | Container start command |

Precedence: **panel fields → same-named build variables → auto-detection**.
A custom start command also counts as one in Railpack's detection, which
disables SPA handling (a server-started app is never planned as a static
site).

For richer control — extra packages, custom steps, cache definitions — use
a repository `railpack.json` instead; `prepare` discovers it automatically
in the base directory:

```jsonc
{
  "$schema": "https://schema.railpack.com",
  "packages": { "node": "22" },
  "steps": {
    "install": { "commands": ["npm install"] },
    "build": { "commands": ["npm run build"] }
  },
  "deploy": { "startCommand": "node dist/index.js" }
}
```

See Railpack's [configuration-file reference](https://railpack.com/config/file/)
for steps, layers, caches and provider forcing.

---

## Static sites & SPA detection

Railpack can serve statically built frontends itself: when it detects a
static output (Vite, Astro, CRA, Angular, React Router, Expo — and Next.js
with `output: 'export'`), the plan deploys a **Caddy** container serving the
output directory. No panel site-type setting is needed; the plan *is* the
static site.

> [!WARNING]
> **Next.js detection is a regex.** Railpack looks for the text
> `output: 'export'` anywhere in `next.config.*` — including conditional
> forms (`output: process.env.X ? 'export' : undefined`) on apps that
> actually build as *servers*. Such an app gets a static plan whose final
> `copy /app/out` step fails, because a server build never creates `out/`.

Meghify defends on two levels:

1. **Up-front pre-check.** A Next.js app with API routes (`app/api`,
   `pages/api`, also under `src/`) or middleware can never be a pure
   static export, so SPA mode is disabled before the first prepare
   (`RAILPACK_NO_SPA=1`) and no doomed static build runs. Look for
   `Next.js server features detected …` in the deployment log.
2. **Post-failure recovery.** If a static plan still fails without an
   output directory, Meghify re-plans once as a server deployment.

You can also decide directly:

| Variable | Effect |
|---|---|
| `RAILPACK_NO_SPA=1` | Never plan this app as a static site |
| `RAILPACK_SPA_OUTPUT_DIR=<dir>` | Force static mode serving `<dir>` (also opts out of the automatic recovery — the plan is then deliberate) |

---

## Environment variables

Add Railpack variables under **Environment Variables** with the *build-time*
scope. These configure Railpack itself (passed to `prepare`):

| Variable | Purpose |
|---|---|
| `RAILPACK_INSTALL_CMD` / `RAILPACK_BUILD_CMD` / `RAILPACK_START_CMD` | Override detected install/build/start commands (prefer the panel fields) |
| `RAILPACK_NO_SPA` | Disable static-site (SPA) handling |
| `RAILPACK_SPA_OUTPUT_DIR` | Force SPA mode with this output directory |
| `RAILPACK_PACKAGES` | Extra [Mise](https://mise.jdx.dev) packages, space-separated `package[@version]` |
| `RAILPACK_BUILD_APT_PACKAGES` | Extra apt packages in the build environment |
| `RAILPACK_DEPLOY_APT_PACKAGES` | Extra apt packages in the final image |
| `RAILPACK_DISABLE_CACHES` | Disable named BuildKit caches, or `*` for all |
| `RAILPACK_NODE_VERSION` | Pin the Node version (Node provider) |

Full upstream list: [Railpack environment variables](https://railpack.com/config/environment-variables/).

> [!CAUTION]
> **Reserved Docker variables are filtered.** Build variables named
> `DOCKER_HOST`, `DOCKER_CONFIG`, `BUILDKIT_HOST`, `BUILDX_CONFIG`,
> `DOCKER_CONTEXT`, `DOCKER_BUILDKIT`, `DOCKER_CERT_PATH`, `DOCKER_TLS`,
> `DOCKER_TLS_VERIFY`, `DOCKER_API_VERSION` or `BUILDX_BUILDER` never reach
> the Railpack build environment — exported into the build script they
> would redirect the docker CLI/buildx away from the sandbox builder
> (the same filter Coolify applies).

How ordinary build variables flow: their *names* are registered in the plan
by `prepare`; their *values* are passed as BuildKit `--secret` mounts and
exported for `--secret … ,env=` lookups, never baked into layers (the
`secrets-hash` build-arg invalidates affected layers when a value rotates).
The nixpacks-only `NIXPACKS_NODE_VERSION` default is not passed to Railpack.

---

## Secrets & caching

- **Cache key** — every app's layers key on its application ID, so caches
  never collide across apps but survive across that app's deploys.
- **Secrets hash** — changing any build variable value invalidates the
  layers that consumed it, without busting unrelated cache.
- **Bounded cache** — `BUILD_CACHE_KEEP` (auto-sized by node RAM, up to `8g`) caps the sandbox
  caches, including the Railpack builder's, enforced after every release
  and by dashboard cleanup.
- **Cold start** — the first Railpack build on a server pulls the builder,
  runtime and frontend images (several hundred MB); warm rebuilds are
  mostly cache hits.

---

## Railpack or Nixpacks?

| Difference | Railpack | Nixpacks |
|---|---|---|
| Repository configuration | `railpack.json` | `nixpacks.toml` / `nixpacks.json` |
| Image build | BuildKit frontend through Buildx | Generated Dockerfile built by Docker |
| Package versions | Mise, exact semver | Nix, approximate per-commit |
| Image size | ~38% smaller base images (Node) | Monolithic `/nix/store` layer |
| Rebuild speed | Fast (granular BuildKit cache, parallel steps) | Slower (coarse layer cache) |
| Build-variable prefix | `RAILPACK_` | `NIXPACKS_` |
| Extra system packages | `RAILPACK_*_APT_PACKAGES` | Nix packages via `nixpacks.toml` |
| Architectures | amd64/arm64 (no arm/v7) | incl. arm/v7 |
| Upstream status | Actively developed successor | Maintenance mode |

Use a hand-written **Dockerfile** build pack when the repository needs
deterministic instructions beyond either automatic builder.

---

## Troubleshooting

| Symptom in the deployment log | Likely cause & fix |
|---|---|
| `railpack-frontend:<tag>: not found` | Frontend/CLI version mismatch. Use the helper image matching the panel release (redeploy pulls it). |
| `Container … is restarting, wait until the container is running` | buildkitd exits at startup. The builder container's last log lines are dumped directly above the failure — read them first. |
| `copy /app/out: not found` | Static-plan mis-detection on a server app. The API-routes pre-check or automatic recovery handles Next.js; otherwise set `RAILPACK_NO_SPA=1`, a Start command, or a `railpack.json`. |
| `failed to get buildkit information` (fallback) | `BUILDKIT_HOST` does not name a running builder *container*. Meghify sets it correctly; the dumped builder logs show the underlying boot problem. |
| `docker buildx is unavailable in the build helper` | Helper image too old for the panel. Redeploy (pulls the current helper) or pull it manually. |
| `railpack is not available … falling back to nixpacks` | arm/v7 has no Railpack release; the build continues on Nixpacks by design. |
| Sandbox disk keeps growing | Builder/embedded caches are bounded by `BUILD_CACHE_KEEP`; press **Free up space** or lower the ceiling. Base-image pulls on the next build are the only cost. |
| Deploy succeeds but the site is wrong | Check the plan printed at prepare time (provider, steps, deploy command). Adjust with the command fields, `RAILPACK_*` variables, or `railpack.json`, then redeploy. |

---

## See also

- [Deployments](deployments.md) — pipeline, sandbox, helper, cleanup, domains
- [How Railpack builds work in Meghify](deployments.md#how-railpack-builds-work-in-meghify) — implementation internals
- [Railpack documentation](https://railpack.com/) — providers, configuration file, BuildKit frontend
- [Coolify's Railpack docs](https://coolify.io/docs/applications/builds/railpack) — the upstream-parity reference this integration follows
