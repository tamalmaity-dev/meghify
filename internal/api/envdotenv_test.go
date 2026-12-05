package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/tamalmaity-dev/meghify/internal/auth"
	"github.com/tamalmaity-dev/meghify/internal/config"
	"github.com/tamalmaity-dev/meghify/internal/db"
)

func TestParseEnvTextBasic(t *testing.T) {
	entries, problems := parseEnvText(strings.Join([]string{
		"# a comment",
		"DATABASE_URL=postgres://db/app",
		"export TOKEN=abc",
		"SPACED = value with spaces",
		"URL=https://example.com/page#fragment",
		"INLINE=value # trailing comment",
		"EMPTY=",
		"QUOTED=\"hello # not a comment\"",
		"SINGLE='literal # kept'",
		"ESCAPED=\"a\\nb\\t\\\"q\\\"\"",
	}, "\n"))
	if len(problems) != 0 {
		t.Fatalf("problems = %v", problems)
	}
	got := map[string]envEntry{}
	for _, e := range entries {
		got[e.Key] = e
	}
	want := map[string]string{
		"DATABASE_URL": "postgres://db/app",
		"TOKEN":        "abc",
		"SPACED":       "value with spaces",
		"URL":          "https://example.com/page#fragment",
		"INLINE":       "value",
		"EMPTY":        "",
		"QUOTED":       "hello # not a comment",
		"SINGLE":       "literal # kept",
		"ESCAPED":      "a\nb\t\"q\"",
	}
	for key, value := range want {
		entry, ok := got[key]
		if !ok {
			t.Fatalf("missing %s in %v", key, got)
		}
		if entry.Value != value {
			t.Errorf("%s = %q, want %q", key, entry.Value, value)
		}
		if entry.Build || !entry.Runtime || entry.Secret {
			t.Errorf("%s flags = build:%v runtime:%v secret:%v, want runtime only",
				key, entry.Build, entry.Runtime, entry.Secret)
		}
	}
}

func TestParseEnvTextMultilineQuoted(t *testing.T) {
	entries, problems := parseEnvText("CERT=\"line one\nline two\"\nAFTER=ok")
	if len(problems) != 0 {
		t.Fatalf("problems = %v", problems)
	}
	if len(entries) != 2 {
		t.Fatalf("entries = %+v, want 2", entries)
	}
	if entries[0].Value != "line one\nline two" {
		t.Errorf("CERT = %q", entries[0].Value)
	}
	if entries[1].Key != "AFTER" {
		t.Errorf("second entry = %+v", entries[1])
	}
}

func TestParseEnvTextFlagsAndCoolifyAlias(t *testing.T) {
	entries, problems := parseEnvText(strings.Join([]string{
		"# meghify: build=true secret=true",
		"BUILD_ONLY=1",
		"# coolify: literal buildtime=false runtime=false",
		"NEITHER=1",
		"# meghify: build=true",
		"BOTH=1",
		"# meghify: wat=true",
		"BADFLAG=1",
		"1INVALID=x",
		"NOEQUALS",
		"OPEN=\"unterminated",
	}, "\n"))

	byKey := map[string]envEntry{}
	for _, e := range entries {
		byKey[e.Key] = e
	}
	if e := byKey["BUILD_ONLY"]; !e.Build || !e.Runtime || !e.Secret {
		t.Errorf("BUILD_ONLY = %+v, want build+runtime+secret", e)
	}
	if _, ok := byKey["NEITHER"]; ok {
		t.Error("NEITHER must be rejected")
	}
	if e := byKey["BOTH"]; !e.Build || !e.Runtime {
		t.Errorf("BOTH = %+v, want build+runtime", e)
	}
	if _, ok := byKey["BADFLAG"]; ok {
		t.Error("BADFLAG must be rejected")
	}

	joined := strings.Join(problems, "\n")
	for _, want := range []string{"line 4:", "line 7:", "line 9:", "line 10:", "line 11:"} {
		if !strings.Contains(joined, want) {
			t.Errorf("problems %q missing %s", joined, want)
		}
	}
}

func TestExpandEnvEntriesBothPhasesAndLastWins(t *testing.T) {
	rows := expandEnvEntries([]envEntry{
		{Key: "A", Value: "first", Runtime: true},
		{Key: "A", Value: "second", Build: true, Runtime: true, Secret: true},
		{Key: "B", Value: "b", Build: true},
	})
	if len(rows) != 3 {
		t.Fatalf("rows = %+v, want 3", rows)
	}
	// Sorted by key, build row before runtime row.
	if rows[0].Key != "A" || !rows[0].IsBuild || rows[0].Value != "second" || !rows[0].IsSecret {
		t.Errorf("rows[0] = %+v", rows[0])
	}
	if rows[1].Key != "A" || rows[1].IsBuild || rows[1].Value != "second" {
		t.Errorf("rows[1] = %+v", rows[1])
	}
	if rows[2].Key != "B" || !rows[2].IsBuild {
		t.Errorf("rows[2] = %+v", rows[2])
	}
}

func TestRenderParseRoundTrip(t *testing.T) {
	rows := []envRow{
		{Key: "PLAIN", Value: "abc"},
		{Key: "SECRET_RT", Value: "s3cr3t", IsSecret: true},
		{Key: "BUILD_ONLY", Value: "b", IsBuild: true},
		{Key: "BOTH_SAME", Value: "x", IsBuild: true, IsSecret: true},
		{Key: "BOTH_SAME", Value: "x", IsSecret: true},
		{Key: "BOTH_DIFF", Value: "buildval", IsBuild: true},
		{Key: "BOTH_DIFF", Value: "runtimeval"},
		{Key: "NEEDS_QUOTE", Value: "has # hash"},
		{Key: "MULTI", Value: "line1\nline2"},
		{Key: "EMPTY", Value: ""},
	}
	text := renderEnvText(rows)

	entries, problems := parseEnvText(text)
	if len(problems) != 0 {
		t.Fatalf("reparse problems = %v\ntext:\n%s", problems, text)
	}
	back := expandEnvEntries(entries)
	if len(back) != len(rows) {
		t.Fatalf("round trip rows = %+v, want %+v\ntext:\n%s", back, rows, text)
	}
	sortedWant := append([]envRow(nil), rows...)
	sortEnvRows(sortedWant)
	for i := range sortedWant {
		if back[i] != sortedWant[i] {
			t.Errorf("row %d = %+v, want %+v\ntext:\n%s", i, back[i], sortedWant[i], text)
		}
	}
	if !strings.Contains(text, "# meghify: build=true runtime=false\nBUILD_ONLY=b") {
		t.Errorf("build-only rendering wrong:\n%s", text)
	}
	if !strings.Contains(text, "PLAIN=abc\n") {
		t.Errorf("plain rendering wrong:\n%s", text)
	}
}

func TestPutEnvRawReplacesAndRejectsBadText(t *testing.T) {
	handle, err := db.OpenPath("file:" + filepath.ToSlash(filepath.Join(t.TempDir(), "env.db")))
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
		store: store,
		auth:  auth.NewService(store, box, &config.Config{}),
	}
	ctx := context.Background()
	if err := store.Applications.UpsertEnvVar(ctx, &db.EnvVar{
		ID: "old-1", Target: db.TargetApplication, TargetID: "app-1",
		Key: "OLD", ValueEnc: mustSeal(t, server.auth, "old"),
	}); err != nil {
		t.Fatal(err)
	}

	router := chi.NewRouter()
	router.Put("/applications/{id}/env/raw", server.putEnvRaw)
	router.Get("/applications/{id}/env/raw", server.getEnvRaw)

	put := func(text string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]string{"text": text})
		req := httptest.NewRequest(http.MethodPut, "/applications/app-1/env/raw", strings.NewReader(string(body)))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// A bad line rejects the whole save and keeps the old variable.
	if rec := put("GOOD=1\nNOT VALID\n"); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad text status = %d: %s", rec.Code, rec.Body.String())
	}
	stored, err := store.Applications.EnvVarsByTarget(ctx, db.TargetApplication, "app-1")
	if err != nil || len(stored) != 1 || stored[0].Key != "OLD" {
		t.Fatalf("store after rejected save = %+v err=%v", stored, err)
	}

	// A good save replaces everything: OLD is gone, flags land as rows.
	rec := put("# meghify: build=true runtime=false secret=true\nTOKEN=abc\nPLAIN=xyz\n")
	if rec.Code != http.StatusOK {
		t.Fatalf("save status = %d: %s", rec.Code, rec.Body.String())
	}
	stored, err = store.Applications.EnvVarsByTarget(ctx, db.TargetApplication, "app-1")
	if err != nil || len(stored) != 2 {
		t.Fatalf("store after save = %+v err=%v", stored, err)
	}
	byKey := map[string]*db.EnvVar{}
	for _, v := range stored {
		byKey[v.Key] = v
	}
	token, ok := byKey["TOKEN"]
	if !ok || !token.IsBuild || !token.IsSecret {
		t.Fatalf("TOKEN row = %+v", token)
	}
	if plain, err := server.auth.Open(token.ValueEnc); err != nil || plain != "abc" {
		t.Fatalf("TOKEN value = %q err=%v", plain, err)
	}
	if _, ok := byKey["OLD"]; ok {
		t.Fatal("OLD should have been deleted by the replace")
	}

	// GET renders the saved set back as raw text.
	req := httptest.NewRequest(http.MethodGet, "/applications/app-1/env/raw", nil)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusOK {
		t.Fatalf("get status = %d: %s", recorder.Code, recorder.Body.String())
	}
	var out struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Text, "TOKEN=abc") || !strings.Contains(out.Text, "PLAIN=xyz") {
		t.Errorf("raw text = %q", out.Text)
	}
}

func mustSeal(t *testing.T, svc *auth.Service, value string) string {
	t.Helper()
	sealed, err := svc.Seal(value)
	if err != nil {
		t.Fatal(err)
	}
	return sealed
}
