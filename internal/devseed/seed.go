package devseed

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"

	"orpheus-web/internal/store"
)

//go:embed sample.m4a
var sampleM4A []byte

type Options struct {
	Email      string
	Username   string
	Password   string
	MusicDir   string
	ExtraSongs int
}

type Result struct {
	UserID      string
	Email       string
	SongsSeeded int
}

type CatalogEntry struct {
	ID           string
	Name         string
	Artist       string
	Album        string
	Duration     string
	ReleaseDate  string
	Available    bool
	PlayCount    int
	Lyrics       string
	SyncedLyrics string
}

const defaultPlainLyrics = "A little light comes through\nThe window left open all night\nCoffee going cold on the sill\nAnd nowhere we need to be\nStay a little longer here\nLet the morning take its time\nEvery road leads home again\nWhen the rain has gone away"

const defaultSyncedLyrics = "[00:00.00]A little light comes through\n[00:03.00]The window left open all night\n[00:06.00]Coffee going cold on the sill\n[00:09.00]And nowhere we need to be\n[00:12.00]Stay a little longer here\n[00:15.00]Let the morning take its time\n[00:18.00]Every road leads home again\n[00:21.00]When the rain has gone away"

func DefaultCatalog() []CatalogEntry {
	return []CatalogEntry{
		{ID: "dev-0", Name: "After the rain", Artist: "Sora", Album: "Slow mornings", Duration: "PT3M12S", ReleaseDate: "2024-01-15", Available: true, PlayCount: 32, Lyrics: defaultPlainLyrics, SyncedLyrics: defaultSyncedLyrics},
		{ID: "dev-1", Name: "A place to begin", Artist: "The Northbound", Album: "Somewhere familiar", Duration: "PT4M13S", ReleaseDate: "2024-02-01", Available: true, PlayCount: 29, Lyrics: defaultPlainLyrics, SyncedLyrics: defaultSyncedLyrics},
		{ID: "dev-2", Name: "Blue hour", Artist: "Mira Sol", Album: "Between the hours", Duration: "PT5M14S", ReleaseDate: "2024-03-10", Available: true, PlayCount: 26, Lyrics: defaultPlainLyrics, SyncedLyrics: defaultSyncedLyrics},
		{ID: "dev-3", Name: "Nothing in a hurry", Artist: "Juniper", Album: "A softer kind of day", Duration: "PT3M15S", ReleaseDate: "2024-04-20", Available: true, PlayCount: 23, Lyrics: defaultPlainLyrics, SyncedLyrics: defaultSyncedLyrics},
		{ID: "dev-4", Name: "The long way home", Artist: "August Fields", Album: "Open roads", Duration: "PT4M16S", ReleaseDate: "2024-05-05", Available: false, PlayCount: 20, Lyrics: defaultPlainLyrics, SyncedLyrics: defaultSyncedLyrics},
		{ID: "dev-5", Name: "Stay a little longer", Artist: "Sora", Album: "Slow mornings", Duration: "PT5M17S", ReleaseDate: "2024-06-12", Available: true, PlayCount: 17, Lyrics: defaultPlainLyrics, SyncedLyrics: defaultSyncedLyrics},
		{ID: "dev-6", Name: "Where the light goes", Artist: "Mira Sol", Album: "Between the hours", Duration: "PT3M18S", ReleaseDate: "2024-07-08", Available: true, PlayCount: 14, Lyrics: defaultPlainLyrics, SyncedLyrics: defaultSyncedLyrics},
		{ID: "dev-7", Name: "Paper planes", Artist: "The Northbound", Album: "Somewhere familiar", Duration: "PT4M19S", ReleaseDate: "2024-08-22", Available: true, PlayCount: 11, Lyrics: defaultPlainLyrics, SyncedLyrics: defaultSyncedLyrics},
	}
}

func Seed(ctx context.Context, db *store.Store, opts Options) (Result, error) {
	if strings.TrimSpace(opts.Email) == "" {
		opts.Email = "dev@orpheus.local"
	}
	if strings.TrimSpace(opts.Username) == "" {
		opts.Username = strings.Split(opts.Email, "@")[0]
	}
	if strings.TrimSpace(opts.Password) == "" {
		opts.Password = "orpheus-dev-password"
	}

	if err := db.MigrateUp(ctx); err != nil {
		return Result{}, fmt.Errorf("migrate up: %w", err)
	}

	user, err := ensureDevUser(ctx, db, opts.Email, opts.Username, opts.Password)
	if err != nil {
		return Result{}, fmt.Errorf("seed user: %w", err)
	}

	catalog := DefaultCatalog()
	for i := 0; i < opts.ExtraSongs; i++ {
		catalog = append(catalog, CatalogEntry{
			ID:           fmt.Sprintf("dev-extra-%04d", i),
			Name:         fmt.Sprintf("Synthetic Track %04d", i),
			Artist:       fmt.Sprintf("Artist %02d", i%25),
			Album:        fmt.Sprintf("Album %02d", i%15),
			Duration:     fmt.Sprintf("PT%dM%02dS", 2+(i%4), 10+(i%50)),
			ReleaseDate:  "2024-01-01",
			Available:    true,
			PlayCount:    i % 40,
			Lyrics:       defaultPlainLyrics,
			SyncedLyrics: defaultSyncedLyrics,
		})
	}

	var silentAudio []byte
	if strings.TrimSpace(opts.MusicDir) != "" {
		silentAudio = sampleM4A
	}

	for _, entry := range catalog {
		videoID := "yt-" + entry.ID
		audioRelPath := filepath.ToSlash(filepath.Join(entry.Artist, entry.Album, entry.ID+".m4a"))

		if _, err := db.Pool.Exec(ctx, `
			INSERT INTO yt_music_videos (id, title, thumbnail, channel_title, published_at, duration)
			VALUES ($1, $2, '', $3, $4, $5)
			ON CONFLICT (id) DO NOTHING
		`, videoID, entry.Artist+" — "+entry.Name, entry.Artist, entry.ReleaseDate, entry.Duration); err != nil {
			return Result{}, fmt.Errorf("insert video %s: %w", videoID, err)
		}

		if _, err := db.Pool.Exec(ctx, `
			INSERT INTO songs (
				id, name, artist_name, album_name, album_art, duration,
				yt_video_id, release_date, is_available, audio_file_path,
				lyrics, synced_lyrics
			)
			VALUES ($1, $2, $3, $4, '', $5, $6, $7::date, $8, $9, $10, $11)
			ON CONFLICT (id) DO UPDATE SET
				is_available = excluded.is_available,
				audio_file_path = excluded.audio_file_path,
				lyrics = excluded.lyrics,
				synced_lyrics = excluded.synced_lyrics
		`, entry.ID, entry.Name, entry.Artist, entry.Album, entry.Duration,
			videoID, entry.ReleaseDate, entry.Available, audioRelPath,
			entry.Lyrics, entry.SyncedLyrics); err != nil {
			return Result{}, fmt.Errorf("insert song %s: %w", entry.ID, err)
		}

		if entry.PlayCount > 0 {
			if _, err := db.Pool.Exec(ctx, `
				INSERT INTO user_song_plays (user_id, track_id, play_count, last_played_at)
				VALUES ($1, $2, $3, now())
				ON CONFLICT (user_id, track_id) DO NOTHING
			`, user.ID, entry.ID, entry.PlayCount); err != nil {
				return Result{}, fmt.Errorf("insert play count %s: %w", entry.ID, err)
			}
		}

		if entry.Available && len(silentAudio) > 0 {
			fullPath := filepath.Join(opts.MusicDir, filepath.FromSlash(audioRelPath))
			if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
				return Result{}, fmt.Errorf("mkdir %s: %w", filepath.Dir(fullPath), err)
			}
			if err := os.WriteFile(fullPath, silentAudio, 0o644); err != nil {
				return Result{}, fmt.Errorf("write audio %s: %w", fullPath, err)
			}
		}
	}

	return Result{
		UserID:      user.ID,
		Email:       user.Email,
		SongsSeeded: len(catalog),
	}, nil
}

func ensureDevUser(ctx context.Context, db *store.Store, email, username, password string) (*store.User, error) {
	user, err := db.GetUserByEmail(ctx, email)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		user, err = db.CreateUser(ctx, "dev-user-"+username, username, email, username)
		if err != nil {
			return nil, err
		}
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		return nil, err
	}
	if err := db.SetPasswordForUser(ctx, user.ID, string(hash)); err != nil {
		return nil, err
	}
	return user, nil
}
