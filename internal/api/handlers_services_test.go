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
