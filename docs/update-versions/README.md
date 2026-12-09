# Update logs

One file per release, newest first. Each entry explains what changed, how to
update, and anything to watch out for.

| Version | Released | Highlights |
|---|---|---|
| [0.28.3](0.28.3.md) | 2026-12-09 | Fix: Railpack builder restart-looped on boot — `--oci-worker-gc-keepstorage=20GB` is a fatal parse error in buildkitd (bare MB integers only, verified in v0.35.1 source). Builder now created with the verified `2000,10000,20480` MB triple, health-checked with log dumps and a plain-create retry (Coolify/Dokploy parity), buildx metadata persisted in the `meghify-buildx-config` volume, plus a regression test pinning the flag forms |
| [0.28.2](0.28.2.md) | 2026-12-09 | Fix: Railpack builder died on boot (`-oci-worker-gc-keepduration` does not exist in BuildKit v0.35) and the fallback pointed at the dead builder — builder creation now mirrors Coolify's current code (plain docker-container create, inspect-bootstrap, `--network host --load`, GC keepstorage only), cleans up leftover dead builder containers, and takes the exact frontend tag from the helper's `RAILPACK_VERSION` env |
| [0.28.1](0.28.1.md) | 2026-12-09 | Fix: two-step Railpack builds failed on the missing `v` in the frontend image tag (`railpack-frontend:0.46.0` not found) and the one-step fallback lacked `BUILDKIT_HOST` in the sandbox — builds now run on a GC-bounded `meghify-railpack` docker-container builder (Coolify-style) with a working fallback |
| [0.28.0](0.28.0.md) | 2026-12-09 | Build & deploy card on the application General page (Coolify-style Build strategy dropdown with per-pack fields, resolved Dockerfile preview, compose editor, image reference); What's New on Settings → Updates now shows the curated release notes from docs/update-versions instead of GitHub's bare compare link |
| [0.27.0](0.27.0.md) | 2026-12-09 | Two-step Railpack builds (prepare + buildx frontend) with labels, --add-host, secrets, cache-key parity and arm/v7/one-step fallbacks — Railpack is now the default auto-detect pack (helper pin v0.46.0); What's New changelog card on Settings → Updates; human-readable `2026-Dec-08 18:46:57` log timestamps; DMARC suggestion in the email direct panel |
| [0.26.4](0.26.4.md) | 2026-12-09 | Fix: Gmail 550 5.7.26 authentication failures in direct mode — DKIM body canonicalization now fully follows RFC 6376 relaxed whitespace rules (verified against an independent verifier), and the generated SPF suggestion includes both `ip4:` and `ip6:` mechanisms for the server's addresses |
| [0.26.3](0.26.3.md) | 2026-12-09 | Fix: direct email to Gmail rejected for missing Message-ID header (550 5.7.1) — outgoing mail now always carries a unique RFC 5322 `<timestamp.random@domain>` Message-ID (DKIM-signed in direct mode, also added to provider mail) |
| [0.26.2](0.26.2.md) | 2026-12-09 | Fix: direct email delivery failed against STARTTLS-advertising receivers (Gmail MX) — the sender now sends the `STARTTLS` command and reads its `220` reply before handshaking, and falls back to plaintext only when the upgrade itself fails before anything was sent |
| [0.26.1](0.26.1.md) | 2026-12-09 | Fix: Settings → Email save failed with `json: unknown field "recipientsText"` — frontend now maps the recipients textarea to the API's `recipients` list, and the API tolerates the legacy field from cached pages |
| [0.26.0](0.26.0.md) | 2026-12-09 | Email notifications (Settings → Email): provider SMTP mode with Gmail/Outlook presets and sealed passwords, plus a built-in direct sender (MX delivery on port 25, generated DKIM key + publishable SPF/DKIM records, durable retry queue) for deployment, resource-guard and malware events |
| [0.25.1](0.25.1.md) | 2026-12-09 | Fix: update progress banner no longer reload-loops on /settings/update (completion = version equals target, manual refresh, dismissible success/failure states); one-time toast when a new version is detected; longer updater health-check deadlines |
| [0.25.0](0.25.0.md) | 2026-12-09 | Application page upgrades: timestamps toggle for runtime and deployment logs (Docker + stored build-log prefixes, API-compatible), Coolify-style persistent storage (volume / file / host-file / directory mounts with per-kind forms), and per-container CPU/memory Metrics charts with retained history |
| [0.24.0](0.24.0.md) | 2026-12-09 | Settings → General: editable instance domain URL (immediate effect on cookies/webhooks/domains), instance name, and detected/manual public IPv4/IPv6 network addresses; Settings restructured as routed sub-pages (/settings/general, /appearance, /account, /security, /update, /api) with a Coolify-style sidebar |
| [0.23.0](0.23.0.md) | 2026-12-09 | Update auto-detection (dashboard banner, sidebar dot, Settings badge on one shared cached check), global persisted download→install progress banner across pages and restarts, and a sidebar-organized Settings page with hash deep links |
| [0.22.0](0.22.0.md) | 2026-12-09 | Resource guard hardening: duty-cycle sustained windows, throttle→stop escalation with auto-restore, memory-leak projection, host CPU/disk emergencies with a 98%/30s fast path, and coverage for databases, compose services/stacks and the build sandbox |
| [0.21.0](0.21.0.md) | 2026-12-09 | Automatic malware removal with quarantine: one UI switch removes conclusive findings after every scan (processes killed, files quarantined/restorable, persistence stripped after backup), plus manual selected/all removal, cleanup preview, removal log and daily/weekly unattended scans |
| [0.20.2](0.20.2.md) | 2026-12-07 | Restart/start redeploy the database container (pull → recreate → start) with the full startup log sequence; config and image changes apply on restart |
| [0.20.1](0.20.1.md) | 2026-12-07 | Startup logs reshaped to the familiar format: Pulling/Pulled image summaries, volume/container step lines, verbatim layer progress on fresh downloads |
| [0.20.0](0.20.0.md) | 2026-12-07 | Pull-progress lines now stream into database startup and deployment logs; project deletion (cascading, type-to-confirm) from the page and list; duplicate project names refused with an inline warning |
| [0.19.0](0.19.0.md) | 2026-12-07 | Database startup logs (live pull/lifecycle output during create/restart), Access SSL + public-access/port-mapping controls, strong generated passwords and random name/database defaults with required-field marks |
| [0.18.0](0.18.0.md) | 2026-12-07 | Fix update progress freezing at 5% (panel/CLI self-refresh, honest indeterminate state), fix database detail navigation (outlet layout) with row actions on the Databases list |
| [0.17.1](0.17.1.md) | 2026-12-07 | Fix: whole database rows (project view and global list) now open the detail page, matching application rows |
| [0.17.0](0.17.0.md) | 2026-12-07 | Database detail page: open any database to edit details/credentials/access, internal URL with copy/show, public port, start/stop/restart, delete |
| [0.16.0](0.16.0.md) | 2026-12-07 | Database creation as gallery → image picker → details: 8 engines with variants (PostGIS/PGVector/Valkey/KeyDB/Dragonfly/ClickHouse), custom credentials and initial database, PostgreSQL init options, connection URLs |
| [0.15.0](0.15.0.md) | 2026-12-07 | Patching Actions menu with Remove unused packages (apt/dnf/pacman/zypper orphan sweep with server-side revalidation), green Up-to-date states |
| [0.14.0](0.14.0.md) | 2026-12-07 | Server patching for the local host: package-manager discovery (apt/dnf/apk/pacman/zypper), selectable updates, held-back reporting, scheduled checks and automatic security updates in a maintenance window |
| [0.13.0](0.13.0.md) | 2026-12-07 | Malware scan for the whole host (processes, ports, persistence, users/SSH, files, containers, kernel) with durable reports; live progress bar and step tracker during panel self-update |
| [0.12.0](0.12.0.md) | 2026-12-06 | Environment variables: Normal view with search/filter/add/edit/delete, admin-only Developer View for pasting raw `.env` text with `build`/`runtime`/`secret` flags |
| [0.10.0](0.10.0.md) | 2026-11-27 | Update card in Settings with release notes and an admin **Update now** action, small-VPS Resource Guard defaults (40% CPU / 60% memory, 10s sampling) |
| [0.9.4](0.9.4.md) | 2026-10-22 | Automatic ACME email from the first admin, WWW redirects, search-indexing and HTTP→HTTPS controls in the domain dialog, Regenerate hostname, live TLS certificate inspector |
| [0.9.3](0.9.3.md) | 2026-10-22 | Recreate the proxy when `ACME_EMAIL` changes, fix HTTPS 404 with the fallback certificate, add an application domain switcher and HTTPS help |
| [0.9.2](0.9.2.md) | 2026-10-22 | In-panel Help page for container ports, host mappings, domain routing and Bad Gateway troubleshooting |
| [0.9.1](0.9.1.md) | 2026-10-22 | Refresh application status after deployment, inherit/clear domain ports safely, pass the container port as `PORT`, clarify isolated app ports |
| [0.9.0](0.9.0.md) | 2026-10-22 | Resource Guard for sustained CPU/memory pressure, host-memory emergency stop, per-application overrides, live CPU/memory limit updates |
| [0.8.0](0.8.0.md) | 2026-10-22 | Terminal page for servers and running containers, idle keepalive/reconnect, terminal themes and font controls, configurable Docker cleanup schedule with history |
| [0.7.3](0.7.3.md) | 2026-10-21 | Stop the idle build sandbox to release memory, reclaim orphaned application images, and remove every Meghify Docker resource on uninstall |
| [0.7.2](0.7.2.md) | 2026-10-21 | Remove superseded application and proxy images automatically; only panel-built images are swept, current containers stay protected |
| [0.7.1](0.7.1.md) | 2026-10-21 | Cached dashboard Docker measurements (no routine `system/df` CPU spikes), retired Coolify helper cleanup, memory provenance note |
| [0.7.0](0.7.0.md) | 2026-10-21 | Security hardening, admin/API-token scopes, SSH host-key pinning, remote-node operations, ID-stable names and named volumes |
| [0.6.4](0.6.4.md) | 2026-10-18 | Build-cache bound enforced after every release, superseded helper images removed by cleanup |
| [0.6.3](0.6.3.md) | 2026-10-18 | Docker disk usage breakdown (engine + build sandbox), per-app image retention, bounded build cache, release-time image trim |
| [0.6.2](0.6.2.md) | 2026-10-18 | Dokploy-style dynamic file routing (hot domain edits, no-redeploy), builds with a whole 2-core node, 45m default deploy timeout |
| [0.6.1](0.6.1.md) | 2026-10-18 | Confirmed releases (crash detection with container logs, auto-revert), build-time `--add-host` DNS for sibling services, Coolify-style nixpacks invocation |
| [0.6.0](0.6.0.md) | 2026-10-18 | Isolated Docker-in-Docker build sandbox with CPU/RAM limits, 30m deploy timeout, Kill build, startup recovery, Node 22 nixpacks default |
| [0.5.1](0.5.1.md) | 2026-10-17 | Coolify-style two-step delete: cleanup options (volumes, networks, config, Docker cleanup) and type-the-name confirmation |
| [0.5.0](0.5.0.md) | 2026-10-17 | Coolify-style domains: path/port per domain, HTTP→HTTPS redirects, DNS checks, per-domain Traefik routers |
| [0.4.1](0.4.1.md) | 2026-10-17 | On-demand Traefik proxy (domains actually work), image tag recorded, no duplicated deployment logs |
| [0.4.0](0.4.0.md) | 2026-10-17 | Application workspace: networking (ports/mappings/labels), runtime limits and lifecycle hooks, inline terminal, danger-zone delete |
| [0.3.3](0.3.3.md) | 2026-10-17 | Rolling redeploys (fix), Actions menu, live Runtime logs, domain visibility |
| [0.3.2](0.3.2.md) | 2026-10-17 | Pull retries and attestation-free helper image — reliable pulls on Docker 29's containerd store |
| [0.3.1](0.3.1.md) | 2026-10-17 | Live build logs, Meghify's own helper image, automatic sslip.io domains, serialised builds |
| [0.3.0](0.3.0.md) | 2026-10-17 | Helper-container builds (nixpacks fix), server workspace with terminal, deployment history and log viewer |
| [0.2.2](0.2.2.md) | 2026-10-17 | Blank repository rows fixed; inline build configuration step; Sources grid with Connected badges; source General card |
| [0.2.1](0.2.1.md) | 2026-10-17 | The project GitHub picker lists your sources — create, install and refresh without leaving the flow |
| [0.2.0](0.2.0.md) | 2026-10-17 | GitHub Apps: create the app from the panel, install, pick repositories, deploy on every push |
