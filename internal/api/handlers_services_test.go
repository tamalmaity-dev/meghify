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

	"github.com/go-chi/chi/v5"

	"github.com/tamalmaity-dev/meghify/internal/auth"
	"github.com/tamalmaity-dev/meghify/internal/config"
	"github.com/tamalmaity-dev/meghify/internal/db"
	"github.com/tamalmaity-dev/meghify/internal/services"
)

func newManagedServiceTestServer(t *testing.T) (*Server, http.Handler, string) {
	t.Helper()
	handle, err := db.OpenPath("file:" + filepath.ToSlash(filepath.Join(t.TempDir(), "services.db")))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = handle.Close() })
	store := db.OpenStore(handle)
	box, err := auth.NewSecretBox("test-secret-at-least-16-chars")
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{
		store:  store,
		auth:   auth.NewService(store, box, &config.Config{DataDir: t.TempDir()}),
		cfg:    &config.Config{DataDir: t.TempDir()},
		logger: slog.Default(),
	}
	ctx := context.Background()
	if err := store.Projects.CreateProject(ctx, &db.Project{ID: "p1", Name: "Tools"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Projects.CreateEnvironment(ctx, &db.Environment{ID: "env-1", ProjectID: "p1", Name: "production"}); err != nil {
		t.Fatal(err)
	}

	router := chi.NewRouter()
	router.Route("/services", func(r chi.Router) {
		r.Get("/", server.listServices)
		r.Post("/", server.createService)
		r.Get("/{id}", server.getService)
		r.Put("/{id}", server.updateService)
		r.Delete("/{id}", server.deleteService)
		r.Post("/{id}/deploy", server.deployService)
		r.Post("/{id}/regenerate-host", server.regenerateServiceHost)
		r.Post("/{id}/check-domain", server.checkServiceDomain)
		r.Post("/{id}/certificate", server.checkServiceCertificate)
		r.Get("/{id}/credentials", server.serviceCredentials)
	})
	return server, router, "env-1"
}

func TestCreateManagedServiceGeneratesStackAndCredentials(t *testing.T) {
	for _, kind := range []string{services.KindAppwrite, services.KindSupabase, services.KindDirectus, services.KindPocketBase} {
		t.Run(kind, func(t *testing.T) {
			server, router, envID := newManagedServiceTestServer(t)
			body := `{"environmentId":"` + envID + `","kind":"` + kind +
				`","name":"backend","endpointHost":"backend.example.com"}`
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/services", strings.NewReader(body)))
			if rec.Code != http.StatusCreated {
				t.Fatalf("create = %d: %s", rec.Code, rec.Body.String())
			}
			var payload servicePayload
			if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
				t.Fatalf("decode create: %v", err)
			}
			if payload.Kind != kind || payload.EndpointHost != "backend.example.com" {
				t.Fatalf("unexpected payload: %+v", payload)
			}
			// Panel links show the clean bare hostname for every kind,
			// including PocketBase whose admin UI lives at /_/ (the proxy
			// root redirects there instead of exposing the subpath in URLs).
			if payload.PublicURL != "https://backend.example.com" ||
				payload.ConsoleURL != "https://backend.example.com" {
				t.Fatalf("unexpected public/console urls: %+v", payload)
			}
			if payload.Status != db.StatusDeploying {
				t.Fatalf("status = %q, want deploying", payload.Status)
			}
			stored, err := server.store.Resources.ServiceByID(context.Background(), payload.ID)
			if err != nil {
				t.Fatal(err)
			}
			if stored.CredentialsEnc == "" || stored.Assets == "" || stored.Compose == "" {
				t.Fatal("managed service did not persist compose, assets and sealed credentials")
			}
			if strings.Contains(stored.CredentialsEnc, "SERVICE_PASSWORD") {
				t.Fatal("credentials were stored in plaintext")
			}
			for _, want := range []string{
				"meghify-svc-" + payload.ID + "-envoy",
			} {
				if kind == services.KindSupabase && !strings.Contains(stored.Compose, want) {
					t.Errorf("supabase compose missing %q", want)
				}
			}
			if kind == services.KindAppwrite && !strings.Contains(stored.Compose, "container_name: meghify-svc-"+payload.ID+"-api") {
				t.Error("appwrite compose missing api container_name")
			}
			if kind == services.KindDirectus && !strings.Contains(stored.Compose, "container_name: meghify-svc-"+payload.ID+"-directus") {
				t.Error("directus compose missing directus container_name")
			}
			if kind == services.KindPocketBase && !strings.Contains(stored.Compose, "container_name: meghify-svc-"+payload.ID+"-pocketbase") {
				t.Error("pocketbase compose missing pocketbase container_name")
			}
			if !strings.Contains(stored.Compose, services.AssetRootToken) && kind == services.KindSupabase {
				t.Error("expected asset root token in stored compose")
			}

			credsRec := httptest.NewRecorder()
			router.ServeHTTP(credsRec, httptest.NewRequest(http.MethodGet, "/services/"+payload.ID+"/credentials", nil))
			if credsRec.Code != http.StatusOK {
				t.Fatalf("credentials = %d: %s", credsRec.Code, credsRec.Body.String())
			}
			var creds serviceCredentialsPayload
			if err := json.Unmarshal(credsRec.Body.Bytes(), &creds); err != nil {
				t.Fatalf("decode credentials: %v", err)
			}
			if creds.Endpoint != "https://backend.example.com" {
				t.Fatalf("endpoint = %q", creds.Endpoint)
			}
			if creds.ConsoleURL != "" && creds.ConsoleURL != "https://backend.example.com" {
				t.Fatalf("consoleUrl = %q, want bare host", creds.ConsoleURL)
			}
			if creds.DashboardURL != "" && creds.DashboardURL != "https://backend.example.com" {
				t.Fatalf("dashboardUrl = %q, want bare host", creds.DashboardURL)
			}
			if kind == services.KindSupabase && (creds.Username == "" || creds.Password == "" || creds.AnonKey == "" || creds.ServiceRoleKey == "") {
				t.Fatalf("incomplete supabase credentials: %+v", creds)
			}
		})
	}
}

func TestManagedServiceHostUpdateKeepsSecretsAndRerenders(t *testing.T) {
	server, router, envID := newManagedServiceTestServer(t)
	createBody := `{"environmentId":"` + envID + `","kind":"supabase","name":"backend","endpointHost":"old.example.com"}`
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/services", strings.NewReader(createBody)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d: %s", rec.Code, rec.Body.String())
	}
	var created servicePayload
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	before, err := server.store.Resources.ServiceByID(context.Background(), created.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate the initial deploy having completed: the host is baked into
	// Supabase's compose env, so the host change must queue a redeploy.
	if err := server.store.Resources.PatchServiceStatus(context.Background(), created.ID, db.StatusRunning); err != nil {
		t.Fatal(err)
	}
	drainPendingJobs(t, server)
	updateRec := httptest.NewRecorder()
	router.ServeHTTP(updateRec, httptest.NewRequest(http.MethodPut, "/services/"+created.ID,
		strings.NewReader(`{"name":"backend-2","description":"new","endpointHost":"new.example.com"}`)))
	if updateRec.Code != http.StatusOK {
		t.Fatalf("update = %d: %s", updateRec.Code, updateRec.Body.String())
	}
	after, err := server.store.Resources.ServiceByID(context.Background(), created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.EndpointHost != "new.example.com" || after.Name != "backend-2" || after.Description != "new" {
		t.Fatalf("update not persisted: %+v", after)
	}
	if after.CredentialsEnc != before.CredentialsEnc {
		t.Error("host change rotated the sealed credentials")
	}
	if !strings.Contains(after.Compose, "https://new.example.com") || strings.Contains(after.Compose, "https://old.example.com") {
		t.Error("compose was not re-rendered for the new host")
	}
	if after.Status != db.StatusDeploying {
		t.Errorf("status after host change = %q, want deploying", after.Status)
	}
	if pending, err := server.store.Jobs.PendingCount(context.Background()); err != nil || pending == 0 {
		t.Errorf("host change with changed compose did not queue a redeploy (pending=%d, err=%v)", pending, err)
	}
	var updatePayload servicePayload
	if err := json.Unmarshal(updateRec.Body.Bytes(), &updatePayload); err != nil {
		t.Fatal(err)
	}
	if updatePayload.PendingRedeploy {
		t.Error("pending-redeploy badge must stay hidden while the auto-queued redeploy is in flight")
	}
	// A saved-but-undeployed definition is only flagged once no deploy is
	// running (e.g. after a config/env save that does not auto-deploy).
	ctx := context.Background()
	if err := server.store.Resources.PatchServiceDeployedHash(ctx, created.ID, "old-deployed-hash"); err != nil {
		t.Fatal(err)
	}
	if err := server.store.Resources.PatchServiceStatus(ctx, created.ID, db.StatusRunning); err != nil {
		t.Fatal(err)
	}
	getRec := httptest.NewRecorder()
	router.ServeHTTP(getRec, httptest.NewRequest(http.MethodGet, "/services/"+created.ID, nil))
	var getPayload servicePayload
	if err := json.Unmarshal(getRec.Body.Bytes(), &getPayload); err != nil {
		t.Fatal(err)
	}
	if !getPayload.PendingRedeploy {
		t.Error("saved-but-undeployed definition should flag pending redeploy when running")
	}
}

func drainPendingJobs(t *testing.T, server *Server) {
	t.Helper()
	for {
		job, err := server.store.Jobs.Claim(context.Background())
		if err != nil {
			t.Fatalf("claim job: %v", err)
		}
		if job == nil {
			return
		}
		if err := server.store.Jobs.Complete(context.Background(), job.ID); err != nil {
			t.Fatalf("complete job: %v", err)
		}
	}
}

func TestPocketBaseRegeneratedHostSavesAndStaysBare(t *testing.T) {
	server, router, envID := newManagedServiceTestServer(t)
	ctx := context.Background()
	if err := server.store.SetSetting(ctx, settingPublicIPv4, "203.0.113.10"); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/services",
		strings.NewReader(`{"environmentId":"`+envID+`","kind":"pocketbase","name":"pocketbase","endpointHost":"pocketbase-old.203.0.113.10.sslip.io"}`)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d: %s", rec.Code, rec.Body.String())
	}
	var created servicePayload
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	// Simulate the initial deploy having completed and settled: PocketBase's
	// compose does not reference the hostname, so regenerating + saving is
	// routing-only — routes re-push immediately with no redeploy and the
	// running status stays untouched.
	if err := server.store.Resources.PatchServiceStatus(ctx, created.ID, db.StatusRunning); err != nil {
		t.Fatal(err)
	}
	drainPendingJobs(t, server)
	before, err := server.store.Resources.ServiceByID(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}

	regenRec := httptest.NewRecorder()
	router.ServeHTTP(regenRec, httptest.NewRequest(http.MethodPost, "/services/"+created.ID+"/regenerate-host", nil))
	if regenRec.Code != http.StatusOK {
		t.Fatalf("regenerate = %d: %s", regenRec.Code, regenRec.Body.String())
	}
	var regen struct {
		EndpointHost string `json:"endpointHost"`
	}
	if err := json.Unmarshal(regenRec.Body.Bytes(), &regen); err != nil {
		t.Fatal(err)
	}
	if regen.EndpointHost == "" || regen.EndpointHost == created.EndpointHost ||
		!strings.HasSuffix(regen.EndpointHost, ".203.0.113.10.sslip.io") {
		t.Fatalf("unexpected regenerated host %q (old %q)", regen.EndpointHost, created.EndpointHost)
	}

	saveRec := httptest.NewRecorder()
	router.ServeHTTP(saveRec, httptest.NewRequest(http.MethodPut, "/services/"+created.ID,
		strings.NewReader(`{"endpointHost":"`+regen.EndpointHost+`","searchIndexing":true,"wwwRedirect":"","tlsEnabled":true}`)))
	if saveRec.Code != http.StatusOK {
		t.Fatalf("save = %d: %s", saveRec.Code, saveRec.Body.String())
	}
	var saved servicePayload
	if err := json.Unmarshal(saveRec.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	wantBase := "https://" + regen.EndpointHost
	if saved.EndpointHost != regen.EndpointHost || saved.PublicURL != wantBase || saved.ConsoleURL != wantBase {
		t.Fatalf("saved service does not expose the new bare hostname: %+v", saved)
	}
	if strings.Contains(saved.ConsoleURL, "/_/") || strings.Contains(saved.PublicURL, "/_/") {
		t.Fatalf("panel URLs must not expose PocketBase's /_/ dashboard subpath: %+v", saved)
	}
	if saved.Status != db.StatusRunning {
		t.Fatalf("routing-only host change altered status to %q, want running (no redeploy)", saved.Status)
	}
	if pending, err := server.store.Jobs.PendingCount(ctx); err != nil || pending != 0 {
		t.Fatalf("routing-only host change queued a redeploy (pending=%d, err=%v)", pending, err)
	}
	stored, err := server.store.Resources.ServiceByID(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.EndpointHost != regen.EndpointHost {
		t.Fatalf("stored endpointHost = %q, want %q", stored.EndpointHost, regen.EndpointHost)
	}
	if stored.Compose != before.Compose || stored.Assets != before.Assets {
		t.Fatal("routing-only host change rewrote the PocketBase compose/assets")
	}
	if saved.PendingRedeploy {
		t.Fatal("routing-only host change must not flag a pending redeploy")
	}

	credsRec := httptest.NewRecorder()
	router.ServeHTTP(credsRec, httptest.NewRequest(http.MethodGet, "/services/"+created.ID+"/credentials", nil))
	if credsRec.Code != http.StatusOK {
		t.Fatalf("credentials = %d: %s", credsRec.Code, credsRec.Body.String())
	}
	var creds serviceCredentialsPayload
	if err := json.Unmarshal(credsRec.Body.Bytes(), &creds); err != nil {
		t.Fatal(err)
	}
	if creds.Endpoint != wantBase || creds.DashboardURL != wantBase {
		t.Fatalf("credentials payload should use the new bare host: %+v", creds)
	}
}

func TestServiceDomainDiagnosticsAndRedirectToggle(t *testing.T) {
	server, router, envID := newManagedServiceTestServer(t)
	ctx := context.Background()
	if err := server.store.SetSetting(ctx, settingPublicIPv4, "203.0.113.10"); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/services",
		strings.NewReader(`{"environmentId":"`+envID+`","kind":"pocketbase","name":"pocketbase","endpointHost":"app.example.com"}`)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d: %s", rec.Code, rec.Body.String())
	}
	var created servicePayload
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if !created.RedirectHTTPS {
		t.Fatal("new services must default to HTTP->HTTPS redirect enabled")
	}
	if err := server.store.Resources.PatchServiceStatus(ctx, created.ID, db.StatusRunning); err != nil {
		t.Fatal(err)
	}
	drainPendingJobs(t, server)

	// Hostname routing options toggle through a routing-only save: no
	// deploy queued, status untouched.
	offRec := httptest.NewRecorder()
	router.ServeHTTP(offRec, httptest.NewRequest(http.MethodPut, "/services/"+created.ID,
		strings.NewReader(`{"redirectHttps":false}`)))
	if offRec.Code != http.StatusOK {
		t.Fatalf("redirect toggle = %d: %s", offRec.Code, offRec.Body.String())
	}
	var offPayload servicePayload
	if err := json.Unmarshal(offRec.Body.Bytes(), &offPayload); err != nil {
		t.Fatal(err)
	}
	if offPayload.RedirectHTTPS || offPayload.Status != db.StatusRunning {
		t.Fatalf("redirect toggle should be routing-only: %+v", offPayload)
	}
	if pending, err := server.store.Jobs.PendingCount(ctx); err != nil || pending != 0 {
		t.Fatalf("redirect toggle queued a deploy (pending=%d, err=%v)", pending, err)
	}
	stored, err := server.store.Resources.ServiceByID(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.RedirectHTTPS {
		t.Fatal("redirectHttps was not persisted")
	}

	// DNS check compares the resolved host with the node public IPv4;
	// localhost resolves to 127.0.0.1, so against 203.0.113.10 it is a
	// mismatch (deterministic, no external DNS dependency).
	stored.EndpointHost = "localhost"
	if err := server.store.Resources.UpdateService(ctx, stored); err != nil {
		t.Fatal(err)
	}
	checkRec := httptest.NewRecorder()
	router.ServeHTTP(checkRec, httptest.NewRequest(http.MethodPost, "/services/"+created.ID+"/check-domain", nil))
	if checkRec.Code != http.StatusOK {
		t.Fatalf("check-domain = %d: %s", checkRec.Code, checkRec.Body.String())
	}
	var checked servicePayload
	if err := json.Unmarshal(checkRec.Body.Bytes(), &checked); err != nil {
		t.Fatal(err)
	}
	if checked.DNSStatus != "mismatch" || checked.DNSCheckedAt == nil {
		t.Fatalf("dns check not reflected in payload: %+v", checked)
	}
	stored, err = server.store.Resources.ServiceByID(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.DNSStatus != "mismatch" || stored.DNSCheckedAt == nil {
		t.Fatalf("dns check not persisted: %+v", stored)
	}

	// Live certificate inspection answers with the DomainCertificate shape.
	certRec := httptest.NewRecorder()
	router.ServeHTTP(certRec, httptest.NewRequest(http.MethodPost, "/services/"+created.ID+"/certificate", nil))
	if certRec.Code != http.StatusOK {
		t.Fatalf("certificate = %d: %s", certRec.Code, certRec.Body.String())
	}
	var cert map[string]any
	if err := json.Unmarshal(certRec.Body.Bytes(), &cert); err != nil {
		t.Fatal(err)
	}
	if cert["host"] != "localhost" {
		t.Fatalf("certificate host = %v, want localhost", cert["host"])
	}
}

func TestManagedServiceDeleteRemovesRow(t *testing.T) {
	server, router, envID := newManagedServiceTestServer(t)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/services",
		strings.NewReader(`{"environmentId":"`+envID+`","kind":"appwrite","name":"backend","endpointHost":"backend.example.com"}`)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d: %s", rec.Code, rec.Body.String())
	}
	var created servicePayload
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if err := server.store.Resources.PatchServiceStatus(context.Background(), created.ID, db.StatusStopped); err != nil {
		t.Fatal(err)
	}
	delRec := httptest.NewRecorder()
	router.ServeHTTP(delRec, httptest.NewRequest(http.MethodDelete, "/services/"+created.ID, nil))
	if delRec.Code != http.StatusOK {
		t.Fatalf("delete = %d: %s", delRec.Code, delRec.Body.String())
	}
	if _, err := server.store.Resources.ServiceByID(context.Background(), created.ID); err == nil {
		t.Fatal("service row still exists after delete")
	}
}
