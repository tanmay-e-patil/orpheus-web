import type { Song } from '../types';

type ConnectionInfo = { saveData?: boolean; effectiveType?: string };

const MAX_REMEMBERED = 50;
const prefetched = new Set<string>();
const completed = new Set<string>();

export function songAudioUrl(song: Song | null | undefined): string {
  if (!song) return '';
  return (
    song.audioUrl ||
    (song.trackId ? `/api/songs/${encodeURIComponent(song.trackId)}/audio` : '')
  );
}

function constrainedConnection(): boolean {
  const connection = (navigator as Navigator & { connection?: ConnectionInfo })
    .connection;
  return Boolean(
    connection?.saveData || connection?.effectiveType?.includes('2g'),
  );
}

export type PrefetchPriority = 'low' | 'high';

/**
 * Warms the browser HTTP cache with a song's audio so clicking or skipping to
 * it starts without a network round trip. Versioned audio URLs are served with
 * `Cache-Control: private, max-age=31536000, immutable`; unversioned URLs fall
 * back to ETag revalidation (304).
 */
export function prefetchSongAudio(
  song: Song | null | undefined,
  fetchImpl: typeof fetch = fetch,
  priority: PrefetchPriority = 'low',
): Promise<void> | null {
  if (!song?.trackId || song.isAvailable === false) return null;
  const url = songAudioUrl(song);
  if (!url || prefetched.has(url) || constrainedConnection()) return null;
  if (prefetched.size >= MAX_REMEMBERED) {
    prefetched.clear();
    completed.clear();
  }
  prefetched.add(url);
  return fetchImpl(url, {
    credentials: 'same-origin',
    priority,
  } as RequestInit)
    .then(async (response) => {
      if (!response.ok) throw new Error(`HTTP ${response.status}`);
      // The body must be read to completion for the cache entry to be complete.
      await response.blob();
      completed.add(url);
    })
    .catch(() => {
      prefetched.delete(url);
    });
}

export function isAudioPrefetched(url: string): boolean {
  return completed.has(url);
}

export function resetAudioPrefetch() {
  prefetched.clear();
  completed.clear();
}
