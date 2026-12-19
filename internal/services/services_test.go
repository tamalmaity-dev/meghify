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
