# Managed services (one-click stacks)

Appwrite, Supabase, Directus and PocketBase deploy as Docker Compose stacks
rendered from the templates in `internal/services/templates/`. Everything
kind-specific lives in one registry — `internal/services/catalog.go` — so a
new service is one template file plus one `Definition`, with no switches to
update across the codebase.

## Adding a service

1. **Template** — drop `internal/services/templates/<kind>.yaml` (Coolify
   compose format works as-is):
   - Use `$SERVICE_PASSWORD_*` / `$SERVICE_USER_*` magic variables for
     generated credentials and `${VAR:-default}` for tunables. The renderer
     resolves them at create time and stores the result sealed-side.
   - Add a `SERVICE_URL_<KIND>[_<PORT>]` env directive on the exposed service
     (the renderer strips it; it publishes the public URL instead).
   - Named volumes are collected automatically and re-declared with the
     per-instance `<service-id>_<volume>` prefix; the `default` network is
     renamed to the stack project and the shared `meghify` network added.
   - Inline `type: bind` + `content:` config blocks are extracted to the
     asset bundle automatically.
   - Reference the public host via `${SERVICE_FQDN_<KIND>}` /
     `${SERVICE_URL_<KIND>}` (add them in the definition's `HostVars`).

2. **Definition** — register it in `catalog.go`:

   ```go
   register(&Definition{
       Kind: "myservice", Label: "MyService", ImageHint: "…",
       Description: "…", Note: "Shown with the credentials.",
       TemplateFile: "myservice.yaml",
       Routes: []RouteSpec{{PathPrefix: "/", Service: "myservice", Role: "myservice", Port: 8080}},
       DefaultRole: "myservice",          // logs/terminal default container
       Generate: func() (*Secrets, error) { return generateFromSpec(secretSpec{…}) },
       Credentials: func(values map[string]string) Credentials { … }, // optional
       HostVars: func(host string) map[string]string { … },            // optional
       RewriteLine: func(line, serviceID string) string { … },         // optional
   })
   ```

   `Routes` doubles as the exposed-service list: the renderer attaches the
   unique `container_name` and shared network to each listed compose service,
   and Traefik publishes the paths.

3. **UI** — add the card to `SERVICE_CARDS` in
   `web/src/routes/projects.$projectId.tsx` and its monogram/badge entries
   in `services.$serviceId.tsx` / `project-resources.tsx`. Kind validation,
   credentials payload, logs and terminal defaults read the registry.

4. **Tests** — `TestCatalogEveryKindRenders` renders every registered kind
   end-to-end (no unresolved magic variables, no single-`$` leaks); add a
   `TestGenerateSecretsAndRender<Kind>` asserting the exposed container,
   host URL and a generated secret appear in the compose.

Kinds are stored on the service row (`services.kind`); adding a kind needs
no migration.
