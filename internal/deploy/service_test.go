package deploy

import (
	"strings"
	"testing"

	"github.com/tamalmaity-dev/meghify/internal/db"
	"github.com/tamalmaity-dev/meghify/internal/services"
)

func TestServiceDynamicConfigYAML(t *testing.T) {
	empty := ServiceDynamicConfigYAML("svc-1", "", services.ExposedRoutes(services.KindSupabase, "svc-1"), true)
	if strings.Contains(empty, "routers:") {
		t.Errorf("empty host must render a comment-only file:\n%s", empty)
	}
	yaml := ServiceDynamicConfigYAML("abc-123", "APP.example.com:443", services.ExposedRoutes(services.KindAppwrite, "abc-123"), true)
	for _, want := range []string{
		"https-svc-abc-123-0:",
		"http-svc-abc-123-0:",
		"Host(`app.example.com`) && PathPrefix(`/v1/realtime`)",
		"Host(`app.example.com`) && PathPrefix(`/v1`)",
		"Host(`app.example.com`)",
		"certResolver: letsencrypt",
		"http://meghify-svc-abc-123-realtime:80",
		"http://meghify-svc-abc-123-api:80",
		"http://meghify-svc-abc-123-console:3000",
	} {
		if !strings.Contains(yaml, want) {
			t.Errorf("yaml missing %q:\n%s", want, yaml)
		}
	}
	noCert := ServiceDynamicConfigYAML("abc-123", "app.example.com", services.ExposedRoutes(services.KindSupabase, "abc-123"), false)
	if !strings.Contains(noCert, "tls: {}") || strings.Contains(noCert, "certResolver") {
		t.Errorf("expected bare tls when no ACME resolver:\n%s", noCert)
	}
	if !strings.Contains(noCert, "http://meghify-svc-abc-123-envoy:8000") {
		t.Error("supabase route should target envoy on port 8000")
	}
}

func TestRenderServiceComposeSubstitutesAssetRoot(t *testing.T) {
	svc := &db.Service{ID: "abc", Compose: "services:\n  app:\n    volumes:\n      - " + services.AssetRootToken + "/config.yml:/config.yml:ro\n"}
	got := renderServiceCompose(svc, "/opt/meghify/services/abc/assets")
	if strings.Contains(got, services.AssetRootToken) || !strings.Contains(got, "/opt/meghify/services/abc/assets/config.yml:/config.yml:ro") {
		t.Fatalf("asset token not substituted:\n%s", got)
	}
	if serviceAssetHostRoot("abc") != "/opt/meghify/services/abc/assets" {
		t.Errorf("unexpected host root: %q", serviceAssetHostRoot("abc"))
	}
}

func TestWriteLocalServiceAssetsRejectsTraversal(t *testing.T) {
	root := t.TempDir()
	if err := writeLocalServiceAssets(root, map[string]string{"../escape.txt": "bad"}); err == nil {
		t.Fatal("expected path traversal to be rejected")
	}
	if err := writeLocalServiceAssets(root, map[string]string{"nested/config.yml": "ok"}); err != nil {
		t.Fatalf("write local assets: %v", err)
	}
	if _, err := tarAssetFiles(map[string]string{"../escape.txt": "bad"}); err == nil {
		t.Fatal("expected tar asset path traversal to be rejected")
	}
}
