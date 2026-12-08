const FLOOR_DB = -100;

export const levelDb = (samples: Float32Array): number => {
  let sum = 0;
  for (const s of samples) sum += s * s;
  const rms = Math.sqrt(sum / samples.length);
  return rms > 0 ? Math.max(FLOOR_DB, 20 * Math.log10(rms)) : FLOOR_DB;
};

// With RNNoise, a frame counts for voice activity only if RNNoise hears
// voice in it (probability from 0 to 1): typing alone does not send.
const VOICE_PROBABILITY = 0.5;
export const voiceLevel = (db: number, voiceProbability: number | undefined): number =>
  voiceProbability === undefined || voiceProbability >= VOICE_PROBABILITY ? db : FLOOR_DB;

export type VadState = { talking: boolean; silentMs: number };
export type VadConfig = { thresholdDb: number; holdMs: number };

// Voice activity with a hold time, so short pauses do not cut words.
export const vadStep = (
  state: VadState,
  db: number,
  frameMs: number,
  cfg: VadConfig,
): VadState => {
  if (db >= cfg.thresholdDb) return { talking: true, silentMs: 0 };
  const silentMs = state.silentMs + frameMs;
  return { talking: state.talking && silentMs < cfg.holdMs, silentMs };
};

// open: all the time (a call; noise suppression still filters).
export type TransmitMode = "vad" | "ptt" | "open";

export const shouldTransmit = (s: {
  mode: TransmitMode;
  vadTalking: boolean;
  pttDown: boolean;
  muted: boolean;
}): boolean => !s.muted && (s.mode === "open" || (s.mode === "vad" ? s.vadTalking : s.pttDown));

// Our ring while we send: an open microphone sends all the time, so there
// the voice activity says when we really speak.
export const speakingNow = (s: { mode: TransmitMode; transmitting: boolean; vadTalking: boolean }): boolean =>
  s.transmitting && (s.mode !== "open" || s.vadTalking);
