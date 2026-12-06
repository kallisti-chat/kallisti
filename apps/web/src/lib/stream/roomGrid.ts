import { isCamera, ownerOf, streamId } from "./protocol";

// The call in our voice channel (see RoomGrid): the cameras there play by
// themselves, one tile per person. Screen shares stay a click away.

type Live = { session: number; channel: number };

// At most this many cameras play by themselves (one decoder and one
// relayed stream each); the rest keep "show camera" on their tile.
export const AUTO_WATCH_MAX = 6;

// The cameras to start watching: the others' in our channel, not watched
// yet, and not closed by us (until we leave the channel), up to the limit.
export const autoWatch = (s: { streams: readonly Live[]; channel: number; inVoice: boolean; me: number | undefined; watching: readonly number[]; declined: ReadonlySet<number> }) => {
  if (!s.inVoice) return [];
  const cameras = s.streams.filter((l) => l.channel === s.channel && isCamera(l.session) && ownerOf(l.session) !== s.me).map((l) => l.session);
  // Closed ones count too: closing one does not start the next.
  const room = AUTO_WATCH_MAX - cameras.filter((id) => s.watching.includes(id) || s.declined.has(id)).length;
  return cameras.filter((id) => !s.watching.includes(id) && !s.declined.has(id)).slice(0, Math.max(0, room));
};

export type RoomTile = { session: number; name: string; camera: number | null; muted: boolean };

// One tile per other person in our channel, with the camera's stream id
// if it is live (else their picture shows).
export const roomTiles = (
  users: readonly { session: number; name: string; channelId: number; selfMute: boolean; mute: boolean }[],
  streams: readonly Live[],
  channel: number,
  me: number | undefined,
): RoomTile[] =>
  users
    .filter((u) => u.channelId === channel && u.session !== me)
    .map((u) => {
      const camera = streamId(u.session, true);
      return { session: u.session, name: u.name, camera: streams.some((l) => l.session === camera) ? camera : null, muted: u.selfMute || u.mute };
    });

// Columns for n tiles: a phone stacks two, then two by two; a wide pane
// has them side by side, at most three across.
export const roomColumns = (n: number, narrow: boolean) => (n <= 1 ? 1 : narrow ? (n <= 2 ? 1 : 2) : n <= 4 ? 2 : 3);
