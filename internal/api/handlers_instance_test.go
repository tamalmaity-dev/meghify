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

	"github.com/tamalmaity-dev/meghify/internal/config"
	"github.com/tamalmaity-dev/meghify/internal/db"
)

func instanceTestServer(t *testing.T) (*Server, *db.Store) {
	t.Helper()
	handle, err := db.OpenPath("file:" + filepath.ToSlash(filepath.Join(t.TempDir(), "instance.db")))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = handle.Close() })
	store := db.OpenStore(handle)
	server := &Server{
		store:  store,
		logger: slog.Default(),
		cfg:    &config.Config{PublicURL: "http://203.0.113.10:8080"},
	}
	return server, store
}

func instanceRouter(server *Server) http.Handler {
	router := chi.NewRouter()
	router.Get("/settings/general", server.instanceSettings)
	router.Put("/settings/general", server.updateInstanceSettings)
	router.Post("/settings/network/detect", server.detectNetworkAddresses)
	return router
}

func TestInstanceSettingsDefaultsToEnvURL(t *testing.T) {
	server, _ := instanceTestServer(t)
	recorder := httptest.NewRecorder()
	instanceRouter(server).ServeHTTP(recorder,
		httptest.NewRequest(http.MethodGet, "/settings/general", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", recorder.Code, recorder.Body.String())
	}
	var got instanceSettingsResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.PublicURL != "http://203.0.113.10:8080" || got.PublicURLOverride {
		t.Fatalf("defaults = %+v, want the env URL without override", got)
	}
	if got.EnvPublicURL != "http://203.0.113.10:8080" {
		t.Fatalf("envPublicUrl = %q", got.EnvPublicURL)
	}
}

func TestInstanceSettingsSaveAndEffectiveURL(t *testing.T) {
	server, store := instanceTestServer(t)
	router := instanceRouter(server)

	body := strings.NewReader(`{"publicUrl":"https://panel.example.com/","instanceName":"My Panel","publicIpv4":"203.0.113.99","publicIpv6":"2001:db8::99"}`)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPut, "/settings/general", body))
	if recorder.Code != http.StatusOK {
		t.Fatalf("put status = %d: %s", recorder.Code, recorder.Body.String())
	}
	var got instanceSettingsResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.PublicURL != "https://panel.example.com" || !got.PublicURLOverride {
		t.Fatalf("saved = %+v, want normalized https override", got)
	}
	if got.InstanceName != "My Panel" || got.PublicIPv4 != "203.0.113.99" || got.PublicIPv6 != "2001:db8::99" {
		t.Fatalf("saved fields = %+v", got)
	}
	// The effective URL helper (auth cookie, GitHub webhooks, domains)
	// must see the override immediately.
	if effective := server.publicURL(context.Background()); effective != "https://panel.example.com" {
		t.Fatalf("effective public URL = %q", effective)
	}

	// Clearing the URL falls back to the environment value.
	body = strings.NewReader(`{"publicUrl":"","instanceName":"","publicIpv4":"","publicIpv6":""}`)
	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPut, "/settings/general", body))
	if recorder.Code != http.StatusOK {
		t.Fatalf("clear status = %d: %s", recorder.Code, recorder.Body.String())
	}
	_ = json.Unmarshal(recorder.Body.Bytes(), &got)
	if got.PublicURL != "http://203.0.113.10:8080" || got.PublicURLOverride {
		t.Fatalf("after clear = %+v, want env fallback", got)
	}
	_ = store
}

func TestInstanceSettingsValidation(t *testing.T) {
	server, _ := instanceTestServer(t)
	router := instanceRouter(server)
	cases := []string{
		`{"publicUrl":"ftp://panel.example.com"}`,
		`{"publicUrl":"panel.example.com"}`,
		`{"publicUrl":"https://panel.example.com/some/path"}`,
		`{"publicUrl":"https://user:pass@panel.example.com"}`,
		`{"publicIpv4":"999.1.1.1"}`,
		`{"publicIpv4":"2001:db8::1"}`,
		`{"publicIpv6":"203.0.113.1"}`,
		`{"instanceName":"` + strings.Repeat("x", 41) + `"}`,
	}
	for _, body := range cases {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPut, "/settings/general", strings.NewReader(body)))
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("body %s: status = %d, want 400 (%s)", body, recorder.Code, recorder.Body.String())
		}
	}
}

func TestDetectNetworkAddresses(t *testing.T) {
	server, _ := instanceTestServer(t)

	v4 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("203.0.113.55\n"))
	}))
	defer v4.Close()
	v6 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("2001:db8::55\n"))
	}))
	defer v6.Close()

	oldV4, oldV6 := publicIPv4EchoURLs, publicIPv6EchoURLs
	publicIPv4EchoURLs = []string{v4.URL}
	publicIPv6EchoURLs = []string{v6.URL}
	defer func() { publicIPv4EchoURLs, publicIPv6EchoURLs = oldV4, oldV6 }()

	recorder := httptest.NewRecorder()
	instanceRouter(server).ServeHTTP(recorder,
		httptest.NewRequest(http.MethodPost, "/settings/network/detect", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("detect status = %d: %s", recorder.Code, recorder.Body.String())
	}
	var got struct {
		IPv4 string `json:"ipv4"`
		IPv6 string `json:"ipv6"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.IPv4 != "203.0.113.55" || got.IPv6 != "2001:db8::55" {
		t.Fatalf("detected = %+v", got)
	}
}
