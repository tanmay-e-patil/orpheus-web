package store

import (
	"context"
	"fmt"
	"testing"
	"time"

	"orpheus-web/internal/types"
)

func buildBenchmarkCache(n int) *LibraryCache {
	now := time.Now().UTC()
	snap := &songsSnapshot{
		byArtist:   make([]types.LibrarySong, n),
		byRecent:   make([]int, n),
		artistRank: make(map[string]int, n),
		recentRank: make(map[string]int, n),
	}
	userPlays := make(map[string]int, n)
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("bench-%05d", i)
		snap.byArtist[i] = types.LibrarySong{
			TrackID:        id,
			Name:           fmt.Sprintf("Track %05d", i),
			ArtistName:     fmt.Sprintf("Artist %03d", i/20),
			AlbumName:      fmt.Sprintf("Album %03d", i/10),
			Duration:       "PT3M30S",
			YoutubeVideoID: "yt-" + id,
			IsAvailable:    true,
			CreatedAt:      now.Add(-time.Duration(i) * time.Minute),
		}
		snap.artistRank[id] = i
		snap.byRecent[i] = i
		snap.recentRank[id] = i
		userPlays[id] = (i * 7) % 100
	}
	plays := &playsSnapshot{counts: map[string]map[string]int{"bench-user": userPlays}}
	c := &LibraryCache{
		songs: &reloadable[*songsSnapshot]{value: snap, want: 1, have: 1},
		plays: &reloadable[*playsSnapshot]{value: plays, want: 1, have: 1},
		memo:  map[string]*mostPlayedOrder{},
	}
	c.listening.Store(true)
	return c
}

func BenchmarkLibraryCachePageArtist(b *testing.B) {
	c := buildBenchmarkCache(2000)
	ctx := context.Background()
	opts := FetchSongsOptions{UserID: "bench-user", Sort: SongSortArtist}
	b.ResetTimer()
	for b.Loop() {
		if _, ok := c.page(ctx, opts, 50); !ok {
			b.Fatal("expected cache hit")
		}
	}
}

func BenchmarkLibraryCachePageRecentlyAdded(b *testing.B) {
	c := buildBenchmarkCache(2000)
	ctx := context.Background()
	opts := FetchSongsOptions{UserID: "bench-user", Sort: SongSortRecentlyAdded}
	b.ResetTimer()
	for b.Loop() {
		if _, ok := c.page(ctx, opts, 50); !ok {
			b.Fatal("expected cache hit")
		}
	}
}

func BenchmarkLibraryCachePageMostPlayedWarm(b *testing.B) {
	c := buildBenchmarkCache(2000)
	ctx := context.Background()
	opts := FetchSongsOptions{UserID: "bench-user", Sort: SongSortMostPlayed}
	_, _ = c.page(ctx, opts, 50) // warm memo
	b.ResetTimer()
	for b.Loop() {
		if _, ok := c.page(ctx, opts, 50); !ok {
			b.Fatal("expected cache hit")
		}
	}
}

func BenchmarkLibraryCacheMostPlayedColdSort(b *testing.B) {
	c := buildBenchmarkCache(2000)
	songs := c.songs.value
	plays := c.plays.value
	b.ResetTimer()
	for b.Loop() {
		c.memoMu.Lock()
		delete(c.memo, "bench-user")
		c.memoMu.Unlock()
		_ = c.mostPlayed("bench-user", songs, plays)
	}
}
