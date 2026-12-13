package deploy

import (
	"strings"
	"testing"
)

func TestS3DynamicConfigYAML(t *testing.T) {
	empty := S3DynamicConfigYAML("abc-123", "", "s3-abc-123", 8333, true)
	if strings.Contains(empty, "routers:") {
		t.Errorf("empty host must render a comment-only file, got:\n%s", empty)
	}

	withTLS := S3DynamicConfigYAML("abc-123", "s3-files.example.com", "s3-abc-123", 8333, true)
	for _, want := range []string{
		"https-s3-abc-123",
		"http-s3-abc-123",
		"Host(`s3-files.example.com`)",
		"certResolver: letsencrypt",
		"http://meghify-s3-abc-123:8333",
	} {
		if !strings.Contains(withTLS, want) {
			t.Errorf("yaml missing %q:\n%s", want, withTLS)
		}
	}

	noCert := S3DynamicConfigYAML("abc-123", "s3-files.example.com", "s3-abc-123", 3900, false)
	if !strings.Contains(noCert, "tls: {}") || strings.Contains(noCert, "certResolver") {
		t.Errorf("expected bare tls without certResolver:\n%s", noCert)
	}
	if !strings.Contains(noCert, ":3900") {
		t.Error("expected garage port 3900 in backend url")
	}
}
