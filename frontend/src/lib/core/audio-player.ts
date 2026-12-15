import { api } from '../api';
import {
  next,
  setController,
  setDuration,
  setPlaybackStatus,
  setTime,
  getPlayerState,
  updateSongPlayCount,
} from './player-store.svelte';
import { notify } from '../notifications';
import {
  abortAudioPrefetch,
  isAudioPrefetched,
  prefetchSongAudio,
  songAudioUrl,
} from './audio-prefetch';
import { createPlaybackStartTimer } from './playback-start-timer';
import { seconds as parseISODurationSeconds } from '../music';
import { library } from '../state.svelte';
import type { PlaybackController, Song } from '../types';
import {
  configureAudioSession,
  initMediaSession,
} from './media-session.svelte';

type PlayTracker = {
  trackId: string;
  listenedSeconds: number;
  recorded: boolean;
  lastTick: number;
};

let initialized = false;
let raf = 0;
let playTracker: PlayTracker | null = null;
const PLAY_COUNT_SECONDS = 10;
let loadedAudioUrl = '';
const playbackStart = createPlaybackStartTimer((report) => {
  api.reportPlaybackStart(report).catch(() => {
    // Telemetry must never affect playback.
  });
});

export function initAudioPlayer() {
  if (initialized) return;
  initialized = true;
  const audio = new Audio();
  audio.preload = 'auto';
  configureAudioSession();
  initMediaSession();

  audio.addEventListener('loadstart', () => {
    if (isActive() && !audio.paused && !audio.ended)
      setPlaybackStatus('loading');
  });
  audio.addEventListener('loadedmetadata', () => {
    if (isActive()) syncDuration(audio);
  });
  audio.addEventListener('durationchange', () => {
    if (isActive()) syncDuration(audio);
  });
  audio.addEventListener('playing', () => {
    if (!isActive()) return;
    playbackStart.playing();
    setPlaybackStatus('playing');
    startPolling(audio, isActive);
    const { queue, currentIndex } = getPlayerState();
    prefetchSongAudio(queue[currentIndex + 1]);
  });
  audio.addEventListener('canplay', () => {
    if (!isActive()) return;
    if (!audio.paused) setPlaybackStatus('playing');
  });
  audio.addEventListener('pause', () => {
    if (!isActive()) return;
    stopPolling();
    setTime(audio.currentTime || 0);
    if (!audio.ended) setPlaybackStatus('paused');
  });
  audio.addEventListener('waiting', () => {
    if (isActive() && !audio.paused && !audio.ended)
      setPlaybackStatus('loading');
  });
  audio.addEventListener('stalled', () => {
    // A stalled download can still have enough buffered audio to keep playing.
    if (isActive() && !audio.paused && !audio.ended && audio.readyState < 3)
      setPlaybackStatus('loading');
  });
  audio.addEventListener('ended', () => {
    if (!isActive()) return;
    stopPolling();
    playbackStart.autoAdvance(() => next());
  });
  audio.addEventListener('error', () => {
    if (!isActive()) return;
    stopPolling();
    console.warn('Audio playback error', {
      code: audio.error?.code,
      message: audio.error?.message,
    });
    notify('Audio playback error. Skipping...', 'error', {
      id: 'audio-playback-error',
    });
    playbackStart.cancel();
    playbackStart.autoAdvance(() => next());
  });
  audio.addEventListener('timeupdate', () => {
    if (!isActive()) return;
    setTime(audio.currentTime || 0);
    // Recover from late loading events even if no new `playing` event arrives.
    if (
      !audio.paused &&
      !audio.ended &&
      !audio.seeking &&
      audio.readyState >= 3
    ) {
      setPlaybackStatus('playing');
      startPolling(audio, isActive);
    }
  });

  const controller: PlaybackController = {
    load: (song: Song) => {
      const audioUrl = songAudioUrl(song);
      if (!audioUrl) {
        console.info('No audio URL available for song', {
          trackId: song?.trackId,
          isAvailable: song?.isAvailable,
        });
        return;
      }
      stopPolling();
      resetPlayTracker(song.trackId);
      console.info('Loading song audio', { trackId: song.trackId, audioUrl });
      loadedAudioUrl = audioUrl;
      playbackStart.loaded();
      abortAudioPrefetch(audioUrl);
      const targetSrc = new URL(audioUrl, window.location.href).href;
      if (audio.src !== targetSrc) {
        audio.src = audioUrl;
        audio.load();
      } else if (audio.readyState >= 2) {
        audio.currentTime = 0;
      } else {
        audio.load();
      }
    },
    play: () => {
      configureAudioSession();
      playbackStart.playRequested(isAudioPrefetched(loadedAudioUrl));
      const promise = audio.play();
      if (promise?.catch) {
        promise.catch((error: unknown) => {
          playbackStart.cancel();
          if (!isActive()) return;
          console.warn('Audio play failed', error);
          setPlaybackStatus('paused');
        });
      }
    },
    pause: () => {
      playbackStart.cancel();
      stopPolling();
      audio.pause();
    },
    stop: () => {
      playbackStart.cancel();
      audio.pause();
      audio.removeAttribute('src');
      audio.load();
      stopPolling();
      playTracker = null;
    },
    seekTo: (seconds: number) => {
      audio.currentTime = Math.max(0, Number(seconds) || 0);
      setTime(audio.currentTime || 0);
    },
    getCurrentTime: () => audio.currentTime || 0,
    getDuration: () => (Number.isFinite(audio.duration) ? audio.duration : 0),
    setVolume: (volume: number) => {
      audio.volume = Math.max(0, Math.min(1, Number(volume) / 100));
    },
    getVolume: () => Math.round((audio.volume ?? 1) * 100),
    toggleMute: () => {
      audio.muted = !audio.muted;
    },
    isMuted: () => audio.muted,
  };
  const isActive = () => {
    const active = getPlayerState().controller;
    return active === controller || active?.usesAudio?.(controller);
  };
  setController(controller);
}

function syncDuration(audio: HTMLAudioElement) {
  const duration = Number.isFinite(audio.duration)
    ? audio.duration
    : parseISODurationSeconds(
        getPlayerState().queue[getPlayerState().currentIndex]?.duration,
      );
  setDuration(duration || 0);
}

function startPolling(
  audio: HTMLAudioElement,
  isActive: () => boolean | undefined,
) {
  if (raf) return;
  let last = 0;
  const step = () => {
    if (!isActive()) {
      stopPolling();
      return;
    }
    const now = performance.now();
    if (now - last > 250) {
      last = now;
      setTime(audio.currentTime || 0);
      syncDuration(audio);
      trackListeningInterval(audio);
    }
    raf = requestAnimationFrame(step);
  };
  raf = requestAnimationFrame(step);
}

function stopPolling() {
  if (!raf) return;
  cancelAnimationFrame(raf);
  raf = 0;
  if (playTracker) playTracker.lastTick = 0;
}

function resetPlayTracker(trackId: string) {
  playTracker = { trackId, listenedSeconds: 0, recorded: false, lastTick: 0 };
}

function trackListeningInterval(audio: HTMLAudioElement) {
  if (!playTracker || playTracker.recorded || audio.paused || audio.ended)
    return;
  const now = performance.now();
  if (playTracker.lastTick) {
    playTracker.listenedSeconds += Math.max(
      0,
      (now - playTracker.lastTick) / 1000,
    );
  }
  playTracker.lastTick = now;
  if (playTracker.listenedSeconds >= PLAY_COUNT_SECONDS) {
    recordCurrentPlay(playTracker.trackId);
  }
}

async function recordCurrentPlay(trackId: string) {
  if (!playTracker || playTracker.recorded || playTracker.trackId !== trackId)
    return;
  playTracker.recorded = true;
  try {
    const result = await api.recordSongPlay(trackId);
    updateSongPlayCount(result.trackId, result.playCount);
    library.playCounts.set(result.trackId, result.playCount);
  } catch (error) {
    const status = (error as { status?: number } | null)?.status;
    if (status !== 404 && status !== 409) {
      console.warn('song play tracking failed', error);
    }
  }
}
