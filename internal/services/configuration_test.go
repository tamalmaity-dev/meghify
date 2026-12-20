package services

import (
	"strings"
	"testing"
)

func fieldByKey(t *testing.T, fields []ConfigurationField, key string) ConfigurationField {
	t.Helper()
	for _, f := range fields {
		if f.Key == key {
			return f
		}
	}
	t.Fatalf("no configuration field for %s in %+v", key, fields)
	return ConfigurationField{}
}

func TestConfigurationFieldsDirectus(t *testing.T) {
	secrets, err := GenerateSecrets(KindDirectus)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := Render(KindDirectus, "11111111-2222-3333-4444-555555555555", "cms.example.com", secrets.Values)
	if err != nil {
		t.Fatal(err)
	}
	generated := map[string]bool{}
	for _, v := range secrets.Values {
		if v != "" {
			generated[v] = true
		}
	}
	def, _ := DefinitionFor(KindDirectus)
	fields := ConfigurationFields(rendered.Compose, def, generated, secrets.Values)

	email := fieldByKey(t, fields, "ADMIN_EMAIL")
	if email.Category != "Admin account" || email.Status != "configured" || email.Source != "generated" ||
		email.ConfigKey != "SERVICE_ADMIN_EMAIL" || !email.Editable {
		t.Fatalf("admin email field = %+v", email)
	}
	pass := fieldByKey(t, fields, "ADMIN_PASSWORD")
	if !pass.Secret || pass.ConfigKey != "SERVICE_PASSWORD_ADMIN" || !pass.Editable {
		t.Fatalf("admin password field = %+v", pass)
	}
	dbPass := fieldByKey(t, fields, "DB_PASSWORD")
	if dbPass.Category != "Database" || !dbPass.Secret || dbPass.Source != "generated" || dbPass.Editable {
		t.Fatalf("db password field = %+v", dbPass)
	}
	secret := fieldByKey(t, fields, "SECRET")
	if secret.Category != "Application secrets" || secret.Source != "generated" || secret.Editable {
		t.Fatalf("secret field = %+v", secret)
	}
	// Plumbing must not surface as configuration.
	for _, excluded := range []string{"DB_HOST", "DB_PORT", "REDIS_HOST", "PUBLIC_URL"} {
		for _, f := range fields {
			if f.Key == excluded {
				t.Fatalf("plumbing key %s leaked into configuration fields", excluded)
			}
		}
	}
}

func TestConfigurationFieldsNeedsSetupAndDedupe(t *testing.T) {
	compose := `
services:
  app:
    image: example/app:1
    environment:
      - DB_PASSWORD=
      - ADMIN_EMAIL=
      - _APP_DB_PASS=generated-pass
      - _APP_OPENSSL_KEY_V1=generated-key
      - _APP_REDIS_USER=
      - _APP_REDIS_PASS=
      - _APP_SMTP_PASSWORD=
      - _APP_DOCKER_HUB_PASSWORD=
      - _APP_CONSOLE_WHITELIST_EMAILS=
      - _APP_USAGE_PASS=generated-pass
  worker:
    image: example/worker:1
    environment:
      - _APP_DB_PASS=generated-pass
  pg:
    image: postgres:16-alpine
    environment:
      POSTGRES_USER: postgres
      POSTGRES_PASSWORD: generated-pass
`
	generated := map[string]bool{"generated-pass": true, "generated-key": true, "postgres": true}
	fields := ConfigurationFields(compose, nil, generated, nil)

	dbPass := fieldByKey(t, fields, "DB_PASSWORD")
	if dbPass.Status != "required" || !dbPass.Editable || dbPass.Source != "compose" {
		t.Fatalf("empty db password = %+v, want required editable", dbPass)
	}
	email := fieldByKey(t, fields, "ADMIN_EMAIL")
	if email.Status != "required" || email.Category != "Admin account" {
		t.Fatalf("empty admin email = %+v", email)
	}
	// The same generated password repeated across services dedupes per
	// label: _APP_DB_PASS in app+worker is one "Database — Password" row,
	// while the PostgreSQL-labelled row stays its own.
	count := 0
	for _, f := range fields {
		if f.Label == "Database — Password" && f.Value == "generated-pass" {
			count++
			if f.Source != "generated" || f.Editable {
				t.Fatalf("generated pass field = %+v", f)
			}
		}
	}
	if count != 1 {
		t.Fatalf("database password rows = %d, want deduped 1 (fields=%+v)", count, fields)
	}
	if fieldByKey(t, fields, "POSTGRES_PASSWORD").Value != "generated-pass" {
		t.Fatal("postgres password row missing")
	}
	key := fieldByKey(t, fields, "_APP_OPENSSL_KEY_V1")
	if key.Category != "Application secrets" || !key.Secret {
		t.Fatalf("openssl key field = %+v", key)
	}
	if !strings.Contains(key.Label, "OpenSSL") {
		t.Fatalf("openssl label = %q", key.Label)
	}

	// Optional integrations stay out of the panel entirely: empty optional
	// credentials are Environment-section material, not "needs setup", and
	// the generic usage password duplicates the Database password row.
	for _, excluded := range []string{
		"_APP_REDIS_USER", "_APP_REDIS_PASS", "_APP_SMTP_PASSWORD",
		"_APP_DOCKER_HUB_PASSWORD", "_APP_CONSOLE_WHITELIST_EMAILS", "_APP_USAGE_PASS",
	} {
		for _, f := range fields {
			if f.Key == excluded {
				t.Fatalf("optional key %s leaked into configuration fields", excluded)
			}
		}
	}
	for _, f := range fields {
		if f.Status == "required" && f.Key != "DB_PASSWORD" && f.Key != "ADMIN_EMAIL" {
			t.Fatalf("non-essential field %s marked required", f.Key)
		}
	}
}
