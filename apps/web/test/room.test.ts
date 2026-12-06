import { describe, expect, it } from "vitest";
import { redeemFailed, roomInvited, roomJoin, roomLink, roomScreen } from "../src/lib/room";

const site = "https://hanna.kallisti.chat";

describe("roomLink", () => {
  it("reads a voice link and an invite link of this server", () => {
    expect(roomLink(`${site}/voice/7`, site)).toEqual({ voice: 7 });
    expect(roomLink(`${site}/invite/abcdefghijklmnopqrstuvwxyz`, site)).toEqual({ invite: "abcdefghijklmnopqrstuvwxyz" });
  });

  it("takes no other link", () => {
    expect(roomLink(`${site}/channels/7`, site)).toBeNull();
    expect(roomLink("https://other.example/voice/7", site)).toBeNull();
  });
});

describe("roomScreen", () => {
  it("asks a visitor without a login for a name", () => {
    expect(roomScreen({ voice: 7 }, null, false)).toEqual({ askName: true, guestsOff: false });
  });

  it("asks no name of a logged-in user, also with guests off", () => {
    expect(roomScreen({ voice: 7 }, { name: "ann" }, true)).toEqual({ askName: false, guestsOff: false });
  });

  it("says when guests are off", () => {
    expect(roomScreen({ voice: 7 }, null, true)).toEqual({ askName: true, guestsOff: true });
  });

  it("is not shown without a room link", () => {
    expect(roomScreen(null, null, false)).toBeNull();
  });
});

describe("the room choice", () => {
  const voice = { camera: true, mic: true, voice: 7 };
  const invite = { camera: true, mic: true, voice: null };

  it("is for its own voice channel only, and for one join", () => {
    expect(roomJoin(voice, 7)).toEqual({ choice: voice, rest: null });
    expect(roomJoin(voice, 8)).toEqual({ choice: null, rest: null });
  });

  it("waits for the invite's answer, then is for its voice channel", () => {
    expect(roomJoin(invite, 7)).toEqual({ choice: null, rest: invite });
    expect(roomInvited(invite, 7)).toEqual(voice);
  });

  it("goes when the invite fails or leads to no voice channel", () => {
    expect(roomInvited(invite, null)).toBeNull();
    expect(roomInvited(voice, null)).toBe(voice); // not an invite's choice
  });
});

describe("redeemFailed", () => {
  it("is a manage error or the rate limit on a redeem", () => {
    expect(redeemFailed({ type: "error", about: "manage" })).toBe(true);
    expect(redeemFailed({ type: "error", about: "rate", request: "redeem-invite" })).toBe(true);
    expect(redeemFailed({ type: "error", about: "rate", request: "send" })).toBe(false);
    expect(redeemFailed({ type: "invite-joined" })).toBe(false);
  });
});
