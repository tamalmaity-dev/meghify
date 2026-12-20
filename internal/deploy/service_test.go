package deploy

import (
	"strings"
	"testing"

	"github.com/tamalmaity-dev/meghify/internal/db"
	"github.com/tamalmaity-dev/meghify/internal/services"
)

func TestServiceDynamicConfigYAML(t *testing.T) {
	empty := ServiceDynamicConfigYAML("svc-1", "", services.ExposedRoutes(services.KindSupabase, "svc-1"), true, ServiceRouteOptions{Gzip: true, SearchIndexing: true, TLSEnabled: true})
	if strings.Contains(empty, "routers:") {
		t.Errorf("empty host must render a comment-only file:\n%s", empty)
	}
	yaml := ServiceDynamicConfigYAML("abc-123", "APP.example.com:443", services.ExposedRoutes(services.KindAppwrite, "abc-123"), true, ServiceRouteOptions{Gzip: true, SearchIndexing: true, TLSEnabled: true})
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
	noCert := ServiceDynamicConfigYAML("abc-123", "app.example.com", services.ExposedRoutes(services.KindSupabase, "abc-123"), false, ServiceRouteOptions{TLSEnabled: true})
	if !strings.Contains(noCert, "tls: {}") || strings.Contains(noCert, "certResolver") {
		t.Errorf("expected bare tls when no ACME resolver:\n%s", noCert)
	}
	if !strings.Contains(noCert, "http://meghify-svc-abc-123-envoy:8000") {
		t.Error("supabase route should target envoy on port 8000")
	}
}

func TestServiceDynamicConfigYAMLTLSRedirect(t *testing.T) {
	routes := services.ExposedRoutes(services.KindPocketBase, "abc-123")
	yaml := ServiceDynamicConfigYAML("abc-123", "example.com", routes, true, ServiceRouteOptions{
		TLSEnabled: true, RedirectHTTPS: true, SearchIndexing: true, Gzip: true,
	})
	if !strings.Contains(yaml, "svc-abc-123-redirect-https:\n      redirectScheme:\n        scheme: https\n        permanent: true") {
		t.Fatalf("missing redirectScheme middleware:\n%s", yaml)
	}
	if got := strings.Count(yaml, "- svc-abc-123-redirect-https"); got != 1 {
		t.Fatalf("HTTP-to-HTTPS redirect must be attached to the plain-HTTP router only, found %d:\n%s", got, yaml)
	}
	off := ServiceDynamicConfigYAML("abc-123", "example.com", routes, true, ServiceRouteOptions{
		TLSEnabled: true, RedirectHTTPS: false, SearchIndexing: true, Gzip: true,
	})
	if strings.Contains(off, "redirect-https") {
		t.Fatalf("redirect middleware must be absent when RedirectHTTPS is off:\n%s", off)
	}
	noTLS := ServiceDynamicConfigYAML("abc-123", "example.com", routes, true, ServiceRouteOptions{
		TLSEnabled: false, RedirectHTTPS: true, SearchIndexing: true, Gzip: true,
	})
	if strings.Contains(noTLS, "redirect-https") {
		t.Fatalf("redirect middleware must be absent without TLS:\n%s", noTLS)
	}
}

func TestServiceDynamicConfigYAMLDomainOptions(t *testing.T) {
	routes := services.ExposedRoutes(services.KindPocketBase, "abc-123")
	yaml := ServiceDynamicConfigYAML("abc-123", "example.com", routes, true, ServiceRouteOptions{
		Gzip: true, SearchIndexing: false, WWWRedirect: "non-www",
	})
	for _, want := range []string{
		"svc-abc-123-gzip:",
		"compress: {}",
		"svc-abc-123-robots:",
		"X-Robots-Tag: none",
		"svc-abc-123-www:",
		"redirectRegex:",
		"Host(`example.com`) || Host(`www.example.com`)",
		"https://example.com$1",
	} {
		if !strings.Contains(yaml, want) {
			t.Errorf("yaml missing %q:\n%s", want, yaml)
		}
	}
	// PocketBase's bare root redirects to its dashboard path instead of
	// answering the container's API-style 404. The regex must anchor to
	// the exact root — a loose "/(.*)" also matches the target "/_/"
	// path and loops forever appending "_/".
	if !strings.Contains(yaml, "svc-abc-123-0-root-redirect:") ||
		!strings.Contains(yaml, "https://example.com/_/$1") ||
		strings.Contains(yaml, "/(.*)$") {
		t.Errorf("pocketbase root redirect missing or unanchored:\n%s", yaml)
	}
	plain := ServiceDynamicConfigYAML("abc-123", "example.com", routes, true, ServiceRouteOptions{})
	if strings.Contains(plain, "compress:") || strings.Contains(plain, "svc-abc-123-www:") {
		t.Errorf("default options must not emit gzip/www middlewares:\n%s", plain)
	}
	// SearchIndexing defaults off in the zero options: robots header appears.
	if !strings.Contains(plain, "X-Robots-Tag: none") {
		t.Errorf("zero options should emit the robots header:\n%s", plain)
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
