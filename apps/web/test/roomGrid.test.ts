import { describe, expect, it } from "vitest";
import { autoWatch, roomColumns, roomTiles } from "../src/lib/stream/roomGrid";
import { streamId } from "../src/lib/stream/protocol";

describe("autoWatch", () => {
  const streams = [
    { session: streamId(2, true), channel: 5 },
    { session: streamId(3, true), channel: 5 },
    { session: 4, channel: 5 }, // a screen share
    { session: streamId(6, true), channel: 9 },
  ];
  const base = { streams, channel: 5, inVoice: true, me: 1, watching: [] as number[], declined: new Set<number>() };

  it("watches the cameras in our channel only", () => {
    expect(autoWatch(base)).toEqual([streamId(2, true), streamId(3, true)]);
  });

  it("skips our own, watched and closed ones", () => {
    const own = [...streams, { session: streamId(1, true), channel: 5 }];
    expect(autoWatch({ ...base, streams: own, watching: [streamId(2, true)], declined: new Set([streamId(3, true)]) })).toEqual([]);
  });

  it("watches at most six cameras", () => {
    const many = [2, 3, 4, 5, 6, 7, 8].map((u) => ({ session: streamId(u, true), channel: 5 }));
    expect(autoWatch({ ...base, streams: many })).toHaveLength(6);
    expect(autoWatch({ ...base, streams: many, watching: [streamId(2, true), 4] })).toEqual([3, 4, 5, 6, 7].map((u) => streamId(u, true)));
    // One closed by us does not make room for the next.
    expect(autoWatch({ ...base, streams: many, declined: new Set([streamId(2, true)]) })).toEqual([3, 4, 5, 6, 7].map((u) => streamId(u, true)));
  });

  it("watches nothing outside voice", () => {
    expect(autoWatch({ ...base, inVoice: false })).toEqual([]);
  });
});

describe("roomTiles", () => {
  const user = (session: number, name: string, channelId: number, selfMute = false) => ({ session, name, channelId, selfMute, mute: false });
  const users = [user(1, "me", 5), user(2, "Bea", 5, true), user(3, "Cem", 5), user(4, "Dan", 9)];

  it("has the others in our channel, with their camera if live", () => {
    const live = [{ session: streamId(3, true), channel: 5 }, { session: 3, channel: 5 }];
    expect(roomTiles(users, live, 5, 1)).toEqual([
      { session: 2, name: "Bea", camera: null, muted: true },
      { session: 3, name: "Cem", camera: streamId(3, true), muted: false },
    ]);
  });
});

describe("roomColumns", () => {
  it("puts a phone's tiles in one column, then two by two", () => {
    expect([1, 2, 3, 4].map((n) => roomColumns(n, true))).toEqual([1, 1, 2, 2]);
  });

  it("puts a wide screen's tiles side by side, at most three", () => {
    expect([1, 2, 3, 4, 6].map((n) => roomColumns(n, false))).toEqual([1, 2, 2, 2, 3]);
  });
});
