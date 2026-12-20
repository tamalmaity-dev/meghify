package services

import (
	"strings"
	"testing"
)

func TestGenerateSecretsAndRenderAppwrite(t *testing.T) {
	secrets, err := GenerateSecrets(KindAppwrite)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"SERVICE_PASSWORD_CLICKHOUSE",
		"SERVICE_PASSWORD_POSTGRES",
		"SERVICE_PASSWORD_64_APPWRITE",
		"SERVICE_PASSWORD_64_NOTIFICATIONS",
		"SERVICE_PASSWORD_64_EXECUTOR",
		"SERVICE_PASSWORD_64_JOBS",
		"SERVICE_PASSWORD_64_GEO",
		"SERVICE_USER_POSTGRES",
	} {
		if secrets.Values[name] == "" {
			t.Fatalf("missing generated %s", name)
		}
	}
	rendered, err := Render(KindAppwrite, "11111111-2222-3333-4444-555555555555", "appwrite-demo.example.com", secrets.Values)
	if err != nil {
		t.Fatal(err)
	}
	compose := rendered.Compose
	for _, want := range []string{
		"services:",
		"  appwrite:",
		"    container_name: meghify-svc-11111111-2222-3333-4444-555555555555-api",
		"    container_name: meghify-svc-11111111-2222-3333-4444-555555555555-console",
		"      - _APP_DOMAIN=appwrite-demo.example.com",
		"      - _APP_DOMAIN_FUNCTIONS=functions.appwrite-demo.example.com",
		"      - _APP_DB_PASS=" + secrets.Values["SERVICE_PASSWORD_POSTGRES"],
		"      - appwrite-uploads:/storage/uploads:rw",
		"volumes:",
		"  appwrite-clickhouse:",
		"    name: meghify-svc-11111111-2222-3333-4444-555555555555_appwrite-clickhouse",
		"  appwrite-postgresql:",
		"networks:",
		"  default:",
		"    name: meghify-svc-11111111-2222-3333-4444-555555555555",
		"  meghify:",
		"    external: true",
	} {
		if !strings.Contains(compose, want) {
			t.Errorf("appwrite compose missing %q", want)
		}
	}
	if strings.Contains(compose, "SERVICE_URL_APPWRITE=") {
		t.Error("Coolify routing directive SERVICE_URL_APPWRITE leaked into compose")
	}
	if strings.Contains(compose, "type: bind") {
		t.Error("inline bind block leaked into compose")
	}
	if strings.Contains(compose, "exclude_from_hc") {
		t.Error("Coolify-only exclude_from_hc leaked into compose")
	}
	assertNoBareMagic(t, compose)
	assertNoSingleDollar(t, compose)
}

func TestGenerateSecretsAndRenderSupabase(t *testing.T) {
	secrets, err := GenerateSecrets(KindSupabase)
	if err != nil {
		t.Fatal(err)
	}
	if secrets.Credentials.Username != "admin" ||
		secrets.Credentials.Password == "" ||
		secrets.Credentials.AnonKey == "" ||
		secrets.Credentials.ServiceRoleKey == "" ||
		secrets.Credentials.JWTSecret == "" ||
		secrets.Credentials.PostgresPassword == "" {
		t.Fatalf("incomplete supabase credentials: %+v", secrets.Credentials)
	}
	rendered, err := Render(KindSupabase, "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee", "supabase-demo.example.com", secrets.Values)
	if err != nil {
		t.Fatal(err)
	}
	compose := rendered.Compose
	for _, want := range []string{
		"    container_name: meghify-svc-aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee-envoy",
		"    container_name: realtime-dev.meghify-svc-aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee-realtime",
		"      - SUPABASE_PUBLIC_URL=https://supabase-demo.example.com",
		"      - JWT_SECRET=" + secrets.Values["SERVICE_PASSWORD_JWT"],
		"      - ANON_KEY=" + secrets.Credentials.AnonKey,
		"      - SERVICE_ROLE_KEY=" + secrets.Credentials.ServiceRoleKey,
		"      - DEFAULT_ORGANIZATION_NAME=Default Organization",
		"      - __MEGHIFY_SERVICE_ASSETS__/functions:/home/deno/functions",
		"      - supabase-storage:/var/lib/storage",
		"  supabase-db-data:",
		"networks:",
		"    name: meghify-svc-aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
		"  meghify:",
		"    external: true",
	} {
		if !strings.Contains(compose, want) {
			t.Errorf("supabase compose missing %q", want)
		}
	}
	for _, l := range strings.Split(compose, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(l), "#") && strings.Contains(l, "./volumes/") {
			t.Errorf("relative ./volumes bind mount leaked into compose: %q", l)
		}
	}
	if len(rendered.Bundle.Files) == 0 {
		t.Fatal("expected extracted assets")
	}
	if _, ok := rendered.Bundle.Files["volumes/api/envoy/docker-entrypoint.sh"]; !ok {
		t.Error("envoy entrypoint asset missing")
	}
	if _, ok := rendered.Bundle.Files["functions/main/index.ts"]; !ok {
		t.Error("supabase edge function main/index.ts missing from functions assets")
	}
	for _, want := range []string{
		"- __MEGHIFY_SERVICE_ASSETS__/volumes/api/envoy/envoy.yaml:/etc/envoy/envoy.yaml:ro",
		"- __MEGHIFY_SERVICE_ASSETS__/volumes/db/roles.sql:/docker-entrypoint-initdb.d/init-scripts/99-roles.sql:ro",
	} {
		if !strings.Contains(compose, want) {
			t.Errorf("supabase compose missing extracted bind %q", want)
		}
	}
	if strings.Contains(compose, "supabase-realtime\n") {
		t.Error("hardcoded realtime container name left unchanged")
	}
	assertNoBareMagic(t, compose)
	assertNoSingleDollar(t, compose)

	// Re-render with a new host must keep secrets stable but update URLs.
	againRendered, err := Render(KindSupabase, "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee", "new-host.example.com", secrets.Values)
	if err != nil {
		t.Fatal(err)
	}
	again := againRendered.Compose
	if !strings.Contains(again, "https://new-host.example.com") ||
		!strings.Contains(again, "JWT_SECRET="+secrets.Values["SERVICE_PASSWORD_JWT"]) {
		t.Error("re-rendered compose did not update host while preserving secrets")
	}
}

func TestExposedRoutes(t *testing.T) {
	appwrite := ExposedRoutes(KindAppwrite, "abc")
	if len(appwrite) != 3 {
		t.Fatalf("appwrite routes = %d, want 3", len(appwrite))
	}
	if appwrite[0].PathPrefix != "/v1/realtime" || appwrite[0].ContainerName != "meghify-svc-abc-realtime" || appwrite[0].Port != 80 {
		t.Errorf("unexpected appwrite realtime route: %+v", appwrite[0])
	}
	if appwrite[1].PathPrefix != "/v1" || appwrite[1].ContainerName != "meghify-svc-abc-api" || appwrite[1].Port != 80 {
		t.Errorf("unexpected appwrite api route: %+v", appwrite[1])
	}
	if appwrite[2].PathPrefix != "/" || appwrite[2].ContainerName != "meghify-svc-abc-console" || appwrite[2].Port != 3000 {
		t.Errorf("unexpected appwrite console route: %+v", appwrite[2])
	}
	supabase := ExposedRoutes(KindSupabase, "xyz")
	if len(supabase) != 1 || supabase[0].ContainerName != "meghify-svc-xyz-envoy" || supabase[0].Port != 8000 {
		t.Errorf("unexpected supabase routes: %+v", supabase)
	}
}

func TestGenerateSecretsAndRenderDirectus(t *testing.T) {
	secrets, err := GenerateSecrets(KindDirectus)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"SERVICE_USER_ADMIN", "SERVICE_USER_POSTGRESQL",
		"SERVICE_PASSWORD_ADMIN", "SERVICE_PASSWORD_POSTGRESQL",
		"SERVICE_HEX_128_KEY", "SERVICE_HEX_128_SECRET",
	} {
		if secrets.Values[name] == "" {
			t.Fatalf("missing generated %s", name)
		}
	}
	if secrets.Credentials.Username != "admin@meghify.local" || secrets.Credentials.Password == "" ||
		secrets.Credentials.PostgresPassword == "" {
		t.Fatalf("directus credentials = %+v", secrets.Credentials)
	}
	rendered, err := Render(KindDirectus, "11111111-2222-3333-4444-555555555555", "cms.example.com", secrets.Values)
	if err != nil {
		t.Fatal(err)
	}
	compose := rendered.Compose
	for _, want := range []string{
		"  directus:",
		"    container_name: meghify-svc-11111111-2222-3333-4444-555555555555-directus",
		"      - PUBLIC_URL=https://cms.example.com",
		"      - ADMIN_EMAIL=admin@meghify.local",
		"      - ADMIN_PASSWORD=" + secrets.Values["SERVICE_PASSWORD_ADMIN"],
		"      - SECRET=" + secrets.Values["SERVICE_HEX_128_SECRET"],
		"      - DB_HOST=postgresql",
		"      - directus-uploads:/directus/uploads",
		"  postgresql:",
		"      - POSTGRES_PASSWORD=" + secrets.Values["SERVICE_PASSWORD_POSTGRESQL"],
		"  redis:",
		"    name: meghify-svc-11111111-2222-3333-4444-555555555555_directus-postgresql-data",
		"networks:",
		"  meghify:",
	} {
		if !strings.Contains(compose, want) {
			t.Errorf("directus compose missing %q", want)
		}
	}
	if strings.Contains(compose, "SERVICE_URL_DIRECTUS_8055") {
		t.Error("Coolify routing directive leaked into directus compose")
	}
	assertNoBareMagic(t, compose)
	assertNoSingleDollar(t, compose)

	routes := ExposedRoutes(KindDirectus, "svc1")
	if len(routes) != 1 || routes[0].ContainerName != "meghify-svc-svc1-directus" || routes[0].Port != 8055 {
		t.Fatalf("directus routes = %+v", routes)
	}
}

func TestGenerateSecretsAndRenderPocketBase(t *testing.T) {
	secrets, err := GenerateSecrets(KindPocketBase)
	if err != nil {
		t.Fatal(err)
	}
	if secrets.Values["SERVICE_PASSWORD_ADMIN"] == "" {
		t.Fatal("missing generated admin password")
	}
	if secrets.Credentials.Username != "admin@meghify.local" || secrets.Credentials.Password == "" {
		t.Fatalf("pocketbase credentials = %+v", secrets.Credentials)
	}
	rendered, err := Render(KindPocketBase, "11111111-2222-3333-4444-555555555555", "pb.example.com", secrets.Values)
	if err != nil {
		t.Fatal(err)
	}
	compose := rendered.Compose
	for _, want := range []string{
		"  pocketbase:",
		"    container_name: meghify-svc-11111111-2222-3333-4444-555555555555-pocketbase",
		"superuser upsert $${ADMIN_EMAIL} $${ADMIN_PASSWORD}",
		"exec /app/pocketbase serve --http=0.0.0.0:8080",
		"      - ADMIN_EMAIL=" + secrets.Values["SERVICE_ADMIN_EMAIL"],
		"      - ADMIN_PASSWORD=" + secrets.Values["SERVICE_PASSWORD_ADMIN"],
		"      - pocketbase-data:/app/pb_data",
		"      - pocketbase-hooks:/app/pb_hooks",
		"  pocketbase-data:",
		"    name: meghify-svc-11111111-2222-3333-4444-555555555555_pocketbase-data",
	} {
		if !strings.Contains(compose, want) {
			t.Errorf("pocketbase compose missing %q", want)
		}
	}
	assertNoBareMagic(t, compose)
	assertNoSingleDollar(t, compose)

	routes := ExposedRoutes(KindPocketBase, "svc1")
	if len(routes) != 1 || routes[0].ContainerName != "meghify-svc-svc1-pocketbase" || routes[0].Port != 8080 {
		t.Fatalf("pocketbase routes = %+v", routes)
	}
}

// Every registered kind must be renderable end to end: the registry is the
// single source the API/UI read, so a half-wired definition fails here.
func TestCatalogEveryKindRenders(t *testing.T) {
	for _, kind := range Kinds() {
		def, ok := DefinitionFor(kind)
		if !ok {
			t.Fatalf("kind %q listed but not registered", kind)
		}
		if def.Label == "" || def.ImageHint == "" || def.TemplateFile == "" || len(def.Routes) == 0 || def.DefaultRole == "" {
			t.Fatalf("kind %q definition incomplete: %+v", kind, def)
		}
		if !IsManaged(kind) || Label(kind) != def.Label {
			t.Fatalf("kind %q helpers disagree with registry", kind)
		}
		secrets, err := GenerateSecrets(kind)
		if err != nil {
			t.Fatalf("%s GenerateSecrets: %v", kind, err)
		}
		rendered, err := Render(kind, "22222222-3333-4444-5555-666666666666", "demo.example.com", secrets.Values)
		if err != nil {
			t.Fatalf("%s Render: %v", kind, err)
		}
		compose := rendered.Compose
		if !strings.Contains(compose, "container_name: meghify-svc-22222222-3333-4444-5555-666666666666-"+def.DefaultRole) &&
			kind != KindSupabase {
			t.Errorf("%s compose missing default container_name", kind)
		}
		assertNoBareMagic(t, compose)
		assertNoSingleDollar(t, compose)
		assertNoEmptyEnvBlock(t, compose)

		// A freshly created stack is fully configured by the panel: the
		// configuration panel must not ask the operator for optional
		// template settings (SMTP, Docker Hub, extra Redis auth, …).
		generated := map[string]bool{}
		for _, v := range secrets.Values {
			if v != "" {
				generated[v] = true
			}
		}
		for _, field := range ConfigurationFields(compose, def, generated, secrets.Values) {
			if field.Status == "required" {
				t.Errorf("%s: field %s unexpectedly required at create time", kind, field.Key)
			}
		}
	}
	if IsManaged(KindCompose) || IsManaged("nope") {
		t.Fatal("compose/unknown kinds must not read as managed")
	}
}

// assertNoEmptyEnvBlock fails when a rendered compose has an `environment:`
// header with no entries under it — Compose rejects that ("must be a
// mapping"), which is how PocketBase broke when its only env entry was the
// stripped SERVICE_URL routing directive.
func assertNoEmptyEnvBlock(t *testing.T, compose string) {
	t.Helper()
	lines := strings.Split(compose, "\n")
	for i, line := range lines {
		if strings.TrimSpace(line) != "environment:" {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " \t"))
		empty := true
		for j := i + 1; j < len(lines); j++ {
			trimmed := strings.TrimSpace(lines[j])
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				continue
			}
			nextIndent := len(lines[j]) - len(strings.TrimLeft(lines[j], " \t"))
			empty = nextIndent <= indent
			break
		}
		if empty {
			t.Errorf("empty environment block at compose line %d", i+1)
		}
	}
}

func assertNoBareMagic(t *testing.T, compose string) {
	t.Helper()
	for _, marker := range []string{"$SERVICE_", "${SERVICE_", "${COOLIFY_RESOURCE_UUID", "${COMPOSE_PROJECT_NAME"} {
		if strings.Contains(compose, marker) {
			t.Errorf("unresolved template variable %q remains in compose", marker)
		}
	}
}

func assertNoSingleDollar(t *testing.T, compose string) {
	t.Helper()
	for i := 0; i < len(compose); i++ {
		if compose[i] != '$' {
			continue
		}
		if i+1 < len(compose) && compose[i+1] == '$' {
			i++
			continue
		}
		line := 1 + strings.Count(compose[:i], "\n")
		start := strings.LastIndex(compose[:i], "\n") + 1
		end := strings.IndexByte(compose[i:], '\n')
		if end < 0 {
			end = len(compose) - i
		}
		t.Errorf("line %d has an unescaped single $ (Compose would interpolate it): %s", line, compose[start:i+end])
		return
	}
}

func TestPruneEmptyEnvBlocks(t *testing.T) {
	lines := []string{
		"services:",
		"  pocketbase:",
		"    image: ghcr.io/coollabsio/pocketbase:0.42.2",
		"    environment:",
		"    volumes:",
		"      - pocketbase-data:/app/pb_data",
		"  app:",
		"    environment:",
		"      - FOO=bar",
	}
	out := pruneEmptyEnvBlocks(lines)
	joined := strings.Join(out, "\n")
	if strings.Contains(joined, "pocketbase:\n    image: ghcr.io/coollabsio/pocketbase:0.42.2\n    environment:") {
		t.Fatalf("empty environment block survived pruning:\n%s", joined)
	}
	if !strings.Contains(joined, "- FOO=bar") {
		t.Fatalf("non-empty environment block was pruned:\n%s", joined)
	}
}
