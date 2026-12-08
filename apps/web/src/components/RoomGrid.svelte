<script lang="ts">
  import Avatar from "./Avatar.svelte";
  import Icon from "./Icon.svelte";
  import { roomColumns, type RoomTile } from "../lib/stream/roomGrid";
  import { nextTurn } from "../lib/stream/orientation";
  import { t } from "../lib/i18n.svelte";

  // The call in our voice channel (see lib/stream/roomGrid): a tile per
  // other person, their camera or their picture, a ring while they speak,
  // a mark while their microphone is off; our own camera small in a corner;
  // the microphone, camera and leave buttons below.
  let {
    tiles,
    watching,
    speaking,
    attach,
    detach,
    onWatch,
    me,
    camera,
    onMic,
    onCamera,
    onLeave,
  }: {
    tiles: RoomTile[];
    watching: readonly number[];
    speaking: ReadonlySet<number>;
    attach: (id: number, canvas: HTMLCanvasElement) => void;
    detach: (id: number, canvas: HTMLCanvasElement) => void;
    // A live camera we closed: watched again on a click.
    onWatch: (id: number) => void;
    me: { session: number; name: string; muted: boolean };
    // Our camera: its picture while on; off: why it cannot go on now.
    camera: { media: MediaStream | null; off?: string };
    onMic: () => void;
    onCamera: () => void;
    onLeave: () => void;
  } = $props();

  let width = $state(0);
  // Turned by us (see orientation), by camera; for this view only.
  let turns = $state<Record<number, number>>({});
  const cols = $derived(roomColumns(tiles.length, width < 600));

  const canvasOf = (canvas: HTMLCanvasElement, id: number) => {
    attach(id, canvas);
    return { destroy: () => detach(id, canvas) };
  };
  const videoOf = (video: HTMLVideoElement, media: MediaStream) => {
    video.srcObject = media;
    return { update: (next: MediaStream) => void (video.srcObject = next), destroy: () => void (video.srcObject = null) };
  };
</script>

<section class="room" aria-label={t("media.call")}>
  <div class="tiles" bind:clientWidth={width} style:--cols={cols}>
    {#each tiles as tile (tile.session)}
      <div class="tile" class:speaking={speaking.has(tile.session)}>
        {#if tile.camera !== null && watching.includes(tile.camera)}
          {@const turn = turns[tile.camera] ?? 0}
          <canvas use:canvasOf={tile.camera} aria-label={tile.name} class:turned={turn !== 0} class:quarter={turn % 180 !== 0} style:--turn="{turn}deg"></canvas>
          <button type="button" class="turn" onclick={() => (turns[tile.camera!] = nextTurn(turn))} title={t("media.turnPicture")}>
            <Icon name="rotate" size={16} /><span class="sr-only">{t("media.turnPicture")}</span>
          </button>
        {:else}
          <Avatar name={tile.name} size={72} />
          {#if tile.camera !== null}
            <button type="button" class="watch" onclick={() => onWatch(tile.camera!)}>{t("media.showCamera")}</button>
          {/if}
        {/if}
        <span class="name">
          {#if tile.muted}<span class="muted" title={t("media.micOff")}><Icon name="mic" off size={14} /><span class="sr-only">{t("media.micOff")}</span></span>{/if}
          <span class="ellipsis">{tile.name}</span>
        </span>
      </div>
    {:else}
      <p class="alone">{t("media.callAlone")}</p>
    {/each}
  </div>
  <div class="self" class:speaking={speaking.has(me.session)}>
    {#if camera.media}
      <video use:videoOf={camera.media} autoplay muted playsinline aria-label={t("media.yourCamera")}></video>
    {:else}
      <Avatar name={me.name} size={40} />
    {/if}
  </div>
  <div class="controls">
    <button type="button" class:off={me.muted} aria-pressed={!me.muted} onclick={onMic} title={t(me.muted ? "media.micOn" : "media.micOffAction")}>
      <Icon name="mic" off={me.muted} size={22} /><span class="sr-only">{t(me.muted ? "media.micOn" : "media.micOffAction")}</span>
    </button>
    <button
      type="button"
      class:off={!camera.media}
      aria-pressed={!!camera.media}
      disabled={!camera.media && !!camera.off}
      onclick={onCamera}
      title={!camera.media && camera.off ? camera.off : t(camera.media ? "media.cameraOff" : "media.cameraOn")}
    >
      <Icon name="camera" off={!camera.media} size={22} /><span class="sr-only">{t(camera.media ? "media.cameraOff" : "media.cameraOn")}</span>
    </button>
    <button type="button" class="leave" onclick={onLeave} title={t("media.leaveCall")}>
      <Icon name="hangup" size={22} /><span class="sr-only">{t("media.leaveCall")}</span>
    </button>
  </div>
</section>

<style>
  /* Most of the pane, the chat below it (APPROXIMATION: the call fills
     the pane but keeps a strip of its chat; no switch between them). */
  .room {
    position: relative;
    flex: 2 1 0;
    min-height: 0;
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding: 8px;
    background: #000;
  }
  .tiles {
    flex: 1;
    min-height: 0;
    display: grid;
    grid-template-columns: repeat(var(--cols), minmax(0, 1fr));
    grid-auto-rows: minmax(0, 1fr);
    gap: 8px;
  }
  .tile {
    position: relative;
    display: grid;
    place-items: center;
    min-height: 0;
    overflow: hidden;
    border-radius: 8px;
    background: #1c1c1f;
    container-type: size;
    outline: 3px solid transparent;
    outline-offset: -3px;
    transition: outline-color 0.15s;
  }
  .tile.speaking,
  .self.speaking {
    outline-color: var(--accent);
  }
  canvas {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    object-fit: cover;
  }
  /* Turned about the middle; a quarter turn swaps its sides, so it still
     fills the tile. */
  canvas.turned {
    inset: auto;
    left: 50%;
    top: 50%;
    translate: -50% -50%;
    rotate: var(--turn);
  }
  canvas.quarter {
    width: 100cqh;
    height: 100cqw;
  }
  .turn {
    position: absolute;
    top: 8px;
    right: 8px;
    display: grid;
    place-items: center;
    width: 28px;
    height: 28px;
    border-radius: 50%;
    background: rgb(0 0 0 / 0.5);
    color: #fff;
    opacity: 0.6;
  }
  .turn:hover,
  .turn:focus-visible {
    opacity: 1;
  }
  .watch {
    position: absolute;
    bottom: 40px;
    padding: 4px 10px;
    border-radius: 4px;
    background: rgb(255 255 255 / 0.15);
    color: #fff;
    font-size: 13px;
  }
  .name {
    position: absolute;
    left: 8px;
    bottom: 8px;
    max-width: calc(100% - 16px);
    display: flex;
    align-items: center;
    gap: 4px;
    padding: 2px 8px;
    border-radius: 4px;
    background: rgb(0 0 0 / 0.6);
    color: #fff;
    font-size: 13px;
  }
  .muted {
    display: inline-flex;
    color: var(--danger);
  }
  .alone {
    grid-column: 1 / -1;
    align-self: center;
    margin: 0;
    color: rgb(255 255 255 / 0.7);
    text-align: center;
  }
  /* Our own camera: small, over the lower right corner, mirrored. */
  .self {
    position: absolute;
    right: 16px;
    bottom: 72px;
    display: grid;
    place-items: center;
    width: clamp(88px, 18%, 180px);
    aspect-ratio: 4 / 3;
    overflow: hidden;
    border-radius: 8px;
    background: #2a2a2e;
    box-shadow: 0 2px 8px rgb(0 0 0 / 0.5);
    outline: 2px solid transparent;
    outline-offset: -2px;
  }
  video {
    width: 100%;
    height: 100%;
    object-fit: cover;
    transform: scaleX(-1);
  }
  .controls {
    display: flex;
    justify-content: center;
    gap: 12px;
  }
  .controls button {
    display: grid;
    place-items: center;
    width: 48px;
    height: 48px;
    border-radius: 50%;
    background: rgb(255 255 255 / 0.15);
    color: #fff;
  }
  .controls button:hover:not(:disabled) {
    background: rgb(255 255 255 / 0.25);
  }
  .controls button:disabled {
    opacity: 0.5;
  }
  .controls button.off,
  .controls .leave {
    background: var(--danger);
  }
  /* Off: the icon crossed out in white on the red. */
  .controls button.off :global(svg path) {
    stroke: currentColor;
  }
</style>
