import type { Song } from '../types';

type ConnectionInfo = { saveData?: boolean; effectiveType?: string };

const MAX_REMEMBERED = 50;
const prefetched = new Set<string>();
const completed = new Set<string>();
const inFlight = new Map<string, AbortController>();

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

/**
 * Warms the browser HTTP cache with the next queued song's audio so skipping
 * to it starts without a network round trip. Versioned audio URLs are served
 * with `Cache-Control: private, max-age=31536000, immutable`; unversioned URLs
 * fall back to ETag revalidation (304).
 */
export function prefetchSongAudio(
  song: Song | null | undefined,
  fetchImpl: typeof fetch = fetch,
): Promise<void> | null {
  if (!song?.trackId || song.isAvailable === false) return null;
  const url = songAudioUrl(song);
  if (!url || prefetched.has(url) || constrainedConnection()) return null;
  if (prefetched.size >= MAX_REMEMBERED) {
    prefetched.clear();
    completed.clear();
  }
  prefetched.add(url);
  const controller = new AbortController();
  inFlight.set(url, controller);
  return fetchImpl(url, {
    credentials: 'same-origin',
    priority: 'low',
    signal: controller.signal,
  } as RequestInit)
    .then(async (response) => {
      if (!response.ok) throw new Error(`HTTP ${response.status}`);
      // The body must be read to completion for the cache entry to be complete.
      await response.blob();
      if (inFlight.get(url) === controller) {
        completed.add(url);
      }
    })
    .catch(() => {
      prefetched.delete(url);
    })
    .finally(() => {
      if (inFlight.get(url) === controller) {
        inFlight.delete(url);
      }
    });
}

/**
 * Cancels an in-flight prefetch for `url` before `<audio>` requests it so
 * Chromium does not stall `<audio>` behind the HTTP cache writer lock.
 */
export function abortAudioPrefetch(url: string) {
  const controller = inFlight.get(url);
  if (!controller) return;
  inFlight.delete(url);
  prefetched.delete(url);
  controller.abort();
}

export function isAudioPrefetched(url: string): boolean {
  return completed.has(url);
}

export function resetAudioPrefetch() {
  for (const controller of inFlight.values()) controller.abort();
  inFlight.clear();
  prefetched.clear();
  completed.clear();
}
