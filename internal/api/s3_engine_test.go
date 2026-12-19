package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tamalmaity-dev/meghify/internal/auth"
	"github.com/tamalmaity-dev/meghify/internal/config"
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
	escaped := garageConfigTOML("rpc\"secret\n[evil]", "token\\", "us-east-1", "safe.example.com")
	if !strings.Contains(escaped, `rpc_secret = "rpc\"secret\n[evil]"`) || !strings.Contains(escaped, `admin_token = "token\\"`) {
		t.Errorf("garage.toml did not escape TOML strings:\n%s", escaped)
	}
}

func TestS3DefaultEndpointHost(t *testing.T) {
	server := &Server{cfg: &config.Config{PublicURL: "http://203.0.113.10:8080"}}
	if got, want := server.s3DefaultEndpointHost(context.Background(), "Files", "abc12345-6789", ""), "s3-files-abc123.203.0.113.10.sslip.io"; got != want {
		t.Errorf("IP panel fallback = %q, want %q", got, want)
	}
	server.cfg.PublicURL = "https://panel.example.com"
	if got, want := server.s3DefaultEndpointHost(context.Background(), "Files", "abc12345-6789", ""), "s3-files-abc123.panel.example.com"; got != want {
		t.Errorf("domain panel default = %q, want %q", got, want)
	}
	server.cfg.PublicURL = "http://localhost:8080"
	if got := server.s3DefaultEndpointHost(context.Background(), "Files", "abc12345-6789", ""); got != "" {
		t.Errorf("localhost panel with no public IP = %q, want empty", got)
	}
}

func TestNormalizeS3EndpointHost(t *testing.T) {
	good := map[string]string{
		"s3-files.example.com":    "s3-files.example.com",
		" S3.Files.Example.COM. ": "s3.files.example.com",
		"":                        "",
	}
	for in, want := range good {
		got, err := normalizeS3EndpointHost(in)
		if err != nil || got != want {
			t.Errorf("normalizeS3EndpointHost(%q) = %q, %v; want %q, nil", in, got, err, want)
		}
	}
	for _, in := range []string{
		"https://s3.example.com",
		"bad host.example.com",
		"example.com/path",
		"example.com:443",
		"example.com\"\n[evil]",
		"s3.example.com`",
		"203.0.113.10",
		"localhost",
		`evil.com\`,
	} {
		if got, err := normalizeS3EndpointHost(in); err == nil {
			t.Errorf("normalizeS3EndpointHost(%q) = %q, want error", in, got)
		}
	}
}

func TestS3SignedCallEncodesObjectKeysAndQueries(t *testing.T) {
	var gotPath, gotRawQuery, gotAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.EscapedPath()
		gotRawQuery = r.URL.RawQuery
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	status, _, err := s3SignedCallWithKey(context.Background(), server.URL, "us-east-1", "AKID", "secret", http.MethodDelete, "my-bucket", "dir/my file+1.txt", map[string]string{"x": "a b"})
	if err != nil {
		t.Fatal(err)
	}
	if status != http.StatusNoContent {
		t.Fatalf("status = %d", status)
	}
	if gotPath != "/my-bucket/dir/my%20file%2B1.txt" {
		t.Errorf("escaped path = %q", gotPath)
	}
	if gotRawQuery != "x=a%20b" {
		t.Errorf("raw query = %q", gotRawQuery)
	}
	if !strings.Contains(gotAuth, "Signature=") {
		t.Errorf("missing signature: %q", gotAuth)
	}
}

// The generated compose view mirrors the two-service SeaweedFS layout
// and must never leak the panel admin secret.
func TestS3ComposeYAMLRedactsSecrets(t *testing.T) {
	handle, err := db.OpenPath("file:" + filepath.ToSlash(filepath.Join(t.TempDir(), "s3-compose.db")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = handle.Close() })
	store := db.OpenStore(handle)
	box, err := auth.NewSecretBox("test-secret-at-least-16-chars")
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{store: store, auth: auth.NewService(store, box, &config.Config{}), logger: slog.Default()}
	ctx := context.Background()
	if err := store.Projects.CreateProject(ctx, &db.Project{ID: "p1", Name: "Tools"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Projects.CreateEnvironment(ctx, &db.Environment{ID: "env-1", ProjectID: "p1", Name: "production"}); err != nil {
		t.Fatal(err)
	}
	sealed, err := server.auth.Seal("topsecret-admin-password")
	if err != nil {
		t.Fatal(err)
	}
	st := &db.S3Storage{
		ID: "storage-1", EnvironmentID: "env-1", Name: "files", Engine: db.S3EngineSeaweedFS,
		Image: "chrislusf/seaweedfs:4.53", Status: db.StatusRunning, Region: "us-east-1",
		AdminAccessKey: "meghify-admin-abc12345", AdminSecretEnc: sealed,
		LoopbackPort: 18333, ForcePathStyle: true, Swappiness: -1,
		ExtraEnv: []db.S3EnvVar{{Key: "API_KEY", Value: "super-secret-extra"}},
	}
	if err := store.ObjectStorage.CreateS3Storage(ctx, st); err != nil {
		t.Fatal(err)
	}
	compose, err := server.s3ComposeYAML(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"seaweedfs-master:",
		"seaweedfs-admin:",
		"image: 'chrislusf/seaweedfs:4.53'",
		"-adminPassword=${SERVICE_PASSWORD_ADMIN}",
		"127.0.0.1:18333:8333",
		"condition: service_healthy",
	} {
		if !strings.Contains(compose, want) {
			t.Errorf("compose missing %q:\n%s", want, compose)
		}
	}
	if strings.Contains(compose, "topsecret-admin-password") {
		t.Errorf("compose leaked the admin secret:\n%s", compose)
	}
	if strings.Contains(compose, "super-secret-extra") {
		t.Errorf("compose leaked an extra env value:\n%s", compose)
	}
	if !strings.Contains(compose, "API_KEY=${API_KEY}") {
		t.Errorf("compose should redact extra env values:\n%s", compose)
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
