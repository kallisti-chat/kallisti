import type { Account, AccountsApi } from "./accounts";
import { solveInWorker } from "./captcha";
import { parseInviteLink } from "./invites";
import { parseMessageLink } from "./messageLink";

// Video call rooms: a voice channel's link (/voice/<id>), or an invite link
// to a private one, opened at the start leads to the join screen (see
// RoomJoin): a name, the camera and the microphone, then straight into the
// call. One fixed link per voice channel (APPROXIMATION: no new room per
// call was asked for).
export type RoomLink = { voice: number } | { invite: string };

// null: not a room link of this server (origin).
export const roomLink = (url: string, origin: string): RoomLink | null => {
  const link = parseMessageLink(url, origin);
  if (link && "voice" in link) return link;
  const token = parseInviteLink(url, origin);
  return token ? { invite: token } : null;
};

// The join screen for a room link (null: none): a name for a visitor
// without a login, and a note when the server takes no guests.
export const roomScreen = (room: RoomLink | null, account: Pick<Account, "name"> | null, guestsOff: boolean) =>
  room === null ? null : { askName: account === null, guestsOff: account === null && guestsOff };

// What the join screen chose, for the client: into the call at once, the
// camera on or off, the microphone on or off.
export type RoomChoice = { camera: boolean; mic: boolean };

// A guest account with this name (the server's browser check first, where
// it has one); null: no guest account (the server has none, or this
// browser cannot do the check): join as a classic guest, as the login
// screen does.
export const guestAccount = async (api: AccountsApi, name: string): Promise<Account | null> => {
  const challenge = await api.challenge();
  const proof = challenge ? await solveInWorker(challenge).catch(() => null) : undefined;
  return proof === null ? null : api.guest(name, proof);
};
