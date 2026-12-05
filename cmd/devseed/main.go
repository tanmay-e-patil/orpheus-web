package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"time"

	"orpheus-web/internal/devseed"
	"orpheus-web/internal/store"
)

func main() {
	email := flag.String("email", "dev@orpheus.local", "Dev account email")
	username := flag.String("username", "dev", "Dev account username")
	password := flag.String("password", "orpheus-dev-password", "Dev account password")
	musicDir := flag.String("music-dir", os.Getenv("MUSIC_LIBRARY_PATH"), "Directory to populate with silent audio files")
	extraSongs := flag.Int("extra-songs", 0, "Additional synthetic songs to seed for load/perf testing")
	flag.Parse()

	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		slog.Error("DATABASE_URL is required")
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	db, err := store.Open(ctx, databaseURL)
	if err != nil {
		slog.Error("database connection failed", "error", err)
		os.Exit(1)
	}
	defer db.Close()

	res, err := devseed.Seed(ctx, db, devseed.Options{
		Email:      *email,
		Username:   *username,
		Password:   *password,
		MusicDir:   *musicDir,
		ExtraSongs: *extraSongs,
	})
	if err != nil {
		slog.Error("dev seed failed", "error", err)
		os.Exit(1)
	}
	fmt.Printf("Seeded user=%s (%s) songs=%d music_dir=%s\n", res.Email, res.UserID, res.SongsSeeded, *musicDir)
}
