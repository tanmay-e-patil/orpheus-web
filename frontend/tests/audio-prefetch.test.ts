import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import {
  abortAudioPrefetch,
  prefetchSongAudio,
  resetAudioPrefetch,
  songAudioUrl,
} from '../src/lib/core/audio-prefetch';
import type { Song } from '../src/lib/types';

const song = (trackId: string, extra: Partial<Song> = {}) =>
  ({
    trackId,
    name: trackId,
    artistName: 'Artist',
    albumName: 'Album',
    isAvailable: true,
    ...extra,
  }) as Song;

const ok = () =>
  vi.fn(
    async () => new Response('audio', { status: 200 }),
  ) as unknown as typeof fetch;

beforeEach(() => resetAudioPrefetch());
afterEach(() => vi.unstubAllGlobals());

it('builds the versioned audio URL or falls back to the track route', () => {
  expect(
    songAudioUrl(song('a b', { audioUrl: '/api/songs/a%20b/audio?v=1' })),
  ).toBe('/api/songs/a%20b/audio?v=1');
  expect(songAudioUrl(song('a b'))).toBe('/api/songs/a%20b/audio');
  expect(songAudioUrl(null)).toBe('');
});

it('prefetches the next song once with credentials and low priority', async () => {
  const fetchImpl = ok();
  await prefetchSongAudio(song('next'), fetchImpl);
  expect(prefetchSongAudio(song('next'), fetchImpl)).toBeNull();
  expect(fetchImpl).toHaveBeenCalledTimes(1);
  expect(fetchImpl).toHaveBeenCalledWith(
    '/api/songs/next/audio',
    expect.objectContaining({
      credentials: 'same-origin',
      priority: 'low',
    }),
  );
});

it('skips missing, unavailable songs and constrained connections', () => {
  const fetchImpl = ok();
  expect(prefetchSongAudio(undefined, fetchImpl)).toBeNull();
  expect(
    prefetchSongAudio(song('x', { isAvailable: false }), fetchImpl),
  ).toBeNull();
  vi.stubGlobal('navigator', { connection: { saveData: true } });
  expect(prefetchSongAudio(song('y'), fetchImpl)).toBeNull();
  vi.stubGlobal('navigator', { connection: { effectiveType: 'slow-2g' } });
  expect(prefetchSongAudio(song('z'), fetchImpl)).toBeNull();
  expect(fetchImpl).not.toHaveBeenCalled();
});

it('allows a retry after a failed prefetch', async () => {
  const failing = vi.fn(
    async () => new Response('', { status: 503 }),
  ) as unknown as typeof fetch;
  await prefetchSongAudio(song('retry'), failing);
  const fetchImpl = ok();
  await prefetchSongAudio(song('retry'), fetchImpl);
  expect(fetchImpl).toHaveBeenCalledTimes(1);
});

it('aborts an in-flight prefetch so <audio> does not block on the HTTP cache lock', async () => {
  let capturedSignal: AbortSignal | undefined;
  const pending = vi.fn(
    (_url: string, init?: RequestInit) =>
      new Promise<Response>((_resolve, reject) => {
        capturedSignal = init?.signal ?? undefined;
        capturedSignal?.addEventListener('abort', () =>
          reject(new DOMException('Aborted', 'AbortError')),
        );
      }),
  ) as unknown as typeof fetch;
  const promise = prefetchSongAudio(song('inflight'), pending);
  expect(capturedSignal?.aborted).toBe(false);
  abortAudioPrefetch('/api/songs/inflight/audio');
  expect(capturedSignal?.aborted).toBe(true);
  await promise;
  const retry = ok();
  await prefetchSongAudio(song('inflight'), retry);
  expect(retry).toHaveBeenCalledTimes(1);
});
