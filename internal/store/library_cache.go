package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"

	"orpheus-web/internal/metrics"
	"orpheus-web/internal/types"
)

const (
	librarySongsChannel  = "library_songs_changed"
	libraryPlaysChannel  = "library_plays_changed"
	libraryFreshnessWait = 250 * time.Millisecond
)

// LibraryCache serves FetchSongsPage from memory. Ordering is taken from
// PostgreSQL ORDER BY results, so collation and tie-breaking match the SQL path
// exactly. Changes made by any process (other replicas, media workers, psql)
// arrive through statement-level NOTIFY triggers; this process's own writes
// invalidate synchronously so a client always reads its own writes.
//
// The cache never serves data it cannot prove fresh: while the listener is
// disconnected, a reload is failing, or a cursor does not match the snapshot,
// callers fall back to the SQL path.
type LibraryCache struct {
	db        *Store
	songs     *reloadable[*songsSnapshot]
	plays     *reloadable[*playsSnapshot]
	listening atomic.Bool

	memoMu sync.RWMutex
	memo   map[string]*mostPlayedOrder
	pages  atomic.Pointer[pageCache]
}

type songsSnapshot struct {
	byArtist   []types.LibrarySong // ORDER BY artist_name, id
	byRecent   []int               // indexes into byArtist, ORDER BY created_at DESC, id
	artistRank map[string]int
	recentRank map[string]int
	audioByID  map[string]types.AudioSong
}

type playsSnapshot struct {
	counts map[string]map[string]int // user -> track -> plays
}

type mostPlayedOrder struct {
	songs    *songsSnapshot
	plays    *playsSnapshot
	order    []int // indexes into songs.byArtist
	rankOnce sync.Once
	rank     map[string]int
}

func (m *mostPlayedOrder) rankMap() map[string]int {
	m.rankOnce.Do(func() {
		r := make(map[string]int, len(m.order))
		for position, index := range m.order {
			r[m.songs.byArtist[index].TrackID] = position
		}
		m.rank = r
	})
	return m.rank
}

type pageCacheKey struct {
	userID string
	sort   SongSort
	start  int
	limit  int
}

type cachedPage struct {
	resp      types.SongsPageResponse
	jsonOnce  sync.Once
	jsonBytes []byte
	etag      string
	jsonErr   error
}

func (p *cachedPage) encoded() ([]byte, string, error) {
	p.jsonOnce.Do(func() {
		var buf bytes.Buffer
		if err := json.NewEncoder(&buf).Encode(p.resp); err != nil {
			p.jsonErr = err
			return
		}
		p.jsonBytes = buf.Bytes()
		sum := sha256.Sum256(p.jsonBytes)
		p.etag = `"` + hex.EncodeToString(sum[:8]) + `"`
	})
	return p.jsonBytes, p.etag, p.jsonErr
}

type pageCache struct {
	songs   *songsSnapshot
	plays   *playsSnapshot
	entries sync.Map // pageCacheKey -> *cachedPage
	size    atomic.Int32
}

const maxCachedPages = 512

func (c *LibraryCache) pageCacheFor(songs *songsSnapshot, plays *playsSnapshot) *pageCache {
	if pc := c.pages.Load(); pc != nil && pc.songs == songs && pc.plays == plays {
		return pc
	}
	fresh := &pageCache{songs: songs, plays: plays}
	if c.pages.CompareAndSwap(c.pages.Load(), fresh) {
		return fresh
	}
	if pc := c.pages.Load(); pc != nil && pc.songs == songs && pc.plays == plays {
		return pc
	}
	return fresh
}

func NewLibraryCache(db *Store) *LibraryCache {
	c := &LibraryCache{db: db, memo: map[string]*mostPlayedOrder{}}
	c.songs = newReloadable(c.loadSongs)
	c.plays = newReloadable(c.loadPlays)
	return c
}

// Run maintains the cache until ctx ends. Attach the cache to the store with
// Store.Library before or after starting Run; reads fall back until ready.
func (c *LibraryCache) Run(ctx context.Context) {
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); c.songs.run(ctx, "songs") }()
	go func() { defer wg.Done(); c.plays.run(ctx, "plays") }()
	for ctx.Err() == nil {
		if err := c.listen(ctx); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "library cache listener reconnecting", "component", "library_cache", "error", err)
		}
		c.listening.Store(false)
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
	wg.Wait()
}

func (c *LibraryCache) listen(ctx context.Context) error {
	cfg := c.db.Pool.Config().ConnConfig.Copy()
	cfg.ConnectTimeout = 5 * time.Second
	cfg.Tracer = nil
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return err
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = conn.Close(closeCtx)
	}()
	if _, err := conn.Exec(ctx, "LISTEN "+librarySongsChannel+"; LISTEN "+libraryPlaysChannel); err != nil {
		return err
	}
	// Anything may have changed while we were not listening.
	c.songs.invalidate()
	c.plays.invalidate()
	c.listening.Store(true)
	for {
		n, err := conn.WaitForNotification(ctx)
		if err != nil {
			return err
		}
		switch n.Channel {
		case librarySongsChannel:
			c.songs.invalidate()
		case libraryPlaysChannel:
			c.plays.invalidate()
		}
	}
}

// SongsChanged and PlaysChanged must be called after this process commits a
// write, before the response is sent.
func (c *LibraryCache) SongsChanged() { c.songs.invalidate() }
func (c *LibraryCache) PlaysChanged() { c.plays.invalidate() }

func (c *LibraryCache) loadSongs(ctx context.Context) (*songsSnapshot, error) {
	rows, err := c.db.Pool.Query(ctx, `
		select id, name, artist_name, album_name, album_art, duration, yt_video_id,
		       lyrics, synced_lyrics, is_lyrics_available, is_available, created_at,
		       updated_at, coalesce(audio_file_path, ''),
		       row_number() over (order by created_at desc, id asc) - 1
		from songs
		where deleted_at is null
		order by artist_name asc, id asc
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	snap := &songsSnapshot{
		artistRank: map[string]int{},
		recentRank: map[string]int{},
		audioByID:  map[string]types.AudioSong{},
	}
	var recentPositions []int64
	for rows.Next() {
		var song types.LibrarySong
		var lyrics, syncedLyrics sql.NullString
		var isLyrics sql.NullBool
		var updatedAt time.Time
		var audioFilePath string
		var recent int64
		if err := rows.Scan(&song.TrackID, &song.Name, &song.ArtistName, &song.AlbumName, &song.AlbumArt, &song.Duration, &song.YoutubeVideoID,
			&lyrics, &syncedLyrics, &isLyrics, &song.IsAvailable, &song.CreatedAt, &updatedAt, &audioFilePath, &recent); err != nil {
			return nil, err
		}
		song.Lyrics = lyrics.String
		song.SyncedLyrics = syncedLyrics.String
		if isLyrics.Valid {
			value := isLyrics.Bool
			song.IsLyricsAvailable = &value
		}
		if song.IsAvailable {
			song.AudioURL = librarySongAudioURL(song.TrackID, audioURLRevision(updatedAt, song.YoutubeVideoID))
		}
		snap.artistRank[song.TrackID] = len(snap.byArtist)
		snap.byArtist = append(snap.byArtist, song)
		snap.audioByID[song.TrackID] = types.AudioSong{
			AudioFilePath: audioFilePath,
			TrackID:       song.TrackID,
			Name:          song.Name,
			ArtistName:    song.ArtistName,
			AlbumName:     song.AlbumName,
			IsAvailable:   song.IsAvailable,
			UpdatedAt:     updatedAt,
		}
		recentPositions = append(recentPositions, recent)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	snap.byRecent = make([]int, len(snap.byArtist))
	for i, position := range recentPositions {
		if position < 0 || int(position) >= len(snap.byRecent) {
			return nil, errors.New("library cache: recent rank out of range")
		}
		snap.byRecent[position] = i
		snap.recentRank[snap.byArtist[i].TrackID] = int(position)
	}
	return snap, nil
}

func (c *LibraryCache) songForAudio(ctx context.Context, trackID string) (types.AudioSong, bool) {
	if !c.listening.Load() {
		return types.AudioSong{}, false
	}
	songs, ok := c.songs.freshNow()
	if !ok || songs.audioByID == nil {
		return types.AudioSong{}, false
	}
	song, found := songs.audioByID[trackID]
	if !found {
		return types.AudioSong{}, false
	}
	return song, true
}

func (c *LibraryCache) loadPlays(ctx context.Context) (*playsSnapshot, error) {
	rows, err := c.db.Pool.Query(ctx, `select user_id, track_id, play_count from user_song_plays`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	snap := &playsSnapshot{counts: map[string]map[string]int{}}
	for rows.Next() {
		var userID, trackID string
		var count int
		if err := rows.Scan(&userID, &trackID, &count); err != nil {
			return nil, err
		}
		user := snap.counts[userID]
		if user == nil {
			user = map[string]int{}
			snap.counts[userID] = user
		}
		user[trackID] = count
	}
	return snap, rows.Err()
}

func (c *LibraryCache) page(ctx context.Context, opts FetchSongsOptions, limit int) (types.SongsPageResponse, bool) {
	entry, ok := c.pageCached(ctx, opts, limit)
	if !ok {
		return types.SongsPageResponse{}, false
	}
	return entry.resp, true
}

func (c *LibraryCache) pageCached(ctx context.Context, opts FetchSongsOptions, limit int) (*cachedPage, bool) {
	if !c.listening.Load() {
		metrics.ObserveLibraryCache("not_listening")
		return nil, false
	}
	songs, ok := c.songs.fresh(ctx)
	if !ok {
		metrics.ObserveLibraryCache("stale")
		return nil, false
	}
	plays, ok := c.plays.fresh(ctx)
	if !ok {
		metrics.ObserveLibraryCache("stale")
		return nil, false
	}
	pc := c.pageCacheFor(songs, plays)
	if opts.Cursor == nil {
		key := pageCacheKey{userID: opts.UserID, sort: opts.Sort, start: 0, limit: limit}
		if v, found := pc.entries.Load(key); found {
			metrics.ObserveLibraryCache("hit")
			return v.(*cachedPage), true
		}
	}

	userPlays := plays.counts[opts.UserID]

	var order []int // nil means identity over byArtist
	var rank map[string]int
	switch opts.Sort {
	case SongSortMostPlayed:
		mp := c.mostPlayed(opts.UserID, songs, plays)
		order = mp.order
		if opts.Cursor != nil {
			rank = mp.rankMap()
		}
	case SongSortRecentlyAdded:
		order, rank = songs.byRecent, songs.recentRank
	default:
		rank = songs.artistRank
	}

	start := 0
	if cursor := opts.Cursor; cursor != nil {
		position, found := rank[cursor.TrackID]
		if !found {
			metrics.ObserveLibraryCache("cursor_miss")
			return nil, false
		}
		song := songs.byArtist[position]
		if order != nil {
			song = songs.byArtist[order[position]]
		}
		// The SQL path compares cursor values, not positions. Only use the
		// position when the cursor still describes the snapshot's row.
		matches := song.ArtistName == cursor.ArtistName
		switch opts.Sort {
		case SongSortMostPlayed:
			matches = matches && userPlays[song.TrackID] == cursor.PlayCount
		case SongSortRecentlyAdded:
			matches = cursor.CreatedAt != nil && song.CreatedAt.Equal(*cursor.CreatedAt)
		}
		if !matches {
			metrics.ObserveLibraryCache("cursor_miss")
			return nil, false
		}
		start = position + 1
	}

	key := pageCacheKey{userID: opts.UserID, sort: opts.Sort, start: start, limit: limit}
	if start > 0 {
		if v, found := pc.entries.Load(key); found {
			metrics.ObserveLibraryCache("hit")
			return v.(*cachedPage), true
		}
	}

	total := len(songs.byArtist)
	end := min(start+limit, total)
	out := make([]types.LibrarySong, 0, max(end-start, 0))
	for position := start; position < end; position++ {
		index := position
		if order != nil {
			index = order[position]
		}
		song := songs.byArtist[index]
		song.PlayCount = userPlays[song.TrackID]
		out = append(out, song)
	}
	hasMore := end < total
	var nextCursor *types.SongCursor
	if hasMore && len(out) > 0 {
		last := out[len(out)-1]
		nextCursor = &types.SongCursor{ArtistName: last.ArtistName, TrackID: last.TrackID, PlayCount: last.PlayCount}
		if opts.Sort == SongSortRecentlyAdded {
			createdAt := last.CreatedAt
			nextCursor.CreatedAt = &createdAt
		}
	}
	entry := &cachedPage{
		resp: types.SongsPageResponse{
			Songs:        out,
			NextCursor:   nextCursor,
			HasMore:      hasMore,
			PageRevision: types.SongPageRevision(out),
		},
	}
	if pc.size.Load() < maxCachedPages {
		if existing, loaded := pc.entries.LoadOrStore(key, entry); loaded {
			entry = existing.(*cachedPage)
		} else {
			pc.size.Add(1)
		}
	}
	metrics.ObserveLibraryCache("hit")
	return entry, true
}

// mostPlayed matches ORDER BY play_count DESC, artist_name, id: a stable sort
// by play count over the artist order.
func (c *LibraryCache) mostPlayed(userID string, songs *songsSnapshot, plays *playsSnapshot) *mostPlayedOrder {
	c.memoMu.RLock()
	if mp := c.memo[userID]; mp != nil && mp.songs == songs && mp.plays == plays {
		c.memoMu.RUnlock()
		return mp
	}
	c.memoMu.RUnlock()

	c.memoMu.Lock()
	defer c.memoMu.Unlock()
	if mp := c.memo[userID]; mp != nil && mp.songs == songs && mp.plays == plays {
		return mp
	}
	n := len(songs.byArtist)
	counts := plays.counts[userID]
	order := make([]int, n)
	if len(counts) == 0 {
		for i := range order {
			order[i] = i
		}
	} else {
		playCounts := make([]int, n)
		maxCount := 0
		for i := range songs.byArtist {
			if cnt := counts[songs.byArtist[i].TrackID]; cnt > 0 {
				playCounts[i] = cnt
				if cnt > maxCount {
					maxCount = cnt
				}
			}
		}
		switch {
		case maxCount == 0:
			for i := range order {
				order[i] = i
			}
		case maxCount <= 4096:
			freq := make([]int, maxCount+1)
			for _, cnt := range playCounts {
				freq[cnt]++
			}
			// Prefix sums in descending order of play count.
			pos := 0
			for cnt := maxCount; cnt >= 0; cnt-- {
				f := freq[cnt]
				freq[cnt] = pos
				pos += f
			}
			for i, cnt := range playCounts {
				p := freq[cnt]
				order[p] = i
				freq[cnt] = p + 1
			}
		default:
			type item struct {
				idx int
				cnt int
			}
			nonZero := make([]item, 0, min(len(counts), n))
			for i, cnt := range playCounts {
				if cnt > 0 {
					nonZero = append(nonZero, item{idx: i, cnt: cnt})
				}
			}
			slices.SortStableFunc(nonZero, func(a, b item) int {
				return b.cnt - a.cnt
			})
			pos := 0
			for _, it := range nonZero {
				order[pos] = it.idx
				pos++
			}
			for i, cnt := range playCounts {
				if cnt == 0 {
					order[pos] = i
					pos++
				}
			}
		}
	}
	mp := &mostPlayedOrder{songs: songs, plays: plays, order: order}
	c.memo[userID] = mp
	return mp
}

// reloadable holds a value that is reloaded in the background whenever it is
// invalidated. Readers only receive a value loaded after their read began
// waiting on every invalidation that preceded it.
type reloadable[T any] struct {
	load  func(context.Context) (T, error)
	kick  chan struct{}
	ready atomic.Pointer[T]

	mu      sync.Mutex
	value   T
	want    uint64
	have    uint64 // generation the current value reflects
	failing bool
	changed chan struct{} // closed after each successful load
}

func newReloadable[T any](load func(context.Context) (T, error)) *reloadable[T] {
	// want starts ahead of have: nothing is fresh before the first load.
	return &reloadable[T]{load: load, kick: make(chan struct{}, 1), want: 1, changed: make(chan struct{})}
}

func (r *reloadable[T]) invalidate() {
	r.mu.Lock()
	r.want++
	r.ready.Store(nil)
	r.mu.Unlock()
	select {
	case r.kick <- struct{}{}:
	default:
	}
}

func (r *reloadable[T]) freshNow() (T, bool) {
	if p := r.ready.Load(); p != nil {
		return *p, true
	}
	var zero T
	return zero, false
}

func (r *reloadable[T]) fresh(ctx context.Context) (T, bool) {
	if p := r.ready.Load(); p != nil {
		return *p, true
	}
	var zero T
	r.mu.Lock()
	target := r.want
	if r.have >= target {
		value := r.value
		v := value
		r.ready.Store(&v)
		r.mu.Unlock()
		return value, true
	}
	if r.failing {
		r.mu.Unlock()
		return zero, false
	}
	timer := time.NewTimer(libraryFreshnessWait)
	defer timer.Stop()
	for r.have < target {
		changed := r.changed
		r.mu.Unlock()
		select {
		case <-changed:
		case <-timer.C:
			return zero, false
		case <-ctx.Done():
			return zero, false
		}
		r.mu.Lock()
	}
	value := r.value
	if r.have >= r.want {
		v := value
		r.ready.Store(&v)
	}
	r.mu.Unlock()
	return value, true
}

func (r *reloadable[T]) run(ctx context.Context, name string) {
	backoff := 100 * time.Millisecond
	for {
		select {
		case <-ctx.Done():
			return
		case <-r.kick:
		}
		for {
			r.mu.Lock()
			target := r.want
			current := r.have >= target
			r.mu.Unlock()
			if current {
				break
			}
			// The target is captured before querying, so a write committed after
			// this point bumps want past it and forces another load.
			loadCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			started := time.Now()
			value, err := r.load(loadCtx)
			cancel()
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				r.mu.Lock()
				r.failing = true
				r.mu.Unlock()
				slog.ErrorContext(ctx, "library cache reload failed", "component", "library_cache", "part", name, "error", err)
				select {
				case <-ctx.Done():
					return
				case <-time.After(backoff):
				}
				backoff = min(backoff*2, 5*time.Second)
				continue
			}
			backoff = 100 * time.Millisecond
			metrics.ObserveLibraryCacheReload(name, time.Since(started))
			r.mu.Lock()
			r.value = value
			r.have = target
			r.failing = false
			if r.have >= r.want {
				v := value
				r.ready.Store(&v)
			}
			close(r.changed)
			r.changed = make(chan struct{})
			r.mu.Unlock()
		}
	}
}
