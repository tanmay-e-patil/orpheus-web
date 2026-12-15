<script lang="ts">
  import { notify } from '$lib/notifications';
  import { onDestroy } from 'svelte';
  import { fly } from 'svelte/transition';
  import { cubicOut } from 'svelte/easing';
  import {
    Play,
    Pause,
    SkipBack,
    SkipForward,
    ListMusic,
    Volume2,
    Music2,
    ScrollText,
    ChevronDown,
    PanelRightClose,
  } from '@lucide/svelte';
  import * as Sheet from '$lib/components/ui/sheet';
  import * as Tabs from '$lib/components/ui/tabs';
  import Artwork from './Artwork.svelte';
  import PlayerArtwork from './PlayerArtwork.svelte';
  import PlayerGlow from './PlayerGlow.svelte';
  import Lyrics from './Lyrics.svelte';
  import InlineVideo from './InlineVideo.svelte';
  import { ui, layout } from '$lib/state.svelte';
  import {
    player,
    play,
    pause,
    prev,
    next,
    seek,
    setQueue,
  } from '$lib/core/player-store.svelte';
  import { prefetchSongAudio } from '$lib/core/audio-prefetch';
  import { clock } from '$lib/music';
  import { playerDismiss } from '$lib/player-dismiss';
  let videoComponent: { activate(fullscreen?: boolean): void } | undefined =
    $state();
  const visible = $derived(layout.dockedPlayer || ui.nowPlaying);
  const dismissable = $derived(ui.nowPlaying && !layout.dockedPlayer);
  const dismissOnSwipe = (node: HTMLElement) =>
    playerDismiss(node, () => (ui.nowPlaying = false));
  let panel = $state<'lyrics' | 'queue' | null>(null);
  let tab = $state('song'),
    videoSongId = $state<string | null>(null),
    volume = $state(80);
  let largeArtwork: HTMLDivElement | undefined = $state();
  let smallArtwork: HTMLDivElement | undefined = $state();
  const compactArtwork = $derived(!!panel || tab === 'video');
  const song = $derived(player.song);
  const canPlay = $derived(
    !!song && (song.isAvailable || videoSongId === song.trackId),
  );
  const loading = $derived(player.status === 'loading');
  const playing = $derived(
    player.status === 'playing' || player.status === 'loading',
  );
  const progress = $derived(
    player.duration
      ? Math.min(100, (player.currentTime / player.duration) * 100)
      : 0,
  );
  $effect(() => {
    if (!visible || tab === 'song') videoSongId = null;
    else if (tab === 'video' && song?.youtubeVideoId)
      videoSongId = song.trackId;
    else if (song?.trackId !== videoSongId) videoSongId = null;
  });
  $effect(() => {
    if (tab !== 'video' || !visible) ui.videoDockedLayout = null;
  });
  onDestroy(() => (ui.videoDockedLayout = null));
  function playerMotion(node: Element, { pane = false } = {}) {
    return fly(node, {
      x: pane ? node.getBoundingClientRect().width : 0,
      y: pane ? 0 : 20,
      opacity: pane ? 1 : 0,
      duration: window.matchMedia('(prefers-reduced-motion: reduce)').matches
        ? 0
        : pane
          ? 320
          : 180,
      easing: cubicOut,
    });
  }
  function toggle() {
    playing ? pause() : play();
  }
  function expand(value = 'song') {
    panel = value === 'lyrics' || value === 'queue' ? value : null;
    if (!panel) tab = 'song';
    ui.playerPaneCollapsed = false;
    ui.nowPlaying = true;
  }
</script>

{#if song}
  <span class="sr-only" role="status">{loading ? 'Loading audio' : ''}</span>
  {#snippet seekBar(label: string, mini = false)}
    <span class="seek-control" class:mini-progress={mini} class:loading>
      <input
        type="range"
        min="0"
        max={player.duration || 1}
        step="0.1"
        value={player.currentTime}
        oninput={(e) => seek(Number(e.currentTarget.value))}
        aria-label={label}
        aria-busy={loading}
        disabled={!canPlay || loading}
        style={`--progress:${progress}%`}
      />
      <span class="seek-loading" aria-hidden="true"></span>
    </span>
  {/snippet}
  {#snippet songControls()}
    <div class="now-playing-song-details">
      {#if compactArtwork}<div
          bind:this={smallArtwork}
          class="now-playing-artwork-small"
          aria-hidden="true"
        ></div>{/if}
      <div class="now-playing-metadata">
        <h2 class="now-playing-title">{song.name}</h2>
        <p class="muted">{song.artistName} · {song.albumName}</p>
        {#if !song.isAvailable && !videoSongId}<p class="availability-note">
            Audio unavailable.{song.youtubeVideoId
              ? ' Open the Video tab to listen on YouTube.'
              : ''}
          </p>{/if}
      </div>
    </div>
    <div class="expanded-seek">
      {@render seekBar('Seek in Now Playing')}
      <div>
        <span>{clock(player.currentTime)}</span><span>
          {clock(player.duration)}
        </span>
      </div>
    </div>
    <div class="now-playing-actions">
      <div class="transport expanded">
        <button class="icon-control" aria-label="Previous song" onclick={prev}>
          <SkipBack size={24} fill="currentColor" />
        </button><button
          class="play-control"
          aria-label={playing ? 'Pause song' : 'Play song'}
          disabled={!canPlay}
          onclick={toggle}
        >
          {#if playing}<Pause size={23} fill="currentColor" />{:else}<Play
              size={23}
              fill="currentColor"
            />{/if}
        </button><button
          class="icon-control"
          aria-label="Next song"
          onclick={next}
        >
          <SkipForward size={24} fill="currentColor" />
        </button>
      </div>
      <div class="now-playing-utilities">
        <button
          class="icon-control now-playing-lyrics-toggle"
          aria-label="Show lyrics"
          aria-pressed={panel === 'lyrics'}
          aria-controls="player-lyrics"
          onclick={() => (panel = panel === 'lyrics' ? null : 'lyrics')}
        >
          <ScrollText size={20} />
        </button>
        <button
          class="icon-control now-playing-queue-toggle"
          aria-label="Show queue"
          aria-pressed={panel === 'queue'}
          aria-controls="player-queue"
          onclick={() => (panel = panel === 'queue' ? null : 'queue')}
        >
          <ListMusic size={20} />
        </button>
      </div>
    </div>
    {#if layout.dockedPlayer}
      <div class="dock-volume">
        <Volume2 size={16} />
        <input
          type="range"
          min="0"
          max="100"
          bind:value={volume}
          aria-label="Volume"
          style={`--progress:${volume}%`}
          oninput={(e) =>
            player.controller?.setVolume(Number(e.currentTarget.value))}
        />
      </div>
    {/if}
  {/snippet}
  {#if !layout.dockedPlayer && !ui.nowPlaying}
    <footer
      class="player-bar"
      aria-label="Music player"
      transition:playerMotion
      inert={layout.dockedPlayer || ui.nowPlaying}
      aria-hidden={layout.dockedPlayer || ui.nowPlaying}
    >
      <button
        class="player-bar-open"
        aria-label="Expand Now Playing"
        onclick={() => expand()}
      ></button>
      <button
        class="mini-song"
        onclick={() => expand()}
        aria-label={`Open Now Playing: ${song.name}`}
      >
        <Artwork src={song.albumArt} /><span>
          <strong>{song.name}</strong><small>{song.artistName}</small>
        </span>
      </button>
      <div class="desktop-playback">
        <div class="transport">
          <button
            class="icon-control"
            aria-label="Previous song"
            onclick={prev}
          >
            <SkipBack size={17} fill="currentColor" />
          </button><button
            class="play-control"
            aria-label={playing ? 'Pause' : 'Play'}
            disabled={!canPlay}
            onclick={toggle}
          >
            {#if playing}<Pause size={17} fill="currentColor" />{:else}<Play
                size={17}
                fill="currentColor"
              />{/if}
          </button><button
            class="icon-control"
            aria-label="Next song"
            onclick={next}
          >
            <SkipForward size={17} fill="currentColor" />
          </button>
        </div>
        <div class="seek-row">
          <span>{clock(player.currentTime)}</span>{@render seekBar(
            'Seek playback',
          )}<span>{clock(player.duration)}</span>
        </div>
      </div>
      <div class="player-secondary">
        <button
          class="icon-control"
          aria-label="Show lyrics"
          onclick={() => expand('lyrics')}
        >
          <ScrollText size={18} />
        </button><button
          class="icon-control"
          aria-label="Show queue"
          onclick={() => expand('queue')}
        >
          <ListMusic size={19} />
        </button><Volume2 size={16} /><input
          type="range"
          min="0"
          max="100"
          bind:value={volume}
          aria-label="Volume"
          oninput={(e) =>
            player.controller?.setVolume(Number(e.currentTarget.value))}
        />
      </div>
      <div class="mobile-playback">
        <button
          class="icon-control"
          aria-label={playing ? 'Pause' : 'Play'}
          disabled={!canPlay}
          onclick={toggle}
        >
          {#if playing}<Pause size={22} fill="currentColor" />{:else}<Play
              size={22}
              fill="currentColor"
            />{/if}
        </button><button
          class="icon-control"
          aria-label="Next song"
          onclick={next}
        >
          <SkipForward size={19} />
        </button>
      </div>
      {@render seekBar('Seek playback in mini-player', true)}
    </footer>
  {/if}
  {#snippet playerContent()}
    <PlayerGlow src={song.albumArt} />
    <PlayerArtwork
      src={song.albumArt}
      target={compactArtwork ? smallArtwork : largeArtwork}
    />
    <Tabs.Root
      bind:value={tab}
      class={`now-playing-body${compactArtwork ? '' : ' artwork-view'}`}
    >
      <div class="now-playing-header" data-player-drag-region>
        <button
          class="icon-control now-playing-close"
          aria-label={layout.dockedPlayer
            ? 'Collapse Now Playing'
            : 'Close player'}
          onclick={() => {
            ui.videoDockedLayout = null;
            if (layout.dockedPlayer) ui.playerPaneCollapsed = true;
            ui.nowPlaying = false;
          }}
        >
          {#if layout.dockedPlayer}<PanelRightClose
              size={20}
            />{:else}<ChevronDown size={24} />{/if}
        </button>
        <Tabs.List class="now-playing-tabs" aria-label="Now Playing sections">
          <Tabs.Trigger value="song" onclick={() => (panel = null)}>
            Song
          </Tabs.Trigger><Tabs.Trigger
            value="video"
            onclick={() => {
              panel = null;
              ui.videoDockedLayout = layout.dockedPlayer;
              tab = 'video';
              videoComponent?.activate(true);
            }}
            disabled={!song.youtubeVideoId}
          >
            Video
          </Tabs.Trigger>
        </Tabs.List>
      </div>
      <div class="now-playing-stage">
        <div class="now-playing-media-panels" class:auxiliary-open={!!panel}>
          <Tabs.Content value="song" class="now-playing-listen">
            <div class="now-playing-media" data-player-drag-region>
              <div
                bind:this={largeArtwork}
                class="now-playing-artwork-large"
                aria-hidden="true"
              ></div>
            </div>
          </Tabs.Content>
          <Tabs.Content
            value="video"
            class="now-playing-listen"
            hidden={tab !== 'video' || !!panel}
          >
            <div class="now-playing-media showing-video">
              {#if song.youtubeVideoId}
                {#key song.trackId}<InlineVideo
                    bind:this={videoComponent}
                    active={visible && tab === 'video'}
                    id={song.youtubeVideoId}
                    onerror={(message) => {
                      videoSongId = null;
                      notify(message, 'error');
                    }}
                  />{/key}
              {/if}
            </div>
          </Tabs.Content>
        </div>
        <section
          id="player-lyrics"
          aria-label="Lyrics"
          class="now-playing-lyrics"
          hidden={panel !== 'lyrics'}
        >
          <Lyrics visible={panel === 'lyrics' && visible} />
        </section>
        <section
          id="player-queue"
          aria-label="Queue"
          class="now-playing-queue"
          hidden={panel !== 'queue'}
        >
          <p class="small muted">
            {player.queue.length} songs in this listening session
          </p>
          <div class="queue-list">
            {#each player.queue as queued, index}<button
                class:current={index === player.currentIndex}
                onpointerdown={() => {
                  if (index !== player.currentIndex)
                    prefetchSongAudio(queued, fetch, 'high');
                }}
                onclick={() => setQueue(player.queue, index)}
              >
                <Artwork src={queued.albumArt} size="small" /><span>
                  <strong>{queued.name}</strong><small>
                    {queued.artistName}
                  </small>
                </span>{#if index === player.currentIndex}<Music2
                    size={16}
                  />{/if}
              </button>{/each}
          </div>
        </section>
      </div>
      <div class="now-playing-controls">{@render songControls()}</div>
    </Tabs.Root>
  {/snippet}
  {#if layout.dockedPlayer}
    <aside
      class="now-playing-sheet now-playing-dock"
      aria-label="Now Playing"
      transition:playerMotion={{ pane: true }}
      inert={!layout.dockedPlayer}
      aria-hidden={!layout.dockedPlayer}
    >
      {@render playerContent()}
    </aside>
  {:else}
    <Sheet.Root bind:open={ui.nowPlaying}>
      <Sheet.Content
        forceMount
        preventScroll={ui.nowPlaying}
        style={ui.nowPlaying ? undefined : 'display: none;'}
        {@attach dismissable && dismissOnSwipe}
        side="bottom"
        class="now-playing-sheet"
        showCloseButton={false}
      >
        <Sheet.Header class="sr-only">
          <Sheet.Title>Now playing</Sheet.Title>
          <Sheet.Description>{song.name} · {song.artistName}</Sheet.Description>
        </Sheet.Header>
        {@render playerContent()}
      </Sheet.Content>
    </Sheet.Root>
  {/if}
{/if}
