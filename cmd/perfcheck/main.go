package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"orpheus-web/internal/config"
	"orpheus-web/internal/devseed"
	apphttp "orpheus-web/internal/http"
	"orpheus-web/internal/store"
)

func main() {
	dbURL := flag.String("db", envOr("ORPHEUS_TEST_POSTGRES_URL", "postgres://orpheus:orpheus@127.0.0.1:54329/postgres?sslmode=disable"), "PostgreSQL admin URL (creates and drops an isolated database)")
	extraSongs := flag.Int("extra-songs", 500, "Additional synthetic songs to seed")
	totalReqs := flag.Int("requests", 400, "Total HTTP requests to execute")
	concurrency := flag.Int("concurrency", 8, "Concurrent workers")
	maxP99Ms := flag.Float64("max-p99-ms", 25.0, "Maximum allowed p99 latency in milliseconds")
	flag.Parse()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	isolatedURL, dropDB, err := createIsolatedDB(ctx, *dbURL)
	if err != nil {
		slog.Error("create isolated database failed (run `make dev-up` first)", "error", err)
		os.Exit(1)
	}
	defer dropDB()

	db, err := store.Open(ctx, isolatedURL)
	if err != nil {
		slog.Error("open database failed", "error", err)
		os.Exit(1)
	}
	defer db.Close()

	musicDir, err := os.MkdirTemp("", "orpheus-perf-music-*")
	if err != nil {
		slog.Error("create temp music dir", "error", err)
		os.Exit(1)
	}
	defer os.RemoveAll(musicDir)

	const email = "perf@orpheus.local"
	const password = "orpheus-dev-password"
	seeded, err := devseed.Seed(ctx, db, devseed.Options{
		Email:      email,
		Username:   "perf",
		Password:   password,
		MusicDir:   musicDir,
		ExtraSongs: *extraSongs,
	})
	if err != nil {
		slog.Error("seed failed", "error", err)
		os.Exit(1)
	}

	cacheCtx, stopCache := context.WithCancel(ctx)
	cacheDone := make(chan struct{})
	cache := store.NewLibraryCache(db)
	db.Library = cache
	go func() { defer close(cacheDone); cache.Run(cacheCtx) }()
	defer func() { stopCache(); <-cacheDone }()

	cfg := config.Config{
		DatabaseURL:         isolatedURL,
		AuthCookieSecret:    "perfcheck-secret-key-at-least-32-bytes!",
		Domain:              "localhost",
		AuthRPOrigin:        "http://localhost",
		LibraryCacheEnabled: true,
		MusicLibraryPath:    musicDir,
		AppEnv:              "development",
	}
	srv, err := apphttp.NewServer(cfg, db, nil, nil, nil, musicDir)
	if err != nil {
		slog.Error("new server failed", "error", err)
		os.Exit(1)
	}
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 10 * time.Second}

	// Authenticate once so all subsequent requests carry a real session cookie.
	loginBody, _ := json.Marshal(map[string]string{"email": email, "password": password})
	resp, err := client.Post(ts.URL+"/api/auth/login", "application/json", bytes.NewReader(loginBody))
	if err != nil || resp.StatusCode != http.StatusOK {
		slog.Error("login failed", "error", err, "status", statusOf(resp))
		os.Exit(1)
	}
	_ = resp.Body.Close()

	// Warm up library cache (wait up to 5s for LISTEN + initial load).
	warmDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(warmDeadline) {
		r, err := client.Get(ts.URL + "/api/songs?sort=artist&limit=50")
		if err == nil {
			_, _ = io.Copy(io.Discard, r.Body)
			_ = r.Body.Close()
		}
		if metricsContain(client, ts.URL+"/metrics", `orpheus_library_cache_requests_total{result="hit"}`) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	endpoints := []struct {
		path  string
		rangeH string
	}{
		{path: "/api/songs?sort=recentlyAdded&limit=50"},
		{path: "/api/songs?sort=artist&limit=50"},
		{path: "/api/songs?sort=mostPlayed&limit=50"},
		{path: "/api/songs/dev-0/audio", rangeH: "bytes=0-1023"},
	}

	latencies := make([]time.Duration, *totalReqs)
	var errCount int64
	var mu sync.Mutex
	work := make(chan int, *totalReqs)
	for i := 0; i < *totalReqs; i++ {
		work <- i
	}
	close(work)

	startAll := time.Now()
	var wg sync.WaitGroup
	for w := 0; w < *concurrency; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range work {
				ep := endpoints[idx%len(endpoints)]
				req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+ep.path, nil)
				if ep.rangeH != "" {
					req.Header.Set("Range", ep.rangeH)
				}
				t0 := time.Now()
				r, err := client.Do(req)
				elapsed := time.Since(t0)
				if err != nil {
					mu.Lock()
					errCount++
					mu.Unlock()
					continue
				}
				_, _ = io.Copy(io.Discard, r.Body)
				_ = r.Body.Close()
				if r.StatusCode != http.StatusOK && r.StatusCode != http.StatusPartialContent {
					mu.Lock()
					errCount++
					mu.Unlock()
					continue
				}
				latencies[idx] = elapsed
			}
		}()
	}
	wg.Wait()
	totalElapsed := time.Since(startAll)

	if errCount > 0 {
		fmt.Fprintf(os.Stderr, "FAIL: %d/%d requests failed\n", errCount, *totalReqs)
		os.Exit(1)
	}

	slices.Sort(latencies)
	p50 := percentile(latencies, 0.50)
	p95 := percentile(latencies, 0.95)
	p99 := percentile(latencies, 0.99)
	rps := float64(*totalReqs) / totalElapsed.Seconds()

	fmt.Printf("Perfcheck (%d songs, %d reqs, concurrency=%d): %.1f req/s | p50=%.2fms p95=%.2fms p99=%.2fms (budget <= %.1fms)\n",
		seeded.SongsSeeded, *totalReqs, *concurrency, rps, ms(p50), ms(p95), ms(p99), *maxP99Ms)

	if !metricsContain(client, ts.URL+"/metrics", `orpheus_library_cache_requests_total{result="hit"}`) {
		fmt.Fprintln(os.Stderr, "FAIL: expected library cache hits in /metrics")
		os.Exit(1)
	}
	if ms(p99) > *maxP99Ms {
		fmt.Fprintf(os.Stderr, "FAIL: p99 latency %.2fms exceeds budget %.1fms\n", ms(p99), *maxP99Ms)
		os.Exit(1)
	}
}

func percentile(sorted []time.Duration, p float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(float64(len(sorted)-1) * p)
	return sorted[idx]
}

func ms(d time.Duration) float64 {
	return float64(d) / float64(time.Millisecond)
}

func metricsContain(client *http.Client, url, needle string) bool {
	resp, err := client.Get(url)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return strings.Contains(string(body), needle)
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func statusOf(resp *http.Response) int {
	if resp == nil {
		return 0
	}
	return resp.StatusCode
}

func createIsolatedDB(ctx context.Context, baseURL string) (string, func(), error) {
	parsed, err := url.Parse(baseURL)
	if err != nil {
		return "", nil, err
	}
	admin, err := pgx.Connect(ctx, baseURL)
	if err != nil {
		return "", nil, err
	}
	name := fmt.Sprintf("orpheus_perf_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		_ = admin.Close(context.Background())
		return "", nil, err
	}
	cleanup := func() {
		dropCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		defer admin.Close(dropCtx)
		_, _ = admin.Exec(dropCtx, "DROP DATABASE "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
	}
	parsed.Path = "/" + name
	return parsed.String(), cleanup, nil
}
