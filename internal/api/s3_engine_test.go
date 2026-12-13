package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tamalmaity-dev/meghify/internal/db"
)

func TestS3BucketName(t *testing.T) {
	cases := []struct {
		project, env, suffix, want string
	}{
		{"OrchidOaks", "production", "uploads", "orchidoaks-production-uploads"},
		{"My Project!", "Staging Area", "User Files", "my-project-staging-area-user-files"},
		{"OrchidOaks", "production", "", "orchidoaks-production-uploads"},
		{"", "", "x", "app-x"},
	}
	for _, tc := range cases {
		if got := s3BucketName(tc.project, tc.env, tc.suffix); got != tc.want {
			t.Errorf("s3BucketName(%q,%q,%q) = %q, want %q", tc.project, tc.env, tc.suffix, got, tc.want)
		}
	}
	long := s3BucketName(strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40))
	if len(long) > 63 {
		t.Errorf("long bucket name = %d chars (%q), want <=63", len(long), long)
	}
}

func TestSeaweedConfigJSONScopesKeys(t *testing.T) {
	revokedAt := time.Now()
	keys := []db.S3AccessKey{
		{ID: "11111111-2222", BucketID: "b1", AccessKeyID: "AKREAD", SecretEnc: "s3cret-read", CanRead: true},
		{ID: "33333333-4444", BucketID: "b1", AccessKeyID: "AKWRITE", SecretEnc: "s3cret-write", CanWrite: true},
		{ID: "55555555-6666", BucketID: "b1", AccessKeyID: "AKDEAD", SecretEnc: "s3cret-dead", CanRead: true, RevokedAt: &revokedAt},
	}

	raw, err := seaweedConfigJSON("admin-access", "admin-secret", keys, map[string]string{"b1": "my-bucket"})
	if err != nil {
		t.Fatal(err)
	}
	var cfg seaweedS3Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Identities) != 3 {
		t.Fatalf("identities = %d, want 3 (admin + 2 active)", len(cfg.Identities))
	}
	byAccess := map[string]seaweedIdentity{}
	for _, identity := range cfg.Identities {
		for _, cred := range identity.Credentials {
			byAccess[cred.AccessKey] = identity
		}
	}
	readActions := strings.Join(byAccess["AKREAD"].Actions, ",")
	if !strings.Contains(readActions, "Read:my-bucket") || strings.Contains(readActions, "Write:my-bucket") {
		t.Errorf("read-only key actions = %q, want bucket-scoped Read/List only", readActions)
	}
	writeActions := strings.Join(byAccess["AKWRITE"].Actions, ",")
	for _, want := range []string{"Write:my-bucket", "WriteAcp:my-bucket", "List:my-bucket"} {
		if !strings.Contains(writeActions, want) {
			t.Errorf("write key actions = %q, missing %s", writeActions, want)
		}
	}
	if _, present := byAccess["AKDEAD"]; present {
		t.Error("revoked key must not appear in s3.json")
	}
	if _, present := byAccess["admin-access"]; !present {
		t.Error("admin identity missing")
	}
}

func TestGarageConfigTOML(t *testing.T) {
	withHost := garageConfigTOML("rpcsecret", "admintoken", "meghify", "s3-files.example.com")
	for _, want := range []string{
		`metadata_dir = "/data/meta"`,
		`data_dir = "/data/data"`,
		`replication_factor = 1`,
		`rpc_secret = "rpcsecret"`,
		`s3_region = "meghify"`,
		`api_bind_addr = "[::]:3900"`,
		`public_endpoint = "https://s3-files.example.com"`,
		`admin_token = "admintoken"`,
	} {
		if !strings.Contains(withHost, want) {
			t.Errorf("garage.toml missing %q:\n%s", want, withHost)
		}
	}
	withoutHost := garageConfigTOML("rpcsecret", "admintoken", "meghify", "")
	if strings.Contains(withoutHost, "public_endpoint") {
		t.Error("public_endpoint must be omitted without a host")
	}
}

func TestS3SignedCallAuthorizationHeader(t *testing.T) {
	var gotAuth, gotPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`<ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"></ListBucketResult>`))
	}))
	defer server.Close()

	status, _, err := s3SignedCall(context.Background(), server.URL, "us-east-1", "AKIDEXAMPLE", "secret", http.MethodGet, "my-bucket", map[string]string{"list-type": "2", "max-keys": "1"})
	if err != nil {
		t.Fatal(err)
	}
	if status != 200 {
		t.Fatalf("status = %d", status)
	}
	if gotPath != "/my-bucket" {
		t.Errorf("path = %q, want /my-bucket", gotPath)
	}
	if !strings.HasPrefix(gotAuth, "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/") ||
		!strings.Contains(gotAuth, "/us-east-1/s3/aws4_request") ||
		!strings.Contains(gotAuth, "SignedHeaders=host;x-amz-content-sha256;x-amz-date") ||
		!strings.Contains(gotAuth, "Signature=") {
		t.Errorf("unexpected Authorization header: %q", gotAuth)
	}
}
