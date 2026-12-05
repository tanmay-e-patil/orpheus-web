//go:build integration

package devseed_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"orpheus-web/internal/config"
	"orpheus-web/internal/devseed"
	apphttp "orpheus-web/internal/http"
	"orpheus-web/internal/http/handlers"
	"orpheus-web/internal/store"
	"orpheus-web/internal/testutil"
)

func TestSeedCreatesAuthSongsAndStreamableAudioIdempotently(t *testing.T) {
	db, _, _ := testutil.Postgres(t)
	musicDir := t.TempDir()
	opts := devseed.Options{
		Email:    "dev@orpheus.local",
		Username: "dev",
		Password: "orpheus-dev-password",
		MusicDir: musicDir,
	}

	first, err := devseed.Seed(t.Context(), db, opts)
	if err != nil {
		t.Fatalf("first seed: %v", err)
	}
	if first.UserID == "" {
		t.Fatal("expected seeded user ID")
	}
	if first.SongsSeeded != len(devseed.DefaultCatalog()) {
		t.Fatalf("expected %d seeded songs, got %d", len(devseed.DefaultCatalog()), first.SongsSeeded)
	}

	// Re-running seed must be idempotent.
	second, err := devseed.Seed(t.Context(), db, opts)
	if err != nil {
		t.Fatalf("second seed: %v", err)
	}
	if second.UserID != first.UserID {
		t.Fatalf("expected same user ID %q, got %q", first.UserID, second.UserID)
	}

	auth := apphttp.NewAuthService(config.Config{AuthCookieSecret: "test-secret-key-at-least-32-bytes!"}, db)
	user, ok := auth.ValidateCredentials(opts.Email, opts.Password)
	if !ok || user == nil || user.ID != first.UserID {
		t.Fatalf("expected seeded credentials to validate for user %q", first.UserID)
	}

	page, err := db.FetchSongsPage(t.Context(), store.FetchSongsOptions{
		UserID: first.UserID,
		Sort:   store.SongSortRecentlyAdded,
		Limit:  50,
	})
	if err != nil {
		t.Fatalf("FetchSongsPage: %v", err)
	}
	if len(page.Songs) != len(devseed.DefaultCatalog()) {
		t.Fatalf("expected %d songs in library, got %d", len(devseed.DefaultCatalog()), len(page.Songs))
	}

	// Available song streams HTTP 200 and 206 Range requests from musicDir.
	mux := http.NewServeMux()
	mux.Handle("GET /api/songs/{trackId}/audio", handlers.StreamSongAudio(db, musicDir))

	req := httptest.NewRequest(http.MethodGet, "/api/songs/dev-0/audio", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for seeded audio, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec.Body.Len() == 0 {
		t.Fatal("expected non-empty audio response body")
	}

	rangeReq := httptest.NewRequest(http.MethodGet, "/api/songs/dev-0/audio", nil)
	rangeReq.Header.Set("Range", "bytes=0-15")
	rangeRec := httptest.NewRecorder()
	mux.ServeHTTP(rangeRec, rangeReq)
	if rangeRec.Code != http.StatusPartialContent {
		t.Fatalf("expected 206 for Range audio request, got %d", rangeRec.Code)
	}
	if rangeRec.Body.Len() != 16 {
		t.Fatalf("expected 16 bytes for Range 0-15, got %d", rangeRec.Body.Len())
	}
}

func TestSeedSupportsExtraSongsForPerfTesting(t *testing.T) {
	db, _, _ := testutil.Postgres(t)
	opts := devseed.Options{
		Email:      "perf@orpheus.local",
		Username:   "perf",
		Password:   "orpheus-dev-password",
		MusicDir:   t.TempDir(),
		ExtraSongs: 25,
	}
	res, err := devseed.Seed(t.Context(), db, opts)
	if err != nil {
		t.Fatalf("seed with extra songs: %v", err)
	}
	expected := len(devseed.DefaultCatalog()) + 25
	if res.SongsSeeded != expected {
		t.Fatalf("expected %d seeded songs, got %d", expected, res.SongsSeeded)
	}
	page, err := db.FetchSongsPage(t.Context(), store.FetchSongsOptions{
		UserID: res.UserID,
		Sort:   store.SongSortArtist,
		Limit:  100,
	})
	if err != nil {
		t.Fatalf("FetchSongsPage: %v", err)
	}
	if len(page.Songs) != expected {
		t.Fatalf("expected %d songs in library, got %d", expected, len(page.Songs))
	}
}
