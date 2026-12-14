package apphttp

import (
	"net/http/httptest"
	"orpheus-web/internal/config"
	"os"
	"path/filepath"
	"testing"
)

func TestStaticFilesRequireRevalidation(t *testing.T) {
	webDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(webDir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(webDir, "assets", "app.js"), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}

	response := httptest.NewRecorder()
	(&Server{WebDir: webDir}).staticOrShell(response, httptest.NewRequest("GET", "/assets/app.js", nil))

	if got := response.Header().Get("Cache-Control"); got != "no-cache" {
		t.Fatalf("Cache-Control = %q, want no-cache", got)
	}
}

func TestHashedStaticAssetsAreImmutable(t *testing.T) {
	webDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(webDir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(webDir, "assets", "index-B32bfDNH.js"), []byte("console.log(1)"), 0o644); err != nil {
		t.Fatal(err)
	}

	response := httptest.NewRecorder()
	(&Server{WebDir: webDir}).staticOrShell(response, httptest.NewRequest("GET", "/assets/index-B32bfDNH.js", nil))

	want := "public, max-age=31536000, immutable"
	if got := response.Header().Get("Cache-Control"); got != want {
		t.Fatalf("Cache-Control = %q, want %q", got, want)
	}

	missing := httptest.NewRecorder()
	(&Server{WebDir: webDir}).staticOrShell(missing, httptest.NewRequest("GET", "/assets/missing-B32bfDNH.js", nil))
	if missing.Code != 404 {
		t.Fatalf("missing hashed asset status = %d, want 404", missing.Code)
	}
	if got := missing.Header().Get("Cache-Control"); got != "" && got != "no-cache" {
		t.Fatalf("missing hashed asset Cache-Control = %q, want empty or no-cache", got)
	}
}

func TestDeleteSongRequiresAuthentication(t *testing.T) {
	server := &Server{Auth: NewAuthService(config.Config{}, nil)}
	response := httptest.NewRecorder()
	server.Routes().ServeHTTP(response, httptest.NewRequest("DELETE", "/api/songs/track", nil))
	if response.Code != 401 {
		t.Fatalf("status = %d, want 401", response.Code)
	}
}

func TestPprofRoutesGatedByConfig(t *testing.T) {
	disabled := &Server{Config: config.Config{AppEnv: "development", PprofEnabled: false}}
	rec := httptest.NewRecorder()
	disabled.Routes().ServeHTTP(rec, httptest.NewRequest("GET", "/debug/pprof/", nil))
	if rec.Code != 404 {
		t.Fatalf("disabled pprof status = %d, want 404", rec.Code)
	}

	prod := &Server{Config: config.Config{AppEnv: "production", PprofEnabled: true}}
	rec = httptest.NewRecorder()
	prod.Routes().ServeHTTP(rec, httptest.NewRequest("GET", "/debug/pprof/", nil))
	if rec.Code != 404 {
		t.Fatalf("production pprof status = %d, want 404", rec.Code)
	}

	enabled := &Server{Config: config.Config{AppEnv: "development", PprofEnabled: true}}
	rec = httptest.NewRecorder()
	enabled.Routes().ServeHTTP(rec, httptest.NewRequest("GET", "/debug/pprof/", nil))
	if rec.Code != 200 {
		t.Fatalf("enabled pprof status = %d, want 200", rec.Code)
	}
}
