import { describe, expect, it } from "vitest";
import { roomLink, roomScreen } from "../src/lib/room";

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
