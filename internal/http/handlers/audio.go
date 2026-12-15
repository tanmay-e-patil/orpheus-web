package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"orpheus-web/internal/store"
	"orpheus-web/internal/types"
)

func StreamSongAudio(db *store.Store, libraryPath string) http.HandlerFunc {
	baseDir := strings.TrimSpace(libraryPath)
	var baseAbs string
	var baseErr error
	if baseDir != "" {
		baseAbs, baseErr = filepath.Abs(baseDir)
	}
	return func(w http.ResponseWriter, r *http.Request) {
		trackID := strings.TrimSpace(r.PathValue("trackId"))
		if trackID == "" {
			Error(w, http.StatusBadRequest, "track_required", "trackId required")
			return
		}
		song, err := db.SongForAudio(r.Context(), trackID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				Error(w, http.StatusNotFound, "not_found", "Song not found")
				return
			}
			Error(w, http.StatusInternalServerError, "audio_lookup_failed", "Could not fetch song")
			return
		}
		if !song.IsAvailable {
			Error(w, http.StatusNotFound, "song_unavailable", "Song is not available")
			return
		}
		if baseDir == "" || baseErr != nil {
			Error(w, http.StatusNotFound, "audio_missing", "Audio file missing")
			return
		}
		path, err := libraryAudioPathFromBase(baseAbs, song)
		if err != nil {
			Error(w, http.StatusNotFound, "audio_missing", "Audio file missing")
			return
		}
		serveAudioFile(w, r, path, types.AudioVersion(song.UpdatedAt))
	}
}

// serveAudioFile serves audio with immutable caching when the request carries
// the song's current ?v= version token (zero-RTT replay/prefetch), and falls
// back to ETag revalidation for unversioned or stale URLs.
func serveAudioFile(w http.ResponseWriter, r *http.Request, path, expectedVersion string) {
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			Error(w, http.StatusNotFound, "audio_missing", "Audio file missing")
			return
		}
		Error(w, http.StatusInternalServerError, "audio_open_failed", "Could not open audio file")
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.IsDir() {
		Error(w, http.StatusNotFound, "audio_missing", "Audio file missing")
		return
	}
	w.Header().Set("Content-Type", "audio/mp4")
	w.Header().Set("Accept-Ranges", "bytes")
	if expectedVersion != "" && r.URL.Query().Get("v") == expectedVersion {
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	} else {
		// private: per-user auth; no-cache: always revalidate so deleted or
		// regenerated songs are never served from a stale browser copy.
		w.Header().Set("Cache-Control", "private, no-cache")
	}
	w.Header().Set("ETag", audioETag(info))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, filepath.Base(path), info.ModTime(), file)
}

func audioETag(info os.FileInfo) string {
	return `"` + strconv.FormatInt(info.ModTime().UnixNano(), 36) + "-" + strconv.FormatInt(info.Size(), 36) + `"`
}

func LibraryAudioPath(baseDir string, song types.AudioSong) (string, error) {
	baseDir = strings.TrimSpace(baseDir)
	if baseDir == "" {
		return "", errors.New("library path is empty")
	}
	baseAbs, err := filepath.Abs(baseDir)
	if err != nil {
		return "", fmt.Errorf("resolve library path: %w", err)
	}
	return libraryAudioPathFromBase(baseAbs, song)
}

func libraryAudioPathFromBase(baseAbs string, song types.AudioSong) (string, error) {
	relativePath := song.AudioFilePath
	if relativePath == "" {
		if strings.TrimSpace(song.ArtistName) == "" || strings.TrimSpace(song.AlbumName) == "" || strings.TrimSpace(song.Name) == "" {
			return "", errors.New("song path fields are required")
		}
		relativePath = filepath.Join(song.ArtistName, song.AlbumName, song.Name+".m4a")
		for _, component := range []string{song.ArtistName, song.AlbumName, song.Name} {
			if hasUnsafePathSegment(component) {
				return "", errors.New("song path field is unsafe")
			}
		}
	}
	if hasUnsafePathSegment(relativePath) {
		return "", errors.New("audio path is unsafe")
	}
	fullAbs := filepath.Join(baseAbs, relativePath)
	prefix := baseAbs
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	if fullAbs == baseAbs || !strings.HasPrefix(fullAbs, prefix) {
		return "", errors.New("audio path escapes library")
	}
	return fullAbs, nil
}

func hasUnsafePathSegment(value string) bool {
	if filepath.IsAbs(value) {
		return true
	}
	for _, segment := range strings.FieldsFunc(value, func(r rune) bool {
		return r == '/' || r == '\\'
	}) {
		if segment == ".." {
			return true
		}
	}
	return false
}
