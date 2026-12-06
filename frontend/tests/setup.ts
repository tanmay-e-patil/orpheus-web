import '@testing-library/jest-dom/vitest';
import { vi, beforeEach } from 'vitest';
import { syncRoute } from '../src/lib/navigation.svelte';
Object.defineProperty(window, 'matchMedia', {
  writable: true,
  value: vi.fn().mockImplementation((query) => ({
    matches: false,
    media: query,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
    addListener: vi.fn(),
    removeListener: vi.fn(),
    dispatchEvent: vi.fn(),
  })),
});
class Observer {
  observe() {}
  unobserve() {}
  disconnect() {}
}
vi.stubGlobal('ResizeObserver', Observer);
vi.stubGlobal('IntersectionObserver', Observer);
Element.prototype.scrollIntoView = vi.fn();
if (typeof Element.prototype.animate !== 'function') {
  Element.prototype.animate = vi.fn().mockImplementation(() => {
    let cancelled = false;
    const animation = {
      currentTime: 0,
      effect: null as AnimationEffect | null,
      playState: 'finished' as AnimationPlayState,
      onfinish: null as
        ((this: Animation, ev: AnimationPlaybackEvent) => unknown) | null,
      oncancel: null as
        ((this: Animation, ev: AnimationPlaybackEvent) => unknown) | null,
      cancel: vi.fn(() => {
        cancelled = true;
      }),
      finish: vi.fn(),
      pause: vi.fn(),
      play: vi.fn(),
    };
    queueMicrotask(() => {
      if (!cancelled) {
        animation.onfinish?.call(
          animation as unknown as Animation,
          new Event('finish') as AnimationPlaybackEvent,
        );
      }
    });
    return animation as unknown as Animation;
  });
}
window.scrollTo = vi.fn();
beforeEach(() => {
  localStorage.clear();
  history.replaceState({}, '', '/home');
  syncRoute();
});
