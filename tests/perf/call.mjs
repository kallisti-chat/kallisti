// A call between two headless Chromiums (raw CDP) with fake devices: the
// sender's camera and microphone play files that flash and beep together
// once per PERIOD (see call.sh); the receiver joins the same room with
// both off. Both pages note the flashes and beeps with wall-clock times
// (the same machine, so comparable): the sender where its camera and
// microphone give them, the receiver where a camera picture is drawn and
// where voice reaches the speakers. Prints the voice delay (mouth to ear),
// the picture delay (glass to glass) and picture minus voice.
//
//   CHROME=<headless chromium> node call.mjs <room URL> <video.y4m> <audio.wav> [out.json]
//
// DURATION: seconds of call (default 40). PERIOD: seconds between flashes
// (default 2, as made by call.sh); delays over it are not matched.
// ROTATE=180: the sender's camera gives its pixels upside down, with
// frames that say to turn them by 180 degrees (as a tablet's camera); the
// receiver counts pictures with the source's grey bar on top (upright) or
// at the bottom.
import { writeFileSync } from "node:fs";
import { launch, sleep } from "./chrome.mjs";

const [room, video, audio, out] = process.argv.slice(2);
if (!room || !video || !audio) throw new Error("usage: node call.mjs <room URL> <video.y4m> <audio.wav> [out.json]");
const DURATION = Number(process.env.DURATION ?? 40);
const PERIOD = Number(process.env.PERIOD ?? 2);
const ROTATE = Number(process.env.ROTATE ?? 0);

// Both pages: log.video and log.audio get the wall-clock times of flashes
// and beeps. Headless Chrome crashes on enumerateDevices (see
// tests/voice), so there are none.
const common = `
  const log = (window.__call = { video: [], audio: [], upright: 0, upsideDown: 0, rotated: null });
  const wall = () => performance.timeOrigin + performance.now();
  navigator.mediaDevices.enumerateDevices = async () => [];
  // A beep starts after this much quiet (s), above this level.
  const QUIET = 0.5, LOUD = 0.05;
  const onsets = (sampleRate) => {
    let quiet = Infinity;
    return (samples, startWall) => {
      for (let i = 0; i < samples.length; i++) {
        if (Math.abs(samples[i]) > LOUD) {
          if (quiet >= QUIET * sampleRate) log.audio.push(startWall + (i / sampleRate) * 1000);
          quiet = 0;
        } else quiet++;
      }
    };
  };
  const flashes = () => {
    let bright = false;
    return (level, at) => {
      if (level > 128 && !bright) log.video.push(at);
      bright = level > 128;
    };
  };`;

// The sender: a copy of each camera and microphone track is read beside
// the app's (stopped with it).
const sender = `(() => {${common}
  const Processor = window.MediaStreamTrackProcessor;
  const stop = MediaStreamTrack.prototype.stop;
  MediaStreamTrack.prototype.stop = function () { this.__tap?.(); return stop.call(this); };
  const tap = (track) => {
    const copy = track.clone();
    track.__tap = () => stop.call(copy);
    const reader = new Processor({ track: copy }).readable.getReader();
    const small = new OffscreenCanvas(8, 8).getContext("2d", { willReadFrequently: true });
    const flash = flashes();
    let beep = null;
    (async () => {
      for (;;) {
        const { value, done } = await reader.read();
        if (done) return;
        const at = wall();
        if (track.kind === "video") {
          small.drawImage(value, 0, 0, 8, 8);
          const d = small.getImageData(0, 0, 8, 8).data;
          let sum = 0;
          for (let i = 0; i < d.length; i += 4) sum += d[i + 1];
          flash(sum / 64, at);
        } else {
          beep ??= onsets(value.sampleRate);
          const plane = new Float32Array(value.numberOfFrames);
          value.copyTo(plane, { planeIndex: 0, format: "f32-planar" });
          beep(plane, at - (value.numberOfFrames / value.sampleRate) * 1000);
        }
        value.close();
      }
    })();
  };
  // The app's reader of the camera gets the turned frames.
  const turn = (f) => {
    const c = new OffscreenCanvas(f.displayWidth, f.displayHeight), x = c.getContext("2d");
    x.translate(c.width, c.height); x.rotate(Math.PI); x.drawImage(f, 0, 0);
    return new VideoFrame(c, { timestamp: f.timestamp, rotation: 180 });
  };
  if (${ROTATE === 180}) window.MediaStreamTrackProcessor = class {
    constructor(init) {
      const readable = new Processor(init).readable;
      this.readable = init.track.kind !== "video" ? readable : readable.pipeThrough(new TransformStream({
        transform(f, c) { const r = turn(f); log.rotated = r.rotation ?? "none"; f.close(); c.enqueue(r); },
      }));
    }
  };
  const gum = navigator.mediaDevices.getUserMedia.bind(navigator.mediaDevices);
  navigator.mediaDevices.getUserMedia = async (c) => {
    const media = await gum(c);
    media.getTracks().forEach(tap);
    return media;
  };
})();`;

// The receiver: the middle of each drawn camera picture, and everything
// that goes to the speakers (a ScriptProcessor beside the destination).
const receiver = `(() => {${common}
  const flash = flashes();
  const drawImage = CanvasRenderingContext2D.prototype.drawImage;
  CanvasRenderingContext2D.prototype.drawImage = function (img, ...a) {
    const r = drawImage.call(this, img, ...a);
    if (img instanceof VideoFrame) {
      const { width: w, height: h } = this.canvas;
      const [mid, top, bottom] = [h >> 1, h * 0.03, h * 0.97].map((y) => this.getImageData(w >> 1, y | 0, 1, 1).data[1]);
      flash(mid, wall());
      if (mid < 128 && Math.abs(top - bottom) > 64) top > bottom ? log.upright++ : log.upsideDown++;
    }
    return r;
  };
  const connect = AudioNode.prototype.connect;
  const taps = new WeakMap();
  const tapOf = (ctx) => {
    if (taps.has(ctx)) return taps.get(ctx);
    const SIZE = 256;
    const sp = ctx.createScriptProcessor(SIZE, 1, 1);
    const beep = onsets(ctx.sampleRate);
    // The input was rendered one buffer before the output's playbackTime.
    sp.onaudioprocess = (e) => {
      const start = e.playbackTime - SIZE / ctx.sampleRate;
      const ts = ctx.getOutputTimestamp();
      const base = ts.performanceTime ? performance.timeOrigin + ts.performanceTime + (start - ts.contextTime) * 1000 : wall() + (start - ctx.currentTime) * 1000;
      beep(e.inputBuffer.getChannelData(0), base);
    };
    connect.call(sp, ctx.destination);
    taps.set(ctx, sp);
    return sp;
  };
  AudioNode.prototype.connect = function (to, ...a) {
    if (to instanceof AudioDestinationNode) connect.call(this, tapOf(to.context));
    return connect.call(this, to, ...a);
  };
})();`;

const join = async ({ init, args, name, off }) => {
  const page = await launch({ init, args });
  await page.cdp("Page.navigate", { url: room });
  await page.waitFor(`!!document.querySelector("form.card input[required]")`);
  await page.evaluate(
    `(() => { const i = document.querySelector("form.card input[required]"); i.value = ${JSON.stringify(name)}; i.dispatchEvent(new Event("input", { bubbles: true })); })()`,
  );
  // The camera and microphone toggles, in that order.
  if (off) await page.evaluate(`document.querySelectorAll("form.card .toggles button").forEach((b) => b.click())`);
  await page.evaluate(`document.querySelector("form.card button[type=submit]").click()`);
  return page;
};

const tag = Math.floor(Math.random() * 1e4);
const s = await join({
  init: sender,
  args: [`--use-file-for-fake-video-capture=${video}`, `--use-file-for-fake-audio-capture=${audio}`],
  name: `sender${tag}`,
});
const r = await join({ init: receiver, args: [], name: `receiver${tag}`, off: true });
await r.waitFor(`window.__call.video.length > 0 && window.__call.audio.length > 0`, 60000);
const t0 = Date.now();
await sleep(DURATION * 1000);
const read = async (p) => JSON.parse(await p.evaluate(`JSON.stringify(window.__call)`));
const [sent, got] = [await read(s), await read(r)];
await Promise.all([s.close(), r.close()]);

// Each receiver event against the sender's last one before it (within
// PERIOD); the first seconds (the call starting) are left out.
const delays = (from, to) =>
  to
    .filter((t) => t >= t0)
    .map((t) => {
      const at = from.findLast((f) => f <= t);
      return at !== undefined && t - at < PERIOD * 1000 ? { at, d: t - at } : null;
    })
    .filter((x) => x !== null);
const voice = delays(sent.audio, got.audio);
const picture = delays(sent.video, got.video);
// A flash and the beep captured nearest to it (the fake devices start the
// files at different times, so they are not together at the source).
const offsets = picture
  .map((p) => {
    const v = voice.reduce((a, b) => (Math.abs(b.at - p.at) < Math.abs(a.at - p.at) ? b : a), voice[0]);
    return v && Math.abs(v.at - p.at) < (PERIOD * 1000) / 2 ? p.d - v.d : null;
  })
  .filter((x) => x !== null);

const q = (xs, p) => {
  const s = [...xs].sort((a, b) => a - b);
  return s.length ? s[Math.min(s.length - 1, Math.floor(p * s.length))] : NaN;
};
const row = (name, xs) => `${name.padEnd(18)} ${String(xs.length).padStart(3)}  median ${q(xs, 0.5).toFixed(0).padStart(5)} ms  p95 ${q(xs, 0.95).toFixed(0).padStart(5)} ms`;
console.log(row("voice delay", voice.map((v) => v.d)));
console.log(row("picture delay", picture.map((v) => v.d)));
console.log(row("picture - voice", offsets));
console.log(`orientation: ${got.upright} upright, ${got.upsideDown} upside down (sender frames say rotation ${sent.rotated ?? 0})`);
if (out) writeFileSync(out, JSON.stringify({ duration: DURATION, period: PERIOD, sent, got, voice, picture, offsets }));
