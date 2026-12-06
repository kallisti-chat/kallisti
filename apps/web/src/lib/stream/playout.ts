import { isCamera } from "./protocol";

// A watched stream's playout: picture and sound on one clock (seconds: the
// audio context's, or the page's for a stream without sound), a lead behind
// the stream, so jitter on the way does not show. Watching a share is
// one-way, so a lead of half a second costs nothing (STREAM). A camera is
// part of a call: its voice comes through Mumble in about 0.15 s, so its
// picture plays with a small lead (CALL) and drops a picture now and then.
//
// The first item (picture or sound) sets the clock: it plays the lead after
// it came. A late item raises the lead in steps, up to maxLead, and plays at
// once: a short pause, not a skip (what was already scheduled stays). After
// a calm while the lead goes down slowly again (sound plays a little faster
// meanwhile, see rate; nobody hears that), while the slowest item since
// then still had more than minLead to spare. Only items move it: at most
// IDLE seconds of drift per item, so a still screen share that sends one
// picture a minute still shows it.
export type PlayoutConfig = {
  minLead: number;
  maxLead: number;
  step: number;
  calm: number; // seconds without a late item before the lead goes down
  drift: number; // seconds less lead per second
};
export const STREAM: PlayoutConfig = { minLead: 0.5, maxLead: 1.5, step: 0.25, calm: 60, drift: 0.005 };
// Tuned with tests/perf/call.sh (see DEVLOG "Video call quality").
export const CALL: PlayoutConfig = { minLead: 0.15, maxLead: 0.5, step: 0.05, calm: 10, drift: 0.02 };
export const MIN_LEAD = STREAM.minLead;
export const MAX_LEAD = STREAM.maxLead;
const STUCK = 1; // late this long at the most lead: a delay that stays, start over
const FAR_AHEAD = 1; // seconds beyond the lead: the clock jumped, start over
const IDLE = 1; // seconds between items that count for lowering, at the most

export const playoutFor = (session: number): PlayoutConfig => (isCamera(session) ? CALL : STREAM);

export const createPlayout = ({ minLead, maxLead, step, calm, drift }: PlayoutConfig = STREAM) => {
  let offset: number | null = null; // stream time (s) + offset = play time
  let lead = minLead;
  let calmSince = 0;
  let slack = Infinity; // the least time to spare of an item since calmSince (none yet: Infinity)
  let last = 0;
  let lateSince: number | null = null;
  let lowering = false;
  const anchor = (t: number, now: number) => {
    offset = now + lead - t;
    calmSince = now;
    slack = Infinity;
    lateSince = null;
  };
  return {
    // When to play an item with this timestamp (microseconds) on the clock
    // that reads now; null: too late, drop it.
    at: (timestamp: number, now: number): number | null => {
      const t = timestamp / 1e6;
      if (offset === null || t + offset > now + lead + FAR_AHEAD) anchor(t, now);
      // Without an item since the late one nothing is known: no lowering.
      lowering = now - calmSince >= calm && slack > minLead && slack < Infinity;
      if (lowering) {
        const d = Math.min(drift * Math.min(IDLE, Math.max(0, now - last)), slack - minLead);
        offset! -= d;
        slack -= d;
        lead = Math.max(minLead, lead - d);
      }
      last = now;
      const when = t + offset!;
      if (when >= now) {
        lateSince = null;
        slack = Math.min(slack, when - now);
        return when;
      }
      const raise = Math.min(maxLead - lead, Math.ceil((now - when) / step) * step);
      lead += raise;
      offset! += raise;
      calmSince = now;
      slack = Infinity;
      if (when + raise >= now) {
        lateSince = null;
        return when + raise;
      }
      lateSince ??= now;
      if (now - lateSince < STUCK) return null;
      anchor(t, now);
      return now + lead;
    },
    lead: () => lead,
    // How fast sound plays: a little faster while the lead goes down, or
    // its buffers would overlap.
    rate: () => (lowering ? 1 + drift : 1),
    reset: () => {
      offset = null;
      lead = minLead;
    },
  };
};

export type Playout = ReturnType<typeof createPlayout>;

// The newest of the queued items (play times, oldest first) whose time came;
// the ones before it are skipped. -1: none yet.
export const lastDue = (times: readonly number[], now: number): number => {
  let i = -1;
  while (i + 1 < times.length && times[i + 1]! <= now) i++;
  return i;
};
