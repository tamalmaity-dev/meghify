package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/tamalmaity-dev/meghify/internal/db"
	"github.com/tamalmaity-dev/meghify/internal/notify"
)

func emailTestServer(t *testing.T) (*Server, *notify.Service) {
	t.Helper()
	handle, err := db.OpenPath("file:" + filepath.ToSlash(filepath.Join(t.TempDir(), "email.db")))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = handle.Close() })
	store := db.OpenStore(handle)
	svc := notify.New(store,
		func(sealed string) (string, error) { return strings.TrimPrefix(sealed, "sealed:"), nil },
		func(plain string) (string, error) { return "sealed:" + plain, nil },
		slog.Default())
	server := &Server{store: store, logger: slog.Default(), notifier: svc}
	return server, svc
}

func emailRouter(server *Server) http.Handler {
	router := chi.NewRouter()
	router.Get("/settings/email", server.emailSettings)
	router.Put("/settings/email", server.updateEmailSettings)
	router.Post("/settings/email/test", server.testEmailSettings)
	router.Post("/settings/email/dkim", server.generateDKIM)
	return router
}

func TestEmailSettingsSaveLoadAndPassword(t *testing.T) {
	server, _ := emailTestServer(t)
	router := emailRouter(server)

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/settings/email", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("get: %d %s", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), `"enabled":false`) {
		t.Fatalf("defaults = %s", recorder.Body.String())
	}

	body := `{"enabled":true,"host":"smtp.example.com","port":587,"encryption":"starttls","username":"panel","password":"s3cret","fromAddress":"panel@example.com","fromName":"Meghify","recipients":["ops@example.com, dev@example.com"],"notifyDeploymentSuccess":true,"notifyDeploymentFailure":true,"notifyResourceGuard":false,"notifyMalwareFindings":true}`
	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPut, "/settings/email", strings.NewReader(body)))
	if recorder.Code != http.StatusOK {
		t.Fatalf("put: %d %s", recorder.Code, recorder.Body.String())
	}
	if strings.Contains(recorder.Body.String(), "s3cret") {
		t.Fatalf("response leaked the SMTP password: %s", recorder.Body.String())
	}
	var got emailSettingsResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.Enabled || !got.PasswordSet || len(got.Recipients) != 2 {
		t.Fatalf("saved = %+v", got)
	}

	// Legacy payload shape (recipientsText instead of recipients) from a
	// cached older settings page is accepted and split.
	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPut, "/settings/email",
		strings.NewReader(`{"enabled":true,"host":"smtp.example.com","port":587,"encryption":"starttls","fromAddress":"panel@example.com","recipientsText":"ops@example.com\ndev@example.com"}`)))
	if recorder.Code != http.StatusOK {
		t.Fatalf("recipientsText payload: %d %s, want 200", recorder.Code, recorder.Body.String())
	}
	var legacy emailSettingsResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &legacy); err != nil {
		t.Fatal(err)
	}
	if len(legacy.Recipients) != 2 {
		t.Fatalf("legacy recipients = %+v, want 2 parsed", legacy.Recipients)
	}

	// Invalid recipient rejected.
	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPut, "/settings/email",
		strings.NewReader(`{"enabled":true,"host":"smtp.example.com","fromAddress":"panel@example.com","recipients":["not-an-email"]}`)))
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("bad recipient: %d %s, want 400", recorder.Code, recorder.Body.String())
	}

	// Enabled without a host rejected.
	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPut, "/settings/email",
		strings.NewReader(`{"enabled":true,"fromAddress":"panel@example.com","recipients":["ops@example.com"]}`)))
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("missing host: %d %s, want 400", recorder.Code, recorder.Body.String())
	}
}

func TestEmailTestEndpoint(t *testing.T) {
	server, svc := emailTestServer(t)
	router := emailRouter(server)
	ctx := context.Background()
	if err := svc.SaveConfig(ctx, notify.Config{
		Enabled: true, Host: "smtp.example.com", Port: 587, Encryption: notify.EncryptionStartTLS,
		FromAddress: "panel@example.com", Recipients: []string{"ops@example.com"},
	}); err != nil {
		t.Fatal(err)
	}

	sent := 0
	svc.SendFunc = func(_ context.Context, _ notify.Config, _ notify.Message) error {
		sent++
		return nil
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/settings/email/test", nil))
	if recorder.Code != http.StatusOK || sent != 1 {
		t.Fatalf("test send: %d sent=%d %s", recorder.Code, sent, recorder.Body.String())
	}

	svc.SendFunc = func(_ context.Context, _ notify.Config, _ notify.Message) error {
		return errors.New("dial refused")
	}
	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/settings/email/test", nil))
	if recorder.Code != http.StatusBadGateway {
		t.Fatalf("failing test send: %d %s, want 502", recorder.Code, recorder.Body.String())
	}
}

func TestGenerateDKIMEndpoint(t *testing.T) {
	server, svc := emailTestServer(t)
	router := emailRouter(server)

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/settings/email/dkim",
		strings.NewReader(`{"domain":"Example.COM","selector":"meghify"}`)))
	if recorder.Code != http.StatusOK {
		t.Fatalf("generate: %d %s", recorder.Code, recorder.Body.String())
	}
	var got struct {
		Domain   string `json:"domain"`
		Selector string `json:"selector"`
		DNSName  string `json:"dnsName"`
		DNSValue string `json:"dnsValue"`
		SPFValue string `json:"spfValue"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Domain != "example.com" || got.DNSName != "meghify._domainkey.example.com" ||
		!strings.HasPrefix(got.DNSValue, "v=DKIM1; k=rsa; p=") {
		t.Fatalf("dkim record = %+v", got)
	}

	// The key persists: config now reports a DKIM key + DNS record.
	cfg, err := svc.LoadConfig(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DKIMPrivatePEM == "" || cfg.DirectDomain != "example.com" {
		t.Fatalf("stored cfg = %+v", cfg)
	}
	resp := emailResponse(cfg)
	if !resp.HasDKIMKey || resp.DkimDNSName != "meghify._domainkey.example.com" || resp.DkimDNSValue == "" {
		t.Fatalf("response = %+v", resp)
	}
}
