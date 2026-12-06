<script lang="ts">
  import Icon from "./Icon.svelte";
  import { around } from "../lib/i18n";
  import { t } from "../lib/i18n.svelte";
  import { localStore, safeGet } from "../lib/storage";
  import type { RoomChoice } from "../lib/room";

  // The join screen of a room link (see lib/room): a name (none when logged
  // in), the camera's picture and the microphone, each on or off, and Join.
  // The camera's preview also asks for it, so the call needs no question for
  // it (the microphone is asked for on Join).
  let {
    askName,
    guestsOff,
    account,
    serverName,
    onJoin,
    onOther,
  }: {
    askName: boolean;
    guestsOff: boolean;
    // Logged in: who joins.
    account: string | null;
    serverName: string | null;
    // Rejects with the reason (a name in use, for example).
    onJoin: (choice: RoomChoice, name: string | null) => Promise<void>;
    // "Log in instead" (logged out), "Open without joining" (logged in).
    onOther: () => void;
  } = $props();

  let name = $state(safeGet(localStore(), "username") ?? "");
  let camera = $state(true);
  let mic = $state(true);
  let noCamera = $state(false);
  let busy = $state(false);
  let error = $state<string | null>(null);
  let video = $state<HTMLVideoElement>();
  let preview: MediaStream | null = null;
  const stopPreview = () => {
    preview?.getTracks().forEach((track) => track.stop());
    preview = null;
  };
  // Again on each toggle: an off camera shows nothing and keeps no light
  // on. Not while joining; again after a failed Join.
  $effect(() => {
    if (!camera || busy || !navigator.mediaDevices?.getUserMedia) return;
    let gone = false;
    navigator.mediaDevices
      .getUserMedia({ video: { facingMode: "user" }, audio: false })
      .then((media) => {
        if (gone) return media.getTracks().forEach((track) => track.stop());
        preview = media;
        if (video) video.srcObject = media;
      })
      .catch(() => {
        // No camera (or no access): the call still works without it.
        if (!gone) [noCamera, camera] = [true, false];
      });
    return () => {
      gone = true;
      stopPreview();
    };
  });

  const join = async (event: SubmitEvent) => {
    event.preventDefault();
    if (askName && !name.trim()) return;
    busy = true;
    error = null;
    stopPreview(); // phones open one camera at a time: the call's own next
    try {
      await onJoin({ camera, mic }, askName ? name.trim() : null);
    } catch (err) {
      error = err instanceof Error ? err.message : String(err);
      busy = false;
    }
  };
</script>

<div class="screen">
  <form class="card" onsubmit={join}>
    <h1>{t("login.roomTitle")}</h1>
    {#if serverName}<p class="sub">{serverName}</p>{/if}
    <div class="preview">
      <!-- Mirrored, as a mirror: what people expect of their own picture. -->
      <video bind:this={video} autoplay muted playsinline hidden={!camera}></video>
      {#if !camera}<Icon name="camera" off size={40} />{/if}
    </div>
    <div class="toggles">
      <button type="button" aria-pressed={camera} class:off={!camera} onclick={() => ((camera = !camera), (noCamera = false))}>
        <Icon name="camera" off={!camera} />{t("login.roomCamera")}
      </button>
      <button type="button" aria-pressed={mic} class:off={!mic} onclick={() => (mic = !mic)}>
        <Icon name="mic" off={!mic} />{t("login.roomMic")}
      </button>
    </div>
    {#if noCamera}<p class="hint" role="status">{t("login.roomNoCamera")}</p>{/if}
    {#if askName}
      <label>
        {t("login.name")}
        <input bind:value={name} required maxlength="32" autocomplete="nickname" disabled={guestsOff} />
      </label>
    {:else if account}
      {@const [before, after] = around(t("login.loggedInAs"), "name")}
      <p class="sub">{before}<strong>{account}</strong>{after}</p>
    {/if}
    {#if guestsOff}<p class="error" role="alert">{t("login.roomGuestsOff")}</p>{/if}
    {#if error}<p class="error" role="alert">{error}</p>{/if}
    <button class="primary" type="submit" disabled={busy || guestsOff}>{t("login.join")}</button>
    <button type="button" class="link" onclick={onOther}>{t(askName ? "login.roomLogIn" : "login.roomOpenApp")}</button>
  </form>
</div>

<style>
  .screen {
    display: flex;
    align-items: center;
    justify-content: safe center;
    flex-direction: column;
    overflow-y: auto;
    height: 100%;
    padding: var(--safe-top) var(--safe-right) var(--safe-bottom) var(--safe-left);
    background: var(--bg-rail);
  }
  .card {
    display: flex;
    flex-direction: column;
    gap: 14px;
    width: min(420px, 100% - 32px);
    margin-block: 16px;
    padding: 24px;
    border-radius: 8px;
    background: var(--bg-main);
  }
  h1 {
    margin: 0;
    font-size: 24px;
    text-align: center;
  }
  .sub {
    margin: -6px 0 0;
    color: var(--text-muted);
    text-align: center;
  }
  .preview {
    display: grid;
    place-items: center;
    aspect-ratio: 4 / 3;
    overflow: hidden;
    border-radius: 8px;
    background: #000;
    color: rgb(255 255 255 / 0.6);
  }
  video {
    width: 100%;
    height: 100%;
    object-fit: cover;
    transform: scaleX(-1);
  }
  .toggles {
    display: flex;
    gap: 8px;
  }
  /* On: the accent's outline; off: red, the icon crossed out. */
  .toggles button {
    flex: 1;
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 8px;
    min-height: 44px;
    border: 2px solid var(--accent);
    border-radius: 4px;
    background: var(--bg-active);
    color: var(--accent);
    font-weight: 600;
  }
  .toggles button.off {
    border-color: var(--danger);
    background: var(--danger);
    color: #fff;
  }
  .toggles button.off :global(svg path) {
    stroke: currentColor;
  }
  label {
    display: flex;
    flex-direction: column;
    gap: 6px;
    font-size: 12px;
    font-weight: 600;
    text-transform: uppercase;
    color: var(--text-muted);
  }
  input {
    padding: 10px;
    border: none;
    border-radius: 4px;
    background: var(--bg-rail);
    outline: none;
    font-size: 16px; /* keeps phones from zooming in */
    font-weight: normal;
    color: var(--text);
  }
  .primary {
    padding: 12px;
    border-radius: 4px;
    background: var(--accent-strong);
    color: var(--text-on-accent);
    font-weight: 600;
  }
  .primary:disabled {
    opacity: 0.5;
  }
  .link {
    color: var(--text-muted);
    font-size: 14px;
  }
  .link:hover {
    color: var(--text);
    text-decoration: underline;
  }
  .hint {
    margin: 0;
    color: var(--text-muted);
    font-size: 13px;
  }
  .error {
    margin: 0;
    color: var(--danger);
  }
</style>
